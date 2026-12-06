# Gray Tasks: A Repeating Task's Track Record — Design

**Date:** 2026-12-06
**Status:** proposed, not built. The owner agreed the slice (section 1);
the decisions below are the owner's to make, each with the writer's
recommendation. Calls marked *(writer's call)* were made while writing.
The numbers in section 6 were measured on `postgres:18-alpine` with a
scratch test under the `measure` tag, not committed; the build adds it as
`internal/ops/measure_record_test.go` (section 10).

## Decisions for the owner

Each is answerable in a word. The design below follows the
recommendations; section 9 says what each alternative would change.

1. **What starts a new count?** *Recommend:* **a change of how it
   repeats**: its rule (but not an end date) or what completing does (on
   schedule, after today, from completion). Moving its date, its time,
   giving it an end date, or changing what happens when it is overdue
   does not. In one sentence: "Changing how a task repeats starts a new
   count." *Costs:* a column on `gray.tasks` and a trigger (migration
   0015, section 4). Counting anew only when *how often* changes, and not
   when the weekday does, would cost storing the rule on every event,
   because the record's arithmetic for an older date needs the rule then
   in force (section 4.1).
2. **Existing tasks: count from when they were made, or from the day this
   ships?** *Recommend:* **made**. The weeks of history production holds
   show at once. *Costs:* for a task whose repeat changed before the
   feature ships, which nothing recorded, the count mixes the old rule's
   dates with the new (section 5).
3. **Record roll-forward apart from a skip?** *Recommend:* **yes**. Today
   "Moves to the next occurrence" writes the same `skipped` event a
   person's Skip does. *Costs:* a nullable column on `gray.task_events`
   and one more column in roll-forward's insert (section 4.2). Without
   it, a roll is told from a skip by its shape and the task's present
   overdue mode, which is wrong for a task whose overdue mode changed.
4. **Does a date passed over by a late completion count as missed?** An
   "after today" task done late jumps every date up to the day it is
   done: a daily task due 29 Nov and done 6 Dec moves to 7 Dec, and 30
   Nov to 6 Dec are in no event. *Recommend:* **yes**: that task was done
   once in eight days, and the record says done 1, missed 7. *Costs:*
   nothing more; the dates follow from the rule, the due date and the day
   it was done (section 3.3).
5. **Does a skip end a streak?** *Recommend:* **yes**, so that "streak 6"
   says, without a qualifier, that it was done the last six times.
   *Costs:* a person who skips on purpose (a rest day) loses the streak.
   The other way, a skip neither ends nor adds to it, and the line needs
   "skips aside" to stay true.
6. **Which words?** *Recommend:* **counts**: a small table, Done, Skipped
   and Missed for the last 30 and 365 days (section 8.4, option A). The
   owner's "skipped 97 of the last 365 days" is true of a daily task
   only. *Costs:* none beyond the table.
7. **A strip of the last 14 occurrences as marks?** *Recommend:* **yes**:
   ✓ done, ↷ skipped, ○ missed, told apart by shape, never colour.
   *Costs:* 14 small entries in the response, and a list a screen reader
   reads as words.
8. **"Last done": under any repeat, or only since the change?**
   *Recommend:* **any**: when it was last done is a fact about the task,
   not about its rule. *Costs:* none; it reads the events the record
   reads anyway.
9. **The assistant in this slice?** *Recommend:* **yes**: `get_task`
   gains `track_record`, so that "how am I doing on X" is answered from
   the same numbers. *Costs:* the tool's description and its golden
   change; one more transaction per `get_task` of a repeating task,
   about as costly as the task's own read.

## 1. What and why

The owner wants simple tracking of repeating tasks: "you've skipped this
task 97 out of the last 365 days", or "3 of the last 30 days". The agreed
first slice: **for one repeating task, how many of its occurrences were
done, skipped and missed in the last 30 and 365 days; its current streak
and its best; and when it was last done.** On a change of schedule the
owner chose to "keep a new, separate count": the record shown is the
current repeat's, and changing the repeat starts it again.

Three principles, from the conversation that set the slice:

- Skipped (the person chose not to) and missed (it lapsed) are different
  numbers.
- Plain facts: no scores, grades, percentages or nagging.
- The counts are of occurrences, not calendar days. A weekly task has
  about four occurrences in 30 days, and "done 3 of the last 4 times" is
  the honest phrasing; "N of the last 30 days" is true only of a daily
  task.

## 2. What the history holds today

### 2.1 The task row

`gray.tasks` (`api/migrations/0002_tables.up.sql`, lines 71–116) keeps the
task's present state only: `due_date` (the current occurrence), `rrule`,
`repeat_mode`, `overdue_mode`, `completed_at` (set only for a one-off, or
when a repeating task's rule ends: server design 8.2), `created_at` and
`updated_at`, which `gray.set_updated_at()` moves on every update. It
keeps **no completion count, no "last completed at", and no record of
when its rule or modes were set**: a change of the rule moves
`updated_at` exactly as a change of the title does.

### 2.2 `gray.task_events`

The one history table (`0002_tables.up.sql`, lines 118–132; schema design
6.5):

| Column | Meaning |
|---|---|
| `task_id`, `project_id` | the task, and its project, which the policies test |
| `kind` | `completed`, `skipped`, or `reopened` (0006, lines 86–89) |
| `occurrence_date` | the due date acted on: the date it was due, not the day it was done. Null only for an undated one-off's completion or reopen |
| `occurred_at` | when it happened: the writing transaction's start, `now()` (`store/events.go`, lines 13–24). `gray_app` may not set it (0006, line 338) |
| `actor_id` | who acted; the insert policy holds it to the current user (0006, lines 154–155; 0011, lines 168–170) |
| `id`, `created_at`, `updated_at`, `deleted_at` | as every table; nothing ever sets `deleted_at` here |

- **Append-only.** `gray_app` holds `SELECT` and per-column `INSERT`
  only (0003, line 208; 0006, line 338): no `UPDATE`, no `DELETE`. An
  undo appends a `reopened` event; it deletes nothing (server design
  8.3). Nothing prunes the table: no job, no migration, no cron
  (`k8s/`'s one scheduled job is the nightly backup).
- **Row-level security.** `task_events_select` passes a row whose
  `project_id` is in the caller's live memberships, `project_id = ANY
  ((SELECT gray.member_project_ids())::uuid[])` (0011, lines 166–167);
  `task_events_insert` adds `actor_id = gray.current_user_id()`.
- **Indexes.** The primary key, and `task_events_task_id_project_id_idx`
  on `(task_id, project_id)` (0003, line 217). None on `occurred_at`.
- **Who reads it.** `GET /api/v1/tasks/{ref}/events` (`api/tasks.go`,
  lines 205–218), public, `gray:read`, newest first. The web app reads
  the newest event alone, to offer Reopen and to tell whether a retried
  complete or skip was applied (`web/src/features/task/task-actions.tsx`,
  lines 71–80; `web/src/api/history.ts`, lines 18–35); the CLI reads the
  newest after a retried complete or skip (`internal/cli/task_actions.go`,
  line 217); the assistant's `get_task` gives the last 20 with `history:
  true` (`internal/mcp/tools_read.go`, lines 195–202). Nothing shows a
  task's history as a whole.

### 2.3 What each action writes

Every action locks the task, reads its newest event, changes the row and
appends at most one event, in one transaction (`ops/task_actions.go`,
lines 16–21). Checked against the code by running each on a scratch
database, a daily task, today 6 Dec:

| What happens | Event written | `occurrence_date` | The due date after |
|---|---|---|---|
| Complete, on time or early | `completed` | the due date | by repeat mode (`rules.NextAfterCompletion`, `rules/repeat.go`, lines 259–299); `completed_at` instead when the rule has no next date |
| Complete late, **schedule** | `completed` | the old due date | the next date after it, which may still be past: due 29 Nov, completed 6 Dec, now due 30 Nov and still overdue |
| Complete late, **after today** | `completed` | the old due date | the first date after today: due 29 Nov, completed 6 Dec, now due 7 Dec. The dates between are in no event |
| Complete late, **from completion**, a plain interval | `completed` | the old due date | today plus the interval: every 14 days, due 17 Nov, completed 6 Dec, now due 20 Dec |
| Skip | `skipped` | the due date | the next date on the schedule (`ops/task_actions.go`, lines 244–296) |
| Reopen (undo a completion) | `reopened` | the restored due date | back to the completion's date. Refused unless the newest event is that completion (lines 298–352, the refusal at 332–333): **a skip cannot be undone** |
| **Moves to the next occurrence** (`bump_next`), at every task list, task read and home (`ops/roll.go`, lines 40–64; `ops/tasks.go`, line 455) | `skipped`, **the kind a person's Skip writes** (`store/events.go`, lines 45–63) | the old due date | the first date on or after today. **One event per roll, however many dates it passed**: due 29 Nov, first read 6 Dec, one `skipped` for 29 Nov, now due 6 Dec. Read every day without acting, one event a day |
| **Expires** (`expire`) | none | | unchanged. `is_expired` (0013, lines 148–153) hides the task from every list for good once its date is past, a repeating task too. It can still be completed by its reference, which logs `completed` for the old date; under the schedule repeat mode it then moves to the next date, itself past and expired |
| **Moves to today** (`bump_today`) | none | | unchanged; shown on today (0013, lines 189–197) |
| Edit: title, dates, time, rule, modes (`ops/tasks.go`, lines 476–540) | none | | as edited; `updated_at` moves |
| Move, labels, delete | none | | |

### 2.4 What the history cannot answer

Plainly:

- **When the rule or the modes changed, or what they were before.**
  Nothing records it; `updated_at` moves on every edit.
- **A roll from a skip.** Both are `skipped`, by the same person.
- **That an occurrence expired.** Nothing is written; only the task's
  present state says its current date has passed. An expired occurrence
  later revived by editing the date leaves no trace.
- **The dates a late completion jumped** (after today) **or a roll
  passed**. Not written; they follow from the rule, the due date and the
  day of the action (section 3.3).
- **A due date moved by hand.** Not written.
- **The time zone in force when an event was written.** Only the instant
  is kept; the day it fell on is read in the account's present zone.

Everything else the slice needs is there: every completion, skip and
undo, with the date it was for and when it happened, kept for ever.

## 3. Definitions

### 3.1 Occurrences and the current repeat

An **occurrence** is a date the task was due on. The **current repeat**
began at `since`: when the task was made, or when its repeat last changed
(section 4). The record counts what was done **since** then, by when it
was done: an action belongs to the current repeat when its event was
written at or after `since`. An occurrence is **settled** once it is
done, skipped or missed; the current occurrence, until something happens
to it, is **open**, whether it is due today, later or is already overdue.

The record reads dates, never times of day. `is_overdue`'s instants
(migration 0013) do not enter it: an occurrence due at 09:00 today and
not done by 10:00 is still today's, open.

### 3.2 From events to actions

The task's events, in the order they were written (`occurred_at`, then
`id`, as every reader of the history orders them):

1. A `reopened` cancels the event just before it when that is a
   `completed`, and both drop out. The server allows a reopen only when
   the newest event is the completion it undoes, so the pair is always
   adjacent. A `reopened` with no completion before it (a task created
   already completed) cancels nothing.
2. What is left are **actions**: completions and skips. Each has its
   occurrence date `d` and the day it was done, `a`: `occurred_at` in the
   account's zone, read in SQL as the views read today (section 6.2).
3. A `skipped` is a **roll** when `rolled_forward` is true; or, for an
   event written before migration 0015 (`rolled_forward` null), when the
   task's overdue mode is now `bump_next` and `d` is before `a`. Every
   other `skipped` is the person's.

### 3.3 Done, skipped, missed

Each action of the current repeat settles occurrences:

| Action | Settles `d` as | Also missed: the rule's dates, anchored at `d`, that lie |
|---|---|---|
| Completion, repeat mode **schedule** | done | none: it moves to the next date after `d` |
| Completion, **after today**, or **from completion** with a `BY` part (which behaves as after today) | done | strictly after `d` and on or before `a`: the dates `NextAfterCompletion` stepped over |
| Completion, **from completion**, a plain interval | done | none: its next date counts from the day it was done |
| Skip, by the person | skipped | none: it moves to the next date after `d` |
| Roll | missed | strictly after `d` and before `a`: the dates `FirstOnOrAfter` (`rules/repeat.go`, lines 301–334) passed |

And from the task's present state: an **expired** task's current date is
missed.

When two actions settle the same date (a skip, the date edited back, then
a completion), the later one stands. A date that both an action and a
step-over name keeps the action's outcome.

"Anchored at `d`" is the anchor the server itself uses for each of these
searches, so a weekly task whose date was moved by hand from Monday to
Tuesday is read on Tuesdays from then on, as the server moves it. The
search is the rules package's own (its `walk`, `jumpAnchor` and the
bounds of `FirstOnOrAfter`), never a second reading of the rule.

**Missed** is therefore: rolled on by "Moves to the next occurrence",
gone by "Expires", or passed over when the task was done late and its
repeat moved it past them. A task that **stays overdue** under the
schedule repeat mode never misses: each date stays owed until it is done
or skipped. **A due date moved by hand counts as nothing**: the
occurrence is the same one on another date, and is counted when it is
done, skipped or passed over there. *(writer's call; section 9.)*

### 3.4 Windows, streaks, last done

- **Last 30 days** counts the settled occurrences dated on or after today
  less 29 days, by the account's today; **last 365 days**, on or after
  today less 364. An occurrence done early, dated after today, counts
  too. When the current repeat began after a window's first date, the
  window holds every settled occurrence of the current repeat, one
  carried over from before the change included, and is called "Since 26
  Nov".
- **Streak**: the settled occurrences of the current repeat in date
  order; the current streak is how many at the end were done in a row,
  the best the longest such run. A skip ends a run (decision 5); an open
  occurrence, overdue or not, neither ends nor extends one, since it may
  still be done, and "last done" beside the streak says how long ago it
  was.
- **Last done**: the day, in the account's zone, of the newest completion
  not undone, under any repeat (decision 8). Null if it was never done.

### 3.5 The edge cases

| Case | What the record says |
|---|---|
| Done late, before it would expire | Done, for its own date. Under after today the dates it jumped are missed |
| Done early | Done, for its own date, in the windows even when that date is after today |
| Done, then undone | Nothing: the pair cancels and the date is open again |
| Done, undone, done again | Done once |
| Skipped, then "undone" | The server refuses a reopen after a skip. Editing the date back writes nothing; the skip stands until a later action on the same date replaces it |
| Due date moved by hand | Nothing (3.3) |
| A daily task ignored for a week, each overdue mode | Stays overdue, schedule: no event until the person returns, then one per date acted on: all done or skipped, none missed. Stays overdue or moves to today, after today: one completion; done 1, missed 7. From completion: done 1, missed 0, its next date counted from then. Moves to the next occurrence, read once on the eighth day: one roll; missed 7 (the roll's own date and the six between). Expires: no event, the task hidden from the next day; missed 1, its current date, and nothing after, since it no longer comes up |
| "Missed" when nothing expires | Only by a roll or a step-over. Stays overdue with the schedule repeat mode never misses |
| Migration 13's instants | Not used: dates only (3.1) |
| The account's time zone | Today is the database's, in the account's zone, as everywhere; the day an action was done is its instant in the account's present zone. A zone changed since moves old actions near midnight by a day, which can change a step-over's count by one |
| A task made 10 days ago, "last 365 days" | One row, "Since 26 Nov", never a 365-day row that pretends |
| A rule with an end (`UNTIL`) | No step-over passes the end. Once the last date is completed the task has `completed_at`; the record stays as it was, its windows still ending today |
| A roll written before migration 0015 on a task whose overdue mode has changed since | Read from its shape and the present mode, so wrong: a past roll on a task now "stays overdue" reads as a skip. Decision 3 makes this the past's limit only |
| Another member's actions (when projects are shared) | Counted: the record is the task's, not the person's |

## 4. The current repeat, and starting a new count

### 4.1 The rule

**Changing how a task repeats starts a new count**: a change of
`repeat_mode`, or of `rrule` other than adding, changing or removing its
`UNTIL`. Not a change of the due date, the due time, the ready lead, the
overdue mode, the title, the project or the labels.

Why the rule's text and the mode, and not only "how often": section 3.3
computes the dates a late completion or a roll passed from the rule and
mode in force. The record keeps only the present ones, so an action
under another rule would be measured with the wrong one: a weekly-on-
Monday task, made weekly-on-Tuesday, would find a Tuesday inside an old
Monday's late completion. `UNTIL` only cuts a rule short and moves no
date before the end, and a weekday that follows the due date (`FREQ=
WEEKLY` with no `BYDAY`) is read from each action's own date, so neither
needs a new count.

The old count is not shown (the owner's "a new, separate count"). Its
completions and skips stay in the history, and "last done" still sees
them. Showing an old repeat's record later would need its rule, which
nothing keeps once it changes.

### 4.2 Migration 0015

Two columns, a trigger and a grant. It alters two existing tables, so it
locks them first, all at once or not at all, never queueing (the rule in
`api/CLAUDE.md`, "Traps", that `TestMigrationsLockTheirTablesFirst`
holds); it changes no policy and no view.

```sql
-- 0015_track_record.up.sql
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

-- When the task's repeat last changed; null when it has not changed since
-- the task was made (or since this migration).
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

-- Whether roll-forward wrote a skipped event: null for an event written
-- before this migration, false for a person's action.
ALTER TABLE gray.task_events ADD COLUMN rolled_forward boolean;
ALTER TABLE gray.task_events ALTER COLUMN rolled_forward SET DEFAULT false;
GRANT INSERT (rolled_forward) ON gray.task_events TO gray_app;
```

- **The trigger, not the server, keeps `repeat_changed_at`**, as
  `set_updated_at` keeps `updated_at`: `gray_app` gets no grant on it, so
  no write path can forget it or forge it. It holds the transaction's
  start, equal to the edit's `updated_at`. A one-off given a rule sets
  it; so does a repeating task losing its rule, harmlessly. On insert it
  stays null: a task made repeating has `since = created_at`.
- **Rules are compared without their `UNTIL`**: the text between
  semicolons, `UNTIL=…` taken out wherever it stands. Rules are capital
  letters with each part once (`rules/validate.go`, `splitRule`), so the
  comparison is exact for every rule the server accepts; a rule written
  by other means compares as text.
- **`rolled_forward`** is added nullable, then given its default, so
  existing rows read null (unknown) and new ones false.
  `store.rollForwardSQL` inserts `true`; the task actions' insert leaves
  the default. The column is the server's, set by no request.
- Both `ALTER TABLE … ADD COLUMN`s change the catalog only (no default
  on the first, a default set after on the second); nothing is
  rewritten.

**Checked on a scratch database** at migration 14 plus this file, as the
non-superuser owner: it applied in one transaction; the schema safety
check passed as `gray_app`; a title, a due date, an `UNTIL` added, an
`UNTIL` moved first in the text, and an overdue mode changed each left
`repeat_changed_at` null or unchanged, while `INTERVAL=2` and a repeat
mode changed set it, equal to `updated_at`; `gray_app` writing it itself
was refused (42501); `gray_app` inserting `rolled_forward = true` was
accepted.

## 5. Existing data

The owner's production tasks have weeks of history. On the day this
ships:

| Number | True for existing data? |
|---|---|
| Done, in both windows | **Yes**, exactly: every completion and undo is recorded with its date |
| Skipped, for a task not on "Moves to the next occurrence" | **Yes**, exactly |
| Skipped and missed, for a task on "Moves to the next occurrence" | **Yes**, read from the roll's shape (3.2), unless the task's overdue mode has changed since a roll, or a person skipped an overdue occurrence on a page left open across midnight. Exact for events written after the migration |
| Missed by step-over (after today) and the dates a roll passed | **Yes**, computed from the rule, the mode and the day: true while the task's repeat and the account's zone are what they were |
| Missed by expiry | **Yes** for the current date, from the present state; an expiry undone by editing the date was never recorded and never will be |
| Streak and best | As true as the counts they are made of |
| Last done | **Yes**, exactly |
| Since | The day the task was made (decision 2): **true unless its repeat changed before the migration**, which nothing recorded. Such a task's count mixes its old rule's dates with the new; changing its repeat once more starts a clean count |

So, apart from a repeat or an overdue mode changed before it shipped,
every number is true on day one; the migration's two columns keep them
true through later changes.

## 6. Where it is computed, and what it costs

### 6.1 Where

In the server, on request, when a repeating task's detail opens: a new
operation, `ops.TaskRecord(ctx, user, ref)`, composed as `GetTask` is
(`ops/tasks.go`, lines 444–465), in one transaction:

1. resolve the reference (404 as for any task the caller cannot see, a
   deleted one "That task was deleted");
2. read the account's today, and roll the caller's `bump_next` tasks
   forward, as every task read does (server design 8.4);
3. the task statement and the events statement (6.2);
4. compute the record in Go: `rules.Record`, a pure function of the
   rule, the modes, the present state, the actions and today
   *(writer's call: the rules package, which already holds every search
   of a rule and may import nothing; `ops` imports it; the package table
   in `api/CLAUDE.md` is unchanged).*

A one-off is refused with `VALIDATION_ERROR` "Only a repeating task has a
track record", as `SkipTask` refuses one (`msgOnlyRepeating`).

**Not in the database.** Postgres cannot evaluate a repeat rule (schema
design 6.4), and missed and streaks need one (3.3); a view or function
would also be new surface under the policies for no gain. **No counters**
on the task: the measured cost does not need them, and a counter would
have to be decremented exactly on every reopen. **Nothing periodic**,
and nothing touches the database while the app is idle: the record is
read only inside a request.

### 6.2 The statements

The task, through `gray.tasks_computed` as every task read is
(`api/CLAUDE.md`, "Server"), with `repeat_changed_at` from `gray.tasks`
by its key, since the view does not carry it *(writer's call: the view
is left alone, so the migration replaces no view and `api.tasks` and the
wire `Task` do not change)*:

```sql
SELECT c.rrule, c.repeat_mode, c.overdue_mode, c.due_date,
       c.completed_at IS NOT NULL, c.is_expired, c.today,
       ch.at IS NOT NULL,                       -- repeat_changed
       coalesce(ch.at, c.created_at),           -- since, the instant
       (coalesce(ch.at, c.created_at) AT TIME ZONE
           (SELECT u.timezone FROM gray.users u WHERE u.id = gray.current_user_id()))::date
FROM gray.tasks_computed c
CROSS JOIN LATERAL (
    SELECT t.repeat_changed_at AS at FROM gray.tasks t WHERE t.id = c.id OFFSET 0
) AS ch
WHERE c.id = $1
```

The column is looked up by the task's key in a sub-query that cannot be
flattened into a join, the house form (`api/CLAUDE.md`, "Traps", "A
task's labels are looked up one link at a time"). The statement measured
in 6.3 read it by a scalar sub-select instead, with the same index
scans.

Its events, every one, since "last done" reaches past the current
repeat; the day each was done is read in SQL, in the account's zone, as
the views read today, so that Go and SQL never disagree about a date
(server design 8):

```sql
SELECT e.kind, e.occurrence_date,
       (e.occurred_at AT TIME ZONE
           (SELECT u.timezone FROM gray.users u WHERE u.id = gray.current_user_id()))::date,
       e.occurred_at, e.rolled_forward
FROM gray.task_events e
WHERE e.task_id = $1 AND e.deleted_at IS NULL
ORDER BY e.occurred_at, e.id
```

The policy adds `project_id = ANY (the caller's memberships)`, so another
user's events are never read, let alone counted: the task's id finds
only its own events, and a task the caller cannot see was already
refused in step 1.

### 6.3 Measured

On `postgres:18-alpine` (Docker on a laptop, OrbStack), the database
migrated to 14 with section 4.2 applied, through a pool opened by
`db.Open` (every transaction's first statement: sequential scans and JIT
off), `GOMAXPROCS=1`, the container held to one CPU and then to a
quarter of one with `docker update --cpus`. Seeded first, another user's
daily task with **20,000 events**; then the caller's daily task with
**2,000 events** over five and a half years (completions, skips every
tenth day, a gap every 23rd, a completion undone and redone every 37th),
and 30 other tasks with 20 events each: 22,610 events, 40 tasks.

| | Un-analyzed | Analyzed |
|---|---|---|
| Events statement: plan | Bitmap Index Scan on `task_events_task_id_project_id_idx`, condition `task_id = $1 AND project_id = ANY (InitPlan)`; quicksort of 2,000 rows, 188 kB | the same |
| Rows and index entries of `task_events` read | 4,000 (the task's 2,000, each by index and heap); none of the other user's | the same |
| Events statement, one `EXPLAIN ANALYZE` | 0.64 ms | 2.2 ms |
| The other user's task id, as the caller | 0 rows read: the policy's array is in the index condition | the same |
| Task statement: plan | index scans by key on `tasks_project_id_id_idx`, `projects`, `users` | the same |
| Task and events statements, one transaction, median of 41, 1 CPU | 3.06 ms | 4.40 ms |
| The same at 0.25 CPU | 6.17 ms | 8.72 ms |
| `GetTask` through `ops`, for scale: what opening the panel costs already, 1 CPU | 2.69 ms | 2.66 ms |
| The same at 0.25 CPU | 3.28 ms | 7.16 ms |

The Go side, a prototype of 3.3 at one CPU: **one walk of the rule per
stretch of the series**, merged with the actions in date order and begun
again only where an action's date is off the current walk, took 0.88 ms
for 2,000 daily completions each a day late over 4,000 days, and 2.57 ms
for 2,000 weekly-on-Monday completions each eight days late over 38
years. A search per action instead, as the server's own functions are
shaped, took 42 to 52 ms for the same, so the build walks once
(section 10). Each walk is bounded as roll-forward's search is, at
20,000 occurrences.

So the record of a task with years of daily history costs under 10 ms
at one CPU and under 20 ms at a quarter of one, the resolve and roll
included, once when its detail opens and again after it changes; a task
with tens of events costs about what `GetTask` does, 2 to 3 ms at one
CPU: the same resolve and roll, and two small statements.

### 6.4 Indexes

None new. `(task_id, project_id)` bounds the read to the task's own rows
in both statistics states, as the plan tests require of every scan (an
index bounded by an equality on its leading column). An index on
`(task_id, occurred_at)` would save the sort, 188 kB at 2,000 events;
not worth a migration's lock and an index to maintain on every action.

## 7. The API

A new public route, since the CLI may not call `/api/internal` (server
design 7.4): **`GET /api/v1/tasks/{ref}/record`**, a `user` route,
`gray:read` for a bearer, no query string, answering `TrackRecord`.
Additive: no existing type or route changes. `GET /tasks/{ref}` stays as
it is *(writer's call: a task on the wire is one shape everywhere, every
column of `gray.tasks_computed` but `today` (server design 7.3), and the
web app re-reads a task after every change, which would pay for a
record each time)*.

```go
// TrackRecord is GET /tasks/{ref}/record: how a repeating task's
// occurrences went under its current repeat (track record design).
type TrackRecord struct {
	TaskID uuid.UUID `json:"task_id"`
	// Today is the account's today, which the windows end on.
	Today Date `json:"today"`
	// Since is the day, in the account's zone, the current repeat began:
	// the task was made, or its repeat last changed.
	Since Date `json:"since"`
	// RepeatChanged is true when Since is a change of the repeat.
	RepeatChanged bool         `json:"repeat_changed"`
	Last30        RecordWindow `json:"last_30_days"`
	Last365       RecordWindow `json:"last_365_days"`
	// Streak is how many of its latest settled occurrences were done in
	// a row; BestStreak the longest such run since Since.
	Streak     int `json:"streak"`
	BestStreak int `json:"best_streak"`
	// LastDone is the day, in the account's zone, of its newest
	// completion not undone, under any repeat; null if never.
	LastDone *Date `json:"last_done"`
	// Recent is its last 14 settled occurrences, oldest first.
	Recent []RecordMark `json:"recent"`
}

// RecordWindow counts the current repeat's settled occurrences: those
// dated on or after From, or all of them when From is Since.
type RecordWindow struct {
	// From is today less 29 (or 364) days; or Since when that is later,
	// and the window then holds every occurrence of the current repeat.
	From    Date `json:"from"`
	Done    int  `json:"done"`
	Skipped int  `json:"skipped"`
	Missed  int  `json:"missed"`
}

// RecordMark is one settled occurrence: its date and "done", "skipped"
// or "missed".
type RecordMark struct {
	On      Date   `json:"on"`
	Outcome string `json:"outcome"`
}
```

For example, a daily task made two years ago:

```json
{"task_id": "…", "today": "2026-12-06", "since": "2024-11-30", "repeat_changed": false,
 "last_30_days":  {"from": "2026-11-07", "done": 26,  "skipped": 2,  "missed": 2},
 "last_365_days": {"from": "2025-12-07", "done": 318, "skipped": 25, "missed": 22},
 "streak": 6, "best_streak": 41, "last_done": "2026-12-06",
 "recent": [{"on": "2026-11-23", "outcome": "done"}, …]}
```

Every member is present, `recent` is `[]` when empty, and the three
structs go in `wire.Types()`, so `make types` writes them into the web
app's types. Refusals: `NOT_FOUND` as for the task; `VALIDATION_ERROR`
for a one-off.

## 8. Where it shows

### 8.1 The web app: the task's detail

A **Track record** block in the desktop panel and the phone's sheet, for
a repeating task only, between the fields and the comments
(`task-view.tsx`, lines 89–103), as a piece the host supplies like the
comments. It is a `section` labelled by its heading, "Track record", in
the comments' heading style (small, semibold, spaced capitals, muted).
Its data is a query under the task's own key, `[...keys.task(id),
"record"]`, as the newest event's is (`task-actions.tsx`, lines 25–32),
so every read of the task again reads it again, and it is asked for only
when the task repeats, and only once the panel's own read of the task
has answered, never beside it, so that opening a task holds no more of
the person's four request slots at once (`api/CLAUDE.md`, "Server") than
it does today. While it loads, the block holds its place with
"Loading…" in muted text; a failure says "The track record could not be
loaded" and nothing else in the panel is affected.

Its content, for a daily task made two years ago:

```
TRACK RECORD
                    Done   Skipped   Missed
  Last 30 days        26         2        2
  Last 365 days      318        25       22

  ✓ ✓ ✓ ↷ ✓ ✓ ✓ ○ ✓ ✓ ✓ ✓ ✓ ✓
  Streak 6 · best 41 · last done Today
```

A weekly task (every Saturday) made on 26 Jun, which the 365-day window
would pretend to cover:

```
TRACK RECORD
                    Done   Skipped   Missed
  Last 30 days         3         1        1
  Since 26 Jun        19         3        2

  ✓ ✓ ↷ ✓ ✓ ✓ ✓ ✓ ✓ ○ ↷ ✓ ✓ ✓
  Streak 3 · best 9 · last done Sat 5 Dec
```

A daily task made "every weekday", after today, on Sunday 30 Nov; done a
day late on Tuesday, it jumped Tuesday:

```
TRACK RECORD
  Counted since its repeat changed on Sun 30 Nov.
                    Done   Skipped   Missed
  Since 30 Nov         4         0        1

  ✓ ○ ✓ ✓ ✓
  Streak 3 · best 3 · last done Fri 5 Dec
```

- **The table** is a real `table`: column headers Done, Skipped, Missed
  (`th scope="col"`), each row's label a row header ("Last 30 days";
  "Since 26 Nov" when the window starts at `since`). The 365-day row is
  left out when its `from` equals the 30-day row's. Numbers are right
  aligned, tabular figures, `0` written as `0`. A screen reader reads
  "Last 30 days, Done, 26".
- **A note above the table** when the repeat changed within the last 365
  days: "Counted since its repeat changed on Sun 30 Nov." Dates are the
  panel's own (`dateText`: "Today", "Sun 30 Nov", "27 Nov 2025" in
  another year).
- **The strip** (decision 7): the last 14 settled occurrences, oldest
  first, as lucide icons in the text colour, `Check` for done,
  `CornerUpRight` for skipped (the CLI's skip mark, ↷, drawn) and a hollow
  `Circle` for missed, at 14 px with 4 px between: shapes alone tell
  them apart, in both themes, with no colour carrying meaning. It is a
  list whose items are hidden icons with visually hidden words, read as
  "Last 14 times, oldest first: Sun 23 Nov, done; …".
- **The line**: "Streak 6 · best 41 · last done Today". With nothing done
  under the current repeat, "Not done since its repeat changed · last
  done Thu 4 Dec", or "Not done yet".
- **Nothing settled yet**: "Nothing yet. First due Mon 8 Dec." After a
  change: "Nothing yet since its repeat changed on Fri 5 Dec.", and the
  last done when there is one.
- **A one-off task**: no block, and no request.

On a phone the table's four columns fit the sheet at 320 px; the labels
column takes the "Last 365 days" width and the numbers share the rest.
No colour, no percentages, no praise or reproach.

### 8.2 The CLI: `gray show`

For a repeating task, `gray show` makes one more request after the task's
(`GET /tasks/{ref}/record`, only when the task repeats) and prints a
section after the key–value lines, as it prints the description:

```
  Track record
    Last 30 days    26 done, 2 skipped, 2 missed
    Last 365 days  318 done, 25 skipped, 22 missed
    Streak          6, best 41
    Last done       today (2026-12-06)
```

"Since 2026-11-30" replaces a window's label as on the web, with "Counted
since its repeat changed on 2026-11-30." above; dates are `DueLabel`'s,
as the Due line's. The strip is the web's only: ↷ is one column, but ○
is of East Asian ambiguous width, which the CLI's marks avoid. `gray
show --json` prints the task as the server sent it with one more member,
`track_record`: the server's record as it is, or null for a one-off.
That is the one place `--json` joins two of the server's answers; every
member a script reads today is where it was. A record that cannot be
read fails the command as any failed request does (exit status 1, the
error on standard error); in text the task is printed first, while
`--json` prints nothing, so that a script never mistakes a missing record
for a one-off's null.

### 8.3 The assistant: `get_task`

In this slice (decision 9). `get_task`'s output gains `track_record`:
the record as the API gives it, or null for a one-off, from
`ops.TaskRecord` in a transaction of its own, as the tool's comments and
history are read. Its description gains, after the history:

> For a repeating task, track_record: how its occurrences went under its
> current repeat, counted from since (when it was made or its repeat
> last changed): done, skipped (the person chose Skip) and missed (it
> passed without being done or skipped: rolled on, expired, or jumped
> when done late) in the last 30 and 365 days, its streak of done in a
> row and its best, and the day it was last done. Null for a one-off.

### 8.4 The words

Three ways to say the same counts, each tried on a daily task, a weekly
one and one every 14 days from completion:

- **A. Counts** (recommended): "Last 30 days: done 26, skipped 2, missed
  2"; "Last 30 days: done 3, skipped 1, missed 0"; "Last 365 days: done
  21, skipped 1, missed 0". True for every schedule, and the table above
  is this.
- **B. Times**: "Done 26 of the last 30 times; skipped 2, missed 2";
  "Done 3 of the last 4 times; skipped 1"; "Done 21 of the last 22
  times; skipped 1". True for every schedule, closest to the owner's own
  phrase; the "times" are the occurrences settled in the window. A good
  sentence for the assistant to use, and the alternative if the owner
  prefers prose in the panel.
- **C. Days** (the owner's): "Skipped 2 of the last 30 days". True of a
  daily task only: a weekly task skipped once is not "skipped 1 of the
  last 30 days" in any sense a reader takes it. Not recommended.

## 9. Approaches considered

- **Missed by the schedule's dates rather than by what happened.** Count
  every date the rule gives in a window, and call missed whatever no
  action settled. It would match "N of the last 30 days" for a daily
  task, but it cannot tell a date moved by hand from a lapse: a weekly
  task moved from Monday to Wednesday would show this Monday missed
  beside Wednesday done, two occurrences for one week. A false "missed"
  is worse than an uncounted date, so the record counts only what the
  app did (3.3).
- **Recording a change of repeat as an event** (a new kind). It would
  show in the history, but the newest event after an edit would no
  longer be the completion, so a reopen refused today with `CONFLICT`
  ("edited after it was completed") would be refused with "Nothing to
  undo"; edits would need the event-order guard; every reader of event
  kinds would meet a new one. A column the trigger keeps changes none of
  that.
- **Setting `repeat_changed_at` in Go.** One more column grant, and a
  write path that forgets it is wrong silently; the trigger cannot be
  bypassed.
- **A new event kind for a roll** (`rolled`). Truer in the public
  history, which shows a roll as a skip today; but it changes what
  `GET /events` and `get_task`'s history say to every client, and the
  designs of both. Left to a later slice; the column answers the
  record's need without it.
- **Telling rolls apart by shape alone, with no column.** Wrong for any
  task whose overdue mode changes; acceptable only for the past
  (decision 3).
- **Only "how often" starts a new count.** Needs the rule in force at
  each event: two columns on every event, written by every action (4.1).
- **The record as a field of `GET /tasks/{ref}`,** or on the wire `Task`.
  Every read of a task, the web app's after each change among them,
  would pay for it, and the `Task` would no longer be one shape.
- **An internal route.** The CLI may not call one.
- **Counters on the task.** Not needed at the measured cost, and they
  would have to be kept exact through every reopen and every rule
  change.

## 10. Tests

- **`rules.Record`, by table**: on time, early and late under each
  repeat mode; done, undone; done, undone, done; skip; skip then the same
  date done; a roll marked; a roll unmarked on a task now `bump_next`,
  and an unmarked skip of an overdue date on a task that stays overdue
  (a skip); after today's step-over, from completion with and without a
  `BY` part; a step-over that meets `UNTIL`; an expired current date; an
  open overdue date (counted nowhere, the streak unchanged); a date moved
  by hand (nothing); windows clipped by `since`; an early completion
  dated after today; last done across a change of repeat; a skip ending
  a streak; best streak; the 14 marks. Each of 3.5's rows is a case.
- **Against the naive reference**: the step-over and roll dates equal
  `refEval`'s day-by-day walk for every shape in `refShapes` and each
  repeat mode, and `FuzzRepeatRule` gains the comparison for random
  rules, `d` and `a`. The reference stays independent (`api/CLAUDE.md`,
  "Tests").
- **The one walk**: equals a search per action on every case above and
  under the fuzzer, so the speed-up changes no answer.
- **Through `ops`, on a database**: the record after real completions,
  skips, reopens, rolls and expiry; after `UpdateTask` changes the rule,
  the mode, the `UNTIL`, the date, the time, the overdue mode, the
  title; after a move; a one-off refused; a deleted task and another
  user's task `NOT_FOUND`; another user's events, on a task beside the
  caller's, never counted.
- **The migration**: `TestMigrationsLockTheirTablesFirst`,
  `TestMigrationsAreOneTransaction` and the safety check pass; the
  trigger sets `repeat_changed_at` exactly when 4.1 says, to
  `updated_at`; `gray_app` can neither insert nor update it; its
  `INSERT` grants on `task_events` gain `rolled_forward` and nothing
  else (the grant tests); `TestFunctionGrants` knows the new trigger
  function, which holds no `EXECUTE`; events written at version 14 read
  `rolled_forward` null after it; roll-forward's events carry `true` and
  the task actions' `false`.
- **Plans**: the request goes in `everyRequest` and its two statements in
  `shapeRequests`, so `TestEveryStatementReadsOnlyTheCallersRows` and
  `TestRequestsReadOnlyTheCallersRows` hold them to index scans bounded
  by the caller's rows, in both statistics states, beside another user's
  14,000 tasks.
- **The route**: `TestTheRouteTableIsExactly`, the query string refused,
  the scope, the fake API's route (`TestFakeAPIRoutesExistOnTheServer`),
  `make types-check`.
- **The CLI**: `gray show` goldens for a repeating task (both windows,
  one "Since" row, a change of repeat, nothing yet) and a one-off, which
  makes no second request; `--json` with `track_record` and with null;
  the record's failure; the README and help examples run.
- **The assistant**: the description is this design's word for word, the
  tools golden, `get_task` of a repeating task and of a one-off, and the
  log line's shape.
- **The web app**: the block's words in each state of 8.1; the table's
  headers; the strip's spoken words; no block and no request for a
  one-off; in the end-to-end suite, completing a repeating task in the
  panel moves Done up by one.
- **A measurement by hand**, `internal/ops/measure_record_test.go`
  (`measure` tag): section 6.3's seed and table, at one CPU and a
  quarter.

## 11. Documents the build changes

The schema design (6.3, `repeat_changed_at`; 6.5, `rolled_forward`), the
server design (7.2's table, 7.3's "History", 8.4's event), the CLI
design (`gray show` and `--json`), the web design (the task's detail),
the MCP design (`get_task`), and `api/CLAUDE.md`'s rules on the
trigger-kept column and `gray_app`'s insert grants on `task_events`.

## 12. Not in this slice

Account-wide or project-wide insights, time-of-day and weekday patterns,
charts, "done late" counts, a history screen, and showing a past
repeat's record are left out; so are recording edits, moves and expiries
as events, and a public `rolled` event kind.
