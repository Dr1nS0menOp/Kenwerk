-- phase: expand
-- transaction: none
-- SPDX-License-Identifier: Apache-2.0
-- Spec 127: the nightly thinning looks for old automatic versions only.
CREATE INDEX CONCURRENTLY IF NOT EXISTS page_versions_automatic_idx ON page_versions (page_id, number)
    WHERE automatic;
