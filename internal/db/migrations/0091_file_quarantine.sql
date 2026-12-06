-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- Spec 111 (FIL-021, SEC-333): a stored file that waits for the virus scanner, or that the
-- scanner rejected, has a row here, and no way of reading the file serves it while the row
-- exists. A file without a row is served as before, so an installation that never turns the
-- scanner on has no rows and behaves as it did. A row is per stored object, which is per
-- version of a file: two versions that share their object share their state.
-- The previous release does not know this table and would serve a file that waits; the part
-- that writes rows cannot be turned on while a node of it runs (features, partsHeldForOlderReleases).
-- Like every migration since 0049 it may run twice.
CREATE TABLE IF NOT EXISTS file_quarantine (
    id             uuid PRIMARY KEY,
    object_key     text NOT NULL UNIQUE,
    attachment_id  uuid NOT NULL REFERENCES attachments (id) ON DELETE CASCADE,
    -- pending: not scanned yet, the scanner gave no verdict, or the file is past what it can
    -- scan; rejected: the scanner found something. A file that passes loses its row.
    state          text NOT NULL CHECK (state IN ('pending', 'rejected')),
    -- What the scanner found, in its own words, for the administrators.
    finding        text NOT NULL DEFAULT '' CHECK (length(finding) <= 200),
    -- Why the last try gave no verdict, as a code the screen translates (missing, timeout,
    -- unclear, unreachable, no_verdict, too_large, cannot_inspect), never an address or an
    -- answer of the scanner. A file too large or that cannot be read through has next_try_at
    -- infinity: it waits until someone asks again or turns the part off.
    problem        text NOT NULL DEFAULT '' CHECK (length(problem) <= 40),
    attempts       integer NOT NULL DEFAULT 0,
    queued_at      timestamptz NOT NULL DEFAULT now(),
    next_try_at    timestamptz NOT NULL DEFAULT now(),
    scanned_at     timestamptz
);
CREATE INDEX IF NOT EXISTS file_quarantine_due_idx ON file_quarantine (next_try_at) WHERE state = 'pending';
CREATE INDEX IF NOT EXISTS file_quarantine_attachment_idx ON file_quarantine (attachment_id);

-- The scanner is a helper the worker checks every minute (ARC-072). Every row there already
-- meets the wider check, which holds for every new row at once; NOT VALID only skips reading
-- the old ones under the lock.
ALTER TABLE helper_health DROP CONSTRAINT IF EXISTS helper_health_name_check;
ALTER TABLE helper_health ADD CONSTRAINT helper_health_name_check
    CHECK (name IN ('pdf', 'office', 'drawing', 'collaboration', 'scanner')) NOT VALID;
