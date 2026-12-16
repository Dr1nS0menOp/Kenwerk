-- phase: expand
-- transaction: none
-- SPDX-License-Identifier: Apache-2.0
-- Spec 121, wave AU13. The number is a placeholder and is given again when the wave lands. It finds
-- the dry runs over a scope one person asked for: the one of a rule still under way, which asking
-- again follows, and how many they asked for in the last hour (D167). Built alongside, so jobs are
-- written while it builds. The previous release reads nothing of it.
CREATE INDEX CONCURRENTLY IF NOT EXISTS jobs_scope_tests_idx ON jobs (created_by, created_at)
    WHERE kind = 'automation.sweep_test';
