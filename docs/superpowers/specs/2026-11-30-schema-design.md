# Gray Tasks: Schema, Roles and Migrations — Design

**Date:** 2026-11-30
**Status:** approved by the owner on 2026-11-30. Calls marked *(my call)*
were made while writing; the owner reviewed the list of them and accepted
them.

## 1. What and why

Gray Tasks ("task management that fades into the background") is a to-do app
the owner plans to share with friends and may commercialize. The code will be
open source for at least a while.

This document covers **project 1 of 5**: the database schema, its roles and
access rules, the migration runner, and the tests that prove the access rules
hold. The owner wants special care here because the schema is the hardest
thing to change later. The later projects, each with its own design, are:
2. the Go server (API, sign-in, filter parser), 3. the CLI, 4. the React web
front end, 5. deploy (Pulumi, k8s, bifrost previews).

The defining product feature is that users filter their tasks with **real SQL
`WHERE` clauses** instead of a bespoke query language. The owner writes
Todoist filters regularly and finds a custom language arbitrarily limiting.
That feature drives most of the security design below.

## 2. Goals, non-goals, anti-goals

**Goals**

- Tables, views, roles, grants and row-level security (RLS) policies for
  users, projects, membership, tasks, completion history, labels and comments.
- A public, deliberately conservative `tasks` view that user-written filters
  run against, decoupled from the tables underneath.
- A migration runner inside the Go binary, shaped to fit the existing
  software factory (initContainer on deploy, owner role for migrations only,
  bifrost previews on Neon branches).
- A schema safety check, usable both at server startup and in tests.
- Isolation tests for every table and view, run as the real app role.

**Non-goals (this project)**

- HTTP API, sign-in, the filter parser, CLI, web UI, deployment.
- Sections, attachments, reminders, sharing UI, offline or on-device
  filtering. Subtasks, manual ordering and assignees get columns now but no
  behaviour.
- The mechanism that rolls "bump to next repeat" tasks forward (section 6.4).
- Down migrations. Roll forward only, as Haruspex does.

**Anti-goals**

- An app role that can bypass RLS, silently or otherwise.
- Any secret (password, connection string) in the repository.
- Hard deletes. Everything is soft delete, always.
- Public view columns we are not prepared to keep forever.

## 3. Constraints

- PostgreSQL on Neon, which runs Postgres 18; the tests use the same major
  version. No Neon-only features, so the database stays portable.
- Neon's pooler is PgBouncer in transaction mode: no session state survives a
  transaction. The current user is set transaction-locally. Migrations use the
  direct (non-pooler) endpoint because the migration lock needs a session.
- Neon's console-created owner role (`neondb_owner`) can bypass RLS. Only
  migrations connect as it.
- Sign-in is the owner's existing identity service; users are keyed on its
  user ID.
- Must fit bifrost previews: one app role and one migrate role per database,
  one `DATABASE_URL` for the app, a `migrate` command in the image.

## 4. Approaches considered

**Filter language.** Chosen: a SQL `WHERE` clause over a public view, parsed
and allowlisted by the server (project 2). Rejected: full `SELECT` from day
one (larger attack surface, results the UI cannot render as tasks; it can be
added later on the same machinery); a custom language (what the owner wants
to avoid); an existing expression language such as CEL (still something to
learn, plus a translator to build). Accepted trade-offs: filters run only on
the server, saved filters tie us to Postgres, and the view is a compatibility
promise.

**Ownership.** Chosen: every task belongs to a project; each user has one
personal project, which is an ordinary project with one member. Rejected:
some tasks owned by users and some by projects, which complicates every
policy and query.

**Repeating tasks.** Chosen: one task row whose due date advances, plus an
append-only log of completions and skips. The task ID stays stable and
comments stay attached. Rejected: a new row per occurrence.

**Migrations.** Chosen: plain SQL files embedded in the Go binary, run by a
subcommand. Rejected: kysely TypeScript as in Haruspex, which would keep a
Node runtime in the image for one job.

## 5. Roles and access model

### 5.1 Roles

| Role | Login | Purpose |
|---|---|---|
| `neondb_owner` (or the local owner) | yes | Owns everything. Migrations only. |
| `gray_app` | yes | The server. `SELECT`/`INSERT`/`UPDATE` on tables, subject to RLS. **No `DELETE` grant on anything** *(my call)*, which enforces soft delete at the privilege level. |
| `gray_views` | never | Owns the public views. `SELECT` on the tables it reads, subject to RLS. *(my call, see 5.4)* |
| `gray_filter` | never | Runs user-written filters. `USAGE` on schema `api`, `SELECT` on its views, and `EXECUTE` on exactly the helper functions those views and their policies call (5.3). Nothing else. |

All three `gray_*` roles are `NOSUPERUSER NOBYPASSRLS NOCREATEDB
NOCREATEROLE NOINHERIT` and own no tables.

Roles and every grant are created by migrations. Role creation is idempotent
(roles are cluster-wide) and sets **no password**; `gray_app` is created
`NOLOGIN`. Enabling login and setting its password is a one-time manual step
per Neon project (`ALTER ROLE gray_app LOGIN PASSWORD ...`); Neon branches,
and so previews, inherit it. Migrations revoke the default `PUBLIC`
privileges on both schemas.

`gray_app` is granted membership in `gray_filter` so the server can run a
filter with `SET LOCAL ROLE gray_filter` inside the request's transaction
*(my call)*. That keeps one connection string, which bifrost's preview model
requires.

The role switch is a second layer, not the guarantee. An expression could
undo it, or impersonate another user, by calling `set_config('role', ...)` or
`set_config('app.current_user_id', ...)`. What prevents that is project 2's
parser, which must allow only a single expression built from an **allowlist
of functions** that excludes `set_config` and anything else that changes
session state. Where the migration role is allowed to, migrations also revoke
`EXECUTE` on `set_config` from `PUBLIC` and grant it to `gray_app` only; on
Neon the owner may not be permitted to, so nothing may depend on it.

### 5.2 Schemas

*(my call)* Tables live in schema `gray`; the public views live in schema
`api`. `gray_filter` has no privileges on `gray` at all.

### 5.3 Row-level security

- Every table in `gray` has `ENABLE` and `FORCE ROW LEVEL SECURITY`.
- The server opens each request in a transaction whose first statement
  sets `app.current_user_id` for the transaction,
  `set_config('app.current_user_id', $1, true)`. *(Since the server
  project, the same statement also resets the role, sets the timeouts and,
  since migration 0011, turns JIT and sequential scans off; server design,
  section 5.2.)*
- A helper `gray.current_user_id()` returns that setting as a `uuid`, or
  `NULL` when it is missing or empty. Every policy compares against it, so an
  unset user matches no rows (fail closed).
- Access is by project membership from day one: a row is visible and
  writable when its project has a `project_members` row for the current user.
  `users` rows are visible to their own user.
  Co-members cannot see each other's `users` rows yet *(my call)*; allowing
  it for shared projects later is a policy change with no data migration.
- **Policies do not filter on `deleted_at`** *(my call)*. Postgres checks an
  updated row against the `SELECT` policies too, so a policy that hid deleted
  rows would make the soft-delete `UPDATE` itself fail. Views and the
  server's queries filter deleted rows instead (section 7).
- `SECURITY DEFINER` functions are limited to a short named allowlist, each
  with a pinned `search_path`; the safety check (section 8) fails on any
  function outside it. The list *(my call)*:
  - `gray.member_project_ids()` *(migration 0011; it replaced the first
    list's `gray.is_project_member(project_id)`, which every policy called
    once for each row read)*: the current user's live memberships as a
    `uuid[]`, and `'{}'`, never `NULL`, when there is no current user, a
    malformed one or no live membership. Every policy that tests membership
    compares `X = ANY ((SELECT gray.member_project_ids())::uuid[])`, which
    Postgres evaluates once a statement, as an InitPlan, and can use as an
    index condition on `project_id`. A policy on `project_members` that
    queried `project_members` would recurse, so membership is read here;
    and `gray_filter`, which reaches it through the views' policies, holds
    nothing in `gray`.
  - `gray.ensure_user(idp_user_id, display_name, timezone)`: first sign-in,
    where no user row exists yet. Creates the user, the personal project and
    its membership atomically and returns the user ID.
  - `gray.create_project(name)`: creates a project and its creator's `owner`
    membership together, since nobody is a member of a project that does not
    exist yet.
- `gray_app` gets no direct `INSERT`/`UPDATE` on `project_members` for now
  *(my call)*: memberships are written only by the functions above. Adding
  and removing members belongs to the sharing project.
- These functions only work if their owner bypasses RLS, which is true of
  `neondb_owner` and of the test owner (section 10). The migrate command
  checks this and fails otherwise.
- Migrations revoke `EXECUTE` from `PUBLIC` on every function in `gray` and
  grant it per role: `gray_filter` gets only `current_user_id` and
  `member_project_ids` (`is_project_member` before migration 0011);
  `gray_app` gets all of them.

### 5.4 Views (a correction to the conversation)

In conversation I said every view would be `security_invoker`. That does not
work with a filter role limited to views: an invoker view needs its caller to
hold `SELECT` on the underlying tables. Instead:

- Views in `api` are owned by `gray_views`, are **not** `security_invoker`,
  and are `security_barrier`. They run with `gray_views`' rights. Because
  `gray_views` is not the table owner and cannot bypass RLS, the policies
  still apply, and they still read the caller's `app.current_user_id`.
- The safety check requires every view to be either `security_invoker` or
  owned by `gray_views`, and requires `gray_views` to be as weak as 5.1 says.

- Functions inside a view run as the **caller**, not the view owner; only
  table access uses the owner's rights. So the view must not call a function
  that reads a table the caller cannot (see 6.4).

Giving `gray_views` ownership needs two grants that a superuser never
notices: `gray_views` must hold `CREATE` on the view's schema (`api`, and
`gray` for the internal view) at the moment of the hand-over, revoked
straight after, and the migration
role must be able to `SET ROLE gray_views` (on Postgres 16+ the creator of a
role gets `ADMIN` on it but not `SET`, so the migration grants it to itself).

**Verified on Neon, 2026-12-01:** the arrangement above is the one in use;
the fallback was not needed. On a throwaway Neon branch (Postgres 18.7),
`neondb_owner` (not a superuser; `BYPASSRLS` and `CREATEROLE`) ran all five
migrations, including creating the roles, granting itself `SET` on
`gray_views` and handing both views over. `gray_app` could log in with a
password set through SQL and was a member of `gray_filter` only; the schema
safety check passed with no platform objects tripping it; `gray_views` owned
exactly the two views; the filter role read `api.tasks` and was refused
everything else; and one user could not see another's task through any of
the three relations. The test is `api/internal/dbtest/neon_test.go`, behind
the `neon` build tag. The local tests, which then ran Postgres 17, were
moved to Postgres 18 afterwards to match.

**Originally to verify, on a real Neon branch:** that `neondb_owner` can do
this. If
it cannot, the fallback is `security_invoker` views plus `SELECT` on the base
tables for `gray_filter`, relying on the parser and RLS. The owner has
**pre-approved** this fallback: RLS still limits a filter to the user's own
rows, and the loss is the column barrier. The builder must report which of
the two ended up in use.

## 6. Tables

Common to every table *(my call unless noted)*: `id uuid primary key default
gen_random_uuid()`, `created_at` and `updated_at timestamptz` (the latter
maintained by a trigger), and `deleted_at timestamptz` (soft delete; the
owner's decision). Enumerations are `text` with `CHECK` constraints, not
Postgres enum types, because they are easier to migrate.

### 6.1 `users`

`idp_user_id text unique not null`, `display_name text`, `timezone text not
null` (IANA name), `personal_project_id uuid` (references `projects`),
`new_task_repeat_mode text not null`, `new_task_overdue_mode text not null`.

The last two are the owner's "defaults for new tasks". They are copied onto a
task at creation; changing them never changes existing tasks. A new user
starts with `schedule` and `stay` (agreed with the owner). No email is
stored *(my call)*: identity owns it.

*Added by the server project, migration 0010:* `username text`, identity's
username, NULL when unknown and otherwise 1 to 100 characters
(`users_username_length`). Sign-in stores it from the access token, as the
signed-in user, through `gray_app`'s `UPDATE (username)` grant under the
`users_update` policy; `gray.ensure_user` is unchanged (server design,
section 6.1).

### 6.2 `projects`, `project_members`

`projects`: `name text not null`, `created_by uuid` (user).
`project_members`: `project_id`, `user_id`, `role text` (`owner` or
`member`), unique on the pair. Nothing distinguishes a personal project
except `users.personal_project_id`.

### 6.3 `tasks`

| Column | Type | Notes |
|---|---|---|
| `project_id` | uuid, not null | |
| `title` | text, not null | |
| `description` | text | |
| `priority` | smallint, not null, default 4 | 1 (highest) to 4 *(my call on scale)* |
| `due_date` | date | The **scheduled** date; never overwritten by a bump to today |
| `due_time` | time | Optional. Interpreted in the viewer's timezone |
| `ready_date` | date | One-off tasks only: hidden before this date |
| `ready_lead_days` | integer | Repeating tasks only: ready this many days before due. The UI may present weeks |
| `rrule` | text | iCalendar recurrence rule; null for a one-off |
| `repeat_mode` | text | `schedule` (previous due + rule), `after_today` (first occurrence after today), `from_completion` (completion day + interval) |
| `overdue_mode` | text, not null | `stay`, `bump_today`, `bump_next`, `expire` |
| `completed_at` | timestamptz | Set when a one-off is completed or a repeating task's rule ends |
| `created_by` | uuid | |
| `parent_task_id` | uuid | Reserved for subtasks; unused |
| `position` | text or numeric | Reserved for manual ordering; unused |
| `assignee_id` | uuid | Reserved; unused |

Constraints:

- `rrule` set requires `due_date` and `repeat_mode`; `rrule` null requires
  `repeat_mode` null.
- `overdue_mode = 'bump_next'` requires `rrule`.
- `ready_date` requires `rrule` null; `ready_lead_days` requires `rrule` set.
- *Added by the server project:* `due_time` requires `due_date`, the
  lead and the dates are bounded (migration 0006), `completed_at` is no
  earlier than 1900-01-01 UTC (0007), and the title is at most 500
  characters and the description at most 20,000 (0008), the sizes the
  filter's cost bound rests on (server design, section 9.2).

Migration 0009 indexes `(project_id, id)`, in place of `project_id` alone,
so that short ids and task references read one project's rows at a time.

"Ready" replaces the earlier word "visible" at the owner's request.

### 6.4 Overdue behaviour

"Today" is the current date in the current user's timezone. Views compute it
by joining the current user's `users` row in the view body, not through a
function, because of the caller rule in 5.4.

- `stay`: nothing changes; the task is overdue.
- `bump_today`: computed in the view as `greatest(due_date, today)`. Nothing
  is stored, so the schedule's anchor is never lost.
- `expire`: gone for good once the due date has passed. Computed in the view
  by leaving the task out *(my call: the row stays, the view excludes it)*.
- `bump_next`: needs a stored change, because Postgres cannot evaluate
  iCalendar rules. Something outside the database advances `due_date` and
  logs a `skipped` event. **Who does that is deliberately left open**: the
  owner is unsure about doing it when a user's tasks are loaded and is open
  to a background Kubernetes job later. The schema does not depend on the
  answer.

### 6.5 `task_events`

Append-only log: `task_id`, `kind` (`completed` or `skipped`),
`occurrence_date date` (the due date that was completed or skipped),
`occurred_at timestamptz`, `actor_id uuid`. `gray_app` gets `SELECT` and
`INSERT` only. The owner needs completions tracked but does not need rich
querying of them, so this table is not in the public view set yet.

### 6.6 `labels`, `task_labels`, `comments`

`labels`: `project_id`, `name`, unique per project among live rows (labels
are per project, the owner's decision). `task_labels`: `task_id`, `label_id`.
`comments`: `task_id`, `author_id`, `body text not null`.

*Added by the server project, migration 0008:* a project's and a label's
name are at most 100 characters, and a task has at most 50 live
`task_labels` rows. A `CHECK` sees one row, so the trigger
`check_task_label_count` counts a task's live links whenever a row becomes
one, raising 23514 as `task_labels_max_per_task`. It locks the task's row
`FOR NO KEY UPDATE` before counting, so two writers adding links at once
wait for each other; that makes the count exact at `READ COMMITTED`, the
level of every server transaction, where the second writer's count is a
new statement that sees the first's links. At `REPEATABLE READ` it would
read the transaction's snapshot and could miss them, so the lock is safe
at `READ COMMITTED` only. It runs as the writer, not `SECURITY
DEFINER`, and, like every trigger function, holds no `EXECUTE` grant:
Postgres does not check that privilege when a trigger fires.

*Changed in migration 0011:* the live unique index on `task_labels` is
`task_labels_task_id_project_id_label_id_live_key`, on `(task_id,
project_id, label_id) WHERE deleted_at IS NULL`, in place of 0006's, which
led with `project_id`; its columns, and so its uniqueness, are the same, so
a task's links are one index descent however many projects the caller has.
0003's `(task_id, project_id)` index stays for the foreign key's `ON UPDATE
CASCADE`, which must reach deleted links too. Every index on
`task_labels` but the primary key now leads with `task_id`, so links are
found by task: deleting a label names its links by `task_id = ANY` of its
project's tasks.

*Added in migration 0012:* a live label's name cannot look like a date
shortcut's body: one or more ASCII digits and then one of `d`, `w`, `m`
or `y`, in either case, such as `3d`, `10W` or `1m`
(`labels_name_not_a_date_shortcut`, `CHECK (deleted_at IS NOT NULL OR
name !~ '^[0123456789]+[dDwWmMyY]$')`). Typed task entry is to read
`+name` as a label and the CLI reads `+3d` as a date, so the owner chose
to forbid the ambiguous names: a plus, digits and a unit is then always a
date. Any number of digits is refused, not only the shortcut's 1 to 4. The
expression lists its characters in literal bracket expressions and is
matched case-sensitively, so it depends on no collation, character class
or case folding. It binds live labels only, as the live unique index
does: Postgres checks a `CHECK` against every updated row whatever the
`UPDATE` sets, and a rule on every row would refuse the soft-delete of a
label that broke it. It was added validated, so a database holding a live
label so named, in a live or a deleted project, cannot take the migration
until the label is renamed or deleted (`docs/deploy-runbook.md`,
"Migration 12: label names").

## 7. The public `tasks` view

`api.tasks`, one row per live, non-expired task the current user can see:

`id`, `title`, `description`, `project` (the project's name), `labels`
(`text[]`), `priority`, `due_date` (the displayed date, after `bump_today`),
`due_time`, `is_overdue`, `is_ready`, `is_recurring`, `completed_at`,
`created_at`, `updated_at`.

Definitions *(my calls; these are permanent public columns, so the owner
should check them)*:

- Completed tasks **are** in the view, with `completed_at` set. Soft-deleted
  and expired tasks are not.
- `is_overdue`: the task is not completed and its displayed due date is
  before today, or it has a `due_time` and that moment has passed. A
  `bump_today` task is therefore never overdue by date, only by time of day.
  `due_date` and `due_time` are a date and a time on the user's clock, in
  the user's zone; "that moment has passed" compares instants, not clock
  readings (migration 0013). A timed task is overdue from the first moment
  the user's clock shows its displayed due date and time or later, and
  stays overdue:
  - a time the clock shows once, from that instant;
  - a time the clock repeats, in the hour (or half hour, or two) the
    user's zone falls back, from its first occurrence, through the second
    pass;
  - a time the clock skips, in the gap the zone springs forward over, from
    the moment the clock jumps past it, the end of the gap: in
    America/Chicago, 02:30 on 2026-03-08 at 03:00 CDT.

  That is how a person reads a deadline: it has passed once the clock has
  shown it, and it does not un-pass when the clock is set back. It is not
  Postgres's own reading of `(due_date + due_time) AT TIME ZONE zone`,
  which (the Postgres 18 documentation, Appendix B.2, "Handling of Invalid
  or Ambiguous Timestamps") gives a skipped time the UTC offset in force
  just before the change and a repeated one the offset in force just after
  it, the later of the two instants either way: Chicago's skipped 02:30 at
  03:30 CDT, and a repeated 01:30 at its second occurrence, an hour after
  the clock first showed it. So the view holds a timed task overdue when
  its date and time are earlier than the user's clock now reads, which
  decides every time the clock shows once and every skipped one; or when
  its date and time, read with the UTC offset in force a day before them,
  name an instant that has passed and at which the clock showed them,
  which for a repeated time is its first occurrence. That instant is
  checked because, for a time within a day after a fall-back, it is an
  hour early, and the clock then showed another time. An
  untimed task is overdue once the user's date is past its displayed due
  date. `TestIsOverdueAcrossDaylightSaving` holds the view to all of this
  in zones whose changes are an hour, half an hour (Australia/Lord_Howe),
  two hours (Antarctica/Troll) and at midnight (America/Santiago), and
  `TestPostgresReadsASkippedOrRepeatedTimeAsTheLaterInstant` pins
  Postgres's own reading. Readiness, expiry, bumping and the displayed due
  date compare whole dates in the user's zone.
- `is_ready`: true when there is no ready date or lead, or when the ready
  point (the date, or due date minus lead) is today or earlier. It ignores
  completion.
- `is_recurring`: `rrule` is set.

The computed logic lives once, in an internal view `gray.tasks_computed`
that carries every column *(my call)*. The server reads task lists from it,
and `api.tasks` selects its conservative subset from it, so expiry, bumping
and readiness are never reimplemented in Go.

`gray.tasks_computed` is owned by `gray_views` and is **not**
`security_invoker`, the same arrangement as `api.tasks`. (Corrected while
building: the first draft made it an invoker view, but Postgres checks the
tables under an invoker view as the current user even when it is reached
through another role's view, so `gray_filter` was refused.) RLS still binds,
because `gray_views` cannot bypass it and the policies read the caller's
`app.current_user_id`.

*Changed in migration 0011:* `api.tasks` reads `gray.tasks_computed`
through a sub-query aliased `fence` that ends in `OFFSET 0` and names its
15 columns, so that Postgres never pushes a filter's condition into it: a
filter's expressions run only on rows the policies have passed, whatever
the plan, and each column a filter names is computed once a row. Its
columns, their names, types and order are unchanged, and `WHERE NOT
is_expired` stays outside the fence. `gray.tasks_computed`'s `labels` and
`label_ids` look each live link's label up by its id in a `LATERAL`
sub-query ending in `OFFSET 0`, which cannot become a join, so no plan
reads every user's labels along an index to build them; their values and
order are unchanged. Both views stay `security_barrier` and owned by
`gray_views`.

The four booleans are never NULL, and an undated task is neither overdue nor
expired; an undated `bump_today` task stays undated.

Columns can be added freely; renaming or removing one
breaks saved filters, so anything not clearly permanent stays out (the
owner's rule). Internal IDs other than the task's own, the modes, the raw
rule and the reserved columns are all left out for that reason.

## 8. Schema safety check

A Go package that, given a connection, fails with every problem listed
unless:

- the connected role is not a superuser, has none of `BYPASSRLS`,
  `REPLICATION`, `CREATEROLE` or `CREATEDB`, owns no relation, and is a
  member of no role but `gray_filter`; `gray_views` and `gray_filter` have
  none of those attributes either, cannot log in, and are members of no
  role;
- every table in `gray` has RLS enabled and forced, and at least one policy;
- every view satisfies 5.4;
- no `SECURITY DEFINER` function exists outside the allowlist in 5.3, and
  `PUBLIC` holds `EXECUTE` on no function in `gray`;
- *(added by the server project)* the database's default collation, and
  that of every column in `gray` and `api` with one of its own, is the
  builtin provider's, ICU's or libc's `C`, `POSIX` or `C.UTF-8`, and every
  such column's is deterministic (the `collation:` rule; server design,
  section 9.2);
- the applied migration version equals the newest one in the build, and is
  not marked dirty.

Project 2 calls it at server startup and refuses to boot on failure. In this
project it runs in tests against the migrated database.

## 9. Migrations

- Plain SQL files in `api/migrations/`, embedded in the Go binary.
- Run by a subcommand of the server binary (`gray-server migrate`), reading
  the owner connection string from the environment. Exit code 0 only when
  every migration applied **and** the safety check's migration-version rule
  passes, matching the contract bifrost and the Haruspex initContainer rely
  on.
- It must take a lock so two pods starting together apply each migration
  once.
- Recommended tool: `golang-migrate` with its embedded-file source, because
  identity already uses it. The builder may choose otherwise.

## 10. Tests

Run against `postgres:18` in Docker through Testcontainers, built by running
the real migrations (no schema snapshot). Tests connect as `gray_app`, never
the owner, except to seed and assert.

Migrations run in tests as a **non-superuser** owner with `CREATEROLE` and
`BYPASSRLS`, mirroring `neondb_owner`. A superuser would hide the ownership
and grant problems in 5.4.

- **Isolation:** for every table and for `api.tasks`, user A cannot read,
  insert into, update or soft-delete user B's rows, and a transaction with no
  current user sees nothing.
- **Filter role:** after `SET LOCAL ROLE gray_filter`, selecting from
  `api.tasks` works and returns only the current user's tasks; selecting from
  any `gray` table fails.
- **Privileges:** `gray_app` cannot `DELETE` from any table or modify
  `task_events` rows.
- **Constraints:** each rule in 6.3 rejects the bad combination.
- **View logic:** `bump_today`, `expire`, `is_ready` and `is_overdue` across
  timezones either side of midnight, and `is_overdue` across
  daylight-saving changes.
- **Safety check:** passes on the migrated database; fails when a table
  without RLS, an owner-run view or an extra `SECURITY DEFINER` function is
  added.

## 11. Layout

*(my call, following Haruspex)* One repository: `api/` (the Go module) and
later `cli/` and `web/`. This project creates `api/` with the migrate
subcommand, the safety-check package, a test-database package, and the
migrations in `api/migrations/`. (Changed while planning from
`db/migrations/`: Go can only embed files inside its own module.) CI
includes secret scanning.

## 12. Known open items (found while building)

These do not block this project. Each needs a decision in the project named.

- **Moving a labelled task (server project).** `task_labels` ties each row to
  both its task's project and its label's project. Removing a label is a soft
  delete, so the dead row still binds the task to the old project, and
  `gray_app` cannot hard-delete it. A task that has ever had a label
  therefore cannot change project. Candidate fixes: enforce "label in the
  same project" with a trigger that looks only at live rows, in place of the
  composite label foreign key; or a narrow function that moves a task and
  retires its label rows. Changing this is a constraint swap on a join
  table, not a data migration. *Resolved in migration 0006:* the trigger
  `check_task_label_in_project` checks live rows only, and the server's
  move retires the task's live label links before it changes the project.
- **`bump_next` as a new-task default (server project).** A user may set it,
  but one-off tasks reject it, so the server must substitute another mode
  when it copies the default onto a one-off task. *Resolved in the server:*
  it substitutes `stay`.
- **Subtasks across projects (when subtasks are built).** `parent_task_id`
  is a single-column key, so nothing yet keeps a subtask in its parent's
  project.

- **Policy cost grows with the number of projects (server project, before
  real load).** Every policy called `gray.is_project_member` once per row,
  and Postgres could neither inline nor index it. Measured with 2,002 projects
  and 200,000 tasks, one user's read of `gray.tasks_computed` took about
  10 ms, nearly all of it calling the function for every project. That is
  fine at the scale of a few friends. The fix is a policy-only migration,
  for example a function returning the user's project ids used as
  `project_id = ANY (...)`. The server project found a second reason to
  make that change before the app is shared: a plan can evaluate cheap
  parts of a user's filter over other users' rows before the policy, so a
  filter's time grows with the whole table (server design, section 9.2).
  *Resolved in migration 0011:* the policies compare with
  `gray.member_project_ids()`'s array, once a statement and as an index
  condition; every request transaction runs with sequential scans off; and
  `api.tasks` is fenced (5.3, 7; the membership design,
  `2026-12-03-membership-performance-design.md`).
- **Inserts are not restricted by column (server project's first
  migration).** `gray_app` may set any column on insert, so a server bug
  could forge `created_by`, `created_at` or a chosen `id`. The server design
  adds the who-did-it checks; column-level `INSERT` grants excluding `id`,
  `created_at`, `updated_at` and `deleted_at` belong in the same migration.
  *Resolved in migration 0006,* with both.
- **Two small existence oracles, each needing a victim's random UUID
  (server project's first migration).** The live unique index on
  `task_labels (task_id, label_id)` answers differently depending on whether
  another user's task has a given label; adding `project_id` to it closes
  that. A client-chosen `tasks.id` can collide with an existing one; the
  column-level `INSERT` grants close that. *Resolved in migration 0006,*
  with both. (Migration 0011 reorders the index's columns, led by
  `task_id`, and keeps `project_id` in it for this reason; 6.6.)
- **A due time without a due date is accepted** and is never overdue.
  `due_time` is a permanent public column, so the server project should add
  `CHECK (due_time IS NULL OR due_date IS NOT NULL)`. *Resolved in
  migration 0006.*
- **Migrating two databases in one cluster at the same moment can fail.**
  The migration lock is per database, while roles belong to the cluster, so
  two first-time migrations can race to create them. It does not arise on
  Neon, where each branch is its own cluster; the tests serialise it.
- **`is_overdue` flipped back for up to an hour after a daylight-saving
  fall-back.** The view decided that a timed task due today was overdue
  by comparing wall-clock times, `due_time < (now() AT TIME ZONE
  users.timezone)::time`, so on the day a zone fell back a task due in the
  repeated hour was overdue in its first pass, not overdue again once the
  clocks went back, and overdue again when the second pass reached its
  time. *Resolved in migration 0013:* the view compares instants, and
  storage stays wall-clock (7, `is_overdue`);
  `TestIsOverdueAcrossDaylightSaving` (`api/internal/dbtest/dst_test.go`)
  holds the monotonic expectations.
- **What the safety check does not enforce.** It checks structure, not
  content: any single policy on a table satisfies it; it does not check the
  grants of `gray_app` and `gray_filter`, `security_barrier` on the views,
  or who may execute `ensure_user` and `create_project`. Tests pin all of
  these for the migrated state, so a bad migration fails CI, but drift made
  by hand in a live database would not stop the server from starting.

## 13. Left to the builder

Exact policy SQL; index choices; the trigger for `updated_at`; the type of
`position`; the Go module path; how tests give `gray_app` a login; whether
the first migration is one file or several.

## 14. Changes during the build

- **2026-12-01, open items (12).** The server project resolved five of the
  open items in migration 0006, or in the server itself for the
  `bump_next` default; each is marked where it is listed. Migration 0007
  added a lower bound on `tasks.completed_at` (1900-01-01 UTC). The policy
  cost item gained a second reason, from the filter's review. The others
  remain open.
- **2026-12-01, the server project's later migrations (6.1, 6.3, 6.6).**
  Migration 0008 puts the field limits the filter's cost bound rests on in
  the database: length `CHECK`s on a task's title (500) and description
  (20,000) and on project and label names (100), and the trigger
  `check_task_label_count` for at most 50 live labels on a task. Migration
  0009 replaces the index on `tasks (project_id)` with one on
  `(project_id, id)`, for short ids and task references. Migration 0010
  adds `users.username`, identity's username, which `gray_app` may update
  on the current user's own row only, through a column grant.
- **2026-12-01, the safety check (8).** The server project added the
  `collation:` rule, which refuses a default or column collation under
  which comparing text takes time no length bounds, or a nondeterministic
  column collation. Databases are created with the builtin provider's
  `C.UTF-8`.
- **2026-12-03, membership as an array (5.3, 6.6, 7, 12).** Migration 0011
  replaces `gray.is_project_member` with `gray.member_project_ids()` in all
  17 policies that tested membership and drops it, so the definers are
  still three; leads the live label index with `task_id`; fences
  `api.tasks` behind `OFFSET 0`; and has `gray.tasks_computed` look a
  task's labels up one link at a time, by key. It locks its seven tables
  first, all at once or none, never queueing for them. Why: the policies'
  cost per row made plans follow the whole database, read other users'
  rows, and gave filters a timing side channel (the membership design,
  section 1).
- **2026-12-04, label names (6.6).** Migration 0012 adds
  `labels_name_not_a_date_shortcut`: no live label is named like a date
  shortcut's body (digits and then `d`, `w`, `m` or `y`, in either case),
  so that in typed task entry `+3d` is always a date and any other `+name`
  a label. It locks `gray.labels` as 0011 locks its tables. Why: the
  owner's decision for natural-language task entry, which forbids the
  ambiguous names rather than resolving them in a parser.
- **2026-12-04, an open item (12).** The daylight-saving limitation of
  `is_overdue` is recorded with the owner's decision: compare instants,
  in the next migration that replaces `gray.tasks_computed`, with storage
  staying wall-clock. No migration changes yet.
