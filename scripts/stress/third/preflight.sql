-- SPDX-License-Identifier: Apache-2.0
-- What the database of the stress test holds before the hour starts, for the report: the
-- newest migration, the nodes, the size of the data, the transport of the events, and the
-- PostgreSQL settings that the numbers depend on.
--   psql < preflight.sql
\set ON_ERROR_STOP on
\pset footer off
SELECT max(version) AS newest_migration, max(applied_at) AS applied_at FROM schema_migrations;
SELECT version, role, max_migration, started_at, last_seen_at FROM nodes ORDER BY last_seen_at DESC LIMIT 5;
SELECT (SELECT count(*) FROM users) AS people, (SELECT count(*) FROM spaces) AS spaces,
       (SELECT count(*) FROM pages) AS pages, (SELECT count(*) FROM page_versions) AS versions,
       (SELECT count(*) FROM attachments) AS files, (SELECT count(*) FROM notifications) AS notifications,
       pg_size_pretty(pg_database_size(current_database())) AS database_size;
SELECT transport, changed_at FROM event_transport;
-- The member of the feed measurements of limits.md: an ordinary seeded person in the most groups.
SELECT u.email AS member_in_most_groups, count(*) AS groups
FROM users u JOIN group_members g ON g.user_id = u.id
WHERE u.email LIKE 'person%@example.test' GROUP BY u.email ORDER BY count(*) DESC, u.email LIMIT 1;
SELECT name, setting, unit FROM pg_settings
WHERE name IN ('shared_buffers', 'effective_cache_size', 'work_mem', 'max_connections', 'fsync',
               'synchronous_commit', 'full_page_writes', 'wal_writer_delay', 'shared_preload_libraries')
ORDER BY name;
