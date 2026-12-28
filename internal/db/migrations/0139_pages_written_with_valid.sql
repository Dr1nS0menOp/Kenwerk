-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- Spec 127, wave CR4: validates the length of pages.written_with, which the one before added as NOT VALID. This
-- reads every page, but in a transaction of its own and under a lock that lets people read and write.
-- Like every migration since 0049, it may run twice.

ALTER TABLE pages VALIDATE CONSTRAINT pages_written_with_check;
