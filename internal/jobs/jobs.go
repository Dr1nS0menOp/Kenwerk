// SPDX-License-Identifier: Apache-2.0

// Package jobs runs background work in the worker role: queued jobs (imports)
// and periodic tasks. Both are coordinated through PostgreSQL, so they behave
// the same with one worker or many, and need no extra moving parts.
package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/apperr"
	"github.com/kenwerk/kenwerk/internal/audit"
	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/identity"
	"github.com/kenwerk/kenwerk/internal/ids"
	"github.com/kenwerk/kenwerk/internal/metrics"
	"github.com/kenwerk/kenwerk/internal/outbox"
	"github.com/kenwerk/kenwerk/internal/tracing"
)

// Job statuses.
const (
	StatusQueued  = "queued"
	StatusRunning = "running"
	StatusDone    = "done"
	StatusFailed  = "failed"
)

// ErrNotYet is what a handler returns when its job must wait for its turn, such as a limit
// on how many of a kind run at once. The job goes back to the queue, and rests there for a
// second before it is taken again, so it neither spins nor holds up the jobs behind it.
var ErrNotYet = errors.New("jobs: not yet")

// ErrCancelled is what a handler returns, wrapped, when what its job was queued for is gone, such
// as the run of a rule that was deleted. The job ends done with a result that says it was
// cancelled: nothing failed, so it is not logged as an error and does not count among the jobs that
// failed. A job keeps the statuses it always had, so no reader of them changes.
var ErrCancelled = errors.New("jobs: cancelled, what the job was for is gone")

// NotYetFor is ErrNotYet for a handler that backs off: the job rests this long before it is taken
// again. A rest under a second is the second of ErrNotYet.
func NotYetFor(rest time.Duration) error { return notYet{rest: rest} }

// notYet is the error of NotYetFor.
type notYet struct{ rest time.Duration }

func (e notYet) Error() string { return ErrNotYet.Error() }

func (e notYet) Unwrap() error { return ErrNotYet }

// restBeyondASecond is how much longer than the second of ErrNotYet the handler asked the job to
// rest; zero for plain ErrNotYet.
func restBeyondASecond(err error) time.Duration {
	var later notYet
	if !errors.As(err, &later) || later.rest <= time.Second {
		return 0
	}
	return later.rest - time.Second
}

// Job is one unit of queued work.
type Job struct {
	ID         uuid.UUID       `json:"id"`
	Kind       string          `json:"kind"`
	Status     string          `json:"status"`
	Payload    json.RawMessage `json:"-"`
	Result     json.RawMessage `json:"result"`
	CreatedBy  uuid.UUID       `json:"created_by"`
	CreatedAt  time.Time       `json:"created_at"`
	FinishedAt *time.Time      `json:"finished_at"`
	// Via is the app or token that asked for the job; nil for a job asked for in the browser.
	Via *audit.Via `json:"-"`

	// waited is how long the job stood in the queue at its claim, by the database's clock, and
	// firstClaim says it was claimed for the first time. Only claimNext sets them.
	waited     time.Duration
	firstClaim bool

	// claimedAt is the start that the claim of the running job wrote. A job that is retried keeps its
	// id, so the start tells this claim from a later one of the same job.
	claimedAt time.Time
}

// Meta is what an audit event of the job says of its request: the job itself, and the credential
// it was asked for with.
func (j Job) Meta() identity.RequestMeta {
	return identity.RequestMeta{RequestID: "job-" + j.ID.String(), Via: j.Via}
}

// Caller is the person the job works for.
func (j Job) Caller() identity.Caller { return identity.Caller{UserID: j.CreatedBy, Meta: j.Meta()} }

// Handler does the work of one job kind. Its result is stored for the user.
type Handler func(ctx context.Context, j Job) (any, error)

// Task is periodic work.
type Task struct {
	Name  string
	Every time.Duration
	Run   func(ctx context.Context) error
}

// Service queues and runs jobs.
type Service struct {
	pool db.Pool
	// renewals is the pool of renewals; see RenewOver.
	renewals db.Pool
	log      *slog.Logger
	handlers map[string]Handler
	timeout  time.Duration
	held     func(context.Context) (bool, error)
	// lanes says which lane runs each kind.
	lanes       map[string]Lane
	lease       leaseTiming
	beat        leaseTiming
	interrupted map[string]Interrupted
	// cancelled and retried are what the kinds do when a job is cancelled or put back in the queue.
	cancelled, retried map[string]Changed
	// groups bound how many jobs of some kinds run at once on the whole installation.
	groups []Group
	// waits and runs time the jobs of each kind: the wait in the queue, and the run of the handler
	// (spec 122, PF2a).
	waits, runs *metrics.Histogram
}

// Group is a set of job kinds of which at most Max run at once on the whole installation, over
// every node: two sweeps of rules at once, for one (spec 121, PLT-173). A job of a group that is
// full waits in the queue, and other jobs pass it.
type Group struct {
	Name  string
	Kinds []string
	Max   int
}

// Interrupted is told of a job of its kind that a stopped worker left running, in the
// transaction that fails the job, so the module that queued it can settle or queue again what
// the job was doing. An error leaves the job as it was, to be tried again in the next round.
type Interrupted func(ctx context.Context, tx pgx.Tx, j Job) error

// Reasons that a job which did not end by itself carries, in its result.
const (
	stoppedWorker = "The worker stopped while this job was running."
	pastTimeLimit = "The job ran past its time limit."
)

// RenewOver sets the pool that the leases of periodic tasks and the heartbeats of jobs are
// renewed over, so a pool of work whose every connection is taken does not end work that is
// alive. Without it they go over the pool of work.
func (s *Service) RenewOver(p db.Pool) { s.renewals = p }

// OnInterrupted sets what is done for a job of kind that did not end well: one that a stopped
// worker left running, that was cut short, or that failed.
func (s *Service) OnInterrupted(kind string, f Interrupted) { s.interrupted[kind] = f }

// NewService creates the service.
func NewService(pool db.Pool, log *slog.Logger) *Service {
	return &Service{pool: pool, renewals: pool, log: log, handlers: map[string]Handler{}, timeout: time.Hour, lease: taskLease, beat: jobBeat,
		interrupted: map[string]Interrupted{}, cancelled: map[string]Changed{}, retried: map[string]Changed{}, lanes: map[string]Lane{},
		waits: metrics.NewHistogram("kenwerk_job_wait_seconds", "How long a job of a kind stood in the queue before its first claim.", "kind", jobWaitBounds),
		runs:  metrics.NewHistogram("kenwerk_job_run_seconds", "How long the handler of a job of a kind ran, also when it failed.", "kind", jobRunBounds)}
}

// jobWaitBounds and jobRunBounds are the buckets of the two timings, in seconds. The mark of a
// run of a rule is five seconds from its event (spec 122, M1), so both have a bound at 5.
var (
	jobWaitBounds = []float64{0.05, 0.1, 0.25, 0.5, 1, 2, 5, 10, 30, 60, 120, 300, 600, 1800}
	jobRunBounds  = []float64{0.01, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60, 300, 900, 3600}
)

// Timings are the queue wait and the run time of the jobs of each kind, for /metrics. A kind
// appears once one of its jobs was claimed on this node.
func (s *Service) Timings() []*metrics.Histogram { return []*metrics.Histogram{s.waits, s.runs} }

// Lane is a class of jobs with slots of its own, so a job waits only for jobs of its class
// (spec 122, M1).
type Lane string

// The lanes of every worker.
const (
	// LaneRules runs the runs of rules, which people wait for after an edit.
	LaneRules Lane = "rules"
	// LaneShort runs jobs of seconds, such as a copy of pages or a set of templates.
	LaneShort Lane = "short"
	// LaneLong runs jobs that can take minutes: imports, exports, releases and site builds.
	LaneLong Lane = "long"
)

// laneSlots is how many jobs of each lane one worker runs at once: eight in all, which the pool
// of work has a connection for each (spec 122, D3). At about half a second a run, four slots
// that no long job can take carry eight runs of rules a second. The long lane holds one slot more
// than the two sweeps its group allows, so a release, an export or an import never waits behind
// sweeps (D35).
var laneSlots = map[Lane]int{LaneRules: 4, LaneShort: 1, LaneLong: 3}

// Register sets the handler for a kind of short job.
func (s *Service) Register(kind string, h Handler) { s.registerIn(LaneShort, kind, h) }

// RegisterLong adds a kind of job that can take minutes. It runs only in the long lane, so a
// large export cannot delay a small copy (ARC-063) or the run of a rule.
func (s *Service) RegisterLong(kind string, h Handler) { s.registerIn(LaneLong, kind, h) }

// RegisterRule adds the kind of the runs of rules, which run only in the lane of rules.
func (s *Service) RegisterRule(kind string, h Handler) { s.registerIn(LaneRules, kind, h) }

func (s *Service) registerIn(lane Lane, kind string, h Handler) {
	s.handlers[kind] = h
	s.lanes[kind] = lane
}

// Limit makes the kinds of g a group: at most g.Max of them run at once, over every node. Their
// handlers are registered on their own, as long jobs.
func (s *Service) Limit(g Group) { s.groups = append(s.groups, g) }

// groupOf gives the group a kind belongs to, if any.
func (s *Service) groupOf(kind string) (Group, bool) {
	for _, g := range s.groups {
		if slices.Contains(g.Kinds, kind) {
			return g, true
		}
	}
	return Group{}, false
}

// kinds lists the job kinds this node has a handler for.
func (s *Service) kinds() []string {
	out := make([]string, 0, len(s.handlers))
	for kind := range s.handlers {
		out = append(out, kind)
	}
	return out
}

// kindsOf lists the job kinds of lane this node has a handler for.
func (s *Service) kindsOf(lane Lane) []string {
	var out []string
	for kind, in := range s.lanes {
		if in == lane {
			out = append(out, kind)
		}
	}
	return out
}

// Enqueue adds a job that no request of a person asked for, such as the run of a rule.
func (s *Service) Enqueue(ctx context.Context, tx pgx.Tx, kind string, payload any, createdBy uuid.UUID) (uuid.UUID, error) {
	return s.EnqueueFor(ctx, tx, kind, payload, identity.Caller{UserID: createdBy})
}

// EnqueueFor adds a job that a person asked for, and keeps the app or token they asked with.
func (s *Service) EnqueueFor(ctx context.Context, tx pgx.Tx, kind string, payload any, c identity.Caller) (uuid.UUID, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return uuid.Nil, err
	}
	id := ids.New()
	_, err = tx.Exec(ctx, "INSERT INTO jobs (id, kind, status, payload, created_by, via) VALUES ($1, $2, 'queued', $3, $4, $5)",
		id, kind, body, c.UserID, c.Meta.Via)
	return id, err
}

// EnqueueIn is EnqueueFor for a job that is not taken before rest has passed. A rest of a second or
// less is none.
func (s *Service) EnqueueIn(ctx context.Context, tx pgx.Tx, kind string, payload any, c identity.Caller, rest time.Duration) (uuid.UUID, error) {
	id, err := s.EnqueueFor(ctx, tx, kind, payload, c)
	if err != nil || rest <= time.Second {
		return id, err
	}
	// started_at marks when a job last tried, and the claim takes the job a second after it (see
	// runClaimed, which rests a job the same way).
	_, err = tx.Exec(ctx, `UPDATE jobs SET started_at = now() + make_interval(secs => $2) WHERE id = $1`, id, (rest - time.Second).Seconds())
	return id, err
}

// LiveForRun says whether a job of a kind for a run (the run_id of its payload) waits or runs. It
// reads in the caller's transaction, so a lock the caller holds covers the answer.
func (s *Service) LiveForRun(ctx context.Context, tx pgx.Tx, kind string, runID uuid.UUID) (bool, error) {
	var live bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM jobs WHERE kind = $1 AND status IN ('queued', 'running')
		AND payload->>'run_id' = $2::text)`, kind, runID).Scan(&live)
	return live, err
}

// OpenForRule returns the job of a kind that a person queued for a rule in one form (the rule_id and
// hash of its payload) and that waits or runs, or uuid.Nil when there is none. It reads in the
// caller's transaction, so a lock the caller holds covers the answer.
func (s *Service) OpenForRule(ctx context.Context, tx pgx.Tx, kind string, createdBy, ruleID uuid.UUID, hash string) (uuid.UUID, error) {
	var open uuid.UUID
	err := tx.QueryRow(ctx, `SELECT id FROM jobs WHERE kind = $1 AND created_by = $2 AND status IN ('queued', 'running')
		AND payload->>'rule_id' = $3 AND payload->>'hash' = $4 LIMIT 1`, kind, createdBy, ruleID.String(), hash).Scan(&open)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, nil
	}
	return open, err
}

// CountInLastHour counts the jobs of a kind that a person queued in the last hour, whatever became
// of them. It reads in the caller's transaction.
func (s *Service) CountInLastHour(ctx context.Context, tx pgx.Tx, kind string, createdBy uuid.UUID) (int, error) {
	var n int
	err := tx.QueryRow(ctx, `SELECT count(*) FROM jobs WHERE kind = $1 AND created_by = $2 AND created_at > now() - interval '1 hour'`,
		kind, createdBy).Scan(&n)
	return n, err
}

// Get returns a job to the user who started it.
func (s *Service) Get(ctx context.Context, userID, id uuid.UUID) (Job, error) {
	var j Job
	err := s.pool.QueryRow(ctx, `SELECT id, kind, status, result, created_by, created_at, finished_at FROM jobs
		WHERE id = $1 AND created_by = $2`, id, userID).
		Scan(&j.ID, &j.Kind, &j.Status, &j.Result, &j.CreatedBy, &j.CreatedAt, &j.FinishedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return j, apperr.NotFound()
	}
	return j, err
}

// Statuses gives the status of each of these jobs that exists, for a module that hands its work
// from one job to the next and must notice when a worker stopped halfway (spec 121, PLT-173).
func (s *Service) Statuses(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]string, error) {
	out := map[uuid.UUID]string{}
	rows, err := s.pool.Query(ctx, "SELECT id, status FROM jobs WHERE id = ANY($1)", ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var status string
		if err := rows.Scan(&id, &status); err != nil {
			return nil, err
		}
		out[id] = status
	}
	return out, rows.Err()
}

// Recent lists the latest jobs for the console. Payloads stay out: they can hold
// details of what someone was doing.
func (s *Service) Recent(ctx context.Context) ([]Job, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, kind, status, result, created_by, created_at, finished_at FROM jobs
		ORDER BY created_at DESC LIMIT 100`)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Job, error) {
		var j Job
		err := r.Scan(&j.ID, &j.Kind, &j.Status, &j.Result, &j.CreatedBy, &j.CreatedAt, &j.FinishedAt)
		return j, err
	})
	if out == nil {
		out = []Job{}
	}
	return out, err
}

func (s *Service) changeJob(ctx context.Context, c identity.Caller, id uuid.UUID, change jobChange) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var j Job
		err := tx.QueryRow(ctx, `UPDATE jobs SET status = $3, result = '{}', finished_at = NULL WHERE id = $1 AND status = $2
			RETURNING id, kind, status, payload, created_by, created_at, via`, id, change.from, change.to).
			Scan(&j.ID, &j.Kind, &j.Status, &j.Payload, &j.CreatedBy, &j.CreatedAt, &j.Via)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.Conflict("wrong_status", "This job is not "+change.from+".")
		}
		if err != nil {
			return err
		}
		// The kind of the job answers for what the job was for, in the transaction of the change: an
		// error refuses the change, and a change that went through leaves nothing half done.
		if hook, ok := change.hooks[j.Kind]; ok {
			if err := hook(ctx, tx, j); err != nil {
				return err
			}
		}
		if _, err := audit.Record(ctx, tx, c.Event(change.action, "job", id.String(), "", nil)); err != nil {
			return err
		}
		_, err = outbox.Enqueue(ctx, tx, change.action, map[string]any{"job_id": id})
		return err
	})
}

type jobChange struct {
	from, to, action string
	// hooks are what the kinds of job do about the change, by kind.
	hooks map[string]Changed
}

// Changed is told of a job of its kind that an administrator cancelled or put back in the queue, in
// the transaction of the change, so the module that queued it settles what the job was for. An error
// refuses the change.
type Changed func(ctx context.Context, tx pgx.Tx, j Job) error

// OnCancelled sets what is done for a job of kind that is cancelled before it started.
func (s *Service) OnCancelled(kind string, f Changed) { s.cancelled[kind] = f }

// OnRetried sets what is done for a job of kind that is put back in the queue: it may refuse.
func (s *Service) OnRetried(kind string, f Changed) { s.retried[kind] = f }

// Retry puts a failed job back in the queue. The route requires administrator.
func (s *Service) Retry(ctx context.Context, c identity.Caller, id uuid.UUID) error {
	return s.changeJob(ctx, c, id, jobChange{from: StatusFailed, to: StatusQueued, action: "job.retried", hooks: s.retried})
}

// Cancel ends a job that has not started. A running job cannot be stopped yet.
func (s *Service) Cancel(ctx context.Context, c identity.Caller, id uuid.UUID) error {
	return s.changeJob(ctx, c, id, jobChange{from: StatusQueued, to: StatusFailed, action: "job.cancelled", hooks: s.cancelled})
}

// HoldWhile makes queued jobs wait for as long as the check says so. Maintenance mode
// uses it: a job may change what an operator is backing up (spec 013, F11).
func (s *Service) HoldWhile(check func(context.Context) (bool, error)) { s.held = check }

// ForgetPayload empties what a job was given, for a job that carried personal data only
// until it ended (spec 074, TPL-1409). Its kind and result stay.
func (s *Service) ForgetPayload(ctx context.Context, id uuid.UUID) error {
	_, err := s.pool.Exec(ctx, "UPDATE jobs SET payload = '{}' WHERE id = $1", id)
	return err
}

// RunOnce claims and runs one queued job of any lane. It reports whether there was one.
func (s *Service) RunOnce(ctx context.Context) (bool, error) { return s.runNext(ctx, s.kinds()) }

// runNext runs the oldest queued job of one of kinds.
func (s *Service) runNext(ctx context.Context, kinds []string) (bool, error) {
	if held, err := s.isHeld(ctx); err != nil || held {
		return false, err
	}
	asked := time.Now()
	j, found, err := s.claimNext(ctx, kinds)
	if err != nil || !found {
		return false, err
	}
	return true, s.runClaimed(ctx, j, asked)
}

// isHeld says whether queued jobs must wait now, as HoldWhile set.
func (s *Service) isHeld(ctx context.Context) (bool, error) {
	if s.held == nil {
		return false, nil
	}
	return s.held(ctx)
}

// claimNext marks the oldest queued job of one of kinds as running. found is false when there
// is none.
func (s *Service) claimNext(ctx context.Context, kinds []string) (Job, bool, error) {
	var j Job
	var waitedSeconds float64
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		skipped := []string{}
		// Each pass either claims a job or finds its group full and leaves that group out, so it
		// ends after one pass more than there are groups. The lane gives the kinds a slot takes;
		// a group bounds some of them on the whole instance, whichever lane they run in.
		for range len(s.groups) + 1 {
			// Only kinds this node has a handler for: during an upgrade a newer node may queue a
			// kind this release does not know, which must wait for a node that does (OPS-070).
			err := tx.QueryRow(ctx, `SELECT id, kind, status, payload, created_by, created_at, via,
					extract(epoch FROM now() - created_at)::float8, started_at IS NULL FROM jobs
				WHERE status = 'queued' AND kind = ANY($1) AND NOT kind = ANY($2)
				  AND (started_at IS NULL OR started_at < now() - interval '1 second')
				ORDER BY created_at LIMIT 1 FOR UPDATE SKIP LOCKED`,
				append([]string{}, kinds...), skipped).
				Scan(&j.ID, &j.Kind, &j.Status, &j.Payload, &j.CreatedBy, &j.CreatedAt, &j.Via, &waitedSeconds, &j.firstClaim)
			if err != nil {
				return err
			}
			j.waited = time.Duration(waitedSeconds * float64(time.Second))
			g, limited := s.groupOf(j.Kind)
			if limited {
				full, err := groupFull(ctx, tx, g)
				if err != nil {
					return err
				}
				if full {
					skipped = append(skipped, g.Kinds...)
					continue
				}
			}
			return tx.QueryRow(ctx, "UPDATE jobs SET status = 'running', started_at = now(), heartbeat_at = now() WHERE id = $1 RETURNING started_at",
				j.ID).Scan(&j.claimedAt)
		}
		return pgx.ErrNoRows
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Job{}, false, nil
	}
	if err != nil {
		return Job{}, false, err
	}
	return j, true, nil
}

// groupFull says whether as many jobs of the group run as it allows. The lock is held until the
// claim commits, so two nodes that claim a job of one group at once count one after the other: the
// second sees the first one running. A transaction lock works through a pooler, which a session
// lock does not. A claim that finds a group full keeps its lock and goes on to the next job, so
// with two groups one claim could lock them in the order it meets their jobs and another claim in
// the other order, and wait on each other. With one group today that cannot happen; a second
// group needs the locks taken in a fixed order, such as by name.
func groupFull(ctx context.Context, tx pgx.Tx, g Group) (bool, error) {
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('jobs-group:' || $1, 0))", g.Name); err != nil {
		return false, err
	}
	var running int
	if err := tx.QueryRow(ctx, "SELECT count(*) FROM jobs WHERE status = 'running' AND kind = ANY($1)", g.Kinds).Scan(&running); err != nil {
		return false, err
	}
	return running >= g.Max, nil
}

// runTimed runs the handler of a claimed job inside its span and records how long the job waited
// and how long it ran.
func (s *Service) runTimed(ctx context.Context, j Job) (any, error) {
	// A job comes back to the queue with its first creation time, so only its first claim says how
	// long it waited.
	if j.firstClaim {
		s.waits.Observe(j.Kind, j.waited)
	}
	spanCtx, end := tracing.Span(ctx, "job", j.Kind)
	began := time.Now()
	result, err := s.run(spanCtx, j)
	end(err)
	// A handler that says it is too early did no work, so it is no run.
	if !errors.Is(err, ErrNotYet) {
		s.runs.Observe(j.Kind, time.Since(began))
	}
	return result, err
}

// runClaimed runs a job claimed at asked and stores how it ended, or queues it again when its
// handler says it is too early.
func (s *Service) runClaimed(ctx context.Context, j Job, asked time.Time) error {
	jobCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	stopBeating := s.keepRenewing(jobCtx, cancel, renewal{timing: s.beat, since: asked, what: "job: the heartbeat",
		attrs: []any{"job", j.ID, "kind", j.Kind}, renew: func(ctx context.Context) (bool, error) { return s.showAlive(ctx, j) }})
	result, runErr := s.runTimed(jobCtx, j)
	stopBeating()
	// Every write below changes the job only while this claim still holds it: another worker may
	// have settled it as left behind while this one was cut off from the database, and an
	// administrator may have retried it and another worker claimed it since. That end, or that
	// claim, stays.
	if errors.Is(runErr, ErrNotYet) {
		requeue, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		return s.requeue(requeue, j, runErr)
	}
	if errors.Is(runErr, errCutShort) && !errors.Is(runErr, ErrCancelled) {
		return s.settleCutShort(ctx, jobCtx, j, runErr)
	}
	status := StatusDone
	switch {
	case errors.Is(runErr, ErrCancelled):
		s.log.Info("job cancelled", "job", j.ID, "kind", j.Kind, "reason", runErr)
		result = map[string]any{"cancelled": "What this job was queued for is gone."}
	case runErr != nil:
		status = StatusFailed
		s.log.Error("job failed", "job", j.ID, "kind", j.Kind, "error", runErr)
		message := "The job failed."
		if e, ok := apperr.As(runErr); ok {
			message = e.Message
		}
		result = map[string]any{"error": message, "partial": result}
	}
	body, err := json.Marshal(result)
	if err != nil {
		return err
	}
	// A fresh context: the outcome must be stored even during shutdown.
	store, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	return s.storeEnd(store, j, status, body)
}

// storeEnd stores how a job ended, while its claim still holds it. A job that failed is settled by its kind
// in the same transaction, as a job a stopped worker left: a failure, such as a panic, may have
// left what the job was for unfinished. When its kind cannot settle it, nothing is stored and the
// job stays running, so the look for left jobs settles it.
func (s *Service) storeEnd(ctx context.Context, j Job, status string, body []byte) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, "UPDATE jobs SET status = $2, result = $3, finished_at = now() WHERE id = $1 AND status = 'running' AND started_at = $4",
			j.ID, status, body, j.claimedAt)
		if err != nil || tag.RowsAffected() == 0 || status != StatusFailed {
			return err
		}
		hook, ok := s.interrupted[j.Kind]
		if !ok {
			return nil
		}
		if err := hook(ctx, tx, j); err != nil {
			return fmt.Errorf("jobs: settle the failed job %s: %w", j.ID, err)
		}
		return nil
	})
}

// requeue puts a job whose handler said it is too early back in the queue, while its claim holds it.
func (s *Service) requeue(ctx context.Context, j Job, runErr error) error {
	// started_at marks when the job last tried, and the claim takes it a second after. A longer
	// rest moves it on, so the claim takes the job that much later.
	_, err := s.pool.Exec(ctx, `UPDATE jobs SET status = 'queued',
		started_at = CASE WHEN $2 > 0 THEN now() + make_interval(secs => $2) ELSE started_at END WHERE id = $1 AND status = 'running' AND started_at = $3`,
		j.ID, restBeyondASecond(runErr).Seconds(), j.claimedAt)
	return err
}

// showAlive renews the heartbeat of a running job, under its claim. It reports false when the job
// no longer runs here: another worker settled it as left behind, and it may have been retried and
// claimed again since.
func (s *Service) showAlive(ctx context.Context, j Job) (bool, error) {
	tag, err := s.renewals.Exec(ctx, "UPDATE jobs SET heartbeat_at = now() WHERE id = $1 AND "+heldBy, j.ID, j.claimedAt)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// Holds says, in the caller's transaction, whether j still runs under the claim that started its
// handler. A module whose job writes what another job may have taken over since checks it in the
// transaction of that write: a job that was failed as left behind, retried and claimed again keeps
// its id, and only the claim tells the two holders apart. A job that is held stays locked against
// its end and a new claim until tx ends, so the answer holds for the write. The caller takes it
// before the locks of its own rows, in the order the settling of a job takes them: the job first.
func (s *Service) Holds(ctx context.Context, tx pgx.Tx, j Job) (bool, error) {
	var held int
	err := tx.QueryRow(ctx, "SELECT 1 FROM jobs WHERE id = $1 AND "+heldBy+" FOR SHARE", j.ID, j.claimedAt).Scan(&held)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// Claimed says whether j still runs under the claim that started its handler, by a plain read in q that
// locks nothing. A module checks it beside a write that does not hold the job, such as each page of an
// import, after the locks of its own rows: it takes no lock on the job, so it never waits for the
// settling of the job, which locks the job first. A write that must not cross the end of the job uses
// Holds instead.
func (s *Service) Claimed(ctx context.Context, q db.Querier, j Job) (bool, error) {
	var claimed bool
	err := q.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM jobs WHERE id = $1 AND "+heldBy+")", j.ID, j.claimedAt).Scan(&claimed)
	return claimed, err
}

// heldBy matches a job, whose id is the statement's $1, that still runs under the claim whose start
// is its $2.
const heldBy = "status = 'running' AND started_at = $2"

func (s *Service) run(ctx context.Context, j Job) (result any, err error) {
	h, ok := s.handlers[j.Kind]
	if !ok {
		return nil, fmt.Errorf("jobs: no handler for %q", j.Kind)
	}
	defer func() {
		if v := recover(); v != nil {
			err = fmt.Errorf("jobs: panic in %s: %v", j.Kind, v)
		}
	}()
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	result, err = h(ctx, j)
	if err != nil && ctx.Err() != nil {
		err = fmt.Errorf("%w: %w", errCutShort, err)
	}
	return result, err
}

// errCutShort marks the error of a handler whose job was stopped from outside: by a stop of its
// worker, by the loss of its heartbeat or by its time limit.
var errCutShort = errors.New("jobs: cut short")

// settleCutShort ends a job that was stopped from outside as failed and has its kind settle it,
// in one transaction, as for a job a stopped worker left: what the job was for must not stay
// unfinished. When that cannot be written now, as with the database gone, the job stays running
// and the next look for left jobs settles it.
func (s *Service) settleCutShort(ctx, jobCtx context.Context, j Job, cause error) error {
	reason := pastTimeLimit
	if jobCtx.Err() != nil {
		reason = stoppedWorker
	}
	s.log.Warn("a job was stopped before it ended", "job", j.ID, "kind", j.Kind, "reason", reason, "error", cause)
	// A fresh context: the end must be stored even during shutdown.
	settle, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	_, err := s.settle(settle, j.ID, leftJob{where: "status = 'running' AND started_at = @claim", args: pgx.NamedArgs{"claim": j.claimedAt}, reason: reason})
	return err
}

// Run works off queued jobs until ctx is cancelled: each lane in slots of its own, and each slot
// takes the oldest queued job of its lane. A lane without kinds on this node gets no slot.
func (s *Service) Run(ctx context.Context) {
	var slots sync.WaitGroup
	for lane, n := range laneSlots {
		kinds := s.kindsOf(lane)
		if len(kinds) == 0 {
			continue
		}
		for range n {
			slots.Go(func() { s.workSlot(ctx, kinds) })
		}
	}
	slots.Wait()
}

func (s *Service) workSlot(ctx context.Context, kinds []string) {
	for ctx.Err() == nil {
		more, err := s.runNext(ctx, kinds)
		if err != nil && ctx.Err() == nil {
			s.log.Error("job runner failed", "error", err)
		}
		if more {
			continue
		}
		select {
		case <-ctx.Done():
		case <-time.After(time.Second):
		}
	}
}

// staleJobs picks the running jobs a stopped worker left: those whose heartbeat is older than
// @beat seconds, and those of a release without a heartbeat that started more than @started
// seconds ago, past the longest a job may run. A heartbeat older than the start of its job is of
// an earlier claim, written before a node of that release claimed the job again, so it counts as
// none. A job whose kind could not settle it waits for the heartbeat that backOff gave it in
// either case.
const staleJobs = `status = 'running' AND (
		(heartbeat_at >= started_at AND heartbeat_at < now() - make_interval(secs => @beat))
		OR (started_at < now() - make_interval(secs => @started)
			AND NOT (coalesce(result ? 'settle_tries', false) AND heartbeat_at >= now() - make_interval(secs => @beat))))`

// staleRound is how many left jobs one round settles; the next round takes the rest.
const staleRound = 500

// staleArgs are the two bounds of staleJobs, in seconds: the heartbeat's, and, for a job without
// one, the longest a job may run with a margin.
func (s *Service) staleArgs() pgx.NamedArgs {
	return pgx.NamedArgs{"beat": s.beat.length.Seconds(), "started": (s.timeout + 10*time.Minute).Seconds()}
}

// FailStale fails the jobs a stopped worker left running, and tells the kind of each, in the
// same transaction, so what the job was doing is settled with it. A kind that cannot settle its
// job leaves it as it was for the next round; the other jobs are settled all the same.
func (s *Service) FailStale(ctx context.Context) error {
	args := s.staleArgs()
	args["round"] = staleRound
	rows, err := s.pool.Query(ctx, "SELECT id FROM jobs WHERE "+staleJobs+" ORDER BY started_at LIMIT @round", args)
	if err != nil {
		return err
	}
	stale, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return err
	}
	var failed error
	for _, id := range stale {
		if err := s.failLeft(ctx, id); err != nil {
			failed = errors.Join(failed, fmt.Errorf("jobs: settle the left job %s: %w", id, err))
		}
	}
	return failed
}

// failLeft fails one left job, if it is still left, and has its kind settle it. When the kind
// cannot, the job backs off.
func (s *Service) failLeft(ctx context.Context, id uuid.UUID) error {
	left := leftJob{where: staleJobs, args: s.staleArgs(), reason: stoppedWorker}
	settled, err := s.settle(ctx, id, left)
	if err != nil {
		return s.backOff(ctx, id, left, err)
	}
	if settled {
		s.log.Warn("a job was left running by a stopped worker", "job", id)
	}
	return nil
}

// leftJob says which jobs settle may end: those that match where, in SQL over args and @id, and
// with what reason.
type leftJob struct {
	where  string
	args   pgx.NamedArgs
	reason string
}

// namedArgs are the arguments of left's statements for the job id.
func (left leftJob) namedArgs(id uuid.UUID) pgx.NamedArgs {
	args := pgx.NamedArgs{"id": id, "reason": left.reason}
	for name, value := range left.args {
		args[name] = value
	}
	return args
}

// settle ends job id as failed with the reason of left, if it still matches left, and has its
// kind settle what the job was for, in one transaction. settled is false when the job no
// longer matched: its worker showed it is alive meanwhile, or another round settled it.
func (s *Service) settle(ctx context.Context, id uuid.UUID, left leftJob) (settled bool, err error) {
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var j Job
		err := tx.QueryRow(ctx, `UPDATE jobs SET status = 'failed', finished_at = now(), result = jsonb_build_object('error', @reason::text)
			WHERE id = @id AND `+left.where+` RETURNING id, kind, status, payload, created_by, created_at, via`, left.namedArgs(id)).
			Scan(&j.ID, &j.Kind, &j.Status, &j.Payload, &j.CreatedBy, &j.CreatedAt, &j.Via)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		settled = true
		hook, ok := s.interrupted[j.Kind]
		if !ok {
			return nil
		}
		return hook(ctx, tx, j)
	})
	return settled && err == nil, err
}

// settleTries is how many times the kind of a left job is asked to settle it before the job is
// failed without it.
const settleTries = 3

// backOff counts a failed try to settle a left job, whose cause it returns, and gives the job a
// heartbeat of now: the job waits until that is stale before the next try, and the rounds in
// between take the other left jobs. After settleTries the job is failed without its kind, so a
// kind that cannot settle holds up no other job for ever; what the job was for then stays as
// it was, and the log says so.
func (s *Service) backOff(ctx context.Context, id uuid.UUID, left leftJob, cause error) error {
	args := left.namedArgs(id)
	var tries int
	err := s.pool.QueryRow(ctx, `UPDATE jobs SET heartbeat_at = greatest(now(), started_at),
			result = jsonb_build_object('settle_tries', coalesce((result->>'settle_tries')::int, 0) + 1)
		WHERE id = @id AND `+left.where+` RETURNING (result->>'settle_tries')::int`, args).Scan(&tries)
	if errors.Is(err, pgx.ErrNoRows) {
		return cause
	}
	if err != nil {
		return errors.Join(cause, err)
	}
	if tries < settleTries {
		return cause
	}
	s.log.Error("a left job its kind could not settle is failed without it", "job", id, "tries", tries, "error", cause)
	if _, err := s.pool.Exec(ctx, `UPDATE jobs SET status = 'failed', finished_at = now(), result = jsonb_build_object('error', @reason::text)
		WHERE id = @id AND status = 'running'`, args); err != nil {
		return errors.Join(cause, err)
	}
	return cause
}
