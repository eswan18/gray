-- Access: the helper functions, the row-level security policies and
-- gray_app's grants (spec 5.3).
--
-- Every policy tests gray.current_user_id(), the transaction's
-- app.current_user_id, so a transaction with no user, or a malformed one,
-- sees and writes nothing. Access is by project membership, tested by
-- gray.is_project_member. Policies never mention deleted_at: Postgres checks
-- an updated row against the SELECT policies too, so a policy that hid
-- deleted rows would refuse the soft-delete UPDATE itself.
--
-- The SECURITY DEFINER functions are exactly is_project_member, ensure_user
-- and create_project. They run as the migrating role, which bypasses
-- row-level security; that is what lets is_project_member read
-- project_members from inside project_members' own policy without
-- recursing. Each pins search_path to gray, pg_temp.

-- The current user: app.current_user_id as a uuid, or NULL when the setting
-- is missing, empty or not a uuid. It never raises, so a bad setting fails
-- closed, and it reads no table. It is neither SECURITY DEFINER nor has a SET
-- clause, so Postgres can inline it into the policies.
CREATE FUNCTION gray.current_user_id() RETURNS uuid
LANGUAGE sql STABLE
AS $$
    SELECT CASE
        WHEN pg_input_is_valid(current_setting('app.current_user_id', true), 'uuid')
        THEN current_setting('app.current_user_id', true)::uuid
    END
$$;

-- True when a live membership joins p_project_id to the current user. The
-- policy on project_members calls it; a policy that queried project_members
-- itself would recurse.
CREATE FUNCTION gray.is_project_member(p_project_id uuid) RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER
SET search_path = gray, pg_temp
AS $$
    SELECT EXISTS (
        SELECT 1
        FROM gray.project_members
        WHERE project_id = p_project_id
          AND user_id = gray.current_user_id()
          AND deleted_at IS NULL
    )
$$;

-- First sign-in. Returns the id of the user with p_idp_user_id, creating the
-- user, a project named Personal and the user's owner membership when there
-- is none. Concurrent first calls for one id return the same user: the losers'
-- inserts wait for the winner and then do nothing.
--
-- p_timezone must be an IANA zone name: one Postgres knows that is UTC or of
-- the form Area/Location. pg_timezone_names alone is not enough, because it
-- also lists the tz database's legacy zones (EST, EST5EDT, GB, Zulu, ...),
-- which read as abbreviations.
CREATE FUNCTION gray.ensure_user(p_idp_user_id text, p_display_name text, p_timezone text)
RETURNS uuid
LANGUAGE plpgsql SECURITY DEFINER
SET search_path = gray, pg_temp
AS $$
DECLARE
    v_user_id    uuid;
    v_project_id uuid;
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_timezone_names
        WHERE name = p_timezone
          AND (name = 'UTC' OR name LIKE '%/%')
    ) THEN
        RAISE EXCEPTION 'time zone "%" is not an IANA time zone name', p_timezone
            USING ERRCODE = 'invalid_parameter_value',
                  HINT = 'Use an Area/Location name such as America/Chicago, or UTC.';
    END IF;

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

-- Creates a project and the current user's owner membership of it, and
-- returns the project's id. Nobody is a member of a project that does not
-- exist yet, so no policy could allow the first membership.
CREATE FUNCTION gray.create_project(p_name text) RETURNS uuid
LANGUAGE plpgsql SECURITY DEFINER
SET search_path = gray, pg_temp
AS $$
DECLARE
    v_user_id    uuid := gray.current_user_id();
    v_project_id uuid;
BEGIN
    IF v_user_id IS NULL THEN
        RAISE EXCEPTION 'create_project needs a current user'
            USING ERRCODE = 'insufficient_privilege',
                  HINT = 'Set app.current_user_id to the user''s id first.';
    END IF;

    INSERT INTO gray.projects (name, created_by)
    VALUES (p_name, v_user_id)
    RETURNING id INTO v_project_id;

    INSERT INTO gray.project_members (project_id, user_id, role)
    VALUES (v_project_id, v_user_id, 'owner');

    RETURN v_project_id;
END
$$;

-- 0001's default privileges already keep PUBLIC from these; this states it.
REVOKE EXECUTE ON FUNCTION
    gray.current_user_id(),
    gray.is_project_member(uuid),
    gray.ensure_user(text, text, text),
    gray.create_project(text)
FROM PUBLIC;

GRANT EXECUTE ON FUNCTION
    gray.current_user_id(),
    gray.is_project_member(uuid),
    gray.ensure_user(text, text, text),
    gray.create_project(text)
TO gray_app;

-- The views and the filters they run evaluate the policies, which call these.
GRANT EXECUTE ON FUNCTION
    gray.current_user_id(),
    gray.is_project_member(uuid)
TO gray_views, gray_filter;

-- Policies. None has a TO clause, so each binds every role. A command with no
-- policy for it is refused by row-level security's default deny.

CREATE POLICY users_select ON gray.users FOR SELECT
    USING (id = gray.current_user_id());
CREATE POLICY users_update ON gray.users FOR UPDATE
    USING (id = gray.current_user_id())
    WITH CHECK (id = gray.current_user_id());

CREATE POLICY projects_select ON gray.projects FOR SELECT
    USING (gray.is_project_member(id));
CREATE POLICY projects_update ON gray.projects FOR UPDATE
    USING (gray.is_project_member(id))
    WITH CHECK (gray.is_project_member(id));

CREATE POLICY project_members_select ON gray.project_members FOR SELECT
    USING (gray.is_project_member(project_id));

CREATE POLICY tasks_select ON gray.tasks FOR SELECT
    USING (gray.is_project_member(project_id));
CREATE POLICY tasks_insert ON gray.tasks FOR INSERT
    WITH CHECK (gray.is_project_member(project_id));
CREATE POLICY tasks_update ON gray.tasks FOR UPDATE
    USING (gray.is_project_member(project_id))
    WITH CHECK (gray.is_project_member(project_id));

CREATE POLICY task_events_select ON gray.task_events FOR SELECT
    USING (gray.is_project_member(project_id));
CREATE POLICY task_events_insert ON gray.task_events FOR INSERT
    WITH CHECK (gray.is_project_member(project_id));

CREATE POLICY labels_select ON gray.labels FOR SELECT
    USING (gray.is_project_member(project_id));
CREATE POLICY labels_insert ON gray.labels FOR INSERT
    WITH CHECK (gray.is_project_member(project_id));
CREATE POLICY labels_update ON gray.labels FOR UPDATE
    USING (gray.is_project_member(project_id))
    WITH CHECK (gray.is_project_member(project_id));

CREATE POLICY task_labels_select ON gray.task_labels FOR SELECT
    USING (gray.is_project_member(project_id));
CREATE POLICY task_labels_insert ON gray.task_labels FOR INSERT
    WITH CHECK (gray.is_project_member(project_id));
CREATE POLICY task_labels_update ON gray.task_labels FOR UPDATE
    USING (gray.is_project_member(project_id))
    WITH CHECK (gray.is_project_member(project_id));

CREATE POLICY comments_select ON gray.comments FOR SELECT
    USING (gray.is_project_member(project_id));
CREATE POLICY comments_insert ON gray.comments FOR INSERT
    WITH CHECK (gray.is_project_member(project_id));
CREATE POLICY comments_update ON gray.comments FOR UPDATE
    USING (gray.is_project_member(project_id))
    WITH CHECK (gray.is_project_member(project_id));

-- gray_app's grants. No DELETE anywhere: soft delete is enforced by
-- privilege. project_members is written only by the functions above, and
-- task_events is append-only.
GRANT USAGE ON SCHEMA gray TO gray_app;
GRANT SELECT, INSERT, UPDATE ON gray.tasks, gray.labels, gray.task_labels, gray.comments TO gray_app;
GRANT SELECT, UPDATE ON gray.users, gray.projects TO gray_app;
GRANT SELECT ON gray.project_members TO gray_app;
GRANT SELECT, INSERT ON gray.task_events TO gray_app;

-- The schema safety check reads the applied migration version as gray_app.
GRANT SELECT ON public.schema_migrations TO gray_app;

-- Indexes for the policies' membership lookups and the task children's
-- foreign keys. project_members (project_id, user_id) is already indexed by
-- its unique constraint.
CREATE INDEX tasks_project_id_idx ON gray.tasks (project_id);
CREATE INDEX task_events_task_id_project_id_idx ON gray.task_events (task_id, project_id);
CREATE INDEX task_labels_task_id_project_id_idx ON gray.task_labels (task_id, project_id);
CREATE INDEX comments_task_id_project_id_idx ON gray.comments (task_id, project_id);
CREATE INDEX project_members_user_id_idx ON gray.project_members (user_id);
