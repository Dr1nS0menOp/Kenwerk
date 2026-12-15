-- phase: expand
-- transaction: none
-- SPDX-License-Identifier: Apache-2.0
-- Spec 121, wave AU13. The number is a placeholder and is given again when the wave lands. It finds
-- the sweeps that are going on: the check that a rule has one sweep at a time, and the task that
-- goes on with a sweep whose worker stopped. Built alongside, so runs are written while it builds.
-- The previous release reads nothing of it.
CREATE INDEX CONCURRENTLY IF NOT EXISTS automation_runs_sweeping_idx ON automation_runs (rule_id)
    WHERE sweep IS NOT NULL AND state IN ('queued', 'running');
