# Working on the Go module

Standing rules and known traps for `api/`: the database and its
migrations, the server, and their tests. The root `CLAUDE.md` holds what
applies everywhere: the commands CI runs, the image and the repository's
rules. Two areas of the module keep their own rules:

- `internal/cli/CLAUDE.md`: the command-line client, gray. It governs
  `internal/cli/...` and also `cmd/gray` and `internal/clitest`, which lie
  outside that directory: read it before changing any of them.
- `internal/mcp/CLAUDE.md`: the MCP server, `internal/mcp` and
  `internal/mcptest`.

The web app's end-to-end suite, `internal/webtest`, keeps its rules in
`web/CLAUDE.md`; the deployment's manifests keep theirs in
`k8s/CLAUDE.md`.

## Commands

The commands CI runs, and the rules for every `go test` run, are in the
root `CLAUDE.md`, "Commands". Besides them:

- Before a pull request that adds or changes a database test, run `make
  test-cpu-limited` from the root (this run's Postgres containers held to
  half a CPU, `GOMAXPROCS=1`; `PKGS` narrows it), since CI is slower than
  a laptop. A test that fails only there is timing-sensitive: make it
  assert counts or plan shapes instead of time, or widen a deadline that
  only bounds a hang; never skip it. CI gives each package's tests a
  `-timeout` sized from a measurement, 15m in the plain run and 10m under
  the race detector, and each shard's job 20 minutes, room for its setup
  beyond that (`TestCIGoJobs`): change them together.
- `internal/store`'s slow plan tests test Postgres's plans, not Go's
  concurrency, so their files (`*_plans_db_test.go`,
  `statements_db_test.go`, `requests_db_test.go`, `weights_db_test.go`)
  are built `//go:build !race`; a new one goes in such a file, and what
  they share with other tests in `plans_db_test.go`. Both builds must
  compile: `go test -race -count=1 -run xxx ./internal/store/`.
- Measurements made by hand, never in CI, are test files tagged
  `//go:build measure` (`internal/*/measure_*_test.go`); each file's
  comment gives its command, and the results go in the pull request's
  description. No other build compiles them, so run `go vet -tags measure
  ./...` after changing anything they call.
- `TestCheckForeignTable` always skips: a foreign data wrapper needs a
  superuser to create, and the tests migrate as a role that is not one.

## Standing rules

### Database

- Postgres 18, as the production database on Neon runs; the tests use
  `postgres:18-alpine`. Use no Neon-only feature.
- Migrations are plain SQL files, `migrations/NNNN_name.up.sql`, embedded
  in the binary. There are no down migrations. Never edit a migration that
  may have been applied somewhere, since a database records only the
  version it reached and would silently differ; add a new one.
- A migration is one transaction: no transaction control (function
  bodies dollar-quoted, not `BEGIN ATOMIC`), nothing that commits as it
  goes or refuses a transaction (`CALL`, `VACUUM`, `REINDEX`,
  `CONCURRENTLY`), and at least two statements, since Postgres runs the
  one string golang-migrate sends as an implicit transaction only then
  (`TestMigrationsAreOneTransaction`, `oneStatementMigrations`). So one
  that fails on a lock (55P03, 40P01) is undone whole, and `migrate.Up`
  records the previous version again, not dirty, for the Job's retry
  (`TestUpUndoesOnlyALockFailure`); any other failure stays dirty, for a
  person to repair (`docs/deploy-runbook.md`, "When a migration fails").
- There are three roles: `gray_app` (the server), `gray_views` (owns the
  views) and `gray_filter` (runs users' filters). Each is `NOSUPERUSER
  NOBYPASSRLS NOCREATEDB NOCREATEROLE NOINHERIT` and owns no table.
  Migrations create them `NOLOGIN`, with no password, and only when
  missing, since roles belong to the whole cluster; `gray_app`'s login is
  a manual step (`README.md`).
- Tables and functions live in schema `gray`. The public views live in
  schema `api`, which holds nothing else. `gray_filter` has no `USAGE` on
  `gray` and no privilege on its tables; it reads only through `api`.
- Every table in `gray` has `id uuid PRIMARY KEY DEFAULT gen_random_uuid()`,
  `created_at`, `updated_at` and `deleted_at`, all `timestamptz`, with
  `updated_at` kept by a trigger calling `gray.set_updated_at()`, and both
  `ENABLE` and `FORCE ROW LEVEL SECURITY`.
- Enumerations are `text` columns with a named `CHECK`, never enum types:
  a value can later be removed from a `CHECK` but not from an enum.
- Nothing is ever hard-deleted. `gray_app` never gets `DELETE` on anything;
  a row is deleted by setting its `deleted_at`.
- `gray_app`'s `UPDATE` grants are per column: a new column a user may edit
  needs its own `GRANT UPDATE (column)`. Identity and attribution columns
  are never granted, so that one mass-assignment bug cannot rewrite who a
  row belongs to: `id`, `created_at`, `updated_at`, `idp_user_id`,
  `personal_project_id`, `created_by`, `author_id`, `actor_id`,
  `filters.user_id`, and every `task_id`, `label_id` and `project_id` but
  `tasks.project_id` and `images.task_id`. Moving a task is an edit and
  `ON UPDATE CASCADE` carries it to the task's rows. A private draft can
  acquire `images.task_id` and optionally `images.comment_id` once.
  `gray.guard_image` prevents reassignment and revival. On soft deletion
  it clears inline bytes or records who retired the object for cleanup.
  `users.username` is granted for
  sign-in, which stores it; no request may set it (`wire.UserPatch`).
  `account_access` grants only its decision (`standing`, `grant_reason`,
  `decided_at`): never whose row it is, its username or its note.
- `gray_app`'s `INSERT` grants are per column too. `id`, `created_at`,
  `updated_at`, `deleted_at` and `task_events.occurred_at` are never
  granted, so a server bug cannot choose a row's id (which could collide
  with another user's row and reveal it), backdate a row or create it
  deleted: a row that should start deleted, in a test too, is inserted
  live and then soft-deleted. Who did it (`created_by`, `author_id`,
  `actor_id`, `filters.user_id`) is insertable, and the INSERT policies
  require it to be the current user.
- A live `task_labels` row's label must be in the row's project
  (`check_task_label_in_project`, 23514 as `task_labels_label_in_project`),
  so a move first retires (soft-deletes) every live link of the task, links
  to deleted labels included, and then changes `project_id`; deleting a
  label retires its live links too.
- A task has at most 50 live `task_labels` rows (`check_task_label_count`,
  23514 as `task_labels_max_per_task`). The trigger locks the task's row
  first, which makes the count sound only at `READ COMMITTED`: keep every
  transaction that writes `task_labels` there. Trigger functions hold no
  `EXECUTE` grant, since Postgres does not check it when a trigger fires
  (`TestFunctionGrants`).
- Short ids and task references read `gray.tasks` one of the caller's
  projects at a time, through the index on `(project_id, id)`, so their
  cost depends on the caller's own tasks only. Bound such a read by the
  project, never by `id` alone, which lets Postgres walk the primary key
  through other users' tasks (`internal/store/tasks.go`, `shortID`).
- A project's live labels have names unique ignoring case
  (`labels_project_id_folded_name_live_key`), folded as typed entry's `Key`
  folds them: NFC, white space collapsed, `casefold` under `C.UTF-8`,
  never `lower()`, which is looser. Change `Key`, the index (by a new
  migration) and the store's expression (`labelKeyOpen`, `labelKeyClose`)
  together (`TestLabelNameIndex`, `TestLabelKeyIsTypedEntrysKey`). Project
  names are not unique: no index can reach across a user's memberships.
- A task's dates and intervals are bounded (`ready_lead_days` 0 to 3,660;
  `due_date` and `ready_date` 1900-01-01 to 2200-12-31; `completed_at` from
  1900). Keep anything new a view computes with bounded too: one row whose
  arithmetic leaves the range of a date makes every read of the view fail.
- A timed task is overdue once the first instant the user's clock shows
  its due date and time has passed. Never use `(due_date + due_time) AT
  TIME ZONE zone`, which takes the later instant across a clock change;
  read it as `gray.tasks_computed` does (`TestIsOverdueAcrossDaylightSaving`),
  and add hours, never a day, to an instant, since a filter sets the
  session's zone to the user's.
- `gray_app` cannot write `project_members`, which only the `SECURITY
  DEFINER` functions write, and can only read and insert `task_events`,
  which is append-only.
- `gray.tasks.repeat_changed_at` is set by the `set_repeat_changed_at`
  trigger only, and `gray_app` holds no grant on it
  (`TestAppRoleCannotWriteRepeatChangedAt`): change what starts a
  repeating task's new track record in the trigger, by a migration, never
  in Go.
- Every insert into `gray.task_events` names `rolled_forward` (`true` in
  `rollForwardSQL`, `false` in `addEventSQL`); a new insert sets it too.
  The column has no default, so that a release that does not know it,
  still serving during a deploy, writes null, which the track record reads
  as unknown, never as `false`, a person's skip.
- The current user is the transaction-local setting `app.current_user_id`,
  set by each transaction's first statement (`internal/db`'s
  `firstStatement`, with the role, the timeouts, JIT and sequential scans;
  `TestFirstStatement`) and read only through `gray.current_user_id()`,
  which returns `NULL` when it is missing or not a uuid, so every policy
  fails closed. Never set it, or any other setting, for a whole session:
  Neon's pooler shares one session among many clients.
- A transaction acts as one of four, chosen by how `internal/db` opens it,
  and its first statement sets the settings for that one and empties the
  rest (`TestEachWayOfAskingSetsWhoAsksAndNothingElse`): `WithUser` (a
  Gray user, `app.current_user_id`), `WithNobody`, `WithAccount` (an
  identity account that may have no Gray user, `app.current_account`,
  read through `gray.current_account()`) and `WithOwner` (an owner's
  account, `app.current_account` and `app.account_owner`, read through
  `gray.current_account_is_owner()`). Each function returns `NULL` or
  false for a missing or malformed setting. `gray.account_access`, who
  besides the owners may use Gray, is reached only as an account or an
  owner: an account sees and inserts only its own row, pending; an owner
  sees every row and updates only the decision. A user's transaction sees
  none of it, and `gray_filter` holds nothing on it.
- No Gray user row is made for an account that may not use Gray: sign-in
  (`auth.mapUser`) reads the account's access before `gray.ensure_user`.
  Who may is decided there and only there, for every path (browser,
  bearer, MCP tool call): an owner (`OWNER_USER_IDS`) always, anyone
  while that list is empty, and otherwise only an account whose
  `account_access` row is `granted`.
- The pool closes a connection after 4 minutes unused (`maxConnIdleTime`)
  and keeps no minimum open, whatever the connection string says
  (`TestOpenDropsIdleConnectionsBeforeTheDatabaseSuspends`). Neon suspends
  a compute after 5 minutes of inactivity and may count an idle connection
  as activity, so never raise the idle time to 5 minutes, set a minimum,
  or add anything that uses a connection at idle.
- The `SECURITY DEFINER` functions are exactly `gray.member_project_ids`,
  `gray.ensure_user` and `gray.create_project`. They work only because
  their owner, the migrating role, bypasses row-level security, which is
  why `gray-server migrate` refuses a role that does not.
  `gray.member_project_ids()` returns `'{}'`, never `NULL`, without a live
  membership, so every policy that compares with it fails closed.
- `PUBLIC` may execute no function in `gray`; each role gets `EXECUTE` on
  what it needs. `gray_filter` may execute only `gray.current_user_id` and
  `gray.member_project_ids`, which the views and policies call (and, with
  no `USAGE` on `gray`, cannot call by name); `gray_views` none.
- Nothing may depend on `PUBLIC` lacking `set_config` or the database's
  `TEMPORARY` privilege: the migrations revoke them only where the
  migrating role may, which on Neon it may not be. The filter's parser and
  its allowlist of functions keep a filter from changing the role or the
  current user, and functions pin their `search_path`.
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
  `MaxConns` explicitly (`DATABASE_MAX_CONNS`, default 12, at least 8,
  which `config.Load` and `serve` enforce).
- No database work outlives its request. Every transaction has a
  9-second statement timeout and a 5-second lock timeout, either of which
  is `TIMEOUT`; a filter's own 2-second one, in its savepoint, is the
  filter's "took too long", never a server error. A request whose context
  ends mid-statement has Postgres cancel it (`cancelOnContextEnd`). A
  connection may take 8 seconds to open (`connectTimeout`), long enough
  for Neon to wake a suspended compute.
- Start-up (`serve` and `migrate`) reaches the database through
  `db.Retry` (`startupRetry`), which tries again only what
  `db.Unreachable` says is the database out of reach, never an error
  Postgres or Neon's proxy sent (a refused password above all) or the
  schema check's verdict: keep that classifier the one place this is
  decided, and refuse what is uncertain. Its 35 s leave the schema check
  10 s of `startupTimeout` (45 s), which the start-up probe (60 s)
  outlasts by at least 10 s (`TestTheStartupRetryIsProductions`,
  `TestBaseProbes`): change them together. Only the final refusal is an
  `ERROR`, which the owner's alert reads; each retry is a `WARN`.
- Every route that needs a caller takes one of its user's request slots
  (`httpx.RequestLimiter`) after sign-in and before the database: at most
  4 per user and `DATABASE_MAX_CONNS` less 4 in all, waiting at most 2
  seconds before `BUSY`; its body is read first (`httpx.BodyBuffer`), so a
  slow body holds no slot. Sign-in's user lookups come before any slot, at
  most `auth.MaxUserLookups` (2) at once, which with 2 kept back are the 4
  connections the slots leave. A lookup has `auth.LookupTimeout` (8 s),
  which covers the database waking (that can take over 5 s), and ends 2 s
  inside the request's deadline; keep the connect timeout no shorter. Time
  running out before the database answered is `TIMEOUT`, never
  `DATABASE_ERROR`. A request holds at most one pooled connection at a
  time; keep it so, or a user could hold more than 4. An MCP tool call
  takes one of the same slots.
- There is no authorization in Go. Row-level security decides what a
  caller may see or change; a row it hides is `NOT_FOUND`, exactly as if it
  did not exist, and Go never compares a row's owner or member with the
  caller. The one exception is who is an owner, which is configuration
  (`OWNER_USER_IDS`), not a row: `auth.RequireOwner` refuses anyone else,
  and a bearer caller, before an `Owner` route opens `WithOwner`, the only
  way the database's `app.account_owner` is ever set.
- Access is cached per server, and the bound is short: an account that is
  not an owner has its Gray user id, or its refusal, remembered for
  `accessCacheTTL` (30 seconds, `internal/auth/users.go`), and an owner's
  decision forgets the account's entry on the server that made it
  (`auth.ForgetAccess`), so a revocation takes effect at the account's
  next request there and within 30 seconds on any other
  (`TestDecisionsTakeEffectPromptly`). Never lengthen it without the
  owner's decision; the runbook and the README state it.
- What an account without access can store or send is bounded: one
  `account_access` row, its username from the verified token, a note of at
  most 500 characters (`auth.ValidAccessNote`, and the database), and at
  most 20 new requests a day in all on a server (`requestsPerDay`); a
  repeated request makes no row and sends no notice, and the owners'
  notices are bounded again by `report` (20 a day).
- A refresh ends a session only when identity answers `invalid_grant` with
  status 400 (RFC 6749, section 5.2), or the refresh cookie cannot be one
  this server set. Any other answer, `invalid_grant` with another status
  among them, sets `refresh_backoff` and keeps the session
  (`TestOtherRefreshFailuresBackOffAndKeepTheSession`). If the access token
  cannot be used while renewal or key verification is unavailable, return
  `503` with `Gray-Session: unavailable` and `Retry-After` before running the
  operation. The web app sends `Gray-Session: defer-renewal` on its data
  requests. A `428` with `Gray-Session: renew` tells it to renew with a
  keepalive `POST /api/internal/session/renew` under an origin-wide Web Lock.
  Renewal checks the cookies and returns 204 without a database lookup; it
  never decides access, so a session without access is renewed too. Its 25-second deadline covers the token exchange and key lookup.
  A new sign-in requires both a valid access token and a usable refresh token
  before writing any session cookie.
- The `account` cookie is set and cleared with `refresh_token`, never
  apart (`internal/auth`'s `account_test.go`). It holds the account's tag,
  an HMAC of identity's `sub`, which the page carries in `<meta
  name="gray-account">` and a response to a cookie caller in
  `Gray-Account`, with no database work. The tag is not a credential and
  nothing accepts it as one. On a browser write, a supplied `Gray-Account`
  must match the verified session before the handler runs. A 409 carries
  the current tag so the stale page can reload.
- A task returned to a caller is read through `gray.tasks_computed`, never
  `gray.tasks`, so readiness, expiry and bumping are computed in one place.
  `store` reads `gray.tasks` only for what the view cannot give: a write's
  locking read and checks, roll-forward's candidates, a delete's counts
  (`ProjectContents`), `repeat_changed_at` (`recordTaskSQL`), and, since
  they include deleted tasks, short ids, task references and a deleted
  label's links (`unlinkLabelSQL`).
- Errors are wrapped with context and never discarded. No panics outside
  `main`. `context.Context` is the first parameter of anything that does
  I/O. `httpx.Recover` catches a panic only in the request's own
  goroutine; one in any other ends the process, so a goroutine that runs
  request work recovers its own, as `internal/mcp`'s do.
- Logging is `log/slog`. Never log tokens, cookies, secrets, email
  addresses, connection strings, filter text or filter results. A Postgres
  error is logged by its SQLSTATE and identifiers (`db.LogAttrs`), never
  by its message or detail, which can quote a value, in both commands;
  golang-migrate's error copies that text into its own, so a failed
  migration is logged by `migrateErrorAttrs`
  (`TestAFailedMigrationLogsNoPostgresText`).
- **What may reach Sentry** is decided in `internal/report` alone: its
  event types (`serverEvent`, `browserEvent`, `feedbackEvent`) are the
  allowlist, and the logging rule holds there more strictly: a route's
  pattern, never its path; the account's tag, never the `sub`, but for
  a request for access (`accessEvent`), which carries the asking account's
  `sub`, username and note and nothing else, so that the owner can find
  and decide it; an error's innermost Go type, never its text; a stack's
  frames, never a panic's value; a person's own words only in a feedback
  or a request's note. A new field, tag or
  attribute is the owner's decision and a change to
  `TestNothingForbiddenLeaves`. Every log message is a string literal
  (`TestEveryLogMessageIsALiteral`), since it becomes an event's message.
  The reporter is bounded (`budget.go`: each source its own budget, each
  person's below the day's), its own lines are WARN at most, never ERROR,
  which would report themselves, and neither report route touches the
  database (`TestReportsTouchNoDatabase`).
- The packages import one another only as this table says, in their
  non-test code. Six tests hold parts of it: `TestWireImports` (`wire`),
  `TestImports` (`webwire`), `TestLibraryImportedOnlyHere` (the Postgres
  parser library in `filter/pgparse` only), `TestTheMCPLibraryStaysInMCP`
  (the MCP SDK in `mcp` only, and `mcp` imported by `api` only),
  `TestTheBrowserDriverStaysInTests` (chromedp in `webtest`'s tests only)
  and `TestCLIDependencyGraph` (the CLI's graph); keep the rest in review.

  | Package | May import from this module |
  |---|---|
  | `wire` | nothing: the standard library and `github.com/google/uuid` only, since the CLI imports it |
  | `webwire` | `wire` only, besides what `wire` may import |
  | `config`, `db`, `rules`, `slots`, `filter/pgparse`, `schemacheck`, `migrations` | nothing |
  | `migrate` | `migrations` |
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
  | `testdb` | `db`, `migrate` |
  | `auth/idptest` | `config` |
  | `filter/filtertest` | `filter` |
  | `testlog`, `report/reporttest` | nothing |

  The last four rows are test helpers, imported by tests only. The suites
  `internal/clitest`, `internal/mcptest`, `internal/webtest`,
  `internal/dbtest` and `internal/deploytest` are test files only (and at
  most a `doc.go`), imported by nothing.
- The error envelope is `{"error":{"code","message","fields"?}}`, its
  codes the `Code` constants of `internal/httpx`. A new code goes in
  `httpx`'s `const` block as a string literal, in `ops`' if an operation
  returns it, and in `api.httpError`'s conversion; then run `make types`.
- The wire format: snake_case members; ids are UUID strings; dates
  `YYYY-MM-DD`, times of day `HH:MM`, timestamps RFC 3339 in UTC with `Z`
  in responses; every member of a response present, `null` for no value;
  arrays never `null`; `Cache-Control: no-store` on every `/api` and
  `/oauth` response; bodies at most 1 MiB. Lists take `limit` (default
  200, at most 1000), `offset`, and `sort` and `order` from an allowlist;
  rows with equal sort keys are ordered by id (`TestListPagingIsStable`).
- In a request type, a patch member is a `wire.Optional` and every other
  optional member a pointer or slice, each tagged `omitzero`, so that a
  client (the CLI imports `wire`) leaves out what it did not set rather
  than sending `null`; in a patch, `null` clears. No response type is
  tagged `omitzero` or `omitempty`.
- Every struct in `wire` is listed in `wire.Types()`, every struct in
  `internal/webwire` in `webwire.Types()`, and every patch member the
  server refuses as null in `wire.NonNullable()`; tests fail otherwise.
  `web/src/api/types.gen.ts` is generated from them by `make types`, and
  CI fails when it is stale. Never edit it by hand.
- The web app is served by `internal/api`'s router fallback (`webapp.go`),
  never for a path that is the server's (`/api`, `/oauth`, `/mcp`,
  compared ignoring case by `isServerPath`, so `/API/v1/me` never falls
  through), a dot segment, or a `.html` or `.map` file; files only from an
  `os.Root` with an extension in `fileTypes`
  (`TestServerPathsNeverFallThrough`, `TestWhatIsNeverServed`).
- Routes under `/api/internal` are the web app's own: not the public API,
  free to change with the web app, and never called by the CLI or any
  other client. Their types live in `internal/webwire`, which `wire`'s
  import graph may not hold (`TestCLIDependencyGraph`). Each is a `GET`
  `User` route except for image upload, error reporting, session renewal and access:
  the `Applicant` routes, an account's own standing and its request, and
  the `Owner` routes, the list and a decision, each a browser session's
  only (`TestTheRouteTableIsExactly`); the app's other writes go through
  `/api/v1`.
- `POST /api/internal/images` takes a base64 PNG or JPEG as JSON.
  `GET /api/internal/images/{id}` returns image bytes on success. Drafts
  are private for 24 hours. The parent write must bind the image in
  the same transaction. Access then follows the task's current project.
  The image lines count toward the text limits below.
- The image UUID is its object name. Check access through `store.GetImage`
  before any bucket read. Only `internal/imagebucket` talks to GCS.
  Never hold a database transaction across storage requests. Reserve
  the upload first, expose its ID on success and clean up removed objects
  only after commit. Keep cleanup bounded and driven by requests, so the
  database can sleep. Local and preview databases can store inline bytes.
- Field limits, which the filter's cost bounds rest on: a task's title 1 to
  500 characters after trimming; a description and a comment's body at
  most 20,000; project, label and filter names 1 to 100 after trimming; at
  most 50 labels on a task (`ops.MaxLabelsPerTask`). The database enforces
  the maxima a filter can reach too. `TestFieldLimitsAgree`
  (`internal/dbtest`) fails when the database's limits, the Go limits and
  the cost model's sizes disagree; never raise one without re-deriving the
  filter's bounds (the header of `internal/filter/allowlist.go`) and
  adding a migration. A label's name also may not look like a date
  shortcut's body (ASCII digits, then `d`, `w`, `m` or `y` in either
  case), so that in typed entry `+3d` is always a date: Go
  (`rules.IsDateShortcutName`), gray (`dates.IsShortcutBody`) and the
  database (`labels_name_not_a_date_shortcut`) refuse it alike
  (`TestLabelNameRuleAgrees`, `TestIsShortcutBodyIsTheServersRule`).
  Change the three together.
- Filter limits: input at most 2,000 bytes; tree depth at most 50 and at
  most 500 nodes; work per row at most `filter.MaxRowWork`; a 2-second
  statement timeout; at most 50,000 matching ids; one filter at a time per
  user and four per process, on top of the request's own slot.
- The filter's plan-size bound (`maxPlanNodes`) counts each column a
  filter names at its weight once (`columnWeights` in
  `internal/filter/allowlist.go`), which rests on the fence in `api.tasks`
  (Traps). Never raise a weight or `maxExpandedNodes`, or remove the
  fence, without re-deriving the bound (the comment on `columnWeights`;
  `TestColumnsMatchTheView`, `TestPlanNodesAreBoundedByTheEvaluatedSize`).
- `internal/filter/pgparse` is the only package that may import the
  Postgres parser library, `github.com/pganalyze/pg_query_go/v6`, which
  is C: the server is built with cgo because of it, and nothing the CLI
  imports may depend on it.
- The C parser has no stack guard: deep enough input overflows its stack
  and kills the process, which `recover` cannot catch. So `pgparse` caps
  input size (`MaxInputBytes`) and tree depth (`MaxDepth`), and raises the
  default thread stack from a C constructor; the server calls
  `pgparse.CheckStack` at start-up. Never raise those caps without
  re-running `TestWorstCaseShapes` on musl, which has the smallest thread
  stacks: the `Go (musl)` check does that.
- No literal invisible or control character in a `.go` or `.sql` file of
  the module (`TestNoHiddenCharactersInSource`, in `internal/cli`): write
  the eight-digit escape `\U0000XXXX`, since some editing tools turn
  `\uXXXX` into the literal character.

### Tests

- Tests connect as a superuser only to create the test owner role and the
  test databases. Migrations in tests run as `gray_owner`, which has
  `CREATEROLE` and `BYPASSRLS` but is not a superuser, mirroring Neon's
  `neondb_owner`; a superuser would hide ownership and grant mistakes.
- `testdb` retries a failed container start once (`startTwice`, and
  `startPostgres` on "No such image"): a binary whose start fails twice is
  worth a look, not a re-run.
- Every database in one test binary shares the cluster's roles. A test that
  changes a role's attributes or memberships must undo the change when it
  ends, as `alterRoles` in the safety check's tests does, and must not run in
  parallel with other tests.
- `internal/dbtest/nologin` must stay alone in its package. It needs a
  cluster where the roles do not exist yet, and any other test in its binary
  could create them first.
- `testdb` creates every database with the builtin provider's `C.UTF-8`,
  as production's, so text sorts by code point (`'B' < 'a'`). No test may
  expect a locale's order.
- A task's short id is the shortest prefix of its id that no other of the
  user's tasks shares, so a task made later can share it, and a short id
  read before then becomes ambiguous (about one time in 65,536 a task). A
  test names a task by its id, or reads its reference again once the last
  task is made (clitest's `refOf`; mcptest's `seed`). Before a pull
  request that adds or changes a test that makes tasks through the server,
  run its package with `GRAY_TASK_IDS_COLLIDE=1` (`testdb`'s
  `CollideTaskIDs`), under which every such test fails every time:
  `GRAY_TASK_IDS_COLLIDE=1 GRAY_REQUIRE_DOCKER=1 go test -count=1
  ./internal/clitest/ ./internal/mcptest/ ./internal/api/ ./internal/ops/`.
- A test that checks a plan, or the rows a statement reads, runs its
  statements through `internal/db`'s `WithUser`, so that they run under the
  first statement's settings, as the server's do; `testdb`'s `AsUser` sets
  only the current user, for seeding and tests of access. A test that
  cannot use `WithUser` says why, as `planReader`
  (`internal/store/filterquery_db_test.go`) does.
- Plan tests assert counts and plan shapes, never time, and run a filter
  under `planTestTimeout`, not its own 2 seconds. Each shape gets its own
  database and runs in both statistics states (`testdb`'s `Unanalyzed`,
  `Analyze`). Keep every table of one under 30,000 rows, which `ANALYZE`
  reads whole; above that it samples, and plans change between runs. A
  test that relies on a setting or a fixture to forbid a plan includes a
  control showing the plan without it.
- A new kind of request, or a new statement in one, goes in
  `everyRequest` (`internal/store/statements_db_test.go`), where
  `TestEveryStatementReadsOnlyTheCallersRows` requires every scan of a
  table of `gray`, nested plans included, to be an index scan bounded by
  an equality on its index's leading column, in 40 small databases. A
  plan that shows in few databases is caught in most runs, not every run:
  a failure there, even once, is real; a pass is evidence, not proof. A
  new task read or filter shape also goes in `shapeRequests`
  (`internal/store/requests_db_test.go`), run beside another user's
  14,000 tasks; sign-in's statements are `internal/auth`'s
  (`TestSignInReadsOnlyByKey`).
- `gray.member_project_ids()`'s `array_agg` has no `ORDER BY`, and must
  not get one: with one, Postgres can skip scan
  `project_members_project_id_user_id_key` through every project's
  entries (`readsMembershipsByUser`).
- `internal/rules` is checked against a deliberately naive reading of
  repeat rules, `refEval` (`reference_test.go`), and `rules.Record`
  against `refRecord` (`record_reference_test.go`). Keep them independent:
  they share nothing with the code they check but `Date` and the mode
  constants, or the readings agree by construction. A shape `ValidateRule`
  newly accepts goes in `refShapes` and `refRuleOf` and is read by
  `refEval`, or no comparison ever sees it.
- `FuzzParse` refuses an accepted filter whose rough work (`roughWork` in
  `internal/filter/fuzz_test.go`, an upper bound worked out apart from the
  cost model) is over twice `filter.MaxRowWork`. Keep each figure an upper
  bound, but not so loose that it refuses what the model rightly accepts,
  and add any input it wrongly refused to the seeds.
- A test that changes `slog`'s default logger, with `slog.SetDefault` or
  by running `serve`, first calls `testlog.Keep(t)` (or its package's
  `keepLoggers`), and never puts back `slog.Default()` alone:
  `slog.SetDefault` also redirects the `log` package, which restoring the
  old default does not undo, so every later line in the binary goes to
  the first capturing test's buffer (`TestCapturePutsTheLoggersBack`). A
  new package whose tests capture logs uses `internal/testlog`.
- A test in `internal/ops` that asserts dates against a user's today calls
  `ops.AwayFromMidnight` (or `today()`, `tasks_test.go`), since a run
  across the user's midnight compares dates a day apart. It may move every
  `UTC` user to `Etc/GMT+12`, so a test must not assert afterwards that a
  user's zone is `UTC`.
- Tests in `auth` give every wait the server bounds tightly a minute
  (`generousTime`, `generousConnect`), since under load each can run out
  with nothing wrong: build a test on `testEnv` (a second `Auth` with
  `testEnv.another`), never `New` alone. A test whose lookups must still
  be running at some step holds them until then
  (`slowEnsure.installGate`), never for a time.
- A test of the database waking puts a `testdb.Proxy` in front of its
  database and wakes it at a step it chooses (`Sleep`, `Wake`, `WaitFor`),
  never after a time; it makes the database not answer in time by never
  waking it, with the limit under test set short, and asserts counts
  (`Stats`), never times. `SleepFor` is for measurements by hand only. A
  goroutine count is polled by hand, never with `require.Eventually`,
  whose check runs in a goroutine of its own.
- A test sets `idptest`'s exported fields before anything reaches the
  stub, never after: its handlers read them without its lock. What a test
  changes while the stub may be serving goes through a method
  (`SetAudience`). `HoldToken`'s `lift` returns only once every call it
  held has left its handler (`TestHoldToken`).
- `internal/dbtest`'s `backup_test.go` runs the backup's scripts from
  `k8s/prod/backup-cronjob.yaml` in the binary's own Postgres container,
  reaching the database at `OwnerURLInContainer`, where Postgres asks for
  the password: its image trusts the loopback address, which would let a
  wrong one in. The backup's rules are `k8s/CLAUDE.md`'s.
- `internal/deploytest` is test-only (its one non-test file holds the
  package comment) and may import `internal/config` and nothing else from
  this module.

## Traps

- **Policies must not filter on `deleted_at`.** Postgres checks an updated
  row against the `SELECT` policies too, so a policy that hid deleted rows
  would make the soft-delete `UPDATE` itself fail. Views and queries filter
  deleted rows instead.
- **Functions inside a view run as the caller, not as the view's owner;**
  only table access uses the owner's rights. So a view must not call a
  function that reads a table its caller cannot read, which is why
  `gray.tasks_computed` joins `gray.users` for the time zone.
- **A function that a policy or a view calls must be executable by every
  role that reads through them,** since it runs as the caller. Revoke
  `EXECUTE` from `PUBLIC` on every new function in `gray` and grant it per
  role: default privileges cover only functions the migrating role itself
  creates.
- **A new table in `gray` needs row-level security enabled and forced and at
  least one policy, or the safety check fails.** A table of any kind in `api`
  fails it regardless.
- **A new view in `api` must be owned by `gray_views`.** Owned by the
  migrating role, which bypasses row-level security, it would show every
  user's rows. Make it `security_barrier` too, so a user's filter cannot
  see the rows the view's own conditions leave out. Neither view is
  `security_invoker`, and an `api` view cannot be: Postgres checks an
  invoker view's tables against the current user, and `gray_filter` holds
  nothing in `gray`.
- **Creating or replacing a view owned by `gray_views` needs grants a
  superuser never notices.** The migrating role may `SET ROLE gray_views`
  (`0005_views`, `WITH SET TRUE, INHERIT FALSE`). To create a view: grant
  `gray_views` `CREATE` on the schema, create the view, grant `SELECT` on
  it to the roles that read it, `ALTER VIEW ... OWNER TO gray_views`, then
  revoke the `CREATE`; grant before handing it over, since afterwards the
  migrating role can no longer grant on it. To replace one: grant
  `CREATE`, `SET ROLE gray_views`, `CREATE OR REPLACE VIEW`, `RESET ROLE`,
  revoke the `CREATE`. `CREATE OR REPLACE` keeps the grants but replaces
  the options, so restate `WITH (security_barrier = true)`.
  `TestViewOptions` (`internal/dbtest/view_test.go`) checks the option and
  that `api.tasks` and `gray.tasks_computed` are the only views: add a new
  view to it. `gray_views` also needs `SELECT` on any table a view reads.
- **The time zone rule lives in the `check_iana_timezone` trigger on
  `gray.users`,** which accepts only `UTC` and `Area/Location` names.
  `gray.ensure_user` relies on it, and the table's `CHECK` accepts any
  zone Postgres understands, abbreviations included, so it is not enough
  on its own.
- **The label trigger runs before the policies.** A `task_labels` write
  naming a label the writer cannot see fails with the trigger's 23514,
  not a policy's 42501, so no write as `gray_app` reaches the `task_labels`
  INSERT policy; a test disables the trigger in its own database to reach
  it. In a move's `ON UPDATE CASCADE`, the trigger runs as the table's
  owner, which sees every label.
- **Tests use `db.App`, and `db.Owner` only to seed and assert.** `db.Owner`
  bypasses row-level security, so a test that reads or writes through it
  proves nothing about access. Run a request as a user with `db.AsUser`.
- **A new `SECURITY DEFINER` function must be added to `allowedDefiners` in
  `internal/schemacheck/check.go`** and to the list in "Database", and
  must declare `SET search_path = gray, pg_temp`, or the safety check
  fails. Keep such functions rare: each bypasses row-level security.
- **`gray_app` must be a member of `gray_filter` and of no other role,**
  directly or through another role, so that it can `SET LOCAL ROLE
  gray_filter` to run a filter: any other is one the server could `SET
  ROLE` to, escaping row-level security, and the safety check fails on
  it. `gray_views` and `gray_filter` are members of no role; the migrating
  role's membership of `gray_views` is expected.
- **A query outside `db.WithUser` or `db.WithNobody` is impossible by
  design; do not add a way.** Each is one transaction whose first statement
  sets the current user, resets the role, sets the timeouts and turns JIT
  and sequential scans off. `TestPoolExposesNoWayToQuery` and
  `TestNoOtherPackageReachesTheDatabase` fail if a way appears.
- **`42501` has two meanings.** A policy's `WITH CHECK` refusal is the
  caller's row not being found (404); a missing privilege or a function's
  own refusal is the server's bug (500). `db.AsViolation` tells them apart
  by the error's routine. A filter's `42501` is always the server's.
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
  `cost.go`. Teach the fuzzer's rough work about it too (see "Tests").
- **JIT is off in every transaction, and again in every filter.** Postgres
  compiles a plan before it reads the first row and checks the statement
  timeout only once the compiler returns, so a filter could compile for
  longer than its timeout. `firstStatement` turns JIT off, and the filter
  again, first in its savepoint, so that a transaction that turned it back
  on still compiles no filter (`TestFirstStatement`,
  `TestFilterSequence`). Remove neither.
- **Every transaction runs with sequential scans off, and the filter turns
  them off again in its savepoint.** Otherwise Postgres, with statistics,
  can scan every user's tasks for a table with few distinct projects. It
  only steers: a statement no index can serve still scans, silently, and
  only the plan tests catch it, for the statements they run (see "Tests").
- **The fence in `api.tasks` keeps a filter's expressions off other users'
  rows.** `api.tasks` reads `gray.tasks_computed` through a sub-query
  aliased `fence` ending in `OFFSET 0`, which Postgres never pushes a
  condition into, so a filter runs only on rows the policies passed. Never
  remove the `OFFSET 0`, and keep the sub-query's columns named, so that a
  column added to `gray.tasks_computed` cannot reach `api.tasks` by
  accident. This is long-standing Postgres behaviour, not a documented
  guarantee (`TestAPITasksIsFenced`).
- **A policy tests membership as `X = ANY ((SELECT
  gray.member_project_ids())::uuid[])`.** The scalar sub-select makes
  Postgres call the function once a statement, as an InitPlan, where a
  bare call runs once a row; without the cast, `= ANY ((SELECT ...))` is a
  sub-query comparison and fails with "operator does not exist: uuid =
  uuid[]" (`TestPoliciesTestMembershipByArray`).
- **A migration that changes a policy, or locks two or more existing
  tables of `gray`, locks them all first, all at once or none, and never
  queues.** As 0011's step 0 does: `SET LOCAL lock_timeout` and `SET LOCAL
  statement_timeout`, then a `DO` block that asks for every such table in
  one `LOCK TABLE ... IN ACCESS EXCLUSIVE MODE NOWAIT` and, while a request
  holds one, again every 50 ms, giving up after 30 seconds with 55P03. A
  plain `LOCK`, or locks taken one `ALTER POLICY` at a time, queue: they
  can deadlock with a request that holds one table and waits for another,
  and every new request queues behind them. A migration that fails on a
  lock is undone and retried ("Database").
  `TestMigrationsLockTheirTablesFirst` (`internal/migrate/locks_test.go`)
  holds every migration from 0011 on to this rule and says what is
  missing. Migrations 0003, 0006 and 0008 predate it: never copy them. A
  migration that only replaces a view, as 0013 does, needs no loop: it
  queues under `SET LOCAL lock_timeout = '5s'`, with the statement timeout
  above it so that the wait ends in 55P03.
- **A task's labels are looked up one link at a time, never by a join.**
  Each live link's label is found in a `LATERAL` sub-query ending in
  `OFFSET 0`, which Postgres cannot flatten (`gray.tasks_computed`,
  `removeTaskLabelsSQL`); as a join, Postgres can merge-join along
  `labels_pkey` through every user's labels, in some databases only. Never
  join one table of `gray` to another where a walk of a whole index could
  serve the join; look the row up by its own key or the caller's.
- **Find `task_labels` rows by task.** Every index on `task_labels` but
  the primary key leads with `task_id`, so a statement that names links by
  `label_id` or `project_id` alone reads every user's entries. Deleting a
  label names its links by `task_id = ANY` of its project's tasks
  (`unlinkLabelSQL`). Do not add an index led by `label_id`: Postgres
  ties it with a skip scan, and with `project_id` in it the label
  sub-selects skip scan it.
- **Never wait for the filter limiter, or a request slot, while holding a
  database connection.** A task list takes its turn between two
  transactions, and a request takes its slot before its handler runs; a
  turn taken inside a transaction lets one user's burst of lists hold the
  pool and stall every other request.
- **Never relay Postgres error text to a caller.** It can quote any amount
  of the data a statement read: a filter's cast of a description prints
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
  `wire` type before a client may send it. Unknown and repeated query
  parameters are refused the same way.

## The schema safety check

`internal/schemacheck` inspects a database and returns every problem it
finds, each prefixed with its rule: `role:` (the connected role's
attributes, ownership and memberships, and `gray_views`' and
`gray_filter`'s), `rls:`, `view:`, `definer:` (`allowedDefiners`),
`execute:`, `collation:` and `migration:`. `gray-server serve` runs it at
start-up as `gray_app` and refuses to start on failure, and
`TestCheckPassesOnMigratedDatabase` runs it on the migrated schema, so the
traps above that name the check fail the tests too. `view:` and
`definer:` skip objects that belong to an extension, but never in `gray`
or `api`, so that an object there cannot be hidden by adding it to one.

The `collation:` rule allows only the builtin provider, ICU, or libc's
`C`, `POSIX` or `C.UTF-8`, deterministic, for the database and every
column in `gray` and `api`: under glibc's other locales `strcoll` is
quadratic on a letter followed by characters it ignores (one comparison
of a 20,000-character description takes 40 s, uninterruptibly), and the
filter's cost model prices equality of text as a byte comparison.
