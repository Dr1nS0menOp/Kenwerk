-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- Suggest mode where the editing service is not installed (spec 105, wave SG5): the text of a page
-- with the proposals people shared in it, one row per page, and what a private draft knows of it.
-- The row stays when nothing is shared any more, with an empty document, so the generation only
-- goes up and a draft can always tell that something changed since it started. updated_by has no
-- foreign key, as every authorship. The table is new and the three columns are nullable without a
-- default, so the previous release reads and writes drafts and proposals as before. Like every migration since
-- 0049, it may run twice.
CREATE TABLE IF NOT EXISTS page_proposal_texts (
    page_id      uuid PRIMARY KEY REFERENCES pages (id) ON DELETE CASCADE,
    base_version integer NOT NULL CHECK (base_version >= 0),
    generation   bigint NOT NULL CHECK (generation > 0),
    title        text NOT NULL DEFAULT '',
    document     jsonb,
    updated_by   uuid,
    updated_at   timestamptz NOT NULL DEFAULT now()
);
-- The generation of the shared proposals a draft started from, and what its writer decided about
-- them since. Both are private with the draft until it is shared or published.
ALTER TABLE drafts ADD COLUMN IF NOT EXISTS proposal_generation bigint;
ALTER TABLE drafts ADD COLUMN IF NOT EXISTS proposal_decisions jsonb;
-- The generation of the shared text in which a proposal got the words it has, so a decision about
-- earlier words is known as one. Null for a proposal that was never in a shared text.
ALTER TABLE page_proposals ADD COLUMN IF NOT EXISTS shared_generation bigint;
