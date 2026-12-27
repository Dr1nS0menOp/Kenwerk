-- phase: expand
-- transaction: none
-- SPDX-License-Identifier: Apache-2.0
-- Spec 128, wave WB2: a board holds each picture that the virus scanner reads once (D91), and the
-- sweep looks only for boards with something no version holds (D86).
CREATE UNIQUE INDEX CONCURRENTLY IF NOT EXISTS attachments_hidden_key ON attachments (page_id, filename) WHERE status = 'hidden';
CREATE INDEX CONCURRENTLY IF NOT EXISTS whiteboard_working_unsaved ON whiteboard_working (session_started_at) WHERE changed;
