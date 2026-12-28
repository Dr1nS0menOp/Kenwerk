// SPDX-License-Identifier: Apache-2.0

package pages

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/attachments"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/comments"
	"github.com/kenwerk/kenwerk/internal/document"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/ids"
	"github.com/kenwerk/kenwerk/internal/outbox"
	"github.com/kenwerk/kenwerk/internal/search"
	"github.com/kenwerk/kenwerk/internal/tasks"
)

// WriteTwins is WriteTwin for many twins, set by set (spec 122, M5). A write that needs more than
// the common case goes through WriteTwin by itself: one with no version, one that moves its twin,
// one on a controlled page or a template, one whose labels touch an exempt label, and a twin
// named twice. The rest are written together, in a few statements for the whole set, with the
// same rows, audit and events as WriteTwin writes for each. Writes land in the order given: those
// before a write that goes alone are written together first. It returns the twins as written, in
// the order given.
func (s *Service) WriteTwins(ctx context.Context, tx pgx.Tx, c identity.Caller, list []TwinWrite) ([]Page, error) {
	if len(list) == 0 {
		return nil, nil
	}
	set, err := s.loadTwinSet(ctx, tx, list)
	if err != nil {
		return nil, err
	}
	written := map[uuid.UUID]Page{}
	var together []twinItem
	for _, it := range set {
		if !it.alone {
			together = append(together, it)
			continue
		}
		if err := s.writeTwinsTogether(ctx, tx, c, together, written); err != nil {
			return nil, err
		}
		together = nil
		p, err := s.WriteTwin(ctx, tx, c, it.write)
		if err != nil {
			return nil, err
		}
		written[it.write.ID] = p
	}
	if err := s.writeTwinsTogether(ctx, tx, c, together, written); err != nil {
		return nil, err
	}
	out := make([]Page, 0, len(list))
	for _, w := range list {
		out = append(out, written[w.ID])
	}
	return out, nil
}

// twinItem is one write of WriteTwins with what it found of its twin.
type twinItem struct {
	write TwinWrite
	page  Page
	// alone says the write goes through WriteTwin by itself.
	alone  bool
	doc    document.Node
	number int
	raw    string
}

// loadTwinSet reads the twins of a set, takes the locks WriteTwin takes, and says which writes go
// alone.
func (s *Service) loadTwinSet(ctx context.Context, tx pgx.Tx, list []TwinWrite) ([]twinItem, error) {
	twinIDs := make([]uuid.UUID, 0, len(list))
	for _, w := range list {
		twinIDs = append(twinIDs, w.ID)
	}
	found, err := loadMany(ctx, tx, twinIDs)
	if err != nil {
		return nil, err
	}
	if err := lockTreesOf(ctx, tx, found); err != nil {
		return nil, err
	}
	controlled, err := lockedControls(ctx, tx, twinIDs)
	if err != nil {
		return nil, err
	}
	seen := map[uuid.UUID]int{}
	for _, w := range list {
		seen[w.ID]++
	}
	set := make([]twinItem, 0, len(list))
	for _, w := range list {
		p, ok := found[w.ID]
		if !ok {
			return nil, errTwinGone
		}
		set = append(set, twinItem{write: w, page: p, alone: writeGoesAlone(w, p, seen[w.ID] > 1, controlled[w.ID])})
	}
	return set, s.markExemptAlone(ctx, tx, set)
}

// writeGoesAlone says a write needs WriteTwin by itself: it has no version, names its twin
// twice, moves it, or writes a controlled page or a template.
func writeGoesAlone(w TwinWrite, p Page, twice, controlled bool) bool {
	return w.Version == nil || twice || !sameParent(p.ParentID, w.Parent) || controlled || p.Kind == KindTemplate
}

// lockTreesOf takes the tree lock of each space the pages are in, in the order of the spaces, so
// two sets never take them in opposite orders.
func lockTreesOf(ctx context.Context, tx pgx.Tx, found map[uuid.UUID]Page) error {
	var spaceIDs []uuid.UUID
	for _, p := range found {
		if !slices.Contains(spaceIDs, p.SpaceID) {
			spaceIDs = append(spaceIDs, p.SpaceID)
		}
	}
	slices.SortFunc(spaceIDs, func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) })
	for _, id := range spaceIDs {
		if err := lockTree(ctx, tx, id); err != nil {
			return err
		}
	}
	return nil
}

// markExemptAlone sends alone the writes whose labels put on or take off an exempt label of the
// space workflow, which asks for a right and is audited (DOC-402).
func (s *Service) markExemptAlone(ctx context.Context, tx pgx.Tx, set []twinItem) error {
	var changing []int
	var ids []uuid.UUID
	for i, it := range set {
		if !it.alone && !it.write.Same {
			changing, ids = append(changing, i), append(ids, it.write.ID)
		}
	}
	if len(changing) == 0 {
		return nil
	}
	held, err := labelsOfMany(ctx, tx, ids)
	if err != nil {
		return err
	}
	exemptBySpace := map[uuid.UUID][]string{}
	for _, i := range changing {
		it := set[i]
		exempt, err := exemptOfSpace(ctx, tx, exemptBySpace, it.page.SpaceID)
		if err != nil {
			return err
		}
		if slices.ContainsFunc(changedLabels(held[it.write.ID], it.write.Labels), func(l string) bool { return slices.Contains(exempt, l) }) {
			set[i].alone = true
		}
	}
	return nil
}

// exemptOfSpace is exemptLabelsOf, read once per space of a set.
func exemptOfSpace(ctx context.Context, tx pgx.Tx, known map[uuid.UUID][]string, spaceID uuid.UUID) ([]string, error) {
	if exempt, ok := known[spaceID]; ok {
		return exempt, nil
	}
	exempt, err := exemptLabelsOf(ctx, tx, spaceID)
	if err != nil {
		return nil, err
	}
	known[spaceID] = exempt
	return exempt, nil
}

// errTwinGone is a twin that a write names and that is not there: the caller read it in the
// same transaction, so this cannot happen.
var errTwinGone = errors.New("pages: a twin of a release is gone")

func loadMany(ctx context.Context, tx pgx.Tx, list []uuid.UUID) (map[uuid.UUID]Page, error) {
	rows, err := tx.Query(ctx, "SELECT "+pageColumns+" FROM pages WHERE id = ANY($1)", list)
	if err != nil {
		return nil, err
	}
	found, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Page, error) { return scanPage(r) })
	if err != nil {
		return nil, err
	}
	out := map[uuid.UUID]Page{}
	for _, p := range found {
		out[p.ID] = p
	}
	return out, nil
}

// lockedControls locks the control rows of pages, as lockControl does for one, and says which
// pages have one.
func lockedControls(ctx context.Context, tx pgx.Tx, list []uuid.UUID) (map[uuid.UUID]bool, error) {
	rows, err := tx.Query(ctx, "SELECT page_id FROM page_control WHERE page_id = ANY($1) ORDER BY page_id FOR UPDATE", list)
	if err != nil {
		return nil, err
	}
	held, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return nil, err
	}
	out := map[uuid.UUID]bool{}
	for _, id := range held {
		out[id] = true
	}
	return out, nil
}

func labelsOfMany(ctx context.Context, q pgx.Tx, list []uuid.UUID) (map[uuid.UUID][]string, error) {
	out := map[uuid.UUID][]string{}
	for _, id := range list {
		out[id] = []string{}
	}
	rows, err := q.Query(ctx, "SELECT page_id, label FROM page_labels WHERE page_id = ANY($1) ORDER BY page_id, label", list)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var label string
		if err := rows.Scan(&id, &label); err != nil {
			return nil, err
		}
		out[id] = append(out[id], label)
	}
	return out, rows.Err()
}

// writeTwinsTogether writes the common case of WriteTwin for a set: the look and the labels, and
// a released version that becomes current (appendVersion and makeCurrent).
func (s *Service) writeTwinsTogether(ctx context.Context, tx pgx.Tx, c identity.Caller, set []twinItem, written map[uuid.UUID]Page) error {
	if len(set) == 0 {
		return nil
	}
	if err := s.writeLooks(ctx, tx, c, set); err != nil {
		return err
	}
	if err := s.prepareVersions(ctx, tx, set); err != nil {
		return err
	}
	if err := s.insertVersions(ctx, tx, c, set); err != nil {
		return err
	}
	made, err := makeCurrentMany(ctx, tx, c, set)
	if err != nil {
		return err
	}
	for _, p := range made {
		written[p.ID] = p
	}
	return s.followCurrent(ctx, tx, c, set, made)
}

// writeLooks writes the look and the labels of the twins that are new or whose look or labels
// changed (PUB-303, PUB-304), as setReleasedLabels does for one.
func (s *Service) writeLooks(ctx context.Context, tx pgx.Tx, c identity.Caller, set []twinItem) error {
	var twinIDs, labelPages []uuid.UUID
	var headers []*uuid.UUID
	var emojis, languages []string
	var fullWidths []bool
	var positions []int
	var labels []string
	for _, it := range set {
		if it.write.Same {
			continue
		}
		id, l := it.write.ID, it.write.Look
		twinIDs, headers = append(twinIDs, id), append(headers, l.HeaderAttachmentID)
		emojis, languages, fullWidths, positions = append(emojis, l.Emoji), append(languages, l.Language), append(fullWidths, l.FullWidth),
			append(positions, l.HeaderPosition)
		for _, label := range it.write.Labels {
			labelPages, labels = append(labelPages, id), append(labels, label)
		}
	}
	if len(twinIDs) == 0 {
		return nil
	}
	if _, err := tx.Exec(ctx, `UPDATE pages p SET emoji = l.emoji, full_width = l.full_width, header_attachment_id = l.header,
			header_position = l.header_position, language = l.language
		FROM unnest($1::uuid[], $2::text[], $3::bool[], $4::uuid[], $5::int[], $6::text[])
			AS l(twin, emoji, full_width, header, header_position, language)
		WHERE p.id = l.twin`, twinIDs, emojis, fullWidths, headers, positions, languages); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM page_labels pl WHERE pl.page_id = ANY($1)
		AND NOT EXISTS (SELECT 1 FROM unnest($2::uuid[], $3::text[]) AS k(page_id, label) WHERE k.page_id = pl.page_id AND k.label = pl.label)`,
		twinIDs, labelPages, labels); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO page_labels (page_id, label, created_by) SELECT k.page_id, k.label, $3
		FROM unnest($1::uuid[], $2::text[]) AS k(page_id, label) ON CONFLICT DO NOTHING`, labelPages, labels, c.UserID)
	return err
}

// prepareVersions checks each document as appendVersion does, gives its tasks ids, and finds
// the number of its version.
func (s *Service) prepareVersions(ctx context.Context, tx pgx.Tx, set []twinItem) error {
	docs := make([]tasks.PageDocument, 0, len(set))
	for i := range set {
		set[i].doc = set[i].write.Version.Doc
		if document.HasProposals(set[i].doc) {
			return errVersionWithProposal
		}
		if err := checkDocumentKind(set[i].page.Kind, set[i].doc); err != nil {
			return err
		}
		docs = append(docs, tasks.PageDocument{PageID: set[i].page.ID, Doc: &set[i].doc})
	}
	if err := tasks.AssignIDsMany(ctx, tx, docs); err != nil {
		return err
	}
	for i := range set {
		raw, err := document.Marshal(set[i].doc)
		if err != nil {
			return err
		}
		set[i].raw = string(raw)
	}
	numbers, err := nextVersionNumbers(ctx, tx, set)
	if err != nil {
		return err
	}
	for i := range set {
		set[i].number = numbers[set[i].page.ID]
	}
	return nil
}

// nextVersionNumbers is the number the next version of each twin takes, as appendVersion finds
// it: past the current one, every stored one and every removed one.
func nextVersionNumbers(ctx context.Context, tx pgx.Tx, set []twinItem) (map[uuid.UUID]int, error) {
	twinIDs := make([]uuid.UUID, 0, len(set))
	currents := make([]int, 0, len(set))
	for _, it := range set {
		twinIDs, currents = append(twinIDs, it.page.ID), append(currents, it.page.CurrentVersion)
	}
	rows, err := tx.Query(ctx, `SELECT t.id, GREATEST(t.current, (SELECT max(number) FROM page_versions WHERE page_id = t.id),
			(SELECT max(number) FROM removed_versions WHERE page_id = t.id)) + 1
		FROM unnest($1::uuid[], $2::int[]) AS t(id, current)`, twinIDs, currents)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	numbers := map[uuid.UUID]int{}
	for rows.Next() {
		var id uuid.UUID
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		numbers[id] = n
	}
	return numbers, rows.Err()
}

// insertVersions writes the released versions, and the files each shows (appendVersion).
func (s *Service) insertVersions(ctx context.Context, tx pgx.Tx, c identity.Caller, set []twinItem) error {
	versionIDs := make([]uuid.UUID, 0, len(set))
	twinIDs := make([]uuid.UUID, 0, len(set))
	numbers := make([]int, 0, len(set))
	titles := make([]string, 0, len(set))
	raws := make([]string, 0, len(set))
	summaries := make([]string, 0, len(set))
	silent := make([]bool, 0, len(set))
	used := make([]attachments.VersionDocument, 0, len(set))
	for _, it := range set {
		v := it.write.Version
		versionIDs, twinIDs, numbers = append(versionIDs, ids.New()), append(twinIDs, it.page.ID), append(numbers, it.number)
		titles, raws, summaries, silent = append(titles, v.Title), append(raws, it.raw), append(summaries, v.Summary), append(silent, v.Silent)
		used = append(used, attachments.VersionDocument{PageVersion: attachments.PageVersion{PageID: it.page.ID, Version: it.number}, Doc: it.doc})
	}
	if _, err := tx.Exec(ctx, `INSERT INTO page_versions (id, origin_instance_id, page_id, number, title, document, schema_version, author_id,
			summary, restored_from, silent)
		SELECT v.id, $2, v.page_id, v.number, v.title, v.document::jsonb, $3, $4, v.summary, NULL, v.silent
		FROM unnest($1::uuid[], $5::uuid[], $6::int[], $7::text[], $8::text[], $9::text[], $10::bool[]) WITH ORDINALITY
			AS v(id, page_id, number, title, document, summary, silent, ord)
		ORDER BY v.ord`,
		versionIDs, s.instanceID, document.SchemaVersion, c.UserID, twinIDs, numbers, titles, raws, summaries, silent); err != nil {
		return err
	}
	return attachments.RecordUseMany(ctx, tx, used)
}

// makeCurrentMany makes the released versions current, as makeCurrent does for one: the review
// date of a twin published the first time, and the page row.
func makeCurrentMany(ctx context.Context, tx pgx.Tx, c identity.Caller, set []twinItem) ([]Page, error) {
	var unpublished []uuid.UUID
	twinIDs := make([]uuid.UUID, 0, len(set))
	numbers := make([]int, 0, len(set))
	titles := make([]string, 0, len(set))
	for _, it := range set {
		if it.page.PublishedAt == nil {
			unpublished = append(unpublished, it.page.ID)
		}
		twinIDs, numbers, titles = append(twinIDs, it.page.ID), append(numbers, it.number), append(titles, it.write.Version.Title)
	}
	if len(unpublished) > 0 {
		if _, err := tx.Exec(ctx, `UPDATE pages p SET review_on = (now() + make_interval(months => s.review_months))::date
			FROM spaces s WHERE p.id = ANY($1) AND s.id = p.space_id AND p.review_on IS NULL AND s.review_months > 0`, unpublished); err != nil {
			return nil, err
		}
	}
	rows, err := tx.Query(ctx, `UPDATE pages SET current_version = v.made_number, title = v.made_title, status = 'published', updated_by = $4,
			updated_at = now(), published_at = COALESCE(published_at, now())
		FROM unnest($1::uuid[], $2::int[], $3::text[]) AS v(made_id, made_number, made_title)
		WHERE id = v.made_id AND status <> 'trashed' RETURNING `+pageColumns, twinIDs, numbers, titles, c.UserID)
	if err != nil {
		return nil, err
	}
	found, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Page, error) { return scanPage(r) })
	if err != nil {
		return nil, err
	}
	if len(found) != len(set) {
		return nil, errTwinGone
	}
	byID := map[uuid.UUID]Page{}
	for _, p := range found {
		byID[p.ID] = p
	}
	out := make([]Page, 0, len(set))
	for _, it := range set {
		out = append(out, byID[it.page.ID])
	}
	return out, nil
}

// followCurrent brings what follows the current version of each twin along, as makeCurrent does:
// search, links, blocks, mentions, tasks and comments, and tells of each version.
func (s *Service) followCurrent(ctx context.Context, tx pgx.Tx, c identity.Caller, set []twinItem, made []Page) error {
	twinIDs := make([]uuid.UUID, 0, len(set))
	docs := map[uuid.UUID]document.Node{}
	for _, it := range set {
		twinIDs = append(twinIDs, it.page.ID)
		docs[it.page.ID] = it.doc
	}
	if err := indexCurrent(ctx, tx, set, twinIDs); err != nil {
		return err
	}
	if err := syncLinksMany(ctx, tx, set); err != nil {
		return err
	}
	if err := syncBlocksMany(ctx, tx, set); err != nil {
		return err
	}
	mentions, err := syncMentionsMany(ctx, tx, set)
	if err != nil {
		return err
	}
	// A twin keeps no task rows (PUB-817).
	if err := tasks.ClearMany(ctx, tx, twinIDs); err != nil {
		return err
	}
	if err := comments.ReleaseEditorsOnlyMany(ctx, tx, docs); err != nil {
		return err
	}
	// File names and labels were not indexed while the page had no search row yet.
	if err := search.RefreshNamesMany(ctx, tx, twinIDs); err != nil {
		return err
	}
	events, sent := publishedEvents(c, set, made, mentions)
	if err := audit.RecordMany(ctx, tx, events); err != nil {
		return err
	}
	return outbox.EnqueueMany(ctx, tx, sent)
}

// indexCurrent puts the current version of each twin in search, as makeCurrent does.
func indexCurrent(ctx context.Context, tx pgx.Tx, set []twinItem, twinIDs []uuid.UUID) error {
	entries := make([]search.Entry, 0, len(set))
	for _, it := range set {
		entries = append(entries, search.Entry{PageID: it.page.ID, Title: it.write.Version.Title, Body: document.Text(it.doc)})
	}
	if err := search.IndexMany(ctx, tx, entries); err != nil {
		return err
	}
	// What readers see is now the newest version, so search needs no second entry (DOC-1302).
	return search.DropWorkingMany(ctx, tx, twinIDs)
}

// publishedEvents builds the page.published of each twin, as makeCurrent does.
func publishedEvents(c identity.Caller, set []twinItem, made []Page, mentions map[uuid.UUID]mentionsOf) ([]audit.Event, []outbox.Event) {
	events := make([]audit.Event, 0, len(set))
	sent := make([]outbox.Event, 0, len(set))
	for i, it := range set {
		v := it.write.Version
		in := current{number: it.number, title: v.Title, doc: it.doc, author: c.UserID,
			version: newVersion{Title: v.Title, Doc: it.doc, Author: c.UserID, Summary: v.Summary, Silent: v.Silent, Released: true, Run: v.Run}}
		m := mentions[it.page.ID]
		details, payload := publishedEvent(in, it.page.CurrentVersion == 0, told{mentions: m.people, groups: m.groups, assigned: []uuid.UUID{}})
		e, out := pageEvent(c, "page.published", made[i], details, payload)
		events, sent = append(events, e), append(sent, out)
	}
	return events, sent
}

// syncLinksMany is syncLinks for a set.
func syncLinksMany(ctx context.Context, tx pgx.Tx, set []twinItem) error {
	twinIDs := make([]uuid.UUID, 0, len(set))
	var sources, targets, holders []uuid.UUID
	var titles []string
	for _, it := range set {
		twinIDs = append(twinIDs, it.page.ID)
		for _, target := range document.LinkedPages(it.doc) {
			sources, targets = append(sources, it.page.ID), append(targets, target)
		}
		for _, title := range document.Placeholders(it.doc) {
			holders, titles = append(holders, it.page.ID), append(titles, title)
		}
	}
	if _, err := tx.Exec(ctx, "DELETE FROM page_links WHERE source_id = ANY($1)", twinIDs); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO page_links (source_id, target_id) SELECT * FROM unnest($1::uuid[], $2::uuid[])`, sources, targets); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM page_placeholders h WHERE h.source_id = ANY($1)
		AND NOT EXISTS (SELECT 1 FROM unnest($2::uuid[], $3::text[]) AS k(source_id, title) WHERE k.source_id = h.source_id AND k.title = h.title)`,
		twinIDs, holders, titles); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO page_placeholders (source_id, title) SELECT * FROM unnest($1::uuid[], $2::text[]) ON CONFLICT DO NOTHING`,
		holders, titles)
	return err
}

// blockRows are the rows syncBlocks writes, for a set.
type blockRows struct {
	factPages                  []uuid.UUID
	factIDs, factKeys, factTxt []string
	factPositions              []int
	factDates                  []*time.Time
	factNumbers                []*float64
	decisionPages              []uuid.UUID
	decisionPositions          []int
	decisionTexts              []string
	includeSources             []uuid.UUID
	includeTargets             []uuid.UUID
	includeNames               []string
}

func (b *blockRows) add(pageID uuid.UUID, doc document.Node) {
	for i, f := range document.Facts(doc) {
		b.factPages, b.factIDs, b.factKeys, b.factTxt = append(b.factPages, pageID), append(b.factIDs, f.FactsID), append(b.factKeys, f.Key), append(b.factTxt, f.Text)
		b.factPositions, b.factDates, b.factNumbers = append(b.factPositions, i), append(b.factDates, f.Date), append(b.factNumbers, f.Number)
	}
	for i, text := range document.Decisions(doc) {
		b.decisionPages, b.decisionPositions, b.decisionTexts = append(b.decisionPages, pageID), append(b.decisionPositions, i), append(b.decisionTexts, text)
	}
	for _, in := range document.Includes(doc) {
		b.includeSources, b.includeTargets, b.includeNames = append(b.includeSources, pageID), append(b.includeTargets, in.Page), append(b.includeNames, in.Name)
	}
}

// syncBlocksMany is syncBlocks for a set.
func syncBlocksMany(ctx context.Context, tx pgx.Tx, set []twinItem) error {
	twinIDs := make([]uuid.UUID, 0, len(set))
	var b blockRows
	for _, it := range set {
		twinIDs = append(twinIDs, it.page.ID)
		b.add(it.page.ID, it.doc)
	}
	for _, table := range []string{
		"DELETE FROM page_facts WHERE page_id = ANY($1)",
		"DELETE FROM page_decisions WHERE page_id = ANY($1)",
		"DELETE FROM page_includes WHERE source_id = ANY($1)",
	} {
		if _, err := tx.Exec(ctx, table, twinIDs); err != nil {
			return err
		}
	}
	if len(b.factPages) > 0 {
		if _, err := tx.Exec(ctx, `INSERT INTO page_facts (page_id, facts_id, key, position, value, value_date, value_num)
			SELECT * FROM unnest($1::uuid[], $2::text[], $3::text[], $4::int[], $5::text[], $6::date[], $7::float8[])`,
			b.factPages, b.factIDs, b.factKeys, b.factPositions, b.factTxt, b.factDates, b.factNumbers); err != nil {
			return err
		}
	}
	if len(b.decisionPages) > 0 {
		if _, err := tx.Exec(ctx, `INSERT INTO page_decisions (page_id, position, text) SELECT * FROM unnest($1::uuid[], $2::int[], $3::text[])`,
			b.decisionPages, b.decisionPositions, b.decisionTexts); err != nil {
			return err
		}
	}
	if len(b.includeSources) > 0 {
		if _, err := tx.Exec(ctx, `INSERT INTO page_includes (source_id, target_id, name) SELECT * FROM unnest($1::uuid[], $2::uuid[], $3::text[])
			ON CONFLICT DO NOTHING`, b.includeSources, b.includeTargets, b.includeNames); err != nil {
			return err
		}
	}
	return nil
}

// syncMentionsMany is syncMentions for a set.
func syncMentionsMany(ctx context.Context, tx pgx.Tx, set []twinItem) (map[uuid.UUID]mentionsOf, error) {
	twinIDs := make([]uuid.UUID, 0, len(set))
	for _, it := range set {
		twinIDs = append(twinIDs, it.page.ID)
	}
	rows, err := tx.Query(ctx, "SELECT page_id, user_id FROM page_mentions WHERE page_id = ANY($1)", twinIDs)
	if err != nil {
		return nil, err
	}
	before := map[uuid.UUID][]uuid.UUID{}
	for rows.Next() {
		var page, person uuid.UUID
		if err := rows.Scan(&page, &person); err != nil {
			rows.Close()
			return nil, err
		}
		before[page] = append(before[page], person)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := map[uuid.UUID]mentionsOf{}
	var pagesOf, people []uuid.UUID
	for _, it := range set {
		m := newMentions(before[it.page.ID], it.doc)
		out[it.page.ID] = m
		for _, id := range m.stored {
			pagesOf, people = append(pagesOf, it.page.ID), append(people, id)
		}
	}
	if _, err := tx.Exec(ctx, "DELETE FROM page_mentions WHERE page_id = ANY($1)", twinIDs); err != nil {
		return nil, err
	}
	_, err = tx.Exec(ctx, "INSERT INTO page_mentions (page_id, user_id) SELECT * FROM unnest($1::uuid[], $2::uuid[])", pagesOf, people)
	return out, err
}
