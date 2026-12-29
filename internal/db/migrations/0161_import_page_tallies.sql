-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- phase: expand

-- What a page written from a site added to the report of its import, so a run that went on counts it
-- without fetching it again (spec 125).
ALTER TABLE import_items ADD COLUMN IF NOT EXISTS tally jsonb;
