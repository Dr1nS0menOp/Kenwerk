-- phase: expand
-- transaction: none
-- statement_timeout: 30m
-- A concurrent build reads every comment twice and waits for the transactions running when it starts,
-- which can take longer than the minute every migration gets.
-- SPDX-License-Identifier: Apache-2.0
-- Comments are found by their words in every spelling (spec 080, FX55). The previous release reads
-- comments_words_idx, which stays until a later contract migration drops it.
CREATE INDEX CONCURRENTLY IF NOT EXISTS comments_other_words_idx ON comments USING gin (search_vector(search_comment_text(body)));
