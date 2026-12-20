// SPDX-License-Identifier: Apache-2.0

package app

import (
	"context"
	"runtime"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kenwerk/kenwerk/internal/db"
	"github.com/kenwerk/kenwerk/internal/events"
	"github.com/kenwerk/kenwerk/internal/health"
	"github.com/kenwerk/kenwerk/internal/metrics"
)

// gaugeTimeout keeps a scrape short when the database is slow.
const gaugeTimeout = 2 * time.Second

func boolGauge(value bool) float64 {
	if value {
		return 1
	}
	return 0
}

// Gauges are the numbers /metrics reads when scraped (spec 021 D4). When the
// database does not answer, that is itself the number to show, so the scrape still
// gives what this node knows.
func (a *App) Gauges(ctx context.Context) []metrics.Gauge {
	stat := a.pool.Stat()
	gauges := []metrics.Gauge{
		{Name: "kenwerk_goroutines", Help: "Goroutines in this process.", Value: float64(runtime.NumGoroutine())},
		{Name: "kenwerk_queue_healthy", Help: "Whether this node reaches the queue.", Value: boolGauge(a.queue.Healthy())},
		{Name: "kenwerk_db_pool_acquired_connections", Help: "Database connections in use.", Value: float64(stat.AcquiredConns())},
		{Name: "kenwerk_db_pool_idle_connections", Help: "Database connections waiting for work.", Value: float64(stat.IdleConns())},
		{Name: "kenwerk_db_pool_max_connections", Help: "The largest the pool may get.", Value: float64(stat.MaxConns())},
		{Name: "kenwerk_db_queries_total", Help: "Queries this node sent since it started.", Value: float64(a.pools.Queries())},
		// The share that could move to a standby, measured before one exists (ARC-228).
		{Name: "kenwerk_db_queries_may_lag_total", Help: "Of those, the queries that may read from a copy that lags.", Value: float64(a.pools.LagQueries())},
		{Name: "kenwerk_background_yielded_seconds_total", Help: "How long imports waited for people's requests since this node started.", Value: a.pacer.Yielded().Seconds()},
	}
	gauges = append(gauges, PoolWaitGauges(a.pools)...)
	gauges = append(gauges, BackgroundPoolGauges(a.pools)...)
	ctx, cancel := context.WithTimeout(ctx, gaugeTimeout)
	defer cancel()
	var outbox, jobsQueued, jobsFailed, mailQueued, deletions int
	err := a.pools.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM outbox_events WHERE published_at IS NULL),
		(SELECT count(*) FROM jobs WHERE status = 'queued'),
		(SELECT count(*) FROM jobs WHERE status = 'failed' AND created_at > now() - interval '7 days'),
		(SELECT count(*) FROM mail_queue WHERE status = 'queued'),
		(SELECT count(*) FROM storage_deletions)`).Scan(&outbox, &jobsQueued, &jobsFailed, &mailQueued, &deletions)
	if err != nil {
		a.log.Warn("metrics: database unavailable", "error", err)
		return append(gauges, metrics.Gauge{Name: "kenwerk_database_up", Help: "Whether the database answered this scrape.", Value: 0})
	}
	gauges = append(gauges,
		metrics.Gauge{Name: "kenwerk_database_up", Help: "Whether the database answered this scrape.", Value: 1},
		metrics.Gauge{Name: "kenwerk_outbox_unpublished", Help: "Events waiting to reach the queue.", Value: float64(outbox)},
		metrics.Gauge{Name: "kenwerk_jobs_queued", Help: "Jobs waiting for a worker.", Value: float64(jobsQueued)},
		metrics.Gauge{Name: "kenwerk_jobs_failed_7d", Help: "Jobs that failed in the last seven days.", Value: float64(jobsFailed)},
		metrics.Gauge{Name: "kenwerk_mail_queued", Help: "Mails waiting to be sent.", Value: float64(mailQueued)},
		metrics.Gauge{Name: "kenwerk_storage_deletions_queued", Help: "Stored files waiting to be removed.", Value: float64(deletions)},
		metrics.Gauge{Name: "kenwerk_events_waiting", Help: "Events in the outbox, waiting for the relay or the sequencer.", Value: float64(outbox)},
	)
	if consumers, err := events.ReadConsumers(ctx, a.pools); err != nil {
		a.log.Warn("metrics: event consumers unavailable", "error", err)
	} else {
		gauges = append(gauges, EventGauges(consumers)...)
	}
	// The lag of the consumer that writes deliveries says nothing of whether they are sent.
	if lag, due, err := a.webhooks.DeliveryLag(ctx); err != nil {
		a.log.Warn("metrics: webhook deliveries unavailable", "error", err)
	} else {
		gauges = append(gauges,
			metrics.Gauge{Name: "kenwerk_webhook_delivery_lag_seconds", Help: "How long the oldest webhook delivery that is due has waited to be sent; 0 = none is due.", Value: lag.Seconds()},
			metrics.Gauge{Name: "kenwerk_webhook_deliveries_due", Help: "Webhook deliveries due to be sent now.", Value: float64(due)})
	}
	// How far an upgrade is (blueprint 07): a contract migration that stays pending long
	// after every node runs the new release asks for a look.
	schema, err := db.Status(ctx, a.pools.For(ctx), a.migrations)
	if err != nil {
		a.log.Warn("metrics: migration state unavailable", "error", err)
		return gauges
	}
	gauges = append(gauges,
		metrics.Gauge{Name: "kenwerk_schema_migration", Help: "The highest migration applied to the database.", Value: float64(schema.Newest)},
		metrics.Gauge{Name: "kenwerk_migrations_pending_expand", Help: "Expand migrations of this node not applied yet.", Value: float64(schema.PendingExpand)},
		metrics.Gauge{Name: "kenwerk_migrations_pending_contract", Help: "Contract migrations of this node waiting for every node to know them.", Value: float64(schema.PendingContract)},
	)
	facts, err := a.HealthFacts(ctx)
	if err != nil {
		a.log.Warn("metrics: health facts unavailable", "error", err)
		return gauges
	}
	return append(gauges, HealthGauges(facts)...)
}

// BackgroundPoolGauges are the connections in use and the most of each pool of background work,
// the series of one name together. The pool of requests keeps the gauges it always had.
func BackgroundPoolGauges(pools *db.Pools) []metrics.Gauge {
	background := []db.Class{db.Order, db.Events, db.Work}
	out := make([]metrics.Gauge, 0, 2*len(background))
	for _, class := range background {
		out = append(out, metrics.Gauge{Name: "kenwerk_db_background_pool_acquired_connections", Help: "Database connections in use by a class of background work.",
			Value: float64(pools.Of(class).Stat().AcquiredConns()), Label: metrics.Label{Name: "pool", Value: class.String()}})
	}
	for _, class := range background {
		out = append(out, metrics.Gauge{Name: "kenwerk_db_background_pool_max_connections", Help: "The most connections a class of background work may hold.",
			Value: float64(pools.Of(class).Stat().MaxConns()), Label: metrics.Label{Name: "pool", Value: class.String()}})
	}
	return out
}

// PoolWaitGauges are, for each pool, how many acquires found no free connection and had to wait,
// how long those waits took, and how many acquires gave up, the series of one name together (spec
// 122, PF2a). They are totals since the node started. The seconds are puddle's own count of the
// wait for a connection to be released or made, which leaves out the health ping of an idle
// connection; the histogram kenwerk_db_acquire_seconds has the whole acquire time.
func PoolWaitGauges(pools *db.Pools) []metrics.Gauge {
	classes := []db.Class{db.Requests, db.Order, db.Events, db.Work}
	total := func(name, help string, value func(stat *pgxpool.Stat) float64) []metrics.Gauge {
		out := make([]metrics.Gauge, 0, len(classes))
		for _, class := range classes {
			out = append(out, metrics.Gauge{Name: name, Help: help, Counter: true,
				Value: value(pools.Of(class).Stat()), Label: metrics.Label{Name: "pool", Value: class.String()}})
		}
		return out
	}
	var out []metrics.Gauge
	out = append(out, total("kenwerk_db_pool_waited_acquires_total",
		"Acquires of a pool that found no free connection and waited for one, since this node started.",
		func(stat *pgxpool.Stat) float64 { return float64(stat.EmptyAcquireCount()) })...)
	out = append(out, total("kenwerk_db_pool_waited_seconds_total",
		"Seconds those acquires waited for a connection to be released or made, since this node started; it includes the making of a new connection.",
		func(stat *pgxpool.Stat) float64 { return stat.EmptyAcquireWaitTime().Seconds() })...)
	return append(out, total("kenwerk_db_pool_canceled_acquires_total",
		"Acquires of a pool that gave up before they got a connection, since this node started.",
		func(stat *pgxpool.Stat) float64 { return float64(stat.CanceledAcquireCount()) })...)
}

// Histograms are the timings /metrics shows beside the gauges: the wait for a connection of
// each pool, the queue wait and run time of each kind of job, and how long after its sequencing
// and its writing each consumer handled an event (spec 122, PF2a).
func (a *App) Histograms() []*metrics.Histogram {
	out := []*metrics.Histogram{a.pools.AcquireWaits()}
	out = append(out, a.jobs.Timings()...)
	return append(out, a.eventLags.Histograms()...)
}

// EventGauges are the lag and the retries of each consumer of the event log (spec 068,
// 2.9), the series of one name together. A consumer without cursors is not listed. The lag runs
// from the sequencing of the oldest event the consumer has not passed, the age from the start of
// the transaction that wrote it (spec 122, D8).
func EventGauges(consumers []events.ConsumerState) []metrics.Gauge {
	out := make([]metrics.Gauge, 0, 3*len(consumers))
	for _, c := range consumers {
		out = append(out, metrics.Gauge{Name: "kenwerk_event_lag_seconds", Help: "Age of the oldest event a consumer has not passed, from its sequencing; 0 = at the head.",
			Value: c.Lag.Seconds(), Label: metrics.Label{Name: "consumer", Value: c.Consumer}})
	}
	for _, c := range consumers {
		out = append(out, metrics.Gauge{Name: "kenwerk_event_age_seconds", Help: "Age of the oldest event a consumer has not passed, from the start of the transaction that wrote it; 0 = at the head.",
			Value: c.Age.Seconds(), Label: metrics.Label{Name: "consumer", Value: c.Consumer}})
	}
	for _, c := range consumers {
		out = append(out, metrics.Gauge{Name: "kenwerk_event_retries", Help: "Events of a consumer waiting for a retry.",
			Value: float64(c.Retries), Label: metrics.Label{Name: "consumer", Value: c.Consumer}})
	}
	return out
}

// unixSeconds is a time as Prometheus expects it, with zero for "never".
func unixSeconds(at time.Time) float64 {
	if at.IsZero() {
		return 0
	}
	return float64(at.Unix())
}

// auditLag is how long the oldest waiting audit event has waited, in seconds.
func auditLag(f health.Facts) float64 {
	if f.OldestAuditWaiting.IsZero() {
		return 0
	}
	return f.Now.Sub(f.OldestAuditWaiting).Seconds()
}

// HealthGauges are the facts of the health checks as numbers an operator can alert on
// (OPS-077, OPS-103, spec 051). A fact that is not known is left out, so an alert on it
// cannot fire on a guess.
func HealthGauges(f health.Facts) []metrics.Gauge {
	problems, warnings := health.Count(health.Evaluate(f))
	out := []metrics.Gauge{
		{Name: "kenwerk_backup_last_noted_timestamp_seconds", Help: "When a backup was last noted, in Unix seconds; 0 = never.", Value: unixSeconds(f.LastBackup)},
		{Name: "kenwerk_migration_applied_timestamp_seconds", Help: "When the last migration was applied, in Unix seconds.", Value: unixSeconds(f.LastMigrationAt)},
		{Name: "kenwerk_event_failures", Help: "Events that gave up and wait for a replay.", Value: float64(f.EventFailures)},
		{Name: "kenwerk_outbox_stuck", Help: "Events that waited more than an hour to reach the queue.", Value: float64(f.OutboxStuck)},
		{Name: "kenwerk_mail_failed_1d", Help: "Mails that failed in the last day.", Value: float64(f.MailFailed1d)},
		{Name: "kenwerk_audit_unsealed_events", Help: "Audit events that wait for the sealer.", Value: float64(f.AuditWaiting)},
		{Name: "kenwerk_audit_sealing_lag_seconds", Help: "How long the oldest unsealed audit event has waited; 0 = none waits.", Value: auditLag(f)},
		{Name: "kenwerk_health_problems", Help: "Health checks that need a person now.", Value: float64(problems)},
		{Name: "kenwerk_health_warnings", Help: "Health checks that need a look soon.", Value: float64(warnings)},
	}
	if f.DiskTotal > 0 {
		out = append(out,
			metrics.Gauge{Name: "kenwerk_disk_free_bytes", Help: "Free room on the disk of the stored files.", Value: float64(f.DiskFree)},
			metrics.Gauge{Name: "kenwerk_disk_total_bytes", Help: "Size of the disk of the stored files.", Value: float64(f.DiskTotal)})
	}
	if f.DatabaseBytes > 0 {
		out = append(out, metrics.Gauge{Name: "kenwerk_database_size_bytes", Help: "Size of the database at the last hourly measurement.", Value: float64(f.DatabaseBytes)})
	}
	if !f.BuildDate.IsZero() {
		out = append(out, metrics.Gauge{Name: "kenwerk_build_timestamp_seconds", Help: "The date of the commit this release was built from, in Unix seconds.", Value: unixSeconds(f.BuildDate)})
	}
	return out
}
