// SPDX-License-Identifier: Apache-2.0

package collab

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/document"
	"github.com/kenwerk/kenwerk/internal/features"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/keys"
	"github.com/kenwerk/kenwerk/internal/permissions"
	"github.com/kenwerk/kenwerk/internal/proposals"
)

// A decision that the server applies travels to the service with the new text and comes back in the
// store of that text, so one transaction keeps both (spec 105, section 4.9). It is sealed: the
// service can neither read nor change it.

// decisionPurpose keeps a sealed decision apart from every other sealed value; the id of the page
// follows it, so a decision about one page opens for no other.
const decisionPurpose = "collab decision v1:"

// decisionLifetime is how long after it was made a decision can still be stored. The service waits
// longer than this for its store, so once it lets people in again nothing can be kept any more.
const decisionLifetime = 8 * time.Second

// sealedDecision is what the server decided about one page, and for whom.
type sealedDecision struct {
	Person uuid.UUID            `json:"person"`
	Meta   identity.RequestMeta `json:"meta"`
	// Spaces are those the credential of the request is limited to, or nil.
	Spaces    []uuid.UUID         `json:"spaces"`
	Decisions proposals.Decisions `json:"decisions"`
	// Text is the hash of the decided text as the working gate leaves it.
	Text []byte `json:"text"`
	// Generation is that of the shared text the decided one was made from, or nil when it was made from
	// the shared draft itself.
	Generation *int `json:"generation"`
	// Ends is on the clock of the database, which every node shares.
	Ends time.Time `json:"ends"`
}

func (d sealedDecision) caller() identity.Caller {
	return identity.Caller{UserID: d.Person, Meta: d.Meta}
}

func hashOf(text []byte) []byte {
	sum := sha256.Sum256(text)
	return sum[:]
}

func (d sealedDecision) seal(k *keys.Keyring, pageID uuid.UUID) (string, error) {
	plain, err := json.Marshal(d)
	if err != nil {
		return "", err
	}
	sealed, err := k.Seal(plain, decisionPurpose+pageID.String())
	return base64.StdEncoding.EncodeToString(sealed), err
}

// openDecision reads a decision about this page. Every fault gets one answer, which says nothing about
// what is wrong.
func openDecision(k *keys.Keyring, pageID uuid.UUID, raw string) (sealedDecision, error) {
	var d sealedDecision
	sealed, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		return d, badDecision()
	}
	plain, err := k.Open(sealed, decisionPurpose+pageID.String())
	if err != nil {
		return d, badDecision()
	}
	return d, json.Unmarshal(plain, &d)
}

func badDecision() error { return apperr.Invalid("This decision is not valid for this text.") }

func decisionTooLate() error {
	return apperr.Unreachable("decision_too_late", "The decision came too late to be kept. Nothing changed.")
}

func changedMeanwhile() error {
	return apperr.Conflict("text_changed", "The text changed while it was decided. Nothing changed.")
}

// mayDecide checks that a person may edit the page and that suggest mode is on.
func (s *Service) mayDecide(ctx context.Context, q db.Querier, person, pageID uuid.UUID) error {
	if err := s.perms.RequirePage(ctx, q, person, pageID, permissions.PageEdit, uuid.Nil); err != nil {
		return err
	}
	return s.options.Parts.RequireExperimental(ctx, q, features.ExperimentalSuggestMode)
}

// timeLeft is how long a decision can still be stored, by the clock of the database as it runs on
// during a transaction.
func timeLeft(ctx context.Context, q db.Querier, ends time.Time) (time.Duration, error) {
	var seconds float64
	err := q.QueryRow(ctx, "SELECT extract(epoch FROM $1::timestamptz - clock_timestamp())::float8", ends).Scan(&seconds)
	return time.Duration(seconds * float64(time.Second)), err
}

// withinTime runs keep and refuses what it did when the decision ended meanwhile. A statement that
// waits for a lock is stopped at that time, and the clock is read again as the last statement. The
// transaction itself keeps the context of the request, so a commit that has begun is never cut off
// by the end of the decision.
func withinTime(ctx context.Context, q db.Querier, ends time.Time, keep func(ctx context.Context) error) error {
	left, err := timeLeft(ctx, q, ends)
	if err != nil {
		return err
	}
	if left <= 0 {
		return decisionTooLate()
	}
	bounded, cancel := context.WithTimeout(ctx, left)
	defer cancel()
	if err := keep(bounded); err != nil {
		if bounded.Err() != nil && ctx.Err() == nil {
			return decisionTooLate()
		}
		return err
	}
	left, err = timeLeft(ctx, q, ends)
	if err == nil && left <= 0 {
		return decisionTooLate()
	}
	return err
}

// storeDecision keeps a decided text and records the decision, both or neither. It never commits after
// the decision ended: the service then lets people in with the text of before.
func (s *Service) storeDecision(ctx context.Context, pageID uuid.UUID, in Stored, doc document.Node, text []byte) error {
	d, err := openDecision(s.options.Keyring, pageID, in.Decision)
	if err != nil {
		return err
	}
	if !bytes.Equal(d.Text, hashOf(text)) {
		return badDecision()
	}
	// A shared draft names who wrote it, and a live document needs a last writer: whoever decided.
	in.Authors = []uuid.UUID{d.Person}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		return withinTime(ctx, tx, d.Ends, func(ctx context.Context) error {
			return s.keepDecided(ctx, tx, pageID, in, doc, text, d)
		})
	})
}

// requireCredential refuses a decision whose credential ended while the service worked. It holds the
// credential, so ending it waits for this store. A browser has none, and its session is not asked.
func (s *Service) requireCredential(ctx context.Context, tx pgx.Tx, via *audit.Via) error {
	if via == nil {
		return nil
	}
	live, err := s.options.CredentialLive(ctx, tx, via)
	if err == nil && !live {
		return apperr.Forbidden()
	}
	return err
}

// takeFrom refuses a decision that was made from an older shared text than the one of now. One made from
// it brings it into the shared draft.
func (d sealedDecision) takeFrom(shared *proposals.SharedBefore) error {
	if d.Generation != nil {
		if shared.Document == nil || shared.Generation != *d.Generation {
			return changedMeanwhile()
		}
		shared.Taken = *d.Generation
	}
	return nil
}

// keepDecided writes the text, records the decision and lets the index follow. The locks are taken in
// the order of every store, and the audit log comes last, because its chain is one for everybody. The
// credential comes first, as in an approval, which holds it before the request runs.
func (s *Service) keepDecided(ctx context.Context, tx pgx.Tx, pageID uuid.UUID, in Stored, doc document.Node, text []byte, d sealedDecision) error {
	if err := s.requireCredential(ctx, tx, d.Meta.Via); err != nil {
		return err
	}
	live, err := writeShared(ctx, tx, pageID, in, text)
	if err != nil {
		return err
	}
	if err := s.tellLiveStored(ctx, tx, pageID, live, in.Authors); err != nil {
		return err
	}
	shared, err := s.lockSharedBefore(ctx, tx, pageID, in)
	if err != nil {
		return err
	}
	if err := d.takeFrom(&shared); err != nil {
		return err
	}
	found, caller := document.Proposals(doc), d.caller()
	recorded, err := proposals.DecideByServer(ctx, tx, pageID, caller, d.Decisions, proposals.IDsOf(found))
	if err != nil {
		return err
	}
	// The request was allowed a moment ago. What counts is now, inside the spaces of its credential.
	ctx = permissions.WithCredentialSpaces(ctx, d.Person, d.Spaces)
	if err := s.mayDecide(ctx, tx, d.Person, pageID); err != nil {
		return err
	}
	err = proposals.FollowTogether(ctx, tx, proposals.Store{PageID: pageID, InstanceID: s.options.InstanceID,
		Found: found, Editors: in.Authors, PartOn: true, MayEdit: s.mayEdit(tx, pageID), By: &caller,
		Accepted: func(ctx context.Context, tx pgx.Tx) error { return nameAcceptedLate(ctx, tx, pageID) }}, shared)
	if err != nil {
		return err
	}
	return recorded.Announce(ctx, tx)
}
