-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- Spec 126, wave OF3: whether the office editor can be used. The worker checks it as a helper, and
-- every node says whether the engine can reach it. The previous release writes its own columns by
-- name and leaves these as they are; its worker forgets the row of the office editor, which then
-- counts as not checked. Like every migration since 0049, it may run twice.

-- Every row there already meets the wider check, which holds for every new row at once; NOT VALID
-- only skips reading the old ones under the lock.
ALTER TABLE helper_health DROP CONSTRAINT IF EXISTS helper_health_name_check;
ALTER TABLE helper_health ADD CONSTRAINT helper_health_name_check
    CHECK (name IN ('pdf', 'office', 'drawing', 'collaboration', 'scanner', 'office_editor')) NOT VALID;
-- What was checked, so a result of the engine before counts for no other, and when it last answered.
-- Only the office editor uses them.
ALTER TABLE helper_health ADD COLUMN IF NOT EXISTS address text NOT NULL DEFAULT '';
ALTER TABLE helper_health ADD COLUMN IF NOT EXISTS last_ok_at timestamptz;

-- Empty is a node of the release before, which says nothing.
ALTER TABLE nodes ADD COLUMN IF NOT EXISTS office_listener text NOT NULL DEFAULT '';
ALTER TABLE nodes ADD COLUMN IF NOT EXISTS office_called_at timestamptz;
