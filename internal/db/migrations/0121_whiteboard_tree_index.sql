-- phase: expand
-- transaction: none
-- SPDX-License-Identifier: Apache-2.0
-- Spec 128: a whiteboard has a place in the tree, so the children of these still stand at the
-- top. The index of 0028 serves the previous release until a later contract migration drops it.
CREATE INDEX CONCURRENTLY IF NOT EXISTS pages_top_parents_idx ON pages (space_id)
    WHERE archived_at IS NOT NULL OR status <> 'published' OR kind NOT IN ('page', 'folder', 'link', 'database', 'whiteboard');
