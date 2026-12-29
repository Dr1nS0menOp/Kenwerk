-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- Spec 125, wave CI2b: the write of a space read from a site asks for a token again (D50). Such a
-- connection is marked, because it lives differently from the one a read is started with: it waits
-- at most an hour for the write to be started. The column has a default, so the previous release,
-- which never names it, keeps working. Like every migration since 0049, it may run twice.
ALTER TABLE import_connections ADD COLUMN IF NOT EXISTS for_write boolean NOT NULL DEFAULT false;
