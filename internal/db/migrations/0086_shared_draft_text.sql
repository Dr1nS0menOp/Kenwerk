-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- Spec 106, wave DV2: a scheduled publish of a page that people edit together publishes the shared
-- draft of that moment (D8), so the API keeps the text the service already sends with every store,
-- and the version the shared draft noted (D7). Both stay empty for a shared draft stored before
-- this release until its next store, and such a draft is never published by a schedule (D9). The
-- previous release does not name these columns, so it keeps working. Like every migration since
-- 0049, it may run twice.

ALTER TABLE collab_documents ADD COLUMN IF NOT EXISTS document jsonb;
ALTER TABLE collab_documents ADD COLUMN IF NOT EXISTS base_version integer;
