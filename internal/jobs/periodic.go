// SPDX-License-Identifier: Apache-2.0

package jobs

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/kenwerk/kenwerk/internal/tracing"
)

// leaseTiming is how long the lease of a periodic task lasts, and how often its holder renews it
// while the task works.
type leaseTiming struct{ length, renewEvery time.Duration }

// renewTimeout is how long one renewal may take: a third of the time between renewals, so a
// renewal that hangs is given up long before the next one is due.
func (l leaseTiming) renewTimeout() time.Duration { return l.renewEvery / 3 }

// tooLate says whether the holder must stop now, when the last renewal that went through began
// sinceConfirmed ago. The next renewal begins renewEvery from now and may take renewTimeout, and
// it must end before the lease can lapse; the database set the lease from no earlier than the
// moment that renewal began.
func (l leaseTiming) tooLate(sinceConfirmed time.Duration) bool {
	return sinceConfirmed+l.renewEvery+l.renewTimeout() >= l.length
}

// taskLease is short, so a worker that stops while it holds a lease, or cannot release it because
// the database went away, holds up the task for two minutes at most. Renewals go over a pool of
// their own, so a busy pool of work does not slow them, and the holder of a task that works
// loses it only when the database fails to answer for about a minute and a half.
var taskLease = leaseTiming{length: 2 * time.Minute, renewEvery: 30 * time.Second}

// jobBeat is how often a worker shows that a job it runs is alive, and how long a job may go
// without that before it counts as left by a stopped worker.
var jobBeat = leaseTiming{length: 2 * time.Minute, renewEvery: 30 * time.Second}

// taskTimeout is the longest one run of a periodic task may take.
const taskTimeout = 30 * time.Minute

// claim takes the lease of a task when it is due. A lease row works everywhere, also through
// PgBouncer, where session-level advisory locks do not. held is the moment of the claim, which
// only this claim wrote, so it fences the renewals and the release of this holder: once another
// worker claimed the task, they change nothing.
func (s *Service) claim(ctx context.Context, t Task) (held time.Time, ok bool, err error) {
	if _, err := s.pool.Exec(ctx, "INSERT INTO job_leases (name) VALUES ($1) ON CONFLICT DO NOTHING", t.Name); err != nil {
		return time.Time{}, false, err
	}
	err = s.pool.QueryRow(ctx, `UPDATE job_leases SET lease_until = now() + make_interval(secs => $2), last_run = now()
		WHERE name = $1 AND lease_until < now() AND last_run + make_interval(secs => $3) <= now() RETURNING last_run`,
		t.Name, s.lease.length.Seconds(), t.Every.Seconds()).Scan(&held)
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, err
	}
	return held, true, nil
}

// renew lengthens the lease this holder took at held. It reports false when another worker
// holds the task now.
func (s *Service) renew(ctx context.Context, name string, held time.Time) (bool, error) {
	tag, err := s.renewals.Exec(ctx, "UPDATE job_leases SET lease_until = now() + make_interval(secs => $3) WHERE name = $1 AND last_run = $2",
		name, held, s.lease.length.Seconds())
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// release ends the lease this holder took at held. When it fails, the lease lapses by itself
// within its length.
func (s *Service) release(ctx context.Context, name string, held time.Time) {
	release, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer stop()
	if _, err := s.renewals.Exec(release, "UPDATE job_leases SET lease_until = 'epoch' WHERE name = $1 AND last_run = $2", name, held); err != nil {
		s.log.Error("periodic task: release failed", "task", name, "error", err)
	}
}

// renewal is what a worker keeps renewing while work runs: the lease of a periodic task, or
// the heartbeat of a job. renew reports false when the work is no longer this worker's.
type renewal struct {
	timing leaseTiming
	// since is when the claim of the work was asked for, the first moment the database may have
	// set the lease or heartbeat from. The zero time is when renewing starts.
	since time.Time
	renew func(ctx context.Context) (bool, error)
	// what names the work in the log, such as "periodic task", and attrs say which one.
	what  string
	attrs []any
}

// renewOnce renews once, given up after the renew timeout.
func (r renewal) renewOnce(ctx context.Context) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, r.timing.renewTimeout())
	defer cancel()
	return r.renew(ctx)
}

// keepRenewing renews while the work runs, and calls lost when the worker can no longer be sure
// the work is its own: another worker took it, or renewals failed until the next one would come
// too late. The work then stops, so two workers never do it side by side for long. stop ends
// the renewals and waits for them.
func (s *Service) keepRenewing(ctx context.Context, lost context.CancelFunc, r renewal) (stop func()) {
	done, finished := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(finished)
		confirmed := r.since
		if confirmed.IsZero() {
			confirmed = time.Now()
		}
		// A claim that took long may leave too little of the lease to wait for the first tick.
		if r.timing.tooLate(time.Since(confirmed)) && !s.renewOrStop(ctx, lost, r, &confirmed) {
			return
		}
		ticker := time.NewTicker(r.timing.renewEvery)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			if !s.renewOrStop(ctx, lost, r, &confirmed) {
				return
			}
		}
	}()
	return func() {
		close(done)
		<-finished
	}
}

// renewOrStop renews once and moves confirmed to when a renewal that went through began. It calls
// lost and says to stop when the work is no longer this worker's, or when the next renewal could
// come too late.
func (s *Service) renewOrStop(ctx context.Context, lost context.CancelFunc, r renewal, confirmed *time.Time) (goOn bool) {
	began := time.Now()
	renewed, err := r.renewOnce(ctx)
	switch {
	case err == nil && renewed:
		*confirmed = began
		return true
	case err == nil:
		s.log.Warn(r.what+": another worker took it over; stopping", r.attrs...)
	case r.timing.tooLate(time.Since(*confirmed)):
		s.log.Error(r.what+": could not be renewed in time; stopping", append(r.attrs, "error", err)...)
	default:
		s.log.Warn(r.what+": renewing failed; trying again", append(r.attrs, "error", err)...)
		return true
	}
	lost()
	return false
}

// Tick runs every task that is due. Tests call it directly.
func (s *Service) Tick(ctx context.Context, tasks []Task) {
	for _, t := range tasks {
		s.runIfDue(ctx, t)
	}
}

func (s *Service) runIfDue(ctx context.Context, t Task) {
	asked := time.Now()
	held, ok, err := s.claim(ctx, t)
	if err != nil {
		if ctx.Err() == nil {
			s.log.Error("periodic task: claim failed", "task", t.Name, "error", err)
		}
		return
	}
	if !ok {
		return
	}
	taskCtx, cancel := context.WithTimeout(ctx, taskTimeout)
	defer cancel()
	stopRenewing := s.keepRenewing(taskCtx, cancel, renewal{timing: s.lease, since: asked, what: "periodic task: the lease",
		attrs: []any{"task", t.Name}, renew: func(ctx context.Context) (bool, error) { return s.renew(ctx, t.Name, held) }})
	spanCtx, end := tracing.Span(taskCtx, "task", t.Name)
	err = t.Run(spanCtx)
	end(err)
	stopRenewing()
	if err != nil && ctx.Err() == nil {
		s.log.Error("periodic task failed", "task", t.Name, "error", err)
	}
	s.release(ctx, t.Name, held)
}

// RunPeriodic runs tasks until ctx is cancelled. Each task has a loop of its own, so
// one that takes minutes, such as the audit check, holds up nothing else (ARC-068).
func (s *Service) RunPeriodic(ctx context.Context, tasks []Task) {
	var loops sync.WaitGroup
	for _, t := range tasks {
		loops.Go(func() {
			for ctx.Err() == nil {
				s.runIfDue(ctx, t)
				select {
				case <-ctx.Done():
				case <-time.After(5 * time.Second):
				}
			}
		})
	}
	loops.Wait()
}
