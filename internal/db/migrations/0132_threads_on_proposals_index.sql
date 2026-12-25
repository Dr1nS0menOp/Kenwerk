-- phase: expand
-- transaction: none
-- SPDX-License-Identifier: Apache-2.0
-- Spec 105, wave SG4: the threads of a proposal are found when it ends, and counted in the list.
CREATE INDEX CONCURRENTLY IF NOT EXISTS comments_proposal ON comments (proposal_id) WHERE proposal_id IS NOT NULL;
