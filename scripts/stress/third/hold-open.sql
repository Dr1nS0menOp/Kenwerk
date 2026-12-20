-- SPDX-License-Identifier: Apache-2.0
-- Holds one transaction with a snapshot open for a while, as a long report or a forgotten
-- session would (spec 068, B5): vacuum cannot remove rows that died after it began, so the
-- waiting room of the events grows dead rows meanwhile. It reads and changes nothing.
--   psql -v seconds=900 < hold-open.sql
\set ON_ERROR_STOP on
BEGIN ISOLATION LEVEL REPEATABLE READ;
SELECT now() AS held_from, txid_current_if_assigned() AS xid, count(*) AS outbox_rows_seen FROM outbox_events;
SELECT pg_sleep(:seconds);
SELECT clock_timestamp() AS held_until;
COMMIT;
