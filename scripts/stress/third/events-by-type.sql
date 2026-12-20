-- SPDX-License-Identifier: Apache-2.0
-- Counts the events written between two moments, by type, and how many notifications each
-- type made per event: the real rate that spec 068 (1.4 and 5.4) asks the stress test for,
-- for the decision on NATS. Under NATS an event stays in outbox_events with published_at
-- set; under PostgreSQL it moves to event_log and leaves outbox_events, so each event is
-- counted once whichever way it went.
--   psql -v from=2026-11-15T10:00:00Z -v to=2026-11-15T10:04:00Z < events-by-type.sql
\set ON_ERROR_STOP on
\pset footer off

WITH written AS (
    SELECT id, type FROM outbox_events WHERE created_at >= :'from' AND created_at < :'to'
    UNION ALL
    SELECT id, type FROM event_log WHERE created_at >= :'from' AND created_at < :'to'
), fanout AS (
    SELECT w.type, w.id, count(n.id) AS notifications
    FROM written w LEFT JOIN notifications n ON n.source_event = w.id
    GROUP BY w.type, w.id
)
SELECT CASE WHEN GROUPING(f.type) = 1 THEN 'all types' ELSE f.type END AS event_type,
       count(*) AS events,
       round(count(*) / greatest(extract(epoch FROM (:'to'::timestamptz - :'from'::timestamptz)), 1), 3) AS per_second,
       round(avg(f.notifications), 2) AS notifications_per_event,
       max(f.notifications) AS most_notifications
FROM fanout f
GROUP BY GROUPING SETS ((f.type), ())
ORDER BY GROUPING(f.type), count(*) DESC, f.type;
