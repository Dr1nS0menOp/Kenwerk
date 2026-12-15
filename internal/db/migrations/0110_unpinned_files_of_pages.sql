-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- Spec 122, wave PF2f: the files a person may not find, asked only of the pages that matter.
-- perm_unpinned_files(u) looked at every pin of the instance: for a quick search that picks five
-- files it read about 29,000 buffers on the bench data. The new form takes the pages the caller
-- is about to show, and the old form is that form asked of every page (NULL), so the rule has one
-- text (the pattern of 0078).
-- Like every migration since 0049, it may run twice.
CREATE OR REPLACE FUNCTION perm_unpinned_files(u uuid, pages uuid[]) RETURNS TABLE (attachment_id uuid)
    LANGUAGE sql STABLE AS $$
    WITH changed AS MATERIALIZED (
        SELECT a.id, a.page_id
        FROM attachment_pins pin
        JOIN pages p ON p.id = pin.page_id AND p.current_version = pin.page_version
        JOIN attachments a ON a.page_id = pin.page_id AND a.status = 'active'
        WHERE (pages IS NULL OR pin.page_id = ANY (pages))
          AND NOT EXISTS (SELECT 1 FROM unnest(pin.attachment_ids, pin.versions, pin.filenames) AS f (id, version, filename)
                          WHERE f.id = a.id AND f.version = a.current_version AND f.filename = a.filename))
    SELECT c.id FROM changed c
    WHERE c.page_id NOT IN (SELECT e.page_id FROM perm_editable_pages(u) e
                            WHERE e.page_id = ANY (ARRAY(SELECT DISTINCT x.page_id FROM changed x)))
$$;

CREATE OR REPLACE FUNCTION perm_unpinned_files(u uuid) RETURNS TABLE (attachment_id uuid)
    LANGUAGE sql STABLE AS $$
    SELECT x.attachment_id FROM perm_unpinned_files(u, NULL) x
$$;
