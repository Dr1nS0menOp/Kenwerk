-- phase: expand
-- transaction: none
-- statement_timeout: 30m
-- A concurrent build reads every title twice and waits for the transactions running when it starts, which
-- can take longer than the minute every migration gets.
-- SPDX-License-Identifier: Apache-2.0
-- Part of a title and a typo in one are found whatever the accents (spec 080, FX55). The previous
-- release reads search_pages_title_trgm_idx, which stays until a later contract migration drops it.
CREATE INDEX CONCURRENTLY IF NOT EXISTS search_pages_folded_title_trgm_idx ON search_pages USING gin (search_fold(title) gin_trgm_ops);
