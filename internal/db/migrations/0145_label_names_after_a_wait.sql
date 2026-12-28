-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- Wave FX42: a label that is added or removed while another change of the page writes its search entry waits
-- for that change. An UPDATE reads the names as they were when it began, so the entry is locked in a statement
-- of its own first. The previous release needs nothing for it. Like every migration since 0049, it may run twice.

CREATE OR REPLACE FUNCTION search_labels_sync() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    page uuid := COALESCE(NEW.page_id, OLD.page_id);
BEGIN
    PERFORM 1 FROM search_documents WHERE page_id = page FOR NO KEY UPDATE;
    UPDATE search_documents SET attachment_names = search_names(page) WHERE page_id = page;
    RETURN NULL;
END $$;
