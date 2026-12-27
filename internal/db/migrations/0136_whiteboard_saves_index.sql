-- phase: expand
-- transaction: none
-- SPDX-License-Identifier: Apache-2.0
-- Spec 128, wave WB2: the sweep looks only for boards with something no version holds (D86).
CREATE INDEX CONCURRENTLY IF NOT EXISTS whiteboard_working_unsaved ON whiteboard_working (session_started_at) WHERE changed;
