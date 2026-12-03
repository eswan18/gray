-- Membership as one array a statement, and the live label index led by the
-- task (docs/superpowers/specs/2026-12-03-membership-performance-design.md).
--
-- 0. The seven tables whose policies change are locked before anything
--    else, all in one attempt or none, and the migration never queues for
--    them. Taken one ALTER POLICY at a time, or queued for in one LOCK,
--    they could deadlock with a request that holds one of these tables and
--    waits for another, and a queued ACCESS EXCLUSIVE lock would stall
--    every new request behind it. So each attempt asks for all seven with
--    NOWAIT. If a request holds one, the attempt fails at once, its
--    subtransaction rolls back, which releases the tables it had taken, and
--    the next attempt follows 50 ms later. ACCESS EXCLUSIVE is the mode
--    ALTER POLICY and DROP INDEX take, so no later step asks for more on
--    these tables. After 30 seconds of attempts the migration gives up with
--    SQLSTATE 55P03. The file is one transaction, so nothing of it is
--    applied then, and internal/migrate records the previous version again,
--    not dirty, so that the next run starts it over. The statement timeout
--    is set above that deadline, so that a connection's own shorter one
--    cannot cut the attempts short, and the lock timeout bounds any wait a
--    later step makes; both end with this transaction.
-- 1. gray.member_project_ids() is the current user's live memberships as
--    an array: the project_members rows of gray.current_user_id() whose
--    deleted_at is null, gray.is_project_member's rule exactly. The
--    project's own deleted_at is not read, as before: the views and the
--    queries leave deleted projects out. With no current user, a malformed
--    one or no live membership it is '{}', never NULL, and project_id =
--    ANY ('{}') is false, so every policy fails closed. It is SECURITY
--    DEFINER for is_project_member's two reasons: the policy on
--    project_members calls it, and a policy that read project_members
--    itself would recurse; and gray_filter, which reaches it through the
--    views' policies, holds nothing in schema gray. A definer with a SET
--    clause is never inlined, so its body never runs as the caller.
-- 2. gray_app and gray_filter may execute it, the roles that read through
--    the policies. PUBLIC and gray_views may not: a function in a policy
--    runs as the caller, never as a view's owner.
-- 3. Each of the 17 policies that called gray.is_project_member(X) tests
--    X = ANY ((SELECT gray.member_project_ids())::uuid[]) instead, and
--    nothing else changes; the INSERT policies keep 0006's who-did-it
--    terms. The scalar sub-select is what makes Postgres call the function
--    once a statement, as an InitPlan, where is_project_member ran once for
--    each row read; and = ANY on the indexed project_id can be an index
--    condition, where a function call never could. The cast makes = ANY
--    compare with the array: without it, = ANY ((SELECT ...)) is a
--    sub-query comparison, which fails with "operator does not exist: uuid
--    = uuid[]". The users and filters policies test the current user, not
--    membership, and are untouched.
-- 4. gray.is_project_member goes, without CASCADE: a policy records the
--    functions it calls, so the drop fails if one still calls it.
-- 5. The live unique index on task_labels leads with task_id, so a task's
--    links are one index descent however many projects the caller has. Its
--    columns are 0006's, so its uniqueness is the same, and it keeps
--    project_id for 0006's reason: an insert into the caller's own project
--    cannot collide with another user's row. It is built before the old
--    one goes, so the uniqueness is never absent, and without
--    CONCURRENTLY, which a transaction does not allow, on a table that is
--    small wherever this runs. 0003's task_labels_task_id_project_id_idx
--    stays: it serves the foreign key's ON UPDATE CASCADE when a task
--    moves, which must reach soft-deleted links too, and a partial index
--    cannot.

-- 0. Lock first, never queueing.
SET LOCAL lock_timeout = '5s';
SET LOCAL statement_timeout = '60s';
DO $$
DECLARE
    deadline timestamptz := clock_timestamp() + interval '30 seconds';
BEGIN
    LOOP
        BEGIN
            LOCK TABLE gray.projects, gray.project_members, gray.tasks, gray.task_events,
                       gray.labels, gray.task_labels, gray.comments
                IN ACCESS EXCLUSIVE MODE NOWAIT;
            RETURN;
        EXCEPTION WHEN lock_not_available THEN
            IF clock_timestamp() >= deadline THEN
                RAISE lock_not_available USING
                    MESSAGE = 'gave up locking the tables after 30 seconds: ' || SQLERRM;
            END IF;
            PERFORM pg_sleep(0.05);
        END;
    END LOOP;
END
$$;

-- 1. Membership as one array.
CREATE FUNCTION gray.member_project_ids() RETURNS uuid[]
LANGUAGE sql STABLE SECURITY DEFINER
SET search_path = gray, pg_temp
AS $$
    SELECT coalesce(array_agg(pm.project_id ORDER BY pm.project_id), '{}')
    FROM gray.project_members pm
    WHERE pm.user_id = gray.current_user_id()
      AND pm.deleted_at IS NULL
$$;

-- 2. Who may call it.
REVOKE EXECUTE ON FUNCTION gray.member_project_ids() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION gray.member_project_ids() TO gray_app, gray_filter;

-- 3. The 17 policies.
ALTER POLICY projects_select ON gray.projects
    USING (id = ANY ((SELECT gray.member_project_ids())::uuid[]));
ALTER POLICY projects_update ON gray.projects
    USING (id = ANY ((SELECT gray.member_project_ids())::uuid[]))
    WITH CHECK (id = ANY ((SELECT gray.member_project_ids())::uuid[]));
ALTER POLICY project_members_select ON gray.project_members
    USING (project_id = ANY ((SELECT gray.member_project_ids())::uuid[]));
ALTER POLICY tasks_select ON gray.tasks
    USING (project_id = ANY ((SELECT gray.member_project_ids())::uuid[]));
ALTER POLICY tasks_insert ON gray.tasks
    WITH CHECK (project_id = ANY ((SELECT gray.member_project_ids())::uuid[])
                AND created_by = gray.current_user_id());
ALTER POLICY tasks_update ON gray.tasks
    USING (project_id = ANY ((SELECT gray.member_project_ids())::uuid[]))
    WITH CHECK (project_id = ANY ((SELECT gray.member_project_ids())::uuid[]));
ALTER POLICY task_events_select ON gray.task_events
    USING (project_id = ANY ((SELECT gray.member_project_ids())::uuid[]));
ALTER POLICY task_events_insert ON gray.task_events
    WITH CHECK (project_id = ANY ((SELECT gray.member_project_ids())::uuid[])
                AND actor_id = gray.current_user_id());
ALTER POLICY labels_select ON gray.labels
    USING (project_id = ANY ((SELECT gray.member_project_ids())::uuid[]));
ALTER POLICY labels_insert ON gray.labels
    WITH CHECK (project_id = ANY ((SELECT gray.member_project_ids())::uuid[]));
ALTER POLICY labels_update ON gray.labels
    USING (project_id = ANY ((SELECT gray.member_project_ids())::uuid[]))
    WITH CHECK (project_id = ANY ((SELECT gray.member_project_ids())::uuid[]));
ALTER POLICY task_labels_select ON gray.task_labels
    USING (project_id = ANY ((SELECT gray.member_project_ids())::uuid[]));
ALTER POLICY task_labels_insert ON gray.task_labels
    WITH CHECK (project_id = ANY ((SELECT gray.member_project_ids())::uuid[]));
ALTER POLICY task_labels_update ON gray.task_labels
    USING (project_id = ANY ((SELECT gray.member_project_ids())::uuid[]))
    WITH CHECK (project_id = ANY ((SELECT gray.member_project_ids())::uuid[]));
ALTER POLICY comments_select ON gray.comments
    USING (project_id = ANY ((SELECT gray.member_project_ids())::uuid[]));
ALTER POLICY comments_insert ON gray.comments
    WITH CHECK (project_id = ANY ((SELECT gray.member_project_ids())::uuid[])
                AND author_id = gray.current_user_id());
ALTER POLICY comments_update ON gray.comments
    USING (project_id = ANY ((SELECT gray.member_project_ids())::uuid[]))
    WITH CHECK (project_id = ANY ((SELECT gray.member_project_ids())::uuid[]));

-- 4. Nothing calls it now.
DROP FUNCTION gray.is_project_member(uuid);

-- 5. The live unique index, led by task_id.
CREATE UNIQUE INDEX task_labels_task_id_project_id_label_id_live_key
    ON gray.task_labels (task_id, project_id, label_id) WHERE deleted_at IS NULL;
DROP INDEX gray.task_labels_project_id_task_id_label_id_live_key;
