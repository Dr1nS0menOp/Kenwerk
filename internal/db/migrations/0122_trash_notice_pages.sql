-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- The pages in the trash a person may still be told about (spec 127, wave AT2): the pages that
-- person could see before they went there. A controlled page is left out whoever asks, as which
-- version a reader had is not asked of the trash. A new function: the previous release calls
-- none of it.
CREATE OR REPLACE FUNCTION perm_trash_notice_pages(u uuid, allowed uuid[]) RETURNS TABLE (page_id uuid)
    LANGUAGE sql STABLE AS $$
    SELECT p.id
    FROM pages p
    WHERE p.status = 'trashed' AND p.kind <> 'template'
      AND (p.pre_trash_status = 'published' OR (p.pre_trash_status = 'draft' AND p.created_by = u))
      AND p.space_id IN (SELECT ps.space_id FROM perm_spaces(u, 'space.view', allowed) ps)
      AND p.id NOT IN (SELECT h.page_id FROM perm_hidden_pages(u) h)
      AND NOT EXISTS (SELECT 1 FROM page_control pc WHERE pc.page_id = p.id)
$$;
