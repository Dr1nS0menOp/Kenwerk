-- phase: expand
-- statement_timeout: 5m
-- It reads every file and every trash item of a file once, with the page. It writes only what is wrong.
-- SPDX-License-Identifier: Apache-2.0
-- Wave FX39: a file belongs to the space of its page, and its trash item too. A file that was uploaded, or put
-- in the trash, while its page moved could keep the space the page had left. This gives such files and trash
-- items the space of the page. No other table keeps the space of a file.
--
-- Every lock is taken NOWAIT. The previous release takes a page before its files and this one the files first,
-- so a migration that waited with locks in its hands could end either of them. When a row is taken it ends
-- instead with the error of a lock that took too long, and the run tries again a few times. A page that is on
-- its way to another space takes its files and trash items along itself. Like every migration since 0049, it
-- may run twice.

DO $$
DECLARE
    strays uuid[];
BEGIN
    -- The published space of a pair refuses every other write (0061).
    PERFORM set_config('kenwerk.release', 'on', true);

    strays := ARRAY(SELECT a.id FROM attachments a JOIN pages p ON p.id = a.page_id JOIN spaces s ON s.id = p.space_id
        WHERE a.space_id <> p.space_id
        FOR NO KEY UPDATE OF a NOWAIT FOR SHARE OF p NOWAIT FOR KEY SHARE OF s NOWAIT);
    UPDATE attachments a SET space_id = p.space_id FROM pages p WHERE a.id = ANY (strays) AND p.id = a.page_id;

    strays := ARRAY(SELECT t.id FROM trash_items t JOIN attachments a ON a.id = t.object_id
        JOIN pages p ON p.id = a.page_id JOIN spaces s ON s.id = p.space_id
        WHERE t.object_type = 'attachment' AND t.space_id <> p.space_id
        FOR NO KEY UPDATE OF t NOWAIT FOR SHARE OF p NOWAIT FOR KEY SHARE OF s NOWAIT);
    UPDATE trash_items t SET space_id = p.space_id FROM attachments a, pages p
        WHERE t.id = ANY (strays) AND a.id = t.object_id AND p.id = a.page_id;
END $$;
