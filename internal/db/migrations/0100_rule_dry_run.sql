-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- Spec 121, wave AU8: the holder's last dry run of a rule with a dangerous step. dry_run_at is
-- when it was made, dry_run_hash names the steps and the holder it was about, and dry_run_by is
-- the person who made it, never an assistant or a script (PLT-178). A rule is switched on, with
-- such a step, only when all three are fresh and match. The previous release reads
-- neither column and does not know the guard, so a holder who saves through such a node during a
-- rolling upgrade can still switch a rule on without a dry run, as before; the window ends with
-- the upgrade (spec 121, "Old and new nodes side by side"). Rules already on keep running. Like
-- every migration since 0049, it may run twice.
ALTER TABLE automation_rules ADD COLUMN IF NOT EXISTS dry_run_at timestamptz;
ALTER TABLE automation_rules ADD COLUMN IF NOT EXISTS dry_run_hash text;
ALTER TABLE automation_rules ADD COLUMN IF NOT EXISTS dry_run_by uuid;
