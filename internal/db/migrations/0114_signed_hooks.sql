-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- Spec 121, wave AU9: signed incoming calls (PLT-179 to PLT-181). A rule keeps one row in
-- automation_hooks. A signed address is that row with an id that is not secret, served at
-- /hooks/in/<id>, and a secret sealed by the keyring for that id; old_secret verifies beside it
-- until old_until, a day after a replacement. A signed row has no token, so the token may now be
-- empty. The counts of the address are in its row: received and accepted calls of this minute and
-- of this hour, so the calls refused in an hour are those received less those accepted, and a
-- refusal writes nothing of its own.
--
-- automation_hook_seen keeps the ids of accepted calls for 15 minutes, so a call is not taken
-- twice on any node. automation_hook_callers counts the calls of a network address to the /hooks/
-- routes, a minute, by a keyed fingerprint: no address is stored (spec 110, D5).
--
-- The previous release reads none of it: it never sees a signed row, because making one waits
-- until no node of that release runs, and an unsigned row keeps its token. Like every migration
-- since 0049, it may run twice.
ALTER TABLE automation_hooks ALTER COLUMN token_hash DROP NOT NULL;
ALTER TABLE automation_hooks
    ADD COLUMN IF NOT EXISTS id              uuid UNIQUE,
    ADD COLUMN IF NOT EXISTS secret          bytea,
    ADD COLUMN IF NOT EXISTS old_secret      bytea,
    ADD COLUMN IF NOT EXISTS old_until       timestamptz,
    ADD COLUMN IF NOT EXISTS made_at         timestamptz NOT NULL DEFAULT now(),
    ADD COLUMN IF NOT EXISTS minute_start    timestamptz,
    ADD COLUMN IF NOT EXISTS received_minute integer NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS accepted_minute integer NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS hour_start      timestamptz,
    ADD COLUMN IF NOT EXISTS received_hour   integer NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS accepted_hour   integer NOT NULL DEFAULT 0;

CREATE TABLE IF NOT EXISTS automation_hook_seen (
    hook_id    uuid        NOT NULL REFERENCES automation_hooks (id) ON DELETE CASCADE,
    message_id text        NOT NULL,
    seen_at    timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (hook_id, message_id)
);
CREATE INDEX IF NOT EXISTS automation_hook_seen_at_idx ON automation_hook_seen (seen_at);

CREATE TABLE IF NOT EXISTS automation_hook_callers (
    key_hash       bytea       PRIMARY KEY,
    calls          integer     NOT NULL,
    window_ends_at timestamptz NOT NULL
);
CREATE INDEX IF NOT EXISTS automation_hook_callers_ends_idx ON automation_hook_callers (window_ends_at);
