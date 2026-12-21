-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- Spec 127, wave AT1, D28: the experimental parts automation and rule_cards start on for a NEW
-- installation, so the gallery of templates is seen. Migration 0054 wrote the key with an empty list
-- on every installation, so a new installation cannot be told from one whose administrator turned
-- every part off by that key alone. What tells them apart is that nobody has an account yet: this
-- migration runs on an empty database, before the first person is made. An installation that has a
-- person keeps what it has, and so does one that runs this migration again (a restore of an older
-- backup): the list is only changed while it is exactly the empty list that 0054 wrote and no
-- account exists. The release before neither reads nor depends on it.
UPDATE settings
SET value = jsonb_build_object('on', jsonb_build_array('automation', 'rule_cards')), updated_at = now()
WHERE key = 'experimental'
  AND value = jsonb_build_object('on', '[]'::jsonb)
  AND NOT EXISTS (SELECT 1 FROM users);
