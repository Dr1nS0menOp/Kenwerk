-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- Suggest mode (spec 105): a closed proposal names up to a hundred people who were editing. The
-- previous release writes at most five, which the wider constraint allows, and reads any number.
-- NOT VALID, so the table is not read under its lock: every row there already holds the narrower one.
ALTER TABLE page_proposals DROP CONSTRAINT IF EXISTS page_proposals_closed_by_check;
ALTER TABLE page_proposals DROP CONSTRAINT IF EXISTS page_proposals_closed_by_people;
ALTER TABLE page_proposals ADD CONSTRAINT page_proposals_closed_by_people
    CHECK (cardinality(closed_by) <= 100) NOT VALID;
