-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- Live documents (spec 127, wave CR3): a page that needs no publishing. A live document is a
-- page with a flag, not a new kind, so every rule about who sees or edits a page holds for it
-- without a change, and the previous release, which ignores the new columns, treats it as a
-- page with a shared draft (D75). Like every migration since 0049 it may run twice.

ALTER TABLE pages ADD COLUMN IF NOT EXISTS live boolean NOT NULL DEFAULT false;

-- automatic marks a version the worker made from the shared draft; only these are ever thinned.
-- title_only marks a rename, which leaves the text of the shared draft as it was.
-- A node of the previous release writes neither, so what it writes counts as a person's.
ALTER TABLE page_versions ADD COLUMN IF NOT EXISTS automatic boolean NOT NULL DEFAULT false;
ALTER TABLE page_versions ADD COLUMN IF NOT EXISTS title_only boolean NOT NULL DEFAULT false;

-- What the worker needs to know about a live document between two versions.
CREATE TABLE IF NOT EXISTS live_documents (
    page_id         uuid PRIMARY KEY REFERENCES pages (id) ON DELETE CASCADE,
    -- Who wrote last, as the editing service said. A version is made with this person's rights.
    writer_id       uuid,
    -- The updated_at of the shared draft at the last store that this release saw. When the two
    -- differ, somebody stored through a release that does not know live documents, and the
    -- writer is unknown.
    stored_at       timestamptz,
    pending_since   timestamptz,
    due_at          timestamptz,
    -- Why no version is made for the text that waits, or ''.
    paused          text NOT NULL DEFAULT '',
    published_title text,
    -- Versions up to this one are part of the shared draft, whatever made them.
    agreed_version  integer NOT NULL DEFAULT 0,
    -- The hourly digest: when it is due and what it names.
    digest_due      timestamptz,
    digest_editors  uuid[] NOT NULL DEFAULT '{}',
    digest_mentions uuid[] NOT NULL DEFAULT '{}',
    digest_assigned uuid[] NOT NULL DEFAULT '{}',
    -- The last digest sent, which the feed shows.
    told_at         timestamptz,
    told_version    integer,
    told_by         uuid
);
CREATE INDEX IF NOT EXISTS live_documents_due_idx ON live_documents (due_at) WHERE due_at IS NOT NULL;
CREATE INDEX IF NOT EXISTS live_documents_digest_idx ON live_documents (digest_due) WHERE digest_due IS NOT NULL;
CREATE INDEX IF NOT EXISTS live_documents_told_idx ON live_documents (told_at DESC) WHERE told_at IS NOT NULL;
