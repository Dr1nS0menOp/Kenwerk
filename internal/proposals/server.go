// SPDX-License-Identifier: Apache-2.0

package proposals

import (
	"bytes"
	"context"
	"crypto/sha256"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/document"
	"github.com/kenwerk/kenwerk/internal/identity"
)

// Decisions that the server applies to the working text itself (spec 105, section 4.9). A browser
// reports what it did, and what no longer fits is skipped; here the whole request holds or nothing
// does (D107).

// List is one of the three lists of a request.
type List string

// The lists of a request.
const (
	ListAccept   List = "accept"
	ListReject   List = "reject"
	ListWithdraw List = "withdraw"
)

// Request is what someone asks the server to decide on one page.
type Request struct {
	Decisions
	// All is the list that says "all" in place of ids, or empty: every open proposal of the text that
	// the other lists do not name.
	All List
	// AuthorID narrows All to the proposals of one person; uuid.Nil takes everyone's.
	AuthorID uuid.UUID
	// Seen is the Fingerprint of the proposals as the person who approved the request could see them. It
	// is nil for a request that nobody approves, which decides about the words of now. A request
	// that was approved and kept none has an empty one, which fits no text (D122).
	Seen []byte
}

// Check refuses a request that names nothing, or has lists no request may have.
func (r *Request) Check() error {
	if r.All == "" && r.Empty() {
		return apperr.Invalid("Name at least one proposal to accept, reject or withdraw.")
	}
	if r.All == "" && r.AuthorID != uuid.Nil {
		return apperr.Invalid(`author_id narrows "all". Leave it out when you name the proposals.`)
	}
	return r.check()
}

// Empty says that nothing is decided.
func (d Decisions) Empty() bool { return len(d.Accept)+len(d.Reject)+len(d.Withdraw) == 0 }

// check drops repeats within a list and refuses lists that are too long or share an id.
func (d *Decisions) check() error {
	r := ReportInput{Decisions: *d}
	err := checkReport(&r)
	*d = r.Decisions
	return err
}

// Counts says how many decisions of each kind there are.
func (d Decisions) Counts() Counts {
	return Counts{Accepted: len(d.Accept), Rejected: len(d.Reject), Withdrawn: len(d.Withdraw)}
}

// IDs are all proposals the decisions name.
func (d Decisions) IDs() []uuid.UUID { return slices.Concat(d.Accept, d.Reject, d.Withdraw) }

// Apply gives the text with the decisions applied, checked by the working gate. Deciding can leave a
// text that the gate changes or refuses, because a proposal can lean on the block another took away.
func (d Decisions) Apply(text document.Node) (document.Node, error) {
	raw, err := document.Marshal(d.Resolve(text))
	if err != nil {
		return document.Node{}, err
	}
	checked, err := document.NormalizeWorking(raw)
	if err != nil {
		return document.Node{}, apperr.RefusedText()
	}
	return checked, nil
}

// Resolve gives the text with the decisions applied and nothing else changed.
func (d Decisions) Resolve(text document.Node) document.Node {
	outcomes := map[string]document.Outcome{}
	for _, id := range d.Accept {
		outcomes[id.String()] = document.Accept
	}
	for _, id := range slices.Concat(d.Reject, d.Withdraw) {
		outcomes[id.String()] = document.Reject
	}
	return document.Decide(text, func(id string) document.Outcome { return outcomes[id] })
}

// Fingerprint says in which words a text holds the named proposals, and in which block. It is the same
// for the same words in the same block, whatever else of the text changed, and tells nothing of them.
// The working gate writes a text one way first: the editing service keeps it as the browsers wrote it.
func Fingerprint(text document.Node, ids []uuid.UUID) ([]byte, error) {
	raw, err := document.Marshal(text)
	if err != nil {
		return nil, err
	}
	checked, err := document.NormalizeWorking(raw)
	if err != nil {
		return nil, err
	}
	wordings, err := document.Wordings(checked)
	if err != nil {
		return nil, err
	}
	surroundings, err := document.Surroundings(checked, ids)
	if err != nil {
		return nil, err
	}
	h := sha256.New()
	for _, id := range ids {
		h.Write(id[:])
		h.Write([]byte(wordings[id])) // nothing for a proposal the text does not hold
		h.Write([]byte(surroundings[id]))
		h.Write([]byte{0})
	}
	return h.Sum(nil), nil
}

// ChangedSinceAsked answers an approved request about proposals whose words, or the block around them,
// changed since it was asked.
func ChangedSinceAsked() error {
	return apperr.Conflict("proposals_changed", "The words of a proposal, or the text around it, changed since this was asked, so nothing changed. Read the proposals again, then ask again.")
}

// requireSeen refuses a request that a person approved for other words than the text holds now.
func (r Request) requireSeen(text document.Node, d Decisions) error {
	if r.Seen == nil {
		return nil
	}
	now, err := Fingerprint(text, d.IDs())
	if err != nil {
		return err
	}
	if !bytes.Equal(now, r.Seen) {
		return ChangedSinceAsked()
	}
	return nil
}

// In gives what a request decides in a text: ids in place of "all", and a refusal when one it names
// cannot be decided there, or has other words than were approved. It is empty when "all" names nothing.
func (r Request) In(ctx context.Context, q db.Querier, pageID, caller uuid.UUID, text document.Node) (Decisions, error) {
	held := document.Proposals(text)
	standings, err := Standings(ctx, q, pageID, slices.Concat(r.IDs(), IDsOf(held)))
	if err != nil {
		return Decisions{}, err
	}
	d, err := r.named(caller, held, standings)
	if err != nil {
		return Decisions{}, err
	}
	if err := checkHeld(d, caller, held, standings); err != nil {
		return Decisions{}, err
	}
	return d, r.requireSeen(text, d)
}

// named gives the decisions of a request with "all" as ids: what the text holds and the index says is
// open, now. For a withdrawal those are the caller's own.
func (r Request) named(caller uuid.UUID, held []document.Proposal, standings map[uuid.UUID]Standing) (Decisions, error) {
	d := r.Decisions
	if r.All == "" {
		return d, nil
	}
	named := d.IDs()
	all := []uuid.UUID{}
	for _, p := range held {
		author := r.AuthorID
		if r.All == ListWithdraw {
			author = caller
		}
		if standings[p.ID].Open && !slices.Contains(named, p.ID) && (author == uuid.Nil || p.By == author) {
			all = append(all, p.ID)
		}
	}
	list := map[List]*[]uuid.UUID{ListAccept: &d.Accept, ListReject: &d.Reject, ListWithdraw: &d.Withdraw}[r.All]
	*list = slices.Concat(*list, all)
	return d, d.check()
}

// Closed answers a request that names a proposal that is not open.
func Closed() error {
	return apperr.Conflict("proposal_closed", "A proposal you named is no longer open, so nothing changed. List the proposals and decide again.")
}

// NotInTheText answers a request that names an open proposal the working text does not hold: it is in
// the text people shared before the editing service was there, or left behind after it (D116).
func NotInTheText() error {
	return apperr.Conflict("not_in_the_text", "A proposal you named is not in the text people work on now, so nothing changed. Open the page in the editor and bring in the shared proposals first.")
}

// checkHeld refuses decisions about a proposal that is not open, that the text does not hold, or that
// someone else made and only its author can withdraw.
func checkHeld(d Decisions, caller uuid.UUID, held []document.Proposal, standings map[uuid.UUID]Standing) error {
	inText := idSet(held)
	missing := false
	for _, id := range d.IDs() {
		if !standings[id].Open {
			return Closed()
		}
		missing = missing || !inText[id]
	}
	for _, id := range d.Withdraw {
		if standings[id].Author != caller {
			return apperr.Forbidden()
		}
	}
	if missing {
		return NotInTheText()
	}
	return nil
}

// Recorded are decisions of the server that are written on their rows, before anyone is told.
type Recorded struct{ report *reporting }

// Announce lets the audit log and the other modules know. It takes the lock of the audit chain, which
// is one for the whole installation, so the caller takes every other lock first.
func (r *Recorded) Announce(ctx context.Context, tx pgx.Tx) error {
	if r.report.counts() == (Counts{}) {
		return nil
	}
	return r.report.record(ctx, tx)
}

// DecideByServer records, in tx, decisions that the caller applies to the working text in the same
// transaction. The caller has checked that the person may edit the page. Every named proposal must be open
// or nothing is recorded (D107); one that carries a browser's report but is still in the text is open,
// and the event says that its report was replaced. Follow then ends the proposals, because they left
// the text, and Announce comes last. It locks everything Follow will touch, in one statement.
func DecideByServer(ctx context.Context, tx pgx.Tx, pageID uuid.UUID, c identity.Caller, d Decisions, inText []uuid.UUID) (*Recorded, error) {
	r := ReportInput{PageID: pageID, Caller: c, Decisions: d}
	if err := checkReport(&r); err != nil {
		return nil, err
	}
	if err := Hold(ctx, tx, pageID, slices.Concat(r.IDs(), inText)); err != nil {
		return nil, err
	}
	rows, err := lockReported(ctx, tx, r.IDs(), pageID)
	if err != nil {
		return nil, err
	}
	if err := refuseClosed(rows, r.IDs()); err != nil {
		return nil, err
	}
	if err := refuseForeignWithdrawals(rows, r.Withdraw, c.UserID); err != nil {
		return nil, err
	}
	space, err := spaceOfPage(ctx, tx, pageID)
	if err != nil {
		return nil, err
	}
	p := newReporting(r, rows, space, AppliedByServer)
	for _, a := range p.acts {
		if err := p.decideAll(ctx, tx, a); err != nil {
			return nil, err
		}
	}
	return &Recorded{report: p}, nil
}

// refuseClosed refuses a decision that names a proposal that is no longer open, or never was.
func refuseClosed(rows map[uuid.UUID]*decided, ids []uuid.UUID) error {
	for _, id := range ids {
		if row, ok := rows[id]; !ok || row.state != stateOpen {
			return Closed()
		}
	}
	return nil
}

// decideAll writes one act on all its rows at once. The rows stay open until Follow sees them leave
// the text.
func (p *reporting) decideAll(ctx context.Context, tx pgx.Tx, a *act) error {
	if len(a.ids) == 0 {
		return nil
	}
	for _, id := range a.ids {
		row := p.rows[id]
		if row.decision != "" && (row.decision != a.decision || row.decidedBy != p.Caller.UserID) {
			a.replaced = append(a.replaced, id)
		}
		p.count(a, row)
	}
	_, err := tx.Exec(ctx, "UPDATE page_proposals SET decision = $2, decided_by = $3, decided_at = now() WHERE id = ANY($1)",
		a.ids, a.decision, p.Caller.UserID)
	return err
}
