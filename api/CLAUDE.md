# Working on the Go module

Standing rules and known traps for `api/`: the database and its
migrations, the server, the command-line client, and their tests. The
root `CLAUDE.md` holds what applies everywhere: the commands CI runs, the
image and the repository's rules. The web app's end-to-end suite,
`internal/webtest`, lives here but keeps its rules in `web/CLAUDE.md`;
the deployment's manifests keep theirs in `k8s/CLAUDE.md`.

## Commands

The commands CI runs, and the rules for every `go test` run, are in the
root `CLAUDE.md`, "Commands". Besides them:

- The bash completion test (`cmd/gray`) needs bash and the
  `bash-completion` package. Without them it skips; with
  `GRAY_REQUIRE_BASH_COMPLETION=1`, as in the `CLI` job, which installs
  the package, it fails instead.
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
  the label `org.testcontainers.sessionId`. `go test ./...` prints a
  package's output only once the package ends, so a loop that waits to
  read the id there throttles nothing until then; testcontainers-go
  derives it, for every binary of one run, as the SHA-256 of
  `testcontainers-go:<pid>:<start time in ms>` of the `go test` process
  that is their parent, which gopsutil's `CreateTime` gives, so compute
  it from that process before its first container starts), and `GOMAXPROCS=1
  GRAY_REQUIRE_DOCKER=1 go test -p 4 -count=1 -timeout 30m ./...`. A test
  that fails only there is timing-sensitive: make it assert counts or plan
  shapes instead of time, or widen a deadline that only bounds a hang;
  never skip it. CI runs the suite in shards, a job each (the root
  `CLAUDE.md`, "Repository"), and gives each package's tests an explicit
  `-timeout`, 15m in the plain run and 10m under the race detector, each
  sized in `.github/workflows/pr-checks.yml` from a measurement; each
  shard's job has 20 minutes, which leave its setup room beyond the plain
  run's `-timeout` (`TestCIGoJobs`).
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
  `//go:build measure` (`internal/api/measure_*_test.go`,
  `internal/ops/measure_*_test.go`, `internal/store/measure_*_test.go`);
  each file's comment gives its command, and the design that asked for it
  records the results. No other build compiles them, so run `go vet -tags
  measure ./...` after changing anything they call.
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
- A project's live labels have names unique ignoring case: the unique
  index `labels_project_id_folded_name_live_key` (migration 0014) on
  `(project_id, folded name) WHERE deleted_at IS NULL`, the folded name
  being typed entry's `Key` in SQL: `normalize(name, NFC)`, each run of
  the 25 `White_Space` characters one space and none around the name, then
  `casefold`, which under the builtin `C.UTF-8` locale folds simply, as
  `Key` does (never `lower()`, which is looser). `store` reads the
  clashing label first with the same expression (`labelKeyOpen`,
  `labelKeyClose`), so that the refusal can name it. Keep the store's text
  the index's, character for character (`TestLabelNameIndex`), and the
  database's notion never looser than `Key`'s
  (`TestLabelKeyIsTypedEntrysKey`, `internal/clitest`, which also fails
  when Go's or Postgres's Unicode version changes, so that the two are
  compared again); change `Key`, the index and the store's expression
  together, the index by a new migration. Project names are not unique
  (schema design 6.6 says why).
- A task's `ready_lead_days` lies between 0 and 3,660, its `due_date` and
  `ready_date` between 1900-01-01 and 2200-12-31, and its `completed_at` is
  no earlier than 1900-01-01 00:00 UTC (migration 0007,
  `tasks_completed_at_range`). Keep any new date or interval a view
  computes with bounded too: one row whose arithmetic leaves the range of a
  date makes every read of the view fail.
- `due_date` and `due_time` are a date and a time on the user's clock,
  but `is_overdue` compares instants (migration 0013): a timed task is
  overdue once its due moment has passed, strictly, the due moment being
  the first instant the user's clock shows its displayed due date and
  time, so a time in a fall-back's repeated hour is overdue once its first
  occurrence has passed; a time in a spring-forward's gap from the end of
  the gap, that instant included; and a due time of 24:00 from that
  midnight itself, its date then past. Never Postgres's own `(due_date +
  due_time) AT TIME ZONE zone`, which takes the later instant either
  way. Anything new that compares a due time with the clock reads it as
  `gray.tasks_computed` does (`TestIsOverdueAcrossDaylightSaving`, to the
  microsecond), and adds hours, never a day, to an instant: an instant
  plus a day is a day of the session's calendar, and a filter sets the
  session's zone to the user's.
- `gray_app` cannot write `project_members`, which only the `SECURITY
  DEFINER` functions write, and can only read and insert `task_events`, which
  is append-only.
- `gray.tasks.repeat_changed_at` (migration 0015) is a trigger's, as
  `updated_at` is: `set_repeat_changed_at` sets it to `now()` when an
  update changes the repeat mode, or the rule other than its `UNTIL`
  (compared as text with `UNTIL=…` taken out, so reordered parts count as
  a change), and `gray_app` holds no grant on it, so no write path can
  forget or forge it (`TestRepeatChangedAt`,
  `TestAppRoleCannotWriteRepeatChangedAt`). A repeating task's track
  record counts from it, or from `created_at` while it is null. Change
  what starts a new count in the trigger, by a migration, never in Go.
- Every insert into `gray.task_events` names `rolled_forward`: `true` in
  roll-forward's (`rollForwardSQL`), `false` in an action's
  (`addEventSQL`); a new insert sets it too. The column has no default, so
  that a release that does not know it, still serving during a deploy,
  writes null, unknown, which the track record reads from the event's
  shape (track record design, 3.2), never `false`, a person's skip
  (`TestTrackRecordMigrationKeepsWhatIsThere`).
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
  another. A connection may take 8 seconds to open (`db`'s
  `connectTimeout`, when the connection string sets no `connect_timeout`),
  long enough for Neon to wake a suspended compute, whose proxy holds the
  connection meanwhile; pgxpool opens it in a goroutine of its own, so one
  whose caller stopped waiting still ends there, and, made, is kept for the
  next caller.
- Start-up reaches the database through `db.Retry`'s `Reach`
  (`startupRetry` in `cmd/gray-server`), in `serve` before the schema
  safety check and in `migrate` before anything else
  (`migrate.UpReaching`): it tries again only what `db.Unreachable` says
  is the database out of reach (a `*net.DNSError`, a connection refused,
  reset or with no route, or `db.TimedOut`; for a joined error, every
  branch), never a cancellation, an error Postgres or Neon's proxy sent
  (a refused password above all), a TLS or certificate failure, a
  connection closed mid-start, or the schema check's verdict. Keep that
  classifier the one place this is decided, and refuse what is uncertain.
  The numbers (35 s in all, waits of 250 ms doubling to 2 s, 10 s an
  attempt) leave the schema check 10 s of `startupTimeout` (45 s), which
  the Deployment's start-up probe (60 s) outlasts by at least 10 s
  (`TestTheStartupRetryIsProductions`, `TestBaseProbes`): raise them only
  together. Each attempt tried again is a `WARN` with its number and the
  error by `db.LogAttrs`, a success after one an `INFO`, and only the
  refusal an `ERROR`, the one the owner's alert reads. Tests of it run
  production's `Retry` on a fake clock (its `Now` and `Sleep`), and make
  the database unreachable by what always fails so: a `testdb.LateHost`,
  a closed port, a resolver with no server, a `testdb.Proxy` never woken.
- Every route that needs a caller takes one of its user's request slots
  (`httpx.RequestLimiter`, wired in `api.Handler` from the route table)
  after sign-in and before the database: at most 4 per user and
  `DATABASE_MAX_CONNS` less 4 in all, waiting at most 2 seconds before
  `BUSY`. Its body is read before the slot (`httpx.BodyBuffer`: 2-second
  read deadline, 4 bodies per user), so a slow body holds no slot.
  Sign-in's user lookups, which come before any slot, run once per subject
  however many requests ask (single flight) and at most
  `auth.MaxUserLookups` (2) at once; the 4 connections the slots leave are
  those 2 and 2 kept back. Each lookup has `auth.LookupTimeout` (8 s)
  in all, which covers the database waking from suspension: the first
  request after 5 quiet minutes always looks its user up, since the cache
  keeps one 60 s, and production has seen the wake take over 5 s (server
  design 5.3, "Waking the database"). It ends 2 s inside the request's
  deadline (`TestALookupEndsInsideItsRequestsDeadline`); keep it so, and
  keep the connect timeout no shorter than it, or a wake fails at the
  shorter. The time running out before the database answered is
  `TIMEOUT` with `Retry-After: 1`, logged as a warning, never
  `DATABASE_ERROR`: a lookup's own time running out, whatever its error
  then (`errLookupOutOfTime`; a statement it cut short is Postgres's
  57014), or `db.TimedOut`, in a lookup or an operation's transaction (a
  deadline passed while waiting for a connection or an answer, or a
  connection not made within its connect timeout; never a Postgres error,
  a refused connection or a cancellation). The CLI and the web app send a
  read or a repeatable write again once after it. A request holds at most one pooled
  connection at a time; keep it so, or a user could hold more than 4. An
  MCP tool call takes one of the same slots, when it runs
  (`httpx.RequestLimiter.Acquire`; "MCP", below).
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
- The `account` cookie is set and cleared with `refresh_token`, never
  apart, so the two expire together: set beside it at the callback and
  at a refresh whose new token validates (only then is the `sub` known;
  a refreshed token that fails validation changes nothing of it), and
  cleared with it at a refusal and at logout (`internal/auth`'s
  `account_test.go`). It holds the account's tag, an HMAC of identity's
  `sub` under a key derived from `IDP_CLIENT_SECRET`, MAC'd under
  another; without a secret there is no tag and no cookie. The page
  (`index.html`, `no-store`) carries the tag of a valid account cookie in
  `<meta name="gray-account">` (`webapp.go`'s `accountMeta`, which
  `web/index.html` holds exactly once,
  `TestTheRepositorysPageHoldsAccountMeta`), and every response to a
  cookie caller carries `Gray-Account` (`auth.AccountHeader`), set once
  the caller is known; a bearer caller's never, nor a response with no
  caller. Neither reads the database or calls identity
  (`TestThePageNamesTheAccountWithoutTheDatabase`). The tag is not a
  credential and nothing accepts it as one. API responses stay
  `no-store`, whatever the web app keeps.
- A task returned to a caller is read through `gray.tasks_computed`, never
  `gray.tasks`, so readiness, expiry and bumping are computed in one place.
  `store` reads `gray.tasks` only for what the view cannot give: a write's
  locking read and its checks, roll-forward's candidates, a project's
  counts of open and done tasks for its delete's report
  (`ProjectContents`), a track record's `repeat_changed_at`, which the
  view does not carry, by the task's key in a sub-query that cannot be
  flattened (`recordTaskSQL`; `TestViewColumns` names it as the one column
  the view leaves out), and, since they must include deleted tasks, the
  short ids, task references, and the tasks of a deleted label's
  project, through which its links are found (`unlinkLabelSQL`).
- Errors are wrapped with context and never discarded. No panics outside
  `main`. `context.Context` is the first parameter of anything that does
  I/O. `httpx.Recover` catches a panic only in the request's own
  goroutine: a goroutine started on a request's behalf is outside it, and
  a panic there ends the whole process. The MCP SDK handles every message
  in a goroutine of its own, so `internal/mcp` recovers there itself: in
  the handler every tool runs in (`define`, `tools.go`) and around every
  message in the server's middleware (`receive`, `server.go`), logging
  the tool, the panic's type and the stack, never its value
  (`TestAPanicInAToolIsRecovered`). Any new goroutine that runs request
  work recovers its own panics so.
- Logging is `log/slog`. Never log tokens, cookies, secrets, email
  addresses, connection strings, filter text or filter results. A Postgres
  error is logged by its SQLSTATE and identifiers (constraint, table,
  schema, column, routine), never by its message or detail, which can quote
  a value a statement read or was given. The rule has no exception, in
  either command: a failed migration and a refusal to start are logged so
  too. `db.LogAttrs` gives any error's attributes so, keeping the error's
  own text with the Postgres error's cut out of it, or dropping the text
  when a wrapper copied the message instead of wrapping it.
  golang-migrate's error copies Postgres's message
  and detail, and the migration's whole SQL, into its own text, so a failed
  migration is logged by the Postgres error's identifiers and
  golang-migrate's `line` (`migrateErrorAttrs`,
  `TestAFailedMigrationLogsNoPostgresText`).
- **What may reach Sentry** (feedback and errors design, section 4) is
  decided in `internal/report` alone: its event types are the allowlist,
  and only `serverEvent` (a log record at ERROR, but the request line),
  `browserEvent` (`POST /api/internal/errors`) and `feedbackEvent` (`POST
  /api/v1/feedback`) fill them. The logging rule above holds there too,
  and more strictly: a server event carries the record's message, the
  route's pattern (`httpx.RouteFrom`, never the path), the account's tag
  (`httpx.AccountFrom`, never the `sub`), tags only from `serverAttrs`
  whose values match `tagValue`, an `error`'s innermost Go type, never its
  text, and a `stack`'s frames, never a panic's value; a browser's, its
  error's name, its message's first line scrubbed and cut to 200
  characters, frames only in the app's own `/assets/` files, the screen's
  pattern and the browser's family, never `cause`, an address or a body;
  a feedback, the person's own message and their username, which only it
  carries. A new field, tag or attribute is a change to that section and
  to `TestNothingForbiddenLeaves`, which feeds each function sentinels and
  asserts none reaches the fake ingest. Every log message is a string
  literal (`TestEveryLogMessageIsALiteral`), since it becomes an event's
  message. The reporter is bounded: a queue of 32 and one goroutine, no
  retry, a 429 pausing it, sends to the DSN's endpoint only, the caps of
  `budget.go`: each source (server errors, browser errors, feedback) its
  own budget, so that none can spend another's, the browser's kept out of
  the queue's last 16 places, and each person's (keyed by Gray user id,
  never sent, never the optional account tag) well below the day's in
  all (`TestTheBrowserCannotSilenceTheServer`,
  `TestEachPersonHasTheirOwnBudget`); its own lines are WARN at most, never ERROR, which would
  report themselves. Off (no DSN), nothing of it runs. Neither report
  route touches the database (`TestReportsTouchNoDatabase`).
- The packages import one another only as this table says. Only two rules
  have tests, `TestWireImports` and `TestLibraryImportedOnlyHere`; keep the
  rest in review.

  | Package | May import from this module |
  |---|---|
  | `wire` | nothing: the standard library and `github.com/google/uuid` only, since the CLI imports it |
  | `webwire` | `wire` only, besides what `wire` may import |
  | `config`, `db`, `rules`, `slots`, `filter/pgparse` | nothing |
  | `httpx` | `slots` |
  | `filter` | `filter/pgparse` |
  | `store` | `filter`, `wire` |
  | `ops` | `db`, `filter`, `rules`, `slots`, `store`, `webwire`, `wire` |
  | `auth` | `config`, `db`, `httpx` |
  | `report` | `httpx` |
  | `mcp` | `httpx`, `ops`, `webwire`, `wire` |
  | `api` | `auth`, `config`, `httpx`, `mcp`, `ops`, `report`, `webwire`, `wire` |
  | `cmd/gray-server` | what it wires; the only importer of `api` |
  | `cmd/gentypes` | `webwire`, `wire` |

  `internal/report/reporttest`, a fake Sentry ingest, is imported by tests
  only. Four packages are test files only, imported by nothing:
  `internal/clitest`, `internal/webtest` and `internal/mcptest` (each may
  import the server's packages, which they start, and `wire`; only
  `webtest`'s files import `github.com/chromedp/chromedp`,
  `TestTheBrowserDriverStaysInTests`), and `internal/deploytest`
  (`internal/config` alone).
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
  allowlist; rows with equal sort keys are ordered by id, descending under
  `order=desc` (`internal/ops`' `TestListPagingIsStable`).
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
  that is not the server's (`/api`, `/oauth` or `/mcp`, or under one of
  them, compared ignoring case), has no segment that begins with a dot
  (`/.well-known` among them) and has no extension, with `no-store` and the app's own
  policy; files only from an `os.Root`, only with an extension in
  `fileTypes`, each with its explicit `Content-Type`, never `.html` or
  `.map`; anything else, a missing asset included, the JSON 404. Every
  other response keeps the API's `default-src 'none'`.
  `TestServerPathsNeverFallThrough` and `TestWhatIsNeverServed` pin it.
- Routes under `/api/internal` are the web app's own (web design 8.2): not
  the public API, free to change with the web app, and never called by the
  CLI or any other client. Their types live in `internal/webwire`, apart
  from `wire`, which the CLI imports and whose import graph may not hold
  `webwire` (`TestCLIDependencyGraph`). Each is a `GET` `User` route but
  `POST /api/internal/errors`, the app's report of an error it met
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
  plans. Within `maxExpandedNodes` no filter counts more than 8,357, so the
  plan budget refuses nothing while the fence stands; `FuzzParse` holds
  every count to 4 times the evaluated size plus 357, and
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

### MCP

The MCP server (`internal/mcp`, at `POST /mcp`; design
`docs/superpowers/specs/2026-12-05-mcp-server-design.md`) is a third front
door beside the web app and the CLI. An assistant reaches the person's
data through it, so treat a change to it as a change to who can do what.

- **Tools are thin callers of `ops`.** A tool decodes its arguments, calls
  `ops` one transaction at a time, and shapes the answer. No rule lives in
  `internal/mcp`, and no authorization: row-level security decides, and a
  row it hides is "No such …", exactly as if it did not exist. `by_you`
  on a comment or event is presentation, as `gray comment list`'s "you"
  is. Every exported method of `*ops.Ops` is in `mcp.Operations` or in
  `notInMCP` with its reason (`TestEveryOperationIsReachable`): a new
  operation is one or the other.
- **The naming rule is `ops`'.** Projects, labels and saved filters are
  named by full id or by name ignoring case, by `ops.ResolveProject`,
  `ResolveLabels` and `ResolveFilter` (`ops.MatchName`), which
  `TestNameMatchingIsTheServers` (`internal/cli/resolve_server_test.go`,
  built with cgo, since `ops` reaches the Postgres parser) holds to the
  CLI's matcher. Tasks are named by reference, never by title. A rename,
  `update_filter` and every delete take one full id only, which the
  schema holds to a UUID.
- **Only the four deletes are `destructiveHint: true`** (the owner's
  decision; design 7.2): Gray reads the hint as "removes an object for
  good", narrower than the specification's "may perform destructive
  updates", so that it singles the deletes out. An edit overwrites what
  was there and Gray keeps no copy, so each edit tool's description says
  what it overwrites or takes off. `TestAnnotations` writes the table out
  again; a read tool is `readOnlyHint` and `idempotentHint` true, since
  the SDK always writes the latter.
- **What a model sees is a contract.** Every description is design
  7.4's, word for word (`TestDescriptionsAreTheDesigns`), and the
  `tools/list` result is `internal/mcp/testdata/tools.golden.json`, byte
  for byte (`TestToolListIsTheGolden`). Change the design's text first,
  then the code, then `go test ./internal/mcp/ -run Golden -update`, and
  read the diff in the same commit. A summary line holds no text a person
  wrote: counts, refs and kinds only.
- **A tool call is a request.** In order: its scope (the server's
  middleware checks it before the SDK checks the arguments, and the tool
  again where it runs, the authority; the 2026-07-28 step-up challenge in
  `Handler` is a courtesy); the write budget, for a write (60 at once,
  then 1 a second per person, `budget.go`); the Gray user
  (`auth.MCPUser`, sign-in's cached, single-flight lookup); one of the
  user's request slots (`httpx.RequestLimiter.Acquire`), the slots the web
  app's and the CLI's requests take, with no connection held; then `ops`,
  under the HTTP request's context, so the request's deadline and end
  reach the statement. `list_tasks` takes its filter turn inside
  `ops.ListTasks`, as every list does.
- **Nothing but a tool call touches the database.** The MCP gate
  (`auth.MCPGate`) checks the token and the allowlist with none;
  `initialize`, `tools/list`, `ping`, notifications, the metadata, `GET
  /mcp` and every refusal open no transaction
  (`TestNothingButAToolCallTouchesTheDatabase`, by `db.Pool.Transactions`),
  so an idle assistant cannot keep Neon's compute awake. The SDK runs
  stateless, with no session, keep-alive or event store, and
  `subscriptions/listen` is refused at once.
- **Its sign-in is its own.** `/mcp` takes a bearer token whose audience
  is `MCP_RESOURCE_URL` and no other path's; the session and bearer paths
  refuse a token holding it; a cookie is never read on `/mcp`. Its route
  is behind `httpx.JSONOnly`, the content-type half of `CrossSite`, never
  `CrossSite` itself, whose origin half would refuse an MCP client's
  first, unauthenticated request instead of answering it with the 401 that
  starts sign-in; `mcp.OriginRule` refuses a malformed `Origin`.
- **Errors are Gray's own words.** A tool error is `ops`' message and
  fields (`ops`' field names mapped: `label_ids` to `labels`, `project_id`
  to `project`, `filter_id` to `filter`) or one of `errors.go`'s fixed
  texts, never an error's own text. A write that fails in its change says
  it "may or may not have been made"; one refused before it, that nothing
  was done. A user lookup the database did not answer in time, as while it
  wakes after a quiet spell, ran nothing, a write's change included: its
  text says so and that the same call may be made again
  (`msgNotAnswered`; MCP design 11). An MCP client repeats nothing by
  itself, so the text is all the model has to go on; never claim nothing
  was done where something may have been.
- **The log is one line a call:** "mcp: tool call" with the tool, the user
  (or the token's sub), the client id, the outcome, the duration and the
  request id; never an argument, a result or an error's text. The SDK
  logs errors only. `TestToolCallsLogOnlyTheirShape` calls every tool with
  sentinels in every argument, succeeding and failing.
- **The SDK stays in `internal/mcp`**
  (`github.com/modelcontextprotocol/go-sdk`, pinned in `go.mod`): no other
  package imports it, tests included, but `internal/mcptest`'s
  (`TestTheMCPLibraryStaysInMCP`), only `internal/api` imports
  `internal/mcp`, and the CLI never links it (`TestCLIDependencyGraph`).
- **`internal/mcptest`** runs the real server on one database per test
  binary with the SDK's own client, as `clitest` does: no `t.Parallel`
  (`New` refuses one), and every assertion scoped to the test's own
  person, each a new identity subject.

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
- `testdb` tries the whole container start once more when it fails for
  any reason (`startTwice`), each try under its own deadline, removing
  what the failed try left and saying its error and how long it took on
  standard error: under load a start has failed on time alone. A binary
  whose start fails twice is worth a look, not a re-run.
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
- A task's short id names it only until another task of the user's is
  made: it is the shortest prefix of the id that no other of their tasks
  shares, deleted ones included, so a task made later can share it and
  lengthen it, and the one read before then names both and is refused as
  ambiguous. With random ids that is one time in 65,536 for each task made
  after, so a test that keeps a short id (from a create, a list, a
  printed line) across making another task fails now and then. A test
  names a task by its id, or reads its reference again once the last task
  is made (clitest's `refOf`; mcptest's `seed` reads its tasks again);
  `TestARefPrintedBeforeAnotherTaskSharesIt` (`internal/clitest`) holds
  what a reference printed before does. Before a pull request that adds or
  changes a test that makes tasks through the server, run its package with
  `GRAY_TASK_IDS_COLLIDE=1` (testdb's `CollideTaskIDs`), under which each
  new task's id begins with the short id every earlier task had as it was
  made, so that every such test fails, every time: `GRAY_TASK_IDS_COLLIDE=1
  GRAY_REQUIRE_DOCKER=1 go test -count=1 ./internal/clitest/
  ./internal/mcptest/ ./internal/api/ ./internal/ops/`.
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
  of the membership design's 5.1, step 7 showed in 2 to 5 of 40 databases
  a run in four runs (its 7.2(i)), and at 2 in 40 all 40 databases
  miss it in about one run in eight ((38/40)^40, 13%), at 5 in 40 in one
  in two hundred. A failure there, even once, is real; a pass is evidence,
  not proof. A new task read or filter shape also goes in
  `shapeRequests` (`internal/store/requests_db_test.go`), which
  `TestRequestsReadOnlyTheCallersRows` runs beside another user's 14,000
  tasks in one project or over 200, and beside a few, bounding the rows it
  reads.
- `internal/rules` is checked against a second, deliberately naive reading
  of repeat rules, `refEval` in `reference_test.go`: it walks the calendar
  a day at a time, and decides each mode's anchor and lower bound, `UNTIL`,
  the range of dates and which rules have a BY part from the rule's text
  and the server design's section 8 alone.
  `TestPublicFunctionsAgainstTheReference` runs each shape of rule
  `ValidateRule` accepts (`refShapes`) through the public functions, and
  `FuzzRepeatRule` compares their answers with the reference's, within 400
  days, for any rule `ValidateRule` accepts; the `Go checks` job fuzzes it for 30
  seconds (see the root `CLAUDE.md`, "Commands"). Keep the reference independent: it shares
  nothing with the code it checks but `Date` and the mode constants, never
  calls `parseRule`, the rrule library or any other non-test code of the
  package, and changes only where that section does, or the two readings
  agree by construction. A shape `ValidateRule` newly accepts, a part, a
  value or a combination, goes in `refShapes` and `refRuleOf` and is read
  by `refEval`, or no comparison ever sees it. A track record
  (`rules.Record`) is checked the same way against `refRecord`
  (`record_reference_test.go`), which finds the dates an action passed
  over by asking `refEval` of each day: over random histories of every
  shape (`TestRecordAgainstTheReference`), and for the dates a late
  completion and a roll pass over in `FuzzRepeatRule`. `Record` walks a
  rule once for each run of actions anchored on one series
  (`passedOver`); the reference never does, so that the walk's reuse is
  what is checked. `wire`'s `FuzzParseDate`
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
  by running `serve`, which sets it, first calls `testlog.Keep(t)`
  (`internal/testlog`, whose `Capture` calls it; `auth`, `api` and
  `api_test` have a copy of their own, `keepLoggers`, which their
  `captureLogs` and `debugLogs` call), and never puts back `slog.Default()`
  alone. `slog.SetDefault`
  with a handler of its own also sends the `log` package's output to that
  handler, and putting the old default back does not undo it, since that
  default writes through the `log` package: every later log line in the
  binary went to the first capturing test's buffer, and a test that failed
  under load left no line saying why
  (`TestCapturePutsTheLoggersBack`). A new package whose tests capture
  logs, or need a buffer safe for goroutines (`testlog.Buffer`), uses
  `internal/testlog`.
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
- Tests in `auth` give every wait the server bounds tightly a minute
  (`generousTime`): a user lookup, for its turn and in all, not the
  server's 2 s and 8 s (`lookupWait`, `LookupTimeout`); a refresh and a
  code exchange at identity's token endpoint, not 3 s and 15 s
  (`refreshTimeout`, `exchangeTimeout`); the key fetch, not 5 s
  (`jwksTimeout`); and opening a database connection, not `internal/db`'s
  8 s (`connectTimeout`), through the pool's `connect_timeout`
  (`generousConnect`). Under load each can run out with nothing wrong, and
  the request then goes on with no caller: `gray.ensure_user` and the
  username's update have taken longer than 5 s, and
  `TestTwoUsersRefreshingConcurrentlyGetTheirOwnTokens` failed so after
  8.55 s, as the refresh, the key fetch or the connection running out
  makes it. So no test may rely on the production limits being generous:
  in `auth`, build it on `testEnv`, and a second `Auth` with
  `testEnv.another`, never `New` alone. A test of a limit sets its own
  (`lookup_test.go`, `TestKeyFetchTimesOut`, the "a timeout" cases), and
  `TestTheTimeLimitsAreTheProductions` pins `New`'s and
  `MaxUserLookups`' 2: change it with them. A test whose lookups must still
  be running at some step holds them until then
  (`slowEnsure.installGate`), never for a time they are merely likely to
  outlast.
- A test of the database waking from suspension puts a `testdb.Proxy` in
  front of its database: asleep, the proxy accepts a new connection and
  holds what it sends until it wakes, as Neon's proxy holds one while it
  wakes a compute. A test wakes it at a step it chooses (`Sleep`, `Wake`,
  waiting on `WaitFor` until a connection is held), never after a time,
  and makes the database not answer in time by never waking it, with the
  limit under test set short: the lookup's in `auth`, a pool's
  `connect_timeout` in the URL elsewhere. It asserts counts (`Stats`:
  connections accepted, held, open, passed on), never times
  (`internal/db`, `internal/auth` and `internal/api`'s `wake_test.go`).
  `SleepFor`, a wake of fixed length, is for the measurement by hand
  (`internal/api`'s `measure_coldstart_test.go`), whose results the server
  design's 5.3 records. A goroutine count is polled by hand, never with
  `require.Eventually`, whose check runs in a goroutine of its own.
- A test sets `idptest`'s exported fields before anything reaches the
  stub, never after: its handlers read them without its lock, so a write
  while one is still at work is a data race, which the race detector
  reports only when the timing lines up. What a test changes while the
  stub may be serving goes through a method, under its lock, the audience
  through `SetAudience`. A call whose client gives up while the stub
  stalls or holds it is dropped, its handler reading nothing more, and
  identity that never answers in time is `HoldToken`, whose `lift`
  returns only once every call it held has left its handler
  (`TestHoldToken`), so none outlives the step that made it.
- `internal/dbtest`'s `backup_test.go` runs the nightly backup's two
  scripts, read from `k8s/prod/backup-cronjob.yaml`, and the runbook's
  restore, in the binary's own Postgres container, through `testdb`'s
  `InContainer`, `CopyIn` and `ReadFile`: as user 1001, in a directory of
  its own, reaching a database at `OwnerURLInContainer`, the container's
  own address, where Postgres asks for the password (its image trusts the
  loopback address, which would let a wrong one in). The backup's rules
  are `k8s/CLAUDE.md`'s.
- `internal/deploytest` is test-only (its one non-test file holds the
  package comment) and may import `internal/config` and nothing else from
  this module.

### Command-line client

`README.md`'s "The command-line client" says how it is used. Every byte it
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
  wrapped to fit is measured by `termtext.MaxWidth`, an upper bound.
  Columns are padded by `termtext.Width`, what an ordinary terminal draws,
  never by `MaxWidth`, which put a row's later columns one to the left for
  each character of East Asian ambiguous width (’, “, …, —) its text held.
  A padded cell takes its column's width plus its own `termtext.Slack` at
  its widest, so a padded column that is cut to fit is cut by
  `render.fitColumn` (`termtext.WidestColumn`, `termtext.CutColumn`),
  never by `Width` alone, and the last cell of a line by `MaxWidth` to the
  room its own line leaves it at its widest; a column that is never cut
  keeps room for its cells' largest slack (`render.column`). No line is
  wider than the terminal at its widest, on any terminal: shifted there,
  never wrapped (CLI design, section 7; `TestEveryRowFitsAndLinesUp`,
  `FuzzFitsTheWidth`). Only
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
  `/projects/{id}/labels`, `/tasks/{ref}/comments`, `/filters`,
  `/feedback`), reopen,
  move, every `DELETE`, and complete and skip without an occurrence date.
  A request that may have been applied (a `TIMEOUT`, a failure after it was
  sent, an answer gray cannot read) is reported as "may or may not have
  been made" with how to check (`render.Unknown`). One invocation has at
  most 4 requests in flight (`client.MaxInFlight`, the server's per-user
  cap); a command that fans out goes through its one `Client`.
- Request bodies are `wire` types, and the server refuses a member it does
  not know: a new request member reaches users as soon as a CLI built with
  it ships, so deploy the server first.
- `--json` prints the server's bytes. Its one join is `gray show`'s: a
  repeating task's track record, asked for after the task and only for a
  repeating task, as the member `track_record`, `null` for a one-off
  (`withTrackRecord`), every member of the task's as it was. A record
  that cannot be read leaves the task shown in text and exits 1; with
  `--json` nothing is printed, so that a script never reads a repeating
  task without its record as a one-off.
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
- Typed entry's grammar (`internal/cli/typed`, design
  `2026-12-04-typed-entry-design.md` section 5) has a second
  implementation, the web app's port (`web/CLAUDE.md`, "Web app"). **A
  new marker or form is three changes:** the Go, the TypeScript and the
  cases (`2026-12-04-typed-entry-cases.md`), then `make typed-cases`; a
  row of the cases that the rules do not give is a defect in one of them.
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
  the child is killed when the test ends. A test of the built gray on a
  pseudo-terminal never types a key that must land within one of the
  binary's own real waits, such as `picker.Settle`: whether it does is
  timing. Such a rule is held in `internal/cli` with an injected `After`
  (`TestRmIgnoresWhatComesJustAfterThePick`), and the binary's wiring of
  stdin by `TestSystemEnvActsOnStdin`. `internal/clitest` shares one database per test binary, so
  it has no `t.Parallel` (`New` refuses one) and scopes every assertion to
  the test's own user (`OwnCount`, `OwnTask`). `fakeapi`'s routes follow
  `api.Routes()` (`TestFakeAPIRoutesExistOnTheServer`).
- No literal invisible or control character in a `.go` or `.sql` file
  (`TestNoHiddenCharactersInSource`): write the eight-digit escape
  `\U0000XXXX`, since some editing tools turn `\uXXXX` into the literal
  character.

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
  (`TestLabelNameMigrationWaitsOutARequest`), and migration 0014 so too,
  for its index (`TestLabelCaseMigrationWaitsOutARequest`). Migration 0015
  locks `gray.tasks` and `gray.task_events` together, as the rule asks of
  two tables (`TestTrackRecordMigrationWaitsOutARequest`). A migration that only
  replaces a view, as 0013 does, locks no table and needs no loop: it
  queues for the view under its own `SET LOCAL lock_timeout = '5s'`, with
  `SET LOCAL statement_timeout` above it so that the wait ends in 55P03,
  never 57014, holding only `ACCESS SHARE` on the tables, so it cannot
  deadlock with a request (`TestOverdueMigrationQueuesForTheView`).
- **A task's labels are looked up one link at a time, never by a join.**
  `gray.tasks_computed`'s `labels` and `label_ids`, and the store's
  `removeTaskLabelsSQL`, find each live link's label in a `LATERAL`
  sub-query ending in `OFFSET 0`, which Postgres cannot flatten into a
  join (migration 0011, step 7). With statistics on `gray.labels`, Postgres
  reads the link's own label by its id, through `labels_pkey`. While
  `gray.labels` has never been analyzed, it reaches the label through
  `labels_project_id_folded_name_live_key` instead (migration 0014's, led
  by `project_id` as 0002's index it replaced was), with the membership
  array as the index condition and the id as a filter, and so reads all of the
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
- **A second stop signal can come as raw mode is entered.** gray exits as
  soon as `picker.Abandon` returns, so `Pick` prepares its items and
  registers itself for `Abandon` before it enters raw mode, and enters it
  under its session's terminal lock, which `Abandon`'s restore takes too:
  `Abandon` either finds the terminal not yet raw, and `Pick` then never
  makes it so, or waits for raw mode to be on and restores it. Enter raw
  mode nowhere else, and never outside that lock
  (`TestAbandonAsRawModeIsEntered`).
- **An API path in another case** (`/API/v1/me`) must never fall through
  to the app: `isServerPath` compares ignoring case.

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
