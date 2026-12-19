-- SPDX-License-Identifier: Apache-2.0
-- The lag of events through PostgreSQL between two moments (spec 122, D8, and spec 068, B3), from
-- what the database holds, counted from both moments the spec names for each step:
--   since_written     from the start of the transaction that wrote the event (created_at), so a
--                     slow save, or a release that writes its events in one long transaction, counts
--   since_sequenced   from the moment the sequencer gave the event its position (sequenced_at). This
--                     is the lag a consumer is held to (D8, with the mark of 1 s at p95 from spec
--                     068, D9); the difference between the two is the writer's
-- The consumers leave a row for an event, and the moment of the row stands for the handling:
--   sequencer        the position itself (since_sequenced is zero by definition)
--   notifications    the first notification row of the event
--   webhooks         the first delivery row
--   rule run begins  the first run of a rule that the event started
--   rule run ends    the end of the last such run (the mark of 5 s at p95 at 4 runs a second)
-- Collab leaves no row; its lag is the gauge kenwerk_event_lag_seconds, and the histograms
-- kenwerk_event_handled_since_sequenced_seconds{consumer} and ..._since_written_seconds{consumer}
-- of /metrics hold the lag of every consumer, with metrics-quantiles.py.
-- The window is the events sequenced between the two times.
--   psql -v from=2026-12-20T10:00:00Z -v to=2026-12-20T10:04:00Z -f event-lag.sql
-- Add -v by_type=1 for each step again, split by the type of the event.
\set ON_ERROR_STOP on
\pset footer off

CREATE TEMP TABLE lag_samples ON COMMIT PRESERVE ROWS AS
WITH logged AS (
    SELECT id, type, created_at, sequenced_at FROM event_log
    WHERE sequenced_at >= :'from' AND sequenced_at < :'to'
), steps AS (
    SELECT 'sequencer' AS step, type, created_at, sequenced_at, sequenced_at AS at FROM logged
    UNION ALL
    SELECT 'notifications', l.type, l.created_at, l.sequenced_at, min(n.created_at)
    FROM logged l JOIN notifications n ON n.source_event = l.id GROUP BY l.id, l.type, l.created_at, l.sequenced_at
    UNION ALL
    SELECT 'webhooks', l.type, l.created_at, l.sequenced_at, min(d.created_at)
    FROM logged l JOIN webhook_deliveries d ON d.event_id = l.id GROUP BY l.id, l.type, l.created_at, l.sequenced_at
    UNION ALL
    SELECT 'rule run begins', l.type, l.created_at, l.sequenced_at, min(u.created_at)
    FROM logged l JOIN automation_runs u ON u.event_id = l.id GROUP BY l.id, l.type, l.created_at, l.sequenced_at
    UNION ALL
    SELECT 'rule run ends', l.type, l.created_at, l.sequenced_at, max(u.finished_at)
    FROM logged l JOIN automation_runs u ON u.event_id = l.id GROUP BY l.id, l.type, l.created_at, l.sequenced_at
    HAVING max(u.finished_at) IS NOT NULL
)
SELECT step, type,
       extract(epoch FROM at - created_at) * 1000 AS since_written_ms,
       extract(epoch FROM at - sequenced_at) * 1000 AS since_sequenced_ms
FROM steps;

SELECT step, count(*) AS events,
       round(percentile_cont(0.5) WITHIN GROUP (ORDER BY since_written_ms)::numeric) AS written_p50_ms,
       round(percentile_cont(0.95) WITHIN GROUP (ORDER BY since_written_ms)::numeric) AS written_p95_ms,
       round(max(since_written_ms)::numeric) AS written_max_ms,
       round(percentile_cont(0.5) WITHIN GROUP (ORDER BY since_sequenced_ms)::numeric) AS sequenced_p50_ms,
       round(percentile_cont(0.95) WITHIN GROUP (ORDER BY since_sequenced_ms)::numeric) AS sequenced_p95_ms,
       round(max(since_sequenced_ms)::numeric) AS sequenced_max_ms
FROM lag_samples GROUP BY step ORDER BY step;

\if :{?by_type}
SELECT step, type, count(*) AS events,
       round(percentile_cont(0.5) WITHIN GROUP (ORDER BY since_written_ms)::numeric) AS written_p50_ms,
       round(percentile_cont(0.95) WITHIN GROUP (ORDER BY since_written_ms)::numeric) AS written_p95_ms,
       round(percentile_cont(0.5) WITHIN GROUP (ORDER BY since_sequenced_ms)::numeric) AS sequenced_p50_ms,
       round(percentile_cont(0.95) WITHIN GROUP (ORDER BY since_sequenced_ms)::numeric) AS sequenced_p95_ms
FROM lag_samples GROUP BY step, type ORDER BY step, type;
\endif
