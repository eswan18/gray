-- Views: gray.tasks_computed and the public api.tasks (spec 5.4, 6.4, 7).
--
-- Both views are owned by gray_views and neither is security_invoker, so
-- each reads its tables with gray_views' rights. gray_views owns no table and
-- cannot bypass row-level security, so the policies still apply, and they
-- still read the caller's app.current_user_id. That is what lets gray_filter,
-- which holds nothing in schema gray, read api.tasks.
--
-- gray.tasks_computed cannot be security_invoker either. Postgres checks an
-- invoker view's tables as the current user even when that view is reached
-- through another view, so api.tasks would check gray.tasks as gray_filter
-- and be refused.
--
-- Functions in a view run as the caller, not the view's owner. The views and
-- the policies call gray.current_user_id and gray.is_project_member, which
-- gray_app and gray_filter may execute (0003). Today is computed by joining
-- the current user's users row in the view body, not by a function that
-- reads the table, because a function would run as the caller (spec 6.4).
--
-- Handing a view to gray_views needs two grants a superuser never notices:
-- gray_views must hold CREATE on the view's schema, and the migrating role
-- must be able to SET ROLE gray_views. The CREATE is revoked straight after.
-- Once the view is gray_views', the migrating role, which does not inherit
-- gray_views, can no longer grant on it or replace it, so each view's grants
-- come between creating it and handing it over; the hand-over keeps them,
-- with gray_views as grantor. A later migration that replaces a view grants
-- gray_views CREATE on the schema, replaces it after SET ROLE gray_views,
-- then RESET ROLE and revokes the CREATE.

-- The tables the views read. gray_views holds nothing else on them.
GRANT USAGE ON SCHEMA gray TO gray_views;
GRANT SELECT ON gray.tasks, gray.projects, gray.users, gray.labels, gray.task_labels
    TO gray_views;

GRANT gray_views TO CURRENT_USER WITH SET TRUE, INHERIT FALSE;

-- gray.tasks_computed: one row per live task in a live project, with every
-- column of gray.tasks and the computed ones. The server reads task lists
-- here; api.tasks is its public subset, so the logic lives only here
-- (spec 7).
--
-- today and the user's time of day come from the current user's time zone.
-- display_due_date is the date shown: a bump_today task that is overdue and
-- not completed shows today, and nothing is stored, so the schedule's anchor
-- is never lost (spec 6.4). An undated task stays undated; GREATEST alone
-- would give it today, because it ignores NULLs.
--
-- No flag is ever NULL: an undated task is neither expired nor overdue, and
-- coalesce says so where a comparison with a NULL date would give NULL.
-- is_ready needs none, because a repeating task always has a due date.
GRANT CREATE ON SCHEMA gray TO gray_views;

CREATE VIEW gray.tasks_computed WITH (security_barrier = true) AS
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
        ORDER BY l.name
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
    t.rrule IS NOT NULL AS is_recurring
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

GRANT SELECT ON gray.tasks_computed TO gray_app;
ALTER VIEW gray.tasks_computed OWNER TO gray_views;
REVOKE CREATE ON SCHEMA gray FROM gray_views;

-- api.tasks: the public view users' filters run against. It leaves out
-- expired tasks and every column that is not clearly permanent (spec 7);
-- due_date is the date shown.
GRANT USAGE ON SCHEMA api TO gray_app, gray_filter;
GRANT CREATE ON SCHEMA api TO gray_views;

CREATE VIEW api.tasks WITH (security_barrier = true) AS
SELECT
    id,
    title,
    description,
    project_name AS project,
    labels,
    priority,
    display_due_date AS due_date,
    due_time,
    is_overdue,
    is_ready,
    is_recurring,
    completed_at,
    created_at,
    updated_at
FROM gray.tasks_computed
WHERE NOT is_expired;

GRANT SELECT ON api.tasks TO gray_app, gray_filter;
ALTER VIEW api.tasks OWNER TO gray_views;
REVOKE CREATE ON SCHEMA api FROM gray_views;
