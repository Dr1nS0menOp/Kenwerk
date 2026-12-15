-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- When the failures of an endpoint in a row began (wave FX19). An endpoint is switched off only
-- when its failures span an hour or one delivery used all its attempts, so a short outage of a
-- receiver does not switch it off. A delivered call clears it. The column has no default, so no
-- table is rewritten. The previous release neither writes nor reads it, and keeps switching off
-- by the count alone while it runs. Like every migration since 0049 it may run twice.
ALTER TABLE webhook_endpoints ADD COLUMN IF NOT EXISTS failing_since timestamptz;
