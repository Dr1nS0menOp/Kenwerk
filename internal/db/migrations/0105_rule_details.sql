-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- Spec 121, wave AU11: the details of a rule. The number is a placeholder above the newest on main
-- and is given again when the wave lands.
--   description    what the rule is for, at most 1,000 characters (PLT-079).
--   labels         the rule's own labels, a list apart from the labels of pages (PLT-084).
--   who_may_change 'owner' (the default): only the holder changes the rule; 'managers': everyone who
--                  may manage automation where the rule lives may change it, and a change by someone
--                  other than the holder switches the rule off (PLT-082, spec 121 D24).
--   failure_notice how the owner hears of failures: 'first' (the default), 'every' or 'never' (PLT-080).
--   from_template  the key of the template the rule was made from, or '' (PLT-088).
--   skip_told_at   when the owner was last told that a step was skipped for a value on every run of
--                  a day (D66); the daily task tells at most once a day.
--   changed_by_other_at  when someone other than the holder last changed the rule (PLT-082). While it
--                  is set, switching the rule on needs a confirmation of all its steps by its holder,
--                  and the switch-on clears it (spec 121, D125).
-- Every column has a default and the checks are NOT VALID, so the rows already there need no
-- rewrite. The previous release inserts and updates rules without naming these columns: its rules
-- keep their defaults, it enforces "only the holder changes a rule" whatever who_may_change says,
-- it takes a rule over without a reason, it ignores the failure notice choice, and it neither asks
-- for nor clears the mark of a change by someone else; the window ends with the upgrade (spec 121,
-- "Old and new nodes side by side"). Like every migration since 0049, it may run twice.
ALTER TABLE automation_rules ADD COLUMN IF NOT EXISTS description text NOT NULL DEFAULT '';
ALTER TABLE automation_rules ADD COLUMN IF NOT EXISTS labels text[] NOT NULL DEFAULT '{}';
ALTER TABLE automation_rules ADD COLUMN IF NOT EXISTS who_may_change text NOT NULL DEFAULT 'owner';
ALTER TABLE automation_rules ADD COLUMN IF NOT EXISTS failure_notice text NOT NULL DEFAULT 'first';
ALTER TABLE automation_rules ADD COLUMN IF NOT EXISTS from_template text NOT NULL DEFAULT '';
ALTER TABLE automation_rules ADD COLUMN IF NOT EXISTS skip_told_at timestamptz;
ALTER TABLE automation_rules ADD COLUMN IF NOT EXISTS changed_by_other_at timestamptz;
ALTER TABLE automation_rules DROP CONSTRAINT IF EXISTS automation_rules_who_may_change_check;
ALTER TABLE automation_rules ADD CONSTRAINT automation_rules_who_may_change_check
    CHECK (who_may_change IN ('owner', 'managers')) NOT VALID;
ALTER TABLE automation_rules DROP CONSTRAINT IF EXISTS automation_rules_failure_notice_check;
ALTER TABLE automation_rules ADD CONSTRAINT automation_rules_failure_notice_check
    CHECK (failure_notice IN ('first', 'every', 'never')) NOT VALID;
