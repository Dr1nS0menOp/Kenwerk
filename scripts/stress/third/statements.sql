-- SPDX-License-Identifier: Apache-2.0
-- The costliest statements since the last reset of pg_stat_statements, by total time, and
-- the share the event queue of spec 068 takes (B3: under 2% of database time at the model).
-- With -v reset=1 it empties the statistics afterwards, so the next series starts at zero.
--   psql -v reset=0 < statements.sql
\set ON_ERROR_STOP on
\pset footer off
SELECT EXISTS (SELECT 1 FROM pg_extension WHERE extname = 'pg_stat_statements')
       AND current_setting('shared_preload_libraries') ~ 'pg_stat_statements' AS has_statements \gset
\if :has_statements
SELECT round(total_exec_time::numeric) AS total_ms, calls, round(mean_exec_time::numeric, 1) AS mean_ms,
       left(regexp_replace(query, '\s+', ' ', 'g'), 110) AS statement
FROM pg_stat_statements WHERE dbid = (SELECT oid FROM pg_database WHERE datname = current_database())
ORDER BY total_exec_time DESC LIMIT 15;

-- The queue's statements touch its own tables; a save's INSERT into outbox_events is the
-- save's, not the queue's, as spec 068 counts it (3.1).
SELECT round((100 * sum(total_exec_time) FILTER (WHERE query ~ '(event_log|event_cursors|event_head|event_retries|event_transport|pg_notify|pg_advisory_xact_lock)'
             OR (query ~ 'outbox_events' AND query !~* '^\s*insert'))
             / NULLIF(sum(total_exec_time), 0))::numeric, 2) AS queue_share_percent,
       round(sum(total_exec_time)::numeric) AS all_statements_ms
FROM pg_stat_statements WHERE dbid = (SELECT oid FROM pg_database WHERE datname = current_database());
\if :reset
SELECT pg_stat_statements_reset() IS NOT NULL AS reset_done;
\endif
\else
\echo 'pg_stat_statements is not loaded: compose.stress.yaml preloads it; then CREATE EXTENSION pg_stat_statements as the owner'
\endif
