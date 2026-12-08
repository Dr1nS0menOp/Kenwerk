-- phase: expand
-- transaction: none
-- SPDX-License-Identifier: Apache-2.0
-- The run log across rules, newest first, has no rule to start from (PLT-118), so it reads the
-- runs by time. Built alongside, so runs are written while it builds. The previous release reads
-- nothing of it.
CREATE INDEX CONCURRENTLY IF NOT EXISTS automation_runs_created_idx ON automation_runs (created_at DESC, id DESC);
