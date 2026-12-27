-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- Whiteboards that can be written (spec 128, wave WB2). It only adds, and widens what is allowed.
-- The previous release has no whiteboard to write, and its lists ask for active files, so it shows
-- no hidden one. Like every migration since 0049 it may run twice.

-- A picture of a board that the virus scanner reads has a status of its own (D91), so everything
-- that asks for active files leaves it out. Both checks are NOT VALID: every row there passes them,
-- as no code has written a hidden file yet.
ALTER TABLE attachments DROP CONSTRAINT IF EXISTS attachments_status_check;
ALTER TABLE attachments ADD CONSTRAINT attachments_status_check
    CHECK (status IN ('active', 'trashed', 'hidden')) NOT VALID;
ALTER TABLE attachments DROP CONSTRAINT IF EXISTS attachments_hidden_check;
ALTER TABLE attachments ADD CONSTRAINT attachments_hidden_check
    CHECK (hidden = (status = 'hidden')) NOT VALID;

-- The pictures the latest save waits for, each with the shapes that show it: [] while that save is
-- the clean one, and then the clean_ columns are empty (D79).
ALTER TABLE whiteboard_working ADD COLUMN IF NOT EXISTS latest_waits_for jsonb NOT NULL DEFAULT '[]';
-- Counts the saves, so a change that was worked out beforehand knows whether the board is still
-- the one it read (D89).
ALTER TABLE whiteboard_working ADD COLUMN IF NOT EXISTS save_number bigint NOT NULL DEFAULT 0;
-- When the sweep tries again after a failure (D86).
ALTER TABLE whiteboard_working ADD COLUMN IF NOT EXISTS retry_at timestamptz;

-- The editing session a version of a board was made of (D84); empty for every other version.
ALTER TABLE page_versions ADD COLUMN IF NOT EXISTS session_started_at timestamptz;
ALTER TABLE page_versions ADD COLUMN IF NOT EXISTS session_ended_at timestamptz;