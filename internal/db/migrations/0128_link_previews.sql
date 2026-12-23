-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- Spec 127, wave CR2 (EDT-067, ORG-087, ORG-088): smart links and the preview gateway. The release
-- before knows neither the column nor the tables: it shows a smart link as the link entry it is.
-- Like every migration since 0049, it may run twice.

-- A smart link is a link entry that opens as a card (spec 127, D9). NOT VALID: every row already
-- there has the default, so there is nothing to read under the lock; every new row is checked.
ALTER TABLE pages ADD COLUMN IF NOT EXISTS link_display text NOT NULL DEFAULT 'open';
ALTER TABLE pages DROP CONSTRAINT IF EXISTS pages_link_display_known;
ALTER TABLE pages ADD CONSTRAINT pages_link_display_known
    CHECK (link_display = 'open' OR (link_display = 'card' AND kind = 'link')) NOT VALID;

-- How a link entry opens is something a reader sees, so a change of it counts as a change of content
-- for the guard of a space that a release is writing (0061, PUB-221).
DROP TRIGGER IF EXISTS pages_publishing_update ON pages;
CREATE TRIGGER pages_publishing_update BEFORE UPDATE ON pages
    FOR EACH ROW WHEN (OLD.space_id IS DISTINCT FROM NEW.space_id OR OLD.title IS DISTINCT FROM NEW.title
        OR OLD.current_version IS DISTINCT FROM NEW.current_version OR OLD.parent_id IS DISTINCT FROM NEW.parent_id
        OR OLD.position IS DISTINCT FROM NEW.position OR OLD.status IS DISTINCT FROM NEW.status
        OR OLD.archived_at IS DISTINCT FROM NEW.archived_at OR OLD.kind IS DISTINCT FROM NEW.kind
        OR OLD.link_target IS DISTINCT FROM NEW.link_target OR OLD.link_display IS DISTINCT FROM NEW.link_display
        OR OLD.emoji IS DISTINCT FROM NEW.emoji
        OR OLD.full_width IS DISTINCT FROM NEW.full_width OR OLD.header_attachment_id IS DISTINCT FROM NEW.header_attachment_id
        OR OLD.header_position IS DISTINCT FROM NEW.header_position OR OLD.language IS DISTINCT FROM NEW.language)
    EXECUTE FUNCTION publishing_guard();

-- The domains an administrator allows previews of. Empty, as it starts, nothing outside is fetched.
-- An entry covers itself and every name below it.
CREATE TABLE IF NOT EXISTS link_preview_domains (
    domain text PRIMARY KEY CHECK (char_length(domain) BETWEEN 3 AND 253),
    added_at timestamptz NOT NULL DEFAULT now()
);

-- What the gateway kept of an outside page, as plain text and a picture this server drew itself.
-- address_hash is the SHA-256 of the address, so the table holds no list of addresses and names no
-- person or page. Taking a domain off the list removes its previews in the same statement.
-- fetching_until and fetch_id are the lease of a fetch in progress: a node takes it in one short
-- statement and holds no lock while it calls the other site.
CREATE TABLE IF NOT EXISTS link_previews (
    address_hash bytea PRIMARY KEY CHECK (octet_length(address_hash) = 32),
    domain text NOT NULL REFERENCES link_preview_domains (domain) ON DELETE CASCADE,
    title text NOT NULL DEFAULT '' CHECK (char_length(title) <= 300),
    description text NOT NULL DEFAULT '' CHECK (char_length(description) <= 300),
    site_name text NOT NULL DEFAULT '' CHECK (char_length(site_name) <= 300),
    picture bytea CHECK (octet_length(picture) BETWEEN 1 AND 524288),
    fetched_at timestamptz,
    expires_at timestamptz NOT NULL,
    fetching_until timestamptz,
    fetch_id uuid
);
CREATE INDEX IF NOT EXISTS link_previews_domain ON link_previews (domain);
CREATE INDEX IF NOT EXISTS link_previews_expires ON link_previews (expires_at);

-- The moments of the last requests to outside sites, for the limit of the whole installation. One
-- row, so two nodes take turns on it.
CREATE TABLE IF NOT EXISTS link_preview_pace (
    only_row boolean PRIMARY KEY DEFAULT true CHECK (only_row),
    sent timestamptz[] NOT NULL DEFAULT '{}' CHECK (cardinality(sent) <= 100)
);
INSERT INTO link_preview_pace DEFAULT VALUES ON CONFLICT DO NOTHING;
