// SPDX-License-Identifier: Apache-2.0

package pages

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/collab"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/document"
	"github.com/kenwerk/kenwerk/internal/features"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/permissions"
	"github.com/kenwerk/kenwerk/internal/proposals"
	"github.com/kenwerk/kenwerk/internal/tasks"
)

// Suggest mode where the editing service is not installed (spec 105, section 2.12): publishing
// also shares the proposals of a text, and people take turns on the text they share.

// codeProposalsConflict is the answer to someone whose draft is older than the shared proposals.
const codeProposalsConflict = "proposals_conflict"

// ShareInput is what an editor that knows shared proposals sends along with a publish.
type ShareInput struct {
	// Generation is that of the shared text the editor started from, 0 when it had none.
	Generation int
	// Over is the generation the person was shown when they chose to publish over it, or nil. A
	// choice made about one text is not a choice about the next, so it names which.
	Over *int
	// Only says the person was promised that the published page does not change.
	Only bool
	// Decisions are what the person decided in this text about the shared proposals.
	Decisions proposals.Decisions
}

// sharing is one publish on its way through the shared proposals of its page.
type sharing struct {
	ShareInput
	caller identity.Caller
	pageID uuid.UUID
	// working is the text of the person, with its proposals, and mine the wording of each.
	working document.Node
	mine    map[uuid.UUID]string
	// shared is the shared text under its lock, held what it holds, and theirs the wording of each.
	shared currentShared
	held   []document.Proposal
	theirs map[uuid.UUID]string
	// standings are those of every proposal the shared text holds, or the person's text or decisions
	// name.
	standings map[uuid.UUID]proposals.Standing
	// byServer says that the server applied the decisions, so every one of them has to hold, and
	// recorded is what it wrote of them, which nobody was told yet.
	byServer bool
	recorded *proposals.Recorded
}

// currentShared is the shared text of a page as it counts now, without what was decided since it was
// written.
type currentShared struct {
	proposals.SharedText
	// leftBehind says that it is what the editing service left, so sharing takes that over.
	leftBehind bool
	// alsoTyped says that the editing service left open proposals which this text does not hold. They
	// are what the next person starts from once those of this text are decided (D82).
	alsoTyped bool
}

// together says whether people edit pages through the editing service.
func (s *Service) together() bool { return s.sharedDrafts != nil && s.sharedDrafts.Installed() }

// requireTurns refuses a share while people do not take turns: the part is off, or the editing service
// is there.
func (s *Service) requireTurns(ctx context.Context, q db.Querier) error {
	on, err := s.features.ExperimentalOn(ctx, q, features.ExperimentalSuggestMode)
	if err != nil {
		return err
	}
	if !on {
		return apperr.Conflict("suggest_mode_off", "Suggest mode was turned off. Your text is kept; reload the page to go on.")
	}
	if s.together() {
		return apperr.Conflict("edited_together", "This page is now edited together. Your text is kept; reload the page to go on.")
	}
	return nil
}

// openSharing takes the shared text of the page for this publish; the row of the page is locked, which
// keeps every other publish and share of the page waiting. It is nil for a publish that says nothing
// of proposals, which leaves the shared text as it is (D25).
func (s *Service) openSharing(ctx context.Context, tx pgx.Tx, w *publishing) (*sharing, error) {
	if w.Proposals == nil {
		return nil, nil
	}
	if err := s.requireTurns(ctx, tx); err != nil {
		return nil, err
	}
	if s.sharedDrafts != nil {
		// A store of a node that has the editing service locks its shared draft first, and this publish
		// may remove that draft at its end.
		if _, _, err := s.sharedDrafts.LockDraft(ctx, tx, w.pageID); err != nil {
			return nil, err
		}
	}
	stored, err := proposals.LockShared(ctx, tx, w.pageID)
	if err != nil {
		return nil, err
	}
	h := &sharing{ShareInput: *w.Proposals, caller: w.caller, pageID: w.pageID, working: w.working}
	if h.shared, err = s.currentShared(ctx, tx, w.pageID, stored); err != nil {
		return nil, err
	}
	return h, h.compare(ctx, tx)
}

// compare reads what the two texts hold and where each of those proposals stands.
func (h *sharing) compare(ctx context.Context, q db.Querier) error {
	shared, err := h.shared.Text()
	if err != nil {
		return err
	}
	h.held = document.Proposals(shared)
	if h.theirs, err = document.Wordings(shared); err != nil {
		return err
	}
	if h.mine, err = document.Wordings(h.working); err != nil {
		return err
	}
	named := slices.Concat(h.Decisions.Accept, h.Decisions.Reject, h.Decisions.Withdraw,
		slices.Collect(maps.Keys(h.mine)), slices.Collect(maps.Keys(h.theirs)))
	h.standings, err = proposals.Standings(ctx, q, h.pageID, named)
	return err
}

// currentShared gives the shared text of a page as it counts now: stored, or, when nothing is shared,
// what the editing service left behind.
func (s *Service) currentShared(ctx context.Context, q db.Querier, pageID uuid.UUID, stored proposals.SharedText) (currentShared, error) {
	now := currentShared{SharedText: stored}
	var left proposals.SharedText
	found := false
	var err error
	if s.sharedDrafts != nil {
		if left, found, err = s.sharedDrafts.LeftBehind(ctx, q, pageID); err != nil {
			return now, err
		}
	}
	if found && stored.Document != nil {
		now.alsoTyped, err = holdsOtherOpen(ctx, q, pageID, left, stored)
		if err != nil {
			return now, err
		}
	}
	if found && stored.Document == nil {
		left.Generation = max(left.Generation, stored.Generation+1)
		now.SharedText, now.leftBehind = left, true
	}
	now.Document, err = withoutDecided(ctx, q, pageID, now.SharedText)
	return now, err
}

// holdsOtherOpen says whether a text holds an open proposal that another lacks.
func holdsOtherOpen(ctx context.Context, q db.Querier, pageID uuid.UUID, text, other proposals.SharedText) (bool, error) {
	in, err := text.Proposals()
	if err != nil {
		return false, err
	}
	known, err := other.Proposals()
	if err != nil {
		return false, err
	}
	only := []uuid.UUID{}
	for _, p := range in {
		if !slices.ContainsFunc(known, func(k document.Proposal) bool { return k.ID == p.ID }) {
			only = append(only, p.ID)
		}
	}
	standings, err := proposals.Standings(ctx, q, pageID, only)
	for _, standing := range standings {
		if standing.Open {
			return true, err
		}
	}
	return false, err
}

// withoutDecided is the document of a shared text with every proposal settled that is no longer open:
// with the editing service there, people decide the proposals of a shared text one by one.
func withoutDecided(ctx context.Context, q db.Querier, pageID uuid.UUID, shared proposals.SharedText) (json.RawMessage, error) {
	text, err := shared.Text()
	if err != nil || shared.Document == nil {
		return nil, err
	}
	ids := []uuid.UUID{}
	for _, p := range document.Proposals(text) {
		ids = append(ids, p.ID)
	}
	standings, err := proposals.Standings(ctx, q, pageID, ids)
	if err != nil {
		return nil, err
	}
	return document.Marshal(proposals.Settle(text, uuid.Nil, standings))
}

// decidedHere says whether the person decided a proposal in their text.
func (h *sharing) decidedHere(id uuid.UUID) bool {
	return slices.Contains(h.Decisions.Accept, id) || slices.Contains(h.Decisions.Reject, id) || slices.Contains(h.Decisions.Withdraw, id)
}

// changedSince says whether a shared proposal got the words it has after the person's text started, so
// they never saw them. The editing service keeps no generations, so after it every one may have changed.
func (h *sharing) changedSince(id uuid.UUID) bool {
	if h.Generation == h.shared.Generation {
		return false
	}
	in := h.standings[id].SharedIn
	return h.shared.leftBehind || in == nil || *in > h.Generation || h.Generation > h.shared.Generation
}

// atStake says whether sharing this text would take a shared proposal away, or put it back to an older
// wording, without the person having decided about the words it has now (D77). What they changed in
// words they saw, and what they took back of their own, is theirs to do.
func (h *sharing) atStake(p document.Proposal) bool {
	mine, kept := h.mine[p.ID]
	if kept && mine == h.theirs[p.ID] {
		return false
	}
	if h.changedSince(p.ID) {
		return true
	}
	return !kept && !h.decidedHere(p.ID) && p.By != h.caller.UserID
}

// putBack are the proposals of others that this text still holds, in older words than they have now.
func (h *sharing) putBack() []uuid.UUID {
	var ids []uuid.UUID
	for _, p := range h.held {
		if _, kept := h.mine[p.ID]; kept && p.By != h.caller.UserID && h.atStake(p) {
			ids = append(ids, p.ID)
		}
	}
	return ids
}

// leftOut counts, for each author, the shared proposals that are at stake, in the order the text has
// them.
func (h *sharing) leftOut() (authors []uuid.UUID, counts map[uuid.UUID]int) {
	counts = map[uuid.UUID]int{}
	for _, p := range h.held {
		if !h.atStake(p) {
			continue
		}
		if counts[p.By] == 0 {
			authors = append(authors, p.By)
		}
		counts[p.By]++
	}
	return authors, counts
}

// settledSince counts the proposals this text holds, or decides, that are no longer open: others
// decided them since the person started. An id the index never saw is a proposal of this text, and a
// decision the person already shared is not news to them when they send it again.
func (h *sharing) settledSince() int {
	n := 0
	for id, standing := range h.standings {
		_, inText := h.mine[id]
		again := !inText && standing.DecidedBy == h.caller.UserID && standing.Accepted == slices.Contains(h.Decisions.Accept, id)
		if !standing.Open && !again {
			n++
		}
	}
	return n
}

// HoldsUnpublished says whether a shared text, without its proposals, differs from the version it is
// on. That is what the server accepted and nobody published: a share without a version leaves nothing
// else. It goes by the text and not by when a version was made, because a rename, a tick or
// a restored version is made without looking at the shared text (D121).
func HoldsUnpublished(ctx context.Context, q db.Querier, pageID uuid.UUID, shared proposals.SharedText) (bool, error) {
	if shared.Document == nil {
		return false, nil
	}
	text, err := shared.Text()
	if err != nil {
		return false, err
	}
	same, err := sameAsVersion(ctx, q, pageID, shared.BaseVersion, shared.Title, text)
	return !same, err
}

// refuseStale tells a person what publishing their text would do to the proposals of others, unless
// they chose that for exactly the shared text of now.
func (h *sharing) refuseStale(ctx context.Context, q db.Querier, versionChanged bool) error {
	if h.replaces() {
		return nil
	}
	authors, counts := h.leftOut()
	settled := h.settledSince()
	unpublished := false
	if h.Generation != h.shared.Generation {
		// The person's text can be from before a proposal that was made and accepted since.
		var err error
		if unpublished, err = HoldsUnpublished(ctx, q, h.pageID, h.shared.SharedText); err != nil {
			return err
		}
	}
	if len(authors) == 0 && settled == 0 && !unpublished {
		return nil // nothing anyone shared or decided is at stake
	}
	names, err := identity.DisplayNames(ctx, q, authors)
	if err != nil {
		return err
	}
	fields := []apperr.FieldProblem{{Field: "proposals", Problem: "changed", Params: map[string]string{
		"generation": strconv.Itoa(h.shared.Generation), "settled": strconv.Itoa(settled),
		"since":           strconv.FormatBool(h.Generation != h.shared.Generation),
		"version_changed": strconv.FormatBool(versionChanged), "typed_together": strconv.FormatBool(h.shared.leftBehind),
		"unpublished": strconv.FormatBool(unpublished)}}}
	for _, author := range authors {
		count := strconv.Itoa(counts[author])
		fields = append(fields, apperr.FieldProblem{Field: "author", Problem: "left_out",
			Params: map[string]string{"name": names[author], "count": count}, Message: names[author] + ": " + count})
	}
	refusal := apperr.Conflict(codeProposalsConflict, "This text leaves out proposals of others, or holds some that were decided since.")
	refusal.Fields = fields
	return refusal
}

// replaces says whether the person chose to put their text in the place of the shared text of now.
func (h *sharing) replaces() bool { return h.Over != nil && *h.Over == h.shared.Generation }

// prepare makes the text ready to be shared and gives the publish what of it readers get. Both come
// from one text with its tasks named, so a task has one id in the version and in the shared text.
func (h *sharing) prepare(ctx context.Context, tx pgx.Tx, w *publishing) error {
	if h.replaces() {
		if err := h.settleMine(); err != nil {
			return err
		}
	}
	h.working = document.WithoutInstructions(h.working)
	if err := w.reads(h.working); err != nil {
		return err
	}
	if err := tasks.AssignIDs(ctx, tx, h.pageID, &h.working); err != nil {
		return err
	}
	var err error
	w.doc, err = document.ForPublish(h.working)
	return err
}

// settleMine ends in the person's text what others decided since. What is left passes the working gate
// again, because a decision can take away the block that another proposal needs beside it.
func (h *sharing) settleMine() error {
	raw, err := document.Marshal(proposals.Settle(h.working, h.caller.UserID, h.standings))
	if err != nil {
		return err
	}
	h.working, err = document.NormalizeWorking(raw)
	return err
}

// onlyShares says whether this publish changes nothing readers see: without its proposals the text
// is that of the version it started from, and there are proposals to share or decisions to keep.
func (h *sharing) onlyShares(ctx context.Context, tx pgx.Tx, w *publishing) (bool, error) {
	something := document.HasProposals(h.working) || h.shared.Document != nil
	if !something || w.SetStage {
		return false, h.keepPromise(false)
	}
	same, err := sameAsVersion(ctx, tx, h.pageID, w.BaseVersion, w.title, w.doc)
	if err != nil {
		return false, err
	}
	return same, h.keepPromise(same)
}

// keepPromise refuses a publish that would change the page for a person who was told it would not.
func (h *sharing) keepPromise(same bool) error {
	if h.Only && !same {
		return apperr.Conflict("not_only_proposals", "This text also changes the published page. Look at it again, then publish.")
	}
	return nil
}

// sameAsVersion says whether a text and title are those of a version of the page.
func sameAsVersion(ctx context.Context, q db.Querier, pageID uuid.UUID, number int, title string, doc document.Node) (bool, error) {
	var versionTitle string
	var raw []byte
	var schema int
	err := q.QueryRow(ctx, "SELECT title, document, schema_version FROM page_versions WHERE page_id = $1 AND number = $2", pageID, number).
		Scan(&versionTitle, &raw, &schema)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if versionTitle != title {
		return false, nil
	}
	if raw, err = document.Upgrade(raw, schema); err != nil {
		return false, err
	}
	version, err := document.Parse(raw)
	if err != nil {
		return false, err
	}
	was, err := comparableText(version)
	if err != nil {
		return false, err
	}
	is, err := comparableText(doc)
	return was == is, err
}

// comparableText writes a text one way, with neighbouring pieces of the same formatting joined as the
// resolver joins them.
func comparableText(n document.Node) (string, error) {
	raw, err := document.Marshal(document.WithoutProposals(n))
	if err != nil {
		return "", err
	}
	return canonicalJSON(raw)
}

// keepShared writes the shared text and lets the index follow it, on the version base. A
// publish with nothing shared before or now writes nothing.
func (s *Service) keepShared(ctx context.Context, tx pgx.Tx, h *sharing, title string, base int) error {
	found := document.Proposals(h.working)
	if len(found) == 0 && h.shared.Document == nil {
		return nil
	}
	if len(found) > proposals.OpenLimit && len(found) > len(h.held) {
		return apperr.Conflict("too_many_proposals", fmt.Sprintf("A page holds at most %d open proposals. Decide some first.", proposals.OpenLimit))
	}
	if err := s.followShared(ctx, tx, h, found); err != nil {
		return err
	}
	next := proposals.SharedText{Generation: h.shared.Generation + 1, BaseVersion: base}
	keep := len(found) > 0
	if !keep && h.byServer {
		// A publish made a version of the rest. Here no version holds what was accepted.
		same, err := sameAsVersion(ctx, tx, h.pageID, base, title, h.working)
		if err != nil {
			return err
		}
		keep = !same
	}
	if keep {
		raw, err := document.Marshal(h.working)
		if err != nil {
			return err
		}
		next.Title, next.Document = title, raw
	}
	if err := proposals.WriteShared(ctx, tx, h.pageID, h.caller.UserID, next); err != nil {
		return err
	}
	if err := h.noteChanged(ctx, tx, next.Generation); err != nil {
		return err
	}
	if h.shared.leftBehind {
		return s.sharedDrafts.TakeOver(ctx, tx, h.pageID)
	}
	return nil
}

// noteChanged records which proposals got new words with this share. The editing service recorded
// nothing, so of the text it left every other proposal counts as changed with that text.
func (h *sharing) noteChanged(ctx context.Context, tx pgx.Tx, generation int) error {
	now, err := document.Wordings(h.working)
	if err != nil {
		return err
	}
	var changed, same []uuid.UUID
	for id, wording := range now {
		if wording == h.theirs[id] {
			same = append(same, id)
		} else {
			changed = append(changed, id)
		}
	}
	if err := proposals.NoteSharedIn(ctx, tx, h.pageID, generation, changed); err != nil || !h.shared.leftBehind {
		return err
	}
	return proposals.NoteSharedIn(ctx, tx, h.pageID, h.shared.Generation, same)
}

// followShared records the person's decisions and corrects the index from their text. A decision about
// words that changed since is not recorded as one about the words of now: that proposal is dropped,
// which the person was told.
func (s *Service) followShared(ctx context.Context, tx pgx.Tx, h *sharing, found []document.Proposal) error {
	// Only what the shared text held and this text no longer does was decided or left out here.
	held, decidable := map[uuid.UUID]bool{}, map[uuid.UUID]bool{}
	for _, p := range h.held {
		held[p.ID], decidable[p.ID] = true, !h.atStake(p)
	}
	for _, p := range found {
		delete(held, p.ID)
		delete(decidable, p.ID)
	}
	gone := func(ids []uuid.UUID) []uuid.UUID {
		return slices.DeleteFunc(slices.Clone(ids), func(id uuid.UUID) bool { return !decidable[id] })
	}
	decided := proposals.Decisions{Accept: gone(h.Decisions.Accept), Reject: gone(h.Decisions.Reject), Withdraw: gone(h.Decisions.Withdraw)}
	touched := slices.Concat(decided.Accept, decided.Reject, decided.Withdraw)
	for _, p := range found {
		touched = append(touched, p.ID)
	}
	if err := s.recordShared(ctx, tx, h, decided, touched); err != nil {
		return err
	}
	err := proposals.Follow(ctx, tx, proposals.Store{PageID: h.pageID, InstanceID: s.instanceID, Found: found,
		Editors: []uuid.UUID{h.caller.UserID}, PartOn: true, By: &h.caller, PutBack: h.putBack(),
		Elsewhere: func(id uuid.UUID) bool { return !held[id] },
		MayEdit: func(ctx context.Context, person uuid.UUID) (bool, error) {
			d, err := s.perms.CheckPage(ctx, tx, person, h.pageID, permissions.PageEdit, uuid.Nil)
			return d.Allowed, err
		}})
	if errors.Is(err, proposals.ErrRefused) {
		return apperr.Invalid("This text names proposals that are not yours and are not shared on this page.")
	}
	return err
}

// recordShared records the decisions made in a text, holding every proposal the text touches first.
func (s *Service) recordShared(ctx context.Context, tx pgx.Tx, h *sharing, decided proposals.Decisions, touched []uuid.UUID) error {
	if h.byServer {
		var err error
		h.recorded, err = proposals.DecideByServer(ctx, tx, h.pageID, h.caller, h.Decisions, touched)
		return err
	}
	if err := proposals.Hold(ctx, tx, h.pageID, touched); err != nil {
		return err
	}
	_, err := proposals.Report(ctx, tx, proposals.ReportInput{PageID: h.pageID, Caller: h.caller, Decisions: decided})
	return err
}

// shareWithVersion shares the proposals of a text whose other changes became a version, and names
// in that version whose accepted proposals it holds.
func (s *Service) shareWithVersion(ctx context.Context, tx pgx.Tx, h *sharing, title string, version int) error {
	if err := s.keepShared(ctx, tx, h, title, version); err != nil {
		return err
	}
	if s.sharedDrafts == nil {
		return nil
	}
	if h.replaces() {
		return h.nameWhatItHolds(ctx, tx, version)
	}
	// What the server accepted before is in this text too.
	return s.sharedDrafts.NameAccepted(ctx, tx, h.caller, h.pageID, version)
}

// nameWhatItHolds names, for a text that was put over the shared one, its publisher and the authors of
// the accepted proposals it held or accepted itself. The other accepted words are gone with the shared
// text, so no later version names their authors either (D124).
func (h *sharing) nameWhatItHolds(ctx context.Context, tx pgx.Tx, version int) error {
	ids := slices.Concat(h.Decisions.Accept, slices.Collect(maps.Keys(h.mine)))
	standings, err := proposals.Standings(ctx, tx, h.pageID, ids)
	if err != nil {
		return err
	}
	people := []uuid.UUID{h.caller.UserID}
	for _, standing := range standings {
		if standing.Accepted && !standing.Open {
			people = append(people, standing.Author)
		}
	}
	return collab.NameAuthors(ctx, tx, h.pageID, version, people)
}

// shareOnly ends a publish that only shares proposals: no version, nothing readers or watchers see.
// The person's draft is in the shared text now, so it goes, with a schedule of theirs to publish it.
func (s *Service) shareOnly(ctx context.Context, tx pgx.Tx, h *sharing, w *publishing) error {
	if err := s.keepShared(ctx, tx, h, w.title, w.BaseVersion); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "DELETE FROM scheduled_publications WHERE page_id = $1 AND user_id = $2", h.pageID, h.caller.UserID); err != nil {
		return err
	}
	return removeDraft(ctx, tx, w.caller, w.pageID, w.Draft)
}

// endDraft ends the draft of a person who published. Proposals their publish did not share, because
// it said nothing of them, are kept (D80): when the text published holds them all, the draft goes on
// from it on the version just made; else the draft stays as it is, on the version it started from. So
// does one that the text published did not start from.
func (s *Service) endDraft(ctx context.Context, tx pgx.Tx, w *publishing, made Page) error {
	if w.Proposals == nil {
		stored, _, err := storedDraftDocument(ctx, tx, w.caller.UserID, w.pageID)
		if err != nil {
			return err
		}
		if !s.together() && !w.Draft.Leave && document.HasProposals(w.working) && holdsAll(w.working, stored) {
			return keepDraft(ctx, tx, w, made)
		}
		if document.HasProposals(stored) {
			return nil
		}
	}
	return removeDraft(ctx, tx, w.caller, w.pageID, w.Draft)
}

// holdsAll says whether a text holds every proposal of another.
func holdsAll(text, other document.Node) bool {
	in := map[uuid.UUID]bool{}
	for _, p := range document.Proposals(text) {
		in[p.ID] = true
	}
	return !slices.ContainsFunc(document.Proposals(other), func(p document.Proposal) bool { return !in[p.ID] })
}

// keepDraft makes the text just published, with its proposals, the draft of its person.
func keepDraft(ctx context.Context, tx pgx.Tx, w *publishing, made Page) error {
	working, err := withoutForged(ctx, tx, w.caller.UserID, w.pageID, w.working)
	if err != nil {
		return err
	}
	raw, err := document.Marshal(working)
	if err != nil {
		return err
	}
	kept, err := tx.Exec(ctx, `INSERT INTO drafts (page_id, user_id, title, document, schema_version, base_version, revision)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (page_id, user_id) DO UPDATE SET title = EXCLUDED.title, document = EXCLUDED.document,
			schema_version = EXCLUDED.schema_version, base_version = EXCLUDED.base_version, updated_at = now(), warned_at = NULL,
			revision = EXCLUDED.revision
		WHERE $8::uuid[] IS NULL OR drafts.revision IS NULL OR drafts.revision = ANY($8)`,
		w.pageID, w.caller.UserID, made.Title, raw, document.SchemaVersion, made.CurrentVersion, w.Draft.Revision, w.Draft.Replaces)
	if err == nil && kept.RowsAffected() == 0 {
		return errDraftChanged()
	}
	return err
}

// withoutForged leaves out the proposals a text names another person for, unless that person shared
// them on the page. The text of a publish is not held to that anywhere else when it shares nothing.
func withoutForged(ctx context.Context, tx pgx.Tx, person, pageID uuid.UUID, n document.Node) (document.Node, error) {
	others := map[string]uuid.UUID{}
	ids := []uuid.UUID{}
	for _, p := range document.Proposals(n) {
		if p.By != person {
			others[p.ID.String()] = p.By
			ids = append(ids, p.ID)
		}
	}
	standings, err := proposals.Standings(ctx, tx, pageID, ids)
	if err != nil {
		return document.Node{}, err
	}
	for id, standing := range standings {
		if others[id.String()] == standing.Author {
			delete(others, id.String())
		}
	}
	if len(others) == 0 {
		return n, nil
	}
	return document.Decide(n, func(id string) document.Outcome {
		if _, forged := others[id]; forged {
			return document.Reject
		}
		return document.Open
	}), nil
}

// SharedProposals is the text the next editor starts from, for someone who may edit the page.
type SharedProposals struct {
	Generation  int    `json:"generation"`
	BaseVersion int    `json:"base_version"`
	Title       string `json:"title"`
	// Document is null when nothing is shared.
	Document json.RawMessage `json:"document"`
	// AlsoTyped says that people also left proposals in the text they typed together, which this text
	// does not hold. They come after these are decided.
	AlsoTyped bool `json:"also_typed_together"`
	// UnpublishedWords says that the text holds accepted words which no version has (D121), or, for a
	// text the editing service left, any words that no version has.
	UnpublishedWords bool `json:"unpublished_words"`
}

// SharedProposals gives the shared text of a page. It is working text, so only someone who may edit
// the page gets it, and a browser that does not know proposals gets it from nowhere (section 4.8).
func (s *Service) SharedProposals(ctx context.Context, c identity.Caller, id uuid.UUID, level int) (SharedProposals, error) {
	if err := s.perms.RequirePage(ctx, s.pool, c.UserID, id, permissions.PageEdit, uuid.Nil); err != nil {
		return SharedProposals{}, err
	}
	if level < document.FormatLevelProposals {
		return SharedProposals{}, document.ReloadNeeded()
	}
	stored, err := proposals.ReadShared(ctx, s.pool, id)
	if err != nil {
		return SharedProposals{}, err
	}
	shared, err := s.currentShared(ctx, s.pool, id, stored)
	if err != nil {
		return SharedProposals{}, err
	}
	out := SharedProposals{Generation: shared.Generation, BaseVersion: shared.BaseVersion, Title: shared.Title, Document: shared.Document,
		AlsoTyped: shared.alsoTyped}
	if out.Document == nil {
		return out, nil
	}
	words := stored // as it was shared: what was decided since is in the text people type together
	if shared.leftBehind {
		words = shared.SharedText
	}
	if out.UnpublishedWords, err = HoldsUnpublished(ctx, s.pool, id, words); err != nil {
		return SharedProposals{}, err
	}
	out.Document, err = s.withNames(ctx, out.Document)
	return out, err
}

// followTick carries a tick into the shared proposals of a page, when they lack nothing else of the
// version it made. Left on the version before, they would make the next person choose between the
// proposals and the tick (D86).
func (s *Service) followTick(ctx context.Context, tx pgx.Tx, c identity.Caller, made Page, tick func(*document.Node) bool) error {
	shared, err := proposals.LockShared(ctx, tx, made.ID)
	if err != nil || shared.Document == nil {
		return err
	}
	text, err := shared.Text()
	if err != nil {
		return err
	}
	if !tick(&text) {
		return nil
	}
	same, err := sameAsVersion(ctx, tx, made.ID, made.CurrentVersion, shared.Title, text)
	if err != nil || !same {
		return err
	}
	if shared.Document, err = document.Marshal(text); err != nil {
		return err
	}
	shared.Generation, shared.BaseVersion = shared.Generation+1, made.CurrentVersion
	return proposals.WriteShared(ctx, tx, made.ID, c.UserID, shared)
}

// scheduledShare is what the draft of a due publish knows of the shared proposals. With the part
// off, or the editing service there, the draft is published as it was before this wave.
func (s *Service) scheduledShare(ctx context.Context, generation *int, decisions []byte) (*ShareInput, error) {
	if generation == nil || s.together() {
		return nil, nil
	}
	on, err := s.features.ExperimentalOn(ctx, s.pool, features.ExperimentalSuggestMode)
	if err != nil || !on {
		return nil, err
	}
	share := &ShareInput{Generation: *generation}
	if decisions != nil {
		err = json.Unmarshal(decisions, &share.Decisions)
	}
	return share, err
}

// draftFor makes a stored draft fit for the person it is given to now. Someone who may no longer
// edit the page does not get the proposals of others from it. With the editing service there, a
// draft can be brought into the shared draft, so what was decided since is settled first: the
// shared draft takes no closed proposal back.
func (s *Service) draftFor(ctx context.Context, c identity.Caller, id uuid.UUID, doc document.Node) (document.Node, error) {
	others := []uuid.UUID{}
	for _, p := range document.Proposals(doc) {
		if p.By != c.UserID {
			others = append(others, p.ID)
		}
	}
	if len(others) == 0 {
		return doc, nil
	}
	may, err := s.perms.CheckPage(ctx, s.pool, c.UserID, id, permissions.PageEdit, uuid.Nil)
	if err != nil {
		return document.Node{}, err
	}
	if !may.Allowed {
		return proposals.Settle(doc, c.UserID, nil), nil
	}
	if !s.together() {
		return doc, nil // whoever publishes it is told of what changed since
	}
	standings, err := proposals.Standings(ctx, s.pool, id, others)
	if err != nil {
		return document.Node{}, err
	}
	return proposals.Settle(doc, c.UserID, standings), nil
}
