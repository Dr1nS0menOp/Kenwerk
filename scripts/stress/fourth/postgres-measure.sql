-- SPDX-License-Identifier: Apache-2.0
-- Switches on what stress test 4 needs PostgreSQL to record (spec 122, PF2a), and off again:
--   psql -U kenwerk_owner -d kenwerk -f postgres-measure.sql            on
--   psql -U kenwerk_owner -d kenwerk -v off=1 -f postgres-measure.sql   off
-- It needs a superuser, as the owner of the test server's database is, and no restart:
--   auto_explain   the plan, with its timing and buffers, of every statement over 500 ms goes to
--                  the log. It loads into each new session, so restart the app after switching it
--                  on (`docker compose restart kenwerk`): the connections of the pools live up to
--                  30 minutes. Read the plans with `docker compose logs postgres`.
--   track_planning pg_stat_statements counts the time spent planning, which `plan_cache_mode =
--                  force_custom_plan` makes a cost of every statement. It needs
--                  shared_preload_libraries=pg_stat_statements, as compose.stress.yaml sets.
--   track_io_timing, track_wal_io_timing   the time of reads, and of the writes and syncs of the WAL,
--                  for pg_stat_wal and pg_stat_statements. Their own cost is small.
\set ON_ERROR_STOP on
-- A setting of a library can be changed only in a session that has loaded it.
LOAD 'auto_explain';
SELECT position('pg_stat_statements' IN current_setting('shared_preload_libraries')) > 0 AS has_statements \gset
\if :{?off}
ALTER SYSTEM RESET session_preload_libraries;
ALTER SYSTEM RESET auto_explain.log_min_duration;
ALTER SYSTEM RESET auto_explain.log_analyze;
ALTER SYSTEM RESET auto_explain.log_buffers;
ALTER SYSTEM RESET auto_explain.log_timing;
\if :has_statements
ALTER SYSTEM RESET pg_stat_statements.track_planning;
\endif
ALTER SYSTEM RESET track_io_timing;
ALTER SYSTEM RESET track_wal_io_timing;
\else
ALTER SYSTEM SET session_preload_libraries = 'auto_explain';
ALTER SYSTEM SET auto_explain.log_min_duration = '500ms';
ALTER SYSTEM SET auto_explain.log_analyze = on;
ALTER SYSTEM SET auto_explain.log_buffers = on;
-- Timing every node of every statement costs more than the plans are worth; the totals suffice.
ALTER SYSTEM SET auto_explain.log_timing = off;
\if :has_statements
ALTER SYSTEM SET pg_stat_statements.track_planning = on;
\else
\echo pg_stat_statements is not in shared_preload_libraries: planning time is not counted
\endif
ALTER SYSTEM SET track_io_timing = on;
ALTER SYSTEM SET track_wal_io_timing = on;
\endif
SELECT pg_reload_conf();
SELECT pg_sleep(1);
-- What the server now holds. pg_stat_statements.track_planning and the auto_explain settings show
-- only in a session that has loaded the library, so an empty line there is not a fault; check them
-- from a new session after the app restarted.
SELECT name, setting FROM pg_settings
WHERE name IN ('track_io_timing', 'track_wal_io_timing', 'session_preload_libraries', 'shared_preload_libraries')
ORDER BY name;
