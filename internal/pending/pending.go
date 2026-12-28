// SPDX-License-Identifier: Apache-2.0

// Package pending keeps the pending actions of spec 096 (wave MC5): a request of a credential
// that the router did not run, because it needs the person's approval in a signed-in session.
// It stores the request exactly as asked, decides at most once whether it runs, and keeps its
// answer for the credential for an hour. It never runs a request itself: the HTTP layer runs an
// approved one through its router, from the approving session, and hands the answer back here.
//
// The decisions of who may approve, and with which proof, belong to the HTTP layer and the
// identity module; this package holds the one rule that a pending action runs only once, only
// while it is open, and only with the body that was asked.
package pending

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/ids"
	"github.com/kenwerk/kenwerk/internal/outbox"
)

// The limits of spec 096.
const (
	// MaxBody is the largest body a pending action keeps; the request is shown on the page.
	MaxBody = 64 << 10
	// MaxQuery bounds the query of a request that asks.
	MaxQuery = 2 << 10
	// MaxReason bounds what an assistant says about why it asks.
	MaxReason = 500
	// Lifetime is how long a pending action waits for the person.
	Lifetime = 10 * time.Minute
	// ResultKept is how long the answer of an approved action is kept for the credential.
	ResultKept = time.Hour
	// MaxOpenPerPerson is how many pending actions of one person may wait at once.
	MaxOpenPerPerson = 20
	// MaxBatch is how many actions of one credential one approval decides.
	MaxBatch = 20
	// interruptedAfter is when a run that never wrote its answer counts as cut off.
	interruptedAfter = 10 * time.Minute
	// keptAfterEnd is how long a decided or ended row stays; the audit log keeps the history.
	keptAfterEnd = 7 * 24 * time.Hour
	// listLimit bounds the list of what waits for a person.
	listLimit = 100
)

// The states of a pending action.
const (
	StatusPending     = "pending"
	StatusRunning     = "running"
	StatusDone        = "done"
	StatusRefused     = "refused"
	StatusExpired     = "expired"
	StatusInterrupted = "interrupted"
)

// The kinds of credential that ask.
const (
	CredentialToken = "token"
	CredentialGrant = "grant"
)

// The audit events of a pending action.
const (
	EventCreated         = "pending_action.created"
	EventApproved        = "pending_action.approved"
	EventRefused         = "pending_action.refused"
	EventExpired         = "pending_action.expired"
	EventInterrupted     = "pending_action.interrupted"
	EventWrongPerson     = "pending_action.wrong_person"
	EventApprovalRefused = "pending_action.approval_refused"
)

// objectType is how the audit log names a pending action.
const objectType = "pending_action"

// Ask is a request a credential made that waits for approval.
type Ask struct {
	UserID         uuid.UUID
	CredentialKind string
	CredentialID   uuid.UUID
	// Via is the credential as the audit log names it; the approved run carries it on.
	Via            *audit.Via
	AskerName      string
	ServiceAccount bool
	// Spaces is the credential's space limit; nil is every space.
	Spaces []uuid.UUID
	Method string
	Path   string
	Query  string
	Route  string
	Body   []byte
	Reason string
	// Words is a fingerprint of the words the request is about, or nil when it is about none
	// (spec 105, D122).
	Words []byte
	// NeedsSecondFactor and SecretAnswer are what the router says of the route.
	NeedsSecondFactor bool
	SecretAnswer      bool
}

// Action is a stored pending action.
type Action struct {
	ID                uuid.UUID
	UserID            uuid.UUID
	CredentialKind    string
	CredentialID      uuid.UUID
	Via               *audit.Via
	AskerName         string
	ServiceAccount    bool
	Spaces            []uuid.UUID
	Method            string
	Path              string
	Query             string
	Route             string
	Body              []byte
	Digest            []byte
	Reason            string
	Words             []byte
	NeedsSecondFactor bool
	SecretAnswer      bool
	Status            string
	CreatedAt         time.Time
	EndsAt            time.Time
	DecidedAt         *time.Time
	DecidedBy         *uuid.UUID
	ResultStatus      *int
	ResultBody        []byte
}

// Open says whether the action still waits and may be decided at now.
func (a Action) Open(now time.Time) bool { return a.Status == StatusPending && now.Before(a.EndsAt) }

// Service keeps pending actions in PostgreSQL.
type Service struct {
	pool db.Pool
	now  func() time.Time
}

// NewService builds the service.
func NewService(pool db.Pool) *Service { return &Service{pool: pool, now: time.Now} }

// Digest is what the stored request is checked against before it runs: method, path, query
// and body, each ended by a zero byte, so no two requests share one.
func Digest(method, path, query string, body []byte) []byte {
	h := sha256.New()
	for _, part := range [][]byte{[]byte(method), []byte(path), []byte(query), body} {
		h.Write(part)
		h.Write([]byte{0})
	}
	return h.Sum(nil)
}

// CleanReason is what is kept of the reason an assistant gave: one trimmed line of at most
// MaxReason characters, or an error.
func CleanReason(reason string) (string, error) {
	reason = strings.TrimSpace(reason)
	if !utf8.ValidString(reason) || utf8.RuneCountInString(reason) > MaxReason || strings.ContainsAny(reason, "\r\n\x00") {
		return "", apperr.Invalid("A reason is one line of at most 500 characters.")
	}
	return reason, nil
}

func (a Ask) valid() error {
	switch {
	case len(a.Body) > MaxBody:
		return apperr.TooLarge("A request that waits for approval has a body of at most 64 kB.")
	case len(a.Query) > MaxQuery:
		return apperr.TooLarge("A request that waits for approval has a query of at most 2 kB.")
	case a.CredentialKind != CredentialToken && a.CredentialKind != CredentialGrant:
		return fmt.Errorf("pending: credential kind %q", a.CredentialKind)
	case a.Via == nil:
		return errors.New("pending: an asking credential needs its via")
	}
	_, err := CleanReason(a.Reason)
	return err
}

// Create stores a request that waits for the person's approval, and audits it. A person with
// MaxOpenPerPerson open actions gets a refusal: the 21st waits for one of them to end.
func (s *Service) Create(ctx context.Context, c identity.Caller, a Ask) (Action, error) {
	if err := a.valid(); err != nil {
		return Action{}, err
	}
	reason, _ := CleanReason(a.Reason)
	now := s.now().UTC()
	out := Action{ID: ids.New(), UserID: a.UserID, CredentialKind: a.CredentialKind, CredentialID: a.CredentialID,
		Via: a.Via, AskerName: a.AskerName, ServiceAccount: a.ServiceAccount, Spaces: a.Spaces, Method: a.Method,
		Path: a.Path, Query: a.Query, Route: a.Route, Body: bytes.Clone(a.Body), Reason: reason, Words: a.Words,
		NeedsSecondFactor: a.NeedsSecondFactor, SecretAnswer: a.SecretAnswer, Status: StatusPending,
		CreatedAt: now, EndsAt: now.Add(Lifetime)}
	if out.Body == nil {
		out.Body = []byte{}
	}
	out.Digest = Digest(out.Method, out.Path, out.Query, out.Body)
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := openBelowLimit(ctx, tx, a.UserID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO pending_actions (id, user_id, credential_kind, credential_id, via, asker_name,
			service_account, space_ids, method, path, query, route, body, digest, reason, needs_second_factor, secret_answer,
			status, created_at, ends_at, words)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21)`,
			out.ID, out.UserID, out.CredentialKind, out.CredentialID, out.Via, out.AskerName, out.ServiceAccount, out.Spaces,
			out.Method, out.Path, out.Query, out.Route, out.Body, out.Digest, out.Reason, out.NeedsSecondFactor,
			out.SecretAnswer, out.Status, out.CreatedAt, out.EndsAt, out.Words); err != nil {
			return err
		}
		details := map[string]any{"method": out.Method, "route": out.Route, "ends_at": out.EndsAt}
		if _, err := audit.Record(ctx, tx, c.Event(EventCreated, objectType, out.ID.String(), "", details)); err != nil {
			return err
		}
		_, err := outbox.Enqueue(ctx, tx, EventCreated, map[string]any{"pending_action_id": out.ID, "user_id": out.UserID,
			"service_account": out.ServiceAccount})
		return err
	})
	if err != nil {
		return Action{}, err
	}
	return out, nil
}

// openBelowLimit counts the person's open actions under a lock of the person, so two asking at
// the same moment count each other.
func openBelowLimit(ctx context.Context, tx pgx.Tx, userID uuid.UUID) error {
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('pending_actions:' || $1::text, 0))", userID); err != nil {
		return err
	}
	return belowLimit(ctx, tx, userID)
}

// RoomFor refuses a person who has as many requests waiting as they may, before anything is read for one
// more. Create counts again under a lock.
func (s *Service) RoomFor(ctx context.Context, userID uuid.UUID) error {
	return belowLimit(ctx, s.pool, userID)
}

func belowLimit(ctx context.Context, q db.Querier, userID uuid.UUID) error {
	var open int
	if err := q.QueryRow(ctx, "SELECT count(*) FROM pending_actions WHERE user_id = $1 AND status = 'pending' AND ends_at > now()",
		userID).Scan(&open); err != nil {
		return err
	}
	if open >= MaxOpenPerPerson {
		return apperr.TooMany("too_many_pending_actions",
			fmt.Sprintf("%d requests already wait for approval, the most at once. Approve or refuse one in Kenwerk first, or wait until one ends.", MaxOpenPerPerson))
	}
	return nil
}

const actionColumns = `id, user_id, credential_kind, credential_id, via, asker_name, service_account, space_ids, method, path,
	query, route, body, digest, reason, needs_second_factor, secret_answer, status, created_at, ends_at, decided_at, decided_by,
	result_status, result_body, words`

func scanAction(row pgx.Row) (Action, error) {
	var a Action
	err := row.Scan(&a.ID, &a.UserID, &a.CredentialKind, &a.CredentialID, &a.Via, &a.AskerName, &a.ServiceAccount, &a.Spaces,
		&a.Method, &a.Path, &a.Query, &a.Route, &a.Body, &a.Digest, &a.Reason, &a.NeedsSecondFactor, &a.SecretAnswer, &a.Status,
		&a.CreatedAt, &a.EndsAt, &a.DecidedAt, &a.DecidedBy, &a.ResultStatus, &a.ResultBody, &a.Words)
	if errors.Is(err, pgx.ErrNoRows) {
		return Action{}, apperr.NotFound()
	}
	return a, err
}

func collectActions(rows pgx.Rows, err error) ([]Action, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Action{}
	for rows.Next() {
		a, err := scanAction(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// Get reads one pending action. Who may see it is the caller's decision.
func (s *Service) Get(ctx context.Context, id uuid.UUID) (Action, error) {
	return scanAction(s.pool.QueryRow(ctx, "SELECT "+actionColumns+" FROM pending_actions WHERE id = $1", id))
}

// Result reads a pending action for the credential that asked; for any other it does not exist.
func (s *Service) Result(ctx context.Context, id, credentialID uuid.UUID) (Action, error) {
	return scanAction(s.pool.QueryRow(ctx, "SELECT "+actionColumns+" FROM pending_actions WHERE id = $1 AND credential_id = $2",
		id, credentialID))
}

// OpenOfCredential lists the open actions of one credential, oldest first, at most MaxBatch.
func (s *Service) OpenOfCredential(ctx context.Context, credentialID uuid.UUID) ([]Action, error) {
	return collectActions(s.pool.Query(ctx, "SELECT "+actionColumns+` FROM pending_actions
		WHERE credential_id = $1 AND status = 'pending' AND ends_at > now() ORDER BY created_at LIMIT $2`, credentialID, MaxBatch))
}

// OpenFor lists what waits for a person, newest first: their own actions, and for an
// administrator also those of service accounts.
func (s *Service) OpenFor(ctx context.Context, userID uuid.UUID, administrator bool) ([]Action, error) {
	return collectActions(s.pool.Query(ctx, "SELECT "+actionColumns+` FROM pending_actions
		WHERE status = 'pending' AND ends_at > now() AND (user_id = $1 OR ($2 AND service_account))
		ORDER BY created_at DESC LIMIT $3`, userID, administrator, listLimit))
}

// Decision is one person's answer to one or more actions of one credential.
type Decision struct {
	// IDs are the actions decided, the first the one the person opened.
	IDs []uuid.UUID
	// SessionID is the session the person decides in.
	SessionID uuid.UUID
}

// errNotOpen refuses a decision on an action that is no longer waiting, or never was one of
// this credential: it was decided already, it ended, or it is someone else's.
func errNotOpen() error {
	return apperr.Conflict("pending_not_open", "This request no longer waits for approval: it was decided already, or its time ran out.")
}

// ErrChanged refuses an action whose stored request no longer matches its digest, or which the
// router no longer treats as asked: nothing of it runs.
func ErrChanged() error {
	return apperr.Conflict("pending_changed", "This request changed since it was asked, or can no longer be approved. Nothing was done.")
}

// CredentialLive says, inside the transaction of a claim, whether the credential that asked still
// works, and holds it so that its revocation or end waits until the claim is decided.
type CredentialLive func(ctx context.Context, tx pgx.Tx, kind string, credentialID uuid.UUID) (bool, error)

// Claim marks the actions as running for the approving person, all or none, and audits each as
// approved. Only the transaction whose update finds them still pending and inside their time
// claims them, so approving twice at once runs once. In the same transaction live must find
// their credential still working, so an approval never crosses its revocation. It returns them in
// the order asked.
func (s *Service) Claim(ctx context.Context, c identity.Caller, d Decision, live CredentialLive) ([]Action, error) {
	return s.decide(ctx, c, d, StatusRunning, EventApproved, live)
}

// stillAsked lets a refusal go on whatever became of the credential: refusing runs nothing.
func stillAsked(context.Context, pgx.Tx, string, uuid.UUID) (bool, error) { return true, nil }

// Refuse ends the actions without running them, all or none, and audits each.
func (s *Service) Refuse(ctx context.Context, c identity.Caller, d Decision) error {
	_, err := s.decide(ctx, c, d, StatusRefused, EventRefused, stillAsked)
	return err
}

func (s *Service) decide(ctx context.Context, c identity.Caller, d Decision, status, event string, live CredentialLive) ([]Action, error) {
	if len(d.IDs) == 0 || len(d.IDs) > MaxBatch {
		return nil, apperr.Invalid(fmt.Sprintf("Decide 1 to %d requests at once.", MaxBatch))
	}
	var out []Action
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		claimed, err := collectActions(tx.Query(ctx, `UPDATE pending_actions SET status = $2, decided_at = now(), decided_by = $3,
			decided_session = $4
			WHERE id = ANY($1) AND status = 'pending' AND ends_at > now()
			RETURNING `+actionColumns, d.IDs, status, c.UserID, d.SessionID))
		if err != nil {
			return err
		}
		if out, err = inAskedOrder(claimed, d.IDs); err != nil {
			return err
		}
		return checkDecided(ctx, tx, c, decided{Decision: d, event: event, live: live, actions: out})
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// decided is a decision whose actions were claimed in its transaction, before it commits.
type decided struct {
	Decision
	event   string
	live    CredentialLive
	actions []Action
}

// checkDecided checks, inside the decision's transaction, that the credential of the claimed
// actions still works and that each still matches its digest, and audits each. Any refusal rolls
// the claim back whole.
func checkDecided(ctx context.Context, tx pgx.Tx, c identity.Caller, d decided) error {
	// A batch is of one credential (inAskedOrder), so one check holds for all of it.
	ok, err := d.live(ctx, tx, d.actions[0].CredentialKind, d.actions[0].CredentialID)
	if err != nil {
		return err
	}
	if !ok {
		return ErrChanged()
	}
	for _, a := range d.actions {
		if !bytes.Equal(a.Digest, Digest(a.Method, a.Path, a.Query, a.Body)) {
			return ErrChanged()
		}
		details := map[string]any{"route": a.Route, "method": a.Method, "session_id": d.SessionID}
		if _, err := audit.Record(ctx, tx, c.Event(d.event, objectType, a.ID.String(), "", details)); err != nil {
			return err
		}
	}
	return nil
}

// inAskedOrder checks that every asked action was claimed, all of one credential, and orders
// them as asked. Anything less is refused whole, which rolls the claim back.
func inAskedOrder(claimed []Action, asked []uuid.UUID) ([]Action, error) {
	byID := make(map[uuid.UUID]Action, len(claimed))
	for _, a := range claimed {
		byID[a.ID] = a
	}
	out := make([]Action, 0, len(asked))
	for _, id := range asked {
		a, ok := byID[id]
		if !ok || len(byID) != len(asked) || a.CredentialID != claimed[0].CredentialID {
			return nil, errNotOpen()
		}
		out = append(out, a)
	}
	return out, nil
}

// Answer is what an approved action's run answered.
type Answer struct {
	Status int
	// Body is kept for the credential; nil keeps none, as for a route that answers with a secret.
	Body []byte
}

// Finish stores the answer of a claimed action's run for the credential, for ResultKept.
func (s *Service) Finish(ctx context.Context, id uuid.UUID, a Answer) error {
	if len(a.Body) > MaxBody {
		return fmt.Errorf("pending: an answer of %d bytes is kept whole", len(a.Body))
	}
	tag, err := s.pool.Exec(ctx, `UPDATE pending_actions SET status = 'done', result_status = $2, result_body = $3,
		result_until = now() + make_interval(secs => $4) WHERE id = $1 AND status = 'running'`, id, a.Status, a.Body, ResultKept.Seconds())
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return fmt.Errorf("pending: action %s was not running", id)
	}
	return nil
}

// RecordWrongPerson notes that someone who may not decide an action opened it or tried to: the
// phishing guard of the MCP specification.
func (s *Service) RecordWrongPerson(ctx context.Context, c identity.Caller, id uuid.UUID) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		_, err := audit.Record(ctx, tx, c.Event(EventWrongPerson, objectType, id.String(), "", nil))
		return err
	})
}

// RecordApprovalRefused notes a refused try to approve or refuse an action, with why, in a
// transaction of its own: the refusal itself rolled back whatever it started.
func (s *Service) RecordApprovalRefused(ctx context.Context, c identity.Caller, id uuid.UUID, reason string) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		_, err := audit.Record(ctx, tx, c.Event(EventApprovalRefused, objectType, id.String(), "", map[string]any{"reason": reason}))
		return err
	})
}

// purgeCaller is the system actor of the cleanup.
var purgeCaller = identity.SystemCaller("pending-actions")

// Purge ends actions past their time and runs that were cut off, each audited, removes kept
// answers after their hour, and removes rows a week after they ended.
func (s *Service) Purge(ctx context.Context) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := endWith(ctx, tx, `UPDATE pending_actions SET status = 'expired', decided_at = now()
			WHERE status = 'pending' AND ends_at <= now() RETURNING id`, EventExpired); err != nil {
			return err
		}
		if err := endWith(ctx, tx, `UPDATE pending_actions SET status = 'interrupted'
			WHERE status = 'running' AND decided_at <= now() - make_interval(secs => $1) RETURNING id`, EventInterrupted,
			interruptedAfter.Seconds()); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE pending_actions SET result_body = NULL
			WHERE result_body IS NOT NULL AND result_until <= now()`); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM pending_actions WHERE status NOT IN ('pending', 'running')
			AND COALESCE(decided_at, ends_at) <= now() - make_interval(secs => $1)`, keptAfterEnd.Seconds())
		return err
	})
}

// endWith runs an update that ends actions and audits each it returns.
func endWith(ctx context.Context, tx pgx.Tx, sql, event string, args ...any) error {
	rows, err := tx.Query(ctx, sql, args...)
	if err != nil {
		return err
	}
	ended, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return err
	}
	for _, id := range ended {
		if _, err := audit.Record(ctx, tx, purgeCaller.Event(event, objectType, id.String(), "", nil)); err != nil {
			return err
		}
	}
	return nil
}
