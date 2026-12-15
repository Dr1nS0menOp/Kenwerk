-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- A running job shows that its worker is alive (wave FX19). The worker writes heartbeat_at when it
-- claims a job and every half minute while the job runs, so a job whose worker stopped is found
-- within minutes instead of after the longest a job may run. The column has no default, so no
-- table is rewritten. The previous release neither writes nor reads it: a job it claims keeps a
-- heartbeat older than its start, or none, and is judged by the bound of that release, so no job
-- of an older node is failed early during a rolling upgrade. Like every migration since 0049 it
-- may run twice.
ALTER TABLE jobs ADD COLUMN IF NOT EXISTS heartbeat_at timestamptz;
