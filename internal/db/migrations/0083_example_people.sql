-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- Example people (spec 104): invented people who write in the Welcome space, so it can show
-- replies, mentions, tasks for others and a history with several authors. They are users of
-- type example. The database itself refuses them every way in: every sign-in ends in a session
-- and every script in a token, so no code path, also one written later, can let one in. The
-- code refuses the same things earlier, with a message; these triggers are the floor.
-- The previous release reads users.type without checking its values, so it keeps working on
-- this schema, and lets no example person in either, because the refusals are here. Like
-- every migration since 0049, it may run twice.

ALTER TABLE users DROP CONSTRAINT IF EXISTS users_type_check;
ALTER TABLE users ADD CONSTRAINT users_type_check
    CHECK (type IN ('member', 'guest', 'service', 'example')) NOT VALID;
ALTER TABLE users VALIDATE CONSTRAINT users_type_check;

-- is_example_person is true for a user of type example. A primary-key read.
CREATE OR REPLACE FUNCTION is_example_person(person uuid) RETURNS boolean LANGUAGE sql STABLE AS $$
    SELECT EXISTS (SELECT 1 FROM users WHERE id = person AND type = 'example')
$$;

-- A credential, a session, a challenge, a device or a group for an example person is refused.
CREATE OR REPLACE FUNCTION example_person_refused() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.user_id IS NOT NULL AND is_example_person(NEW.user_id) THEN
        RAISE EXCEPTION 'an example person cannot sign in, hold a credential or join a group (spec 104)'
            USING ERRCODE = 'check_violation';
    END IF;
    RETURN NEW;
END $$;

DO $$
DECLARE
    guarded text;
BEGIN
    FOREACH guarded IN ARRAY ARRAY['sessions', 'api_tokens', 'local_credentials', 'webauthn_credentials',
        'totp_credentials', 'recovery_codes', 'user_identities', 'auth_challenges', 'known_devices', 'group_members',
        -- The connection of an assistant's app (migration 0082): its tokens act as the person.
        'assistant_grants']
    LOOP
        EXECUTE format('DROP TRIGGER IF EXISTS %I ON %I', guarded || '_no_example_person', guarded);
        EXECUTE format('CREATE TRIGGER %I BEFORE INSERT OR UPDATE OF user_id ON %I
            FOR EACH ROW EXECUTE FUNCTION example_person_refused()', guarded || '_no_example_person', guarded);
    END LOOP;
END $$;

-- An example person holds use_product across the instance and nothing more: never
-- administrator, whichever way a role or a grant is given. global_grants is what the roles add
-- up to (migration 0036), so every way of giving an instance permission passes here.
CREATE OR REPLACE FUNCTION example_person_global_refused() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.subject_type = 'user' AND NEW.permission <> 'use_product' AND is_example_person(NEW.subject_id) THEN
        RAISE EXCEPTION 'an example person holds no permission across the instance but use_product (spec 104)'
            USING ERRCODE = 'check_violation';
    END IF;
    RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS global_grants_no_example_person ON global_grants;
CREATE TRIGGER global_grants_no_example_person BEFORE INSERT OR UPDATE ON global_grants
    FOR EACH ROW EXECUTE FUNCTION example_person_global_refused();

-- Nobody becomes an example person, and an example person becomes nobody else.
CREATE OR REPLACE FUNCTION example_person_type_kept() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF (OLD.type = 'example') <> (NEW.type = 'example') THEN
        RAISE EXCEPTION 'the type example cannot be given or taken away (spec 104)'
            USING ERRCODE = 'check_violation';
    END IF;
    RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS users_example_type_kept ON users;
CREATE TRIGGER users_example_type_kept BEFORE UPDATE OF type ON users
    FOR EACH ROW EXECUTE FUNCTION example_person_type_kept();

-- Mail for an example person is not queued. Its address can never receive mail anyway
-- (example.invalid, RFC 6761); leaving the row out keeps the queue and its counts true. This is
-- a rule, not an error: the notification itself stays in the app.
CREATE OR REPLACE FUNCTION example_person_no_mail() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.user_id IS NOT NULL AND is_example_person(NEW.user_id) THEN
        RETURN NULL;
    END IF;
    RETURN NEW;
END $$;
DROP TRIGGER IF EXISTS mail_queue_no_example_person ON mail_queue;
CREATE TRIGGER mail_queue_no_example_person BEFORE INSERT ON mail_queue
    FOR EACH ROW EXECUTE FUNCTION example_person_no_mail();

-- People a user may see leave out example people, as permissions.EvaluatePerson does. The rest
-- of the rule is the one of migration 0010.
CREATE OR REPLACE FUNCTION perm_visible_people(u uuid) RETURNS TABLE (user_id uuid)
    LANGUAGE sql STABLE AS $$
    SELECT t.id
    FROM users t
    WHERE t.type NOT IN ('service', 'example')
      AND perm_has_global(u, 'use_product')
      AND (t.id = u
        OR perm_has_global(u, 'view_profiles')
        OR EXISTS (
            SELECT 1
            FROM space_grants a
            JOIN spaces s ON s.id = a.space_id AND s.status <> 'trashed'
            JOIN space_grants b ON b.space_id = a.space_id AND b.permission = 'space.view'
            WHERE a.permission = 'space.view'
              AND ((a.subject_type = 'user' AND a.subject_id = u)
                OR (a.subject_type = 'group' AND a.subject_id IN
                       (SELECT gm.group_id FROM group_members gm WHERE gm.user_id = u)))
              AND ((b.subject_type = 'user' AND b.subject_id = t.id)
                OR (b.subject_type = 'group' AND b.subject_id IN
                       (SELECT gm.group_id FROM group_members gm WHERE gm.user_id = t.id)))))
$$;

-- "Completely new" (spec 104): a database that has people or spaces when this runs is in use,
-- so it never gets the Welcome space by itself, whatever an earlier release decided. A new
-- installation runs this on an empty database, before its first account.
INSERT INTO settings (key, value)
SELECT 'example_space_offered', 'true'
WHERE EXISTS (SELECT 1 FROM users) OR EXISTS (SELECT 1 FROM spaces)
ON CONFLICT (key) DO NOTHING;
