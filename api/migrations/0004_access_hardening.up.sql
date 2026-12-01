-- Access hardening (spec 5.3). This migration tightens three of the access
-- rules 0003 set up:
--
-- 1. gray_app updates only the columns a user may edit. Identity and
--    provenance columns are never updatable, so one mass-assignment bug in
--    the server cannot, say, give a user a victim's idp_user_id before the
--    victim's first sign-in, after which ensure_user would return the
--    attacker's id for the victim.
-- 2. gray.current_user_id binds every name it uses when it is created, not
--    through each caller's search_path.
-- 3. The IANA time zone rule moves from ensure_user into a trigger on users,
--    so it binds every write of users.timezone.

-- 1. Column-level UPDATE.
--
-- Never updatable: id, created_at, updated_at (the trigger sets it),
-- created_by, author_id, actor_id, idp_user_id, personal_project_id, and the
-- children's task_id, label_id and project_id. tasks.project_id stays
-- updatable, and the foreign keys' ON UPDATE CASCADE, which runs with the
-- child table owner's rights, carries a task's move to its task_events and
-- comments rows. A task with any task_labels row, even a soft-deleted one,
-- cannot move at all, and will not until task_labels' foreign key to labels
-- is replaced: the cascade would give that row a project_id its label does
-- not have (see 0002). Revoking the table-wide UPDATE first leaves only the
-- column grants that follow.
REVOKE UPDATE ON gray.users, gray.projects, gray.tasks, gray.labels,
    gray.task_labels, gray.comments FROM gray_app;

GRANT UPDATE (display_name, timezone, new_task_repeat_mode, new_task_overdue_mode,
    deleted_at) ON gray.users TO gray_app;
GRANT UPDATE (name, deleted_at) ON gray.projects TO gray_app;
GRANT UPDATE (project_id, title, description, priority, due_date, due_time,
    ready_date, ready_lead_days, rrule, repeat_mode, overdue_mode, completed_at,
    parent_task_id, position, assignee_id, deleted_at) ON gray.tasks TO gray_app;
GRANT UPDATE (name, deleted_at) ON gray.labels TO gray_app;
GRANT UPDATE (deleted_at) ON gray.task_labels TO gray_app;
GRANT UPDATE (body, deleted_at) ON gray.comments TO gray_app;

-- 2. current_user_id with a SQL-standard body.
--
-- It runs with its caller's search_path, on which pg_temp comes first for
-- type names unless it is listed, so a temporary type named uuid used to
-- break it. A SQL-standard body is parsed now, binding each name to the
-- object it means here; the type name pg_input_is_valid parses at run time
-- is qualified. Postgres still inlines it into the policies. CREATE OR
-- REPLACE keeps its EXECUTE grants.
CREATE OR REPLACE FUNCTION gray.current_user_id() RETURNS uuid
LANGUAGE sql STABLE
RETURN CASE
    WHEN pg_catalog.pg_input_is_valid(
        pg_catalog.current_setting('app.current_user_id', true), 'pg_catalog.uuid')
    THEN pg_catalog.current_setting('app.current_user_id', true)::pg_catalog.uuid
END;

-- 3. The IANA time zone rule, for every write of users.timezone.
--
-- The users table's CHECK, kept, accepts any zone Postgres can use,
-- abbreviations included. This accepts only a zone pg_timezone_names lists
-- that is UTC or of the form Area/Location. pg_timezone_names alone is not
-- enough: it also lists the tz database's legacy zones (EST, EST5EDT, GB,
-- Zulu, ...), which read as abbreviations, and, where the zone directory has
-- them, the posix/ and right/ copies of every zone.
--
-- It runs as the writer, not SECURITY DEFINER. Its pinned search_path keeps
-- a temporary relation named pg_timezone_names from standing in for the
-- catalog's. Nobody needs EXECUTE on it: Postgres does not check that
-- privilege when a trigger fires.
CREATE FUNCTION gray.check_iana_timezone() RETURNS trigger
LANGUAGE plpgsql
SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_catalog.pg_timezone_names
        WHERE name = NEW.timezone
          AND (name = 'UTC' OR name LIKE '%/%')
          AND name NOT LIKE 'posix/%'
          AND name NOT LIKE 'right/%'
    ) THEN
        RAISE EXCEPTION 'time zone "%" is not an IANA time zone name', NEW.timezone
            USING ERRCODE = 'invalid_parameter_value',
                  HINT = 'Use an Area/Location name such as America/Chicago, or UTC.';
    END IF;
    RETURN NEW;
END
$$;

REVOKE EXECUTE ON FUNCTION gray.check_iana_timezone() FROM PUBLIC;

CREATE TRIGGER check_iana_timezone BEFORE INSERT OR UPDATE OF timezone ON gray.users
    FOR EACH ROW EXECUTE FUNCTION gray.check_iana_timezone();

-- ensure_user without its own copy of the rule: the trigger refuses a bad
-- time zone on the insert, which fires BEFORE INSERT triggers even when the
-- user already exists. Otherwise unchanged from 0003; CREATE OR REPLACE
-- keeps its EXECUTE grants.
CREATE OR REPLACE FUNCTION gray.ensure_user(p_idp_user_id text, p_display_name text, p_timezone text)
RETURNS uuid
LANGUAGE plpgsql SECURITY DEFINER
SET search_path = gray, pg_temp
AS $$
DECLARE
    v_user_id    uuid;
    v_project_id uuid;
BEGIN
    INSERT INTO gray.users (idp_user_id, display_name, timezone)
    VALUES (p_idp_user_id, p_display_name, p_timezone)
    ON CONFLICT (idp_user_id) DO NOTHING
    RETURNING id INTO v_user_id;

    IF v_user_id IS NULL THEN
        SELECT id INTO STRICT v_user_id FROM gray.users WHERE idp_user_id = p_idp_user_id;
        RETURN v_user_id;
    END IF;

    INSERT INTO gray.projects (name, created_by)
    VALUES ('Personal', v_user_id)
    RETURNING id INTO v_project_id;

    INSERT INTO gray.project_members (project_id, user_id, role)
    VALUES (v_project_id, v_user_id, 'owner');

    UPDATE gray.users SET personal_project_id = v_project_id WHERE id = v_user_id;

    RETURN v_user_id;
END
$$;
