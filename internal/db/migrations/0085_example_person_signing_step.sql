-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- Spec 104, wave EX2: a signing step holds a token, so it is a credential, and it has no trigger
-- that keeps example people out (migration 0083). It could only exist for a person with a session,
-- which an example person never has, but the floor of migration 0083 is that no table holding a
-- credential or a way in depends on another one for that. The test
-- TestEveryTablePointingAtAPersonIsGuardedOrExplained found it. The previous release never makes
-- a signing step for an example person, so it keeps working. Like every migration since 0049, it
-- may run twice.

DROP TRIGGER IF EXISTS signing_confirmations_no_example_person ON signing_confirmations;
CREATE TRIGGER signing_confirmations_no_example_person BEFORE INSERT OR UPDATE OF user_id ON signing_confirmations
    FOR EACH ROW EXECUTE FUNCTION example_person_refused();
