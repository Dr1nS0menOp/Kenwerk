// SPDX-License-Identifier: Apache-2.0

package worktask

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/outbox"
)

// leavingEvents are the events of a person who can no longer act: their object is the person.
var leavingEvents = []string{"user.disabled", "user.expired", "user.anonymised"}

// rightsEvents are the events after which what some people hold may have changed, directly or
// through a group or a role: their object is the group, the role or the person, and the service
// asks the directory what each asker holds now instead of reading them.
var rightsEvents = []string{"permission.global.revoked", "group.member_removed", "group.deleted",
	"role.assigned", "role.changed", "role.deleted"}

// Handle takes one event from the stream. A person who is disabled, whose account expired or who
// was anonymised has the requests cancelled that have not begun to run (CSL-946), and after a
// change of rights every request whose asker no longer holds what its tier needs is cancelled
// (D42): the worker never reads the people, so the server, which does, takes them back. A task
// that runs ends by its limit, and one the person cannot confirm any more waits for no code (D29).
func (s *Service) Handle(ctx context.Context, m outbox.Message) error {
	switch {
	case slices.Contains(leavingEvents, m.Type):
		return s.cancelOfPersonWhoLeft(ctx, m)
	case slices.Contains(rightsEvents, m.Type):
		_, err := s.CancelUnentitled(ctx)
		return err
	}
	return nil
}

func (s *Service) cancelOfPersonWhoLeft(ctx context.Context, m outbox.Message) error {
	var p struct {
		ObjectID string `json:"object_id"`
	}
	if err := json.Unmarshal(m.Payload, &p); err != nil {
		return fmt.Errorf("worktask: read the person who left: %w", err)
	}
	person, err := uuid.Parse(p.ObjectID)
	if err != nil {
		return fmt.Errorf("worktask: read the person who left: %w", err)
	}
	_, err = s.CancelOf(ctx, person, "the person who asked can no longer act")
	return err
}

// permissionOf is the global permission a person needs to ask for a task of the tier: the second
// and third tier need system administration, the first an administrator (D26).
func permissionOf(t Tier) string {
	if t >= TierFreshLogin {
		return identity.PermSystemAdministrator
	}
	return identity.PermAdministrator
}

// waitingRequest is a request that has not begun to run, as far as the right of its asker goes.
type waitingRequest struct {
	ID          uuid.UUID
	Kind        string
	Params      Params
	RequestedBy uuid.UUID
}

// waitingRequests lists the requests that have not begun to run and name their asker.
func (s *Service) waitingRequests(ctx context.Context) ([]waitingRequest, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, kind, params, requested_by FROM ops.tasks
		WHERE state IN ($1, $2, $3) AND requested_by IS NOT NULL`, StateRequested, StateAwaitingCode, StateConfirmed)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[waitingRequest])
}

// entitled says whether the asker of the request still holds what its tier needs. The tier is the
// one the kind judges now, so a column made lower than the kind says keeps nothing. A request this
// release cannot judge, a kind it does not know or params the kind no longer accepts, is held to
// the highest tier that needs a person: the column is not trusted, so what cannot be judged is
// denied to all but a system administrator.
func (s *Service) entitled(ctx context.Context, w waitingRequest) (bool, error) {
	tier := TierCode
	if _, judged, err := s.currentKinds().Judge(w.Kind, w.Params); err == nil {
		tier = judged
	}
	return s.people.HasGlobalPermission(ctx, w.RequestedBy, permissionOf(tier))
}

// CancelUnentitled cancels every request that has not begun to run whose asker no longer holds
// what the tier of the request needs, and reports how many. The open tasks are at most one per
// kind, so the cost is a few reads of the directory after a change of rights.
func (s *Service) CancelUnentitled(ctx context.Context) (int, error) {
	list, err := s.waitingRequests(ctx)
	if IsMissingTable(err) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	var cancelled int
	for _, w := range list {
		holds, err := s.entitled(ctx, w)
		if err != nil {
			return cancelled, err
		}
		if holds {
			continue
		}
		n, err := s.cancelEntry(ctx, w.ID)
		if err != nil {
			return cancelled, err
		}
		cancelled += n
	}
	return cancelled, nil
}

// cancelEntry takes one request back because its asker lost a right it needed.
func (s *Service) cancelEntry(ctx context.Context, id uuid.UUID) (int, error) {
	var n int
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		n, err = cancelOne(ctx, tx, identity.SystemCaller("worktask"), `WHERE id = $1`, id, "the person who asked no longer holds the right the task needs")
		return err
	})
	return n, err
}
