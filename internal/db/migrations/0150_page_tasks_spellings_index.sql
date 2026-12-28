-- phase: expand
-- transaction: none
-- statement_timeout: 30m
-- A concurrent build reads every task twice and waits for the transactions running when it starts, which
-- can take longer than the minute every migration gets.
-- SPDX-License-Identifier: Apache-2.0
-- Tasks are found by their words in every spelling (spec 080, FX55). The previous release reads
-- page_tasks_words_idx, which stays until a later contract migration drops it.
CREATE INDEX CONCURRENTLY IF NOT EXISTS page_tasks_other_words_idx ON page_tasks USING gin (search_vector(text));
