-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- Spec 127, wave CR4 (PLT-042, PLT-185 to PLT-189): the one AI model an administrator connects, who
-- accepted what it is sent, and the requests that hold its limits. The key is sealed (ADR-011) and
-- sealed again by the key rotation. The release before has none of these tables and reads no
-- written_with. Like every migration since 0049, it may run twice.

-- One row at most (D86). kind already knows the two families wave CR4b adds. notice_id changes with
-- the address, so every acceptance belongs to one address (D87). groups is NULL for everyone but
-- guests, or the groups chosen.
CREATE TABLE IF NOT EXISTS ai_connections (
    id uuid PRIMARY KEY,
    only_one boolean NOT NULL DEFAULT true UNIQUE CHECK (only_one),
    kind text NOT NULL CHECK (kind IN ('openai_compatible', 'anthropic', 'gemini')),
    name text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 40),
    base_url text NOT NULL CHECK (char_length(base_url) BETWEEN 1 AND 2048),
    model text NOT NULL CHECK (char_length(model) BETWEEN 1 AND 200),
    key_sealed bytea,
    internal_network boolean NOT NULL DEFAULT false,
    groups uuid[] CHECK (groups IS NULL OR cardinality(groups) BETWEEN 1 AND 100),
    daily_limit integer NOT NULL DEFAULT 50 CHECK (daily_limit BETWEEN 1 AND 1000),
    at_once integer NOT NULL DEFAULT 4 CHECK (at_once BETWEEN 1 AND 20),
    enabled boolean NOT NULL DEFAULT false,
    notice_id uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- Who agreed that their text goes to the address of notice_id.
CREATE TABLE IF NOT EXISTS ai_acceptances (
    user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    connection_id uuid NOT NULL REFERENCES ai_connections (id) ON DELETE CASCADE,
    notice_id uuid NOT NULL,
    accepted_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, connection_id)
);
CREATE INDEX IF NOT EXISTS ai_acceptances_connection ON ai_acceptances (connection_id);

-- One row per request that went out, kept for a day: it counts for the limit of its person, and
-- holds one of the places at once until running_until (D88). It names no page and holds no text.
CREATE TABLE IF NOT EXISTS ai_requests (
    id uuid PRIMARY KEY,
    user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    started_at timestamptz NOT NULL DEFAULT now(),
    running_until timestamptz NOT NULL
);
CREATE INDEX IF NOT EXISTS ai_requests_user ON ai_requests (user_id, started_at);
CREATE INDEX IF NOT EXISTS ai_requests_started ON ai_requests (started_at);
CREATE INDEX IF NOT EXISTS ai_requests_running ON ai_requests (running_until);

-- The name of the AI that wrote a page from a request, for the note until the first publish (D93).
-- NOT VALID, so the pages are not read under the strongest lock: every page there already has the
-- empty default. The next migration validates the constraint while people read and write.
ALTER TABLE pages ADD COLUMN IF NOT EXISTS written_with text NOT NULL DEFAULT '';
ALTER TABLE pages DROP CONSTRAINT IF EXISTS pages_written_with_check;
ALTER TABLE pages ADD CONSTRAINT pages_written_with_check CHECK (char_length(written_with) <= 40) NOT VALID;
