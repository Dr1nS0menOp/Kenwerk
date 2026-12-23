-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- Spec 128: the rows there are are read against the wider list of kinds of 0125, under a lock
-- that lets reads and writes go on.
ALTER TABLE pages VALIDATE CONSTRAINT pages_kind_check;
