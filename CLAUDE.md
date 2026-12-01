# Working on Gray Tasks

Standing rules and known traps for anyone changing this repository, person or
agent. Read them before you change the schema. `README.md` says what the
project is and how to run it; the design is in
`docs/superpowers/specs/2026-11-30-schema-design.md`.

Users filter their tasks with real SQL `WHERE` clauses, so the database is the
security boundary: roles, grants and row-level security are what keep one
user's rows from another. Treat every change to them as a security change.

## Commands

Run these from `api/`, as CI does:

```sh
gofmt -l .               # must print nothing
go vet ./...
go test -count=1 ./...
```

- Always pass `-count=1`, never `-count=2` or more. The test cache cannot see
  the database, and `internal/dbtest/nologin` fails by design on a second run
  in the same binary, because it then finds the roles already created.
- The database tests need Docker. Without it they skip; with
  `GRAY_REQUIRE_DOCKER=1`, as in CI, they fail instead.
- `TestCheckForeignTable` always skips, because a foreign data wrapper needs a
  superuser to create. The tests use a superuser only to create the test owner
  role and the test databases. Migrations and seeding run as the test owner,
  which is not a superuser and so cannot create a foreign data wrapper, and
  the behaviour under test runs as `gray_app`, the role the server uses.

## Standing rules

### Database

- Postgres 18, the version the production database on Neon runs; the tests
  use `postgres:18-alpine`. Use no Neon-only feature, so the database stays
  portable.
- Migrations are plain SQL files, `api/migrations/NNNN_name.up.sql`, embedded
  in the binary; they live inside the Go module because Go cannot embed files
  outside it. There are no down migrations. To change the schema, add a new
  migration; never edit one that may have been applied somewhere, because a
  database records only the version it reached and would silently differ.
- There are three roles: `gray_app` (the server), `gray_views` (owns the
  views) and `gray_filter` (runs users' filters). Each is `NOSUPERUSER
  NOBYPASSRLS NOCREATEDB NOCREATEROLE NOINHERIT` and owns no table.
  Migrations create them `NOLOGIN` and set no password; enabling `gray_app`'s
  login is a manual step described in `README.md`.
- Roles belong to the whole Postgres cluster, not to one database, so
  migrations create each one only when it is missing.
- Tables and functions live in schema `gray`. The public views live in
  schema `api`, which holds nothing else. `gray_filter` has no `USAGE` on
  `gray` and no privilege on its tables; it reads only through `api`.
- Every table in `gray` has `id uuid PRIMARY KEY DEFAULT gen_random_uuid()`,
  `created_at`, `updated_at` and `deleted_at`, all `timestamptz`, with
  `updated_at` kept by a `BEFORE UPDATE` trigger that calls
  `gray.set_updated_at()`. Every table has both `ENABLE` and `FORCE ROW LEVEL
  SECURITY`.
- Enumerations are `text` columns with a named `CHECK`, never Postgres enum
  types, because a value can later be removed from a `CHECK` but not from an
  enum type.
- Nothing is ever hard-deleted. `gray_app` never gets `DELETE` on anything;
  a row is deleted by setting its `deleted_at`.
- `gray_app`'s `UPDATE` grants are per column. A new column a user may edit
  needs its own `GRANT UPDATE (column)`. Identity and attribution columns are
  never granted, because otherwise one mass-assignment bug in the server
  could rewrite who a row belongs to. They are `id`, `created_at`,
  `updated_at`, `idp_user_id`, `personal_project_id`, `created_by`,
  `author_id` and `actor_id` on every table that has them; `user_id` on
  `filters`; `task_id` and `project_id` on `task_events` and `comments`;
  `task_id`, `label_id` and `project_id` on `task_labels`; and `project_id`
  on `labels`. The one `project_id` that is granted is `tasks.project_id`,
  because moving a task to another project is an edit a user may make. The
  foreign keys' `ON UPDATE CASCADE` carries the move to the task's
  `task_events`, `comments` and `task_labels` rows.
- `gray_app`'s `INSERT` grants are per column too, so a new column a request
  may set needs its own `GRANT INSERT (column)`. `id`, `created_at`,
  `updated_at` and `deleted_at` are never granted, so a server bug can
  neither choose a row's id, which could collide with another user's row and
  reveal it, nor backdate a row nor create it already deleted; nor is
  `task_events.occurred_at`, whose default is the record of when the event
  happened. A row that should start deleted, in a test too, is inserted live
  and then soft-deleted. Who did it (`created_by`, `author_id`, `actor_id`,
  `filters.user_id`) is insertable, and the INSERT policies require it to be
  the current user, so the server cannot attribute a row to someone else.
- A live `task_labels` row's label must be in the row's project. The
  `check_task_label_in_project` trigger enforces it for live rows only,
  raising SQLSTATE 23514 with the constraint name
  `task_labels_label_in_project`; a plain foreign key keeps `label_id`
  pointing at a label. A soft-deleted row does not pin its task, so a task
  whose labels have been removed can move, while one with a live label
  cannot: the cascade would carry the label to a project it is not in. The
  server removes a task's labels before moving it.
- Saved filters live in `gray.filters` and belong to one user, not to a
  project, so its policies compare `user_id` with `gray.current_user_id()`
  where the other tables test project membership.
- A task's `ready_lead_days` lies between 0 and 3,660 and its `due_date` and
  `ready_date` between 1900-01-01 and 2200-12-31. Keep any new date or
  interval a view computes with bounded too: one row whose arithmetic leaves
  the range of a date makes every read of the view fail.
- `gray_app` cannot write `project_members`, which only the `SECURITY
  DEFINER` functions write, and can only read and insert `task_events`, which
  is append-only.
- The current user is the transaction-local setting `app.current_user_id`,
  set with `SELECT set_config('app.current_user_id', $1, true)` as the first
  statement of each request's transaction, and read only through
  `gray.current_user_id()`. That function returns `NULL` when the setting is
  missing or not a uuid, so every policy fails closed. Never set it for a
  whole session: Neon's pooler shares one session among many clients.
- The `SECURITY DEFINER` functions are exactly `gray.is_project_member`,
  `gray.ensure_user` and `gray.create_project`, each with
  `SET search_path = gray, pg_temp`. They work only because their owner, the
  migrating role, bypasses row-level security, which is why
  `gray-server migrate` refuses to run as a role that does not.
- `PUBLIC` may execute no function in `gray`; each role gets `EXECUTE` on
  what it needs. `gray_filter` may execute only `gray.current_user_id` and
  `gray.is_project_member`, which the views and the policies call.
  `gray_views` may execute none: a function in a view or a policy runs as
  the caller, not as the view's owner, so it never calls them.
- `gray_app` is a member of `gray_filter`, so the server can `SET LOCAL ROLE
  gray_filter` to run a filter, and of no other role. `gray_views` and
  `gray_filter` are members of no role.
- Nothing may depend on `gray_filter` being unable to call `set_config`. The
  migrations revoke it from `PUBLIC` only where the owner is allowed to, which
  on Neon it may not be. What keeps a filter from changing the role or the
  current user is the server's filter parser and its allowlist of functions.
- `PUBLIC` holds no `TEMPORARY` privilege on the database, so no weak role
  can create a temporary object that shadows a name on a search path that
  lists `pg_temp` first. The migration revokes it only where the migrating
  role may, so, as with `set_config`, nothing may depend on it: functions
  still pin their `search_path` or bind their names when created.
- `api.tasks` is a compatibility promise, because users' saved filters are
  written against it. Add a column to it only if you are prepared to keep it
  forever, and never rename or remove one.
- No secret, password or connection string is ever committed. Tests generate
  their passwords at run time.

### Server

- `api/internal/filter/pgparse` is the only package that may import the
  Postgres parser library, `github.com/pganalyze/pg_query_go/v6`; other
  packages use its `Node`, `Walk` and `Kind`, and a test in it fails if
  anything else imports the library. The library is C, so the server is
  built with cgo because of it. Nothing the CLI will import may depend on
  that package, so that the CLI stays pure Go.
- The C parser has no stack guard of its own: deep enough input overflows
  its stack and kills the process, which `recover` cannot catch. So
  `pgparse` caps input size (`MaxInputBytes`) and tree depth (`MaxDepth`),
  and raises the default thread stack from a C constructor; the server calls
  `pgparse.CheckStack` at start-up. Never raise those caps without re-running
  `TestWorstCaseShapes` on musl, which has the smallest thread stacks: the
  `Go (musl)` check does that.

### Tests

- Tests connect as a superuser only to create the test owner role and the
  test databases. Migrations in tests run as `gray_owner`, which has
  `CREATEROLE` and `BYPASSRLS` but is not a superuser, mirroring Neon's
  `neondb_owner`; a superuser would hide ownership and grant mistakes.
- Tests that need Docker skip with a clear message when it is unavailable,
  or fail when `GRAY_REQUIRE_DOCKER` is `1`.
- Every database in one test binary shares the cluster's roles. A test that
  changes a role's attributes or memberships must undo the change when it
  ends, as `alterRoles` in the safety check's tests does, and must not run in
  parallel with other tests.
- `internal/dbtest/nologin` must stay alone in its package. It needs a
  cluster where the roles do not exist yet, and any other test in its binary
  could create them first.

### Repository

- Work on a branch; `main` changes only by pull request. The `PR Checks`
  workflow reports three checks, `Go`, `Go (musl)` and `Secrets`. Once the
  workflow has run, the `main` ruleset should require all three by name, so
  keep those names stable:
  a renamed check would no longer satisfy the rule, and the rule would wait
  for a check that never reports.
- Pin every GitHub Action to a full commit SHA, with its version in a
  trailing comment, and pin any downloaded tool to a version and checksum.

## Traps

- **Policies must not filter on `deleted_at`.** Postgres checks an updated
  row against the `SELECT` policies too, so a policy that hid deleted rows
  would make the soft-delete `UPDATE` itself fail. Views and queries filter
  deleted rows instead.
- **Functions inside a view run as the caller, not as the view's owner;**
  only table access uses the owner's rights. So a view must not call a
  function that reads a table its caller cannot read. This is why
  `gray.tasks_computed` finds the user's time zone by joining `gray.users` in
  its body rather than through a function.
- **A function that a policy or a view calls must be executable by every
  role that reads through them,** since it runs as the caller. Revoke
  `EXECUTE` from `PUBLIC` on every new function in `gray` and grant it per
  role, as the existing migrations do: default privileges cover only
  functions the migrating role itself creates.
- **A new table in `gray` needs row-level security enabled and forced and at
  least one policy, or the safety check fails.** A table of any kind in `api`
  fails it regardless.
- **A new view in `api` must be owned by `gray_views`.** Owned by the
  migrating role, which bypasses row-level security, it would show every
  user's rows; the safety check reports it. Make it `security_barrier` too,
  like the existing views, so a user's filter cannot see the rows the view's
  own conditions leave out.
- **Neither existing view is `security_invoker`, and an `api` view cannot
  be.** `gray.tasks_computed` and `api.tasks` are plain `security_barrier`
  views owned by `gray_views`. Postgres checks an invoker view's tables
  against the current user, even when the view is reached through another
  view, and `gray_filter` holds nothing in `gray`.
- **Creating or replacing a view owned by `gray_views` needs grants a
  superuser never notices.** The migrating role must be able to `SET ROLE
  gray_views`, which `0005_views` grants it (`WITH SET TRUE, INHERIT FALSE`).
  To create a view: grant `gray_views` `CREATE` on the schema, create the
  view, grant `SELECT` on it to the roles that read it, `ALTER VIEW ... OWNER
  TO gray_views`, then revoke the `CREATE`. Grant before handing it over,
  because afterwards the migrating role, which does not inherit `gray_views`,
  can no longer grant on it. To replace a view: grant `gray_views` `CREATE`
  on the schema, `SET ROLE gray_views`, `CREATE OR REPLACE VIEW`, `RESET
  ROLE`, then revoke the `CREATE`. `CREATE OR REPLACE` keeps the existing
  grants, but it replaces the view's options with the ones the statement
  gives, so restate `WITH (security_barrier = true)` in it or the option is
  dropped. The safety check does not look at `security_barrier`;
  `TestViewOptions` in `api/internal/dbtest/view_test.go` does. It asserts
  that `api.tasks` and `gray.tasks_computed` are the only views and that each
  has exactly the option `security_barrier=true`, so it fails on a dropped
  option, and a new view must be added to it. `gray_views` also needs
  `SELECT` on any table a view reads that it cannot read yet. The tests
  migrate as a non-superuser, so a missing grant or role step fails them,
  and so does a view that loses `security_barrier` or is left with the wrong
  owner.
- **The time zone rule lives in the `check_iana_timezone` trigger on
  `gray.users`,** which accepts only `UTC` and `Area/Location` names and
  fires on every insert and on every update of `timezone`. `gray.ensure_user`
  has no check of its own and relies on the trigger. The table's `CHECK`
  accepts any zone Postgres understands, abbreviations included, so it is not
  enough on its own.
- **The label trigger runs before the policies.** A `BEFORE` row trigger
  fires before a row is checked against row-level security, so a
  `task_labels` write naming a label the writer cannot see fails with the
  trigger's 23514, not a policy's 42501, and no write as `gray_app` reaches
  the `task_labels` INSERT policy; a test disables the trigger in its own
  database to reach it. The trigger is not `SECURITY DEFINER` and runs as
  the writer, under row-level security, so a label the writer cannot see
  counts as not in the project. In a move's `ON UPDATE CASCADE`, Postgres
  runs it as the table's owner, which sees every label.
- **Tests use `db.App`, and `db.Owner` only to seed and assert.** `db.Owner`
  bypasses row-level security, so a test that reads or writes through it
  proves nothing about access. Run a request as a user with `db.AsUser`,
  which sets `app.current_user_id` transaction-locally as the server will.
- **A new `SECURITY DEFINER` function must be added to `allowedDefiners` in
  `api/internal/schemacheck/check.go` and to the list in section 5.3 of the
  schema design,** and must declare `SET search_path = gray, pg_temp`, or
  the safety check fails. Keep such functions rare: each runs with its
  owner's rights, which bypass row-level security.
- **`gray_app` must be a member of `gray_filter` and of no other role,**
  directly or through another role. Any other role is one the server could
  `SET ROLE` to, escaping row-level security, and the safety check fails on
  it. The migrating role's membership of `gray_views` is expected.

## The schema safety check

`api/internal/schemacheck` inspects a database through a connection and
returns every problem it finds, not just the first, each prefixed with its
rule. The server, once built, will run it at start-up as `gray_app` and
refuse to start on failure. Today it runs in the tests, so a schema change
that breaks a rule fails `TestCheckPassesOnMigratedDatabase`. Its rules:

- `role:` The connected role is not a superuser, has none of `BYPASSRLS`,
  `REPLICATION`, `CREATEROLE` and `CREATEDB`, owns no relation, and is a
  member, directly or through other roles, of no role but `gray_filter`.
  `gray_views` and `gray_filter` exist, are not superusers, have none of
  those four attributes, cannot log in, and are members of no role.
  `gray_views` owns nothing but views in `gray` and `api`. Each role with
  faults gets one problem that lists them all. The tests cannot give a role
  `REPLICATION` or `CREATEDB`, because only a role that has the attribute
  may grant it and the test owner has neither, so those two are covered by
  `api/internal/schemacheck/roles_test.go` instead.
- `rls:` Every table and partitioned table in `gray` has row-level security
  enabled and forced and at least one policy. Any table in `api` is a
  problem, and so is any foreign table in `gray` or `api`, because
  row-level security cannot be enabled on one.
- `view:` In every schema except the system ones (`pg_catalog`,
  `information_schema`, and those whose names start with `pg_toast` or
  `pg_temp`), every view is `security_invoker` or owned by `gray_views`. No
  materialized view may exist, because one is read without row-level
  security.
- `definer:` In the same schemas, every `SECURITY DEFINER` function is on the
  allowlist, matched by schema, name and argument types, and sets
  `search_path` to exactly `gray, pg_temp`.
- `execute:` `PUBLIC` holds `EXECUTE` on no function in `gray`.
- `migration:` `public.schema_migrations` has one row, at the newest
  migration in the build, not marked dirty.

The `view:` and `definer:` rules skip objects that belong to an extension,
since those are the platform's, but not in `gray` and `api`, so that an
object there cannot be hidden by adding it to an extension.
