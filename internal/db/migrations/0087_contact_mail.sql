-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- Spec 107, wave HP1: a message for the administrators waits in the mail queue as a kind of its
-- own, sealed like account mail, with the administrator it goes to in user_id. The previous
-- release never writes this kind; a node of it that claims such a row finds no notifications in
-- it and drops it (spec 107, D13). Like every migration since 0049, it may run twice.

ALTER TABLE mail_queue DROP CONSTRAINT IF EXISTS mail_queue_kind_check;
ALTER TABLE mail_queue ADD CONSTRAINT mail_queue_kind_check
    CHECK (kind IN ('instant', 'digest', 'test', 'account', 'contact')) NOT VALID;
ALTER TABLE mail_queue VALIDATE CONSTRAINT mail_queue_kind_check;
