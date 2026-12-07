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
  `set_config('app.current_user_id', $1, true)`. *(The same statement
  also resets the role, sets the timeouts and turns JIT and sequential
  scans off; server design, section 5.2.)*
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
  - `gray.member_project_ids()` *(migration 0011)*: the current user's
    live memberships as a `uuid[]`, and `'{}'`, never `NULL`, when there is
    no current user, a malformed one or no live membership. Every policy
    that tests membership compares `X = ANY ((SELECT
    gray.member_project_ids())::uuid[])`, which Postgres evaluates once a
    statement, as an InitPlan, and can use as an index condition on
    `project_id`. A function a policy calls once for each row read, which
    Postgres can neither inline nor index, makes every read's cost grow
    with the number of projects (with 2,002 projects and 200,000 tasks,
    one user's read of `gray.tasks_computed` took about 10 ms, nearly all
    of it in that function), and lets a plan evaluate cheap parts of a
    user's filter over other users' rows before the policy, so that a
    filter's time grows with the whole table (server design, section 9.2;
    the membership design, `2026-12-03-membership-performance-design.md`).
    A policy on `project_members` that queried `project_members` would
    recurse, so membership is read here; and `gray_filter`, which reaches
    it through the views' policies, holds nothing in `gray`.
  - `gray.ensure_user(idp_user_id, display_name, timezone)`: first sign-in,
    where no user row exists yet. Creates the user, the personal project and
    its membership atomically and returns the user ID.
  - `gray.create_project(name)`: creates a project and its creator's `owner`
    membership together, since nobody is a member of a project that does not
    exist yet.
- The insert policies require `created_by`, `author_id` and `actor_id` to
  be the current user, and `gray_app`'s `INSERT` grants are per column,
  never on `id`, `created_at`, `updated_at` or `deleted_at` (migration
  0006; server design, section 10, items 4 and 9), so a server bug can
  neither attribute a row to someone else, nor backdate it, nor choose its
  id, which could collide with another user's row and reveal it.
- `gray_app` gets no direct `INSERT`/`UPDATE` on `project_members` for now
  *(my call)*: memberships are written only by the functions above. Adding
  and removing members belongs to the sharing project.
- These functions only work if their owner bypasses RLS, which is true of
  `neondb_owner` and of the test owner (section 10). The migrate command
  checks this and fails otherwise.
- Migrations revoke `EXECUTE` from `PUBLIC` on every function in `gray` and
  grant it per role: `gray_filter` gets only `current_user_id` and
  `member_project_ids`; `gray_app` gets all of them.

### 5.4 Views

A `security_invoker` view does not work with a filter role limited to
views: an invoker view needs its caller to hold `SELECT` on the underlying
tables. Instead:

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

**On Neon.** On a throwaway Neon branch (Postgres 18.7), `neondb_owner`
(not a superuser; `BYPASSRLS` and `CREATEROLE`) ran migrations 0001 to
0005, including creating the roles, granting itself `SET` on `gray_views`
and handing both views over.
`gray_app` could log in with a password set through SQL and was a member of
`gray_filter` only; the schema safety check passed with no platform objects
tripping it; `gray_views` owned exactly the two views; the filter role read
`api.tasks` and was refused everything else; and one user could not see
another's task through any of the three relations. The test is
`api/internal/dbtest/neon_test.go`, behind the `neon` build tag.

## 6. Tables

Common to every table *(my call unless noted)*: `id uuid primary key default
gen_random_uuid()`, `created_at` and `updated_at timestamptz` (the latter
maintained by a `BEFORE UPDATE` trigger calling `gray.set_updated_at()`),
and `deleted_at timestamptz` (soft delete; the
owner's decision). Enumerations are `text` with `CHECK` constraints, not
Postgres enum types, because they are easier to migrate.

### 6.1 `users`

`idp_user_id text unique not null`, `display_name text`, `timezone text not
null` (IANA name), `personal_project_id uuid` (references `projects`),
`new_task_repeat_mode text not null`, `new_task_overdue_mode text not null`.

The last two are the owner's "defaults for new tasks". They are copied onto a
task at creation; changing them never changes existing tasks. A new user
starts with `schedule` and `stay` (agreed with the owner). A one-off task
cannot take `bump_next` (6.3), so when that is the default the server
copies `stay` onto a one-off instead (server design, section 7.3). No email
is stored *(my call)*: identity owns it.

*Migration 0010:* `username text`, identity's username, NULL when unknown
and otherwise 1 to 100 characters (`users_username_length`). Sign-in
stores it from the access token, as the signed-in user, through
`gray_app`'s `UPDATE (username)` grant under the `users_update` policy;
`gray.ensure_user` does not write it (server design, section 6.1).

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
| `position` | text | Reserved for manual ordering; unused |
| `assignee_id` | uuid | Reserved; unused |

Constraints:

- `rrule` set requires `due_date` and `repeat_mode`; `rrule` null requires
  `repeat_mode` null.
- `overdue_mode = 'bump_next'` requires `rrule`.
- `ready_date` requires `rrule` null; `ready_lead_days` requires `rrule` set.
- `due_time` requires `due_date`, the lead and the dates are bounded
  (migration 0006), `completed_at` is no earlier than 1900-01-01 UTC
  (0007), and the title is at most 500 characters and the description at
  most 20,000 (0008), the sizes the filter's cost bound rests on (server
  design, section 9.2).

Migration 0009 indexes `(project_id, id)`, so that short ids and task
references read one project's rows at a time.

*Migration 0015:* `repeat_changed_at timestamptz`, when how the task
repeats last changed: its `repeat_mode`, or its `rrule` other than the
rule's `UNTIL`, compared as text with `UNTIL=…` taken out wherever it
stands (a rule whose parts are only reordered counts as changed). Null
until then. The `BEFORE UPDATE` trigger `set_repeat_changed_at` keeps it,
as `set_updated_at` keeps `updated_at`, at the transaction's start, so it
equals the changing update's `updated_at`; `gray_app` holds no grant on
it, so no write path of the server can forget it or forge it. A repeating
task's track record counts from it, or from `created_at` while it is null
(track record design, section 4). `gray.tasks_computed` does not carry it:
the record reads it from `gray.tasks` by the task's key.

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
  logs a `skipped` event. The server does it when it loads a user's tasks,
  inside that user's own request, as an operation a background job can
  call later (server design, section 8.4). The schema does not depend on
  which.

### 6.5 `task_events`

Append-only log: `task_id`, `kind` (`completed`, `skipped`, or
`reopened` from migration 0006),
`occurrence_date date` (the due date that was completed or skipped),
`occurred_at timestamptz`, `actor_id uuid`. `gray_app` gets `SELECT` and
`INSERT` only. The owner needs completions tracked but does not need rich
querying of them, so this table is not in the public view set yet.

*Migration 0015:* `rolled_forward boolean`, whether roll-forward
(`bump_next`, 6.4) wrote a `skipped` event: `true` for its, `false` for an
event a person's action wrote, and null for an event written before the
migration, or by a server that does not know the column. It has no
default, so that the release before it, still serving between the migrate
Job and the new server, writes null (unknown) rather than claim a person
skipped; the server sets it in every insert, through its column's `INSERT`
grant. A repeating task's track record counts a roll's date as missed and
a person's skip as skipped (track record design, section 3).

### 6.6 `labels`, `task_labels`, `comments`

`labels`: `project_id`, `name`, unique per project among live rows,
ignoring case (labels are per project, and their names unique ignoring
case, the owner's decisions; migration 0014, below). `task_labels`:
`task_id`, `label_id`.
`comments`: `task_id`, `author_id`, `body text not null`.

*Migration 0006:* a plain foreign key keeps `label_id` pointing at a label,
and the trigger `check_task_label_in_project` requires a **live**
`task_labels` row's label to be in the row's project, raising 23514 as
`task_labels_label_in_project`. Removing a label from a task is a soft
delete, and `gray_app` cannot hard-delete the link, so a rule on every row
would let a dead link pin its task to the old project for good. A live
link still blocks a move, so the server's move retires the task's live
label links before it changes the project (server design, section 10,
item 3).

*Migration 0008:* a project's and a label's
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

*Migration 0011:* the live unique index on `task_labels` is
`task_labels_task_id_project_id_label_id_live_key`, on `(task_id,
project_id, label_id) WHERE deleted_at IS NULL`, so a task's links are one
index descent however many projects the caller has. `project_id` is in it
so that an insert cannot reveal whether another user's task carries a
label. 0003's `(task_id, project_id)` index serves the foreign key's `ON
UPDATE CASCADE`, which must reach deleted links too. Every index on
`task_labels` but the primary key leads with `task_id`, so links are
found by task: deleting a label names its links by `task_id = ANY` of its
project's tasks.

*Migration 0012:* a live label's name cannot look like a date
shortcut's body: one or more ASCII digits and then one of `d`, `w`, `m`
or `y`, in either case, such as `3d`, `10W` or `1m`
(`labels_name_not_a_date_shortcut`, `CHECK (deleted_at IS NOT NULL OR
name !~ '^[0123456789]+[dDwWmMyY]$')`). Typed task entry reads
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
until the label is renamed or deleted (`docs/deploy-runbook.md`, "A
migration that checks existing rows").

*Migration 0014:* a project's live labels never share a name ignoring
case. Typed task entry matches a `+name` or `#name` word to a label
ignoring case, so a project holding `Urgent` and `urgent` made the word
name two labels, and it stayed in the title with a note; the owner chose
to forbid such pairs. The rule is the unique index
`labels_project_id_folded_name_live_key`, on `(project_id, folded name)
WHERE deleted_at IS NULL`, which replaces 0002's
`labels_project_id_name_live_key` on the exact name, whose rule it holds
(two names equal exactly fold alike). A deleted label's name, in any
case, may be taken again; a label may take its own name in another case.

- **What "ignoring case" means.** The folded name is typed entry's `Key`
  (`internal/cli/typed`), computed in the same order:
  `casefold(btrim(regexp_replace(normalize(name, NFC), '<white space>+',
  ' ', 'g'), ' '))`. That is Unicode's composed form (an accent typed as a
  combining mark is the accented letter), each run of white space one
  space and none around the name (white space is the 25 characters of
  Unicode's `White_Space` property, Go's `unicode.IsSpace`, each named in
  the bracket expression by its escape, so no character class or
  collation decides it), then Unicode's simple case folding, character by
  character. Under the builtin `C.UTF-8` locale of every Gray database
  (the `collation:` rule, section 8) `casefold` folds simply, never fully:
  `ß` stays `ß` (so `Straße` and `STRASSE` are two names) while `ẞ` folds
  to it; dotted capital `İ` and dotless `ı` have no simple folding and stay
  themselves (`İstanbul` and `istanbul` are two); final sigma, sigma and
  capital sigma are one, as are the Kelvin sign and `k`, the micro sign
  and `μ`, the long s and `s`. `lower()` would not do: it keeps final
  sigma, the micro sign, the long s and the iota subscript apart from the
  letters they fold with, and would let a project hold two names typed
  entry reads as one. `Key` maps each character to the least member of its
  simple folding orbit and `casefold` to the orbit's folded member, two
  representatives of the same classes, so the two agree wherever their
  Unicode tables do.
- **Where they differ.** Postgres 18 reads Unicode 16, Go's tables
  Unicode 15. `TestLabelKeyIsTypedEntrysKey` (`internal/clitest`) compares
  the two over every Unicode scalar value, the composed and decomposed
  forms of every character with a canonical decomposition in either's
  tables (each also upper- and lower-cased), every white space character
  inside, around and doubled in a name, and the characters that look like
  white space but are not (zero width space, word joiner, the Mongolian
  vowel separator and others, which stay). The database is never looser:
  no two names `Key` makes one are two to the database. It is stricter in
  48 groups of names, every one owed to Unicode 16: 28 case pairs (22 of
  the Garay script, U+10D50 to U+10D65 with U+10D70 to U+10D85; four Latin,
  `ɤ` U+0264 with U+A7CB, `ƛ` U+019B with U+A7DC, U+A7CC with U+A7CD, U+A7DA
  with U+A7DB; one Cyrillic, U+1C89 with U+1C8A; and the ligature `ﬅ`
  U+FB05, which Unicode 16 folds to `ﬆ` U+FB06, two characters Go's tables
  have without that folding) and 20 compositions of Unicode 16's new
  scripts (Todhri 2, Tulu-Tigalari 7, Gurung Khema 8, Kirat Rai 3), which
  Postgres composes and Go's tables do not know. A project can then hold
  only one of such a pair, which typed entry would have told apart;
  nothing is ambiguous. The test fails if either side's Unicode version
  changes, so that the comparison is made again.
- **Immutability.** `normalize`, `regexp_replace`, `btrim` and `casefold`
  are immutable, as an index needs, and depend only on Postgres's Unicode
  tables, which change only with a major release. One of a newer Unicode
  can fold or compose a few characters differently: chiefly ones Unicode
  16 left unassigned, and now and then a folding added between two
  existing characters, as Unicode 16 added U+FB05's. After such an
  upgrade, if any live label's name holds a character whose folding or
  composition changed, the owner rebuilds the index by hand (`REINDEX
  INDEX gray.labels_project_id_folded_name_live_key`, which no migration
  may run), and the runbook's pre-flight query lists any labels that then
  clash.
- **Errors.** The server reads the clashing label first
  (`internal/store`'s `createLabelTakenSQL`, `renameLabelTakenSQL`, the
  index's expression character for character), so that its refusal can
  name it: 400 `VALIDATION_ERROR`, `{"name": ["a label named \"urgent\"
  already exists in this project"]}`, the existing label as it is spelled,
  quoted as Go quotes a string, the same whether the two are spelled
  alike or not. A name another request gave a label between that read and
  the write reaches the index, which `ops` maps to the same field without
  the name. The read finds the project's labels through the new index by
  `project_id`, the folded comparison a filter: under row-level security
  Postgres does not evaluate the folding functions, which are not
  leakproof, before the policy, so it reads every live label of that one
  project, never another's.
- **Plans.** Every plan that read labels through 0002's index by
  `project_id` reads the new one so: while `gray.labels` has never been
  analyzed, a task's labels are looked up through it with the membership
  array as the index condition, as they were through 0002's (the trap in
  `api/CLAUDE.md`, "A task's labels are looked up one link at a time"),
  and with statistics through `labels_pkey`. The plan tests hold every
  statement in both statistics states.
- **Existing rows.** The migration counts the live labels that share a
  project and a folded name first, after taking `gray.labels` with 0012's
  lock loop, and refuses with 23505 naming the index and the count before
  Postgres would refuse with a detail quoting a name. Like 0012 it never
  renames or merges a label, since which name to keep is the person's,
  and like 0012 it leaves version 14 recorded as dirty when it refuses,
  applying nothing: only a lock failure is recorded at the previous
  version again. Its pre-flight query (`docs/deploy-runbook.md`, "A
  migration that checks existing rows") lists such labels, in live and
  deleted projects, before it runs.

Project names are not unique, exactly or ignoring case, and 0014 leaves
them so. The same ambiguity exists, `/home` naming both `Home` and `home`
(or two projects named `Home`), but not the same remedy: a label's names
are scoped by its `project_id`, a column of its own row, while a
project's names would have to be unique among the projects a user is a
member of, which `project_members` decides, and a unique index cannot
reach across the two tables. An index on `created_by` would hold only
while no project is shared, which the membership table exists to allow.
So two of a caller's projects may share a name, the CLI lists both with
their ids (CLI design, 6.1), the web app offers nothing in place of a new
one, and typed entry leaves a `/name` word that names two in the title
with its note.

## 7. The public `tasks` view

`api.tasks`, one row per live, non-expired task the current user can see:

`id`, `title`, `description`, `project` (the project's name), `labels`
(`text[]`), `priority`, `due_date` (the displayed date, after `bump_today`),
`due_time`, `is_overdue`, `is_ready`, `is_recurring`, `completed_at`,
`created_at`, `updated_at`.

Definitions *(my calls)*:

- Completed tasks **are** in the view, with `completed_at` set. Soft-deleted
  and expired tasks are not.
- `is_overdue`: the task is not completed and its displayed due date is
  before today, or it has a `due_time` and that moment has passed. A
  `bump_today` task is therefore never overdue by date, only by time of day.
  `due_date` and `due_time` are a date and a time on the user's clock, in
  the user's zone; "that moment has passed" compares instants, not clock
  readings (migration 0013). A timed task's due moment is the first
  instant at which the user's clock shows its displayed due date and time.
  The task is overdue once that moment has passed, strictly: not at the
  instant itself, and from a microsecond later. It then stays overdue:
  - a time the clock shows once is overdue once that instant has passed;
  - a time the clock repeats, in the hour (or half hour, or two) the
    user's zone falls back, is overdue once its first occurrence has
    passed, and stays overdue through the second pass;
  - a time the clock skips, in the gap the zone springs forward over, has
    no such instant: it is overdue from the moment the clock jumps past
    it, the end of the gap, that moment included (in America/Chicago,
    02:30 on 2026-03-08 from 03:00 CDT);
  - a due time of 24:00 is the next midnight, and the task is overdue at
    that midnight itself, because its displayed due date is then past.

  That is how a person reads a deadline: it has passed once the clock has
  passed it, and it does not un-pass when the clock is set back. It is not
  Postgres's own reading of `(due_date + due_time) AT TIME ZONE zone`,
  which (the Postgres 18 documentation, Appendix B.2, "Handling of Invalid
  or Ambiguous Timestamps") gives a skipped time the UTC offset in force
  just before the change and a repeated one the offset in force just after
  it, the later of the two instants either way: Chicago's skipped 02:30 at
  03:30 CDT, and a repeated 01:30 at its second occurrence, an hour after
  the clock first passed it. So the view holds a timed task overdue when
  its date and time are earlier than the user's clock now reads, which
  decides every time the clock shows once and every skipped one; or when
  its date and time, read with the UTC offset in force a day before them,
  name an instant earlier than now at which the clock showed them, which
  for a repeated time is its first occurrence. That instant is checked
  because, for a time within a day after a fall-back, it is an hour early,
  and the clock then showed another time. An untimed task is overdue once
  the user's date is past its displayed due date, from that midnight
  itself. `TestIsOverdueAcrossDaylightSaving` holds the view to all of
  this, to the microsecond, in zones whose changes are an hour, half an
  hour (Australia/Lord_Howe), two hours (Antarctica/Troll) and at midnight
  (America/Santiago), and
  `TestPostgresReadsASkippedOrRepeatedTimeAsTheLaterInstant` pins
  Postgres's own reading. Readiness, expiry, bumping and the displayed due
  date compare whole dates in the user's zone.

  Two limits are known and accepted. An untimed task's `is_overdue`, like
  date-based expiry and `bump_today`, follows the user's current date, and
  in the few zones whose fall-back once crossed midnight
  (America/St_Johns, America/Goose_Bay and America/Moncton before 2011,
  Antarctica/Casey in 2010) that date went back for about an hour, so
  those could flip back for that hour; no change in tzdata 2026f from 2011
  to 2200 does so. And the timed reading assumes a zone's changes are more
  than a day apart: were a future tzdata to put a fall-back within 24
  hours plus its length of another change, a task would be overdue late,
  never early, and nothing would fail. The closest changes today are 167
  hours apart.
- `is_ready`: true when there is no ready date or lead, or when the ready
  point (the date, or due date minus lead) is today or earlier. It ignores
  completion.
- `is_recurring`: `rrule` is set.

The computed logic lives once, in an internal view `gray.tasks_computed`
that carries every column *(my call)*. The server reads task lists from it,
and `api.tasks` selects its conservative subset from it, so expiry, bumping
and readiness are never reimplemented in Go.

`gray.tasks_computed` is owned by `gray_views` and is **not**
`security_invoker`, the same arrangement as `api.tasks`: Postgres checks
the tables under an invoker view as the current user even when it is
reached through another role's view, so `gray_filter` would be refused.
RLS still binds, because `gray_views` cannot bypass it and the policies
read the caller's `app.current_user_id`.

*Migration 0011:* `api.tasks` reads `gray.tasks_computed`
through a sub-query aliased `fence` that ends in `OFFSET 0` and names its
15 columns, so that Postgres never pushes a filter's condition into it: a
filter's expressions run only on rows the policies have passed, whatever
the plan, and each column a filter names is computed once a row. `WHERE
NOT is_expired` stays outside the fence. `gray.tasks_computed`'s `labels`
and `label_ids` look each live link's label up by its id in a `LATERAL`
sub-query ending in `OFFSET 0`, which cannot become a join, so no plan
reads every user's labels along an index to build them. Both views are
`security_barrier` and owned by `gray_views`.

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
- the database's default collation, and that of every column in `gray`
  and `api` with one of its own, is the builtin provider's, ICU's or
  libc's `C`, `POSIX` or `C.UTF-8`, and every such column's is
  deterministic (the `collation:` rule; server design, section 9.2);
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
- The tool is `golang-migrate` with its embedded-file source, because
  identity already uses it. This project's schema is migrations 0001 to
  0005.

## 10. Tests

Run against `postgres:18` in Docker through Testcontainers, built by running
the real migrations (no schema snapshot). Tests connect as `gray_app`, never
the owner, except to seed and assert.

Migrations run in tests as a **non-superuser** owner with `CREATEROLE` and
`BYPASSRLS`, mirroring `neondb_owner`. A superuser would hide the ownership
and grant problems in 5.4. That owner gives `gray_app` its login, with a
password generated at run time, as the manual step does on Neon.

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

*(my call, following Haruspex)* One repository: `api/` (the Go module,
its path in `api/go.mod`) and later `cli/` and `web/`. This project
creates `api/` with the migrate subcommand, the safety-check package, a
test-database package, and the migrations in `api/migrations/`, inside the
module because Go can only embed files inside its own module. CI includes
secret scanning.

## 12. Known open items

These do not block this project. Each needs a decision in the project named.

- **Subtasks across projects (when subtasks are built).** `parent_task_id`
  is a single-column key, so nothing yet keeps a subtask in its parent's
  project.
- **Migrating two databases in one cluster at the same moment can fail.**
  The migration lock is per database, while roles belong to the cluster, so
  two first-time migrations can race to create them. It does not arise on
  Neon, where each branch is its own cluster; the tests serialise it.
- **What the safety check does not enforce.** It checks structure, not
  content: any single policy on a table satisfies it; it does not check the
  grants of `gray_app` and `gray_filter`, `security_barrier` on the views,
  or who may execute `ensure_user` and `create_project`. Tests pin all of
  these for the migrated state, so a bad migration fails CI, but drift made
  by hand in a live database would not stop the server from starting.
