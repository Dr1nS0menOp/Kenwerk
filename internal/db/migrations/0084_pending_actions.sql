-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- Pending actions (spec 096, wave MC5): a request of a credential that the router did not run,
-- because it needs the person's approval in a signed-in session. The table is new and the
-- previous release reads none of it; the column of api_tokens is new and nullable, so the
-- previous release keeps working beside this one. Like every migration since 0049, it may run
-- twice. No secret is stored: a body with a field named like one is refused before it gets
-- here, and the answer of a route that makes a secret is kept without its body.
CREATE TABLE IF NOT EXISTS pending_actions (
    id                  uuid PRIMARY KEY,
    -- The person whose credential asked: a service account's own id for its tokens.
    user_id             uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    credential_kind     text NOT NULL CHECK (credential_kind IN ('token', 'grant')),
    credential_id       uuid NOT NULL,
    via                 jsonb NOT NULL,
    asker_name          text NOT NULL,
    service_account     boolean NOT NULL DEFAULT false,
    -- The credential's space limit, applied again when the action runs; NULL is every space.
    space_ids           uuid[],
    method              text NOT NULL,
    path                text NOT NULL,
    query               text NOT NULL DEFAULT '',
    route               text NOT NULL,
    body                bytea NOT NULL DEFAULT ''::bytea CHECK (octet_length(body) <= 65536),
    digest              bytea NOT NULL,
    reason              text NOT NULL DEFAULT '',
    needs_second_factor boolean NOT NULL,
    secret_answer       boolean NOT NULL,
    status              text NOT NULL DEFAULT 'pending'
                        CHECK (status IN ('pending', 'running', 'done', 'refused', 'expired', 'interrupted')),
    created_at          timestamptz NOT NULL DEFAULT now(),
    ends_at             timestamptz NOT NULL,
    decided_at          timestamptz,
    decided_by          uuid REFERENCES users(id) ON DELETE SET NULL,
    decided_session     uuid,
    result_status       integer,
    result_body         bytea CHECK (result_body IS NULL OR octet_length(result_body) <= 65536),
    result_until        timestamptz
);
CREATE INDEX IF NOT EXISTS pending_actions_open_user ON pending_actions (user_id) WHERE status = 'pending';
CREATE INDEX IF NOT EXISTS pending_actions_open_credential ON pending_actions (credential_id) WHERE status = 'pending';
CREATE INDEX IF NOT EXISTS pending_actions_open_service ON pending_actions (created_at) WHERE status = 'pending' AND service_account;
CREATE INDEX IF NOT EXISTS pending_actions_ends ON pending_actions (ends_at) WHERE status IN ('pending', 'running');
CREATE INDEX IF NOT EXISTS pending_actions_result_until ON pending_actions (result_until) WHERE result_body IS NOT NULL;
CREATE INDEX IF NOT EXISTS pending_actions_decided ON pending_actions (decided_at);

-- A pending action runs as its person once approved, so it is a way in: an example person (migration
-- 0083, spec 104) never has one, whatever code tries.
DROP TRIGGER IF EXISTS pending_actions_no_example_person ON pending_actions;
CREATE TRIGGER pending_actions_no_example_person BEFORE INSERT OR UPDATE OF user_id ON pending_actions
    FOR EACH ROW EXECUTE FUNCTION example_person_refused();

-- Who made a token, for the four eyes of a service account's pending actions (D60). Tokens made
-- before this release have none.
ALTER TABLE api_tokens ADD COLUMN IF NOT EXISTS created_by uuid REFERENCES users(id) ON DELETE SET NULL;
