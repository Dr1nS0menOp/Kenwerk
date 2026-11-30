-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- Suggest mode (spec 105, wave SG2): the index of the proposals in a page's working text, and
-- their record once decided (section 4.6). The text is the truth; this table follows it at every
-- store of the shared draft. People are named by id without a foreign key, as every authorship
-- is, so an anonymised person resolves to the neutral name and the row stays (section 11). The
-- table is new and the previous release reads none of it, so it keeps working beside this one.
-- Like every migration since 0049, it may run twice.
CREATE TABLE IF NOT EXISTS page_proposals (
    id                 uuid PRIMARY KEY,
    origin_instance_id uuid NOT NULL,
    page_id            uuid NOT NULL REFERENCES pages (id) ON DELETE CASCADE,
    space_id           uuid NOT NULL,
    author_id          uuid NOT NULL,
    created_at         timestamptz NOT NULL DEFAULT now(),
    -- For a proposal made through a credential: its kind, its id and whether it is an
    -- assistant's, as the audit log writes it. Empty for one made in the editor (D50).
    via                jsonb,
    kind               text NOT NULL
                       CHECK (kind IN ('insert', 'delete', 'replace', 'format', 'attrs', 'structure', 'move', 'title')),
    state              text NOT NULL DEFAULT 'open'
                       CHECK (state IN ('open', 'waiting', 'unplaced', 'accepted', 'rejected', 'withdrawn', 'closed', 'dropped')),
    before             text NOT NULL DEFAULT '' CHECK (char_length(before) <= 300),
    after              text NOT NULL DEFAULT '' CHECK (char_length(after) <= 300),
    -- For a proposal that waits or was not placed (SG7): the fragment, which passed the gate.
    payload            jsonb,
    note               text NOT NULL DEFAULT '' CHECK (char_length(note) <= 100),
    decision           text CHECK (decision IN ('accepted', 'rejected')),
    decided_by         uuid,
    decided_at         timestamptz,
    -- Up to five people who were editing when a proposal left the text without a decision.
    closed_by          uuid[] NOT NULL DEFAULT '{}' CHECK (cardinality(closed_by) <= 5),
    announced_at       timestamptz
);
CREATE INDEX IF NOT EXISTS page_proposals_page_open ON page_proposals (page_id)
    WHERE state IN ('open', 'waiting', 'unplaced');
CREATE INDEX IF NOT EXISTS page_proposals_author ON page_proposals (author_id, created_at);
CREATE INDEX IF NOT EXISTS page_proposals_unannounced ON page_proposals (created_at)
    WHERE announced_at IS NULL AND state = 'open';
-- Decided rows go after 90 days (D22); the task that removes them reads this index.
CREATE INDEX IF NOT EXISTS page_proposals_decided ON page_proposals (decided_at) WHERE decided_at IS NOT NULL;
