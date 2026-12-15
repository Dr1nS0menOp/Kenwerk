-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- Spec 121, wave AU13: a sweep, a For each step over a scope, done in batches across jobs
-- (PLT-172, PLT-173). The number is a placeholder above the newest on main and is given again
-- when the wave lands.
--   automation_runs.sweep        the place of a sweep that is going on: its phase, the last page it
--                                finished, its counts, the job that owns it now, and the lines of the
--                                batch in hand. NULL for a run that does not sweep.
--   automation_rules.sweep_after the last page a sweep of the rule looked at when it stopped at a
--                                limit, so the next run goes on after it; NULL starts at the first page.
-- The previous release neither reads nor writes either column: it runs no rule with a scope, because
-- it reads the set as unknown and finds a problem (spec 121, "Old and new nodes side by side"). Like
-- every migration since 0049, it may run twice.
ALTER TABLE automation_runs ADD COLUMN IF NOT EXISTS sweep jsonb;
ALTER TABLE automation_rules ADD COLUMN IF NOT EXISTS sweep_after uuid;
