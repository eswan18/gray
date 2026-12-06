# Gray Tasks: A Repeating Task's Track Record — Design

**Date:** 2026-12-06
**Status:** built for the command-line client: the database (migration
0015), the server's route and `gray show`. The web app's task panel and
the assistant's `get_task` come later, once the owner has used it in the
CLI (section 12). Calls marked *(writer's call)* were made while
designing or building. The numbers in section 6.3 are measured by
`internal/ops/measure_record_test.go` (`measure` tag).

## Decisions

1. **What starts a new count:** a change of how the task repeats, its
   rule (but not an end date) or its repeat mode (on schedule, after
   today, from completion). Moving its date or time, giving it an end
   date, or changing what happens when it is overdue does not. In one
   sentence: "Changing how a task repeats starts a new count." It costs a
   column on `gray.tasks` and a trigger (section 4).
2. **Existing tasks count from when they were made.** The history
   production holds shows at once. For a task whose repeat changed before
   migration 0015, which nothing recorded, the count mixes the old rule's
   dates with the new (section 5).
3. **Roll-forward is recorded apart from a skip** from migration 0015 on:
   `task_events.rolled_forward`. An event from before it is read from its
   shape and the task's present overdue mode (section 3.2).
4. **A date passed over by a late completion counts as missed.** An
   "after today" task done late jumps every date up to the day it is
   done: a daily task due 29 Nov and done 6 Dec moves to 7 Dec, and the
   record says done 1, missed 7.
5. **No streaks** (the owner's decision): no current or best run of
   completions, anywhere. The record is counts, a strip of marks and the
   day last done.
6. **Counts:** a small table, Done, Skipped and Missed for the last 30 and
   the last 365 days, the 365-day row called "Since <date>" when the count
   is younger (section 8.3, option A).
7. **A strip of the last 14 occurrences**, oldest first, as marks: ✓ done,
   ↷ skipped, ◦ missed, told apart by shape, never by colour alone, with a
   one-line legend under it every time.
8. **"Last done" covers the task's whole life**, under any repeat: when it
   was last done is a fact about the task, not about its rule.
9. **The command line first** (the owner's decision): this slice changes
   `gray show` only; the web app's panel and the assistant's `get_task`
   wait until the owner has used it. The route is public (`/api/v1`),
   since the CLI may not call `/api/internal`.
10. **The first line says when and why the count began:** "Counts since
   Jun 26, when this task was created." or "Counts since Nov 30, when this
   task was changed to repeat every weekday (after-today).", with the
   CLI's own dates and the words of the task's Repeats line (section 8.1).

## 1. What and why

The owner wants simple tracking of repeating tasks: "you've skipped this
task 97 out of the last 365 days", or "3 of the last 30 days". The slice:
**for one repeating task, how many of its occurrences were done, skipped
and missed in the last 30 and 365 days; its last 14 occurrences; and when
it was last done.** On a change of schedule the owner chose to "keep a
new, separate count": the record shown is the current repeat's, and
changing the repeat starts it again.

Three principles, from the conversation that set the slice:

- Skipped (the person chose not to) and missed (it lapsed) are different
  numbers.
- Plain facts: no scores, grades, percentages, streaks or nagging.
- The counts are of occurrences, not calendar days. A weekly task has
  about four occurrences in 30 days, and "done 3 of the last 4 times" is
  the honest phrasing; "N of the last 30 days" is true only of a daily
  task.

## 2. What the history holds

### 2.1 The task row

`gray.tasks` (`api/migrations/0002_tables.up.sql`, lines 71–116) keeps the
task's present state: `due_date` (the current occurrence), `rrule`,
`repeat_mode`, `overdue_mode`, `completed_at` (set only for a one-off, or
when a repeating task's rule ends: server design 8.2), `created_at` and
`updated_at`, which `gray.set_updated_at()` moves on every update. It
keeps no completion count and no "last completed at". Since migration
0015 it keeps `repeat_changed_at`, when how it repeats last changed
(section 4); before it, a change of the rule moved `updated_at` exactly as
a change of the title did, and nothing else.

### 2.2 `gray.task_events`

The one history table (`0002_tables.up.sql`, lines 118–132; schema design
6.5):

| Column | Meaning |
|---|---|
| `task_id`, `project_id` | the task, and its project, which the policies test |
| `kind` | `completed`, `skipped`, or `reopened` (0006, lines 86–89) |
| `occurrence_date` | the due date acted on: the date it was due, not the day it was done. Null only for an undated one-off's completion or reopen |
| `occurred_at` | when it happened: the writing transaction's start, `now()` (`store/events.go`). `gray_app` may not set it (0006, line 338) |
| `actor_id` | who acted; the insert policy holds it to the current user (0006, lines 154–155; 0011, lines 168–170) |
| `rolled_forward` | migration 0015: `true` for a skip roll-forward wrote, `false` for an event a person's action wrote, null for one written before the migration or by a release that does not know the column |
| `id`, `created_at`, `updated_at`, `deleted_at` | as every table; nothing ever sets `deleted_at` here |

- **Append-only.** `gray_app` holds `SELECT` and per-column `INSERT`
  only (0003, line 208; 0006, line 338; 0015): no `UPDATE`, no `DELETE`.
  An undo appends a `reopened` event; it deletes nothing (server design
  8.3). Nothing prunes the table: no job, no migration, no cron
  (`k8s/`'s one scheduled job is the nightly backup).
- **Row-level security.** `task_events_select` passes a row whose
  `project_id` is in the caller's live memberships, `project_id = ANY
  ((SELECT gray.member_project_ids())::uuid[])` (0011, lines 166–167);
  `task_events_insert` adds `actor_id = gray.current_user_id()`.
- **Indexes.** The primary key, and `task_events_task_id_project_id_idx`
  on `(task_id, project_id)` (0003, line 217). None on `occurred_at`.
- **Who reads it.** `GET /api/v1/tasks/{ref}/events`, public, `gray:read`,
  newest first; the web app reads the newest event alone, to offer Reopen
  and to tell whether a retried complete or skip was applied; the CLI
  reads the newest after a retried complete or skip; the assistant's
  `get_task` gives the last 20 with `history: true`. And `GET
  /api/v1/tasks/{ref}/record`, the track record, which reads them all
  (section 6).

### 2.3 What each action writes

Every action locks the task, reads its newest event, changes the row and
appends at most one event, in one transaction (`ops/task_actions.go`). For
a daily task, today 6 Dec:

| What happens | Event written | `occurrence_date` | The due date after |
|---|---|---|---|
| Complete, on time or early | `completed` | the due date | by repeat mode (`rules.NextAfterCompletion`); `completed_at` instead when the rule has no next date |
| Complete late, **schedule** | `completed` | the old due date | the next date after it, which may still be past: due 29 Nov, completed 6 Dec, now due 30 Nov and still overdue |
| Complete late, **after today** | `completed` | the old due date | the first date after today: due 29 Nov, completed 6 Dec, now due 7 Dec. The dates between are in no event |
| Complete late, **from completion**, a plain interval | `completed` | the old due date | today plus the interval: every 14 days, due 17 Nov, completed 6 Dec, now due 20 Dec |
| Skip | `skipped`, `rolled_forward` false | the due date | the next date on the schedule |
| Reopen (undo a completion) | `reopened` | the restored due date | back to the completion's date. Refused unless the newest event is that completion: **a skip cannot be undone** |
| **Moves to the next occurrence** (`bump_next`), at every task list, task read, home and track record (`ops/roll.go`) | `skipped`, `rolled_forward` true (`store/events.go`, `rollForwardSQL`) | the old due date | the first date on or after today. **One event per roll, however many dates it passed**: due 29 Nov, first read 6 Dec, one `skipped` for 29 Nov, now due 6 Dec. Read every day without acting, one event a day |
| **Expires** (`expire`) | none | | unchanged. `is_expired` (0013) hides the task from every list for good once its date is past, a repeating task too. It can still be completed by its reference, which logs `completed` for the old date; under the schedule repeat mode it then moves to the next date, itself past and expired |
| **Moves to today** (`bump_today`) | none | | unchanged; shown on today (0013) |
| Edit: title, dates, time, rule, modes (`ops/tasks.go`) | none | | as edited; `updated_at` moves, and `repeat_changed_at` when the rule other than its end date, or the repeat mode, changed |
| Move, labels, delete | none | | |

### 2.4 What the history cannot answer

- **What the rule or the modes were before they changed.** Only when the
  repeat last changed is kept, from migration 0015 on.
- **A roll from a skip, before migration 0015.** Both were `skipped`, by
  the same person; such an event's `rolled_forward` is null.
- **That an occurrence expired.** Nothing is written; only the task's
  present state says its current date has passed. An expired occurrence
  later revived by editing the date leaves no trace.
- **The dates a late completion jumped** (after today) **or a roll
  passed**. Not written; they follow from the rule, the due date and the
  day of the action (section 3.3).
- **A due date moved by hand.** Not written.
- **The time zone in force when an event was written.** Only the instant
  is kept; the day it fell on is read in the account's present zone.

Everything else the record needs is there: every completion, skip and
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
   adjacent. A `reopened` after anything else cancels nothing.
2. What is left are **actions**: completions and skips. Each has its
   occurrence date `d` and the day it was done, `a`: `occurred_at` in the
   account's zone, read in SQL as the views read today (section 6.2).
3. A `skipped` is a **roll** when `rolled_forward` is true; or, for an
   event whose `rolled_forward` is null, when the task's overdue mode is
   now `bump_next` and `d` is before `a`. Every other `skipped` is the
   person's.

### 3.3 Done, skipped, missed

Each action of the current repeat settles occurrences:

| Action | Settles `d` as | Also missed: the rule's dates, anchored at `d`, that lie |
|---|---|---|
| Completion, repeat mode **schedule** | done | none: it moves to the next date after `d` |
| Completion, **after today**, or **from completion** with a `BY` part (which behaves as after today) | done | strictly after `d` and on or before `a`: the dates `NextAfterCompletion` stepped over |
| Completion, **from completion**, a plain interval | done | none: its next date counts from the day it was done |
| Skip, by the person | skipped | none: it moves to the next date after `d` |
| Roll | missed | strictly after `d` and before `a`: the dates `FirstOnOrAfter` passed |

And from the task's present state: an **expired** task's current date is
missed.

The dates the app passed over, and an expired date, count only from the
day the count began *(writer's call, made while building)*: a date from
before the task existed, or before its repeat changed, which the present
rule cannot speak for, is never called missed. A task made today with a
due date three weeks ago, done late today after today, is done once and
missed today alone, not 21 times. An action's own date counts whatever it
is: an occurrence due before the repeat changed and done after is the
current repeat's.

When two actions settle the same date (a skip, the date edited back, then
a completion), the later one stands. A date that both an action and a
step-over name keeps the action's outcome.

"Anchored at `d`" is the anchor the server itself uses for each of these
searches, so a weekly task whose date was moved by hand from Monday to
Tuesday is read on Tuesdays from then on, as the server moves it. The
search is the rules package's own (its library walk, `jumpAnchor` and the
rule's end), never a second reading of the rule.

**Missed** is therefore: rolled on by "Moves to the next occurrence",
gone by "Expires", or passed over when the task was done late and its
repeat moved it past them. A task that **stays overdue** under the
schedule repeat mode never misses: each date stays owed until it is done
or skipped. **A due date moved by hand counts as nothing**: the
occurrence is the same one on another date, and is counted when it is
done, skipped or passed over there. *(writer's call; section 9.)*

### 3.4 Windows and last done

- **Last 30 days** counts the settled occurrences dated on or after today
  less 29 days, by the account's today; **last 365 days**, on or after
  today less 364. An occurrence done early, dated after today, counts
  too. When the current repeat began on or after a window's first date,
  the window holds every settled occurrence of the current repeat, one
  carried over from before the change included, and is called "Since 26
  Nov".
- **Recent**: the last 14 settled occurrences of the current repeat, by
  date, oldest first.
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
| A task made with a due date already past | The dates before it was made are never missed (3.3) |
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

Two columns, a trigger and a grant (`api/migrations/0015_track_record.up.sql`).
It alters two existing tables, so it locks them first, all at once or not
at all, never queueing (the rule in `api/CLAUDE.md`, "Traps", that
`TestMigrationsLockTheirTablesFirst` holds); it changes no policy, view or
index.

```sql
SET LOCAL lock_timeout = '5s';
SET LOCAL statement_timeout = '60s';
DO $$ ... LOCK TABLE gray.tasks, gray.task_events IN ACCESS EXCLUSIVE MODE NOWAIT ... $$;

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

ALTER TABLE gray.task_events ADD COLUMN rolled_forward boolean;
GRANT INSERT (rolled_forward) ON gray.task_events TO gray_app;
```

- **The trigger, not the server, keeps `repeat_changed_at`**, as
  `set_updated_at` keeps `updated_at`: `gray_app` gets no grant on it, so
  no write path can forget it or forge it. It holds the transaction's
  start, equal to the edit's `updated_at`. A one-off given a rule sets
  it; so does a repeating task losing its rule, harmlessly. On insert it
  stays null: a task made repeating has `since = created_at`.
- **Rules are compared without their `UNTIL`**: the text between
  semicolons, `UNTIL=…` taken out wherever it stands. The server stores
  rules in capitals with each part once (`rules/validate.go`,
  `splitRule`), so a change of any part is seen; a rule whose parts are
  only reordered compares as changed, which no client of Gray's does by
  itself, since each writes a rule in its own fixed order.
- **`rolled_forward` has no default** *(writer's call, made while
  building)*: existing rows read null, and so does any event the release
  before writes between the migrate Job and the new server, since its
  inserts name the columns they set. With a default of false those would
  read as a person's skips; null is read from the event's shape (3.2).
  The new server names the column in both of its inserts:
  `store.rollForwardSQL` writes true, the task actions' `addEventSQL`
  false. The column is the server's, set by no request.
- Both `ALTER TABLE … ADD COLUMN`s change the catalog only; nothing is
  rewritten.
- **Deploying.** The migrate Job runs before the new server, and the
  release before it keeps serving meanwhile, unchanged: it reads no new
  column, its edits move `repeat_changed_at` through the trigger, and its
  events' `rolled_forward` is null (`TestTrackRecordMigrationKeepsWhatIsThere`
  runs the release before's own statements after the migration). The
  runbook's "Migration 15: track record" says how to tell it applied.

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
| Last done | **Yes**, exactly |
| Since | The day the task was made (decision 2): **true unless its repeat changed before the migration**, which nothing recorded. Such a task's count mixes its old rule's dates with the new; changing its repeat once more starts a clean count |

So, apart from a repeat or an overdue mode changed before it shipped,
every number is true on day one; the migration's two columns keep them
true through later changes.

## 6. Where it is computed, and what it costs

### 6.1 Where

In the server, on request: `ops.TaskRecord(ctx, user, ref)`, composed as
`GetTask` is, in one transaction:

1. resolve the reference (404 as for any task the caller cannot see, a
   deleted one "That task was deleted");
2. read the account's today, and roll the caller's `bump_next` tasks
   forward, as every task read does (server design 8.4);
3. the task statement and the events statement (6.2);
4. count in Go: `rules.Record`, a pure function of the rule, the modes,
   the present state, the events and today *(writer's call: the rules
   package, which already holds every search of a rule and may import
   nothing; `ops` imports it; the package table in `api/CLAUDE.md` is
   unchanged)*.

A one-off is refused with `VALIDATION_ERROR` "Only a repeating task has a
track record", as `SkipTask` refuses one; a stored rule the rules package
cannot read is refused as the actions refuse it. A count that fails in Go
is `UNKNOWN_ERROR`, logged with the task's id alone.

**Not in the database.** Postgres cannot evaluate a repeat rule (schema
design 6.4), and missed needs one (3.3); a view or function would also be
new surface under the policies for no gain. **No counters** on the task:
the measured cost does not need them, and a counter would have to be
decremented exactly on every reopen. **Nothing periodic**, and nothing
touches the database while the app is idle: the record is read only
inside a request.

**One walk of the rule.** The dates passed over are found by walking the
rule's occurrences, once for each run of actions anchored on one series:
the spans are taken in order of their anchors, and one anchored on a date
the current walk has read is answered from it, since a rule anchored at
one of its own occurrences has the same occurrences from there on (the
argument of `jumpAnchor`). A span anchored off the walk, as after a due
date moved by hand, begins a walk of its own, which starts at the span
by `jumpAnchor`. Each walk reads at most 20,000 occurrences, as
roll-forward's search does. A search per action instead constructs the
library's rule each time, about 20 µs.

### 6.2 The statements

The task, through `gray.tasks_computed` as every task read is
(`api/CLAUDE.md`, "Server"), with `repeat_changed_at` from `gray.tasks` by
its key, since the view does not carry it *(writer's call: the view is
left alone, so the migration replaces no view and `api.tasks` and the
wire `Task` do not change)*:

```sql
SELECT c.rrule, c.repeat_mode, c.overdue_mode, c.due_date, c.is_expired, c.today,
       ch.at IS NOT NULL,
       coalesce(ch.at, c.created_at),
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
task's labels are looked up one link at a time").

Its events, every one, since "last done" reaches past the current
repeat; the day each was done is read in SQL, in the account's zone, as
the views read today, so that Go and SQL never disagree about a date
(server design 8), and whether each belongs to the current repeat by
comparing instants, `$2` being the instant the task statement read:

```sql
SELECT e.kind, e.occurrence_date,
       (e.occurred_at AT TIME ZONE
           (SELECT u.timezone FROM gray.users u WHERE u.id = gray.current_user_id()))::date,
       e.occurred_at >= $2, e.rolled_forward
FROM gray.task_events e
WHERE e.task_id = $1 AND e.deleted_at IS NULL
ORDER BY e.occurred_at, e.id
```

The policy adds `project_id = ANY (the caller's memberships)`, so another
user's events are never read, let alone counted: the task's id finds
only its own events, and a task the caller cannot see was already
refused in step 1. Both statements are in `everyRequest` and
`shapeRequests` (`internal/store`), so the plan tests hold them, in both
statistics states, to index scans bounded by an equality on the index's
leading column, beside another user's 14,000 tasks, with the policy's
function run once a statement.

### 6.3 Measured

`internal/ops/measure_record_test.go`, on `postgres:18-alpine` (Docker
on a laptop), the container held to one CPU and then to a quarter of
one, `GOMAXPROCS=1`, through a pool opened by `db.Open` (every
transaction's first statement: sequential scans and JIT off). Seeded
first, another user's daily task with **20,000 events**; then the
caller's daily task with **1,966 events** over five and a half years
(completions, skips every tenth day, a gap every 23rd, a completion
undone and redone every 37th), and 30 other tasks with 20 events each:
23,646 events.

| Median of 41 | Un-analyzed | Analyzed |
|---|---|---|
| `TaskRecord` through `ops`, 1 CPU | 4.58 ms | 4.54 ms |
| `GetTask` of the same task, for scale, 1 CPU | 2.29 ms | 2.24 ms |
| `TaskRecord`, 0.25 CPU | 12.2 ms | 4.6 ms |
| `GetTask`, 0.25 CPU | 5.6 ms | 2.5 ms |

The Go side alone, `rules.Record`: 1.9 ms for 2,000 daily completions
each a day late, after today, over 4,000 days, and 2.0 ms for 2,000
weekly-on-Monday completions each eight days late: every completion a
span of the walk. A search per span, as the server's own functions are
shaped, took 42 to 52 ms for the same in the design's prototype.

So the record of a task with years of daily history costs about 5 ms at
one CPU, the resolve and roll included, twice what reading the task
costs; a task with tens of events costs about what `GetTask` does.

### 6.4 Indexes

None new. `(task_id, project_id)` bounds the read to the task's own rows
in both statistics states, as the plan tests require of every scan. An
index on `(task_id, occurred_at)` would save the sort, 188 kB at 2,000
events; not worth a migration's lock and an index to maintain on every
action.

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
// TrackRecord is GET /tasks/{ref}/record (api/wire/record.go).
type TrackRecord struct {
	TaskID      uuid.UUID    `json:"task_id"`
	Today       Date         `json:"today"`        // the account's today, which the windows end on
	Since       Date         `json:"since"`        // the day, in the account's zone, the count began
	SinceReason string       `json:"since_reason"` // "created" or "repeat_changed"
	Last30      RecordWindow `json:"last_30_days"`
	Last365     RecordWindow `json:"last_365_days"`
	Recent      []RecordMark `json:"recent"`       // the last 14 settled occurrences, oldest first
	LastDone    *Date        `json:"last_done"`    // under any repeat; null if never
}

// RecordWindow counts the settled occurrences dated on or after From, or
// every one of the count when From is Since.
type RecordWindow struct {
	From    Date `json:"from"`
	Done    int  `json:"done"`
	Skipped int  `json:"skipped"`
	Missed  int  `json:"missed"`
}

// RecordMark is one settled occurrence: "done", "skipped" or "missed".
type RecordMark struct {
	Date    Date   `json:"date"`
	Outcome string `json:"outcome"`
}
```

For example, a daily task made two years ago:

```json
{"task_id": "…", "today": "2026-12-06", "since": "2024-11-30", "since_reason": "created",
 "last_30_days":  {"from": "2026-11-07", "done": 26,  "skipped": 2,  "missed": 2},
 "last_365_days": {"from": "2025-12-07", "done": 318, "skipped": 25, "missed": 22},
 "recent": [{"date": "2026-11-23", "outcome": "done"}, …], "last_done": "2026-12-06"}
```

Every member is present, `recent` is `[]` when empty, and the three
structs are in `wire.Types()`, so `make types` writes them into the web
app's types, which the web app does not use yet. Refusals: `NOT_FOUND`
as for the task; `VALIDATION_ERROR` for a one-off.

## 8. Where it shows: `gray show`

### 8.1 The text

For a repeating task, `gray show` asks for the record after the task's
own answer, only when the task repeats, by the task's whole id, which a
task made meanwhile cannot make ambiguous *(writer's call: after, not
beside, so that a one-off costs no more than before, and the record's
roll, which follows the task's, finds nothing left to roll; `GET /me` is
still on its way beside both)*.
It prints a section after the task's details and description, as the
description is printed, a heading and its lines indented beneath:

```
  Track record
    Counts since 2024-11-30, when this task was created.
                   Done  Skipped  Missed
    Last 30 days     26        2       2
    Last 365 days   318       25      22
    ✓ ✓ ✓ ↷ ✓ ✓ ✓ ◦ ✓ ✓ ✓ ✓ ✓ ✓
    ✓ done  ↷ skipped  ◦ missed, oldest first
    Last done yesterday
```

A weekly task made on 26 Jun, which the 365-day window would pretend to
cover:

```
  Track record
    Counts since Jun 26, when this task was created.
                  Done  Skipped  Missed
    Last 30 days     3        1       1
    Since Jun 26    19        3       2
    ✓ ✓ ✓ ↷ ✓ ✓ ✓ ◦ ✓ ✓ ✓ ✓ ✓ ✓
    ✓ done  ↷ skipped  ◦ missed, oldest first
    Last done Nov 28
```

A task changed to "every weekday", after today, on 24 Nov:

```
  Track record
    Counts since Nov 24, when this task was changed to repeat every weekday (after-today).
                  Done  Skipped  Missed
    Since Nov 24     4        0       1
    ✓ ◦ ✓ ✓ ✓
    ✓ done  ↷ skipped  ◦ missed, oldest first
    Last done yesterday
```

- **The first line** always says when the count began and why: "when
  this task was created", or "when this task was changed to repeat" and
  the task's Repeats line, rule and mode as `gray show` writes them
  ("every 3 days (schedule)", "every month on its last day
  (from-completion)"); a mode change reads the same, since the line names
  the repeat as it now is. A rule gray does not put into words ("FREQ=
  MONTHLY;BYDAY=-1FR") is not quoted in the middle of a sentence: "when
  how this task repeats was changed". Dates are `DueLabel`'s, as the Due
  line's are ("today", "yesterday", "Nov 28", "2024-11-30"), beside the
  record's own today, so that a record is dated right even when `GET /me`
  failed.
- **The table**: the column headers Done, Skipped and Missed, each count
  right-aligned under its header; each row's label padded to the
  longest. A window that starts with the count is called "Since <date>",
  and the 365-day row is left out when it starts where the 30-day row
  does. `0` is written as `0`.
- **The strip**: the last 14 settled occurrences, oldest first, a mark
  each with a space between. The marks are one column wide on every
  terminal, by `termtext.Width` and by its upper bound, `MaxWidth`, so the
  strip is as wide everywhere and the listing's rule on padding by width
  holds: ✓ (U+2713) done, ↷ (U+21B7) skipped, ◦ (U+25E6, the white
  bullet) missed. Not ○ (U+25CB), which is of East Asian ambiguous width,
  two columns on a terminal set for East Asian text
  (`TestRecordMarksAreOneColumn`). An outcome gray does not know is `?`.
- **The legend** is always under the strip, one line: "✓ done ↷ skipped ◦
  missed, oldest first". It costs a line and removes the guessing; a
  legend shown only the first time would need state on disk.
- **Last done**: "Last done today", or "Not done yet".
- **Nothing settled yet**: the first line, then "Nothing yet. First due
  <date>." (no date for a task completed for good or with none), and,
  when it was done under an earlier repeat, "Last done Nov 28".
- **Colour** says nothing the shapes do not: ✓ green, as the listing's
  done mark is, ◦ dim, ↷ plain, the legend dim. Without colour, and
  piped, the shapes alone.
- **Narrow terminals**: the sentences are wrapped, indented as a
  description's; the strip keeps the newest marks that fit; and a table
  wider than the terminal is written a line a window, wrapped: "Last 30
  days: done 26, skipped 2, missed 2". Every line is then at most the
  terminal's width at its widest, from the heading's 14 columns up
  (`TestTrackRecordFitsTheWidth`). Piped, nothing is cut or wrapped.

### 8.2 `--json`, and when the record cannot be read

`gray show --json` prints the task as the server sent it with one more
member, `track_record`: the server's record as it sent it, or `null` for
a one-off. It is the one place `--json` joins two of the server's
answers; every member a script reads today is where it was.

A record that cannot be read (a server older than this gray, which
answers `NOT_FOUND`; a timeout, after the one retry every read gets)
leaves the task shown; gray then says so in one line on standard error,
"error: the track record could not be read: …", with the request id of a
server error in it, and exits 1, since the command did not show all it
was asked for *(writer's call)*. With `--json` it prints nothing, so
that a script never reads a repeating task without its record as a
one-off's `null`.

### 8.3 The words

Three ways to say the same counts, each tried on a daily task, a weekly
one and one every 14 days from completion:

- **A. Counts** (chosen): "Last 30 days: done 26, skipped 2, missed 2";
  "Last 30 days: done 3, skipped 1, missed 0"; "Last 365 days: done 21,
  skipped 1, missed 0". True for every schedule, and the table above is
  this.
- **B. Times**: "Done 26 of the last 30 times; skipped 2, missed 2";
  "Done 3 of the last 4 times; skipped 1"; "Done 21 of the last 22
  times; skipped 1". True for every schedule, closest to the owner's own
  phrase; the "times" are the occurrences settled in the window. A good
  sentence for the assistant to use when it gains the record.
- **C. Days** (the owner's first phrase): "Skipped 2 of the last 30
  days". True of a daily task only: a weekly task skipped once is not
  "skipped 1 of the last 30 days" in any sense a reader takes it.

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
  history, which shows a roll as a skip; but it changes what `GET
  /events` and `get_task`'s history say to every client, and the designs
  of both. Left to a later slice; the column answers the record's need
  without it.
- **`rolled_forward` defaulting to false.** Then an event the release
  before writes during a deploy, a roll among them, would read as a
  person's action; with no default it is unknown, and read by its shape.
- **Telling rolls apart by shape alone, with no column.** Wrong for any
  task whose overdue mode changes; acceptable only for the past
  (decision 3).
- **Only "how often" starts a new count.** Needs the rule in force at
  each event: two columns on every event, written by every action (4.1).
- **Counting passed-over dates from before the count began.** A task made
  today with a due date months past, done late, would be "missed" for
  every day before it existed.
- **Streaks**, a run of completions and its best. Not planned (decision
  5): a count of done, skipped and missed says the same without the
  emphasis.
- **○ for missed**: of East Asian ambiguous width, so a strip of them is
  wider on some terminals than the column it was measured for.
- **The record as a field of `GET /tasks/{ref}`,** or on the wire `Task`.
  Every read of a task, the web app's after each change among them,
  would pay for it, and the `Task` would no longer be one shape.
- **Asking for the record beside the task's request.** Every `gray show`
  of a one-off would cost the server a refused transaction, and the
  record's roll would race the task's.
- **An internal route.** The CLI may not call one.
- **Counters on the task.** Not needed at the measured cost, and they
  would have to be kept exact through every reopen and every rule
  change.

## 10. Tests

- **`rules.Record`, by table** (`record_test.go`): on time, early and
  late under each repeat mode; done, undone; done, undone, done; a reopen
  after another event, and after a skip; skip; skip then the same date
  done, and the reverse; a roll marked; a roll unmarked on a task now
  `bump_next`, an unmarked skip of an overdue date on a task that stays
  overdue (a skip), and a marked skip on a rolling task (a skip); after
  today's step-over, from completion with and without a `BY` part; a
  step-over that meets `UNTIL`; an expired current date, before and
  after the count began; an open overdue date (counted nowhere); a date
  moved by hand (nothing), a weekly task moved to Tuesday (read on
  Tuesdays); actions from before the change (not counted); an action of
  the current repeat dated before it (counted); passes before the count
  began (not counted); windows clipped by `since`, at their edges; an
  early completion dated after today; last done across a change of
  repeat and past an undone completion; the 14 marks; the refusals.
  Each of 3.5's rows is a case.
- **Against the naive reference** (`record_reference_test.go`): a second
  reading of this section, which finds passed-over dates by asking
  `refEval` of each day, over 4,000 random tasks and histories of every
  shape of rule (`TestRecordAgainstTheReference`); and `FuzzRepeatRule`
  compares the dates a late completion and a roll pass over, for any
  rule, `d` and `a`, within its 400-day window. The reference stays
  independent (`api/CLAUDE.md`, "Tests").
- **The one walk**: equals a series per span on 300 chained late
  completions of six rules and a span off the series
  (`TestRecordWalksOnce`); the reference, which never reuses a walk,
  checks it everywhere else.
- **Through `ops`, on a database** (`ops/record_test.go`): the record
  after real completions, skips, reopens and rolls, and the events'
  `rolled_forward`; after `UpdateTask` changes the rule, the mode, the
  `UNTIL`, the date, the time, the overdue mode, the title; a one-off
  refused; a deleted task and another user's task `NOT_FOUND`; another
  user's events, on a task beside the caller's, never counted, and a
  fellow member's counted; the day an event was written read in the
  account's zone.
- **The migration** (`dbtest/track_record_test.go`):
  `TestMigrationsLockTheirTablesFirst`, `TestMigrationsAreOneTransaction`
  and the safety check pass; the trigger sets `repeat_changed_at` exactly
  when 4.1 says, to `updated_at`, over a sequence of edits; `gray_app`
  can neither insert nor update it, nor update `rolled_forward`; its
  `INSERT` grants on `task_events` gain `rolled_forward` and nothing else;
  `TestFunctionGrants` knows the trigger function, which holds no
  `EXECUTE`; a database at version 14 with tasks and events migrates
  with every new column null, and the release before's own statements
  still write after it; the migration waits out a request holding
  `task_events` without holding up another; the runbook's check reads
  as it says.
- **Plans**: the request is in `everyRequest` and its two statements in
  `shapeRequests` and the once-a-statement check of the policy's
  function. In the small table without the setting, the events statement
  scans `gray.task_events` whole, the control that shows the setting
  holds it.
- **The route**: `TestTheRouteTableIsExactly`, the query string refused,
  the scope, the limiter, another user's task indistinguishable from a
  missing one, the work it does, the fake API's route
  (`TestFakeAPIRoutesExistOnTheServer`), `make types-check`.
- **The CLI**: `gray show` goldens for a daily record (both windows), a
  weekly one (one "Since" row), a change of repeat in words and one
  without, nothing yet, nothing yet after a change, colour, widths 40,
  30 and 20, a record that took too long and a server with none; `--json`
  with `track_record` and with `null`, and nothing printed when the record
  fails; the marks' widths; every line within every width from 14 to 120
  columns. End to end against the real server (`clitest`): a daily task
  done late and skipped, its rule changed, a weekly task done, a rolling
  task, and a one-off, which asks for no record.
- **A measurement by hand**, `internal/ops/measure_record_test.go`
  (`measure` tag): section 6.3's seed and table.

## 11. Documents the build changes

The schema design (6.3, `repeat_changed_at`; 6.5, `rolled_forward`), the
server design (7.2's table, 7.3's track record, 8.4's event), the CLI
design (`gray show`, 6.5, and `--json`), `README.md` (`gray show`, the
route), the deploy runbook ("Migration 15: track record"), and
`api/CLAUDE.md`'s rules on the trigger-kept column, the inserts'
`rolled_forward`, the store's read of `gray.tasks` for the record, the
reference for `rules.Record`, and `--json`'s one join.

## 12. Not in this slice

- **The web app's task panel**: a Track record block in the desktop panel
  and the phone's sheet, for a repeating task, asked for once the panel's
  own read of the task has answered. It waits until the owner has used
  the record in the CLI (decision 9). The route and its generated types
  are ready for it.
- **The assistant's `get_task`**: a `track_record` member from
  `ops.TaskRecord`, and the description and tools golden that come with
  it. `TaskRecord` is in `notInMCP` until then.
- **Streaks**: not planned (decision 5).
- Account-wide or project-wide insights, time-of-day and weekday
  patterns, charts, "done late" counts, a history screen, and showing a
  past repeat's record; recording edits, moves and expiries as events;
  and a public `rolled` event kind.
