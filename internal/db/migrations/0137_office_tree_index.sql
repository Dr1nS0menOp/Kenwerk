-- phase: expand
-- transaction: none
-- SPDX-License-Identifier: Apache-2.0
-- Spec 126: an office item has a place in the tree, so what is below one does not stand at the top.
-- The index of 0127 serves the previous release until a later contract migration drops it.
CREATE INDEX CONCURRENTLY IF NOT EXISTS pages_outside_tree_idx ON pages (space_id)
    WHERE archived_at IS NOT NULL OR status <> 'published' OR kind NOT IN ('page', 'folder', 'link', 'database', 'whiteboard', 'office');
