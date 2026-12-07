-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- Spec 118, wave CS2a: every worker says, each round, what it is and what it can do (spec 075,
-- CSL-410). The row lives in the schema ops, so a backup holds the table without rows and a
-- restore never brings a worker back (spec 059). Only the worker writes it, as the owner of the
-- tables; the application role may read it and nothing else (GrantApp), so a compromised app
-- process cannot make the console offer what no worker can do. The table is new and the
-- previous release never reads it, so both run side by side. Like every migration since 0049,
-- it may run twice.
CREATE TABLE IF NOT EXISTS ops.workers (
    id                uuid PRIMARY KEY,
    platform          text NOT NULL CHECK (platform IN ('compose', 'kubernetes', 'systemd', 'unknown')),
    version           text NOT NULL CHECK (length(version) <= 100),
    max_migration     integer NOT NULL CHECK (max_migration >= 0),
    started_at        timestamptz NOT NULL DEFAULT now(),
    seen_at           timestamptz NOT NULL DEFAULT now(),
    log_level         text NOT NULL DEFAULT '' CHECK (log_level IN ('', 'debug', 'info', 'warn', 'error')),
    -- The start of a SHA-256 of the backup key, as backup_worker holds it; empty without a key.
    key_fingerprint   text NOT NULL DEFAULT '' CHECK (key_fingerprint ~ '^([0-9a-f]{16})?$'),
    capabilities      text[] NOT NULL DEFAULT '{}' CHECK (cardinality(capabilities) <= 32),
    targets           jsonb NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(targets) = 'array' AND pg_column_size(targets) <= 8192),
    -- The settings the worker started with, secrets as (set) (CSL-413).
    settings          jsonb CHECK (settings IS NULL OR (jsonb_typeof(settings) = 'array' AND pg_column_size(settings) <= 65536)),
    -- What keeps the worker from a duty, in words without a path, address or secret.
    problem           text NOT NULL DEFAULT '' CHECK (length(problem) <= 300),
    -- The hourly check of the event log (CSL-591): when it last ran, and the rule it found
    -- broken, empty when the log holds.
    events_checked_at timestamptz,
    events_breach     text NOT NULL DEFAULT '' CHECK (length(events_breach) <= 300)
);
CREATE INDEX IF NOT EXISTS workers_seen ON ops.workers (seen_at DESC);
