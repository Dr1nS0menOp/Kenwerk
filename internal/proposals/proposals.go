// SPDX-License-Identifier: Apache-2.0

// Package proposals keeps the index of the proposals in a page's working text, and their record
// once decided (spec 105, section 4.6). The text is the truth: at every store the server can see,
// the index is corrected from it, and the server binds each new proposal to a person it saw
// editing, so nobody can name another person as the author of words they wrote.
package proposals

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/document"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/outbox"
)

// maxClosers is how many of the people editing a closed proposal names, the latest writers: far more
// than are expected to write in one page between two stores of the editing service.
const maxClosers = 100

// The states of a proposal.
const (
	stateOpen    = "open"
	stateWaiting = "waiting"
	stateClosed  = "closed"
	stateDropped = "dropped"
)

// ErrRefused says a store of working text named proposals the server cannot accept: an author who
// was not editing, an author that changed, an id of another page, a new id that another text brought
// at the same moment, a closed proposal brought back by nobody who closed it, or a new proposal while
// the part is off. The caller refuses the whole store, as it refuses a document that fails the gate.
var ErrRefused = errors.New("proposals: the text names proposals that cannot be accepted")

// Store is one store of a page's working text that the server can see.
type Store struct {
	PageID     uuid.UUID
	InstanceID uuid.UUID
	// Found is what the text holds, from document.Proposals.
	Found []document.Proposal
	// Editors are the people who changed the text since the last store, as the service saw them.
	Editors []uuid.UUID
	// PartOn says whether suggest mode is on. While it is off, nothing new is accepted (rule 7).
	PartOn bool
	// MayEdit says whether a person may edit the page now.
	MayEdit func(ctx context.Context, userID uuid.UUID) (bool, error)
	// Elsewhere says whether an open proposal lives in another text of the page, so it did not
	// vanish for being absent from this one. Nil means there is no other text.
	Elsewhere func(id uuid.UUID) bool
	// Accepted is called in the transaction when this store made an acceptance final. Nil when the
	// caller names the authors itself.
	Accepted func(ctx context.Context, tx pgx.Tx) error
	// By is the person whose request this store is; nil for a store of the editing service, which
	// speaks for several people. What such a person left out without a decision they were told of
	// first: a proposal of someone else is dropped, and its author hears it, while one of their own
	// is closed (spec 105, section 2.12).
	By *identity.Caller
	// PutBack names the proposals of others in Found whose words By put back to older ones, after being
	// told. They stay open, and their authors hear of it as of a dropped one.
	PutBack []uuid.UUID
}

// row is a proposal the index holds.
type row struct {
	id, page, author uuid.UUID
	state            string
	kind             string
	before, after    string
	closers          []uuid.UUID
	// decision is what a browser reported for an open proposal, empty when nothing was reported,
	// and decidedBy who reported it.
	decision  string
	decidedBy uuid.UUID
	// staleDecision says the reported decision is older than undoAfter, and lateDecision that it is
	// older than upgradeWithin.
	staleDecision, lateDecision bool
}

// undoAfter is how long a reported decision waits for the store that sees its proposal leave the
// text. A store whose snapshot predates the decision can land just after the report; a proposal
// still in the text after this long, with its decider editing, was brought back by an Undo in the
// editor.
const undoAfter = 5 * time.Second

// HasOpen says whether the working text of a page holds a proposal, as the index last saw it.
func HasOpen(ctx context.Context, q db.Querier, pageID uuid.UUID) (bool, error) {
	var found bool
	err := q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM page_proposals WHERE page_id = $1 AND state = 'open')`, pageID).Scan(&found)
	return found, err
}

// Follow corrects the index of a page from its text, in the transaction of the store, with the
// rules of spec 105, section 4.6. A store the rules refuse is refused as a whole with ErrRefused.
func Follow(ctx context.Context, tx pgx.Tx, s Store) error {
	if len(s.Found) == 0 {
		// A text without proposals on a page with none open costs one indexed read and no more.
		open, err := HasOpen(ctx, tx, s.PageID)
		if err != nil || !open {
			return err
		}
	}
	known, err := loadRows(ctx, tx, s)
	if err != nil {
		return err
	}
	f := follower{Store: s, known: known, made: map[uuid.UUID][]uuid.UUID{}}
	for _, p := range s.Found {
		if err := f.take(ctx, tx, p); err != nil {
			return err
		}
	}
	if err := f.insertAdded(ctx, tx); err != nil {
		return err
	}
	if err := f.closeVanished(ctx, tx); err != nil {
		return err
	}
	if err := f.record(ctx, tx); err != nil {
		return err
	}
	return f.announce(ctx, tx)
}

// Hold locks the named proposals and every open one of the page until tx ends, in the order of their
// ids. A caller that both reports decisions and follows a text calls it first. Each of the two locks
// in that order, but the second would go back to a lower id than the first holds, and could wait in
// a circle with a report of someone else.
func Hold(ctx context.Context, tx pgx.Tx, pageID uuid.UUID, ids []uuid.UUID) error {
	_, err := tx.Exec(ctx, "SELECT 1 FROM page_proposals WHERE id = ANY($1) OR (page_id = $2 AND state = 'open') ORDER BY id FOR UPDATE", ids, pageID)
	return err
}

// loadRows reads, and locks for the store, the rows of every id the text holds and every proposal
// of the page that is open. The people who closed a proposal are those named as closing it, and
// whoever decided it.
func loadRows(ctx context.Context, tx pgx.Tx, s Store) (map[uuid.UUID]*row, error) {
	ids := make([]uuid.UUID, 0, len(s.Found))
	for _, p := range s.Found {
		ids = append(ids, p.ID)
	}
	// The rows are locked in the order of their ids, as a report of decisions locks them, so the
	// two never wait on each other in a circle.
	rows, err := tx.Query(ctx, `SELECT id, page_id, author_id, state, kind, before, after,
			array_remove(closed_by || ARRAY[decided_by], NULL), COALESCE(decision, ''),
			COALESCE(decided_by, '00000000-0000-0000-0000-000000000000'), COALESCE(decided_at < now() - make_interval(secs => $3), false),
			COALESCE(decided_at < now() - make_interval(secs => $4), false)
		FROM page_proposals WHERE id = ANY($1) OR (page_id = $2 AND state = 'open') ORDER BY id FOR UPDATE`,
		ids, s.PageID, undoAfter.Seconds(), upgradeWithin.Seconds())
	if err != nil {
		return nil, err
	}
	known := map[uuid.UUID]*row{}
	var r row
	_, err = pgx.ForEachRow(rows, []any{&r.id, &r.page, &r.author, &r.state, &r.kind, &r.before, &r.after, &r.closers,
		&r.decision, &r.decidedBy, &r.staleDecision, &r.lateDecision}, func() error {
		copied := r
		known[r.id] = &copied
		return nil
	})
	return known, err
}

// follower applies the rules to one store.
type follower struct {
	Store
	known map[uuid.UUID]*row
	// seen holds the ids the text holds.
	seen []uuid.UUID
	// added holds the new proposals that passed the rules, until insertAdded writes them.
	added []document.Proposal
	// made, reopened, undone and closed collect what the audit log records, per person for made.
	made     map[uuid.UUID][]uuid.UUID
	reopened []uuid.UUID
	// undone holds open proposals whose reported decision an Undo in the editor took back.
	undone []uuid.UUID
	// closed and dropped left the text without a decision; dropped when someone published over them.
	closed  []uuid.UUID
	dropped []uuid.UUID
	spaceID uuid.UUID
}

func (f *follower) editing(person uuid.UUID) bool { return slices.Contains(f.Editors, person) }

// take applies rules 1 to 6 to one proposal of the text.
func (f *follower) take(ctx context.Context, tx pgx.Tx, p document.Proposal) error {
	f.seen = append(f.seen, p.ID)
	r, ok := f.known[p.ID]
	if !ok {
		return f.add(ctx, p)
	}
	if r.page != f.PageID || r.author != p.By {
		return ErrRefused // rule 2
	}
	switch r.state {
	case stateOpen:
		if err := f.undoStale(ctx, tx, r); err != nil {
			return err
		}
		return f.refresh(ctx, tx, r, p)
	case stateWaiting:
		_, err := tx.Exec(ctx, "UPDATE page_proposals SET state = 'open' WHERE id = $1", p.ID) // rule 5
		return err
	}
	// Rule 4: a closed proposal comes back only through an Undo of the person who closed it, or
	// with its author editing.
	if !f.editing(r.author) && !slices.ContainsFunc(r.closers, f.editing) {
		return ErrRefused
	}
	f.reopened = append(f.reopened, p.ID)
	_, err := tx.Exec(ctx, `UPDATE page_proposals SET state = 'open', decision = NULL, decided_by = NULL,
		decided_at = NULL, outcome_told_at = NULL, closed_by = '{}', kind = $2, before = $3, after = $4 WHERE id = $1`, p.ID, p.Kind, p.Before, p.After)
	return err
}

// add binds a new proposal to its author: a person the service saw editing, who may edit the page
// (rule 1). While the part is off nothing new is accepted (rule 7). insertAdded writes the row.
func (f *follower) add(ctx context.Context, p document.Proposal) error {
	if !f.PartOn || !f.editing(p.By) {
		return ErrRefused
	}
	may, err := f.MayEdit(ctx, p.By)
	if err != nil {
		return err
	}
	if !may {
		return ErrRefused
	}
	f.made[p.By] = append(f.made[p.By], p.ID)
	f.added = append(f.added, p)
	return nil
}

// insertAdded writes the new proposals in the order of their ids. The ids come from the browser, so a
// text of another page can bring the same ones at the same moment: one of the two then waits for the
// other and is refused, and in one order they never wait for each other in a circle.
func (f *follower) insertAdded(ctx context.Context, tx pgx.Tx) error {
	if len(f.added) == 0 {
		return nil
	}
	if err := f.readSpace(ctx, tx); err != nil {
		return err
	}
	slices.SortFunc(f.added, func(a, b document.Proposal) int { return bytes.Compare(a.ID[:], b.ID[:]) })
	for _, p := range f.added {
		tag, err := tx.Exec(ctx, `INSERT INTO page_proposals (id, origin_instance_id, page_id, space_id, author_id, kind, before, after)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8) ON CONFLICT (id) DO NOTHING`, p.ID, f.InstanceID, f.PageID, f.spaceID, p.By, p.Kind, p.Before, p.After)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrRefused
		}
	}
	return nil
}

// readSpace reads the space of the page once, for the rows and the audit log.
func (f *follower) readSpace(ctx context.Context, tx pgx.Tx) error {
	if f.spaceID != uuid.Nil {
		return nil
	}
	var err error
	f.spaceID, err = spaceOfPage(ctx, tx, f.PageID)
	return err
}

// spaceOfPage is the space a page is in now. Rows of the index keep a space too, but a report and a
// store read the page's, so a page that was moved is recorded in the space it is in.
func spaceOfPage(ctx context.Context, tx pgx.Tx, pageID uuid.UUID) (uuid.UUID, error) {
	var space uuid.UUID
	err := tx.QueryRow(ctx, "SELECT space_id FROM pages WHERE id = $1", pageID).Scan(&space)
	return space, err
}

// HoldOfPages locks every proposal of some pages until tx ends, in the order of their ids, as a store and
// a report do, and gives those ids. An update or a delete alone locks in no fixed order.
func HoldOfPages(ctx context.Context, tx pgx.Tx, pageIDs []uuid.UUID) ([]uuid.UUID, error) {
	rows, err := tx.Query(ctx, "SELECT id FROM page_proposals WHERE page_id = ANY($1) ORDER BY id FOR UPDATE", pageIDs)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}

// MoveToSpace keeps the rows of moved pages in step with the space they are in now; the move of a
// page calls it in its own transaction, before it changes the comments.
func MoveToSpace(ctx context.Context, tx pgx.Tx, pageIDs []uuid.UUID, spaceID uuid.UUID) error {
	held, err := HoldOfPages(ctx, tx, pageIDs)
	if err != nil || len(held) == 0 {
		return err
	}
	_, err = tx.Exec(ctx, "UPDATE page_proposals SET space_id = $2 WHERE id = ANY($1)", held, spaceID)
	return err
}

// refresh rewrites what an open proposal says, only when it changed (rule 6).
func (f *follower) refresh(ctx context.Context, tx pgx.Tx, r *row, p document.Proposal) error {
	if r.kind == p.Kind && r.before == p.Before && r.after == p.After {
		return nil
	}
	_, err := tx.Exec(ctx, "UPDATE page_proposals SET kind = $2, before = $3, after = $4 WHERE id = $1", p.ID, p.Kind, p.Before, p.After)
	return err
}

// undoStale clears a reported decision of a proposal that is still in the text after undoAfter:
// the decider's Undo brought it back (spec 105, section 4.5). A younger one is kept, because a
// store whose snapshot predates the decision can land just after the report. While only others edit,
// the edit of the decider may still be on its way, for as long as a late report counts.
func (f *follower) undoStale(ctx context.Context, tx pgx.Tx, r *row) error {
	if r.decision == "" || !r.staleDecision {
		return nil
	}
	if !f.editing(r.decidedBy) && !r.lateDecision {
		return nil
	}
	f.undone = append(f.undone, r.id)
	_, err := tx.Exec(ctx, "UPDATE page_proposals SET decision = NULL, decided_by = NULL, decided_at = NULL WHERE id = $1", r.id)
	return err
}

// closeVanished ends every open proposal of the page that left the text (rule 3): one with a
// reported decision takes that decision as its state, keeping who decided and when; the others
// are closed or dropped, naming the people who were editing. The threads on them
// follow, as they do for the proposals that came back.
func (f *follower) closeVanished(ctx context.Context, tx pgx.Tx) error {
	decided := f.vanished()
	for state, ids := range decided {
		if _, err := tx.Exec(ctx, "UPDATE page_proposals SET state = $2 WHERE id = ANY($1)", ids, state); err != nil {
			return err
		}
	}
	// Whoever wrote last stands last.
	closers := f.Editors[max(0, len(f.Editors)-maxClosers):]
	for state, ids := range map[string][]uuid.UUID{stateClosed: f.closed, stateDropped: f.dropped} {
		if len(ids) == 0 {
			continue
		}
		if _, err := tx.Exec(ctx, `UPDATE page_proposals SET state = $2, closed_by = $3, decided_at = now() WHERE id = ANY($1)`,
			ids, state, closers); err != nil {
			return err
		}
	}
	if len(decided[decisionAccepted]) > 0 && f.Accepted != nil {
		if err := f.Accepted(ctx, tx); err != nil {
			return err
		}
	}
	return f.tellThreads(ctx, tx, f.endings(decided))
}

// vanished sorts the open proposals that left the text: the decided ones it gives by the state they
// end in, the others it notes as closed or dropped.
func (f *follower) vanished() map[string][]uuid.UUID {
	decided := map[string][]uuid.UUID{}
	for id, r := range f.known {
		if r.page != f.PageID || r.state != stateOpen || slices.Contains(f.seen, id) {
			continue
		}
		switch {
		case r.decision != "":
			state := finalState(r.decision, r.decidedBy, r.author)
			decided[state] = append(decided[state], id)
		case f.Elsewhere != nil && f.Elsewhere(id):
		case f.By != nil && r.author != f.By.UserID:
			f.dropped = append(f.dropped, id)
		default:
			f.closed = append(f.closed, id)
		}
	}
	return decided
}

// authorsOf are the people who made the named proposals, each once.
func (f *follower) authorsOf(ids []uuid.UUID) []uuid.UUID {
	out := []uuid.UUID{}
	for _, id := range ids {
		if author := f.known[id].author; !slices.Contains(out, author) {
			out = append(out, author)
		}
	}
	return out
}

// lossEvents are the audit events of what others lost to this store: whole proposals, or their newer words.
func (f *follower) lossEvents() []audit.Event {
	events := []audit.Event{}
	if len(f.dropped) > 0 {
		events = append(events, f.event("", "proposal.dropped", f.dropped, map[string]any{"authors": f.authorsOf(f.dropped)}))
	}
	if len(f.PutBack) > 0 {
		events = append(events, f.event("", "proposal.put_back", f.PutBack, map[string]any{"authors": f.authorsOf(f.PutBack)}))
	}
	return events
}

// record writes the audit events of the store: one per author for what they made, one for what
// came back and one for what closed. They hold ids and counts, never words (spec 105, section 8).
func (f *follower) record(ctx context.Context, tx pgx.Tx) error {
	events := []audit.Event{}
	for author, ids := range f.made {
		events = append(events, f.event(author.String(), "proposal.made", ids, map[string]any{"source": "editor"}))
	}
	if len(f.reopened) > 0 {
		events = append(events, f.event("", "proposal.reopened", f.reopened, nil))
	}
	if len(f.undone) > 0 {
		events = append(events, f.event("", "proposal.reopened", f.undone, map[string]any{"decision_undone": true}))
	}
	if len(f.closed) > 0 {
		events = append(events, f.event("", "proposal.closed", f.closed, map[string]any{"editing": f.Editors}))
	}
	events = append(events, f.lossEvents()...)
	if len(events) == 0 {
		return nil
	}
	if err := f.readSpace(ctx, tx); err != nil {
		return err
	}
	for _, e := range events {
		e.SpaceID = f.spaceID.String()
		if _, err := audit.Record(ctx, tx, e); err != nil {
			return err
		}
	}
	return nil
}

// announce tells other modules, such as the notifications and webhooks of later waves, of the new
// proposals of each author: ids and counts only. record has read the space by then.
func (f *follower) announce(ctx context.Context, tx pgx.Tx) error {
	for author, ids := range f.made {
		if _, err := outbox.Enqueue(ctx, tx, "proposal.made", map[string]any{"page_id": f.PageID, "space_id": f.spaceID,
			"author_id": author, "count": len(ids)}); err != nil {
			return err
		}
	}
	lost := slices.Concat(f.dropped, f.PutBack)
	if len(lost) == 0 {
		return nil
	}
	_, err := outbox.Enqueue(ctx, tx, "proposal.dropped", map[string]any{"page_id": f.PageID, "space_id": f.spaceID,
		"actor_id": f.By.UserID, "user_ids": f.authorsOf(lost), "count": len(lost)})
	return err
}

// maxAuditIDs is how many ids one event names.
const maxAuditIDs = 50

func (f *follower) event(actor, action string, ids []uuid.UUID, details map[string]any) audit.Event {
	if details == nil {
		details = map[string]any{}
	}
	details["count"] = len(ids)
	details["ids"] = ids[:min(len(ids), maxAuditIDs)]
	if f.By != nil {
		return f.By.Event(action, "page", f.PageID.String(), "", details)
	}
	e := audit.Event{ActorType: audit.ActorSystem, Action: action, ObjectType: "page", ObjectID: f.PageID.String(),
		Result: audit.ResultSuccess, Details: details}
	if actor != "" {
		e.ActorType, e.ActorID = audit.ActorUser, actor
	}
	return e
}
