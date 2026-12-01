-- The schema the server needs, and tightening that is cheapest before it
-- serves its first request.
--
-- 1. gray.filters holds each user's saved filters. A filter belongs to one
--    user, not to a project, so its policies compare user_id with the
--    current user. A live filter's name is unique per user.
-- 2. task_events.kind also allows 'reopened', so that undoing a completion
--    is recorded like the completion was.
-- 3. A label on a task must be in the task's project, but only while the
--    task_labels row is live. The composite foreign key to labels (id,
--    project_id) enforced it for every row, deleted or not, so a task that
--    had ever had a label could never move to another project: gray_app
--    cannot hard-delete the dead row, and moving the task would have given
--    it a project its label is not in. A trigger now checks live rows only,
--    and a plain foreign key keeps label_id pointing at a label. Removing a
--    task's labels, which soft-deletes their rows, now lets it move; a live
--    label still blocks the move.
-- 4. The INSERT policies on tasks, comments and task_events also require
--    created_by, author_id and actor_id to be the current user, so the server
--    cannot attribute a row to someone else. create_project and ensure_user
--    already set projects.created_by themselves, to the current user and to
--    the new user.
-- 5. ensure_user looks a returning user up before trying to insert, so the
--    time zone a returning user signs in with is neither checked nor stored.
--    The insert and its ON CONFLICT stay for two first sign-ins that race.
-- 6. gray.tasks_computed gains label_ids, the ids of the labels in labels, in
--    the same order. api.tasks does not change.
-- 7. PUBLIC loses TEMPORARY on the database, where the migrating role may
--    revoke it, so no weak role can create a temporary object that shadows a
--    name on a search_path that lists pg_temp first.
-- 8. A task's ready lead is at most 3,660 days, and its due and ready dates
--    lie between 1900-01-01 and 2200-12-31. Without bounds, one task with an
--    absurd lead or date makes the views' date arithmetic raise "date out of
--    range" for every read of its project's tasks.
-- 9. gray_views loses EXECUTE on current_user_id and is_project_member. It
--    never calls them: a function in a view or a policy runs as the caller,
--    not as the view's owner.
-- 10. gray_app inserts only named columns. It may not set id, created_at,
--     updated_at or deleted_at, so a server bug can neither choose a row's
--     id, which could collide with another user's row and reveal it, nor
--     backdate a row nor create it deleted. Nor may it set
--     task_events.occurred_at, whose default is the record of when the event
--     happened. tasks.completed_at stays insertable, so that a task can be
--     created already completed, as an import would.
-- 11. The live unique index on task_labels gains project_id, so an insert
--     into a user's own project cannot collide with another user's row and
--     so reveal whether that user's task carries a label.
-- 12. A task's due_time needs a due_date: a time of day with no date is
--     never overdue and means nothing.

-- 1. Saved filters.
CREATE TABLE gray.filters (
    id           uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),
    deleted_at   timestamptz,
    user_id      uuid        NOT NULL REFERENCES gray.users (id),
    name         text        NOT NULL,
    where_clause text        NOT NULL,
    position     text
);

-- Only live filters hold their name, so a deleted filter's name can be
-- reused. The index also serves the policies' lookups by user_id.
CREATE UNIQUE INDEX filters_user_id_name_live_key
    ON gray.filters (user_id, name) WHERE deleted_at IS NULL;

CREATE TRIGGER set_updated_at BEFORE UPDATE ON gray.filters
    FOR EACH ROW EXECUTE FUNCTION gray.set_updated_at();

ALTER TABLE gray.filters ENABLE ROW LEVEL SECURITY, FORCE ROW LEVEL SECURITY;

-- Like every policy, these never mention deleted_at, and have no TO clause.
CREATE POLICY filters_select ON gray.filters FOR SELECT
    USING (user_id = gray.current_user_id());
CREATE POLICY filters_insert ON gray.filters FOR INSERT
    WITH CHECK (user_id = gray.current_user_id());
CREATE POLICY filters_update ON gray.filters FOR UPDATE
    USING (user_id = gray.current_user_id())
    WITH CHECK (user_id = gray.current_user_id());

-- gray_app's INSERT on filters is per column, with the other tables' in 10.
GRANT SELECT ON gray.filters TO gray_app;
GRANT UPDATE (name, where_clause, position, deleted_at) ON gray.filters TO gray_app;

-- 2. The reopened event.
ALTER TABLE gray.task_events DROP CONSTRAINT task_events_kind_check;
ALTER TABLE gray.task_events ADD CONSTRAINT task_events_kind_check
    CHECK (kind IN ('completed', 'skipped', 'reopened'));

-- 3. A live label must be in its task's project.
--
-- The foreign key keeps its name, task_labels_label_fkey, and now covers
-- label_id alone. labels (id, project_id) was unique only to be that key's
-- target, so it goes too.
ALTER TABLE gray.task_labels DROP CONSTRAINT task_labels_label_fkey;
ALTER TABLE gray.task_labels ADD CONSTRAINT task_labels_label_fkey
    FOREIGN KEY (label_id) REFERENCES gray.labels (id);
ALTER TABLE gray.labels DROP CONSTRAINT labels_id_project_id_key;

-- The check, for live rows only. It raises check_violation with the
-- constraint name task_labels_label_in_project, as a CHECK constraint would.
--
-- It is not SECURITY DEFINER: it runs as whoever wrote the row, under
-- row-level security. A member of the row's project can see every label of
-- that project, so for a legitimate write the lookup is exact. A label the
-- writer cannot see, whether it exists or not, counts as not in the project,
-- so the answer reveals nothing about other users' labels. It runs before
-- the row's policies are checked, so it is also what refuses a write naming
-- another user's label.
--
-- When a task moves, its foreign keys' ON UPDATE CASCADE rewrites the
-- project_id of its task_labels rows, which fires this trigger for each.
-- Postgres runs a referential action as the owner of the table it changes,
-- the migrating role, which bypasses row-level security, so the lookup sees
-- every label. A soft-deleted row is skipped and simply follows the task; a
-- live one fails, because its label stays in the old project. That is why the
-- server removes a task's labels before moving it.
--
-- Its pinned search_path keeps a temporary relation or operator from standing
-- in for the catalog's. Nobody needs EXECUTE on it: Postgres does not check
-- that privilege when a trigger fires.
CREATE FUNCTION gray.check_task_label_in_project() RETURNS trigger
LANGUAGE plpgsql
SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    IF NEW.deleted_at IS NULL AND NOT EXISTS (
        SELECT 1 FROM gray.labels
        WHERE id = NEW.label_id
          AND project_id = NEW.project_id
    ) THEN
        RAISE EXCEPTION 'a task''s label must be in the task''s project'
            USING ERRCODE = 'check_violation',
                  CONSTRAINT = 'task_labels_label_in_project',
                  TABLE = 'task_labels',
                  SCHEMA = 'gray';
    END IF;
    RETURN NEW;
END
$$;

REVOKE EXECUTE ON FUNCTION gray.check_task_label_in_project() FROM PUBLIC;

CREATE TRIGGER check_task_label_in_project BEFORE INSERT OR UPDATE ON gray.task_labels
    FOR EACH ROW EXECUTE FUNCTION gray.check_task_label_in_project();

-- 4. Who did it is the current user. ALTER POLICY keeps each policy's name and
-- command and replaces only its check.
ALTER POLICY tasks_insert ON gray.tasks
    WITH CHECK (gray.is_project_member(project_id) AND created_by = gray.current_user_id());
ALTER POLICY comments_insert ON gray.comments
    WITH CHECK (gray.is_project_member(project_id) AND author_id = gray.current_user_id());
ALTER POLICY task_events_insert ON gray.task_events
    WITH CHECK (gray.is_project_member(project_id) AND actor_id = gray.current_user_id());

-- 5. ensure_user looks first.
--
-- A returning user is found and returned without an insert, so the
-- check_iana_timezone trigger, which fires on every insert, no longer runs
-- for them, and their stored zone is unchanged. Two first sign-ins for one
-- idp_user_id can both miss; both then insert, the second waits for the
-- first and does nothing, and finds the first's row. CREATE OR REPLACE keeps
-- its EXECUTE grants; it stays SECURITY DEFINER with the pinned search_path.
CREATE OR REPLACE FUNCTION gray.ensure_user(p_idp_user_id text, p_display_name text, p_timezone text)
RETURNS uuid
LANGUAGE plpgsql SECURITY DEFINER
SET search_path = gray, pg_temp
AS $$
DECLARE
    v_user_id    uuid;
    v_project_id uuid;
BEGIN
    SELECT id INTO v_user_id FROM gray.users WHERE idp_user_id = p_idp_user_id;
    IF FOUND THEN
        RETURN v_user_id;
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

-- 6. label_ids on gray.tasks_computed.
--
-- The view belongs to gray_views, so it is replaced as gray_views, which needs
-- CREATE on the schema for that moment. CREATE OR REPLACE keeps the view's
-- grants but replaces its options, so security_barrier is restated. A new
-- column can only go last. labels and label_ids are sorted by the same total
-- order, name then id, so they align index for index. The rest of the
-- definition is unchanged; api.tasks, which selects named columns from this
-- view, is untouched.
GRANT CREATE ON SCHEMA gray TO gray_views;
SET ROLE gray_views;

CREATE OR REPLACE VIEW gray.tasks_computed WITH (security_barrier = true) AS
SELECT
    t.id,
    t.created_at,
    t.updated_at,
    t.deleted_at,
    t.project_id,
    t.title,
    t.description,
    t.priority,
    t.due_date,
    t.due_time,
    t.ready_date,
    t.ready_lead_days,
    t.rrule,
    t.repeat_mode,
    t.overdue_mode,
    t.completed_at,
    t.created_by,
    t.parent_task_id,
    t.position,
    t.assignee_id,
    p.name AS project_name,
    ARRAY(
        SELECT l.name
        FROM gray.task_labels tl
        JOIN gray.labels l ON l.id = tl.label_id
        WHERE tl.task_id = t.id
          AND tl.deleted_at IS NULL
          AND l.deleted_at IS NULL
        ORDER BY l.name, l.id
    ) AS labels,
    clock.today,
    shown.display_due_date,
    coalesce(
        t.overdue_mode = 'expire'
        AND t.completed_at IS NULL
        AND t.due_date < clock.today,
        false
    ) AS is_expired,
    coalesce(
        t.completed_at IS NULL
        AND (
            shown.display_due_date < clock.today
            OR (t.due_time IS NOT NULL
                AND shown.display_due_date = clock.today
                AND t.due_time < clock.time_of_day)
        ),
        false
    ) AS is_overdue,
    CASE
        WHEN t.rrule IS NULL
        THEN t.ready_date IS NULL OR t.ready_date <= clock.today
        ELSE t.ready_lead_days IS NULL OR t.due_date - t.ready_lead_days <= clock.today
    END AS is_ready,
    t.rrule IS NOT NULL AS is_recurring,
    ARRAY(
        SELECT l.id
        FROM gray.task_labels tl
        JOIN gray.labels l ON l.id = tl.label_id
        WHERE tl.task_id = t.id
          AND tl.deleted_at IS NULL
          AND l.deleted_at IS NULL
        ORDER BY l.name, l.id
    ) AS label_ids
FROM gray.tasks t
JOIN gray.projects p ON p.id = t.project_id
JOIN gray.users u ON u.id = gray.current_user_id()
CROSS JOIN LATERAL (
    SELECT (now() AT TIME ZONE u.timezone)::date AS today,
           (now() AT TIME ZONE u.timezone)::time AS time_of_day
) AS clock
CROSS JOIN LATERAL (
    SELECT CASE
        WHEN t.overdue_mode = 'bump_today'
         AND t.completed_at IS NULL
         AND t.due_date IS NOT NULL
        THEN greatest(t.due_date, clock.today)
        ELSE t.due_date
    END AS display_due_date
) AS shown
WHERE t.deleted_at IS NULL
  AND p.deleted_at IS NULL;

RESET ROLE;
REVOKE CREATE ON SCHEMA gray FROM gray_views;

-- 7. No temporary objects for PUBLIC. REVOKE needs the database's name. A
-- migrating role that does not own the database may not be allowed to; then
-- this changes nothing, and nothing may depend on it.
DO $$
BEGIN
    EXECUTE format('REVOKE TEMPORARY ON DATABASE %I FROM PUBLIC', current_database());
EXCEPTION
    WHEN insufficient_privilege THEN
        NULL;
END
$$;

-- 8. Bounds on a task's lead and dates. The lead's check keeps its name.
ALTER TABLE gray.tasks DROP CONSTRAINT tasks_ready_lead_days_check;
ALTER TABLE gray.tasks
    ADD CONSTRAINT tasks_ready_lead_days_check
        CHECK (ready_lead_days BETWEEN 0 AND 3660),
    ADD CONSTRAINT tasks_due_date_range
        CHECK (due_date BETWEEN DATE '1900-01-01' AND DATE '2200-12-31'),
    ADD CONSTRAINT tasks_ready_date_range
        CHECK (ready_date BETWEEN DATE '1900-01-01' AND DATE '2200-12-31');

-- 9. gray_views calls no function.
REVOKE EXECUTE ON FUNCTION
    gray.current_user_id(),
    gray.is_project_member(uuid)
FROM gray_views;

-- 10. Column-level INSERT. Revoking the table-wide privilege first leaves only
-- the column grants that follow. users, projects and project_members stay
-- out of gray_app's reach for INSERT altogether.
REVOKE INSERT ON gray.tasks, gray.task_events, gray.labels, gray.task_labels, gray.comments
    FROM gray_app;

GRANT INSERT (project_id, title, description, priority, due_date, due_time,
    ready_date, ready_lead_days, rrule, repeat_mode, overdue_mode, completed_at,
    created_by, parent_task_id, position, assignee_id) ON gray.tasks TO gray_app;
GRANT INSERT (task_id, project_id, kind, occurrence_date, actor_id) ON gray.task_events TO gray_app;
GRANT INSERT (project_id, name) ON gray.labels TO gray_app;
GRANT INSERT (task_id, label_id, project_id) ON gray.task_labels TO gray_app;
GRANT INSERT (task_id, project_id, author_id, body) ON gray.comments TO gray_app;
GRANT INSERT (user_id, name, where_clause, position) ON gray.filters TO gray_app;

-- 11. The live unique index on task_labels, with project_id.
DROP INDEX gray.task_labels_task_id_label_id_live_key;
CREATE UNIQUE INDEX task_labels_project_id_task_id_label_id_live_key
    ON gray.task_labels (project_id, task_id, label_id) WHERE deleted_at IS NULL;

-- 12. A due time needs a due date.
ALTER TABLE gray.tasks ADD CONSTRAINT tasks_due_time_needs_due_date
    CHECK (due_time IS NULL OR due_date IS NOT NULL);
