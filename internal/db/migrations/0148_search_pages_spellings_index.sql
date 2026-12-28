-- phase: expand
-- transaction: none
-- statement_timeout: 30m
-- A concurrent build waits for the transactions running when it starts, which can take longer than the
-- minute every migration gets.
-- SPDX-License-Identifier: Apache-2.0
-- The same as 0147, for the titles that a search reads first (spec 080, FX55).
CREATE INDEX CONCURRENTLY IF NOT EXISTS search_pages_other_words_idx ON search_pages USING gin (other_words) WHERE other_words IS NOT NULL;
