// SPDX-License-Identifier: Apache-2.0

package pages

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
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
	// working is the text of the person, with its proposals.
	working document.Node
	// shared is the shared text under its lock, and held what it holds. leftBehind says that it is
	// what the editing service left, so sharing takes that over.
	shared     proposals.SharedText
	held       []document.Proposal
	leftBehind bool
	// standings are those of every proposal the person's text or decisions name.
	standings map[uuid.UUID]proposals.Standing
}

// together says whether people edit pages through the editing service.
func (s *Service) together() bool { return s.sharedDrafts != nil && s.sharedDrafts.Installed() }

// openSharing takes the shared text of the page for this publish; p's row is locked, which keeps
// every other publish and share of the page waiting. It is nil for a publish that says nothing of
// proposals, which leaves the shared text as it is (D25).
func (s *Service) openSharing(ctx context.Context, tx pgx.Tx, c identity.Caller, pageID uuid.UUID, in PublishInput, working document.Node) (*sharing, error) {
	if in.Proposals == nil {
		return nil, nil
	}
	on, err := s.features.ExperimentalOn(ctx, tx, features.ExperimentalSuggestMode)
	if err != nil {
		return nil, err
	}
	if !on {
		return nil, apperr.Conflict("suggest_mode_off", "Suggest mode was turned off. Your text is kept; reload the page to go on.")
	}
	if s.together() {
		return nil, apperr.Conflict("edited_together", "This page is now edited together. Your text is kept; reload the page to go on.")
	}
	h := &sharing{ShareInput: *in.Proposals, caller: c, pageID: pageID, working: working}
	if h.shared, err = proposals.LockShared(ctx, tx, pageID); err != nil {
		return nil, err
	}
	if h.shared, h.leftBehind, err = s.withLeftBehind(ctx, tx, pageID, h.shared); err != nil {
		return nil, err
	}
	if h.held, err = h.shared.Proposals(); err != nil {
		return nil, err
	}
	ids := slices.Concat(h.Decisions.Accept, h.Decisions.Reject, h.Decisions.Withdraw)
	for _, p := range document.Proposals(working) {
		ids = append(ids, p.ID)
	}
	h.standings, err = proposals.Standings(ctx, tx, pageID, ids)
	return h, err
}

// withLeftBehind gives the shared text of a page, or, when nothing is shared, what the editing
// service left behind.
func (s *Service) withLeftBehind(ctx context.Context, q db.Querier, pageID uuid.UUID, shared proposals.SharedText) (proposals.SharedText, bool, error) {
	if shared.Document != nil || s.sharedDrafts == nil {
		return shared, false, nil
	}
	left, ok, err := s.sharedDrafts.LeftBehind(ctx, q, pageID)
	if err != nil || !ok {
		return shared, false, err
	}
	left.Generation = max(left.Generation, shared.Generation+1)
	return left, true, nil
}

// decidedHere says whether the person decided a proposal in their text.
func (h *sharing) decidedHere(id uuid.UUID) bool {
	return slices.Contains(h.Decisions.Accept, id) || slices.Contains(h.Decisions.Reject, id) || slices.Contains(h.Decisions.Withdraw, id)
}

// leftOut counts, for each author, the shared proposals this text would leave out or put back to
// an older wording, in the order the text has them.
func (h *sharing) leftOut() (authors []uuid.UUID, counts map[uuid.UUID]int) {
	mine := map[uuid.UUID]document.Proposal{}
	for _, p := range document.Proposals(h.working) {
		mine[p.ID] = p
	}
	counts = map[uuid.UUID]int{}
	for _, p := range h.held {
		if kept, ok := mine[p.ID]; (ok && kept == p) || (!ok && h.decidedHere(p.ID)) {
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
// decided them since the person started. An id the index never saw is a proposal of this text.
func (h *sharing) settledSince() int {
	n := 0
	for _, standing := range h.standings {
		if !standing.Open {
			n++
		}
	}
	return n
}

// refuseStale tells a person whose text started from an older shared text what publishing it would
// do to the proposals of others, unless they chose that for exactly the shared text of now.
func (h *sharing) refuseStale(ctx context.Context, q db.Querier, versionChanged bool) error {
	if h.Generation == h.shared.Generation || h.replaces() {
		return nil
	}
	authors, counts := h.leftOut()
	settled := h.settledSince()
	if len(authors) == 0 && settled == 0 {
		return nil // nothing anyone shared or decided is at stake
	}
	names, err := identity.DisplayNames(ctx, q, authors)
	if err != nil {
		return err
	}
	fields := []apperr.FieldProblem{{Field: "proposals", Problem: "changed", Params: map[string]string{
		"generation": strconv.Itoa(h.shared.Generation), "settled": strconv.Itoa(settled),
		"version_changed": strconv.FormatBool(versionChanged), "typed_together": strconv.FormatBool(h.leftBehind)}}}
	for _, author := range authors {
		count := strconv.Itoa(counts[author])
		fields = append(fields, apperr.FieldProblem{Field: "author", Problem: "left_out",
			Params: map[string]string{"name": names[author], "count": count}, Message: names[author] + ": " + count})
	}
	refusal := apperr.Conflict(codeProposalsConflict, "Someone shared or decided proposals on this page while you were editing.")
	refusal.Fields = fields
	return refusal
}

// replaces says whether the person chose to put their text in the place of the shared text of now.
func (h *sharing) replaces() bool { return h.Over != nil && *h.Over == h.shared.Generation }

// settle ends in a text the proposals of others that are no longer open: an accepted one is
// accepted, any other goes, so a text from before does not bring them back in their names. The
// person's own stay, because an author may propose again.
func settle(n document.Node, person uuid.UUID, standings map[uuid.UUID]proposals.Standing) document.Node {
	outcomes := map[string]document.Outcome{}
	for _, p := range document.Proposals(n) {
		if p.By == person || standings[p.ID].Open {
			continue
		}
		outcomes[p.ID.String()] = document.Reject
		if standings[p.ID].Accepted {
			outcomes[p.ID.String()] = document.Accept
		}
	}
	if len(outcomes) == 0 {
		return n
	}
	return document.Decide(n, func(id string) document.Outcome { return outcomes[id] })
}

// prepare makes the text ready to be shared and gives what of it readers get. Both come from one
// text with its tasks named, so a task has one id in the version and in the shared text.
func (h *sharing) prepare(ctx context.Context, tx pgx.Tx) (document.Node, error) {
	if h.replaces() {
		h.working = settle(h.working, h.caller.UserID, h.standings)
	}
	if err := tasks.AssignIDs(ctx, tx, h.pageID, &h.working); err != nil {
		return document.Node{}, err
	}
	h.working = document.WithoutInstructions(h.working)
	return document.ForPublish(h.working)
}

// onlyShares says whether this publish changes nothing readers see: without its proposals the text
// is that of the version it started from, and there are proposals to share or decisions to keep.
func (h *sharing) onlyShares(ctx context.Context, tx pgx.Tx, in PublishInput, title string, doc document.Node) (bool, error) {
	something := document.HasProposals(h.working) || h.shared.Document != nil
	if !something || in.SetStage {
		return false, h.keepPromise(false)
	}
	same, err := sameAsVersion(ctx, tx, h.pageID, in.BaseVersion, title, doc)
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
	if len(found) > 0 {
		raw, err := document.Marshal(h.working)
		if err != nil {
			return err
		}
		next.Title, next.Document = title, raw
	}
	if err := proposals.WriteShared(ctx, tx, h.pageID, h.caller.UserID, next); err != nil {
		return err
	}
	if h.leftBehind {
		return s.sharedDrafts.TakeOver(ctx, tx, h.pageID)
	}
	return nil
}

// followShared records the person's decisions and corrects the index from their text.
func (s *Service) followShared(ctx context.Context, tx pgx.Tx, h *sharing, found []document.Proposal) error {
	held := map[uuid.UUID]bool{}
	for _, p := range h.held {
		held[p.ID] = true
	}
	for _, p := range found {
		delete(held, p.ID)
	}
	// Only what the shared text held and this text no longer does was decided or left out here.
	gone := func(ids []uuid.UUID) []uuid.UUID {
		return slices.DeleteFunc(slices.Clone(ids), func(id uuid.UUID) bool { return !held[id] })
	}
	if _, err := proposals.Report(ctx, tx, proposals.ReportInput{PageID: h.pageID, Caller: h.caller, Decisions: proposals.Decisions{
		Accept: gone(h.Decisions.Accept), Reject: gone(h.Decisions.Reject), Withdraw: gone(h.Decisions.Withdraw)}}); err != nil {
		return err
	}
	ending := proposals.EndClosed
	if h.Generation != h.shared.Generation {
		ending = proposals.EndDropped
	}
	err := proposals.Follow(ctx, tx, proposals.Store{PageID: h.pageID, InstanceID: s.instanceID, Found: found,
		Editors: []uuid.UUID{h.caller.UserID}, PartOn: true, By: &h.caller, Ending: ending,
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

// shareWithVersion shares the proposals of a text whose other changes became a version, and names
// in that version whose accepted proposals it holds.
func (s *Service) shareWithVersion(ctx context.Context, tx pgx.Tx, h *sharing, title string, version int) error {
	if err := s.keepShared(ctx, tx, h, title, version); err != nil {
		return err
	}
	if len(h.Decisions.Accept) == 0 || s.sharedDrafts == nil {
		return nil
	}
	return s.sharedDrafts.NameAccepted(ctx, tx, h.caller, h.pageID, version)
}

// shareOnly ends a publish that only shares proposals: no version, nothing readers or watchers see.
// The person's draft is in the shared text now, so it goes, with a schedule of theirs to publish it.
func (s *Service) shareOnly(ctx context.Context, tx pgx.Tx, h *sharing, title string, base int) error {
	if err := s.keepShared(ctx, tx, h, title, base); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "DELETE FROM scheduled_publications WHERE page_id = $1 AND user_id = $2", h.pageID, h.caller.UserID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, "DELETE FROM drafts WHERE page_id = $1 AND user_id = $2", h.pageID, h.caller.UserID)
	return err
}

// endDraft ends the draft of a person who published. Proposals their publish did not share, because
// it said nothing of them, are kept: the draft stays, on the version just made.
func (s *Service) endDraft(ctx context.Context, tx pgx.Tx, c identity.Caller, in PublishInput, working document.Node, made Page) error {
	if in.Proposals != nil || s.together() || !document.HasProposals(working) {
		_, err := tx.Exec(ctx, "DELETE FROM drafts WHERE page_id = $1 AND user_id = $2", made.ID, c.UserID)
		return err
	}
	working, err := withoutForged(ctx, tx, c.UserID, made.ID, working)
	if err != nil {
		return err
	}
	raw, err := document.Marshal(working)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO drafts (page_id, user_id, title, document, schema_version, base_version)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (page_id, user_id) DO UPDATE SET title = EXCLUDED.title, document = EXCLUDED.document,
			schema_version = EXCLUDED.schema_version, base_version = EXCLUDED.base_version, updated_at = now(), warned_at = NULL`,
		made.ID, c.UserID, made.Title, raw, document.SchemaVersion, made.CurrentVersion)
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
	shared, err := proposals.ReadShared(ctx, s.pool, id)
	if err != nil {
		return SharedProposals{}, err
	}
	if shared, _, err = s.withLeftBehind(ctx, s.pool, id, shared); err != nil {
		return SharedProposals{}, err
	}
	out := SharedProposals{Generation: shared.Generation, BaseVersion: shared.BaseVersion, Title: shared.Title, Document: shared.Document}
	if out.Document != nil {
		out.Document, err = s.withNames(ctx, out.Document)
	}
	return out, err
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
		return settle(doc, c.UserID, nil), nil
	}
	if !s.together() {
		return doc, nil // whoever publishes it is told of what changed since
	}
	standings, err := proposals.Standings(ctx, s.pool, id, others)
	if err != nil {
		return document.Node{}, err
	}
	return settle(doc, c.UserID, standings), nil
}
