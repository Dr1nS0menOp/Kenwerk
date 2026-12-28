// SPDX-License-Identifier: Apache-2.0

package collab

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/document"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/permissions"
	"github.com/kenwerk/kenwerk/internal/proposals"
)

// decideTries is how often a decision is made when the text changes under it: once more.
const decideTries = 2

// errTextChanged says that the text changed between the read and the store, so nothing was kept.
var errTextChanged = errors.New("collab: the text changed while it was decided")

func beingEdited() error {
	return apperr.Conflict("being_edited", "Somebody is editing this page, so nothing changed. Try again when they are done, or decide in the editor.")
}

// unreachable carries the cause for the log. The answer to a store can get lost on its way back, so
// the words do not say that nothing changed.
func unreachable(cause error) error {
	return fmt.Errorf("%w: %v", apperr.Unreachable("editing_service_unreachable",
		"The editing service gave no usable answer. List the proposals before you try again: the decision may have been made."), cause)
}

// DecideProposals applies decisions about proposals to the text people type together, while nobody
// does, and records them with it (spec 105, section 4.9). No lock is held while the service works: its
// store takes the same ones.
func (s *Service) DecideProposals(ctx context.Context, c identity.Caller, pageID uuid.UUID, r proposals.Request) (proposals.Counts, error) {
	if err := r.Check(); err != nil {
		return proposals.Counts{}, err
	}
	if err := s.mayDecide(ctx, s.pool, c.UserID, pageID); err != nil {
		return proposals.Counts{}, err
	}
	for range decideTries {
		decided, err := s.decideOnce(ctx, c, pageID, &r)
		if errors.Is(err, errTextChanged) {
			continue
		}
		if err != nil {
			return proposals.Counts{}, err
		}
		return decided.Counts(), nil
	}
	return proposals.Counts{}, beingEdited()
}

// decideOnce reads the text, decides in it and has the service put the result in its place. It writes
// ids in place of "all" in the request, so a second try decides about what was there at the first.
func (s *Service) decideOnce(ctx context.Context, c identity.Caller, pageID uuid.UUID, r *proposals.Request) (proposals.Decisions, error) {
	draft, err := s.readDraft(ctx, pageID)
	if err != nil {
		return proposals.Decisions{}, unreachable(err)
	}
	if draft.Editing {
		return proposals.Decisions{}, beingEdited()
	}
	from, err := s.textToDecide(ctx, pageID, draft)
	if err != nil {
		return proposals.Decisions{}, err
	}
	d, err := r.In(ctx, s.pool, pageID, c.UserID, from.text)
	if err != nil || d.Empty() {
		return d, err
	}
	r.Decisions, r.All = d, ""
	asked, err := s.replacementFor(ctx, c, pageID, from, d)
	if err != nil {
		return d, err
	}
	asked.Mark = draft.Mark
	result, err := s.replaceDraft(ctx, pageID, asked)
	if err != nil {
		return d, unreachable(err)
	}
	return d, s.outcomeOf(ctx, c, pageID, result)
}

// decidable is the text a decision is about.
type decidable struct {
	text document.Node
	// shared is where the text comes from when it is not the shared draft itself, else nil.
	shared *proposals.SharedText
}

// textToDecide gives the text a decision is about: that of the shared draft, or the proposals people
// shared before the service was there, when the draft is still to be filled from those.
func (s *Service) textToDecide(ctx context.Context, pageID uuid.UUID, draft heldDraft) (decidable, error) {
	var ownWords bool
	var base int
	err := s.pool.QueryRow(ctx, "SELECT "+standingOfDraft, pageID).Scan(&ownWords, &base)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return decidable{}, err
	}
	if !ownWords {
		shared, err := s.sharedBefore(ctx, pageID, base)
		if err != nil {
			return decidable{}, err
		}
		if shared.Document != nil {
			text, err := s.openOnly(ctx, pageID, shared)
			return decidable{text: text, shared: &shared}, err
		}
	}
	if draft.State == stateNone {
		return decidable{}, nil // it holds no proposal, so none can be decided
	}
	text, err := document.Parse(draft.Document)
	return decidable{text: text}, err
}

// openOnly is a shared text without the proposals that were decided since: people can decide those one
// by one in the editor, and the index takes none of them back.
func (s *Service) openOnly(ctx context.Context, pageID uuid.UUID, shared proposals.SharedText) (document.Node, error) {
	text, err := shared.Text()
	if err != nil {
		return document.Node{}, err
	}
	standings, err := proposals.Standings(ctx, s.pool, pageID, proposals.IDsOf(document.Proposals(text)))
	return proposals.Settle(text, uuid.Nil, standings), err
}

// replacementFor is what the service puts in the place of the shared draft: the decided text, and the
// sealed decision that its store hands back.
func (s *Service) replacementFor(ctx context.Context, c identity.Caller, pageID uuid.UUID, from decidable, d proposals.Decisions) (replacement, error) {
	asked := replacement{Hidden: true, Ended: d.IDs()}
	sealed := sealedDecision{Person: c.UserID, Meta: c.Meta, Spaces: permissions.CredentialSpaces(ctx), Decisions: d}
	if from.shared != nil {
		asked.Title, asked.Base, sealed.Generation = &from.shared.Title, &from.shared.BaseVersion, &from.shared.Generation
	}
	// The gate leaves out what is not needed, which would change blocks that no decision touches. So
	// the service gets the text as it was, and the gate looks at a copy, as the store does again.
	gated, err := d.Apply(from.text)
	if err != nil {
		return asked, err
	}
	raw, err := document.Marshal(gated)
	if err != nil {
		return asked, err
	}
	sealed.Text = hashOf(raw)
	if asked.Document, err = document.Marshal(d.Resolve(from.text)); err != nil {
		return asked, err
	}
	err = s.pool.QueryRow(ctx, "SELECT clock_timestamp() + make_interval(secs => $1)", decisionLifetime.Seconds()).Scan(&sealed.Ends)
	if err != nil {
		return asked, err
	}
	asked.Decision, err = sealed.seal(s.options.Keyring, pageID)
	return asked, err
}

// outcomeOf says to the caller how a replace ended; nil when it was done.
func (s *Service) outcomeOf(ctx context.Context, c identity.Caller, pageID uuid.UUID, result replaceResult) error {
	switch result {
	case resultDone:
		return nil
	case resultBeingEdited:
		return beingEdited()
	case resultChanged:
		return errTextChanged
	case resultTooMuch:
		return apperr.Conflict("too_much_at_once", "This changes more of the page than the server does in one go, so nothing changed. Name fewer proposals, or decide in the editor.")
	case resultRefused:
		return apperr.RefusedText()
	case resultClosed:
		return proposals.Closed()
	case resultForbidden:
		// The right ended after it was checked here. Asking again gives the answer that fits now.
		if err := s.mayDecide(ctx, s.pool, c.UserID, pageID); err != nil {
			return err
		}
		return apperr.Forbidden()
	}
	return unreachable(fmt.Errorf("a replace ended as %q", result))
}
