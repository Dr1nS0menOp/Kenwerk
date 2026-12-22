-- phase: expand
-- transaction: none
-- SPDX-License-Identifier: Apache-2.0
-- The pages whose review date is still to be told about (spec 127, wave AT2), which the task
-- asks every hour. Built without blocking writes to pages.
CREATE INDEX CONCURRENTLY IF NOT EXISTS pages_review_due ON pages (review_on, id)
    WHERE review_on IS NOT NULL AND review_reminded_on IS DISTINCT FROM review_on
      AND status = 'published' AND archived_at IS NULL;
