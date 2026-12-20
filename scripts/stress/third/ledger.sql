-- SPDX-License-Identifier: Apache-2.0
-- The ledger of spec 068 (2.10) after the hard-reset test (G3), as counts: each row names a
-- check and how many rows break it, so every row must read 0. g3-check.sh runs it after it
-- has loaded the publishes the load tool saw acknowledged into the table acks (page_id,
-- version, at_ms), from acks.py. Variables: since, when the G3 load began (the database
-- clock); witness, the id of the webhook endpoint that subscribes to every type it can.
--   g3-check.sh <acks.csv> <since> <witness>
\set ON_ERROR_STOP on
\pset footer off

-- The events of the G3 window that change a page: a publish makes one of these two.
CREATE TEMP TABLE window_saves AS
SELECT l.pos, l.lane, l.id, l.type, (l.payload->>'page_id')::uuid AS page_id
FROM event_log l
WHERE l.created_at >= :'since' AND l.type IN ('page.published', 'page.working_changed');

CREATE TEMP TABLE acked AS
SELECT page_id, count(*) AS acks FROM acks GROUP BY page_id;

SELECT 'acknowledged publishes' AS what, (SELECT count(*) FROM acks) AS rows, (SELECT count(*) FROM acked) AS pages,
       (SELECT count(*) FROM window_saves) AS save_events_in_log;

WITH checks (n, name, breaches) AS (
    -- L1: positions have no gap, and the head is the last of them.
    SELECT 1, 'L1 a gap between positions', count(*)
    FROM (SELECT pos - lag(pos) OVER (ORDER BY pos) AS step FROM event_log) s WHERE step <> 1
    UNION ALL
    SELECT 2, 'L1 head is not the last position', count(*)
    FROM event_head h WHERE h.pos <> COALESCE((SELECT max(pos) FROM event_log), h.pos)
    -- L2: no cursor past the head; every retry names a kept event of its own id at or below
    -- the cursor of its lane.
    UNION ALL
    SELECT 3, 'L2 a cursor past the head', count(*) FROM event_cursors c, event_head h WHERE c.pos > h.pos
    UNION ALL
    SELECT 4, 'L2 a retry without its event below the cursor', count(*)
    FROM event_retries r
    WHERE NOT EXISTS (SELECT 1 FROM event_log l JOIN event_cursors c ON c.consumer = r.consumer AND c.lane = l.lane
                      WHERE l.pos = r.pos AND l.id = r.event_id AND l.pos <= c.pos)
    -- L3: nothing waits in the outbox for more than a minute.
    UNION ALL
    SELECT 5, 'L3 an event waiting over a minute', count(*)
    FROM outbox_events WHERE published_at IS NULL AND created_at < now() - interval '1 minute'
    -- L4, the witness: every event of a type it subscribes to, once the webhooks consumer has
    -- passed it and holds no retry for it, has its delivery row.
    UNION ALL
    SELECT 6, 'L4 an event without its delivery row', count(*)
    FROM webhook_endpoints e
    JOIN event_log l ON l.type = ANY (e.events) AND l.sequenced_at >= e.created_at
    JOIN event_cursors c ON c.consumer = 'webhooks' AND c.lane = l.lane AND l.pos <= c.pos
    WHERE e.id = NULLIF(:'witness', '')::uuid AND e.enabled
      AND NOT EXISTS (SELECT 1 FROM event_retries r WHERE r.consumer = 'webhooks' AND r.pos = l.pos)
      AND NOT EXISTS (SELECT 1 FROM webhook_deliveries d WHERE d.endpoint_id = e.id AND d.event_id = l.id)
    UNION ALL
    SELECT 7, 'L4 the witness is missing or switched off', count(*)
    FROM (SELECT 1) one WHERE NOT EXISTS (SELECT 1 FROM webhook_endpoints e WHERE e.id = NULLIF(:'witness', '')::uuid AND e.enabled)
    -- G3: every publish the load tool saw acknowledged is in the database, has its event, and
    -- every consumer has handled that event.
    UNION ALL
    SELECT 8, 'G3 a page with fewer new versions than acknowledged publishes', count(*)
    FROM acked a
    WHERE a.acks > (SELECT count(*) FROM page_versions v WHERE v.page_id = a.page_id AND v.created_at >= :'since')
    UNION ALL
    -- A save of a page under document control makes a version and no page.published event, so
    -- those pages are not counted here (the first run of this ledger counted 215 of them).
    SELECT 9, 'G3 a page with fewer save events than acknowledged publishes', count(*)
    FROM acked a
    WHERE a.acks > (SELECT count(*) FROM window_saves s WHERE s.page_id = a.page_id)
      AND NOT EXISTS (SELECT 1 FROM page_control c WHERE c.page_id = a.page_id)
    UNION ALL
    SELECT 10, 'G3 a save event some consumer has not passed', count(*)
    FROM window_saves s JOIN event_cursors c ON c.lane = s.lane
    WHERE s.pos > c.pos
    UNION ALL
    SELECT 11, 'G3 a save event still waiting for a retry', count(*)
    FROM window_saves s JOIN event_retries r ON r.pos = s.pos
    UNION ALL
    SELECT 12, 'G3 a save event without its delivery row', count(*)
    FROM window_saves s
    WHERE NULLIF(:'witness', '') IS NOT NULL
      AND NOT EXISTS (SELECT 1 FROM webhook_deliveries d WHERE d.endpoint_id = NULLIF(:'witness', '')::uuid AND d.event_id = s.id)
    UNION ALL
    SELECT 13, 'G3 failures recorded since the window began', count(*)
    FROM event_failures WHERE failed_at >= :'since'
)
SELECT name AS rule, breaches, CASE WHEN breaches = 0 THEN 'holds' ELSE 'BREACH' END AS result
FROM checks ORDER BY n;
