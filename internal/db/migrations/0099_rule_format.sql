-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- Spec 121, wave AU4 (D32): the oldest format that holds a rule's definition. A rule with a
-- For each step is of format 2; every other rule stays format 1, the default, so the rows already
-- there need no rewrite. The service works the format out from the definition on every save and
-- never takes it from a client. A previous release does not know the column and leaves it alone
-- when it saves a rule; it never runs a rule of format 2, because it judges the unknown step a
-- problem. The column lets an administrator see, before going back to an older release, which
-- rules that release could not run.
-- Like every migration since 0049 it may run twice.
ALTER TABLE automation_rules ADD COLUMN IF NOT EXISTS format smallint NOT NULL DEFAULT 1;
ALTER TABLE automation_rules DROP CONSTRAINT IF EXISTS automation_rules_format_check;
ALTER TABLE automation_rules ADD CONSTRAINT automation_rules_format_check CHECK (format >= 1) NOT VALID;
