-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- Spec 105, D122: a request to decide on proposals that waits for approval keeps a fingerprint of the
-- words it is about, so an approval does not reach words that came later. The column is new and
-- nullable: the previous release writes none, and a request without one is refused when it runs.
ALTER TABLE pending_actions ADD COLUMN IF NOT EXISTS words bytea CHECK (octet_length(words) <= 64);
