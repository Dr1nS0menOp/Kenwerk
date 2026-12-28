-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- Spec 126, wave OF3: the office editor as a part of the connections: its engine, where that runs,
-- the address Kenwerk reaches it at (empty for the one in Compose, which is fixed) and the origin
-- the browser reaches it at. The previous release names its own columns when it reads and writes
-- the row, so it leaves these as they are. Like every migration since 0049, it may run twice.

ALTER TABLE connections ADD COLUMN IF NOT EXISTS office_editor_engine text NOT NULL DEFAULT '';
ALTER TABLE connections ADD COLUMN IF NOT EXISTS office_editor_placement text NOT NULL DEFAULT '';
ALTER TABLE connections ADD COLUMN IF NOT EXISTS office_editor_url text NOT NULL DEFAULT '';
ALTER TABLE connections ADD COLUMN IF NOT EXISTS office_editor_public_url text NOT NULL DEFAULT '';
ALTER TABLE connections DROP CONSTRAINT IF EXISTS connections_office_editor_check;
-- NOT VALID: the row already there has the defaults, so there is nothing to read under the lock;
-- new and changed rows are checked from now on.
ALTER TABLE connections ADD CONSTRAINT connections_office_editor_check
    CHECK ((office_editor_engine = '' AND office_editor_placement = '' AND office_editor_url = '' AND office_editor_public_url = '')
        OR (office_editor_engine = 'collabora' AND office_editor_public_url <> ''
            AND ((office_editor_placement = 'compose' AND office_editor_url = '')
                OR (office_editor_placement = 'server' AND office_editor_url <> '')))) NOT VALID;
