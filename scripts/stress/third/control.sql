-- SPDX-License-Identifier: Apache-2.0
-- Puts about a tenth of the pages of every space under document control, the same pages
-- and the same shares as markControlled in internal/app/control_realdata_test.go, so the
-- reads on the server compare with those measured on the real-data dump (limits.md,
-- spec 064): 80% approved by their last editor, 15% never approved, 5% withdrawn. It writes
-- the tables directly, as bench-data.sql does: for a test instance only, never a real one.
-- It runs once; a database that has control already keeps it.
--   psql < control.sql
\set ON_ERROR_STOP on
SELECT count(*) = 0 AS no_control FROM page_control \gset
\if :no_control
BEGIN;
INSERT INTO workflows (id, space_id, name, created_by)
SELECT gen_random_uuid(), s.id, 'Review', s.created_by FROM spaces s;
INSERT INTO workflow_versions (workflow_id, version, definition, saved_by)
SELECT w.id, 1, '{"states": [
    {"id": "draft", "name": "Draft", "kind": "draft", "start": true},
    {"id": "review", "name": "In review", "kind": "in_review"},
    {"id": "approved", "name": "Approved", "kind": "approved"},
    {"id": "withdrawn", "name": "Withdrawn", "kind": "obsolete"}],
 "transitions": [
    {"id": "submit", "name": "Send for review", "from": "draft", "to": "review"},
    {"id": "approve", "name": "Approve", "from": "review", "to": "approved"},
    {"id": "withdraw", "name": "Withdraw", "from": "approved", "to": "withdrawn"}]}'::jsonb, w.created_by
FROM workflows w;
INSERT INTO page_control (page_id, workflow_id, workflow_version, state_id, state_kind, approved_version,
    approved_state_id, approved_at, approved_by, head_version, governed_by, governed_from)
SELECT p.id, w.id, 1,
    CASE WHEN h < 80 THEN 'approved' WHEN h < 95 THEN 'draft' ELSE 'withdrawn' END,
    CASE WHEN h < 80 THEN 'approved' WHEN h < 95 THEN 'draft' ELSE 'obsolete' END,
    CASE WHEN h < 80 OR h >= 95 THEN p.current_version END,
    CASE WHEN h < 80 OR h >= 95 THEN 'approved' END,
    CASE WHEN h < 80 OR h >= 95 THEN p.updated_at END,
    CASE WHEN h < 80 THEN p.updated_by END,
    p.current_version, 'page', p.id
FROM (SELECT p.*, abs(hashtext(p.id::text)) % 100 AS h, abs(hashtext(p.id::text || 'c')) % 10 AS pick FROM pages p) p
JOIN workflows w ON w.space_id = p.space_id
WHERE p.pick = 0 AND p.kind IN ('page', 'post', 'database') AND p.status = 'published';
INSERT INTO attachment_pins (page_id, page_version, attachment_ids, versions, filenames)
SELECT pc.page_id, p.current_version, COALESCE(array_agg(a.id ORDER BY a.id) FILTER (WHERE a.id IS NOT NULL), '{}'),
    COALESCE(array_agg(a.current_version ORDER BY a.id) FILTER (WHERE a.id IS NOT NULL), '{}'),
    COALESCE(array_agg(a.filename ORDER BY a.id) FILTER (WHERE a.id IS NOT NULL), '{}')
FROM page_control pc JOIN pages p ON p.id = pc.page_id
LEFT JOIN attachment_refs r ON r.page_id = pc.page_id AND r.version = p.current_version
LEFT JOIN attachments a ON a.id = r.attachment_id AND a.page_id = pc.page_id AND a.status = 'active'
GROUP BY pc.page_id, p.current_version ON CONFLICT DO NOTHING;
-- The nodes keep permission facts while this number stays the same (ARC-231); the rows
-- above change what readers may see, so every node must read them again.
UPDATE permission_generation SET n = n + 1;
COMMIT;
ANALYZE page_control;
ANALYZE attachment_pins;
\else
\echo 'page_control has rows already: left as it is'
\endif
SELECT state_kind, count(*) AS pages FROM page_control GROUP BY state_kind ORDER BY state_kind;
