-- phase: expand
-- transaction: none
-- SPDX-License-Identifier: Apache-2.0
-- Spec 128, wave WB2: a board holds each picture that the virus scanner reads once (D91).
CREATE UNIQUE INDEX CONCURRENTLY IF NOT EXISTS attachments_hidden_key ON attachments (page_id, filename) WHERE status = 'hidden';
