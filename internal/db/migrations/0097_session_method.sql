-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- Spec 117, wave IP1: a session keeps how it opened (password, passkey, oidc, ...) and, for a
-- login through the identity provider, the provider's session id (`sid`). Turning on "sign in
-- only through the identity provider" ends the sessions of provider accounts that opened
-- another way, and a back-channel logout of the provider finds its session by `sid`. Both
-- columns may be empty: the previous release writes sessions without them, and a session
-- whose way is unknown counts as not opened through the provider. Like every migration since
-- 0049, it may run twice.
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS method text;
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS provider_sid text;
CREATE INDEX IF NOT EXISTS sessions_provider_sid_idx ON sessions (provider_sid) WHERE provider_sid IS NOT NULL;
