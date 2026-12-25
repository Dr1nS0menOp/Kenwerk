-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- Suggest mode (spec 105, wave SG4): threads on a proposal, and what its author was told of its
-- outcome. The first comment of such a thread names its proposal. It has no foreign key: a decided
-- proposal goes after 90 days and the thread stays. The columns are nullable without a default, so
-- the previous release reads and writes comments and proposals as before. The constraint keeps a
-- thread on a proposal for people who may edit the page, whatever release writes it. It is NOT
-- VALID, so the table is not read under its lock: no row there names a proposal yet. Like every
-- migration since 0049, it may run twice.
ALTER TABLE comments ADD COLUMN IF NOT EXISTS proposal_id uuid;
ALTER TABLE comments DROP CONSTRAINT IF EXISTS comments_on_proposals_for_editors;
ALTER TABLE comments ADD CONSTRAINT comments_on_proposals_for_editors
    CHECK (proposal_id IS NULL OR editors_only) NOT VALID;

-- When the author was told what became of a proposal (D96).
ALTER TABLE page_proposals ADD COLUMN IF NOT EXISTS outcome_told_at timestamptz;