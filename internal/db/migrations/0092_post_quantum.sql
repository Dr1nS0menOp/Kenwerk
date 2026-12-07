-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- Spec 112. Signatures move to SLH-DSA-SHAKE-256s and stored files to a cascade of two
-- ciphers. This only adds and widens: the previous release writes every row it wrote before,
-- and an "algorithm" of ed25519 by default is true of each of them. The new release signs and
-- writes new formats only once no live node knows fewer migrations than this one (D8).
--
-- Everything here may run again, as 0049 explains.

-- The algorithm of every key, checkpoint and anchor. The previous release does not name it,
-- and everything it writes is Ed25519.
ALTER TABLE audit_signing_keys ADD COLUMN IF NOT EXISTS algorithm text NOT NULL DEFAULT 'ed25519';
ALTER TABLE audit_checkpoints ADD COLUMN IF NOT EXISTS algorithm text NOT NULL DEFAULT 'ed25519';
ALTER TABLE audit_anchors ADD COLUMN IF NOT EXISTS algorithm text NOT NULL DEFAULT 'ed25519';

-- The lengths of 0055 hold for Ed25519 only. Each algorithm now has its own sizes. The checks are
-- added NOT VALID, so no table is read under its lock, and validated after, under a lighter one.
ALTER TABLE audit_signing_keys DROP CONSTRAINT IF EXISTS audit_signing_keys_public_key_check;
ALTER TABLE audit_signing_keys DROP CONSTRAINT IF EXISTS audit_signing_keys_endorsement_check;
ALTER TABLE audit_signing_keys DROP CONSTRAINT IF EXISTS audit_signing_keys_shape;
ALTER TABLE audit_signing_keys ADD CONSTRAINT audit_signing_keys_shape CHECK (
    (algorithm = 'ed25519' AND length(public_key) = 32 AND length(endorsement) = 64)
    OR (algorithm = 'slh-dsa-shake-256s' AND length(public_key) = 64 AND length(endorsement) = 29792)) NOT VALID;
ALTER TABLE audit_signing_keys VALIDATE CONSTRAINT audit_signing_keys_shape;
ALTER TABLE audit_checkpoints DROP CONSTRAINT IF EXISTS audit_checkpoints_algorithm;
ALTER TABLE audit_checkpoints ADD CONSTRAINT audit_checkpoints_algorithm
    CHECK (algorithm IN ('ed25519', 'slh-dsa-shake-256s')) NOT VALID;
ALTER TABLE audit_checkpoints VALIDATE CONSTRAINT audit_checkpoints_algorithm;
ALTER TABLE audit_anchors DROP CONSTRAINT IF EXISTS audit_anchors_algorithm;
ALTER TABLE audit_anchors ADD CONSTRAINT audit_anchors_algorithm
    CHECK (algorithm IN ('ed25519', 'slh-dsa-shake-256s')) NOT VALID;
ALTER TABLE audit_anchors VALIDATE CONSTRAINT audit_anchors_algorithm;

-- The switch (D6): from from_seq on, the SLH-DSA installation key signs, or a key it endorsed.
-- The old Ed25519 installation key vouches for the new one (endorsement), and the new key
-- signs the position, both keys and the newest anchor at that moment (acceptance). One row,
-- for ever.
CREATE TABLE IF NOT EXISTS audit_key_switch (
    only_row          boolean PRIMARY KEY DEFAULT true CHECK (only_row),
    from_seq          bigint NOT NULL CHECK (from_seq > 0),
    algorithm         text NOT NULL CHECK (algorithm = 'slh-dsa-shake-256s'),
    public_key        bytea NOT NULL CHECK (length(public_key) = 64),
    legacy_public_key bytea NOT NULL CHECK (length(legacy_public_key) = 32),
    endorsement       bytea NOT NULL CHECK (length(endorsement) = 64),
    acceptance        bytea NOT NULL CHECK (length(acceptance) = 29792),
    anchor_seq        bigint NOT NULL DEFAULT 0 CHECK (anchor_seq >= 0),
    created_at        timestamptz NOT NULL DEFAULT now()
);

-- The row is never changed or removed. The application role may add it only where no backup
-- service ever signed: otherwise the server could take checkpoint signing over from the backup
-- service, which spec 070 rules out (D9). Triggers run as the role that writes, and the
-- application role owns nothing, so it can neither drop nor disable them.
CREATE OR REPLACE FUNCTION audit_key_switch_guard() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP <> 'INSERT' THEN
        RAISE EXCEPTION 'audit: the switch of the signing key is never changed or removed'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
    IF current_user <> (SELECT pg_get_userbyid(c.relowner)::text FROM pg_class c
            WHERE c.oid = 'audit_key_switch'::regclass)
        AND EXISTS (SELECT 1 FROM audit_signing_keys) THEN
        RAISE EXCEPTION 'audit: the backup service signs the checkpoints, so it makes the switch'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
    RETURN NEW;
END
$$;
DROP TRIGGER IF EXISTS audit_key_switch_guard ON audit_key_switch;
CREATE TRIGGER audit_key_switch_guard BEFORE INSERT OR UPDATE OR DELETE ON audit_key_switch
    FOR EACH ROW EXECUTE FUNCTION audit_key_switch_guard();
DROP TRIGGER IF EXISTS audit_key_switch_no_truncate ON audit_key_switch;
CREATE TRIGGER audit_key_switch_no_truncate BEFORE TRUNCATE ON audit_key_switch
    FOR EACH STATEMENT EXECUTE FUNCTION audit_key_switch_guard();

-- The trigger of 0055 now also knows the switch as a key in force, so a node of the previous
-- release that signs with Ed25519 after the switch is refused, as it is after a key change.
CREATE OR REPLACE FUNCTION audit_checkpoint_key_in_force() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    in_force bytea;
BEGIN
    SELECT k.public_key INTO in_force FROM (
        SELECT from_seq, public_key FROM audit_signing_keys WHERE from_seq <= NEW.seq
        UNION ALL
        SELECT from_seq, public_key FROM audit_key_switch WHERE from_seq <= NEW.seq) k
        ORDER BY k.from_seq DESC LIMIT 1;
    IF in_force IS NOT NULL AND in_force <> NEW.public_key THEN
        RAISE EXCEPTION 'audit: the checkpoint at seq % is signed with a key that is no longer in force', NEW.seq
            USING ERRCODE = 'check_violation';
    END IF;
    RETURN NEW;
END
$$;

-- The move of stored files into the cascade (D15): where the task stopped, how far the current
-- pass got, how many files it moved, and when a whole pass found nothing left to move.
ALTER TABLE storage_state ADD COLUMN IF NOT EXISTS cascade_cursor text NOT NULL DEFAULT '';
ALTER TABLE storage_state ADD COLUMN IF NOT EXISTS cascade_seen bigint NOT NULL DEFAULT 0;
ALTER TABLE storage_state ADD COLUMN IF NOT EXISTS cascade_total bigint NOT NULL DEFAULT 0;
ALTER TABLE storage_state ADD COLUMN IF NOT EXISTS cascade_moved bigint NOT NULL DEFAULT 0;
ALTER TABLE storage_state ADD COLUMN IF NOT EXISTS cascade_all_at timestamptz;

-- The move of other secrets into both layers (D16): how many it moved, and after the last pass
-- that looked at every secret, when that was and how many it left because they do not open.
ALTER TABLE storage_state ADD COLUMN IF NOT EXISTS secrets_moved bigint NOT NULL DEFAULT 0;
ALTER TABLE storage_state ADD COLUMN IF NOT EXISTS secrets_left bigint NOT NULL DEFAULT 0;
ALTER TABLE storage_state ADD COLUMN IF NOT EXISTS secrets_checked_at timestamptz;

-- What each outgoing TLS connection negotiated, per kind of destination and host (D19). A host
-- is a server's name, never a person.
CREATE TABLE IF NOT EXISTS tls_observations (
    kind         text NOT NULL CHECK (kind IN ('smtp', 'https', 'postgres')),
    host         text NOT NULL CHECK (length(host) BETWEEN 1 AND 253),
    version      text NOT NULL CHECK (length(version) <= 32),
    key_exchange text NOT NULL CHECK (length(key_exchange) <= 64),
    cipher_suite text NOT NULL CHECK (length(cipher_suite) <= 64),
    observed_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (kind, host)
);
