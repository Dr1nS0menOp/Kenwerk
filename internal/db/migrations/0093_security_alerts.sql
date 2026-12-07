-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- Spec 113, wave HS1: what needs a person reaches the administrators. An alert waits in the mail
-- queue as a kind of its own, sealed, with the administrator it goes to in user_id. The previous
-- release never writes this kind; a node of it that claims such a row finds no notifications in
-- it and drops it (spec 113, D10). Like every migration since 0049, it may run twice.

ALTER TABLE mail_queue DROP CONSTRAINT IF EXISTS mail_queue_kind_check;
ALTER TABLE mail_queue ADD CONSTRAINT mail_queue_kind_check
    CHECK (kind IN ('instant', 'digest', 'test', 'account', 'contact', 'alert')) NOT VALID;
ALTER TABLE mail_queue VALIDATE CONSTRAINT mail_queue_kind_check;

-- One row per kind of alert: where its rule stands, whether an alert waits for the cap of an hour,
-- and when it was last told, by mail or, without mail, only in the audit log (D4, D5).
CREATE TABLE IF NOT EXISTS alert_state (
    kind          text PRIMARY KEY,
    seen_seq      bigint NOT NULL DEFAULT 0,
    waiting       boolean NOT NULL DEFAULT false,
    waiting_count integer NOT NULL DEFAULT 0,
    told_at       timestamptz
);

-- The accounts the rule last saw holding administrator (D7). An account that goes takes its row.
CREATE TABLE IF NOT EXISTS alert_administrators (
    user_id  uuid PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    seen_at  timestamptz NOT NULL DEFAULT now()
);
