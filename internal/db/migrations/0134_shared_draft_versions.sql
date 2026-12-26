-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- Spec 106, wave FX29 (D15): the server knows which version was last made from the shared draft of a
-- page, and which changes the shared draft held then. The next publish of a shared draft that holds
-- them all builds on that version, also when the browser that published never noted its number.
-- A snapshot holds numbers of changes, no text. The previous release writes neither: a version it
-- makes is not known here, so the next publish asks as before. Like every migration since 0049, it
-- may run twice.

CREATE TABLE IF NOT EXISTS shared_draft_versions (
    page_id  uuid PRIMARY KEY REFERENCES pages (id) ON DELETE CASCADE,
    number   integer NOT NULL,
    snapshot bytea NOT NULL
);

-- What the shared draft held at its last store. The previous release stores a newer text without
-- it, so it counts only when snapshot_at is the updated_at of the row.
ALTER TABLE collab_documents ADD COLUMN IF NOT EXISTS snapshot bytea;
ALTER TABLE collab_documents ADD COLUMN IF NOT EXISTS snapshot_at timestamptz;
