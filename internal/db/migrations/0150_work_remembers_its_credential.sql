-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- Spec 096, wave FX57: work that runs after the request keeps the app or token that asked for it, as the audit
-- log writes it, so its entries say so too. NULL is work asked for in the browser, or queued before this version.
-- During an upgrade a node of the version before may plan a publish anew without touching via: that one entry can
-- then name the credential of the plan it replaced. Like every migration since 0049, it may run twice.

ALTER TABLE jobs ADD COLUMN IF NOT EXISTS via jsonb;
ALTER TABLE scheduled_publications ADD COLUMN IF NOT EXISTS via jsonb;
