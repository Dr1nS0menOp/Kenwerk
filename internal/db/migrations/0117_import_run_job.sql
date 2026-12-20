-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- Spec 119, wave FX22: an import run names the job that may write it, the last one queued for it
-- (a read, a carry-out, a count or a hand-over), so a job that comes late, such as one retried after
-- the run went on in another job, ends nothing and leaves the upload alone. A run of a release before,
-- and a run that an older node queued a job for, names no job or one that no longer waits or runs;
-- the job that has it then may write it, as before. No default and no foreign key, so no table is
-- rewritten and the clean-up of old jobs is not held up; the release before neither writes nor reads
-- it. Like every migration since 0049, it may run twice.
ALTER TABLE import_runs ADD COLUMN IF NOT EXISTS job_id uuid;
