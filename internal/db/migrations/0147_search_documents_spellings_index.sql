-- phase: expand
-- transaction: none
-- statement_timeout: 30m
-- A concurrent build waits for the transactions running when it starts, which can take longer than the
-- minute every migration gets.
-- SPDX-License-Identifier: Apache-2.0
-- Search finds a word in another spelling (spec 080, FX55). Only pages that have one are in this index,
-- so an installation without accents pays nothing for it.
CREATE INDEX CONCURRENTLY IF NOT EXISTS search_documents_other_words_idx ON search_documents USING gin (other_words) WHERE other_words IS NOT NULL;
