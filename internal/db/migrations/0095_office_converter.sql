-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- Spec 115, wave OS1: the office service names its program (D6). Office files go to Collabora or
-- to the office helper, the office half of Kenwerk's helper image, and no longer to the PDF
-- helper (SEC-513). The address stays in collabora_url, which now holds the address of either;
-- the office helper's password is sealed like the PDF helper's. The previous release reads
-- neither column and reads a stored address as Collabora's, so both run together; only a stored
-- office helper fails its previews on a node of the previous release, until that node is
-- upgraded. Like every migration since 0049, it may run twice.

ALTER TABLE connections ADD COLUMN IF NOT EXISTS office_converter text NOT NULL DEFAULT 'collabora';
ALTER TABLE connections ADD COLUMN IF NOT EXISTS office_password_sealed bytea;
ALTER TABLE connections DROP CONSTRAINT IF EXISTS connections_office_converter_check;
-- NOT VALID: every row already there has the default, so there is nothing to read under the
-- lock; new and changed rows are checked from now on.
ALTER TABLE connections ADD CONSTRAINT connections_office_converter_check
    CHECK (office_converter IN ('collabora', 'libreoffice')) NOT VALID;
