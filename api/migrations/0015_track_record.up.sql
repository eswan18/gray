-- What a repeating task's track record needs that the history does not
-- keep: when the task's repeat last changed, and whether a skipped event
-- was a person's Skip or roll-forward's (track record design, section 4).
--
-- The record counts a repeating task's occurrences done, skipped and missed
-- since its repeat began, and changing how a task repeats starts a new
-- count. Nothing recorded when that was: updated_at moves on every edit.
-- And roll-forward ("Moves to the next occurrence") wrote the same skipped
-- event a person's Skip writes, though one is missed and the other skipped.
--
-- 1. gray.tasks.repeat_changed_at is when the task's repeat last changed:
--    its repeat_mode, or its rrule other than the rule's UNTIL. It is null
--    until then, so a task's count runs from created_at until its repeat
--    first changes. A BEFORE UPDATE trigger keeps it, as set_updated_at
--    keeps updated_at, and gray_app holds no grant on it, so no write path
--    can forget it or forge it. It holds now(), the start of the
--    transaction that made the change, which is that update's updated_at.
--    A one-off given a rule sets it, and so does a repeating task losing
--    its rule, harmlessly. Changing the due date, the due time, the ready
--    date or lead, the overdue mode, the title, the project or anything
--    else leaves it alone, and so does adding, moving or removing an
--    UNTIL: an end date cuts a rule short and moves none of its dates
--    before the end.
--
--    Rules are compared as text without their UNTIL part: the text
--    between semicolons, with UNTIL=... taken out wherever it stands. The
--    server stores a rule in capitals with each part once (internal/rules,
--    ValidateRule), so a change of any part is seen; a rule whose parts
--    are only reordered compares as changed, which no client of Gray's
--    does by itself. The trigger's function holds no EXECUTE grant, since
--    Postgres does not check that privilege when a trigger fires, and pins
--    its search_path.
--
-- 2. gray.task_events.rolled_forward is true for a skipped event
--    roll-forward wrote, false for an event a person's action wrote, and
--    null for an event written before this migration, which the record
--    reads from its shape (track record design, section 3.2). It has no default, so an
--    event the release before this one writes, during the deploy between
--    the migrate Job and the new server, is null too, unknown rather than
--    a person's: that release's inserts name the columns they set and
--    leave this one out. The new server sets it in every insert, which
--    needs the column's INSERT grant; it is never updated, since
--    task_events is append-only.
--
-- Both ADD COLUMNs change the catalog only: a column with no default
-- rewrites no row. The migration changes no policy, view or index.
--
-- 0. gray.tasks and gray.task_events are locked first, all at once or not
--    at all, as migration 0011 locks its tables (api/CLAUDE.md, "Traps"):
--    one LOCK ... NOWAIT, tried again every 50 ms while a request holds
--    either, for at most 30 seconds, never queued ahead of every request.
--    If it gives up, with 55P03, nothing is applied and internal/migrate
--    records version 14 again, not dirty, so that the migrate Job's retry
--    starts it over.

-- 0. Lock first, never queueing.
SET LOCAL lock_timeout = '5s';
SET LOCAL statement_timeout = '60s';
DO $$
DECLARE
    deadline timestamptz := clock_timestamp() + interval '30 seconds';
BEGIN
    LOOP
        BEGIN
            LOCK TABLE gray.tasks, gray.task_events IN ACCESS EXCLUSIVE MODE NOWAIT;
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

-- 1. When the task's repeat last changed.
ALTER TABLE gray.tasks ADD COLUMN repeat_changed_at timestamptz;

CREATE FUNCTION gray.set_repeat_changed_at() RETURNS trigger
LANGUAGE plpgsql
SET search_path = pg_catalog, pg_temp
AS $f$
BEGIN
    IF NEW.repeat_mode IS DISTINCT FROM OLD.repeat_mode
       OR btrim(regexp_replace(';' || NEW.rrule || ';', ';UNTIL=[^;]*;', ';'), ';')
          IS DISTINCT FROM btrim(regexp_replace(';' || OLD.rrule || ';', ';UNTIL=[^;]*;', ';'), ';')
    THEN
        NEW.repeat_changed_at := now();
    END IF;
    RETURN NEW;
END
$f$;

REVOKE EXECUTE ON FUNCTION gray.set_repeat_changed_at() FROM PUBLIC;

CREATE TRIGGER set_repeat_changed_at BEFORE UPDATE ON gray.tasks
    FOR EACH ROW EXECUTE FUNCTION gray.set_repeat_changed_at();

-- 2. Whether roll-forward wrote a skipped event.
ALTER TABLE gray.task_events ADD COLUMN rolled_forward boolean;
GRANT INSERT (rolled_forward) ON gray.task_events TO gray_app;
