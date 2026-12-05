# Working on Gray Tasks

Standing rules and known traps for anyone changing this repository, person or
agent. Read them before you change the schema, the server, the
command-line client or the web app. `README.md` says what the project is
and how to run it; the designs are in `docs/superpowers/specs/`: the
schema's in `2026-11-30-schema-design.md`, the server's in
`2026-11-30-server-design.md`, the CLI's in `2026-12-01-cli-design.md`,
the web app's in `2026-12-03-web-design.md` (its section 16 records what
the build changed).

Users filter their tasks with real SQL `WHERE` clauses, so the database is the
security boundary: roles, grants and row-level security are what keep one
user's rows from another. Treat every change to them as a security change.

## Commands

Run these from `api/`, as CI does:

```sh
gofmt -l .               # must print nothing
go vet ./...
go test -count=1 ./...
go test -race -count=1 ./...
go test -count=1 -run '^$' -fuzz '^FuzzParse$' -fuzztime 30s ./internal/filter/
go test -count=1 -run '^$' -fuzz '^FuzzRepeatRule$' -fuzztime 30s ./internal/rules/
```

and, from the repository root, `make types-check`; after changing the
command-line client, also `make cli-check` and `make cli-test`, which the
`CLI` job runs; after changing the web app, `make web-check` and `make
web-e2e`, which the `Web` job runs (Node from `web/.nvmrc`: `nvm use` in
`web/`, and `make web-install` once); after changing the CLI's repeat
words (`internal/cli/dates`), `make repeat-cases`, which rewrites the web
app's fixture (see "Web app").

- Always pass `-count=1`, never `-count=2` or more. The test cache cannot see
  the database, and `internal/dbtest/nologin` fails by design on a second run
  in the same binary, because it then finds the roles already created. A
  second `go test` command, such as the race run, builds new binaries with
  their own database containers, so it is safe.
- The database tests need Docker. Without it they skip; with
  `GRAY_REQUIRE_DOCKER=1`, as in CI, they fail instead.
- The bash completion test (`cmd/gray`) needs bash and the
  `bash-completion` package. Without them it skips; with
  `GRAY_REQUIRE_BASH_COMPLETION=1`, as in the `CLI` job, which installs
  the package, it fails instead.
- The web app's end-to-end suite (`internal/webtest`) needs, besides
  Docker, the built app (`make web-install`, then `npm run build` in
  `web/`, or `GRAY_WEB_DIST` naming a build) and the pinned browser (`make
  e2e-browser`, which downloads it once into `bin/chrome/`). Without either
  it skips, saying which and how to get it; with `GRAY_REQUIRE_BROWSER=1`,
  as `make web-e2e` and the `Web` job set, it fails instead. It never
  builds or downloads anything itself, so `go test ./...` stays as fast
  and offline as before. After changing the web app, the server's
  handling of `/`, `/oauth` or cookies, or anything the suite drives, run
  `make web-e2e` from the root: it builds the app, fetches the browser if
  missing, and runs the suite (about 40 seconds once Docker's image is
  pulled). A `web/dist` older than the app's sources is refused, so the
  suite never passes against a stale build. A failing step's message has
  the page's address, text and last console lines; with
  `GRAY_WEBTEST_ARTIFACTS` naming a directory, a screenshot too (the `Web`
  job keeps them).
- The manifest tests (`internal/deploytest`) need `kustomize` on `PATH`, at
  the version the `Go` job pins (5.8.2). Without it they skip; with
  `GRAY_REQUIRE_KUSTOMIZE=1`, as in CI, they fail instead. After changing
  anything under `k8s/` or either Cloud Build file, run them with it set.
  After changing the `Dockerfile` or the server's start-up, run
  `make smoke-image` from the root.
- Before a pull request that adds or changes a database test, run the whole
  suite once under a CPU limit, since CI is slower than a laptop and
  timing-sensitive tests have failed there: every Postgres container the run
  starts held to half a CPU (`docker update --cpus 0.5` on each, as `docker
  events --filter type=container --filter event=start --filter
  image=postgres:18-alpine --format '{{.Actor.ID}}'` reports it starting;
  Docker 29 has no `{{.ID}}` there, and with it the loop throttles nothing,
  silently: check one container's `HostConfig.NanoCpus` is 500000000; only
  your run's, if the daemon is shared: a
  test binary prints its `Test SessionID`, and its containers carry it as
  the label `org.testcontainers.sessionId`), and `GOMAXPROCS=1
  GRAY_REQUIRE_DOCKER=1 go test -p 4 -count=1 -timeout 30m ./...`. A test
  that fails only there is timing-sensitive: make it assert counts or plan
  shapes instead of time, or widen a deadline that only bounds a hang;
  never skip it. CI gives each package's tests an explicit `-timeout`, 15m
  in the plain run and 10m under the race detector, each sized in
  `.github/workflows/pr-checks.yml` from a measurement, and the `Go` job,
  which runs the suite twice and fuzzes, has 30 minutes in all.
- Some database tests are slow by design:
  `TestMembershipMigrationGivesUpAndIsRetried` waits out migration 0011's
  30 seconds of lock attempts, and `internal/store`'s plan tests build and
  seed a database per shape and statistics state
  (`TestEveryStatementReadsOnlyTheCallersRows` 80 of them;
  `TestRequestsReadOnlyTheCallersRows` and `TestColumnsMatchTheView`
  several each). Keep a new shape's tables small (see "Tests"). These test
  Postgres's plans and the rows it reads, not Go's concurrency, so their
  files (`internal/store`'s `statements_db_test.go`,
  `requests_db_test.go`, `weights_db_test.go`, `list_plans_db_test.go` and
  `home_plans_db_test.go`) are built `//go:build !race`, and run in the plain run only. A new test
  of that kind goes in one of them or in a file with the same line; what
  they share with the package's other tests lives in a file without it
  (`plans_db_test.go`), and both builds must compile: `go vet ./...` and
  `go test -race -count=1 -run xxx ./internal/store/`.
- Measurements made by hand, never in CI, are test files tagged
  `//go:build measure` (`internal/ops/measure_*_test.go`,
  `internal/store/measure_*_test.go`); each file's comment gives its
  command, and the design that asked for it records the results. No other
  build compiles them, so run `go vet -tags measure ./...` after changing
  anything they call.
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
- A migration file holds no transaction control: no `BEGIN`, `COMMIT`,
  `ROLLBACK`, `SAVEPOINT` or other statement that starts or ends a
  transaction, and function bodies dollar-quoted, not `BEGIN ATOMIC`; no
  statement that commits as it goes or refuses a transaction (`CALL`,
  `VACUUM`, `REINDEX`, anything `CONCURRENTLY`); and, after 0011, at least
  two statements, unless `oneStatementMigrations` lists it with a reason
  (`TestMigrationsAreOneTransaction`, which reads each file's top-level
  statements as Postgres splits them). golang-migrate sends each file as
  one string. Postgres runs a string of two statements or more as one
  implicit transaction, in which a `COMMIT` inside a `DO` block or a
  procedure fails (2D000) and `CONCURRENTLY` and `VACUUM` refuse to run
  (25001), so a file that fails leaves nothing of itself behind
  (`TestSeveralStatementsCannotCommitPartway`); a string of one statement
  it runs outside a transaction block, where a `DO` block may `COMMIT`
  partway and `CREATE INDEX CONCURRENTLY` commits between its phases.
  `migrate.Up` relies on it: when a migration fails while running with
  SQLSTATE 55P03 (a lock timeout or `NOWAIT`) or 40P01 (a deadlock), the
  error is that of running the file the record names, the record is dirty,
  and the file is one transaction by those rules (`oneTransaction` in
  `internal/migrate`), it records the previous version again, not dirty,
  and still fails, so that the next run, such as the migrate Job's retry,
  starts the migration over (`TestUpUndoesOnlyALockFailure`,
  `TestUndoLockFailureActsOnlyOnItsFilesOwnError`). Any other failure,
  57014 among them, stays recorded as dirty, for a person to repair
  (`README.md`, "When a migration fails").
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
  `task_events`, `comments` and `task_labels` rows. `users.username`,
  identity's username, is granted too (migration 0010), though no request
  may set it: sign-in stores it, as the signed-in user under the
  `users_update` policy, which allows that user's own row only, and it
  decides nothing about who owns a row or who may sign in (`id`,
  `idp_user_id` and the allowlist's `sub` do, and stay ungranted).
  `wire.UserPatch` has no such member, so `PATCH /me` refuses it.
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
  cannot: the cascade would carry the label to a project it is not in. So
  a move first retires (soft-deletes) every live `task_labels` row of the
  task, links to deleted labels included, and then changes `project_id`;
  deleting a label retires its live links too.
- A task has at most 50 live `task_labels` rows: the
  `check_task_label_count` trigger (migration 0008) counts the task's
  live links whenever a row becomes one, raising 23514 as
  `task_labels_max_per_task`. It first locks the task's row `FOR NO KEY
  UPDATE`, so two writers adding links at once wait for each other, and
  the second's count, a new statement, sees the first's links. That is
  sound at `READ COMMITTED`, the level of every server transaction; at
  `REPEATABLE READ` the count reads the transaction's snapshot and can
  miss a link committed after it. Keep every transaction that writes
  `task_labels` at `READ COMMITTED`. Like every trigger function in `gray`
  it holds no `EXECUTE` grant, since Postgres does not check that
  privilege when a trigger fires (`TestFunctionGrants`).
- Short ids and task references read `gray.tasks` one of the caller's
  projects at a time, through the index on `(project_id, id)` (migration
  0009), so their cost depends on the caller's own tasks, never on other
  users'. A get and a resolve find a task's neighbours by probes whose row
  comparisons with the project only that index can serve
  (`internal/store/tasks.go`, `shortID`): written as a bound on `id` alone,
  Postgres may walk the primary key through other users' tasks. A list
  finds its page's short ids by one window over the caller's tasks, read
  project by project by equality on `project_id` (`listTasksSQL`); that
  read has no bound on the id, and goes through the index only because
  every transaction turns sequential scans off (`firstStatement`). Without
  the setting it scanned every user's tasks for a caller with one project
  beside another user's many tasks; `TestListReadsOnlyTheCallersTasks` and
  `TestRequestsReadOnlyTheCallersRows` pin it, one database per shape, each
  with a control that scans without the setting.
- Saved filters live in `gray.filters` and belong to one user, not to a
  project, so its policies compare `user_id` with `gray.current_user_id()`
  where the other tables test project membership.
- A task's `ready_lead_days` lies between 0 and 3,660, its `due_date` and
  `ready_date` between 1900-01-01 and 2200-12-31, and its `completed_at` is
  no earlier than 1900-01-01 00:00 UTC (migration 0007,
  `tasks_completed_at_range`). Keep any new date or interval a view
  computes with bounded too: one row whose arithmetic leaves the range of a
  date makes every read of the view fail.
- `gray_app` cannot write `project_members`, which only the `SECURITY
  DEFINER` functions write, and can only read and insert `task_events`, which
  is append-only.
- The current user is the transaction-local setting `app.current_user_id`,
  set by the first statement of each request's transaction, `SELECT
  set_config('app.current_user_id', $1, true), set_config('role', 'none',
  true), set_config('statement_timeout', '9s', true),
  set_config('lock_timeout', '5s', true), set_config('jit', 'off', true),
  set_config('enable_seqscan', 'off', true)` (`internal/db`'s
  `firstStatement`, which `TestFirstStatement` pins), and read only through
  `gray.current_user_id()`. That function returns `NULL` when the setting is
  missing or not a uuid, so every policy fails closed. Never set it, or any
  other setting, for a whole session: Neon's pooler shares one session
  among many clients.
- The server's pool closes a connection after 4 minutes unused
  (`maxConnIdleTime` in `internal/db`) and keeps no minimum open
  (`MinConns` and `MinIdleConns` 0), whatever the connection string says;
  `TestOpenDropsIdleConnectionsBeforeTheDatabaseSuspends` pins both. Neon
  suspends a compute after 5 minutes of inactivity and may count an open
  idle connection as activity, so never raise the idle time to 5 minutes or
  more, set a minimum, or add anything that uses a connection at idle.
- The `SECURITY DEFINER` functions are exactly `gray.member_project_ids`,
  `gray.ensure_user` and `gray.create_project`, each with
  `SET search_path = gray, pg_temp`. They work only because their owner, the
  migrating role, bypasses row-level security, which is why
  `gray-server migrate` refuses to run as a role that does not.
  `gray.member_project_ids()` (migration 0011, which dropped
  `gray.is_project_member`) is the current user's live memberships as a
  `uuid[]`, and `'{}'`, never `NULL`, when there is no current user, a
  malformed one or no live membership, so every policy that compares with
  it fails closed (`TestMemberProjectIDs`, `TestFilterRoleFailsClosed`).
- `PUBLIC` may execute no function in `gray`; each role gets `EXECUTE` on
  what it needs. `gray_filter` may execute only `gray.current_user_id` and
  `gray.member_project_ids`, which the views and the policies call; holding
  no `USAGE` on `gray`, it cannot call them by name
  (`filterRoleCannotTouchTables`), and the filter's allowlist refuses them
  too. `gray_views` may execute none: a function in a view or a policy
  runs as the caller, not as the view's owner, so it never calls them.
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
  their passwords at run time, even ones for a database that does not
  exist: a literal one trips the `Secrets` check. A finding in history that
  is not a secret is silenced by its exact fingerprint in `.gitleaksignore`,
  with a comment saying what it was; never by a path or a pattern.

### Server

- `gray-server serve` connects as `gray_app` only. It never holds the
  owner's credential and never applies a migration; only `gray-server
  migrate` does, as the owner.
- pgx uses `QueryExecModeExec`, one round trip and no prepared statements,
  because the connection may be Neon's transaction-mode pooler. `db.Open`
  and `db.OpenWith` force it whatever the connection string says, and set
  the pool's `MaxConns` explicitly (`DATABASE_MAX_CONNS`, default 12).
  `db.OpenWith` takes any size from 1; the floor of 8 is enforced by
  `config.Load` and again by `serve`, which refuses to start under it.
- No database work outlives its request. Every transaction's first
  statement sets a 9-second statement timeout and a 5-second lock timeout,
  for the transaction only; either ending a statement (SQLSTATE 57014 or
  55P03) is `TIMEOUT`. A filter's 2-second timeout lives inside its
  savepoint and gives way to the transaction's when the savepoint rolls
  back; `store` also ends a filter's statements 3 seconds in from its own
  side, and a filter ended by either bound is the filter's "took too
  long", never a server error. When a request's context ends during a
  statement, the pool sends Postgres a cancel request at once and keeps
  the connection (`db`'s `cancelOnContextEnd`); pgx's default closes the
  connection instead, cancelling as it closes, so the pool must open
  another.
- Every route that needs a caller takes one of its user's request slots
  (`httpx.RequestLimiter`, wired in `api.Handler` from the route table)
  after sign-in and before the database: at most 4 per user and
  `DATABASE_MAX_CONNS` less 4 in all, waiting at most 2 seconds before
  `BUSY`. Its body is read before the slot (`httpx.BodyBuffer`: 2-second
  read deadline, 4 bodies per user), so a slow body holds no slot.
  Sign-in's user lookups, which come before any slot, run once per subject
  however many requests ask (single flight) and at most
  `auth.MaxUserLookups` (2) at once; the 4 connections the slots leave are
  those 2 and 2 for the probes. A request holds at most one pooled
  connection at a time; keep it so, or a user could hold more than 4.
- There is no authorization in Go. Row-level security decides what a
  caller may see or change; a row it hides is `NOT_FOUND`, exactly as if it
  did not exist, and Go never compares a row's owner or member with the
  caller.
- A refresh ends a session, clearing the token and refresh cookies, only
  when identity answers `invalid_grant` with status 400 (remembered for
  60 s), or the refresh cookie cannot be one this server set. RFC 6749
  (section 5.2) gives that code 400, identity sends it with no other
  status, and its integration guide ends a session on that pair alone.
  Every other answer, `invalid_grant` with any other status among them (a
  proxy's or a bug's), a redirect, a 5xx, a 429, a timeout or another OAuth
  error, is no verdict: it sets `refresh_backoff` and keeps the session
  (`callRefresh`, `TestOtherRefreshFailuresBackOffAndKeepTheSession`).
- A task returned to a caller is read through `gray.tasks_computed`, never
  `gray.tasks`, so readiness, expiry and bumping are computed in one place.
  `store` reads `gray.tasks` only for what the view cannot give: a write's
  locking read and its checks, roll-forward's candidates, and, since they
  must include deleted tasks, the short ids, task references, and the
  tasks of a deleted label's project, through which its links are found
  (`unlinkLabelSQL`).
- Errors are wrapped with context and never discarded. No panics outside
  `main`. `context.Context` is the first parameter of anything that does
  I/O.
- Logging is `log/slog`. Never log tokens, cookies, secrets, email
  addresses, connection strings, filter text or filter results. A Postgres
  error is logged by its SQLSTATE and identifiers (constraint, table,
  schema, column, routine), never by its message or detail, which can quote
  a value a statement read or was given. The rule has no exception, in
  either command: a failed migration, the health check's failed ping and a
  refusal to start are logged so too. `db.LogAttrs` gives any error's
  attributes so, keeping the error's own text with the Postgres error's cut
  out of it, or dropping the text when a wrapper copied the message instead
  of wrapping it; `api`, which may not import `db`, has its own copy for the
  ping (`pingErrorAttrs`). golang-migrate's error copies Postgres's message
  and detail, and the migration's whole SQL, into its own text, so a failed
  migration is logged by the Postgres error's identifiers and
  golang-migrate's `line` (`migrateErrorAttrs`,
  `TestAFailedMigrationLogsNoPostgresText`).
- The packages import one another only as this table says. Only two rules
  have tests, `TestWireImports` and `TestLibraryImportedOnlyHere`; keep the
  rest in review.

  | Package | May import from this module |
  |---|---|
  | `wire` | nothing: the standard library and `github.com/google/uuid` only, since the CLI imports it |
  | `webwire` | `wire` only, besides what `wire` may import |
  | `config`, `db`, `httpx`, `rules`, `filter/pgparse` | nothing |
  | `filter` | `filter/pgparse` |
  | `store` | `filter`, `wire` |
  | `ops` | `db`, `filter`, `rules`, `store`, `webwire`, `wire` |
  | `auth` | `config`, `db`, `httpx` |
  | `api` | `auth`, `config`, `httpx`, `ops`, `webwire`, `wire` |
  | `cmd/gray-server` | what it wires; the only importer of `api` |
  | `cmd/gentypes` | `webwire`, `wire` |

  Three packages are test files only, imported by nothing:
  `internal/clitest` and `internal/webtest` (each may import the server's
  packages, which they start, and `wire`; only `webtest`'s files import
  `github.com/chromedp/chromedp`, `TestTheBrowserDriverStaysInTests`), and
  `internal/deploytest` (`internal/config` alone).

- The error envelope is `{"error":{"code","message","fields"?}}`, and its
  codes are the `Code` constants of `internal/httpx`: `VALIDATION_ERROR`
  (400; 405 with `Allow`), `UNAUTHORIZED` (401 with no caller, 403 with
  one), `NOT_FOUND` (404), `CONFLICT` (409), `BUSY` (429), `TIMEOUT` (503),
  `DATABASE_ERROR` (500) and `UNKNOWN_ERROR` (500). `BUSY` and `TIMEOUT`
  carry `Retry-After: 1`. A new code goes in `httpx`'s `const` block as a
  string literal, in `ops`' if an operation returns it, and in
  `api.httpError`'s conversion; then run `make types`.
- The wire format: snake_case members; ids are UUID strings; dates
  `YYYY-MM-DD`, times of day `HH:MM`, timestamps RFC 3339 and in UTC with
  `Z` in responses; every member of a response present, `null` for no
  value; arrays never `null`; `Cache-Control: no-store` on every `/api`
  and `/oauth` response; bodies at most 1 MiB. Lists take `limit`
  (default 200, at most 1000), `offset`, and `sort` and `order` from an
  allowlist.
- In a request type, a patch member is a `wire.Optional` and every other
  optional member a pointer or slice, each tagged `omitzero`, so that a
  client encoding one (the CLI imports `wire`) leaves out what it did not
  set rather than sending `null`. The server reads an absent member and a
  `null` one alike, except in a patch, where `null` clears. No response
  type is tagged `omitzero` or `omitempty`.
- Every struct in `wire` is listed in `wire.Types()`, every struct in
  `internal/webwire` in `webwire.Types()`, and every patch member the
  server refuses as null in `wire.NonNullable()`; tests fail otherwise.
  `web/src/api/types.gen.ts` is generated from them by `make types`, each
  of `webwire`'s marked as the web app's own, and CI fails when it is
  stale. Never edit it by hand.
- The web app is served by `internal/api`'s router fallback from
  `WEB_DIST` (`webapp.go`; server design 7.5), not by the route table:
  `index.html`, read once at start-up, only for `GET` and `HEAD` of a path
  that is not the server's (`/api` or `/oauth`, or under either, compared
  ignoring case) and has no extension, with `no-store` and the app's own
  policy; files only from an `os.Root`, only with an extension in
  `fileTypes`, each with its explicit `Content-Type`, never `.html` or
  `.map`; anything else, a missing asset included, the JSON 404. Every
  other response keeps the API's `default-src 'none'`.
  `TestServerPathsNeverFallThrough` and `TestWhatIsNeverServed` pin it.
- Routes under `/api/internal` are the web app's own (web design 8.2): not
  the public API, free to change with the web app, and never called by the
  CLI or any other client. Their types live in `internal/webwire`, apart
  from `wire`, which the CLI imports and whose import graph may not hold
  `webwire` (`TestCLIDependencyGraph`). Each is a `GET` `User` route
  (`TestTheRouteTableIsExactly`); the app's writes go through `/api/v1`.
- Field limits, which the filter's cost bounds rest on: a task's title 1 to
  500 characters after trimming; a description and a comment's body at
  most 20,000; project, label and filter names 1 to 100 after trimming; at
  most 50 labels on a task (`ops.MaxLabelsPerTask`). The database enforces
  the maxima a filter can reach too (migration 0008): the title, the
  description, project and label names, and the 50 live labels. The
  server's rules beyond them (not blank after trimming, no NUL, a
  comment's and a filter's lengths) are Go's alone. `TestFieldLimitsAgree`
  (`internal/dbtest`) fails when the database's limits, the Go limits and
  the cost model's sizes disagree; never raise one without re-deriving the
  filter's bounds (the header of `internal/filter/allowlist.go`) and
  adding a migration. A label's name, after trimming, also may not look
  like a date shortcut's body: one or more ASCII digits and then one of
  `d`, `w`, `m` or `y`, in either case (`3d`, `10W`), so that in typed
  task entry `+3d` is always a date and any other `+name` a label. Go
  (`rules.IsDateShortcutName`), gray (`dates.IsShortcutBody`, before
  sending) and the database, for live labels (migration 0012,
  `labels_name_not_a_date_shortcut`, matched with literal bracket
  expressions and `~`, so no collation decides it), refuse it alike;
  `TestLabelNameRuleAgrees` and `TestIsShortcutBodyIsTheServersRule` fail
  when they disagree. Change the three together.
- Filter limits: input at most 2,000 bytes; tree depth at most 50 and at
  most 500 nodes; work per row at most `filter.MaxRowWork`; a 2-second
  statement timeout; at most 50,000 matching ids; one filter at a time per
  user and four per process, waiting at most 2 seconds before `BUSY`, on
  top of the request's own slot.
- The filter's plan-size bound (`maxPlanNodes`, 40,000, on what Postgres
  plans and starts before the first row) counts each column the filter
  names at its weight once (`columnWeights` in
  `internal/filter/allowlist.go`: the expression the fence in `api.tasks`
  computes for it once a row), and every reference and copy at
  `plainColumnWeight` (3), besides what Postgres adds that the parse tree
  lacks: a simple `CASE`'s comparisons, a missing `ELSE`, a date keyword's
  cast, and a gating `Result` (`planAroundAFilter`, 32). A weight is the
  most the column's first reference added to the plan in
  `TestColumnsMatchTheView`'s databases (an empty one and three seeded
  shapes, each with statistics and without), plus a quarter; the same test
  holds that a second reference or a copy adds at most 2 nodes, which rests
  on the fence, and that the model never counts fewer nodes than Postgres
  plans. Within `maxExpandedNodes` no filter counts more than 8,273, so the
  plan budget refuses nothing while the fence stands; `FuzzParse` holds
  every count to 4 times the evaluated size plus 273, and
  `TestPlanNodesAreBoundedByTheEvaluatedSize` the weights' sum. Never raise
  a weight or `maxExpandedNodes`, or remove the fence, without re-deriving
  that bound (the comment on `columnWeights`).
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
- When Docker answers "No such image" to `testdb`'s container start, which
  a create racing another test binary's pull of the image can be told,
  `testdb` pulls the image itself, reading the pull to its end and failing
  on any error the pull reports, and starts once more (`startPostgres`).
  It retries on that answer alone, and only once. CI pulls the image
  before the tests (`TestCIPullsTheImageFirst`), so it is not raced there.
- Every database in one test binary shares the cluster's roles. A test that
  changes a role's attributes or memberships must undo the change when it
  ends, as `alterRoles` in the safety check's tests does, and must not run in
  parallel with other tests.
- `internal/dbtest/nologin` must stay alone in its package. It needs a
  cluster where the roles do not exist yet, and any other test in its binary
  could create them first.
- `testdb` creates every database with the builtin provider's `C.UTF-8`,
  which the `collation:` rule requires, so text in a test database sorts by
  code point (`'B' < 'a'`), as in production. No test may expect a
  locale's order.
- A test that checks a plan, or the rows a statement reads, runs its
  statements through `internal/db`'s `WithUser` (a `db.Pool` opened on the
  test database's `AppURL`), so that they run under the first statement's
  settings, sequential scans and JIT off among them, as the server's do.
  `testdb`'s `AsUser` sets only the current user; it is for seeding and for
  tests of access. A test that cannot use `WithUser` says why in its
  comment, as `planReader` (`internal/store/filterquery_db_test.go`) does:
  it reads plans from a connection's notices, and relies on the filter's
  savepoint turning both settings off again.
- Plan tests assert counts and plan shapes (rows read, loops, node types,
  where an expression sits), never time, so that a slow runner cannot break
  them, and run and explain a filter under `planTestTimeout`, a minute
  (`TaskIDsMatchingWithin`), not the filter's own 2 seconds, which a loaded
  runner has exceeded on a filter of 3 ms. Each shape gets its own database,
  since data that does not tempt a scan can hide a shape that does, and each
  runs in both statistics states: `testdb`'s `Unanalyzed` before seeding (it
  turns autovacuum off, and fails if any table already has statistics) and
  `Analyze` after. Keep every table of one under 30,000 rows, which
  `ANALYZE` reads whole; above that it samples, and plans change between
  runs. A test that relies on a setting or a fixture to forbid a plan
  includes a control showing the plan without it, as
  `TestRequestsReadOnlyTheCallersRows`' "the control scans" does; if the
  control stops failing, the fixture no longer tests what it claims.
- A new kind of request, or a new statement in one, goes in
  `everyRequest` (`internal/store/statements_db_test.go`), as
  `internal/ops` composes it from the store's functions.
  `TestEveryRequestCallsEveryStoreFunction` reads store's source and fails
  on an exported function that takes a `pgx.Tx` and that no request there
  calls, unless `notInEveryRequest` says why.
  `TestEveryStatementReadsOnlyTheCallersRows` runs every kind in 40 small
  databases in each statistics state. It records every statement a request
  sends and replays them with `EXPLAIN (ANALYZE)`, and it reads the plans
  Postgres reports as the request runs (`testdb.ExplainNested`, through
  `auto_explain`), which add what `EXPLAIN` shows as one node: the bodies
  of the `SECURITY DEFINER` functions, triggers' queries and foreign keys'
  checks. Every scan of a table of `gray` in any of those plans must be an
  index scan bounded by an equality on its index's leading column
  (`testdb.LeadingWalks`), with no exception; and
  `gray.member_project_ids()`'s body, which every policy runs once a
  statement, must read `project_members` through
  `project_members_user_id_idx` by `user_id` (`readsMembershipsByUser`;
  `TestRequestsReadOnlyTheCallersRows` holds it in the larger shapes too).
  Its `array_agg` has no `ORDER BY`, and must not get one: with one,
  Postgres skip scanned `project_members_project_id_user_id_key` on
  `user_id`, through every project's entries, in every small database
  with statistics; the array is only ever compared with `= ANY`. Sign-in's
  statements are `auth`'s, which store's tests may
  not import: `TestSignInReadsOnlyByKey` (`internal/auth`) holds them the
  same way, with the checks shared through `testdb`. A plan that shows in
  few databases is caught in most runs, not in every run: the label join
  of the membership design's problem 19 showed in 2 to 5 of 40 databases a
  run in the final review's four runs, and at 2 in 40 all 40 databases
  miss it in about one run in eight ((38/40)^40, 13%), at 5 in 40 in one
  in two hundred. A failure there, even once, is real; a pass is evidence,
  not proof. A new task read or filter shape also goes in
  `shapeRequests` (`internal/store/requests_db_test.go`), which
  `TestRequestsReadOnlyTheCallersRows` runs beside another user's 14,000
  tasks in one project or over 200, and beside a few, bounding the rows it
  reads.
- `internal/webtest` is the web app's end-to-end suite, test files only
  (its one other file, `doc.go`, holds the package comment), like
  `internal/clitest`, whose harness it copies: the real handler over one
  shared test database a binary, the stub identity, no `t.Parallel`. It
  serves the built app on a loopback port with `APP_BASE_URL` that
  address, and drives Chrome for Testing's `chrome-headless-shell` through
  `github.com/chromedp/chromedp`, which only its test files may import
  (`TestTheBrowserDriverStaysInTests`; neither binary links it). A user
  signs in through the browser, by the server's real `/oauth/login`, the
  stub identity and the callback, never by planted cookies; each person
  is a tab in a browser context of their own (`NewTab`). Cookie names come
  from `auth.CookieNames`.
- The browser is pinned by version and by the SHA-256 of each platform's
  archive (`CHROME_VERSION` and `CHROME_SHA256_*` in the `Makefile`,
  which the suite reads to refuse a browser left by an older pin);
  `scripts/fetch-chrome.sh` downloads only from
  `storage.googleapis.com/chrome-for-testing-public` and refuses an
  archive that differs. Google publishes no checksums for these archives,
  so a pin is trust on first download: to move to a newer browser, take
  the newest Stable version at least a week old from
  `known-good-versions.json`, download every platform's archive, check
  each archive's MD5 against the `x-goog-hash` Google's storage reports
  for it, and record the SHA-256s with the version in one commit. Never
  write a checksum not computed from a downloaded archive.
- In the suite, the browser reaches loopback only (every host name,
  `localhost` included, resolves to nothing; no proxy), runs in a fixed
  zone and locale (`testZone`, Asia/Tokyo; `testLocale`, en-GB) whatever
  the machine's, and gets none of the test's environment. Every wait is on
  a condition, polled and bounded by `stepTimeout`, and fails saying what
  it waited for; never a sleep. A date a flow expects comes from the
  user's `today` by the database's clock (`Harness.Me`), never Go's clock.
  Elements are found by ARIA role and accessible name, as the browser
  computes them (`Button`, `Field`, `Row`, `Panel`...), never by CSS
  class or test id: a screen keeps the names the design and the suite's
  flows give its controls. Seed and assert through `Ops`, as the test's
  own user, or `DB.Owner` scoped to that user's rows.
- Every flow of version 1 runs. A flow written ahead of its screen (the
  next phases, web design 12) is skipped with `waitsFor(t, "…")`, naming
  what it waits for; when the screen merges, deleting that line is the
  change, and a failure then means the screen and its design disagree.
- The roles and accessible names the suite finds elements by are a
  contract, listed in `docs/web-accessible-names.md`: a screen keeps them,
  and a change to one changes the suite and that list in the same commit.
- `internal/rules` is checked against a second, deliberately naive reading
  of repeat rules, `refEval` in `reference_test.go`: it walks the calendar
  a day at a time, and decides each mode's anchor and lower bound, `UNTIL`,
  the range of dates and which rules have a BY part from the rule's text
  and the server design's section 8 alone.
  `TestPublicFunctionsAgainstTheReference` runs each shape of rule
  `ValidateRule` accepts (`refShapes`) through the public functions, and
  `FuzzRepeatRule` compares their answers with the reference's, within 400
  days, for any rule `ValidateRule` accepts; the `Go` job fuzzes it for 30
  seconds (see "Commands"). Keep the reference independent: it shares
  nothing with the code it checks but `Date` and the mode constants, never
  calls `parseRule`, the rrule library or any other non-test code of the
  package, and changes only where that section does, or the two readings
  agree by construction. A shape `ValidateRule` newly accepts, a part, a
  value or a combination, goes in `refShapes` and `refRuleOf` and is read
  by `refEval`, or no comparison ever sees it. `wire`'s `FuzzParseDate`
  and `FuzzParseTimeOfDay`, which hold the parsers to `time.Parse`, run as
  seed tests only: CI fuzzes neither.
- `FuzzParse` refuses an accepted filter whose rough work (`roughWork` in
  `internal/filter/fuzz_test.go`, an upper bound worked out apart from the
  cost model) is over twice `filter.MaxRowWork`. It counts an `ARRAY[...]`
  operand by its elements, not its bytes (`elements`), and any other array
  at one element a byte: counted by its bytes,
  `labels @> ARRAY['<800 bytes>','b']` came out far over the budget the
  model rightly keeps it under, and the fuzz step failed on code nothing
  had changed. Keep each figure an upper bound, but not one so loose that
  it refuses what the model rightly accepts, and add any input it wrongly
  refused to the seeds.
- A test that changes `slog`'s default logger, with `slog.SetDefault` or
  by running `serve`, which sets it, first calls its package's
  `keepLoggers(t)` (`auth`, `api` and `api_test`, `httpx` and
  `cmd/gray-server` each have one, and their `captureLogs` and `debugLogs`
  call it), and never puts back `slog.Default()` alone. `slog.SetDefault`
  with a handler of its own also sends the `log` package's output to that
  handler, and putting the old default back does not undo it, since that
  default writes through the `log` package: every later log line in the
  binary went to the first capturing test's buffer, and a test that failed
  under load left no line saying why
  (`TestCapturingLogsPutsTheLoggersBack`). A new package whose tests
  capture logs copies it.
- A test in `internal/ops` that asserts dates against a user's today reads
  it through the external tests' `today()` (`tasks_test.go`), or calls
  `ops.AwayFromMidnight` (`midnight_test.go`) itself, as `newOpsEnv` does
  for its user A. Such a test reads today once and the server reads it
  again at every action, so a run across midnight in the user's zone
  compares dates a day apart. When the user is in `UTC` and midnight is
  under an hour away, `AwayFromMidnight` moves every user of the test's
  database then in `UTC`, as the owner, to `Etc/GMT+12`, where it is the
  same date and about 11:00, so no test reaches the next midnight; so a
  test must not assert after the call that a user's zone is `UTC`, and a
  UTC user made after it is not moved. A user in a zone its test chose
  cannot be moved, and gets a weaker guarantee: within a minute of that
  zone's midnight the call waits for midnight to pass, enough for a test
  that takes seconds and not for a longer one.
- Tests built on `auth`'s `testEnv` give the user lookup a minute, for its
  turn and in all (`generousLookupTime`), not the server's 2 s and 5 s
  (`lookupWait`, `lookupTimeout`). Many sign a new user in, in a database
  just made, and under load `gray.ensure_user` and the username's update
  took longer than 5 s: the lookup's context cancelled the statement
  (57014), and the request was answered 500 with no caller. So no test may
  rely on the production limits being generous: in `auth`, build it on
  `testEnv`. A test of the limits sets its own (`lookup_test.go`), and
  `TestTheLookupLimitsAreTheProductions` pins `New`'s 2 s and 5 s and
  `MaxUserLookups`' 2: change it with them.

### Deployment

`README.md`'s "Deploying" says how it works; `docs/deploy-runbook.md` is
what the owner does by hand. Treat every change to `k8s/` as a change to
who can reach what.

- The base, `k8s/base`, is all a bifrost preview renders, and must keep to
  what bifrost's renderer requires: a Deployment named `gray` whose one
  container is named `gray`, with an image starting
  `us-central1-docker.pkg.dev/ethans-services/containers/gray:`; exactly
  one volume, `secrets-store`, mounted once on that container; no `env:`
  on the container, only `envFrom`; exactly one ConfigMap; no Job, no
  service account, nothing about migrations; and every kustomize
  reference a plain relative path inside `k8s/base`.
- The owner's connection string reaches only the migrate Job, and only as
  a file: its SecretProviderClass, `gray-<env>-migrate`, has no
  `secretObjects`, only the Job mounts it, and the Job names the file in
  `DATABASE_URL_FILE`. Never sync it to a Kubernetes Secret or mount it in
  the Deployment.
- The application's synced Secret, `gray-<env>-secrets`, has exactly the
  keys `DATABASE_URL`, `IDP_CLIENT_ID` and `IDP_CLIENT_SECRET`: bifrost
  copies it into every preview, which reads it through `envFrom`.
- No ConfigMap sets a secret, `DATABASE_URL_FILE` (a preview's migrate
  initContainer would then have both variables, which `migrate` refuses)
  or `SHUTDOWN_DELAY` (the 40-second grace period is sized for its
  default).
- A new environment variable the server must receive goes in each
  environment's `k8s/<env>/configmap-env.yaml` (design section 8, and the
  `section8` table in `internal/deploytest/config_test.go`). If a preview
  needs a value other than staging's, it also goes in bifrost's registry
  entry for `gray`, under `env`. Every key a manifest sets must be one
  `config.Load` reads; `TestEnvironmentVariablesAreOnesTheServerReads`
  fails otherwise.
- Every probe, and every uptime or other periodic check, asks
  `GET /api/live`, never `GET /api/health`: `/api/health` pings the
  database, and a call every few seconds or every minute keeps Neon's
  compute from ever suspending, which on the free tier exhausts the month's
  compute and then suspends production. `TestBaseProbes` refuses
  `/api/health` anywhere under `k8s/`. Nothing the server does on its own,
  on a timer or at idle, may touch the database either.
- The image runs as user 1001 with a read-only root file system, so the
  server must never write to disk.
- Every image the build or CI pulls is pinned by digest, with its tag and
  the command that resolved it in a comment: the `Dockerfile`'s three
  stages (the web app's Node, Go, and the runtime), the Cloud Build
  builder and BuildKit, and the smoke test's Postgres
  (`TestTheImageBuildsTheWebApp` checks the `Dockerfile`'s). The Go tests'
  containers are named by tag: `internal/testdb` runs `postgres:18-alpine`,
  the tag the smoke test pins, and Testcontainers its reaper by the tag its
  release names. The `Go` and `Web` jobs pull that Postgres tag once before
  their tests (`TestCIPullsTheImageFirst`).
- The image holds the web app's build output alone, `/app/web`
  (`ENV WEB_DIST`), never Node or a package; its Node stage runs
  `npm ci --ignore-scripts`. `.dockerignore` sends all of `web/` but its
  installed packages, builds and secret-shaped files (`.npmrc`, `.env*`,
  `*.pem`), tests included, because Tailwind reads every file there for
  class names: leave one out and the image's CSS differs from the one the
  `Web` job tested (`TestTheBuildContextIsWhatTheImageReads`).
- `internal/deploytest` is test-only (its one non-test file holds the
  package comment) and may import `internal/config` and nothing else from
  this module.
- `k8s/argocd/` is applied by hand, never synced. Until the second merge of
  the first deploy, neither Application names an image and `seeded` in
  `internal/deploytest/argocd_test.go` is false; that merge adds the seed
  to both and sets `seeded` to true in the same commit.

### Command-line client

`README.md`'s "The command-line client" says how it is used; section 14 of
its design records every change made while it was built. Every byte it
shows and every request it makes is a user's data or sign-in: treat a
change to its output, its storage or its requests as a security change.

- The gray binary's import graph, the non-test code of `cmd/gray` and
  `internal/cli/...`, holds no package of this module but `wire` and
  `internal/cli/...`, and none of the server's third-party libraries; the
  test-only packages (`fakeapi`, `store/storetest`, `signin/signintest`,
  `picker/pickertest`, `internal/golden`) never appear in it.
  `TestCLIDependencyGraph` checks it, with cgo on and off, for each of the
  `Makefile`'s `CLI_TARGETS` and for windows/amd64; a new test-only package
  goes in its `testOnly` list. `_test.go` files may import server packages;
  only `internal/clitest` imports both sides, and nothing imports it.
- gray is pure Go: it builds with `CGO_ENABLED=0` (`TestCLIBuildsWithoutCgo`),
  and every library it links has no cgo.
- Code that differs by operating system lives only in the named file sets
  of `osFileSets` (`api/internal/cli/portability_test.go`): `prefs/timezone`,
  `prefs/lock`, `store/perm`, `store/keychain`, `signin/lock`,
  `signin/browser`, `signin/page`, `picker/terminal`, `picker/discard` and,
  for tests, `picker/pickertest/pty`. A set's files together build exactly
  once on each of darwin, linux and windows. No other file may name an
  operating system in its name or build constraint, compare
  `runtime.GOOS`, import `golang.org/x/sys`, use `syscall` beyond
  `SIGTERM`, `SIGHUP`, `SIGQUIT` and `EPIPE` (which exist everywhere),
  call `Chmod` or `Perm`, or name a Unix path
  (`TestOSSpecificCodeIsTagged`).
- Every byte of text from outside gray (the server, identity, a keychain,
  the environment, the disk) passes through `termtext.Clean`, directly or
  through `render`, before it reaches a terminal, and whatever is cut or
  wrapped to fit is measured by `termtext.MaxWidth`, an upper bound. Only
  `render` and `picker` write control sequences; the picker's are the five
  fixed strings of `picker/draw.go`, never built from data
  (`TestOnlyRenderWritesEscapes`, `TestThePickerWritesOnlyItsOwnSequences`).
  A new write to an output stream, cobra's printing and completion
  messages included, is refused by `TestEveryPrintSiteIsKnown` and
  `TestEveryStreamUseIsKnown` until it is in `printSites` or `streamSites`
  with why it is safe.
- A token is never printed, logged, put in an error, written to
  `config.toml`, passed in another program's arguments or set in the
  environment. Token-bearing state is a `store.Secret` (its value behind a
  function, out of every printer's reach) or behind a function value,
  never in a plain or pointer field; `cmd/gray/secrets_test.go` fails on a
  token-bearing value handed to a printer, and on any `%p`. Tests compare
  tokens through `Reveal()`, never with testify's `Equal`, whose diff
  prints them.
- Never call `slog.SetDefault` or `log.SetOutput` after `SystemEnv`, which
  sends the standard logger nowhere: net/http writes to it, quoting what a
  server sent, which can be the request's own `Authorization` header. For
  the same reason gray refuses to run with a `GODEBUG` holding
  `http2debug` or `http1debug`.
- Only `signin.Session`, under the cross-process lock, spends a refresh
  token, and only at the token endpoint derived from this run's
  `GET /api/v1/config`, never one read from the stored record. A refresh
  whose outcome is unknown is not sent again in that command.
- The file store refuses where it cannot check a file's owner and mode
  (every operating system but macOS and Linux), and refuses a token file or
  a directory others can read or write rather than tightening it.
- A request that is not safe to repeat is never retried. Repeatable: every
  `GET`, `POST /filters/validate`, every `PATCH`, `PUT /tasks/{ref}/labels`,
  and complete and skip when they carry an occurrence date. Not
  repeatable: every create (`POST` to `/tasks`, `/projects`,
  `/projects/{id}/labels`, `/tasks/{ref}/comments`, `/filters`), reopen,
  move, every `DELETE`, and complete and skip without an occurrence date.
  A request that may have been applied (a `TIMEOUT`, a failure after it was
  sent, an answer gray cannot read) is reported as "may or may not have
  been made" with how to check (`render.Unknown`). One invocation has at
  most 4 requests in flight (`client.MaxInFlight`, the server's per-user
  cap); a command that fans out goes through its one `Client`.
- Request bodies are `wire` types, and the server refuses a member it does
  not know: a new request member reaches users as soon as a CLI built with
  it ships, so deploy the server first.
- Every command that deletes goes through `confirm`, and refuses before
  any request when it would have to ask and cannot (`mayAsk`). Nothing
  asks or reads stdin unless stdin and stderr are both terminals
  (`canAsk`), and a command given no task reference refuses before any
  request when there is none (`needTask`). Every command is in
  `askingRows` or `neverAsks` of `api/internal/cli/noterminal_test.go`;
  add a new one there.
- Nothing typed before the picker or a question was shown answers it: raw
  mode discards pending input as it begins, the picker discards again
  before its first frame and ignores keys for `picker.Settle` after it,
  and `confirm` waits `picker.Settle` and discards before it asks. Both
  wait on `Env.After`, which tests make immediate; a test types its keys
  once the frame or the question is drawn.
- Every command's help has examples (`TestEveryCommandHasExamples`); each
  parses (`TestEveryExampleParses`) and runs against the real server
  (clitest's `TestEveryExampleWorks`), and README.md's must too
  (`TestReadmeExamplesWork`, `TestReadmeNamesOnlyRealCommandsAndFlags`).
  A new command needs examples that run.
- A completion's value is one shell-safe word (`completionWord`) or an id:
  bash inserts values unquoted. Dynamic completion is registered only when
  cobra's `__complete` runs, because cobra's table of flag completions is
  process-wide.
- gray's `msgOccurrenceGuard` must equal the server's `msgChanged` in
  `api/internal/ops/task_actions.go`, which `TestTheOccurrenceGuardIsTheServers`
  reads from the server's source; change them together.
- Tests never use the production default server: every test `Env` names
  its own server and `fakeapi.LoopbackOnly()`, which refuses any host that
  is not loopback (`TestTestEnvRefusesRealHosts`). They never wait on the
  real clock: waits go through an injected clock (`Env.Now`, `Env.After`,
  a client's `Sleep`, `testing/synctest`) or poll with a deadline that is
  never reached. A timed wait on a condition variable ends on a flag its
  timer sets under the lock (`pickertest`'s `waitUntil`), never on a
  comparison with the clock, which can miss the timer's one wake-up and
  wait for ever: CI's pty tests hung so for ten minutes. Every wait on a
  child process or a pseudo-terminal has a bound that fails the test, and
  the child is killed when the test ends. `internal/clitest` shares one database per test binary, so
  it has no `t.Parallel` (`New` refuses one) and scopes every assertion to
  the test's own user (`OwnCount`, `OwnTask`). `fakeapi`'s routes follow
  `api.Routes()` (`TestFakeAPIRoutesExistOnTheServer`).
- No literal invisible or control character in a `.go` or `.sql` file
  (`TestNoHiddenCharactersInSource`): write the eight-digit escape
  `\U0000XXXX`, since some editing tools turn `\uXXXX` into the literal
  character.

### Web app

`README.md`'s "The web app" says what it is and how to run it; the web
design's section 16 records every change made while it was built. Every
byte it shows came from a user, and it runs with the user's session:
treat a change to what it renders, stores or sends as a security change.

- **Text from the server is rendered as text, never as HTML.** No
  `dangerouslySetInnerHTML`, `srcDoc`, `innerHTML`, `outerHTML`,
  `insertAdjacentHTML`, `setHTMLUnsafe`, `document.write`, `eval`, `new
  Function`: ESLint refuses them in `src/` (`eslint.config.js`), and
  `src/lint-rules.test.ts` proves each rule fires. A description or a
  comment is linkified by splitting its text into strings and `<a>`
  elements for `http` and `https` URLs only (`lib/linkify.tsx`).
- **No credential in JavaScript.** The session is the server's HttpOnly
  cookie: the app never reads or writes `document.cookie` or
  `cookieStore` (lint refuses both, tests included), sends no
  `Authorization`, and stores no token anywhere. Sign-in is a top-level
  navigation to `/oauth/login`.
- **Every request goes through `src/api/client.ts`.** ESLint refuses
  `fetch`, `XMLHttpRequest`, `WebSocket`, `EventSource` and `sendBeacon`
  anywhere else but tests. The client sends only to this page's own
  origin, under `/api/v1` or `/api/internal`, with `credentials:
  "same-origin"`, follows no redirect, and gives every request but a
  `GET` `Content-Type: application/json`, body or none (the server's
  cross-site rule; `client.test.ts` asserts it for every method, and
  `routes.test.ts` covers every route function's method, path, body and
  kind).
  At most 3 requests are in flight per tab, first in first out, and a
  retry's wait holds no slot (`queue.ts`, `MAX_IN_FLIGHT`; the server
  allows a user 4). It retries by the CLI's rules (`retry.ts`): `BUSY`
  once, for any request, after `Retry-After`; `TIMEOUT`, no answer in 30
  seconds, or an edge's 502 to 504 once, only for a read or a repeatable
  write (every `PATCH`, setting labels, and complete or skip naming its
  occurrence, with the CLI's history check after a retry, `history.ts`);
  any other write whose outcome is unknown is reported as "may or may not
  have been made", never retried. A new route function goes in
  `routes.ts` with its `kind`.
- **The page's policy.** `index.html` carries its own
  Content-Security-Policy (`appPolicy` in `api/internal/api/webapp.go`):
  scripts, styles, fonts, images, the manifest and requests from this
  origin only, no inline script, `frame-ancestors 'none'`. So: no other
  origin (fonts and icons are bundled), no inline script (the first-paint
  script is the file `public/theme.js`), no data: URL (Vite's
  `assetsInlineLimit: 0`), no source map, no service worker. The built
  output's test, `scripts/dist.test.ts` (`npm run test:dist`, after the
  build), holds `web/dist` to that, and the end-to-end suite fails its
  flows on any violation the browser reports. `scripts/smoke-image.sh` keeps a copy of
  the policy, which `TestSmokeTestKnowsTheAppPolicy` holds equal.
- **The refetch gate.** Reading a task list, or a task, runs the server's
  roll-forward (`ops.ListTasks`, `ops.GetTask`), after which the server
  may refuse an Undo. So every invalidation of a list or a task goes
  through `RefetchGate` (`src/api/refetch-gate.ts`: `invalidateLists`,
  `taskChanged`), never `invalidateQueries` on `keys.taskLists` or
  `keys.task` directly; a completion holds the gate for its undo window,
  and what was asked for meanwhile runs once when the last hold is
  released, exactly once (`use-complete.test.tsx` counts holds and
  releases). The query client's focus, reconnect and mount refetches
  respect it (`query-client.ts`). A read already on its way is stopped
  before a write to the cache only when it would land over data shown
  (`cancelQueries` with `kept`, `api/cache.ts`); a first read is left to
  finish. A search refetches at most `MAX_REFETCH_PAGES` (2) pages, since
  each page of a `WHERE` search takes the user's one filter turn.
- **A task's own key holds the server's copy only.** The panel shows it
  with its edits not yet answered on top (`use-task-edit.ts`); the edits
  of one task, and every other change of it from the panel, share the
  mutation scope `task-edit:<id>`, one at a time in the order made, and a
  completion takes its turn among them (`sendInTurn`), naming the
  occurrence the server holds once they are answered.
- **Drafts live in `sessionStorage` only,** through `lib/drafts.ts`, each
  stored with its user's id: the session gate tells the store who is
  signed in as `GET /me` answers (`claimDrafts`), every other account's
  draft goes, and before that nothing is read or written. Sign-out clears
  them. Nothing of the panel's, or the stores it keeps text in, may name
  `localStorage` (`features/task/no-local-storage.test.ts`); the theme's
  choice is the one thing kept there.
- **The default project is read in one place:** `defaultProjectId(me)` in
  `lib/defaults.ts` (owner's decision 15.4); `defaults.test.ts` fails if
  any other code reads `personal_project_id`.
- **Dates are strings.** A calendar date is `"YYYY-MM-DD"`, already the
  account's; today is the server's (`me.today`, the home's `today`).
  Nothing parses one with `Date` or reads it in the browser's zone:
  `lib/dates.ts` formats one at its noon in UTC, and `lib/repeat.ts` reads
  them as integers.
- **The repeat words are a port of the CLI's** (`internal/cli/dates`:
  `Describe`, `SkipWarning`, `Ordinal`, `Every`, `LeadOf`, `ReadyOn`),
  held to the Go's own output for every case of its tests and thousands
  more: `web/src/lib/repeat-cases.gen.json`, which `make repeat-cases`
  writes and `TestWebRepeatCases` (`make repeat-cases-check`, and `go test
  ./...`) checks. Change the two together, then regenerate.
- **Colours come only from the tokens** (`src/theme/tokens.ts`, as CSS
  variables in `index.css`); `tokens.test.ts` computes every pair's
  contrast in both themes and fails under 4.5:1 for text and 3:1 for a
  control's border and the focus ring. Meaning never rests on colour
  alone.
- **Focus is the global ring** (`index.css`'s `:focus-visible`), except
  on a text field drawn bare inside a frame that is the visible control
  (quick add's inline field, the header's search): the frame draws it,
  with `ui/field-frame.ts` (`fieldFrame` on the frame, `framedField` and
  `data-framed-field` on the field), never a ring on the bare input
  inside it. Any other control in the frame keeps its own ring, and a
  field that is its own box keeps the global ring. The browser suite's
  `TestAFramedFieldShowsItsFocusOnItsFrame` measures it.
- **The keyboard's shortcuts** never act in a field, a menu, a dialog or
  the notifications (`shortcuts.ts`, `whyNot`), and, while a task's panel
  lies over the page (768 to 1,099 px wide, `usePanelOver`), not on the
  rows it covers: `main` is inert then, and the header stays in reach.
  `SHORTCUTS` is the one list the bindings and the `?` dialog share.
- **Dependencies** (`web/README.md`): every version exact
  (`save-exact`), the lockfile committed, install scripts off
  (`web/.npmrc`, and `npm ci --ignore-scripts` in CI and the image); a
  release adopted at least seven days after it was published, unless it
  fixes a security problem (`npm view <name> time`). A new dependency is
  said in its commit.
- **`src/api/types.gen.ts` is generated** (`make types`, from `wire` and
  `webwire`) and never edited by hand; Prettier and ESLint leave it out so
  that `make types-check`'s byte-for-byte comparison holds.
- **Unit tests never wait on the wall clock.** Undo windows, retries and
  debounces run under Vitest's fake timers, and these are the traps other
  builders met: MSW's answers pass through fetch's own timers, so they
  arrive only as the clock moves (`until` in `test/http.ts`, `settle` and
  `settleSteps` in `test/task-panel.tsx`, which step timer by timer);
  Testing Library's async wrapper waits on a timer only Jest's fake
  timers advance, so screens under Vitest's use `fakeClockForScreens` and
  `screenUser()` (user-event with no delay); TanStack tells its observers
  of a change on its next tick, so step the clock once
  (`advanceTimersByTimeAsync(0)`) before asserting on what it drives; a
  navigation is a React transition, landed only as its own `act` ends;
  and the request queue and the toasts are module stores every test in a
  file shares, so a test that leaves an answer held starves the next of
  request slots: answer everything a test holds before it ends.
- **A screen loaded on first use replaces its placeholder.** On a first
  load at `/search` the shell shows the search's heading until the
  screen's code arrives, and the screen's own heading, of the same role
  and name, then replaces it: an element a `findBy` returned can be out of
  the document by the next line. Wait for something only the screen has,
  and read the rest after it; to test the placeholder, hold the code back
  (`renderApp`'s `routes`, as `routes.test.tsx` does); and in a file that
  opens such a screen, load its code first (`beforeAll(loadLazyRoutes)`),
  so that a test waits on the screen, not on Vitest importing its code.

### Repository

- Work on a branch; `main` changes only by pull request. The `PR Checks`
  workflow reports six checks, `Go`, `Go (musl)`, `Image`, `Secrets`,
  `CLI` and `Web`. The `main` ruleset requires `Go`, `Go (musl)` and
  `Secrets` by name; add `Image`, `CLI` and `Web` once each has reported
  on a pull request. Keep all six names stable: a renamed check would no
  longer satisfy the rule, and the rule would wait for a check that never
  reports. `TestCIBuildsTheCLI` (`api/cmd/gray/ci_test.go`) pins the
  names.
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
  which sets `app.current_user_id` transaction-locally as the server will,
  but none of the first statement's other settings: a test of a plan or of
  rows read uses `internal/db`'s `WithUser` (see "Tests").
- **A new `SECURITY DEFINER` function must be added to `allowedDefiners` in
  `api/internal/schemacheck/check.go` and to the list in section 5.3 of the
  schema design,** and must declare `SET search_path = gray, pg_temp`, or
  the safety check fails. Keep such functions rare: each runs with its
  owner's rights, which bypass row-level security.
- **`gray_app` must be a member of `gray_filter` and of no other role,**
  directly or through another role. Any other role is one the server could
  `SET ROLE` to, escaping row-level security, and the safety check fails on
  it. The migrating role's membership of `gray_views` is expected.
- **A query outside `db.WithUser` or `db.WithNobody` is impossible by
  design; do not add a way.** Each is one transaction whose first statement
  sets the current user, resets the role, sets the timeouts and turns JIT
  and sequential scans off, and `db.Pool` exposes nothing else that
  queries. `internal/db`'s tests (`TestPoolExposesNoWayToQuery`,
  `TestNoOtherPackageReachesTheDatabase`) fail if a way appears.
- **`42501` has two meanings.** A policy's `WITH CHECK` refusal is the
  caller's row not being found (404); a missing privilege or a function's
  own refusal is the server's bug (500). `db.AsViolation` tells them apart
  by the error's routine (`ExecWithCheckOptions` is the policy), reading
  the message only when there is no routine. A filter's `42501` is always
  the server's.
- **The uninterruptible unit of a filter is one row's whole `WHERE`
  expression.** Postgres checks the statement timeout between rows, not
  inside `LIKE`, case mapping or most other calls, and frees what a row's
  expression allocates only when the row is done. So a filter's cost must
  be bounded before it runs, from its text, which is what
  `internal/filter`'s cost model does; the timeout alone bounds nothing.
- **Never add a function or operator to the filter allowlist without a
  measured cost factor and a size bound.** It must be free of side effects
  and bounded in memory, take any argument that would make it costly as a
  constant of bounded size, and have its factor measured as
  `allowlist.go`'s other entries were and its result's size added to
  `cost.go`. Teach the fuzzer's independent check and its rough work
  about it too (see "Tests").
- **JIT is off in every transaction, and again in every filter.** Postgres
  compiles a plan before it reads the first row, and checks the statement
  timeout only once the compiler returns; an accepted filter compiled for
  10 to 18 seconds. `firstStatement` turns JIT off for every transaction,
  and the filter turns it off again, first in its savepoint (`SET LOCAL
  jit = off`), so that the filter's settings are whole in themselves and a
  transaction that turned JIT back on, as `TestFilterNeverCompilesWithJIT`
  does, still compiles no filter. Remove neither: `TestFirstStatement` and
  `TestFilterSequence` pin them.
- **Every transaction runs with sequential scans off, and the filter turns
  them off again in its savepoint.** `firstStatement` sets
  `enable_seqscan` off for the transaction, and the filter's savepoint
  repeats it, second, after JIT (`SET LOCAL enable_seqscan = off`;
  `TestFilterSequence`, `TestSetUpFilterTurnsSequentialScansOff`). Why:
  with statistics, Postgres takes the policies' `= ANY` of the membership
  array for most of a table that has few distinct projects, and so scanned
  every user's tasks for the list's short-id window and its page, for
  roll-forward's read and for filters, and in a small database for every
  request; with the setting off it reaches `gray.tasks` through
  `(project_id, id)`, with the array as the index condition, and reads
  none of another user's rows. It only steers: a statement no index can
  serve still scans, silently, and a schema change that removes the path a
  statement relies on makes it stop helping without an error.
  `TestTransactionsTurnOffJITAndSequentialScans` holds the setting to the
  transaction; `TestRequestsReadOnlyTheCallersRows`, whose controls show
  its shapes scanning without the setting, and
  `TestEveryStatementReadsOnlyTheCallersRows` hold the statements they
  run, and nothing holds a statement they do not (see "Tests"). The cost
  falls on a caller who owns most of the table, whose full reads become a
  bitmap scan of their own rows: about 2 ms a list or get at 60,000 tasks
  on one CPU (membership design, 12.2).
- **The fence in `api.tasks` keeps a filter's expressions off other users'
  rows.** `api.tasks` reads `gray.tasks_computed` through a sub-query
  aliased `fence` that ends in `OFFSET 0` (migration 0011), which Postgres
  never pushes a condition into, so a filter's expressions run only on
  rows the policies have passed, whatever the plan; `security_barrier` on
  both views stays too. Never remove the `OFFSET 0`, and keep the
  sub-query's 15 columns named, so that a column added to
  `gray.tasks_computed` cannot reach `api.tasks` by accident. Its costs:
  every filter reads all of the caller's tasks, selective ones too, and a
  filter that names `labels` builds them for every one of those tasks. The
  fence also computes each column a filter names once a row however often
  the filter names it, and the plan-size model rests on that (Server,
  above). It is Postgres's long-standing behaviour, not a documented
  guarantee: `TestAPITasksIsFenced` checks the view's text,
  `TestColumnsMatchTheView` the once-a-row, and
  `TestRequestsReadOnlyTheCallersRows` where each filter's expressions sit
  in the plan, under a forced scan too ("the fence holds under a scan").
- **A policy tests membership as `X = ANY ((SELECT
  gray.member_project_ids())::uuid[])`.** Both the scalar sub-select and
  the cast are required. The sub-select makes Postgres call the function
  once a statement, as an InitPlan; a bare call runs once a row, as
  `gray.is_project_member` did before migration 0011, which made plans
  follow the whole database. The cast makes `= ANY` compare with the
  array; without it, `= ANY ((SELECT ...))` is a sub-query comparison and
  fails with "operator does not exist: uuid = uuid[]".
  `TestPoliciesTestMembershipByArray` checks every policy's form, and
  `TestRequestsReadOnlyTheCallersRows` that the function runs once a
  statement ("the policy function runs once a statement").
- **A migration that changes a policy, or locks two or more existing
  tables of `gray`, locks them all first, all at once or none, and never
  queues.** As 0011's step 0 does: `SET LOCAL lock_timeout` and `SET LOCAL
  statement_timeout`, then a `DO` block that asks for every such table in
  one `LOCK TABLE ... IN ACCESS EXCLUSIVE MODE NOWAIT` and, while a request
  holds one, again every 50 ms, giving up after 30 seconds with 55P03; a
  failed attempt's subtransaction rolls back and releases what it took,
  and the statement timeout sits above the deadline so that the
  connection's own cannot cut it short. A plain `LOCK`, or locks taken one
  `ALTER POLICY` at a time, queue: they can deadlock with a request that
  holds one table and waits for another, and every new request queues
  behind them. The migrating role cannot lock a view `gray_views` owns, so
  a migration that also replaces one keeps a small deadlock window with a
  request reading it, until Postgres ends one of the two after a second. A
  migration that fails on a lock is rolled back whole and recorded at the
  previous version again (the migrations rule, above).
  `TestMigrationsLockTheirTablesFirst` (`internal/migrate/locks_test.go`)
  holds every migration from 0011 on to this rule, read from its text: a
  migration locks an existing table of `gray` (one it did not create
  earlier in the file) when a top-level statement names it in `CREATE`,
  `ALTER` or `DROP POLICY`, `ALTER TABLE`, `DROP TABLE`, `TRUNCATE`,
  `LOCK`, `CREATE INDEX`, the `CREATE`, `ALTER` or `DROP` of a trigger or a
  rule, or `CLUSTER`, as the table of an index that `DROP INDEX` or `ALTER
  INDEX` names, or after `REFERENCES` in `CREATE TABLE` or `ALTER TABLE`;
  every such table is named with its schema. One that changes a policy on
  such a table, or locks two or more, begins with the two `SET LOCAL`s and
  nothing else, then the `DO` block, whose body has the `LOOP`, one `LOCK
  TABLE ... IN ACCESS EXCLUSIVE MODE NOWAIT` naming every one of those
  tables, an `EXCEPTION WHEN lock_not_available` handler, `pg_sleep`, a
  deadline from `clock_timestamp()`, and `RAISE lock_not_available`.
  Migrations 0003, 0006 and 0008 predate the rule and break it.
  `TestMembershipMigrationLocksItsTablesFirst`,
  `TestMembershipMigrationWaitsOutARequest`,
  `TestMembershipMigrationAndARequestBothComplete` and
  `TestMembershipMigrationGivesUpAndIsRetried` hold 0011's loop to its
  behaviour. Migration 0012 locks its one table, `gray.labels`, with the
  same loop, which the rule does not ask of one table, so that its `ADD
  CONSTRAINT` never queues ahead of every task read
  (`TestLabelNameMigrationWaitsOutARequest`).
- **A task's labels are looked up one link at a time, never by a join.**
  `gray.tasks_computed`'s `labels` and `label_ids`, and the store's
  `removeTaskLabelsSQL`, find each live link's label in a `LATERAL`
  sub-query ending in `OFFSET 0`, which Postgres cannot flatten into a
  join (migration 0011, step 7). With statistics on `gray.labels`, Postgres
  reads the link's own label by its id, through `labels_pkey`. While
  `gray.labels` has never been analyzed, it reaches the label through
  `labels_project_id_name_live_key` instead, with the membership array as
  the index condition and the id as a filter, and so reads all of the
  caller's labels for each link: only the caller's rows, as many as the
  caller has labels, for each link it looks up. Written as a join,
  Postgres planned it, in small databases with statistics, as a merge join
  that read `gray.labels` whole along `labels_pkey`, the policy only a
  filter: every user's labels, whatever the sequential-scan setting, and
  in some databases only, so in some test runs only. Never join one table
  of `gray` to another where a walk of a whole index could serve the join;
  look the row up in a sub-query that cannot be flattened, bounded by its
  own key or the caller's. `TestEveryStatementReadsOnlyTheCallersRows`
  looks for such a walk over 40 databases in each statistics state,
  because one database may not show it, and catches it in most runs, not
  every run (see "Tests").
- **Find `task_labels` rows by task.** Since migration 0011 every index on
  `task_labels` but the primary key leads with `task_id`: the live unique
  index `task_labels_task_id_project_id_label_id_live_key`, on `(task_id,
  project_id, label_id) WHERE deleted_at IS NULL`, and 0003's `(task_id,
  project_id)`, which the foreign key's `ON UPDATE CASCADE` needs because
  it must reach deleted links too. A statement that names links by
  `label_id` or `project_id` alone reaches them only by skip scanning or
  reading a whole index, every user's entries, with the policy's array a
  condition on a later column. Deleting a label names its links by
  `task_id = ANY` of its project's tasks (`unlinkLabelSQL`); an index led
  by `label_id` was tried and dropped, since without statistics Postgres
  tied it with the skip scan, and with `project_id` in it the label
  sub-selects began skip scanning it.
  `TestEveryStatementReadsOnlyTheCallersRows` catches it.
- **Never wait for the filter limiter, or a request slot, while holding a
  database connection.** A task list takes its turn between two
  transactions, with no connection held, and a request takes its slot
  before its handler runs; a turn taken inside a transaction let one user's
  burst of lists hold the pool and stall every other request.
- **Never relay Postgres error text to a caller.** It can quote any amount
  of the data a statement read: a filter's cast of a description printed
  the whole description back. Answer with a fixed message chosen by
  SQLSTATE, as `internal/store`'s `filterErrorMessages` and `ops`' error
  translation do.
- **Never log filter text,** nor what a filter matched. A filter can carry
  anything a user types, and its results are their data.
- **`task_events.occurred_at` is the transaction's start time** (`now()`),
  as is `updated_at`. A request that began first and waited on a lock would
  otherwise stamp its event before the one it waited for, which is why the
  task actions refuse a task with an event at or after their own start, and
  roll-forward skips one: the event-order guard. Reopen's edit check
  compares the two with `IS DISTINCT FROM`, not `>`, for the same reason.
- **Cookie names differ between http and https.** Whenever cookies are
  `Secure` (`ENV` production, or an `https` `APP_BASE_URL`) each name
  carries the `__Host-` prefix, and an unprefixed cookie is ignored. Never
  write a cookie's name; use `auth.CookieNames(cfg)`.
- **Unknown JSON members are refused.** `httpx.DecodeJSON` refuses a member
  the request type does not have, a repeated one, and one that matches a
  field only ignoring case, so a new request field must be added to its
  `wire` type before a client may send it, and a client may send nothing
  else. Unknown and repeated query parameters are refused the same way.

- **`fmt` reaches into fields.** It prints an unexported field's contents
  raw, never calling its `String` or `Format`, and under a verb a type does
  not handle it dereferences a pointer field: a type that holds tokens in
  a field leaks them. Keep them in a `store.Secret`, or behind a function.
- **A transport error's cause is raw.** `client.TransportError` redacts and
  cleans its cause's text, but `errors.As` through it reaches the original
  error, whose text can quote a server's bytes and a token. Never print an
  unwrapped transport cause.
- **`xdg-open` is a shell script that consults `PATH` and `$BROWSER`.**
  gray chooses which `xdg-open` runs, from root-owned directories only,
  but not what it then runs.
- **A read of the terminal must not outlive the picker.** A goroutine left
  blocked reading stdin would take the keys typed for what comes next, a
  delete's answer among them. The picker reads in its caller's goroutine,
  each read bounded by `select(2)` (`poll(2)` does not work on a terminal on
  macOS), and its restore discards what was typed and not read.
- **A list refetch runs roll-forward,** which can make the server refuse
  an Undo: hold the refetch gate for as long as an Undo is offered, and
  route every invalidation of a list or a task through it (see "Web
  app").
- **TanStack refetches every page of an infinite query.** A search's
  refetch is bounded by the `pages` option its infinite fetch reads
  (`use-search.ts`); without it a long `WHERE` search ran one filter per
  page after every change.
- **A touch gesture the page handles itself must stop the browser's
  fling,** or the tap after it is swallowed on Chromium (Android, ChromeOS
  and Linux; not macOS). Chrome starts a fling whenever a finger lifts
  still moving, even where touch-action leaves it nothing to scroll (a
  row's pan-y, a toast's none), and takes a tap that lands while the
  fling runs for the one that stops it: the tap's pointer events reach the
  page, its click never comes. Undo tapped just after a brisk swipe did
  nothing. Prevent the default of the touch's moves once the gesture is
  the page's, and only when the event is `cancelable`, from a touchmove
  listener added natively with `{ passive: false }` before the touch
  starts (Chrome's compositor hears of one added at the press only with
  the page's next frame); and know that Chrome sends no touchmove until a
  touch leaves its own slop (8 dp on Android), and sends the rest
  uncancellable if that first one is not prevented. The rows do it
  (`use-swipe.ts`, the machine's `ownsMoves` and `firstTouchMove`), the
  toasts too (`ui/toast.tsx`); `TestPhoneFlickThenUndo` holds it on
  Linux, the Web job's, and passes on macOS either way, and
  `TestPhoneScrollFromARow` that a vertical drag from a row still
  scrolls. Such a listener makes a touch that starts on its element wait
  for the main thread until it scrolls (a frame, idle). The suite's
  `Swipe` lifts the finger at rest, and leaves no fling; `Flick` lifts it
  moving, as people do. The suite cannot show what a busy main thread
  does to a touch: Chrome's DevTools sends the next injected touch only
  once the page has handled the last.
- **Radix Toast closes the newest toast on any Escape,** wherever focus
  is, and leaves the key to the page. `ui/toast.tsx` ignores an Escape
  from outside the notifications, without preventing its default, so the
  page's own Escape still runs; inside them it dismisses.
- **jsdom has no layout and no `inert`.** The virtualised results render
  nothing unless given `initialRect`; `inert` is only an attribute there,
  so code tests `hasAttribute("inert")`, and focus and Tab order under it
  are tested in the browser suite.
- **Vite inlines small files as data: URLs** unless `assetsInlineLimit`
  is 0, and the page's policy would block them.
- **An API path in another case** (`/API/v1/me`) must never fall through
  to the app: `isServerPath` compares ignoring case.
- **gitleaks over this worktree** must be given the real git directory
  (`GIT_DIR`): mounted at the same path, it can scan 0 commits and report
  no leaks.
- **Under reduced motion a style lags a frame.** The end-to-end suite
  emulates `prefers-reduced-motion: reduce`, under which the app's
  styles give every element `transition-duration: 0.01ms`; with
  `transition-property` at its initial `all`, every change of a property
  is then a transition, and a computed style read in the frame it starts
  is the old value. After a change of theme, a colour read or an axe run
  saw the previous theme one time in three until the suite waited for
  running transitions to end (`WaitStill`, which `WaitSettled` and `Axe`
  call). Read a computed style only after it.

## The schema safety check

`api/internal/schemacheck` inspects a database through a connection and
returns every problem it finds, not just the first, each prefixed with its
rule. `gray-server serve` runs it at start-up as `gray_app` and refuses to
start on failure. The tests run it too, so a schema change that breaks a
rule fails `TestCheckPassesOnMigratedDatabase`. Its rules:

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
- `collation:` The database's default collation, and that of every column
  in `gray` and `api` that has one of its own, is the builtin provider's,
  ICU's, or libc's `C`, `POSIX` or `C.UTF-8`, and every such column's is
  deterministic. Under glibc's other locales `strcoll` is quadratic on a
  letter followed by characters it ignores (one comparison of a
  20,000-character description took 40 s, uninterruptibly), and the
  filter's cost model prices equality of text as a byte comparison. The
  filter orders text under `COLLATE "C"` whatever the database's
  collation (`internal/filter/collate.go`), but `gray.tasks_computed`
  sorts a task's labels by name under the database's. Every test database
  is created from `template0` with `LOCALE_PROVIDER builtin BUILTIN_LOCALE
  'C.UTF-8'`, as README's local database and the deployed one are;
  `testdb.FreshLibc` makes one with a libc locale, which the rule refuses.
- `migration:` `public.schema_migrations` has one row, at the newest
  migration in the build, not marked dirty.

The `view:` and `definer:` rules skip objects that belong to an extension,
since those are the platform's, but not in `gray` and `api`, so that an
object there cannot be hidden by adding it to an extension.
