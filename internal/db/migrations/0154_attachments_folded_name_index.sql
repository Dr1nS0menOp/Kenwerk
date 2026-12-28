-- phase: expand
-- transaction: none
-- statement_timeout: 30m
-- A concurrent build reads every file name twice and waits for the transactions running when it starts,
-- which can take longer than the minute every migration gets.
-- SPDX-License-Identifier: Apache-2.0
-- Part of a file name and a typo in one are found whatever the accents (spec 080, FX55). The previous
-- release reads attachments_filename_trgm_idx, which stays until a later contract migration drops it.
CREATE INDEX CONCURRENTLY IF NOT EXISTS attachments_folded_name_trgm_idx ON attachments USING gin (search_fold(filename) gin_trgm_ops);
