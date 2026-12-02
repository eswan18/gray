-- The field limits a filter's cost bound rests on, in the database.
--
-- A user's filter runs over api.tasks, and internal/filter bounds its work
-- per row before it runs, from the most bytes each column can hold (the
-- cost model in internal/filter/allowlist.go): a task's title at most 500
-- characters, its description at most 20,000, a project's and a label's
-- name at most 100, and at most 50 live labels on a task. Postgres checks
-- the statement timeout only between rows, so a row bigger than the model
-- assumes is work no timeout interrupts. The server enforces these limits in
-- Go on every write path today; this makes the database refuse a row past
-- them too, so that a future write path cannot void the bound unnoticed.
--
-- The text a filter can reach through api.tasks is exactly these: title,
-- description, project (projects.name) and labels (labels.name, of the
-- task's live links to live labels). id is a uuid, and the other columns
-- are fixed-size. The user's display name, the time zone, comments and
-- saved filters are not reachable from a filter, so they are not bounded
-- here.
--
-- Lengths are char_length, characters in the database's encoding, UTF-8,
-- as the server counts them (runes); a character is at most 4 bytes, the
-- factor the cost model sizes text by. The limits are maxima only: the
-- server's own rules (a title not blank after trimming, and so on) stay in
-- Go.
--
-- The constraints are added validated. Every table here is new and empty in
-- every database this migration will run on, so validating reads nothing;
-- and a row already past a limit would be one the cost model never allowed.
--
-- TestFieldLimitsAgree (internal/dbtest) fails if these limits, the Go
-- limits and the cost model's sizes disagree.

ALTER TABLE gray.tasks
    ADD CONSTRAINT tasks_title_length CHECK (char_length(title) <= 500),
    ADD CONSTRAINT tasks_description_length CHECK (char_length(description) <= 20000);

ALTER TABLE gray.projects
    ADD CONSTRAINT projects_name_length CHECK (char_length(name) <= 100);

ALTER TABLE gray.labels
    ADD CONSTRAINT labels_name_length CHECK (char_length(name) <= 100);

-- At most 50 live links on a task.
--
-- A CHECK sees one row, so a trigger counts the task's other live links
-- whenever a row becomes a live link of a task: an insert of a live row, an
-- update that brings a soft-deleted row back, or one that gives a live row
-- another task. Soft-deleting a link, and the ON UPDATE CASCADE that
-- carries a task's move to its links, change no task's count and are not
-- checked. It raises check_violation with the constraint name
-- task_labels_max_per_task, as a CHECK constraint would, so the server
-- reports it on the field label_ids.
--
-- Two transactions adding links to one task at once must not both count
-- the other's links as absent. So before counting, the trigger locks the
-- task's row FOR NO KEY UPDATE until the transaction ends: a second writer
-- waits for the first to commit or roll back, and then, at READ COMMITTED,
-- the isolation level of every server transaction, its count is a new
-- statement that sees what the first committed. The task's row, not an
-- advisory lock: it is the row whose links are counted, the operations
-- that change a task's labels already lock it FOR UPDATE first, which this
-- lock is part of, so they take no new lock and the order of locks cannot
-- change; and it needs no key space shared with anything else. NO KEY
-- UPDATE, not UPDATE, so it does not block the KEY SHARE lock that inserting
-- a comment or an event on the task takes for its foreign key. (At
-- REPEATABLE READ the count would read the transaction's snapshot and could
-- miss a link committed after it; at SERIALIZABLE, Postgres refuses one of
-- two such writers. The server uses neither.)
--
-- It runs as the writer, not SECURITY DEFINER, under row-level security. A
-- member of the task's project sees the task and every link of it, so for
-- any write the policies allow, the lock and the count are exact. A writer
-- who cannot see the task locks nothing and counts nothing, and the row's
-- own policy then refuses the write, so the trigger reveals nothing about
-- another user's task. gray_app may lock a task's row: SELECT ... FOR NO KEY
-- UPDATE needs UPDATE on one column of the table, which it has.
--
-- Its pinned search_path keeps a temporary relation or operator from
-- standing in for the catalog's. Nobody needs EXECUTE on it: Postgres does
-- not check that privilege when a trigger fires (TestFunctionGrants).
CREATE FUNCTION gray.check_task_label_count() RETURNS trigger
LANGUAGE plpgsql
SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    IF NEW.deleted_at IS NULL
       AND (TG_OP = 'INSERT'
            OR OLD.deleted_at IS NOT NULL
            OR OLD.task_id IS DISTINCT FROM NEW.task_id) THEN
        PERFORM 1 FROM gray.tasks WHERE id = NEW.task_id FOR NO KEY UPDATE;
        IF (SELECT count(*) FROM gray.task_labels
            WHERE task_id = NEW.task_id AND deleted_at IS NULL) >= 50 THEN
            RAISE EXCEPTION 'a task may have at most 50 labels'
                USING ERRCODE = 'check_violation',
                      CONSTRAINT = 'task_labels_max_per_task',
                      TABLE = 'task_labels',
                      SCHEMA = 'gray';
        END IF;
    END IF;
    RETURN NEW;
END
$$;

REVOKE EXECUTE ON FUNCTION gray.check_task_label_count() FROM PUBLIC;

CREATE TRIGGER check_task_label_count BEFORE INSERT OR UPDATE ON gray.task_labels
    FOR EACH ROW EXECUTE FUNCTION gray.check_task_label_count();
