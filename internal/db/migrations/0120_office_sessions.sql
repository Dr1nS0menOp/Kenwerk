-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- Spec 126, wave OF1: what the office add-on keeps while people edit a file in an office engine.
-- The release before neither reads nor writes these tables, so N and N+1 run side by side.

-- One row per file that is open in the engine. file_id is the name the engine knows the file by, in
-- every call it makes. Ending the session of a file gives it a new name, so nothing the engine still
-- holds under the old one can be read, saved or joined again (D32).
CREATE TABLE IF NOT EXISTS office_sessions (
    attachment_id   uuid        PRIMARY KEY REFERENCES attachments (id) ON DELETE CASCADE,
    file_id         uuid        NOT NULL UNIQUE,
    lock_value      text        CHECK (octet_length(lock_value) BETWEEN 1 AND 1024),
    lock_expires_at timestamptz,
    opened_at       timestamptz NOT NULL DEFAULT now(),
    CHECK ((lock_value IS NULL) = (lock_expires_at IS NULL))
);
CREATE INDEX IF NOT EXISTS office_sessions_opened_idx ON office_sessions (opened_at);

-- The access tokens of the engine's calls: one person, one file, one mode. Only the hash is kept.
-- session_id has no foreign key on purpose: a token outlives the login that made it as a row, so a
-- call refused after a logout is recorded with its person and its reason.
CREATE TABLE IF NOT EXISTS office_tokens (
    id             uuid        PRIMARY KEY,
    token_hash     bytea       NOT NULL UNIQUE,
    user_id        uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    session_id     uuid        NOT NULL,
    attachment_id  uuid        NOT NULL REFERENCES attachments (id) ON DELETE CASCADE,
    file_id        uuid        NOT NULL,
    -- The older version the token was made to view; NULL for the file as it is.
    viewed_version integer     CHECK (viewed_version > 0),
    mode           text        NOT NULL CHECK (mode IN ('view', 'edit')),
    created_at     timestamptz NOT NULL DEFAULT now(),
    expires_at     timestamptz NOT NULL,
    -- The person left, or the session of the file was ended: the token no longer counts as open.
    closing        boolean     NOT NULL DEFAULT false,
    -- When the engine first asked about the file with this token, which is when the person took part.
    joined_at      timestamptz,
    CHECK (mode = 'view' OR viewed_version IS NULL)
);
CREATE INDEX IF NOT EXISTS office_tokens_open_idx ON office_tokens (user_id, created_at) WHERE NOT closing;
CREATE INDEX IF NOT EXISTS office_tokens_attachment_idx ON office_tokens (attachment_id);
CREATE INDEX IF NOT EXISTS office_tokens_expires_idx ON office_tokens (expires_at);

-- A token lets the engine act as its person, so an example person (migration 0083, spec 104) never
-- has one, whatever code tries.
DROP TRIGGER IF EXISTS office_tokens_no_example_person ON office_tokens;
CREATE TRIGGER office_tokens_no_example_person BEFORE INSERT OR UPDATE OF user_id ON office_tokens
    FOR EACH ROW EXECUTE FUNCTION example_person_refused();
