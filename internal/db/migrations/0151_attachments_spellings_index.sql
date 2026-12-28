-- phase: expand
-- transaction: none
-- SPDX-License-Identifier: Apache-2.0
-- Files are found by the words of their name in every spelling (spec 080, FX55). The previous release
-- reads attachments_name_words_idx, which stays until a later contract migration drops it.
CREATE INDEX CONCURRENTLY IF NOT EXISTS attachments_name_other_words_idx ON attachments
    USING gin (search_vector(translate(filename, '-_.()[]', '       ')));
