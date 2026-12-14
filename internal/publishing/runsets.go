// SPDX-License-Identifier: Apache-2.0

package publishing

import (
	"context"
	"errors"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/attachments"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/outbox"
	"github.com/kenwerk/kenwerk/internal/pages"
	"github.com/kenwerk/kenwerk/internal/storage"
)

// A batch of a run written set by set (spec 122, M5): the batch reads what its pages need in a
// few statements, decides each page in the order of the run as writeRunPage does, and writes the
// pages that make or change a twin together. A page that needs more goes alone, in its place:
// the pages before it are written first, so it sees what it would have seen page by page.

// setBatch is a batch of a run on its way.
type setBatch struct {
	st       batchState
	r        runRow
	runTwins map[uuid.UUID]uuid.UUID
	silent   bool
	// failed are the pages whose file could not be read, and those below them (PUB-1065).
	failed map[uuid.UUID]bool
	out    *[]writtenPage
	// pending are the pages decided and not yet written.
	pending   []setPage
	skipped   []skippedPage
	unchanged []uuid.UUID
}

// setPage is a page of a set: its plan, and what goes onto its twin.
type setPage struct {
	pl    plan
	write pages.TwinWrite
	res   rewritten
}

type skippedPage struct {
	draft  uuid.UUID
	reason string
}

// writeSets writes a batch set by set.
func (s *Service) writeSets(ctx context.Context, tx pgx.Tx, c identity.Caller, b *setBatch, list []runPageRow) error {
	drafts := make([]uuid.UUID, 0, len(list))
	for _, p := range list {
		drafts = append(drafts, p.draft)
	}
	sources, err := pages.SourcesForRelease(ctx, tx, drafts)
	if err != nil {
		return err
	}
	gate := newBatchGate()
	var found, around []uuid.UUID
	for _, p := range list {
		if src, ok := sources[p.draft]; ok {
			found = append(found, p.draft)
			around = append(append(around, p.draft), src.Ancestors...)
		}
	}
	if err := s.readGate(ctx, tx, b.r, found, around, &gate); err != nil {
		return err
	}
	reads, err := readPlans(ctx, tx, b.st.pair, list, sources)
	if err != nil {
		return err
	}
	for _, p := range list {
		if err := s.decide(ctx, tx, c, b, p, sources[p.draft], gate, reads); err != nil {
			return err
		}
	}
	if err := s.flushSet(ctx, tx, c, b); err != nil {
		return err
	}
	return b.writeOutcomes(ctx, tx)
}

// decide works out one page of a set batch: skipped, unchanged, alone, or into the set.
func (s *Service) decide(ctx context.Context, tx pgx.Tx, c identity.Caller, b *setBatch, p runPageRow, src pages.ReleaseSource,
	gate batchGate, reads map[uuid.UUID]planReads) error {
	if reason := gate.why(src, b.st, b.failed); reason != "" {
		if reason == skipBelowFailed {
			b.failed[p.draft] = true
		}
		b.skipped = append(b.skipped, skippedPage{draft: p.draft, reason: reason})
		return nil
	}
	rd, ok := reads[p.draft]
	if !ok {
		return apperr.NotFound() // the version is gone, as VersionForRelease says
	}
	in := planInput{pair: b.st.pair, src: src, number: p.version, draft: b.st.draft, draftOldKeys: b.st.draftOldKeys,
		published: b.st.published, runTwins: b.runTwins}
	pl := assemblePlan(in, rd)
	if pl.action == actionNone {
		b.unchanged = append(b.unchanged, p.draft)
		return nil
	}
	if !goesInSet(pl) {
		if err := s.flushSet(ctx, tx, c, b); err != nil {
			return err
		}
		alone := runPageInput{st: b.st, r: b.r, src: src, version: p.version, runTwins: b.runTwins, silent: b.silent}
		return s.writeAloneInSet(ctx, tx, c, b, aloneWrite{in: alone, makes: pl.action == actionMake})
	}
	if pl.existing == nil {
		pl.existing = &pagePair{Twin: *pl.made}
	}
	files, copied, err := s.copyFiles(ctx, tx, c, &pl)
	if err != nil {
		return err
	}
	if !copied {
		b.failed[p.draft] = true
		b.skipped = append(b.skipped, skippedPage{draft: p.draft, reason: skipFileMissing})
		return nil
	}
	write, res, err := twinWriteOf(pl, pl.existing.Twin, files, pageWrite{note: b.r.note, silent: b.silent, runID: b.r.id, bulk: &b.r.id})
	if err != nil {
		return err
	}
	b.pending = append(b.pending, setPage{pl: pl, write: write, res: res})
	return nil
}

// aloneWrite is a page of a set batch that goes alone, and whether it makes its twin.
type aloneWrite struct {
	in    runPageInput
	makes bool
}

// writeAloneInSet writes a page that goes alone, and lets the later pages of the batch find the
// twin it made: their plans were read before it was written, and a page below it or linking to
// it would otherwise keep the plan it had before, not the one it gets page by page.
func (s *Service) writeAloneInSet(ctx context.Context, tx pgx.Tx, c identity.Caller, b *setBatch, a aloneWrite) error {
	before := len(*b.out)
	if err := s.writeAlone(ctx, tx, c, a.in, b.failed, b.out); err != nil {
		return err
	}
	if a.makes && len(*b.out) > before {
		b.runTwins[a.in.src.ID] = (*b.out)[len(*b.out)-1].twin
	}
	return nil
}

// goesInSet says whether a page is written with the others of its set: it makes or changes a
// twin the run knows, and does not bring it back from the archive. The others go alone.
func goesInSet(pl plan) bool {
	return (pl.action == actionMake || pl.action == actionChange) && (pl.existing != nil || pl.made != nil) && !pl.unarchive
}

// copyFiles copies the files of a page that changed, as writePage does, inside a savepoint: a file
// that cannot be read undoes the copies of that page alone, and says so (PUB-1065).
func (s *Service) copyFiles(ctx context.Context, tx pgx.Tx, c identity.Caller, pl *plan) (map[uuid.UUID]uuid.UUID, bool, error) {
	files := map[uuid.UUID]uuid.UUID{}
	if !slices.ContainsFunc(pl.files, fileStep.needed) {
		for _, f := range pl.files {
			files[f.from] = *f.copy
		}
		return files, true, nil
	}
	sp, err := tx.Begin(ctx)
	if err != nil {
		return nil, false, err
	}
	defer sp.Rollback(ctx) //nolint:errcheck // after Commit this does nothing; on an error that error is returned
	for i, f := range pl.files {
		if !f.needed() {
			files[f.from] = *f.copy
			continue
		}
		copied, version, err := s.attachments.CopyForRelease(ctx, sp, c, attachments.ReleaseCopy{From: f.from, Copy: f.copy,
			TwinPage: pl.existing.Twin, SpaceID: pl.published.ID, Pin: f.pin})
		if errors.Is(err, storage.ErrNotFound) {
			return nil, false, nil
		}
		if err != nil {
			return nil, false, err
		}
		files[f.from], pl.files[i].copy, pl.files[i].copied = copied, &copied, version
	}
	return files, true, sp.Commit(ctx)
}

// flushSet writes the pages of the set decided so far, as writePage and recordPage write each.
func (s *Service) flushSet(ctx context.Context, tx pgx.Tx, c identity.Caller, b *setBatch) error {
	if len(b.pending) == 0 {
		return nil
	}
	set := b.pending
	b.pending = nil
	writes := make([]pages.TwinWrite, 0, len(set))
	for _, sp := range set {
		writes = append(writes, sp.write)
	}
	twins, err := s.pages.WriteTwins(ctx, tx, c, writes)
	if err != nil {
		return err
	}
	if err := keepFactsMany(ctx, tx, c, set, twins, b.r.id); err != nil {
		return err
	}
	if err := s.keepFilesMany(ctx, tx, c, set); err != nil {
		return err
	}
	keys := make([]pages.VersionKey, 0, len(set))
	for _, t := range twins {
		keys = append(keys, pages.VersionKey{PageID: t.ID, Number: t.CurrentVersion})
	}
	hashes, err := pages.TwinHashes(ctx, tx, keys)
	if err != nil {
		return err
	}
	if err := recordSet(ctx, tx, c, b.r, set, twins, hashes); err != nil {
		return err
	}
	for i, sp := range set {
		*b.out = append(*b.out, writtenPage{draft: sp.pl.src.ID, draftParent: sp.pl.src.ParentID, twin: twins[i].ID, twinParent: sp.pl.place.Parent})
	}
	return nil
}

// keepFactsMany is keepFacts for a set, in one statement.
func keepFactsMany(ctx context.Context, tx pgx.Tx, c identity.Caller, set []setPage, twins []pages.Page, runID uuid.UUID) error {
	type fact struct {
		Draft          uuid.UUID   `json:"draft"`
		Twin           uuid.UUID   `json:"twin"`
		Version        int         `json:"released_version"`
		TwinVersion    int         `json:"twin_version"`
		Title          string      `json:"title"`
		Parent         *uuid.UUID  `json:"parent"`
		Emoji          string      `json:"emoji"`
		FullWidth      bool        `json:"full_width"`
		Header         *uuid.UUID  `json:"header"`
		HeaderPosition int         `json:"header_position"`
		Language       string      `json:"language"`
		Labels         []string    `json:"labels"`
		Hash           string      `json:"hash"`
		TextLinks      []uuid.UUID `json:"text_links"`
	}
	facts := make([]fact, 0, len(set))
	for i, sp := range set {
		src := sp.pl.src
		facts = append(facts, fact{Draft: src.ID, Twin: twins[i].ID, Version: sp.pl.number, TwinVersion: twins[i].CurrentVersion,
			Title: sp.pl.version.Title, Parent: src.ParentID, Emoji: src.Emoji, FullWidth: src.FullWidth, Header: src.HeaderAttachmentID,
			HeaderPosition: src.HeaderPosition, Language: src.Language, Labels: src.Labels, Hash: sp.pl.version.Hash, TextLinks: nonNil(sp.res.textLinks)})
	}
	_, err := tx.Exec(ctx, `INSERT INTO page_pairs (draft_page_id, pair_id, twin_page_id, released_version, twin_version, released_at,
			released_by, run_id, released_title, released_parent_id, released_look, released_labels, released_hash, text_links)
		SELECT k.draft, $2, k.twin, k.released_version, k.twin_version, now(), $3, $4, k.title, k.parent,
			page_pair_look(k.emoji, k.full_width, k.header, k.header_position, k.language), k.labels, k.hash, k.text_links
		FROM jsonb_to_recordset($1::jsonb) AS k(draft uuid, twin uuid, released_version int, twin_version int, title text, parent uuid,
			emoji text, full_width bool, header uuid, header_position int, language text, labels text[], hash text, text_links uuid[])
		ON CONFLICT (draft_page_id) DO UPDATE SET pair_id = EXCLUDED.pair_id, twin_page_id = EXCLUDED.twin_page_id,
			released_version = EXCLUDED.released_version, twin_version = EXCLUDED.twin_version, released_at = EXCLUDED.released_at,
			released_by = EXCLUDED.released_by, run_id = EXCLUDED.run_id, released_title = EXCLUDED.released_title,
			released_parent_id = EXCLUDED.released_parent_id, released_look = EXCLUDED.released_look,
			released_labels = EXCLUDED.released_labels, released_hash = EXCLUDED.released_hash, text_links = EXCLUDED.text_links,
			changed = '{}', changed_since = NULL`,
		facts, set[0].pl.pair.ID, c.UserID, runID)
	return err
}

// keepFilesMany is keepFiles for a set: the copies are recorded, and what a twin no longer shows
// goes to the trash.
func (s *Service) keepFilesMany(ctx context.Context, tx pgx.Tx, c identity.Caller, set []setPage) error {
	twins := make([]uuid.UUID, 0, len(set))
	var froms, keptTwins, copies []uuid.UUID
	var versions []int
	for _, sp := range set {
		twins = append(twins, sp.pl.existing.Twin)
		for _, f := range sp.pl.files {
			froms, keptTwins, copies, versions = append(froms, f.from), append(keptTwins, sp.pl.existing.Twin), append(copies, *f.copy),
				append(versions, f.copied)
		}
	}
	if len(froms) > 0 {
		if _, err := tx.Exec(ctx, `INSERT INTO file_pairs (draft_attachment_id, twin_page_id, copy_attachment_id, copied_version)
			SELECT * FROM unnest($1::uuid[], $2::uuid[], $3::uuid[], $4::int[]) ON CONFLICT (draft_attachment_id, twin_page_id)
			DO UPDATE SET copy_attachment_id = EXCLUDED.copy_attachment_id, copied_version = EXCLUDED.copied_version`,
			froms, keptTwins, copies, versions); err != nil {
			return err
		}
	}
	rows, err := tx.Query(ctx, `DELETE FROM file_pairs fp WHERE fp.twin_page_id = ANY($1)
		AND NOT EXISTS (SELECT 1 FROM unnest($2::uuid[], $3::uuid[]) AS k(twin, draft) WHERE k.twin = fp.twin_page_id AND k.draft = fp.draft_attachment_id)
		RETURNING fp.copy_attachment_id`, twins, keptTwins, froms)
	if err != nil {
		return err
	}
	gone, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return err
	}
	for _, copied := range gone {
		if err := s.attachments.TrashForRelease(ctx, tx, c, copied); err != nil {
			return err
		}
	}
	return nil
}

// recordSet is recordPage for a set: the rows of the run, and the audit and events of each page
// in the order recordPage writes them.
func recordSet(ctx context.Context, tx pgx.Tx, c identity.Caller, r runRow, set []setPage, twins []pages.Page, hashes map[pages.VersionKey]string) error {
	type row struct {
		Draft       uuid.UUID         `json:"draft"`
		Twin        uuid.UUID         `json:"twin"`
		TwinVersion int               `json:"twin_version"`
		Links       map[string]string `json:"link_map"`
		Hash        string            `json:"hash"`
	}
	rows := make([]row, 0, len(set))
	var events []audit.Event
	var sent []outbox.Event
	for i, sp := range set {
		twin := twins[i].ID
		rec := pageRecord{runID: r.id, note: r.note, silent: r.silent, outcome: "released", twin: &twin, twinVersion: twins[i].CurrentVersion,
			twinHash: hashes[pages.VersionKey{PageID: twin, Number: twins[i].CurrentVersion}], links: sp.res.linkMap, hash: sp.pl.version.Hash,
			causedBy: r.causedBy}
		rows = append(rows, row{Draft: sp.pl.src.ID, Twin: twin, TwinVersion: rec.twinVersion, Links: rec.links, Hash: rec.hash})
		audits, event := pageRecordEvents(c, sp.pl, rec)
		events = append(events, audits...)
		sent = append(sent, *event)
	}
	if _, err := tx.Exec(ctx, `UPDATE release_run_pages rp SET twin_page_id = k.twin, twin_version = k.twin_version, outcome = 'released',
			link_map = k.link_map, content_hash = COALESCE(NULLIF(k.hash, ''), rp.content_hash)
		FROM jsonb_to_recordset($2::jsonb) AS k(draft uuid, twin uuid, twin_version int, link_map jsonb, hash text)
		WHERE rp.run_id = $1 AND rp.draft_page_id = k.draft`, r.id, rows); err != nil {
		return err
	}
	if err := audit.RecordMany(ctx, tx, events); err != nil {
		return err
	}
	return outbox.EnqueueMany(ctx, tx, sent)
}

// writeOutcomes keeps what became of the pages a set batch skipped or found in step.
func (b *setBatch) writeOutcomes(ctx context.Context, tx pgx.Tx) error {
	if len(b.skipped) > 0 {
		drafts := make([]uuid.UUID, 0, len(b.skipped))
		reasons := make([]string, 0, len(b.skipped))
		for _, sk := range b.skipped {
			drafts, reasons = append(drafts, sk.draft), append(reasons, sk.reason)
		}
		if _, err := tx.Exec(ctx, `UPDATE release_run_pages rp SET outcome = 'skipped', reason = k.reason
			FROM unnest($2::uuid[], $3::text[]) AS k(draft, reason) WHERE rp.run_id = $1 AND rp.draft_page_id = k.draft`,
			b.r.id, drafts, reasons); err != nil {
			return err
		}
	}
	if len(b.unchanged) == 0 {
		return nil
	}
	_, err := tx.Exec(ctx, "UPDATE release_run_pages SET outcome = 'unchanged' WHERE run_id = $1 AND draft_page_id = ANY($2)", b.r.id, b.unchanged)
	return err
}

// readPlans reads what working out each page of a batch needs, for all of them at once: the
// page pairs, the versions, the twins and pages they name, the files they show and the copies
// their twins hold. A page whose version is gone has no entry.
func readPlans(ctx context.Context, tx pgx.Tx, p pair, list []runPageRow, sources map[uuid.UUID]pages.ReleaseSource) (map[uuid.UUID]planReads, error) {
	var drafts []uuid.UUID
	var keys []pages.VersionKey
	for _, row := range list {
		if _, ok := sources[row.draft]; ok {
			drafts, keys = append(drafts, row.draft), append(keys, pages.VersionKey{PageID: row.draft, Number: row.version})
		}
	}
	pairs, err := loadPagePairs(ctx, tx, p.ID, drafts)
	if err != nil {
		return nil, err
	}
	versions, err := pages.VersionsForRelease(ctx, tx, keys)
	if err != nil {
		return nil, err
	}
	w := planWants{}
	for _, row := range list {
		if v, ok := versions[pages.VersionKey{PageID: row.draft, Number: row.version}]; ok {
			w.add(sources[row.draft], v, pairs[row.draft], row.version)
		}
	}
	got, err := w.read(ctx, tx, p)
	if err != nil {
		return nil, err
	}
	out := map[uuid.UUID]planReads{}
	for _, row := range list {
		v, ok := versions[pages.VersionKey{PageID: row.draft, Number: row.version}]
		if !ok {
			continue
		}
		out[row.draft] = got.forPage(sources[row.draft], v, pairs[row.draft], row.version)
	}
	return out, nil
}

// planWants gathers what the pages of a batch name, to read it in one statement each.
type planWants struct {
	named, targets, files []uuid.UUID
	pins                  []attachments.PageVersion
	twins                 []uuid.UUID
}

func (w *planWants) add(src pages.ReleaseSource, v pages.ReleasedVersion, existing *pagePair, number int) {
	refs := referencedPages(v.Doc)
	w.named = append(append(w.named, src.Ancestors...), refs...)
	w.targets = append(append(w.targets, refs...), src.ID)
	w.files = append(w.files, shownFiles(src, v)...)
	w.pins = append(w.pins, attachments.PageVersion{PageID: src.ID, Version: number})
	if existing != nil {
		w.twins = append(w.twins, existing.Twin)
	}
}

// planGot is what a batch read for all its pages.
type planGot struct {
	twins   map[uuid.UUID]uuid.UUID
	targets map[uuid.UUID]pages.LinkTarget
	files   map[uuid.UUID]attachments.ReleaseSource
	pins    map[attachments.PageVersion]map[uuid.UUID]attachments.ReleasePin
	copies  map[uuid.UUID]map[uuid.UUID]fileStep
}

func (w planWants) read(ctx context.Context, tx pgx.Tx, p pair) (planGot, error) {
	var g planGot
	var err error
	if g.twins, err = twinsOf(ctx, tx, p.ID, w.named); err != nil {
		return g, err
	}
	if g.targets, err = pages.ReleaseTargets(ctx, tx, w.targets); err != nil {
		return g, err
	}
	if g.files, err = attachments.SourcesForRelease(ctx, tx, w.files); err != nil {
		return g, err
	}
	if g.pins, err = attachments.ReleasePinsOfMany(ctx, tx, w.pins); err != nil {
		return g, err
	}
	g.copies, err = copiesOf(ctx, tx, w.twins)
	return g, err
}

// forPage is what planPageWith would have read for one page, taken from what the batch read.
func (g planGot) forPage(src pages.ReleaseSource, v pages.ReleasedVersion, existing *pagePair, number int) planReads {
	refs := referencedPages(v.Doc)
	rd := planReads{existing: existing, version: v, twins: map[uuid.UUID]uuid.UUID{}, targets: map[uuid.UUID]pages.LinkTarget{},
		pins: g.pins[attachments.PageVersion{PageID: src.ID, Version: number}], files: map[uuid.UUID]attachments.ReleaseSource{},
		copies: g.copies}
	for _, id := range append(slices.Clone(src.Ancestors), refs...) {
		if twin, ok := g.twins[id]; ok {
			rd.twins[id] = twin
		}
	}
	for _, id := range append(refs, src.ID) {
		if t, ok := g.targets[id]; ok {
			rd.targets[id] = t
		}
	}
	for _, id := range shownFiles(src, v) {
		if f, ok := g.files[id]; ok {
			rd.files[id] = f
		}
	}
	return rd
}

// loadPagePairs is loadPagePair for many draft pages, in one statement.
func loadPagePairs(ctx context.Context, tx pgx.Tx, pairID uuid.UUID, drafts []uuid.UUID) (map[uuid.UUID]*pagePair, error) {
	out := map[uuid.UUID]*pagePair{}
	if len(drafts) == 0 {
		return out, nil
	}
	rows, err := tx.Query(ctx, `SELECT draft_page_id, twin_page_id, released_version, twin_version, released_title, released_hash, released_at, changed
		FROM page_pairs WHERE draft_page_id = ANY($1) AND pair_id = $2`, drafts, pairID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var draft uuid.UUID
		var pp pagePair
		if err := rows.Scan(&draft, &pp.Twin, &pp.ReleasedVersion, &pp.TwinVersion, &pp.ReleasedTitle, &pp.ReleasedHash, &pp.ReleasedAt, &pp.Changed); err != nil {
			return nil, err
		}
		out[draft] = &pp
	}
	return out, rows.Err()
}
