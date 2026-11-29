-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- The authorization server for assistants (spec 096, wave MC4b): the apps that may connect, the
-- connections a person approved (grants), and the codes and tokens of those connections. Every
-- table is new and the previous release reads none of them, so it keeps working beside this one.
-- No secret is stored: a code or token is kept only as a SHA-256 digest of the signature the
-- library derives from it with a key of the instance, so a copy of the database opens nothing.

-- An app: registered by an administrator, or fetched from the address that is its client id
-- (a Client ID Metadata Document). A removed app keeps its row until its grants are gone.
CREATE TABLE IF NOT EXISTS assistant_clients (
    id               uuid PRIMARY KEY,
    client_id        text NOT NULL UNIQUE,
    kind             text NOT NULL CHECK (kind IN ('registered', 'metadata')),
    name             text NOT NULL,
    redirect_uris    text[] NOT NULL DEFAULT '{}',
    trusted_admin    boolean NOT NULL DEFAULT false,
    -- The validated document of a metadata client, the domain it counts against and until when
    -- it may be served without fetching it again.
    document         jsonb,
    domain           text,
    fetched_at       timestamptz,
    document_ends_at timestamptz,
    created_by       uuid REFERENCES users(id) ON DELETE SET NULL,
    created_at       timestamptz NOT NULL DEFAULT now(),
    removed_at       timestamptz,
    CHECK (kind = 'registered' OR document IS NOT NULL)
);
CREATE INDEX IF NOT EXISTS assistant_clients_domain ON assistant_clients (domain) WHERE kind = 'metadata';

-- A connection: what one person approved for one app, until it ends.
CREATE TABLE IF NOT EXISTS assistant_grants (
    id           uuid PRIMARY KEY,
    user_id      uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    client_id    text NOT NULL,
    client_name  text NOT NULL,
    scopes       text[] NOT NULL,
    -- NULL is every space the person reaches, as on a token.
    space_ids    uuid[] CHECK (space_ids IS NULL OR cardinality(space_ids) BETWEEN 1 AND 50),
    resource     text NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    ends_at      timestamptz NOT NULL,
    ended_at     timestamptz,
    ended_reason text,
    last_used_at timestamptz
);
CREATE INDEX IF NOT EXISTS assistant_grants_user ON assistant_grants (user_id) WHERE ended_at IS NULL;
CREATE INDEX IF NOT EXISTS assistant_grants_ends ON assistant_grants (ends_at);

-- An authorization code and its PKCE challenge, each kept by the digest of the code's signature.
CREATE TABLE IF NOT EXISTS assistant_codes (
    signature_digest text PRIMARY KEY,
    grant_id         uuid NOT NULL REFERENCES assistant_grants(id) ON DELETE CASCADE,
    request          jsonb,
    pkce             jsonb,
    ends_at          timestamptz NOT NULL,
    used_at          timestamptz
);
CREATE INDEX IF NOT EXISTS assistant_codes_ends ON assistant_codes (ends_at);

-- The PKCE challenges a client used, so a challenge is not accepted twice (RFC 9700, 2.1.1).
CREATE TABLE IF NOT EXISTS assistant_challenges (
    client_id        text NOT NULL,
    challenge_digest text NOT NULL,
    ends_at          timestamptz NOT NULL,
    PRIMARY KEY (client_id, challenge_digest)
);

-- Access and refresh tokens. request_id ties every token of one approval together, across the
-- rotations of its refresh token, so one stolen refresh token ends them all.
CREATE TABLE IF NOT EXISTS assistant_tokens (
    signature_digest        text PRIMARY KEY,
    kind                    text NOT NULL CHECK (kind IN ('access', 'refresh')),
    request_id              text NOT NULL,
    grant_id                uuid NOT NULL REFERENCES assistant_grants(id) ON DELETE CASCADE,
    access_signature_digest text,
    request                 jsonb NOT NULL,
    created_at              timestamptz NOT NULL DEFAULT now(),
    ends_at                 timestamptz NOT NULL,
    rotated_at              timestamptz,
    ended_at                timestamptz
);
CREATE INDEX IF NOT EXISTS assistant_tokens_request ON assistant_tokens (request_id);
CREATE INDEX IF NOT EXISTS assistant_tokens_grant ON assistant_tokens (grant_id);
CREATE INDEX IF NOT EXISTS assistant_tokens_ends ON assistant_tokens (ends_at);
