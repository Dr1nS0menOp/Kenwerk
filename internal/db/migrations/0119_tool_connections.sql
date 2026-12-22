-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- Spec 127, wave NC1 (PLT-153, PLT-156, PLT-196 to PLT-198): connections to outside tools, of which
-- Nextcloud is the first kind, and the accounts people link to them. Secrets and tokens are sealed
-- (ADR-011) and re-sealed by the key rotation; nothing here is read by the release before, which has
-- no such tables. Like every migration since 0049, it may run twice.

-- One row per connection; one Nextcloud per instance in these waves (spec 127, D24). Who may link
-- is NULL for everyone but guests, or the groups chosen; spaces is NULL for every space.
CREATE TABLE IF NOT EXISTS tool_connections (
    id uuid PRIMARY KEY,
    kind text NOT NULL CHECK (kind IN ('nextcloud')),
    name text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 60),
    base_url text NOT NULL CHECK (char_length(base_url) BETWEEN 1 AND 2048),
    client_id text NOT NULL CHECK (char_length(client_id) BETWEEN 1 AND 255),
    client_secret_sealed bytea,
    internal_network boolean NOT NULL DEFAULT false,
    link_groups uuid[] CHECK (link_groups IS NULL OR cardinality(link_groups) BETWEEN 1 AND 100),
    spaces uuid[] CHECK (spaces IS NULL OR cardinality(spaces) BETWEEN 1 AND 500),
    allow_copy boolean NOT NULL DEFAULT true,
    share_links boolean NOT NULL DEFAULT false,
    share_max_days integer NOT NULL DEFAULT 30 CHECK (share_max_days BETWEEN 1 AND 365),
    share_password_required boolean NOT NULL DEFAULT false,
    status text NOT NULL DEFAULT 'not_checked' CHECK (status IN ('not_checked', 'working', 'not_reachable', 'refused')),
    failed_checks integer NOT NULL DEFAULT 0 CHECK (failed_checks >= 0),
    version text NOT NULL DEFAULT '' CHECK (char_length(version) <= 40),
    checked_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX IF NOT EXISTS tool_connections_one_per_kind ON tool_connections (kind);

-- A person's account at a connection. refreshing_until is the lease of a refresh in progress: a
-- node takes it with one short statement and holds no row lock while it calls the tool (D11).
-- Removing the connection or the person removes the account; leaving deletes it in the
-- transaction that ends the person's sessions.
CREATE TABLE IF NOT EXISTS tool_accounts (
    user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    connection_id uuid NOT NULL REFERENCES tool_connections (id) ON DELETE CASCADE,
    remote_user text NOT NULL CHECK (char_length(remote_user) BETWEEN 1 AND 255),
    access_token_sealed bytea,
    refresh_token_sealed bytea,
    access_expires_at timestamptz NOT NULL,
    refreshing_until timestamptz,
    needs_relink boolean NOT NULL DEFAULT false,
    linked_at timestamptz NOT NULL DEFAULT now(),
    last_used_at timestamptz,
    PRIMARY KEY (user_id, connection_id)
);
CREATE INDEX IF NOT EXISTS tool_accounts_connection ON tool_accounts (connection_id);

-- A linked account holds tokens that act as the person at the tool, so it is a way in: an example
-- person (migration 0083, spec 104) never has one, whatever code tries.
DROP TRIGGER IF EXISTS tool_accounts_no_example_person ON tool_accounts;
CREATE TRIGGER tool_accounts_no_example_person BEFORE INSERT OR UPDATE OF user_id ON tool_accounts
    FOR EACH ROW EXECUTE FUNCTION example_person_refused();
