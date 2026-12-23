-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- Whiteboards (spec 128, wave WB1): a kind of item for a board drawn in draw.io, the two tables
-- its editing uses, and the mark of a file that no list shows. It only widens what is allowed,
-- and the previous release, which makes none of this, keeps working beside it. Like every
-- migration since 0049 it may run twice.

-- The kinds of item. The rows are checked in the next migration, so no write waits for a scan.
ALTER TABLE pages DROP CONSTRAINT IF EXISTS pages_kind_check;
ALTER TABLE pages ADD CONSTRAINT pages_kind_check
    CHECK (kind IN ('page', 'post', 'folder', 'link', 'template', 'database', 'whiteboard')) NOT VALID;

-- A picture of a board that the virus scanner reads is a file that no list shows (spec 128, 6.5).
ALTER TABLE attachments ADD COLUMN IF NOT EXISTS hidden boolean NOT NULL DEFAULT false;

-- Who holds a board (spec 128, 7.2): a lease, kept only as the hash of its token.
CREATE TABLE IF NOT EXISTS whiteboard_locks (
    page_id      uuid PRIMARY KEY REFERENCES pages (id) ON DELETE CASCADE,
    user_id      uuid NOT NULL,
    token_hash   bytea NOT NULL,
    taken_at     timestamptz NOT NULL DEFAULT now(),
    expires_at   timestamptz NOT NULL,
    last_save_at timestamptz
);

-- The working copy of a board (spec 128, 7.4 and 8): the latest save, and the newest save
-- whose pictures are all clean, which readers see.
CREATE TABLE IF NOT EXISTS whiteboard_working (
    page_id            uuid PRIMARY KEY REFERENCES pages (id) ON DELETE CASCADE,
    latest_drawing     text NOT NULL,
    latest_words       text NOT NULL DEFAULT '',
    latest_saved_by    uuid NOT NULL,
    latest_saved_at    timestamptz NOT NULL DEFAULT now(),
    clean_drawing      text,
    clean_words        text NOT NULL DEFAULT '',
    clean_saved_by     uuid,
    clean_saved_at     timestamptz,
    -- The session that the next version is made of.
    base_version       integer NOT NULL,
    changed            boolean NOT NULL DEFAULT false,
    session_started_at timestamptz,
    contributors       uuid[] NOT NULL DEFAULT '{}'
);

-- The lists of what a person reaches name the kinds they hand out, so a kind they do not know
-- is reached by nobody. A whiteboard is edited with page.edit (spec 128, D1).
-- permissions.Evaluate is the same rule, and the matrix test holds the two equal. The
-- one-argument forms ask these and need no change.
CREATE OR REPLACE FUNCTION perm_visible_pages(u uuid, allowed uuid[]) RETURNS TABLE (page_id uuid)
    LANGUAGE sql STABLE AS $$
    SELECT p.id
    FROM pages p
    WHERE p.space_id IN (SELECT ps.space_id FROM perm_spaces(u, 'space.view', allowed) ps)
      AND (p.status = 'published' OR (p.status = 'draft' AND p.created_by = u))
      AND p.kind <> 'template'
      AND p.kind IN ('page', 'post', 'folder', 'link', 'database', 'whiteboard')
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
      AND p.kind IN ('page', 'post', 'folder', 'link', 'database', 'whiteboard')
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
            WHEN p.kind IN ('page', 'post', 'folder', 'link', 'whiteboard')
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
        AND p.kind IN ('page', 'post', 'folder', 'link', 'database', 'whiteboard')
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
            WHEN p.kind IN ('page', 'post', 'folder', 'link', 'whiteboard')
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
      AND p.kind IN ('page', 'post', 'folder', 'link', 'database', 'whiteboard')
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

-- The pages in the trash a person may still be told about (0122), now held to the known kinds.
CREATE OR REPLACE FUNCTION perm_trash_notice_pages(u uuid, allowed uuid[]) RETURNS TABLE (page_id uuid)
    LANGUAGE sql STABLE AS $$
    SELECT p.id
    FROM pages p
    WHERE p.status = 'trashed'
      AND p.kind <> 'template'
      AND p.kind IN ('page', 'post', 'folder', 'link', 'database', 'whiteboard')
      AND (p.pre_trash_status = 'published' OR (p.pre_trash_status = 'draft' AND p.created_by = u))
      AND p.space_id IN (SELECT ps.space_id FROM perm_spaces(u, 'space.view', allowed) ps)
      AND p.id NOT IN (SELECT h.page_id FROM perm_hidden_pages(u) h)
      AND NOT EXISTS (SELECT 1 FROM page_control pc WHERE pc.page_id = p.id)
$$;
