// SPDX-License-Identifier: Apache-2.0

// Package alerts tells the administrators what needs a person (spec 113, SEC-655, SEC-656): a
// failed check of the audit chain, a new administrator, a recovered access, many failed logins
// and a burst of refusals. A periodic task runs the rules; an alert goes by mail to every
// administrator, at most once per kind an hour, and is audited whether or not mail went.
package alerts

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/identity"
)

// The kinds of alert (D6).
const (
	KindChainFailed        = "chain_failed"
	KindAdministratorAdded = "administrator_added"
	KindAccessRecovered    = "access_recovered"
	KindFailedLogins       = "failed_logins"
	KindRefusals           = "refusals"
)

// ActionRaised is the audit action of an alert (D9).
const ActionRaised = "alert.raised"

// systemActor is who raises an alert in the audit log.
const systemActor = "alerts"

// The thresholds and the cap (D4, D6). The product owner may want other numbers.
const (
	// MailAtMostEvery is how often one kind of alert is mailed at most.
	MailAtMostEvery = time.Hour
	// BurstWindow is how far back failed logins and refusals are counted.
	BurstWindow = 15 * time.Minute
	// FailedLoginsBurst is how many failed logins in BurstWindow raise an alert.
	FailedLoginsBurst = 50
	// RefusalsBurst is how many refusals in BurstWindow raise an alert.
	RefusalsBurst = 100
)

// The audit actions the rules read.
const (
	actionAuditVerified  = "audit.verified"
	actionAccessRecover  = "access.recovered"
	actionAccessDenied   = "access.denied"
	auditCheckActor      = "worker"
	actionLogin          = "auth.login"
	actionLoginFactor    = "auth.login_mfa"
	resultFailure        = audit.ResultFailure
	resultDenied         = audit.ResultDenied
	adminSeenStatement   = "SELECT user_id FROM alert_administrators"
	adminForgetStatement = "DELETE FROM alert_administrators WHERE NOT (user_id = ANY($1))"
)

// Mail is one alert as it waits in the queue, sealed, for one administrator. It holds a kind
// and a count, never a name, an address or a path (D8).
type Mail struct {
	Kind  string    `json:"kind"`
	Count int       `json:"count"`
	At    time.Time `json:"at"`
}

// Mailer queues an alert for one administrator. Ready says whether a mail server is in force.
type Mailer interface {
	Ready() bool
	Queue(ctx context.Context, q db.Querier, recipient uuid.UUID, m Mail) error
}

// Service runs the rules and writes the mail of an alert.
type Service struct {
	pool     *pgxpool.Pool
	identity *identity.Service
	mailer   Mailer
	// console is the address of the console, such as https://wiki.example.com/admin.
	console string
	now     func() time.Time
}

// NewService creates the service. console is the address of the console the mails link to.
func NewService(pool *pgxpool.Pool, id *identity.Service, mailer Mailer, console string) *Service {
	return &Service{pool: pool, identity: id, mailer: mailer, console: console, now: time.Now}
}

// state is the row of one kind in alert_state.
type state struct {
	seenSeq      int64
	waiting      bool
	waitingCount int
	// toldAt is when the kind was last told: mailed, or without mail only audited.
	toldAt *time.Time
}

// found is what a rule saw in one run: whether something is new, how many, and where the rule
// now stands.
type found struct {
	raised  bool
	count   int
	seenSeq int64
}

// rule decides one kind. A rule with a seed looks only forward: its first run stores where things
// stand and raises nothing, so an upgrade does not mail about the past (D7).
type rule struct {
	kind  string
	check func(ctx context.Context, tx pgx.Tx, st state, now time.Time) (found, error)
	seed  func(ctx context.Context, tx pgx.Tx) (int64, error)
	// merge folds a new count into one that waits for the cap.
	merge func(waiting, fresh int) int
}

func addCounts(waiting, fresh int) int { return waiting + fresh }

func largerCount(waiting, fresh int) int { return max(waiting, fresh) }

// rules are the five kinds, in the order they run.
func (s *Service) rules() []rule {
	return []rule{
		{kind: KindChainFailed, check: cursorRule(actionAuditVerified, auditCheckActor, resultFailure),
			seed: cursorSeed(actionAuditVerified, auditCheckActor, resultFailure), merge: addCounts},
		{kind: KindAdministratorAdded, check: s.checkAdministrators, seed: s.seedAdministrators, merge: addCounts},
		{kind: KindAccessRecovered, check: cursorRule(actionAccessRecover, "", ""),
			seed: cursorSeed(actionAccessRecover, "", ""), merge: addCounts},
		{kind: KindFailedLogins, check: burstRule([]string{actionLogin, actionLoginFactor}, resultFailure, FailedLoginsBurst),
			merge: largerCount},
		{kind: KindRefusals, check: burstRule([]string{actionAccessDenied}, resultDenied, RefusalsBurst), merge: largerCount},
	}
}

// cursorRule raises when events of an action came after the last one the rule saw.
func cursorRule(action, actor, result string) func(context.Context, pgx.Tx, state, time.Time) (found, error) {
	return func(ctx context.Context, tx pgx.Tx, st state, _ time.Time) (found, error) {
		m, err := audit.MarkAfter(ctx, tx, action, actor, result, st.seenSeq)
		if err != nil {
			return found{}, err
		}
		return found{raised: m.After > 0, count: m.After, seenSeq: max(m.Newest, st.seenSeq)}, nil
	}
}

// cursorSeed starts a cursor rule at the newest event there is.
func cursorSeed(action, actor, result string) func(context.Context, pgx.Tx) (int64, error) {
	return func(ctx context.Context, tx pgx.Tx) (int64, error) {
		m, err := audit.MarkAfter(ctx, tx, action, actor, result, 0)
		return m.Newest, err
	}
}

// burstRule raises when at least threshold events happened within BurstWindow. It counts only
// what came after the kind was last told, so one burst is told once.
func burstRule(actions []string, result string, threshold int) func(context.Context, pgx.Tx, state, time.Time) (found, error) {
	return func(ctx context.Context, tx pgx.Tx, st state, now time.Time) (found, error) {
		since := now.Add(-BurstWindow)
		if st.toldAt != nil && st.toldAt.After(since) {
			since = *st.toldAt
		}
		n, err := audit.CountSince(ctx, tx, actions, result, since)
		if err != nil {
			return found{}, err
		}
		return found{raised: n >= threshold, count: n, seenSeq: st.seenSeq}, nil
	}
}

// checkAdministrators raises for every account that holds administrator and did not when the
// rule last looked, and forgets those that no longer hold it (D7).
func (s *Service) checkAdministrators(ctx context.Context, tx pgx.Tx, st state, _ time.Time) (found, error) {
	now, err := s.identity.AdministratorIDs(ctx, tx)
	if err != nil {
		return found{}, err
	}
	rows, err := tx.Query(ctx, adminSeenStatement)
	if err != nil {
		return found{}, err
	}
	seenList, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return found{}, err
	}
	seen := make(map[uuid.UUID]bool, len(seenList))
	for _, id := range seenList {
		seen[id] = true
	}
	if _, err := tx.Exec(ctx, adminForgetStatement, now); err != nil {
		return found{}, err
	}
	added := 0
	for _, id := range now {
		if seen[id] {
			continue
		}
		if _, err := tx.Exec(ctx, "INSERT INTO alert_administrators (user_id) VALUES ($1)", id); err != nil {
			return found{}, err
		}
		added++
	}
	return found{raised: added > 0, count: added, seenSeq: st.seenSeq}, nil
}

// seedAdministrators stores the administrators of now without raising anything.
func (s *Service) seedAdministrators(ctx context.Context, tx pgx.Tx) (int64, error) {
	_, err := s.checkAdministrators(ctx, tx, state{}, time.Time{})
	return 0, err
}

// Run runs every rule once. Each kind has a transaction of its own, so a rule that fails leaves
// the others to run; the first failure is returned, with its kind.
func (s *Service) Run(ctx context.Context) error {
	var first error
	for _, r := range s.rules() {
		err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error { return s.runRule(ctx, tx, r) })
		if err != nil && first == nil {
			first = fmt.Errorf("alerts: %s: %w", r.kind, err)
		}
	}
	return first
}

// runRule runs one rule under the lock of its row, and tells the administrators when it raised
// something and the cap allows it.
func (s *Service) runRule(ctx context.Context, tx pgx.Tx, r rule) error {
	st, isNew, err := lockState(ctx, tx, r.kind)
	if err != nil {
		return err
	}
	if isNew && r.seed != nil {
		return r.seedState(ctx, tx)
	}
	now := s.now()
	st, err = r.apply(ctx, tx, st, now)
	if err != nil {
		return err
	}
	ready := s.mailer.Ready()
	// Without mail nothing waits: a mail about an old burst helps nobody (D5).
	if !st.waiting || (ready && st.toldAt != nil && now.Sub(*st.toldAt) < MailAtMostEvery) {
		return saveState(ctx, tx, r.kind, st)
	}
	if err := s.tell(ctx, tx, r.kind, st.waitingCount, now, ready); err != nil {
		return err
	}
	st.toldAt, st.waiting, st.waitingCount = &now, false, 0
	return saveState(ctx, tx, r.kind, st)
}

// seedState notes where a new rule starts, so its first run looks only forward (D7).
func (r rule) seedState(ctx context.Context, tx pgx.Tx) error {
	seq, err := r.seed(ctx, tx)
	if err != nil {
		return err
	}
	return saveState(ctx, tx, r.kind, state{seenSeq: seq})
}

// apply runs the check of a rule and adds what it raised to what waits.
func (r rule) apply(ctx context.Context, tx pgx.Tx, st state, now time.Time) (state, error) {
	f, err := r.check(ctx, tx, st, now)
	if err != nil {
		return st, err
	}
	st.seenSeq = f.seenSeq
	if f.raised {
		st.waiting, st.waitingCount = true, r.merge(st.waitingCount, f.count)
	}
	return st, nil
}

// tell queues the alert for every administrator while mail is ready, and audits it either way.
func (s *Service) tell(ctx context.Context, tx pgx.Tx, kind string, count int, now time.Time, ready bool) error {
	mailed := 0
	if ready {
		recipients, err := s.identity.AdministratorRecipients(ctx, tx)
		if err != nil {
			return err
		}
		m := Mail{Kind: kind, Count: count, At: now.UTC()}
		for _, r := range recipients {
			if err := s.mailer.Queue(ctx, tx, r.ID, m); err != nil {
				return err
			}
		}
		mailed = len(recipients)
	}
	_, err := audit.Record(ctx, tx, identity.SystemCaller(systemActor).Event(ActionRaised, "alert", kind, "",
		map[string]any{"kind": kind, "count": count, "recipients": mailed, "mailed": mailed > 0}))
	return err
}

// lockState reads the row of a kind under a lock, making it first when there is none.
func lockState(ctx context.Context, tx pgx.Tx, kind string) (state, bool, error) {
	tag, err := tx.Exec(ctx, "INSERT INTO alert_state (kind) VALUES ($1) ON CONFLICT (kind) DO NOTHING", kind)
	if err != nil {
		return state{}, false, err
	}
	var st state
	err = tx.QueryRow(ctx, `SELECT seen_seq, waiting, waiting_count, told_at FROM alert_state WHERE kind = $1 FOR UPDATE`,
		kind).Scan(&st.seenSeq, &st.waiting, &st.waitingCount, &st.toldAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return state{}, false, fmt.Errorf("alerts: the row of %s went", kind)
	}
	return st, tag.RowsAffected() == 1, err
}

func saveState(ctx context.Context, tx pgx.Tx, kind string, st state) error {
	_, err := tx.Exec(ctx, `UPDATE alert_state SET seen_seq = $2, waiting = $3, waiting_count = $4, told_at = $5
		WHERE kind = $1`, kind, st.seenSeq, st.waiting, st.waitingCount, st.toldAt)
	return err
}
