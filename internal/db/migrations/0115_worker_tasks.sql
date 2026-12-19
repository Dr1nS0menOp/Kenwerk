-- phase: expand
-- SPDX-License-Identifier: Apache-2.0
-- Spec 118, wave CS2b: the requests the console makes of the worker (spec 075, CSL-405). The
-- table lives in the schema ops, so a backup holds it without rows and a restore never brings a
-- request back (spec 059). The application role may add a request, enter the code of one that
-- waits for it, and cancel one that has not begun to run; everything else is the worker's, as the
-- owner of the tables. The trigger holds that rule itself, because GrantApp of a release before
-- this one grants every table of ops to the application role again when it starts (D28). The
-- table is new and no release before reads it, so both run side by side. Like every migration
-- since 0049, it may run twice.
CREATE TABLE IF NOT EXISTS ops.tasks (
    id             uuid PRIMARY KEY,
    kind           text NOT NULL CHECK (kind ~ '^[a-z][a-z0-9_]{0,39}$'),
    params         jsonb NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(params) = 'object' AND pg_column_size(params) <= 4096),
    -- What the server judged when it took the request; the worker judges again from its own table.
    tier           smallint NOT NULL CHECK (tier BETWEEN 1 AND 3),
    state          text NOT NULL CHECK (state IN ('requested', 'awaiting_code', 'confirmed', 'running', 'done',
                                                  'failed', 'refused', 'cancelled')),
    -- Null when the request was made with the command inside the worker (CSL-434).
    requested_by   uuid,
    -- The clock, not the start of the transaction: requests added one after another keep their order.
    requested_at   timestamptz NOT NULL DEFAULT clock_timestamp(),
    -- A delay, such as lowered audit retention (CSL-535).
    not_before     timestamptz,
    code_entered   text CHECK (code_entered IS NULL OR length(code_entered) <= 40),
    -- When the code was entered, written by the table (ops.tasks_stamp_code) and never by a caller,
    -- so a code entered in time stays good however late the worker reads it.
    code_entered_at timestamptz,
    wrong_codes    smallint NOT NULL DEFAULT 0 CHECK (wrong_codes BETWEEN 0 AND 3),
    code_shown_at  timestamptz,
    -- A MAC over id, kind and params, made by the worker once the code was right (CSL-431).
    seal           bytea CHECK (seal IS NULL OR length(seal) = 32),
    claimed_by     uuid,
    claimed_at     timestamptz,
    step           text NOT NULL DEFAULT '' CHECK (length(step) <= 300),
    progress       jsonb CHECK (progress IS NULL OR (jsonb_typeof(progress) = 'object' AND pg_column_size(progress) <= 2048)),
    result         jsonb CHECK (result IS NULL OR (jsonb_typeof(result) = 'object' AND pg_column_size(result) <= 4096)),
    finished_at    timestamptz,
    CHECK ((state IN ('done', 'failed', 'refused', 'cancelled')) = (finished_at IS NOT NULL))
);

-- One open task per kind, also when two administrators ask at the same moment (CSL-406).
CREATE UNIQUE INDEX IF NOT EXISTS ops_tasks_one_open ON ops.tasks (kind)
    WHERE state IN ('requested', 'awaiting_code', 'confirmed', 'running');
-- The list of the console and the cleaner.
CREATE INDEX IF NOT EXISTS ops_tasks_requested ON ops.tasks (requested_at DESC);
CREATE INDEX IF NOT EXISTS ops_tasks_finished ON ops.tasks (finished_at) WHERE finished_at IS NOT NULL;

-- The last mail about a failed task of each kind, so the mails of a kind that keeps failing are
-- folded and the table of tasks needs no column for it (D30).
CREATE TABLE IF NOT EXISTS ops.task_mails (
    kind     text PRIMARY KEY CHECK (kind ~ '^[a-z][a-z0-9_]{0,39}$'),
    sent_at  timestamptz NOT NULL DEFAULT now(),
    -- Failures that ended before this moment are mailed or folded into a mail.
    through  timestamptz NOT NULL DEFAULT now()
);

-- Who may change what. The owner of the table is the worker and may do everything. Anyone else,
-- the application role, may add a request in state requested that names who asked and has no
-- delay of its own (a delay is the worker's to set), set the code that was entered while
-- a code waits, and move a request that has not begun to run to cancelled. Every other column
-- stays as it was, so a column added later is the worker's until this function says otherwise.
CREATE OR REPLACE FUNCTION ops.tasks_guard() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    owner_name text;
BEGIN
    SELECT pg_get_userbyid(c.relowner)::text INTO owner_name FROM pg_class c WHERE c.oid = 'ops.tasks'::regclass;
    IF current_user = owner_name THEN
        IF TG_OP = 'DELETE' THEN
            RETURN OLD;
        END IF;
        -- Where one role is both the owner and the application (a single role install), the
        -- application's cancel comes through here, and the end of the task is still written.
        IF TG_OP = 'UPDATE' AND NEW.state = 'cancelled' AND NEW.finished_at IS NULL THEN
            NEW.finished_at := now();
        END IF;
        RETURN NEW;
    END IF;
    IF TG_OP = 'INSERT' THEN
        IF NEW.state <> 'requested' OR NEW.claimed_by IS NOT NULL OR NEW.claimed_at IS NOT NULL
            OR NEW.seal IS NOT NULL OR NEW.code_entered IS NOT NULL OR NEW.code_shown_at IS NOT NULL
            OR NEW.wrong_codes <> 0 OR NEW.step <> '' OR NEW.progress IS NOT NULL OR NEW.result IS NOT NULL
            OR NEW.finished_at IS NOT NULL OR NEW.not_before IS NOT NULL THEN
            RAISE EXCEPTION 'ops.tasks: a request is added as requested and nothing more'
                USING ERRCODE = 'insufficient_privilege';
        END IF;
        -- A request names who asked, so it can be taken back when that person loses the right, and
        -- it is dated here: a date of its own would put it before older requests in the queue and
        -- take it out of the limit of its kind.
        IF NEW.requested_by IS NULL THEN
            RAISE EXCEPTION 'ops.tasks: a request names the person who asked'
                USING ERRCODE = 'insufficient_privilege';
        END IF;
        NEW.requested_at := clock_timestamp();
        RETURN NEW;
    END IF;
    IF TG_OP <> 'UPDATE' THEN
        RAISE EXCEPTION 'ops.tasks: only the worker removes a task' USING ERRCODE = 'insufficient_privilege';
    END IF;
    IF (to_jsonb(NEW) - 'code_entered' - 'state' - 'finished_at') <> (to_jsonb(OLD) - 'code_entered' - 'state' - 'finished_at') THEN
        RAISE EXCEPTION 'ops.tasks: only the worker changes a task beyond its code and its cancelling'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
    IF NEW.code_entered IS DISTINCT FROM OLD.code_entered AND OLD.state <> 'awaiting_code' THEN
        RAISE EXCEPTION 'ops.tasks: no code waits for this task' USING ERRCODE = 'insufficient_privilege';
    END IF;
    IF NEW.state = OLD.state THEN
        IF NEW.finished_at IS DISTINCT FROM OLD.finished_at THEN
            RAISE EXCEPTION 'ops.tasks: only the worker ends a task' USING ERRCODE = 'insufficient_privilege';
        END IF;
        RETURN NEW;
    END IF;
    IF NEW.state <> 'cancelled' OR OLD.state NOT IN ('requested', 'awaiting_code', 'confirmed') THEN
        RAISE EXCEPTION 'ops.tasks: a task is cancelled before it runs and in no other way'
            USING ERRCODE = 'insufficient_privilege';
    END IF;
    NEW.finished_at := now();
    RETURN NEW;
END
$$;

-- The date of a code is the table's own. It runs after ops.tasks_guard (triggers fire in the order
-- of their names), so the guard has already refused a caller who wrote the date, and it dates the
-- code of every writer, the owner included, at the moment the code is set.
CREATE OR REPLACE FUNCTION ops.tasks_stamp_code() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.code_entered IS NULL THEN
        NEW.code_entered_at := NULL;
    ELSIF TG_OP = 'INSERT' OR NEW.code_entered IS DISTINCT FROM OLD.code_entered THEN
        NEW.code_entered_at := clock_timestamp();
    END IF;
    RETURN NEW;
END
$$;

CREATE OR REPLACE FUNCTION ops.tasks_no_truncate() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF current_user <> (SELECT pg_get_userbyid(c.relowner)::text FROM pg_class c WHERE c.oid = 'ops.tasks'::regclass) THEN
        RAISE EXCEPTION 'ops.tasks: only the worker removes a task' USING ERRCODE = 'insufficient_privilege';
    END IF;
    RETURN NULL;
END
$$;

-- A restore excludes every task and a task excludes a restore (CSL-406): a prune during a restore
-- would race it. Both inserts take the same lock first, so two that start at the same moment do
-- not both pass, and the database holds the rule for every caller, the command of the worker
-- included. A task that is open is any task before its end, so no restore begins beside one.
CREATE OR REPLACE FUNCTION ops.restore_waits_for_tasks() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM pg_advisory_xact_lock(hashtext('ops work'));
    IF EXISTS (SELECT 1 FROM ops.tasks WHERE state IN ('requested', 'awaiting_code', 'confirmed', 'running')) THEN
        RAISE EXCEPTION 'ops.restores: a task of the worker is open' USING ERRCODE = '23P01';
    END IF;
    RETURN NEW;
END
$$;

CREATE OR REPLACE FUNCTION ops.task_waits_for_restore() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM pg_advisory_xact_lock(hashtext('ops work'));
    IF EXISTS (SELECT 1 FROM ops.restores WHERE finished_at IS NULL) THEN
        RAISE EXCEPTION 'ops.tasks: a restore is open' USING ERRCODE = '23P01';
    END IF;
    RETURN NEW;
END
$$;

DROP TRIGGER IF EXISTS restores_wait_for_tasks ON ops.restores;
CREATE TRIGGER restores_wait_for_tasks BEFORE INSERT ON ops.restores
    FOR EACH ROW EXECUTE FUNCTION ops.restore_waits_for_tasks();
DROP TRIGGER IF EXISTS tasks_wait_for_restore ON ops.tasks;
CREATE TRIGGER tasks_wait_for_restore BEFORE INSERT ON ops.tasks
    FOR EACH ROW EXECUTE FUNCTION ops.task_waits_for_restore();

DROP TRIGGER IF EXISTS tasks_guard ON ops.tasks;
CREATE TRIGGER tasks_guard BEFORE INSERT OR UPDATE OR DELETE ON ops.tasks
    FOR EACH ROW EXECUTE FUNCTION ops.tasks_guard();
DROP TRIGGER IF EXISTS tasks_stamp_code ON ops.tasks;
CREATE TRIGGER tasks_stamp_code BEFORE INSERT OR UPDATE ON ops.tasks
    FOR EACH ROW EXECUTE FUNCTION ops.tasks_stamp_code();
DROP TRIGGER IF EXISTS tasks_no_truncate ON ops.tasks;
CREATE TRIGGER tasks_no_truncate BEFORE TRUNCATE ON ops.tasks
    FOR EACH STATEMENT EXECUTE FUNCTION ops.tasks_no_truncate();
