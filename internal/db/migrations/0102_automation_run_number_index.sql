-- phase: expand
-- transaction: none
-- SPDX-License-Identifier: Apache-2.0
-- A run is found by its number (PLT-119), and no two runs share one. Built alongside, so runs
-- are written while it builds. The previous release reads nothing of it.
CREATE UNIQUE INDEX CONCURRENTLY IF NOT EXISTS automation_runs_number_idx ON automation_runs (number);
