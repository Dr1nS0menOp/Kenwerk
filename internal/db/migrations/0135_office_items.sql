-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- Office documents as a kind of item (spec 126, wave OF2): the kind, the file and the words of an
-- item, the versions the office engine makes, and the tab a token was made for. It only widens what
-- is allowed, and the previous release, which makes none of this, keeps working beside it. Like every
-- migration since 0049 it may run twice.

-- The kinds of item. The rows are checked in the next migration, so no write waits for a scan.
ALTER TABLE pages DROP CONSTRAINT IF EXISTS pages_kind_check;
ALTER TABLE pages ADD CONSTRAINT pages_kind_check
    CHECK (kind IN ('page', 'post', 'folder', 'link', 'template', 'database', 'whiteboard', 'office')) NOT VALID;

-- What an office item is beside its page (D46): its format, the file that holds it, and the words
-- the worker read from that file for search.
CREATE TABLE IF NOT EXISTS office_items (
    page_id       uuid PRIMARY KEY REFERENCES pages (id) ON DELETE CASCADE,
    format        text NOT NULL CHECK (format IN ('presentation', 'text', 'spreadsheet')),
    attachment_id uuid NOT NULL UNIQUE REFERENCES attachments (id) ON DELETE CASCADE,
    words         text NOT NULL DEFAULT '',
    -- When the worker reads the file again; NULL when it has read the newest version (D57).
    read_due_at   timestamptz
);
CREATE INDEX IF NOT EXISTS office_items_read_due_idx ON office_items (read_due_at) WHERE read_due_at IS NOT NULL;

-- The versions of a file that the office engine made (D50). A version that is not finished is
-- replaced by the next save of the same session. A version nobody made in the engine has no row.
CREATE TABLE IF NOT EXISTS office_versions (
    attachment_id uuid        NOT NULL,
    number        integer     NOT NULL,
    -- The name the file had in the engine, which names the session (D32).
    file_id       uuid        NOT NULL,
    opened_at     timestamptz NOT NULL DEFAULT now(),
    finished      boolean     NOT NULL DEFAULT false,
    contributors  uuid[]      NOT NULL DEFAULT '{}',
    PRIMARY KEY (attachment_id, number),
    FOREIGN KEY (attachment_id, number) REFERENCES attachment_versions (attachment_id, number) ON DELETE CASCADE
);

-- The tab of the browser a token was made for: opening the file again there replaces the token (D53).
ALTER TABLE office_tokens ADD COLUMN IF NOT EXISTS tab_id uuid;

-- The lists of what a person reaches name the kinds they hand out, so a kind they do not know
-- is reached by nobody. An office item is edited with page.edit (D47). permissions.Evaluate is the
-- same rule, and the matrix test holds the two equal. The one-argument forms ask these and need no
-- change. Apart from the kind, each body is that of 0125.
CREATE OR REPLACE FUNCTION perm_visible_pages(u uuid, allowed uuid[]) RETURNS TABLE (page_id uuid)
    LANGUAGE sql STABLE AS $$
    SELECT p.id
    FROM pages p
    WHERE p.space_id IN (SELECT ps.space_id FROM perm_spaces(u, 'space.view', allowed) ps)
      AND (p.status = 'published' OR (p.status = 'draft' AND p.created_by = u))
      AND p.kind <> 'template'
      AND p.kind IN ('page', 'post', 'folder', 'link', 'database', 'whiteboard', 'office')
      AND p.id NOT IN (SELECT h.page_id FROM perm_hidden_pages(u) h)
      AND p.id NOT IN (SELECT c.page_id FROM perm_control_hidden_pages(u) c)
$$;

CREATE OR REPLACE FUNCTION perm_listed_pages(u uuid, allowed uuid[]) RETURNS TABLE (page_id uuid)
    LANGUAGE sql STABLE AS $$
    SELECT p.id
    FROM pages p
    WHERE p.space_id IN (SELECT ps.space_id FROM perm_spaces(u, 'space.view', allowed) ps)
      AND (p.status = 'published' OR (p.status = 'draft' AND p.created_by = u))
      AND p.kind <> 'template'
      AND p.kind IN ('page', 'post', 'folder', 'link', 'database', 'whiteboard', 'office')
      AND p.archived_at IS NULL
      AND p.id NOT IN (SELECT h.page_id FROM perm_hidden_pages(u) h)
      AND p.id NOT IN (SELECT c.page_id FROM perm_control_hidden_pages(u) c)
$$;

CREATE OR REPLACE FUNCTION perm_editable_pages(u uuid, allowed uuid[]) RETURNS TABLE (page_id uuid)
    LANGUAGE sql STABLE AS $$
    SELECT v.page_id
    FROM perm_visible_pages(u, allowed) v
    JOIN pages p ON p.id = v.page_id
    JOIN spaces s ON s.id = p.space_id
    WHERE s.status = 'active' AND p.archived_at IS NULL
      AND s.pair_role IS DISTINCT FROM 'published'
      AND CASE WHEN p.kind = 'database'
            THEN p.space_id IN (SELECT e.space_id FROM perm_spaces(u, 'database.edit') e)
            WHEN p.kind IN ('page', 'post', 'folder', 'link', 'whiteboard', 'office')
            THEN p.space_id IN (SELECT e.space_id FROM perm_spaces(u, 'page.edit') e)
            ELSE false END
      AND p.id NOT IN (
        SELECT r.page_id
        FROM page_restrictions r
        WHERE r.kind = 'edit'
        GROUP BY r.page_id
        HAVING NOT bool_or(
               (r.subject_type = 'user' AND r.subject_id = u)
            OR (r.subject_type = 'group' AND r.subject_id IN
                   (SELECT gm.group_id FROM group_members gm WHERE gm.user_id = u))))
$$;

CREATE OR REPLACE FUNCTION perm_review_pages(u uuid, allowed uuid[]) RETURNS TABLE (page_id uuid)
    LANGUAGE sql STABLE AS $$
    SELECT r.page_id
    FROM workflow_reviewers wr
    JOIN workflow_rounds r ON r.id = wr.round_id AND r.status = 'open' AND r.review_stage = wr.stage
    JOIN page_control pc ON pc.page_id = r.page_id AND pc.state_id = wr.state_id
    JOIN pages p ON p.id = r.page_id AND p.status <> 'trashed' AND p.kind <> 'template'
        AND p.kind IN ('page', 'post', 'folder', 'link', 'database', 'whiteboard', 'office')
    JOIN users x ON x.id = wr.user_id AND x.type = 'member'
    WHERE wr.user_id = u AND wr.removed_at IS NULL
      AND p.space_id IN (SELECT ps.space_id FROM perm_spaces(u, 'space.view', allowed) ps)
$$;

CREATE OR REPLACE FUNCTION perm_control_hidden_pages(u uuid) RETURNS TABLE (page_id uuid)
    LANGUAGE sql STABLE AS $$
    SELECT p.id
    FROM pages p
    WHERE p.id = ANY (ARRAY(SELECT pc.page_id FROM page_control pc
                            WHERE pc.approved_version IS NULL OR pc.state_kind = 'obsolete'))
      AND NOT (
          CASE WHEN p.kind = 'database'
            THEN p.space_id IN (SELECT e.space_id FROM perm_spaces(u, 'database.edit') e)
            WHEN p.kind IN ('page', 'post', 'folder', 'link', 'whiteboard', 'office')
            THEN p.space_id IN (SELECT e.space_id FROM perm_spaces(u, 'page.edit') e)
            ELSE false END
          AND p.id NOT IN (
            SELECT r.page_id
            FROM page_restrictions r
            WHERE r.kind = 'edit'
            GROUP BY r.page_id
            HAVING NOT bool_or(
                   (r.subject_type = 'user' AND r.subject_id = u)
                OR (r.subject_type = 'group' AND r.subject_id IN
                       (SELECT gm.group_id FROM group_members gm WHERE gm.user_id = u)))))
$$;

CREATE OR REPLACE FUNCTION perm_page_readers(subject_page uuid, people uuid[]) RETURNS TABLE (user_id uuid)
    LANGUAGE sql STABLE AS $$
    -- What does not depend on the person is read once, not once per person.
    WITH levels AS MATERIALIZED (
        SELECT r.page_id, r.subject_type, r.subject_id
        FROM page_tree t
        JOIN page_restrictions r ON r.page_id = t.ancestor_id AND r.kind = 'view'
        WHERE t.descendant_id = subject_page
    ), unapproved AS MATERIALIZED (
        SELECT EXISTS (SELECT 1 FROM page_control pc WHERE pc.page_id = subject_page
                       AND (pc.approved_version IS NULL OR pc.state_kind = 'obsolete')) AS hidden
    )
    SELECT x.id
    FROM unnest(people) AS x (id)
    JOIN pages p ON p.id = subject_page
    CROSS JOIN unapproved
    WHERE p.space_id IN (SELECT ps.space_id FROM perm_spaces(x.id, 'space.view') ps)
      AND (p.status = 'published' OR (p.status = 'draft' AND p.created_by = x.id))
      AND p.kind <> 'template'
      AND p.kind IN ('page', 'post', 'folder', 'link', 'database', 'whiteboard', 'office')
      AND NOT EXISTS (
          SELECT 1
          FROM levels l
          GROUP BY l.page_id
          HAVING NOT bool_or(
                 (l.subject_type = 'user' AND l.subject_id = x.id)
              OR (l.subject_type = 'group' AND l.subject_id IN
                     (SELECT gm.group_id FROM group_members gm WHERE gm.user_id = x.id))))
      AND CASE WHEN unapproved.hidden
               THEN subject_page NOT IN (SELECT c.page_id FROM perm_control_hidden_pages(x.id) c)
               ELSE true END
$$;

CREATE OR REPLACE FUNCTION perm_trash_notice_pages(u uuid, allowed uuid[]) RETURNS TABLE (page_id uuid)
    LANGUAGE sql STABLE AS $$
    SELECT p.id
    FROM pages p
    WHERE p.status = 'trashed'
      AND p.kind <> 'template'
      AND p.kind IN ('page', 'post', 'folder', 'link', 'database', 'whiteboard', 'office')
      AND (p.pre_trash_status = 'published' OR (p.pre_trash_status = 'draft' AND p.created_by = u))
      AND p.space_id IN (SELECT ps.space_id FROM perm_spaces(u, 'space.view', allowed) ps)
      AND p.id NOT IN (SELECT h.page_id FROM perm_hidden_pages(u) h)
      AND NOT EXISTS (SELECT 1 FROM page_control pc WHERE pc.page_id = p.id)
$$;
