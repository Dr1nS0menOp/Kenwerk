-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- Spec 128, wave WB2: the editing session a version of a board was made of (D84); empty for every
-- other version. On its own, as a publish locks page_versions and attachments one after the other,
-- and a migration that locks both could wait in a circle with one.
ALTER TABLE page_versions
    ADD COLUMN IF NOT EXISTS session_started_at timestamptz,
    ADD COLUMN IF NOT EXISTS session_ended_at timestamptz;
