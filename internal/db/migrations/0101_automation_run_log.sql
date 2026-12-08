-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- The run log of the Automation screen (spec 121, wave AU3). A run gets a number of its own,
-- which people read out and filter by (PLT-118, PLT-119); it counts up over every rule. The
-- column has no default when it is added, so no table is rewritten; the default is set right
-- after. The runs already there are not numbered: a backfill would hold the table closed to new
-- runs while it ran, and they age out of the log within 30 days, so the screen shows them without
-- a number. The previous release inserts runs without naming the column, so the default fills it,
-- and it ignores the column when it reads. Like every migration since 0049 it may run twice.
CREATE SEQUENCE IF NOT EXISTS automation_run_numbers;
ALTER TABLE automation_runs ADD COLUMN IF NOT EXISTS number bigint;
ALTER TABLE automation_runs ALTER COLUMN number SET DEFAULT nextval('automation_run_numbers');
