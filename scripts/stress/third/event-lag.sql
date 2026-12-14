-- SPDX-License-Identifier: Apache-2.0
-- The lag of events through PostgreSQL between two moments (spec 068, B3), from what the
-- database itself holds: from the start of the transaction that wrote an event (its
-- created_at, so a slow save counts too) to its position in the log (the sequencer), and to
-- the rows two consumers write for it, the first notification
-- (notifications) and the delivery row (webhooks, with the witness endpoint). Automation and
-- collab leave no row per event; their lag is the gauge kenwerk_event_lag_seconds,
-- which monitor.sh samples.
--   psql -v from=2026-11-15T10:00:00Z -v to=2026-11-15T10:04:00Z < event-lag.sql
\set ON_ERROR_STOP on
\pset footer off

WITH logged AS (
    SELECT id, type, created_at, sequenced_at FROM event_log
    WHERE created_at >= :'from' AND created_at < :'to'
), lags AS (
    SELECT 'sequencer' AS step, extract(epoch FROM sequenced_at - created_at) * 1000 AS ms FROM logged
    UNION ALL
    SELECT 'notifications', extract(epoch FROM first_row - created_at) * 1000
    FROM (SELECT l.created_at, min(n.created_at) AS first_row
          FROM logged l JOIN notifications n ON n.source_event = l.id GROUP BY l.id, l.created_at) n
    UNION ALL
    SELECT 'webhooks', extract(epoch FROM first_row - created_at) * 1000
    FROM (SELECT l.created_at, min(d.created_at) AS first_row
          FROM logged l JOIN webhook_deliveries d ON d.event_id = l.id GROUP BY l.id, l.created_at) d
    UNION ALL
    -- A rule leaves a run for an event: the run's row is the start of the consumer's work on it
    -- (the consumer's own gauge, below, shows the backlog), and the end of its last run the end.
    SELECT 'automation, run begins', extract(epoch FROM first_row - created_at) * 1000
    FROM (SELECT l.created_at, min(u.created_at) AS first_row
          FROM logged l JOIN automation_runs u ON u.event_id = l.id GROUP BY l.id, l.created_at) u
    UNION ALL
    SELECT 'automation, last run ends', extract(epoch FROM last_row - created_at) * 1000
    FROM (SELECT l.created_at, max(u.finished_at) AS last_row
          FROM logged l JOIN automation_runs u ON u.event_id = l.id GROUP BY l.id, l.created_at) u
    WHERE last_row IS NOT NULL
)
SELECT step, count(*) AS events,
       round(percentile_cont(0.5) WITHIN GROUP (ORDER BY ms)::numeric) AS p50_ms,
       round(percentile_cont(0.95) WITHIN GROUP (ORDER BY ms)::numeric) AS p95_ms,
       round(max(ms)::numeric) AS max_ms
FROM lags GROUP BY step ORDER BY step;
