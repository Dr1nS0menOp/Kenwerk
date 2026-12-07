-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- Spec 117, wave IP1: a session keeps how it opened (password, passkey, oidc, ...) and, for a
-- login through the identity provider, the provider's session id (`sid`). Turning on "sign in
-- only through the identity provider" ends the sessions of provider accounts that opened
-- another way, and a back-channel logout of the provider finds its session by `sid`. Both
-- columns may be empty: the previous release writes sessions without them, and a session
-- whose way is unknown counts as not opened through the provider. Like every migration since
-- 0049, it may run twice. No index on provider_sid: a logout by sid reads the sessions table,
-- which holds the open sessions only and is purged, at most 300 times a minute per instance,
-- and an index would need a migration of its own to be built without blocking writes.
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS method text;
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS provider_sid text;
