// SPDX-License-Identifier: Apache-2.0

package proposals

import (
	"context"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/comments"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/outbox"
)

// MaxReported is how many ids one list of a report of decisions may name (spec 105, section 5.1).
const MaxReported = 500

// upgradeWithin is how long after a store closed a proposal the report of its decider still turns
// it into that decision: the store that saw the words leave can come before the report.
const upgradeWithin = 10 * time.Minute

// The decisions a row records, and the states of a decided proposal.
const (
	decisionAccepted = "accepted"
	decisionRejected = "rejected"
	stateWithdrawn   = "withdrawn"
)

// ReportInput is what a browser reports it decided in the editor: the ids it accepted, rejected
// and withdrew on one page. The decider is always the caller; nobody can name another.
type ReportInput struct {
	PageID uuid.UUID
	Caller identity.Caller
	Decisions
}

// Decisions names the proposals a person accepted, rejected and withdrew.
type Decisions struct {
	Accept   []uuid.UUID `json:"accept"`
	Reject   []uuid.UUID `json:"reject"`
	Withdraw []uuid.UUID `json:"withdraw"`
}

// Check refuses lists no report may have: too long, or with an id in two of them.
func (d Decisions) Check() error { return checkReport(&ReportInput{Decisions: d}) }

// Counts says how many decisions of each kind a report recorded.
type Counts struct {
	Accepted  int `json:"accepted"`
	Rejected  int `json:"rejected"`
	Withdrawn int `json:"withdrawn"`
}

// act is one of the three things a report can say of a proposal.
type act struct {
	name     string // the word of the audit event
	decision string // what the row records
	ids      []uuid.UUID
	recorded []uuid.UUID
	own      int
	// replaced had a decision that a browser had reported, which this one took the place of.
	replaced []uuid.UUID
}

// decided is a row of the index as a report reads it.
type decided struct {
	id, author, decidedBy uuid.UUID
	state, kind, decision string
	closers               []uuid.UUID
	// recent says the row was closed or decided within upgradeWithin.
	recent bool
}

// finalState is the state a proposal ends in once its decision is final: the decision itself, or
// withdrawn when its author rejected it.
func finalState(decision string, decidedBy, author uuid.UUID) string {
	if decision == decisionRejected && decidedBy == author {
		return stateWithdrawn
	}
	return decision
}

// laterWins says whether a later decision of another person replaces an earlier one of the same
// proposal: only when it removes words the earlier kept, as the editor's merge does (spec 105,
// section 4.5). For an addition a rejection beats an acceptance; for a removal an acceptance beats
// a rejection.
func laterWins(kind, earlier, later string) bool {
	switch kind {
	case "insert":
		return earlier == decisionAccepted && later == decisionRejected
	case "delete":
		return earlier == decisionRejected && later == decisionAccepted
	}
	return false
}

// replaces says whether a reported decision changes the one a row holds. The same decision changes
// nothing; the person who decided may always change their mind, as their Undo and a new decision
// do in the editor; another person's decision replaces it only as laterWins says.
func replaces(row *decided, decision string, caller uuid.UUID) bool {
	switch {
	case row.decision == "":
		return true
	case row.decision == decision:
		return false
	case row.decidedBy == caller:
		return true
	}
	return laterWins(row.kind, row.decision, decision)
}

// checkReport refuses a report with a list past MaxReported or an id in two lists, and drops
// repeats within a list.
func checkReport(r *ReportInput) error {
	lists := []*[]uuid.UUID{&r.Accept, &r.Reject, &r.Withdraw}
	seen := map[uuid.UUID]bool{}
	for _, list := range lists {
		if len(*list) > MaxReported {
			return apperr.Invalid("Report at most 500 proposals in each list.")
		}
		unique := make([]uuid.UUID, 0, len(*list))
		inList := map[uuid.UUID]bool{}
		for _, id := range *list {
			if inList[id] {
				continue
			}
			if seen[id] {
				return apperr.Invalid("A proposal can be in one list only.")
			}
			inList[id], seen[id] = true, true
			unique = append(unique, id)
		}
		*list = unique
	}
	return nil
}

// Report records, in tx, the decisions a browser made in the editor (spec 105, sections 2.5 and
// 4.6, rule 3). The caller must have checked that the caller may edit the page. An id the index
// does not know, or of another page, is skipped: a proposal made and decided between two stores
// was never known to the server. Withdrawing another person's proposal refuses the whole report.
// An open proposal keeps its state and carries the decision until the store that sees it leave the
// text; a proposal that store already closed takes the decision if the caller was editing then and
// it closed within upgradeWithin. A second decision replaces the first as replaces says, and a
// final one only within upgradeWithin, when two people decided at once. Only a row that changed
// counts and is audited, so a report sent again records nothing more.
func Report(ctx context.Context, tx pgx.Tx, r ReportInput) (Counts, error) {
	if err := checkReport(&r); err != nil {
		return Counts{}, err
	}
	rows, err := lockReported(ctx, tx, slices.Concat(r.Accept, r.Reject, r.Withdraw), r.PageID)
	if err != nil {
		return Counts{}, err
	}
	if err := refuseForeignWithdrawals(rows, r.Withdraw, r.Caller.UserID); err != nil {
		return Counts{}, err
	}
	if len(rows) == 0 {
		return Counts{}, nil
	}
	space, err := spaceOfPage(ctx, tx, r.PageID)
	if err != nil {
		return Counts{}, err
	}
	p := newReporting(r, rows, space, AppliedInEditor)
	for _, a := range p.acts {
		if err := p.apply(ctx, tx, a); err != nil {
			return Counts{}, err
		}
	}
	if p.counts() == (Counts{}) {
		return Counts{}, nil
	}
	return p.counts(), p.record(ctx, tx)
}

func newReporting(r ReportInput, rows map[uuid.UUID]*decided, space uuid.UUID, by Applier) *reporting {
	return &reporting{ReportInput: r, rows: rows, space: space, by: by, authors: []uuid.UUID{}, ended: map[uuid.UUID]comments.Ending{}, acts: []*act{
		{name: "proposal.accepted", decision: decisionAccepted, ids: r.Accept},
		{name: "proposal.rejected", decision: decisionRejected, ids: r.Reject},
		{name: "proposal.withdrawn", decision: decisionRejected, ids: r.Withdraw},
	}}
}

// counts says how many decisions of each kind were recorded.
func (p *reporting) counts() Counts {
	return Counts{Accepted: len(p.acts[0].recorded), Rejected: len(p.acts[1].recorded), Withdrawn: len(p.acts[2].recorded)}
}

// refuseForeignWithdrawals refuses a report that withdraws a proposal of this page made by
// someone else than the caller.
func refuseForeignWithdrawals(rows map[uuid.UUID]*decided, withdraw []uuid.UUID, caller uuid.UUID) error {
	for _, id := range withdraw {
		if row, ok := rows[id]; ok && row.author != caller {
			return apperr.Forbidden()
		}
	}
	return nil
}

// reporting is one report on its way through the rows it names.
type reporting struct {
	ReportInput
	rows  map[uuid.UUID]*decided
	acts  []*act
	space uuid.UUID
	// by says who applies the decisions to the text, for the audit log.
	by      Applier
	authors []uuid.UUID
	// ended are the proposals whose record changed after they left the text, for their threads.
	ended map[uuid.UUID]comments.Ending
}

// apply decides every id of one act that names a row of the page, and notes what counts.
func (p *reporting) apply(ctx context.Context, tx pgx.Tx, a *act) error {
	for _, id := range a.ids {
		row, ok := p.rows[id]
		if !ok {
			continue
		}
		taken, err := p.decide(ctx, tx, row, a.decision)
		if err != nil {
			return err
		}
		if !taken {
			continue
		}
		p.count(a, row)
	}
	return nil
}

// count notes that an act counts for a row.
func (p *reporting) count(a *act, row *decided) {
	a.recorded = append(a.recorded, row.id)
	if row.author == p.Caller.UserID {
		a.own++
	}
	if !slices.Contains(p.authors, row.author) {
		p.authors = append(p.authors, row.author)
	}
}

// lockReported reads and locks the rows of the ids a report names that belong to the page, in the
// order of their ids, as a store locks them.
func lockReported(ctx context.Context, tx pgx.Tx, ids []uuid.UUID, pageID uuid.UUID) (map[uuid.UUID]*decided, error) {
	out := map[uuid.UUID]*decided{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := tx.Query(ctx, `SELECT id, author_id, COALESCE(decided_by, '00000000-0000-0000-0000-000000000000'),
			state, kind, COALESCE(decision, ''), closed_by, COALESCE(decided_at > now() - make_interval(secs => $3), false)
		FROM page_proposals WHERE id = ANY($1) AND page_id = $2 ORDER BY id FOR UPDATE`, ids, pageID, upgradeWithin.Seconds())
	if err != nil {
		return nil, err
	}
	var d decided
	_, err = pgx.ForEachRow(rows, []any{&d.id, &d.author, &d.decidedBy, &d.state, &d.kind, &d.decision, &d.closers,
		&d.recent}, func() error {
		copied := d
		out[d.id] = &copied
		return nil
	})
	return out, err
}

// decide applies one reported decision to one row, and says whether the report counts: whether it
// changed the row.
func (p *reporting) decide(ctx context.Context, tx pgx.Tx, row *decided, decision string) (bool, error) {
	caller := p.Caller.UserID
	switch row.state {
	case stateOpen:
		if !replaces(row, decision, caller) {
			return false, nil
		}
		// The state stays open until the store that sees the proposal leave the text.
		return true, outcome{state: stateOpen, decision: decision, by: caller}.write(ctx, tx, row.id)
	case stateClosed:
		// Only the person whose editing closed it, and only soon after, turns it into a decision.
		if !slices.Contains(row.closers, caller) || !row.recent {
			return false, nil
		}
		return true, p.settle(ctx, tx, row, decision)
	case decisionAccepted, decisionRejected, stateWithdrawn:
		// A final decision changes only soon after it: two people who decided at once.
		if !row.recent || !replaces(row, decision, caller) {
			return false, nil
		}
		return true, p.settle(ctx, tx, row, decision)
	}
	return false, nil
}

// settle records the decision of a proposal that already left the text.
func (p *reporting) settle(ctx context.Context, tx pgx.Tx, row *decided, decision string) error {
	state := finalState(decision, p.Caller.UserID, row.author)
	p.ended[row.id] = comments.Ending{Outcome: state, By: p.Caller.UserID}
	return outcome{state: state, decision: decision, by: p.Caller.UserID}.write(ctx, tx, row.id)
}

// outcome is what a decision writes on a row: its state, the decision and who decided.
type outcome struct {
	state, decision string
	by              uuid.UUID
}

func (o outcome) write(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	_, err := tx.Exec(ctx, `UPDATE page_proposals SET state = $2, decision = $3, decided_by = $4, decided_at = now()
		WHERE id = $1`, id, o.state, o.decision, o.by)
	return err
}

// record lets the threads on the proposals follow, and writes the audit events of a report, one per
// kind of decision that recorded any, and one event for other modules. They hold ids and counts, never words (spec 105, section 8).
func (p *reporting) record(ctx context.Context, tx pgx.Tx) error {
	counts := p.counts()
	if len(p.ended) > 0 {
		change := comments.ProposalChange{PageID: p.PageID, SpaceID: p.space, Caller: &p.Caller}
		if err := comments.ProposalsEnded(ctx, tx, change, p.ended); err != nil {
			return err
		}
	}
	for _, a := range p.acts {
		if len(a.recorded) == 0 {
			continue
		}
		details := map[string]any{"count": len(a.recorded), "ids": a.recorded[:min(len(a.recorded), maxAuditIDs)],
			"own": a.own, "applied_by": string(p.by)}
		if len(a.replaced) > 0 {
			details["replaced_reports"] = map[string]any{"count": len(a.replaced), "ids": a.replaced[:min(len(a.replaced), maxAuditIDs)]}
		}
		if _, err := audit.Record(ctx, tx, p.Caller.Event(a.name, "page", p.PageID.String(), p.space.String(), details)); err != nil {
			return err
		}
	}
	payload := map[string]any{"page_id": p.PageID, "space_id": p.space, "decider_id": p.Caller.UserID, "authors": p.authors,
		"accepted": counts.Accepted, "rejected": counts.Rejected, "withdrawn": counts.Withdrawn}
	p.Caller.Stamp(payload)
	_, err := outbox.Enqueue(ctx, tx, "proposal.decided", payload)
	return err
}
