# Gray Tasks: Go Server — Design

**Date:** 2026-11-30
**Status:** approved by the owner on 2026-11-30. Calls marked *(my call)*
were made while writing; the owner reviewed the list of them and accepted
them.

## 1. What and why

This is **project 2 of 5** for Gray Tasks: the Go server. It is the only
program that talks to the database. The CLI (project 3) and the React web app
(project 4) are thin clients of its JSON API. It builds on the schema, roles
and migration runner of project 1
(`docs/superpowers/specs/2026-11-30-schema-design.md`, "the schema spec").

The owner wants the whole product built quickly and tested heavily, and
wants nothing built now that makes the deferred features hard later.

## 2. Goals, non-goals, anti-goals

**Goals**

- Sign-in through the owner's identity service: a cookie session for the
  browser and bearer tokens for the CLI.
- Operations for tasks (add, list, view, edit, complete, reopen, skip, delete,
  move between projects), projects, labels, comments, saved filters and user
  settings.
- Repeat and overdue behaviour: computing the next occurrence on completion,
  and rolling `bump_next` tasks forward.
- Running a user-written SQL `WHERE` clause safely.
- Refusing to start against an unsafe or mismatched schema.

**Non-goals (first iteration; agreed with the owner)**

- Natural-language dates and repeats. (Later: a CLI setting with a flag to
  turn it on or off, and a per-user web setting, default on.)
- Sharing: inviting people into a project.
- Importing from Todoist.
- An MCP server.
- Reminders and notifications.
- A background job for rolling tasks forward.
- Admin features and impersonation.

**Anti-goals**

- Any path by which a filter runs as anything but a single allowlisted
  expression, or reads another user's rows.
- The server holding the database owner's credential.
- Anything that makes a non-goal above hard to add (section 12).
- Authorization logic in Go that duplicates or contradicts the database's
  row-level security.

## 3. Constraints

- Go, in the existing module `github.com/eswan18/gray/api`.
- Connects to Postgres as `gray_app` only, possibly through Neon's pooler
  (PgBouncer, transaction mode). Therefore: every query is sent in one round
  trip with no prepared statements (pgx `QueryExecModeExec`), and all
  per-request state is transaction-local.
- Identity's rules (verified in its code and docs): access tokens are ES256
  JWTs with `typ: at+jwt`, valid 1 hour, with claims `sub` (user UUID),
  `aud` (one-element array), `client_id`, `scope`, `username`, `email`.
  Refresh tokens last 30 days and are **single-use**: reusing a spent one
  revokes the whole sign-in. The audience is chosen with the `resource`
  parameter (RFC 8707). A public client with a loopback redirect always sees
  a consent screen once.
- The owner cares about compile, test, CI and image-build speed.

## 4. Approaches considered

**Parsing filters.** Chosen: Postgres's own parser, with the SQL that runs
rebuilt from the validated parse tree. Two ways to embed it:
(a) compiled to WebAssembly and run inside Go, which keeps the build pure Go
with no C toolchain; (b) through cgo, which is well-trodden but compiles a
large C library on every cold build. **Decision rule agreed with the owner:**
the build starts with a spike that measures, for (a), cold build time,
start-up cost per test binary, and time per parse. Use (a) if start-up is
under about one second (with an on-disk compilation cache and lazy loading
allowed as mitigations); otherwise use (b) with a well-cached build.
Rejected: a hand-written expression parser (a custom language whose grammar
would drift from Postgres's).

**Spike result.** Measured on an Apple M4 (10 cores) with Go 1.26.0, for
(a) `github.com/wasilibs/go-pgquery` (libpg_query compiled to WebAssembly,
run by wazero) and (b) `github.com/pganalyze/pg_query_go/v6` v6.2.5 (cgo):

- *Cold build*, with an empty build cache: a package that imports the
  library took 3.3 s for (a), built with `CGO_ENABLED=0`, and 5.1 s for
  (b), against 1.5 s for one that imports only `fmt`. The whole `api`
  module goes from 6.2 s to 8.8 s with (b); (a) added 0.6 s. With cgo
  enabled, (a) compiles libpg_query's C code as well, because it takes its
  tree types from pg_query_go.
- *Start-up per test binary*, for a test that parses one expression:
  0.45 s for (a), which compiles its WebAssembly module on first use
  (0.19 s with wazero's compilation cache warm); 0.004 s for (b).
- *Time per parse* of a 200-byte expression, over 1,000 parses: 109 µs for
  (a), 38 µs for (b).
- *Peak memory* of that test binary: about 300 MB for (a), while it
  compiles the module; 14 MB for (b).

Both embed the Postgres 17.7 grammar, while production runs Postgres 18.
Every construct section 9.2 allows parses and rebuilds exactly under it, so
the difference affects none of them. **Chosen: (b).** The rule above would
pick (a), whose start-up is under one second, but it assumed that (b)'s
cold build costs minutes, not seconds. (b) is better on start-up, which
every test run pays, on memory, on its deparser (the one in (a) cannot
rebuild `(ARRAY[...])[n]`) and on tagged releases, and on Linux `go test
-race` needs cgo anyway. The server checks that rebuilt SQL parses back to
the same tree. (b)'s deparser prints `'t'::boolean` as `true`, so the
server refuses that one spelling.

libpg_query's C code has no stack guard that works here. Building the parse
tree and deparsing it both recurse as deep as the expression nests, and a
stack overflow in C kills the process; Go's `recover` cannot catch it. On
musl, which gives each thread 128 KB of stack by default, the deparser
crashed on a tree 66 deep, from a 65-byte expression. Three guards follow
from that:

- The server refuses an expression longer than 2,000 bytes before parsing
  it.
- It refuses a tree deeper than 200 before deparsing it.
- A C constructor, which runs before the Go runtime starts its threads,
  raises their default stack: to 16 MB on glibc, and to 8 MB, musl's
  ceiling, on musl.

With 8 MB on musl, the smallest input that crashed the parser was 43,687
bytes, about twenty times the size limit. The deparser crashed earliest on
nested `JSON_OBJECT`, at depth 3,437 on musl and about 2,950 on macOS,
roughly fifteen to seventeen times the depth limit. At start-up the server
calls `pgparse.CheckStack`, which refuses a thread stack under 8 MB, and the
parser's tests also run on Alpine in CI.

The consequences:

- Building the server needs a C compiler. CI's Ubuntu runner and the
  Debian-based `golang` image have one; the Alpine image does not.
- The server binary links libc, so its runtime image cannot be a
  from-scratch static image unless the server is linked statically.
- Cross-compiling the server needs a cross C toolchain.
- The CLI does not import the parser, and stays pure Go.

**Rolling `bump_next` tasks forward.** Chosen: the server does it when it
loads a user's tasks, inside that user's own request, as a separate
operation a job can call later. Rejected for now: a background job, which
must act across users and so needs a privileged path around RLS.

**API style.** Chosen *(my call)*: JSON over HTTP under `/api/v1`, with the
package layering of the owner's Haruspex server. Rejected: gRPC or
OpenAPI-first generation, which add tooling for no gain here.

**Sessions.** Chosen *(my call)*: as Haruspex. The browser's cookies hold
identity's tokens; there is no server-side session store. Rejected:
server-issued API keys for the CLI (a second credential system to secure).

## 5. Architecture

### 5.1 Packages

Under `api/`, mirroring Haruspex. Existing packages are marked.

| Package | Job |
|---|---|
| `cmd/gray-server` | `main`. Subcommands `serve` (new) and `migrate` (exists). Wires every package |
| `cmd/gentypes` | Writes the web app's TypeScript types from the Go wire types |
| `internal/config` | Every environment variable, read and validated once; all problems reported together |
| `internal/db` | The pool, `WithUser`, `WithNobody`, and classification of database errors |
| `internal/migrate`, `internal/schemacheck`, `internal/testdb` | Exist |
| `internal/auth` | Sessions, token validation, refresh, the OAuth routes, the bearer gate |
| `internal/httpx` | JSON in and out, the error envelope, the cross-site check, request id, logging, panic recovery |
| `internal/rules` | Pure functions, no I/O: repeat-rule validation and next-occurrence math, resolving a new task's modes, request validation |
| `internal/filter` | Pure, no I/O: parse a `WHERE` clause, check it against the allowlist, rebuild SQL |
| `internal/store` | SQL, one file per table or view; plain pgx, parameterised; sort keys from an allowlist |
| `internal/ops` | One method per operation. Everything else is a thin caller of it |
| `internal/api` | HTTP handlers: decode, call one `ops` method, encode |
| `wire` | **Not** under `internal/`: the request and response types, so the CLI can import them |

Import rules: `rules` and `filter` import nothing else from this module;
`store` imports `db` only; `ops` may import `rules`, `filter`, `store`, `db`,
`wire`; `api` imports `ops`, `httpx`, `wire`; nothing imports `api`. Errors
are wrapped with context and never discarded; no panics outside `main`;
`context.Context` comes first in anything that does I/O; logging is
`log/slog` and never logs tokens, cookies, secrets or filter results.

### 5.2 Database access

- `db.WithUser(ctx, userID, fn)` opens a transaction whose first statement
  is `SELECT set_config('app.current_user_id', $1, true)`, runs `fn`, then
  commits, or rolls back on error or panic. `db.WithNobody` is the same with
  no user. There is no way to run a query outside one of them.
- All authorization is the database's. Go never checks "may this user see
  this row"; a row RLS hides is simply not found. Known consequences to
  handle, not fight: a hidden row makes an `UPDATE` affect zero rows (answer
  404); a `WITH CHECK` failure raises SQLSTATE 42501 with the message "new
  row violates row-level security policy" (answer 404).
- SQLSTATE 42501 has a second meaning: a missing table or column privilege,
  or a function's own refusal. That is a server bug, not a user error; it
  answers 500 and is logged. The two are told apart by the message prefix,
  the one place message text is consulted, because Postgres gives them the
  same code.
- Reads of tasks go through `gray.tasks_computed`, never the base table, so
  expiry, bumping and readiness are never reimplemented in Go.
- Database errors are classified by SQLSTATE (unique, foreign key, check,
  RLS refusal, trigger exception) and constraint name, and by message text
  only in the one case below.

### 5.3 Start-up

`serve` reads config, connects, runs `schemacheck.Check` with
`migrate.LatestVersion()`, and exits non-zero listing every problem if it
fails. It never applies migrations. It calls `pgparse.CheckStack` and
exits if the C thread stack is too small for the parser, then listens.

## 6. Sign-in

### 6.1 Users

A request is mapped to a Gray user by the access token's `sub`, through
`gray.ensure_user(sub, display_name, timezone)`, which creates the user and
their personal project on first sight. This applies to **both** the browser
and bearer paths *(my call; Haruspex refuses a bearer user it has not seen,
but Gray's first use is the CLI)*.

- `display_name` is the token's `username` claim.
- `timezone` for a new user comes from the client: the browser sign-in
  carries it through the login redirect (`/oauth/login?tz=`), and bearer
  clients send a `Gray-Timezone` header. It is used only at creation;
  afterwards the user changes it through settings.
- The database's rule decides what a valid timezone is, not Go's (Go
  accepts names such as `EST5EDT` that the database refuses). If
  `ensure_user` refuses the timezone (SQLSTATE 22023), the server retries
  once with `UTC`. `ensure_user` is also changed to look the user up before
  attempting an insert (section 10), so a returning user is never affected
  by what their client sends and an ordinary request performs no write.
- **Who may use Gray** (the owner's decision): an allowlist in
  configuration, `ALLOWED_USER_IDS`, holding identity user ids (the token's
  `sub` claim, a UUID). When it is non-empty, a request is accepted only if
  its `sub` is on the list. It is checked on **every** request, browser and
  bearer, before `ensure_user`, so nobody off the list gets an account and
  removing an id locks that user out at their next request *(my call)*. A
  refused caller gets 403 with the message "This account has not been
  invited to Gray yet"; the browser callback sets no cookies and redirects
  to `/?error=not_invited`. An empty list means anyone with an identity
  account may sign in. To begin with the list holds only the owner's id.
- The id is used, not the username or email *(my call)*: it never changes
  and cannot be claimed by someone else, and it is not private, so the list
  can live in an ordinary Kubernetes ConfigMap in this public repository
  with no secret.
- Environments: production and staging use different identity issuers, so a
  staging or preview token is not valid in production. The deploy project
  must confirm this before production is exposed.
- No email is stored.
- If the database cannot say whose request this is, the request fails with
  500. It is never treated as signed out.

### 6.2 Browser

Copied from Haruspex, minus impersonation:

- `GET /oauth/login?returnUrl=&tz=` sets state, PKCE verifier and return-path
  cookies (600 s) and redirects to identity with `scope=openid profile
  email` and S256 PKCE. `GET /oauth/callback` exchanges the code as a
  confidential client, validates the access token, ensures the user, sets the
  cookies and redirects to the return path. Return paths are validated as
  same-origin relative paths.
- Cookies: `token` (the access token; Max-Age its `expires_in`),
  `refresh_token` (30 days), `refresh_backoff` (30 s after a failed
  refresh). All `Path=/`, `HttpOnly`, `SameSite=Lax`, no `Domain`, `Secure`
  in production.
- Every request validates the token: ES256 only; keys from identity's JWKS
  (cached 10 min, 30 s cooldown on unknown key ids, 5 s fetch timeout, stale
  keys never used); `iss` equals `IDP_PUBLIC_URL`; `exp` required with no
  skew; `sub` required; `aud` contains `IDP_AUDIENCE` (`ethanswan:gray`) and
  does **not** contain the bearer audience.
- Refresh when the token is within 60 s of expiry or unreadable and a
  refresh cookie is present with no backoff cookie. Concurrent refreshes in
  one process are collapsed (identity's refresh tokens are single-use), and
  a success is shared for 10 s. Both are keyed on a hash of the **refresh
  token**, never on the access token alone: the access-token cookie has
  usually expired by the time a refresh is needed, and an empty key would
  hand one user's new tokens to another. Only a definite OAuth refusal
  clears the session; any other failure sets the backoff and keeps the
  current token.
- **Known limitation** *(my call, the same one Haruspex lives with)*: the
  collapse is per process. Two server processes serving the same browser at
  the same moment can both spend one refresh token, which signs the user
  out. Run one replica until a mechanism shared across processes exists.
- The server never redirects to login; it answers 401 and the web app
  redirects.
- `POST /api/v1/logout` expires `token` **and** `refresh_token` *(my call;
  Haruspex leaves the refresh token, which it records as a known gap)*.

### 6.3 Bearer (the CLI)

- Any `Authorization` header makes the request a bearer request, and cookies
  are then ignored entirely. These two facts must remain one test, because
  the cross-site check exempts bearer requests.
- The token must be ES256 with header `typ: at+jwt`; `exp`, `iat`, `sub`,
  `client_id` present; `iss` equal to `IDP_PUBLIC_URL`; `aud` containing
  `API_RESOURCE_URL` exactly.
- Scopes: `GET`/`HEAD` need `gray:read`; everything else needs `gray:write`.
- Refusals: 401 for a missing or malformed token; 403 for missing scopes;
  503 with `Retry-After: 30` when identity's keys are unreachable; 503 when
  `API_RESOURCE_URL` is not configured.
- What the CLI must do (for project 3, recorded here because it fixes the
  server's contract): a public client registered with redirect
  `http://127.0.0.1/callback`, PKCE, `resource=<API_RESOURCE_URL>`, scopes
  `gray:read gray:write`. It must never use a refresh token twice.

### 6.4 Cross-site check

As Haruspex: `GET` and `HEAD` pass. Every other method must send
`Content-Type: application/json`. Unless the request has an `Authorization`
header, it must also carry `Sec-Fetch-Site` and/or `Origin`, and each one
present must say same-origin against `APP_BASE_URL`. Failures get 403 before
authentication runs.

## 7. The API

### 7.1 Conventions

Haruspex's, with the differences noted.

- Errors: `{"error":{"code","message","fields"?}}` with codes
  `VALIDATION_ERROR` (400), `UNAUTHORIZED` (401 with no caller, 403 with
  one), `NOT_FOUND` (404), `DATABASE_ERROR` (500), `UNKNOWN_ERROR` (500).
  `fields` maps a field name to a list of messages.
- Success is 200 with the bare value, or 204. Every `/api/v1` response has
  `Cache-Control: no-store`. Names are snake_case. Responses include every
  member, `null` for no value; arrays are never null. Unknown request
  members are ignored; duplicate or case-variant member names are refused.
  Bodies are capped at 1 MiB.
- **Different from Haruspex:** ids are UUID strings. Dates are `YYYY-MM-DD`
  and times of day are `HH:MM`, both without a zone (they are read in the
  user's timezone). Timestamps are RFC 3339, UTC with `Z` in responses.
- A row the caller cannot see is 404, never 403, so the API does not reveal
  that it exists.
- Lists take `limit` (default 200, maximum 1000) and `offset` *(my call)*,
  and `sort`/`order` with keys from an allowlist.

### 7.2 Endpoints

All under `/api/v1` unless shown.

| Area | Endpoints |
|---|---|
| Health | `GET /api/health` (no auth; checks the database answers) |
| Session | `GET /me`, `PATCH /me` (display name, timezone, the two new-task defaults), `POST /logout`, `GET /config` (environment name) |
| Projects | `GET /projects`, `POST /projects`, `GET`/`PATCH`/`DELETE /projects/{id}` |
| Labels | `GET`/`POST /projects/{id}/labels`, `PATCH`/`DELETE /labels/{id}` |
| Tasks | `GET /tasks`, `POST /tasks`, `GET`/`PATCH`/`DELETE /tasks/{id}` |
| Task actions | `POST /tasks/{id}/complete`, `/reopen`, `/skip`, `/move`; `PUT /tasks/{id}/labels` |
| Comments | `GET`/`POST /tasks/{id}/comments`, `PATCH`/`DELETE /comments/{id}` |
| History | `GET /tasks/{id}/events` |
| Filters | `GET`/`POST /filters`, `GET`/`PATCH`/`DELETE /filters/{id}`, `POST /filters/validate` |

Every `DELETE` is a soft delete. A user's personal project cannot be
deleted (400).

### 7.3 Tasks

- **A task on the wire** carries every column of `gray.tasks_computed`
  except `today`: the stored fields, plus `project_name`, `labels` (names),
  `label_ids`, `display_due_date`, `is_overdue`, `is_ready`, `is_recurring`,
  `is_expired`.
- **Listing.** `GET /tasks` takes `where` (a filter expression), or
  `filter_id` (a saved filter), plus optional `project_id`. With neither,
  the filter is the built-in default `is_ready AND completed_at IS NULL`.
  Default order: displayed due date (nulls last), priority, creation time.
  Before listing, the server rolls the user's `bump_next` tasks forward
  (section 8.4).
- **Creating.** Required: `title`. `project_id` defaults to the user's
  personal project. `overdue_mode` and `repeat_mode` default from the user's
  new-task settings; if the default overdue mode is `bump_next` and the task
  does not repeat, `stay` is used (an open item from the schema spec). A
  repeating task requires a due date. `completed_at` may be supplied, not in
  the future, so a later import can create finished tasks.
- **Editing.** `PATCH` changes any subset of the editable fields. Adding or
  removing the repeat rule must leave the row satisfying the schema's
  constraints; the server reports which field is wrong, not a raw
  constraint name.
- **Labels.** `PUT /tasks/{id}/labels` with `label_ids` sets the task's
  labels exactly; labels must belong to the task's project.
- **Moving.** `POST /tasks/{id}/move` with `project_id` removes the task's
  labels (labels belong to a project), then moves the task with its comments
  and history, and returns the names of the labels removed. This needs the
  schema change in section 10.

## 8. Repeats and overdue behaviour

All date arithmetic is pure code in `internal/rules`, given the rule, the
current due date and today. "Today" is always read from the database in the
user's timezone, the same expression the views use, so Go and SQL can never
disagree about the date.

### 8.1 Rules

- Stored as an iCalendar `RRULE` value without `DTSTART`; the task's due
  date is the anchor. Parsed with an existing Go library, not our own.
- Accepted *(my call)*: `FREQ` of `DAILY`, `WEEKLY`, `MONTHLY` or `YEARLY`
  with `INTERVAL`, `BYDAY`, `BYMONTHDAY`, `BYMONTH`, `BYSETPOS` and `UNTIL`.
  Rejected with a validation error: sub-daily frequencies, and `COUNT`
  (because the anchor moves on every completion, a count would restart; an
  end date does the same job).
- Found while building: `WKST` (the week's first day) is also accepted and
  honoured. A leading `RRULE:` is refused with a message saying to leave it
  off. `UNTIL` must fall between 1900 and 2200, `INTERVAL` is at most 1,000,
  a rule is at most 500 bytes, and a list may not repeat a value.
- Three rule shapes are refused because the recurrence library computes
  them differently from the iCalendar standard, and a wrong date is worse
  than a refusal: `BYSETPOS` in a rule that is not monthly or yearly; a
  monthly or yearly `BYDAY` that mixes plain and numbered weekdays ("every
  Sunday and the last Friday" must be two tasks); and a numbered weekday
  beyond the fifth. A test pins each of the library's deviations, so an
  upgrade that fixes one is noticed and the refusal can be lifted. The
  common rules are unaffected and tested: every weekday, the last Friday of
  the month in either spelling, the first and third Monday, the last day of
  the month, every two weeks.

### 8.2 Completing

- **One-off:** set `completed_at`; log a `completed` event whose occurrence
  date is the due date.
- **Repeating:** log a `completed` event for the current due date, then set
  the due date by the task's repeat mode:
  - `schedule`: the next occurrence strictly after the current due date.
  - `after_today`: the first occurrence on that same schedule strictly after
    the **later of today and the current due date**, so a task completed
    early still advances.
  - `from_completion`: for a plain interval rule (no `BY*` part), the first
    occurrence strictly after today of the rule anchored at today: for
    "every 14 days", today plus 14, even if that is earlier than the old due
    date. A rule pinned to calendar days (any `BY*` part) behaves as
    `after_today`, because re-anchoring it changes nothing.
  If the rule has no further occurrence (`UNTIL` passed), set `completed_at`
  instead.
- **Dates that do not exist** (the owner's decision): follow the iCalendar
  standard. A monthly rule anchored on the 31st skips months without one
  (31 January goes to 31 March); a yearly rule on 29 February recurs every
  four years. Users who want the month's end use the standard
  `BYMONTHDAY=-1` ("the last day of every month"), which must be accepted
  and tested, along with other negative `BYMONTHDAY` and `BYSETPOS` values.
  No rule is rewritten on save.
- The due time and the ready lead are unchanged; the ready point moves with
  the due date.

### 8.3 Skipping and reopening

- `skip` (repeating tasks only) logs a `skipped` event and advances as
  `schedule` does. If there is no later occurrence it is refused with a
  validation error; the user completes or deletes the task instead.
- `reopen` *(my calls)*:
  - A task with `completed_at` set (a one-off, or a repeating task whose
    rule ended): clear `completed_at`.
  - An active repeating task: allowed only when the task's most recent
    event is a `completed` event. The due date returns to that event's
    occurrence date. If the most recent event is anything else (a skip, a
    roll-forward, or an earlier reopen), it is refused with "nothing to
    undo", so a reopen undoes exactly one completion and never steps
    further back.
  - Both log a `reopened` event (a new kind; section 10) whose occurrence
    date is the restored due date. Events are never edited or removed.

### 8.4 Rolling forward

`ops.RollOverdue(user)` finds the user's incomplete `bump_next` tasks whose
due date is before today, sets each due date to the first occurrence on its
schedule that is **today or later**, and logs one `skipped` event per task
(not one per missed occurrence). If the rule has no such occurrence, the
task is left as it is. It locks the rows it changes and is safe to run
concurrently and repeatedly. The list and single-task read operations call
it first. Nothing else about it is specific to a request, so a job can call
it later.

## 9. Filters

### 9.1 What a filter is

One SQL boolean expression over the columns of `api.tasks`. The same
mechanism serves the default list, ad-hoc `where` parameters and saved
filters.

### 9.2 Validation (`internal/filter`)

Input is at most 2,000 bytes. It is parsed as the `WHERE` clause of a
`SELECT`; the result must be exactly one statement of exactly that shape.
The expression's parse tree is then walked, and **anything not on the
allowlist is rejected** (no blocklist):

- **Columns:** unqualified names that are columns of `api.tasks`.
- **Constants, boolean logic, `IS [NOT] NULL`, `IS [NOT] TRUE/FALSE`,
  `CASE`, `COALESCE`, `NULLIF`, `GREATEST`, `LEAST`, `IN (list)`,
  `BETWEEN`, `IS DISTINCT FROM`, array literals, array subscripts,
  `= ANY(array)` and `= ALL(array)`.**
- **Operators:** comparison, arithmetic, `||`, `LIKE`/`ILIKE` and their
  negations, the regular-expression match operators, and the array
  operators `@>`, `<@`, `&&`.
- **Casts** to: `date`, `time`, `timestamp`, `timestamptz`, `interval`,
  `text`, `integer`, `bigint`, `numeric`, `boolean`, `text[]`.
- **Date keywords:** `CURRENT_DATE`, `CURRENT_TIME`, `CURRENT_TIMESTAMP`,
  `LOCALTIME`, `LOCALTIMESTAMP`.
- **Functions**, unqualified, with no `OVER`, `FILTER`, `DISTINCT` or
  `ORDER BY`: `now`, `date_trunc`, `date_part`, `extract`, `age`,
  `make_date`, `make_interval`, `to_char`, `lower`, `upper`, `length`,
  `char_length`, `trim`, `btrim`, `ltrim`, `rtrim`, `substring`, `substr`,
  `left`, `right`, `position`, `strpos`, `concat`, `starts_with`,
  `abs`, `round`, `ceil`, `floor`, `array_length`, `cardinality`,
  `array_position`.

Never allowed, and each gets a test: subqueries and any reference to a
relation (the expression may name columns of `api.tasks` and nothing else),
parameters (`$1`), set-returning functions, schema-qualified names,
`set_config`, `current_setting`, `pg_sleep`, the advisory-lock functions
(a session-level lock would outlive the request on a pooled connection and
could block migrations), `pg_notify`, the large-object functions, anything
reading files or other databases,
and string builders that can allocate without bound (`repeat`, `lpad`,
`rpad`, and `replace`, which multiplies length when nested and can reach
Postgres's allocation limit before the timeout fires). Any function added
later must be checked for the same property. The tree is also limited in depth and node count *(my call: 50 and
500)*.

The SQL that runs is **rebuilt from the validated tree**, never the user's
text.

### 9.3 Execution

Inside the request's `WithUser` transaction:

1. `SET LOCAL statement_timeout` to 2 seconds *(my call)*; set the
   transaction's `TimeZone` to the user's timezone, so `CURRENT_DATE` and
   `now()::date` mean the user's day; and `SET LOCAL search_path =
   pg_catalog, pg_temp`. The allowlist checks names, but Postgres resolves
   functions, operators and types through the search path, so the path must
   contain nothing but the system catalog while the expression runs.
2. `SET LOCAL ROLE gray_filter`.
3. `SELECT id FROM api.tasks WHERE (<rebuilt expression>)`, with the view
   schema-qualified and **no limit**, refusing with a validation error if
   more than 50,000 ids come back *(my call)*.
4. `RESET ROLE`, restore the settings, and as `gray_app` select the full
   tasks from `gray.tasks_computed` for those ids, applying the optional
   `project_id`, then the sort, then `limit` and `offset`.

Project scoping, sorting and paging happen in step 4 because `api.tasks`
deliberately has no project id, and limiting before them would drop tasks.
The Go context carries its own deadline as well.

### 9.4 Errors

A parse failure reports the position. A disallowed construct names it
("function `pg_sleep` is not allowed"). Postgres errors during execution are
translated by SQLSTATE: undefined column, undefined function or operator,
and data errors (bad date, division by zero, bad regular expression) return
`VALIDATION_ERROR` with Postgres's own message, which is safe for those
classes; a timeout returns "this filter took too long"; anything else
returns a generic message and is logged.

### 9.5 Saved filters

A saved filter is a name and the user's original expression text, owned by
one user. It is validated when saved and **again on every run**, because the
allowlist may change. `POST /filters/validate` checks an expression without
saving it.

## 10. Schema changes in this project

Each is a new migration with the same standing rules as project 1 (RLS
enabled and forced, policies, column-level grants, isolation tests, the
safety check still passing).

1. **`gray.filters`:** `user_id`, `name`, `where_clause`, `position`; unique
   live name per user; visible and writable only by its owner.
2. **`task_events.kind`** gains `reopened`.
3. **Moving labelled tasks** (an open item from the schema spec): replace
   the composite foreign key from `task_labels` to `labels` with a plain key
   on `label_id` plus a trigger that requires a **live** `task_labels` row's
   label to be in the row's project. Soft-deleted rows no longer pin a task
   to its old project; a live label still blocks a move, which is why the
   move operation removes labels first.
4. **Who-did-it columns** (raised in project 1's review): the insert
   policies on `tasks`, `comments`, `task_events` and the functions that
   create projects require `created_by`, `author_id` and `actor_id` to be
   the current user, so the server cannot attribute a row to someone else.
   Project 1's insert policies check membership only, so this is needed.
5. **`gray.ensure_user`** looks the user up by `idp_user_id` first and
   inserts only on a miss (keeping `ON CONFLICT` for the race), so the
   timezone trigger no longer fires for returning users.
6. **`gray.tasks_computed`** gains `label_ids uuid[]`, in the same order as
   `labels`. `api.tasks` does not.
7. **Hardening** *(my call)*: revoke the default `TEMPORARY` privilege on
   the database from `PUBLIC`, so no weak role can create temporary objects
   that shadow names.
8. **Bounds** (from project 1's review): `tasks.ready_lead_days` between 0
   and 3,660, and `due_date` and `ready_date` between 1900-01-01 and
   2200-12-31. Without them one task with an absurd lead or date makes the
   views' date arithmetic raise "date out of range" for every read.
9. **Column-level `INSERT` grants** (from project 1's final review): revoke
    table-wide `INSERT` from `gray_app` and grant it per column, excluding
    `id`, `created_at`, `updated_at` and `deleted_at` on every table, so a
    server bug cannot choose a row's id or backdate it. This goes with item
    4.
10. **`task_labels` unique index** (same review): the live unique index
    becomes `(project_id, task_id, label_id)`, so an insert cannot reveal
    whether another user's task carries a label.
11. **`due_time` needs `due_date`** (same review): `CHECK (due_time IS NULL
    OR due_date IS NOT NULL)` on `gray.tasks`.
12. **Tidy** (from project 1's review): revoke `EXECUTE` on
   `gray.current_user_id` and `gray.is_project_member` from `gray_views`,
   which never calls them (functions in views and policies run as the
   caller).

## 11. Configuration

| Variable | Notes |
|---|---|
| `DATABASE_URL` | Required. The `gray_app` connection; never the owner's |
| `IDP_BASE_URL` | Required. Identity for server-to-server calls |
| `IDP_PUBLIC_URL` | Required. Identity as browsers see it; the expected issuer |
| `IDP_AUDIENCE` | Required. `ethanswan:gray` |
| `IDP_CLIENT_ID`, `IDP_CLIENT_SECRET` | Browser sign-in fails without them; the server still starts |
| `APP_BASE_URL` | This app's public origin: OAuth redirect, cross-site check |
| `API_RESOURCE_URL` | The audience of bearer tokens; without it bearer requests answer 503 |
| `ALLOWED_USER_IDS` | Comma-separated identity user ids (`sub`). Empty means open sign-in. A malformed id stops the server at start |
| `ENV`, `LOG_LEVEL`, `PORT`, `HOST`, `WEB_DIST` | Defaults `local`, `info`, `3000`, every interface, `./web/dist` |
| `SENTRY_DSN` | Optional; empty turns Sentry off |

A missing required variable stops the server at start with every problem
listed at once. There is no `.env` loading.

## 12. Keeping the deferred features easy

| Deferred | What keeps it easy |
|---|---|
| MCP server | Every operation is one `ops` method; MCP would be a second thin caller. The bearer gate already exists |
| Natural-language entry | The API takes a structured due date and rule; a parser is a layer in front, shared by CLI and web |
| Sharing | RLS is membership-based already; adding members is new operations and one policy change for seeing co-members |
| Todoist import | Ordinary create operations; `completed_at` can be supplied |
| Notifications | The append-only event log |
| Background roller | `RollOverdue` is already a standalone operation |

## 13. Tests

Real Postgres through `testdb`, as `gray_app`; no mocks of the database.

- **`rules`:** table tests of next-occurrence for every repeat mode,
  including month ends, leap days, `UNTIL`, and each rejected rule form.
- **`filter`:** table tests of accepted and rejected expressions (every
  never-allowed item in 9.2), and a fuzz test whose property is: any input
  is either rejected, or rebuilds to SQL that re-parses to an allowed tree.
- **Filter end to end:** an attack corpus run against the database as a
  real user with a second user's data present. Every entry must be rejected
  or return only the caller's own task ids, and none may change
  `app.current_user_id` or the role for the rest of the transaction.
- **`ops`:** every operation against the database, including the
  constraint-driven validation messages, the `bump_next` default
  substitution, moving a task with labels, and `RollOverdue` run twice and
  concurrently.
- **`auth`:** against an in-process stub identity (JWKS, token and refresh
  endpoints): wrong issuer, wrong audience, the other path's audience,
  expired, wrong algorithm, missing scope, unreachable keys, refresh
  collapse keyed on the refresh token (two users refreshing at once never
  receive each other's tokens), single-use refresh, and the allowlist: an
  id off the list, an id on the list, an empty list, and that no user row is
  created for a refused caller.
- **`api`:** handlers through `httptest`: the error envelope, the cross-site
  check, 404-not-403 for another user's row, limits.
- **Start-up:** the server refuses to boot when the safety check fails.

## 14. Left to the builder

The Go libraries for the parser (per the spike) and for iCalendar rules; the
exact wire structs; sort-key allowlists; index additions for the default
list; the stub identity's shape; Sentry wiring; how `cmd/gentypes` is
implemented.
