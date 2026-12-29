-- phase: expand
-- transaction: none
-- statement_timeout: 30m
-- A concurrent build waits for the transactions running when it starts, which can take longer than the
-- minute every migration gets.
-- SPDX-License-Identifier: Apache-2.0
-- People are found by the words of their name in every spelling (spec 080, FX55). The previous release
-- reads users_name_words_idx, which stays until a later contract migration drops it.
CREATE INDEX CONCURRENTLY IF NOT EXISTS users_name_other_words_idx ON users USING gin (search_vector(display_name));
