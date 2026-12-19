-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- Spec 118, wave CS2b: each node says which settings it started with, as the worker does in
-- ops.workers.settings (spec 075, CSL-602), so the Configuration page can show a tab per process
-- and mark a setting that differs between nodes (CSL-603). Secrets are written as (set). The
-- column has no default, so no table is rewritten; the release before neither writes nor reads
-- it. Like every migration since 0049, it may run twice.
ALTER TABLE nodes ADD COLUMN IF NOT EXISTS settings jsonb
    CHECK (settings IS NULL OR (jsonb_typeof(settings) = 'array' AND pg_column_size(settings) <= 65536));
