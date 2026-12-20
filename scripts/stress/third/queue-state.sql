-- SPDX-License-Identifier: Apache-2.0
-- Where the events of spec 068 stand at one moment: the transport and its drain, the head
-- and how far each consumer's lanes are behind it, retries and failures, the waiting room,
-- the dead rows of the queue's tables (B5: a long transaction holds back their vacuum), and
-- the oldest open transaction.
--   psql < queue-state.sql
\set ON_ERROR_STOP on
\pset footer off

SELECT now() AS at, t.transport, t.changed_at, t.nats_drained_at, h.pos AS head,
       (SELECT count(*) FROM outbox_events WHERE published_at IS NULL) AS waiting_in_outbox,
       (SELECT min(created_at) FROM outbox_events WHERE published_at IS NULL) AS oldest_waiting
FROM event_transport t, event_head h;

-- A lane holds only its own events, so its cursor stops below the head when the newest
-- events went to other lanes: behind counts the events of the lane past the cursor.
SELECT c.consumer, c.lane, c.pos,
       (SELECT count(*) FROM event_log l WHERE l.lane = c.lane AND l.pos > c.pos) AS behind,
       c.lease_until > now() AS leased,
       (SELECT count(*) FROM event_retries r WHERE r.consumer = c.consumer) AS retries_of_consumer
FROM event_cursors c ORDER BY c.consumer, c.lane;

SELECT consumer, count(*) AS failures, max(failed_at) AS last_failed
FROM event_failures WHERE replayed_at IS NULL GROUP BY consumer ORDER BY consumer;

-- The witness of L4 is switched off after 50 failed deliveries in a row, and then stops
-- getting rows: it must stay enabled, with its receiver answering.
SELECT id, enabled, failures,
       (SELECT count(*) FROM webhook_deliveries d WHERE d.endpoint_id = e.id) AS deliveries,
       (SELECT count(*) FROM webhook_deliveries d WHERE d.endpoint_id = e.id AND d.state = 'waiting') AS waiting
FROM webhook_endpoints e WHERE space_id IS NULL ORDER BY created_at;

SELECT relname, n_live_tup, n_dead_tup, n_tup_ins, n_tup_del, n_tup_hot_upd, last_autovacuum, autovacuum_count,
       pg_size_pretty(pg_total_relation_size(relid)) AS size
FROM pg_stat_user_tables
WHERE relname IN ('outbox_events', 'event_log', 'event_cursors', 'event_head', 'event_retries',
                  'notifications', 'webhook_deliveries', 'audit_pending')
ORDER BY relname;

SELECT pid, state, now() - xact_start AS open_for, left(query, 60) AS query
FROM pg_stat_activity
WHERE datname = current_database() AND xact_start IS NOT NULL AND pid <> pg_backend_pid()
ORDER BY xact_start LIMIT 3;
