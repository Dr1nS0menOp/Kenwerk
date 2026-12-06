-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- Spec 114, wave LV1: when an account was disabled, for the reminder of accounts disabled long
-- ago (SEC-913). updated_at moves with every change, so it cannot say this. A trigger keeps the
-- date: set when the status becomes disabled, cleared when the account is active again, kept
-- while it stays disabled (anonymising sets the status again). Every way of disabling, also the
-- previous release while both run, fills it without a change of its own. Accounts disabled
-- before this migration get their updated_at, which is at least as late as the disabling: the
-- reminder can come late, never early. Like every migration since 0049, it may run twice.
ALTER TABLE users ADD COLUMN IF NOT EXISTS disabled_at timestamptz;

UPDATE users SET disabled_at = updated_at WHERE status = 'disabled' AND disabled_at IS NULL;

CREATE OR REPLACE FUNCTION users_disabled_at() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.status <> 'disabled' THEN
        NEW.disabled_at := NULL;
    ELSIF TG_OP = 'INSERT' OR OLD.status <> 'disabled' THEN
        NEW.disabled_at := now();
    END IF;
    RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS users_disabled_at ON users;
CREATE TRIGGER users_disabled_at BEFORE INSERT OR UPDATE OF status ON users
    FOR EACH ROW EXECUTE FUNCTION users_disabled_at();
