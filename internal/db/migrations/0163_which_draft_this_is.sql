-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- Wave TT1: which text of a private draft this is, so an editor that was left open elsewhere cannot
-- write its older text over a newer one unasked. The moment of a save cannot tell: two saves can carry
-- the same one. The column is nullable without a default, so no row is rewritten, and a draft from
-- before has none until its next save. The trigger gives the text a new value also when a node of the
-- previous release writes it, which does not name the column. Like every migration since 0049, it may
-- run twice.
ALTER TABLE drafts ADD COLUMN IF NOT EXISTS revision uuid;

CREATE OR REPLACE FUNCTION drafts_revision() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'INSERT' THEN
        NEW.revision := COALESCE(NEW.revision, gen_random_uuid());
    ELSIF NEW.revision IS NOT DISTINCT FROM OLD.revision
        AND (NEW.title, NEW.document) IS DISTINCT FROM (OLD.title, OLD.document) THEN
        NEW.revision := gen_random_uuid();
    END IF;
    RETURN NEW;
END $$;

CREATE OR REPLACE TRIGGER drafts_revision BEFORE INSERT OR UPDATE ON drafts
    FOR EACH ROW EXECUTE FUNCTION drafts_revision();
