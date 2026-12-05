-- A timed task is overdue once its due moment has passed, and stays
-- overdue: is_overdue compares instants, not wall-clock readings.
--
-- Storage stays wall-clock: due_date and due_time are a date and a time on
-- the user's clock, in the user's zone, as before. Until now
-- gray.tasks_computed decided that a timed task was overdue by comparing
-- them with the user's clock now, (now() AT TIME ZONE users.timezone), so
-- on the day a zone falls back a task due in the repeated hour was overdue
-- in the first pass, not overdue again once the clocks went back, and
-- overdue again when the second pass reached its time. Now its due moment
-- is the first instant at which the user's clock shows its due date and
-- time, and it is overdue strictly after that instant, as before: not at
-- the instant itself, and from a microsecond later. So:
--
-- - a time the clock shows once is overdue once that instant has passed;
-- - a time the clock repeats, in the hour (or half hour, or two) a zone
--   falls back, is overdue once its first occurrence has passed, and
--   stays overdue through the second pass;
-- - a time the clock skips, in the gap a zone springs forward over, has
--   no such instant, and is overdue from the moment the clock jumps past
--   it, the end of the gap, that moment included: America/Chicago's 02:30
--   on 2026-03-08 from 03:00 CDT, as before;
-- - a due time of 24:00 is the next midnight, and the task is overdue at
--   that midnight itself, because its due date is then past.
--
-- That is the reading a person keeps: a deadline has passed once the clock
-- has passed it, and it does not un-pass when the clock is set back. It is
-- not the reading Postgres gives (due_date + due_time) AT TIME ZONE zone:
-- the Postgres 18 documentation (Appendix B.2, "Handling of Invalid or
-- Ambiguous Timestamps") gives a skipped time the UTC offset in force just
-- before the change and a repeated one the offset in force just after it,
-- the later of the two instants either way. Chicago's skipped 02:30 would
-- be overdue only after 03:30 CDT, and a repeated 01:30 only after its
-- second occurrence, an hour after the clock first passed it.
--
-- So the view computes, from the due date as shown (display_due_date,
-- after bump_today) and the due time:
--
--   clock.now_local  the user's clock now, a timestamp;
--   due.at_local     the due date and time, a timestamp on the same clock;
--   due.first_at     at_local read with the UTC offset in force a day
--                    before it, an instant: for a repeated time, its first
--                    occurrence;
--
-- and a timed task is overdue when at_local is earlier than now_local, or
-- when first_at is earlier than now and the clock showed at_local at
-- first_at. The first decides every time the clock shows once, and every
-- skipped time, since the clock's reading passes a skipped time exactly at
-- the end of the gap. The second adds a repeated time's second pass, once
-- its first occurrence is past. Its check that the clock showed at_local
-- at first_at matters for a time within a day after a fall-back:
-- Chicago's 02:30 on 2026-11-01, read with the day before's CDT offset, is
-- 01:30 CST, an hour early, when the clock showed 01:30, so the second is
-- false. first_at subtracts and adds 24 hours, not a day: an instant plus
-- a day is a day of the session's calendar, and a filter's savepoint sets
-- the session's zone to the user's. It rests, as Postgres's own reading
-- does, on a zone's changes being more than a day apart; were two closer,
-- the task would be overdue late, never early, and nothing would fail.
--
-- An untimed task is overdue once the user's date is past its due date,
-- comparing dates in the user's zone, as before, and so is any task whose
-- shown due date is before today. Readiness, expiry, bumping and the shown
-- due date compare whole dates and are unchanged. A task list's and the
-- home screen's order, by shown due date and then due time, is the order
-- in which tasks become overdue, and the home screen's sections read
-- is_overdue from this view.
--
-- None of it can fail for a row the table allows. display_due_date is
-- due_date, between 1900-01-01 and 2200-12-31, or today, the date now;
-- due_time is between 00:00 and 24:00; so at_local and at_local less 24
-- hours lie within a day of those dates, and first_at within a day more:
-- thousands of years inside the range of a timestamp (4713 BC to 294276
-- AD), whose ends are the only way date + time, timestamp - interval,
-- timestamptz + interval and AT TIME ZONE can fail but an unknown zone.
-- The zone is users.timezone, which the view already reads for today,
-- NOT NULL and held by check_iana_timezone to a zone Postgres knows; AT
-- TIME ZONE takes the same zones whichever way it converts. A NULL
-- anywhere, an untimed task's at_local or a NULL zone, makes a term NULL,
-- and the coalesce makes is_overdue false, never NULL
-- (TestIsOverdueIsDefinedForEveryRowAndZone).
--
-- Only is_overdue changes. The view's columns, their names, types and
-- order, are unchanged; the clock's time_of_day, which only is_overdue
-- read, gives way to now_local, and due is a new lateral sub-query, like
-- shown. api.tasks reads is_overdue through its fence and is not replaced.
-- The view is replaced as gray_views, which holds CREATE on the schema for
-- that moment, and security_barrier is restated, since CREATE OR REPLACE
-- replaces a view's options while keeping its grants and owner.
--
-- Locks. It changes no policy and locks no table of gray, so it has no
-- lock loop, which could not take the view anyway: the migrating role may
-- not lock a view gray_views owns, and LOCK on a view locks every table
-- the view reads too, in the same mode. Replacing the view takes ACCESS
-- EXCLUSIVE on it, after ACCESS SHARE on the tables it reads, which
-- conflicts with no request's lock; so it waits behind any request reading
-- the view, and a request that arrives meanwhile waits behind it, but no
-- request can deadlock with it. The lock timeout bounds the wait at 5
-- seconds: if it ends it, with 55P03, the file, one transaction, rolls
-- back whole, its SET ROLE with it, and internal/migrate records version
-- 12 again, not dirty, so that the migrate Job's retry starts it over
-- (TestOverdueMigrationQueuesForTheView). The statement timeout is set
-- above it, as 0011 and 0012 set theirs, so that a connection's own
-- shorter one cannot end the wait first with 57014, which internal/migrate
-- leaves recorded as dirty.

SET LOCAL lock_timeout = '5s';
SET LOCAL statement_timeout = '60s';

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
        CROSS JOIN LATERAL (
            SELECT l.id, l.name FROM gray.labels l
            WHERE l.id = tl.label_id AND l.deleted_at IS NULL
            OFFSET 0
        ) l
        WHERE tl.task_id = t.id
          AND tl.deleted_at IS NULL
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
            OR due.at_local < clock.now_local
            OR (due.first_at < now()
                AND (due.first_at AT TIME ZONE u.timezone) = due.at_local)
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
        CROSS JOIN LATERAL (
            SELECT l.id, l.name FROM gray.labels l
            WHERE l.id = tl.label_id AND l.deleted_at IS NULL
            OFFSET 0
        ) l
        WHERE tl.task_id = t.id
          AND tl.deleted_at IS NULL
        ORDER BY l.name, l.id
    ) AS label_ids
FROM gray.tasks t
JOIN gray.projects p ON p.id = t.project_id
JOIN gray.users u ON u.id = gray.current_user_id()
CROSS JOIN LATERAL (
    SELECT (now() AT TIME ZONE u.timezone)::date AS today,
           now() AT TIME ZONE u.timezone AS now_local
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
CROSS JOIN LATERAL (
    SELECT shown.display_due_date + t.due_time AS at_local,
           ((shown.display_due_date + t.due_time - interval '24 hours')
               AT TIME ZONE u.timezone) + interval '24 hours' AS first_at
) AS due
WHERE t.deleted_at IS NULL
  AND p.deleted_at IS NULL;
RESET ROLE;
REVOKE CREATE ON SCHEMA gray FROM gray_views;
