-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- Spec 121, wave AU10: the signing secret of the calls a rule sends (PLT-182). One row per rule,
-- made when the rule first calls out or its holder asks for a new secret. Both secrets are sealed
-- by the keyring under a purpose that names the rule, so a value moved to another rule does not
-- open. old_secret keeps signing beside the new one until old_until, a day after a replacement, so
-- a receiver can change over; it is forgotten after that. The previous release has no such table
-- and sends its calls unsigned: during a rolling upgrade a call made by an old node carries no
-- signature, and a receiver that insists on one retries after the upgrade (spec 121, "Old and new
-- nodes side by side"). Like every migration since 0049, it may run twice.
CREATE TABLE IF NOT EXISTS automation_secrets (
    rule_id     uuid        PRIMARY KEY REFERENCES automation_rules (id) ON DELETE CASCADE,
    secret      bytea       NOT NULL,
    old_secret  bytea,
    old_until   timestamptz,
    created_at  timestamptz NOT NULL DEFAULT now(),
    replaced_at timestamptz
);
