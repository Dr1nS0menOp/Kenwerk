-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- Spec 110, wave RL1: failed password logins are counted in the database as well as in the
-- memory of each node, so a restart forgets nothing and every node counts together (SEC-109).
-- A key is a keyed fingerprint of what it counts (a network address, an account, or both), so
-- the table holds no address and no account. A row ends with its window. The table is new and
-- the previous release never reads it, so both run side by side. Like every migration since
-- 0049, it may run twice.
CREATE TABLE IF NOT EXISTS login_failures (
    key_hash       bytea PRIMARY KEY,
    failures       integer NOT NULL CHECK (failures > 0),
    window_ends_at timestamptz NOT NULL
);
CREATE INDEX IF NOT EXISTS login_failures_window_ends_at ON login_failures (window_ends_at);
