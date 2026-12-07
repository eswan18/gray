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
| `cmd/gray-server` | `main`. Subcommands `serve` and `migrate`. Wires every package |
| `cmd/gentypes` | Writes the web app's TypeScript types from the Go wire types and the error codes (`make types`) |
| `internal/config` | The environment variables, read and validated once; all problems reported together |
| `internal/db` | The pool, `WithUser`, `WithNobody`, and classification of database errors |
| `internal/migrate`, `internal/schemacheck`, `internal/testdb` | From project 1: the migration runner, the schema safety check, a freshly migrated database per test |
| `internal/auth` | Sessions, token validation, refresh, the OAuth routes, the bearer gate; `auth/idptest` is a stub identity for tests |
| `internal/httpx` | JSON in and out, the error envelope and its codes, the cross-site check, request id, logging, panic recovery, the body cap, security headers, request deadlines, the request slots |
| `internal/slots` | The two-level limiter, slots per key and in all with a bounded wait, that the request slots and the filter limiter share |
| `internal/rules` | Pure functions, no I/O: repeat-rule validation and next-occurrence math, resolving a new task's modes, request validation |
| `internal/filter` | Pure, no I/O: parse a `WHERE` clause, check it against the allowlist, bound its cost, rebuild SQL |
| `internal/filter/pgparse` | The only package that imports the Postgres parser (C, through cgo): parse, walk, rebuild, and the guards on the C stack |
| `internal/store` | SQL, one file per table or view; plain pgx, parameterised; sort keys from an allowlist; the one statement that runs a filter |
| `internal/ops` | One method per operation, the filter limiter and roll-forward. Everything else is a thin caller of it |
| `internal/api` | The route table and the HTTP handlers: decode, call one `ops` method, encode; and the router's fallback that serves the web app (section 7.5) |
| `wire` | **Not** under `internal/`: the request and response types, so the CLI can import them. It imports only the standard library and `github.com/google/uuid` |
| `internal/webwire` | The types of the web app's own routes under `/api/internal` (section 7.4), apart from `wire` so that nothing the CLI imports holds them. It imports only `wire` |

Import rules, as the code has them: `rules` imports nothing else from this
module, and `filter` imports only `filter/pgparse`; `wire`, `config`, `db`
and `slots` import nothing from it, and `httpx` only `slots`; `store`
imports `filter` (a filter's rebuilt SQL is a `filter.Expr`) and `wire`;
`ops` imports `db`, `filter`, `rules`, `slots`, `store` and `wire`; `auth` imports `config`, `db` and `httpx`;
`api` imports `auth`, `config`, `httpx`, `ops` and `wire`; only
`cmd/gray-server` imports `api`; `webwire` imports only `wire`, `ops`
imports it too, and `cmd/gentypes` imports only `wire` and `webwire`.
Errors are wrapped with context and never discarded; no panics outside
`main`; `context.Context` comes first in anything that does I/O; logging is
`log/slog` and never logs tokens, cookies, secrets, email addresses,
connection strings, filter text or filter results. A Postgres error is
logged by its SQLSTATE, constraint, table and routine, never by its message
or detail, which can quote a value from the request. That holds for every
log line of both commands, with no exception: a refusal to start and a
failed migration too (`db.LogAttrs`). A migration's
statement can read stored rows, and golang-migrate copies Postgres's
message and detail ("Key (name)=(...) is duplicated") into its own error,
so a failed migration is logged by the Postgres error's identifiers and the
line of the migration, with that text cut out. The start-up checks read no
stored row, but a rule with no exceptions is the one that is kept, and the
SQLSTATE names each way they fail.

### 5.2 Database access

- `db.WithUser(ctx, userID, fn)` opens a transaction whose first statement
  is `SELECT set_config('app.current_user_id', $1, true), set_config('role',
  'none', true), set_config('statement_timeout', '9s', true),
  set_config('lock_timeout', '5s', true), set_config('jit', 'off', true),
  set_config('enable_seqscan', 'off', true)`, runs `fn`, then commits, or
  rolls back on error or panic. `db.WithNobody` is the same with no user.
  There is no way to run a query outside one of them.
- That statement also turns JIT and sequential scans off for the
  transaction. JIT gained no request anything where it was measured, and
  the statement timeout does not interrupt the compiler. With sequential
  scans off, a statement on `gray.tasks` reaches it through `(project_id,
  id)`, where the policies' membership array is the index condition, and
  reads none of another user's rows: without the setting, the list's short
  ids and its page, roll-forward's read and filters scanned every user's
  tasks in a database with few projects. The setting only steers; a
  statement no index can serve still scans.
- **No database work outlives its request.** That first statement bounds
  every later statement of the transaction at 9 seconds, inside the
  request's 10-second deadline, and every lock wait at 5 seconds, each for
  the transaction only (never the session, which a pooler shares). A
  filter's own 2-second timeout is set inside its savepoint, and rolling
  the savepoint back restores the transaction's. A statement or lock
  timeout (SQLSTATE 57014 or 55P03) is answered `TIMEOUT`. And when a
  request's context ends during a statement, the pool sends Postgres a
  cancel request at once and keeps the connection, giving up the socket
  only 3 seconds later if the statement has still not ended. pgx's default
  gives up the socket at once and closes the connection, sending a cancel
  request only as part of the close, so every request that runs out of
  time would cost the pool a connection and a new one to replace it.
- All authorization is the database's. Go never checks "may this user see
  this row"; a row RLS hides is simply not found. Known consequences to
  handle, not fight: a hidden row makes an `UPDATE` affect zero rows (answer
  404); a `WITH CHECK` failure raises SQLSTATE 42501 with the message "new
  row violates row-level security policy" (answer 404).
- SQLSTATE 42501 has a second meaning: a missing table or column privilege,
  or a function's own refusal. That is a server bug, not a user error; it
  answers 500 and is logged. Postgres gives the two the same code, so they
  are told apart by the error's routine, the Postgres function that raised
  it, not by its message, which depends on the server's language:
  `ExecWithCheckOptions` is a policy's refusal, any other routine is
  not. Only an error that names no routine has its message read, the one
  place message text is consulted: "new row violates row-level security
  policy" is then a refusal.
- Reads of tasks go through `gray.tasks_computed`, never the base table, so
  expiry, bumping and readiness are never reimplemented in Go.
- Database errors are classified by SQLSTATE (unique, foreign key, check,
  RLS refusal, trigger exception) and constraint name, and by message text
  only in the one case below.

### 5.3 Start-up

`serve` never applies migrations. In order, it:

1. reads the configuration (section 11), listing every problem at once;
2. refuses a `DATABASE_MAX_CONNS` under 8: the four filters that may run
   at once (section 9.3) plus four connections for everything else (a test
   keeps the minimum in step with the limiter);
3. calls `pgparse.CheckStack`, and refuses to start if the C thread stack
   is under 8 MB;
4. opens the pool as `gray_app`, with `MaxConns` set explicitly to
   `DATABASE_MAX_CONNS` (default 12), idle connections closed after 4
   minutes and no minimum kept open, whatever the connection string says;
5. reaches the database, trying again for up to 35 seconds while it
   cannot ("Reaching the database", below), then runs `schemacheck.Check`
   with `migrate.LatestVersion()` inside `WithNobody`, as `gray_app`, both
   within 45 seconds, and refuses to start listing every problem. The
   check's rules are those of the schema design (section 8): `role:`,
   `rls:`, `view:`, `definer:`, `execute:` and `migration:`, and
   `collation:`, added by this project (section 9.2, "Collations"), which
   refuses a default or column collation under which comparing text takes
   time no length bounds;
6. listens on `HOST:PORT`.

Any refusal exits 1 having listened on nothing.

**Reaching the database.** A new pod's first moments can find the
database out of reach for a while: a promote's new pod failed twice, on
two container starts some 25 seconds apart, because the cluster's DNS
could not yet resolve the database's host name ("hostname resolving
error"), and started on the third; a suspended Neon compute holds a new
connection while it wakes, which has taken over 5 seconds (below). So
start-up pings the database through `db.Retry`'s `Reach`, which tries
again only what `db.Unreachable` says is the database out of reach: a
`*net.DNSError`, a connection refused, reset or with no route to the
network or host, or `db.TimedOut` (a connection not made within its
connect timeout, as while a compute wakes). Nothing else is tried again,
and the start is refused at once: an error Postgres or Neon's proxy sent
(a refused password, which a retry only delays and could lock out; a
database that does not exist; a compute that failed to start), a TLS or
certificate failure, a connection closed partway through its start, which
could be either, a cancellation (a signal during start-up stops it at
once), and the schema safety check's verdict, which comes after the
database was reached and which no retry changes. pgx joins one error for
each address and mode it tried; a joined error counts as out of reach
only when every one of them does.

The first attempt starts at once; each failed one is followed by a wait,
250 ms, then twice the wait before, up to 2 s, and another attempt, for as
long as 35 seconds from the first allow: no attempt starts whose wait would
end past them, and the last is cut short at them. Each attempt has 10
seconds, longer than the 8-second connect timeout, so that a wake that
takes all of it still has its ping answered. A database refused at once
each time gets 20 attempts and is given up at 33.75 seconds; one that
holds each connection to the connect timeout gets 4 and is given up at
33.75 seconds too. Reaching it at 35 seconds leaves the schema safety
check 10 of start-up's 45; the deployment's start-up probe allows 60
before Kubernetes restarts the container, so the server always refuses
by itself first, exits 1, and is restarted with Kubernetes' growing
back-off, while, in a rollout, the old pod goes on serving. Each attempt
tried again is logged at `WARN`, with its number, the wait before the next,
and pgx's error, which names the host, the user and the database, never
the password; the refusal is the one `ERROR`, as before, which the
owner's alert reads; a start that needed more than one attempt logs at
`INFO` how many it took and how long it waited. `gray-server migrate`
makes its first connection the same way (`migrate.UpReaching`), since a
Job's pod starts as cold as the server's; only that first connection,
before anything is done, is tried again.

The pool's size is set explicitly because pgxpool's default, `max(4,
CPUs)`, could be held entirely by filters. Idle connections go after 4
minutes because Neon suspends a compute after 5 minutes of inactivity and
may count an open idle connection as activity, so idle connections must go
inside that window and nothing may reopen one at idle. pgxpool checks once
a minute, so a connection goes after 4 to 5 minutes unused; its ping on
acquiring a connection idle for over a second replaces one Neon closed
while it was suspended.

The HTTP server reads headers within 5 s and a request within 30 s, writes
within 45 s, keeps idle connections 2 minutes and takes headers of at most
64 KiB. Every `/api/v1` request has a deadline of 10 seconds, and the
sign-in routes one of 30 seconds, so that nothing a request does, waiting
for a pooled connection included, waits without bound. A server error
answered after the deadline is 503 `TIMEOUT` (section 7.1).

**Requests in flight.** Every request on a route that needs a caller takes
one of its user's request slots after sign-in and before it touches the
database, and gives it back when its handler returns, by a panic or a
client that went away included: at most 4 per user at once, and at most
`DATABASE_MAX_CONNS` less 4 for all users together (8 of the default 12, 4
of the smallest pool allowed). A request that finds no slot waits up to 2
seconds and is then `BUSY` (429, `Retry-After: 1`). A request holds at most
one pooled connection at a time, so one user can hold at most 4
connections. Of the 4 connections the slots leave, 2 are for sign-in's
lookups of users and 2 are kept back, so that work outside the slots
always finds a connection however busy users are. The slots are
wired from the route table, so no route that needs a caller can be added
without them. A task list's filter turn (section 9.3) is taken after the
slot, with no connection held, so the two cannot wait on each other.
Without the slots, 150 parallel task reads from one user take all 12
connections, and nothing else finds one. The probe, `GET /api/live`, is
logged at `DEBUG` when it succeeds.

A request's body is read into memory before it takes its slot, within a
2-second read deadline set on the connection, and at most 4 bodies per user
at once (so at most 4 MiB of one user's bodies), the next being `BUSY` at
once. So a client that sends its body slowly, or never, holds no slot, and
nobody else's request waits on it; when the deadline passes it gets 400
`VALIDATION_ERROR` and the connection closes. Requests with no body skip
it. 2 seconds matches the slot's wait, and is ample for Gray's bodies,
whose largest real one is under 100 KB.

Sign-in's lookup of the Gray user (section 6.1) comes before the request
has a caller, so before any slot, and holds a connection. A cache miss for
a subject is looked up once however many requests ask at the same moment
(a single flight per subject), in a lookup of its own bounded at 8 seconds
(`auth.LookupTimeout`), so that a waiting request that is cancelled stops
waiting without failing the others; and at most 2 lookups run at once in
the process, each waiting at most 2 seconds for its turn before `BUSY`. A
lookup the database does not answer in time is `TIMEOUT` (below).

**Waking the database.** Neon's free plan suspends a compute after 5
minutes with no activity, a setting the plan fixes, and wakes it on the
next connection: its proxy holds the connection until the compute is up,
and PgBouncer runs on the compute itself, so a pooled connection waits
the same (Neon's documentation gives "a few hundred milliseconds", and
connect timeouts of 10 to 15 seconds in its examples). The pool keeps no
connection past 4 minutes idle and the user cache none past 60 seconds,
so the first request after 5 quiet minutes always looks its user up, and
that lookup opens the connection that waits for the wake. Production's
first requests after more than 5 quiet minutes, over its first three
days, took 1.1 to 2.9 seconds through the lookup (14 that completed; a
warm `GET /api/v1/me` takes about 0.1 s, and a lookup on a warm
connection about 0.3 s), and one, an MCP tool call, failed after 5.4
seconds: its connection was made within the 5-second connect timeout then
in force, but the transaction's first answer came after the lookup's own
5 seconds had run out. So:

- a lookup has 8 seconds (half again the slowest wake seen), and a
  connection 8 seconds to open (`internal/db`'s `connectTimeout`, used when
  the connection string sets no `connect_timeout`), which leave a request
  whose lookup succeeds late 2 of its 10 seconds for its own work, on the
  connection the lookup made;
- the time running out before the database answered is `TIMEOUT`, 503
  with `Retry-After: 1`, logged as a warning, not `DATABASE_ERROR`: a
  lookup's own 8 seconds running out, whatever its error then (a
  statement the deadline cut short comes back as Postgres's 57014), or
  `db.TimedOut` (a deadline that passed while a transaction waited for a
  connection or an answer, or a connection not made within its connect
  timeout; never an error Postgres sent, nor a refused connection). From
  a lookup, before the request has a caller, it is certain that nothing
  of the request was done; from an operation's own transaction, which a
  request whose user is cached opens, it is as any other `TIMEOUT`. The
  command-line client and the web app send a read or a repeatable write
  again once after it; an MCP tool call whose lookup it ended is told that
  nothing was done and the same call may be made again (MCP design,
  section 11);
- no request retries a connection (start-up alone does, above). The
  failure production saw was a slow first answer on a connection made in
  time, which no second connection would have helped, and pgxpool
  already replaces an idle connection that fails its ping on being
  acquired. A connection
  whose caller stopped waiting goes on to its own connect timeout in
  pgxpool's own goroutine, and, made in time, is kept: the next request
  finds it.

A database that does not answer at all fails each first request at the
lookup's 8 seconds, inside its 10-second deadline, holding one connection
attempt for each of the at most 2 lookups at a time, and leaving nothing
behind once each attempt's 8 seconds end. Measured with the server's own
limits against a proxy that holds every new connection for a wake of a
given length (`internal/api`'s `TestMeasureFirstRequestAfterIdle`, by
hand), the first request through each front door (an MCP tool call, the
web app's `GET /api/v1/me` by cookie, the CLI's by bearer token):

| Wake | Before (5 s lookup and connect) | Now (8 s) |
|---|---|---|
| 2 s, 4 s | succeeds in 2 s, 4 s | the same |
| 6 s | 500 `DATABASE_ERROR` (MCP: "Gray could not answer just now"), at 5.0 s; the same request again at once succeeds 1 s later | succeeds in 6.0 s |
| 8 s | the same, at 5.0 s; again at once, 3 s later | 503 `TIMEOUT`, `Retry-After: 1` (MCP: nothing was done, call again), at 8.0 s; again at once, succeeds at once, the connection made meanwhile |
| never (30 s) | 500 at 5.0 s, every time | 503 `TIMEOUT` at 8.0 s, every time |

On SIGTERM or SIGINT the server first goes on serving, as before, for
`SHUTDOWN_DELAY` (default 5 s), so that the platform takes it out of
rotation (Kubernetes removes a terminating pod from the Service's
endpoints) while it still answers; then it
stops accepting connections, waits up to 20 s for requests in flight,
closes the pool and exits 0. The platform's grace period must exceed the
delay plus 20 s. A second SIGTERM or SIGINT during the delay or the drain
stops the server at once: it closes every connection, closes the pool,
waiting at most 2 s, and exits 1.

## 6. Sign-in

### 6.1 Users

A request is mapped to a Gray user by the access token's `sub`, through
`gray.ensure_user(sub, display_name, timezone)`, which creates the user and
their personal project on first sight. This applies to **both** the browser
and bearer paths *(my call; Haruspex refuses a bearer user it has not seen,
but Gray's first use is the CLI)*.

- `display_name` is the token's `username` claim, cleaned and cut to 100
  characters, the most `PATCH /me` accepts.
- `username` (migration 0010) is identity's username, which `GET /me`
  answers ("" when unknown). The command-line client's `whoami` and
  sign-in show it, since the display name is the user's to change. Every
  lookup that misses the cache, after
  `ensure_user`, stores the token's `username` claim in a transaction of
  the user's own (`UPDATE gray.users SET username = ... WHERE id =
  gray.current_user_id()`, writing only when it differs), so a user who
  signs in with a changed username has it stored. The claim is in every
  access token identity issues, signed, and read from identity's records
  at every code exchange and refresh, so no call to identity is needed. A
  claim that is longer than 100 characters, blank, or holds a character
  that is not printable (a control or format character, such as a newline
  or a right-to-left override) is not stored, changed or cut: the
  username becomes unknown (NULL), since a cut or cleaned identifier could
  be someone else's. `gray_app` holds `UPDATE (username)`, and
  `gray.ensure_user` does not write it, so no `SECURITY DEFINER` function
  does; the grant is safe because a username decides nothing (rows belong
  to users by id, sign-in finds a user by `idp_user_id`, the allowlist
  compares `sub`) and the policy confines the write to the user's own row.
  It is not a setting: `PATCH /me` refuses it as an unknown member. It
  is not reachable from a filter (`api.tasks` has no such column). *Known
  limitation:* while an access token issued before a rename is still valid
  (an hour at most), a lookup made with it stores the old username again.
- The mapping is cached for 60 seconds. A miss is looked up once for all
  the requests that ask at the same moment, and at most 2 lookups run at
  once (section 5.3).
- `timezone` for a new user comes from the client: the browser sign-in
  carries it through the login redirect (`/oauth/login?tz=`), and bearer
  clients send a `Gray-Timezone` header. It is used only at creation;
  afterwards the user changes it through settings.
- The database's rule decides what a valid timezone is, not Go's (Go
  accepts names such as `EST5EDT` that the database refuses). If
  `ensure_user` refuses the timezone (SQLSTATE 22023), the server retries
  once with `UTC`. `ensure_user` looks the user up before attempting an
  insert (section 10, item 5), so a returning user is never affected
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

- `GET /oauth/login?returnUrl=&tz=` sets state, PKCE verifier, return-path
  and time-zone cookies (600 s) and redirects to identity with `scope=openid
  profile email` and S256 PKCE. It makes no outbound call and touches no
  database. `GET /oauth/callback` exchanges the code as a confidential
  client, validates the access token, ensures the user, sets the cookies and
  redirects to the return path. Return paths are validated as same-origin
  relative paths.
- **The sign-in cookies are signed.** `/oauth/login` also sets
  `oauth_mac`, an expiry and an HMAC-SHA256 over the expiry and the other
  sign-in cookies. Before anything else the callback refuses, without a
  call to identity, sign-in cookies that are missing, changed, signed with
  another key or expired, and a code that is not of identity's shape (44
  characters: 43 of base64url and `=`).
- Cookies: `token` (the access token; Max-Age its `expires_in`),
  `refresh_token` (30 days), `account` (30 days; below),
  `refresh_backoff` (30 s after a failed refresh), and the sign-in
  cookies. All `Path=/`, `HttpOnly`,
  `SameSite=Lax`, no `Domain`. They are `Secure` whenever `ENV` is `prod`
  or `production` or `APP_BASE_URL` is `https`, and then every name carries
  the `__Host-` prefix (`__Host-token` and so on), so that a sibling
  subdomain, such as staging beside production, cannot plant one; in that
  mode an unprefixed cookie is ignored. Over plain http, for local
  development, the names are unprefixed. Code names a cookie only through
  `auth.CookieNames(cfg)`.
- **The `refresh_token` cookie is sealed**: its value is the token and an
  HMAC-SHA256 of it, keyed from `IDP_CLIENT_SECRET` by HKDF (the sign-in
  cookies use a second key derived the same way). A cookie Gray did not set
  is refused locally and never reaches identity. Rotating the secret
  therefore signs everyone out once; with no secret, browser sign-in is
  unavailable.
- **The `account` cookie says whose session the browser holds**
  (instant-open design 3.3), so that the web app's page can know it
  before any request reaches the database. Its value is the account's
  tag, a dot, and an HMAC-SHA256 of the tag under a third key derived from
  `IDP_CLIENT_SECRET`; the tag is the base64url HMAC-SHA256 of identity's
  `sub` under a fourth, cut to 22 characters (128 bits): stable for an
  identity user, unlinkable to anything outside Gray, and never a
  credential. It is set exactly where `refresh_token` is set, at the
  callback and at a refresh whose new token validates (where the `sub`
  is known; a refreshed token that fails validation leaves it as it
  was), and cleared exactly where `refresh_token` is, at a refusal and at
  logout, so the two expire and are replaced together. A session from
  before the cookie existed gets it at its next refresh. Reading it
  (`auth.AccountTag`) is an HMAC: no database and no call to identity. A
  cookie whose MAC fails is no cookie, so rotating the secret changes
  every tag; with no secret there is no tag and no cookie.
- Every request validates the token: ES256 only; keys from identity's JWKS
  (cached 10 min, 30 s cooldown on unknown key ids, 5 s fetch timeout, a
  failed fetch remembered for 5 s, stale keys never used); `iss` equals
  `IDP_PUBLIC_URL`; `exp` required with no skew; `iat`, if present, at most
  60 s in the future; `sub` required; `client_id` equal to `IDP_CLIENT_ID`;
  `aud` contains `IDP_AUDIENCE` and does **not** contain the bearer
  audience. The session audience is an `https` URI, as identity requires of
  a new resource: `https://app.graytasks.com` in production and
  `https://staging.graytasks.com` in staging.
- Refresh when the token is within 60 s of expiry or unreadable and a
  refresh cookie is present with no backoff cookie, unless the token names
  a `sub` off the allowlist. Concurrent refreshes in one process are
  collapsed (identity's refresh tokens are single-use), and a success is
  shared for 10 s. Both are keyed on a hash of the **refresh token**, never
  on the access token alone: the access-token cookie has usually expired by
  the time a refresh is needed, and an empty key would hand one user's new
  tokens to another. Only identity's `invalid_grant`, with status 400 (RFC
  6749 section 5.2, and the pair identity's integration guide ends a
  session on), clears the session, and it is remembered for 60 s; any
  other failure, the same code with another status among them, sets the
  backoff and keeps the current token. A redirect from the token endpoint
  is never followed, since the request carries the client secret and a
  code or a refresh token, and is no verdict whatever its body says: a
  refresh backs off and a sign-in fails.
- **One budget for calls to identity's token endpoint.** Identity allows
  each caller 300 requests a minute across its token and key endpoints,
  and every call from Gray comes from one address. So code exchanges and
  refreshes draw on one process-wide budget of 2 calls a second with a
  burst of 20, and each kind on its own half of it, so neither can starve
  the other. When a share is spent identity is not called: a refresh backs
  off and keeps its cookies, and a sign-in fails with
  `/?error=sign_in_failed`.
- **Known limitation** *(my call, the same one Haruspex lives with)*: the
  collapse, the refusal memory and the budget are per process. Two server
  processes serving the same browser at the same moment can both spend one
  refresh token, which signs the user out, and each would spend the whole
  budget. Run one replica until a mechanism shared across processes exists.
- **Known limitation: a flood of sign-in attempts.** Anyone can fetch
  genuine sign-in cookies from `/oauth/login` and replay them to the
  callback with made-up, well-shaped codes; each spends the exchange share,
  and while it is spent real sign-ins fail. Sessions and refreshes are
  unaffected, and it recovers a second after the flood ends. Only the edge
  can stop it: the deployment rate-limits `/oauth/login` and
  `/oauth/callback` per client address (deploy design, section 7).
- The server never redirects to login; it answers 401 and the web app
  redirects.
- `POST /api/v1/logout` expires `token` **and** `refresh_token`, and
  `account` with it *(my call; Haruspex leaves the refresh token, which
  it records as a known gap)*.

### 6.3 Bearer (the CLI)

- An `Authorization` header whose first value is not empty after trimming
  white space (`httpx.HasAuthorization`) makes the request a bearer
  request, and cookies are then ignored entirely. The cross-site check uses
  the same function, because it exempts bearer requests, and one test pins
  the two together.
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
`Content-Type: application/json`. Unless the request is a bearer request
(`httpx.HasAuthorization`, section 6.3), it must also carry
`Sec-Fetch-Site` and/or `Origin`, and each one present must say
same-origin against `APP_BASE_URL`. Failures get 403 before authentication
runs.

## 7. The API

### 7.1 Conventions

Haruspex's, with the differences noted.

- Errors: `{"error":{"code","message","fields"?}}`. `fields` maps a field
  name to a list of messages. The codes, declared in `internal/httpx` (and
  read from there into the web app's types by `cmd/gentypes`):

  | Code | Status | Meaning |
  |---|---|---|
  | `VALIDATION_ERROR` | 400; 405 | The request is wrong; 405, with `Allow`, for a known path and the wrong method |
  | `UNAUTHORIZED` | 401 with no caller, 403 with one | Sign-in needed, or not allowed |
  | `NOT_FOUND` | 404 | No such thing, or one the caller may not see |
  | `CONFLICT` | 409 | The resource's present state forbids it, and sending it again will not help (a reopen after an edit, section 8.3) |
  | `BUSY` | 429, `Retry-After: 1` | No room just now: the caller has too many requests or request bodies in flight, or too many new sign-ins are being looked up (section 5.3), or a task list's filter has no turn (section 9.3); try again in a moment |
  | `TIMEOUT` | 503, `Retry-After: 1` | The request ran out of time (section 5.3), or a statement ran past its statement or lock timeout (section 5.2), or the database did not answer in time, as while it wakes from suspension (section 5.3, "Waking the database"); try again in a moment |
  | `DATABASE_ERROR` | 500 | A database failure |
  | `UNKNOWN_ERROR` | 500; 503 | Anything else; 503 from sign-in when identity's keys are unreachable |

  A server error answered after the request's deadline is sent as
  `TIMEOUT`; a 4xx found in time is kept. A client that went away is sent
  nothing. A 500's message is fixed, whatever went wrong.
- Success is 200 with the bare value (a create answers 200, not 201), or
  204. Names are snake_case. Responses include every member, `null` for no
  value; arrays are never null; a list is a bare JSON array.
- Every response carries `X-Request-Id`, which the server's log lines for
  that request carry too, and the security headers
  `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`,
  `Referrer-Policy: no-referrer`, `Content-Security-Policy: default-src
  'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'` and
  `Cross-Origin-Resource-Policy: same-origin`. Every `/api` and `/oauth`
  response has `Cache-Control: no-store`. Every response to a request
  signed in by the session cookie carries `Gray-Account`, the account's
  tag (section 6.2), set as soon as the caller is known, so an error the
  route answers carries it too; a bearer request's (the CLI's, MCP's)
  never does, nor a response with no caller, such as a 401. The one exception to that
  policy is the web app's page, `index.html`, which carries the app's own
  (section 7.5); the app's other files keep the API's.
- **Request bodies are strict.** A body is one JSON object of at most
  1 MiB, nested at most 32 deep, in valid UTF-8. A member the request type
  does not have is refused, as are two members of one name and a member
  that matches a field only ignoring case, so that a client never believes
  it set something the server ignored. Every refusal is 400 "Invalid
  request body". A route with no body (`DELETE`, reopen, logout) takes no
  body or `{}`; complete and skip take an optional one. Every method but
  `GET` and `HEAD` needs `Content-Type: application/json`, even with no
  body (section 6.4). An optional member of a create request, or of
  complete's, may be left out or sent as null, which mean the same; the
  `wire` types leave a nil one out when they encode it, so the command-line
  client, which imports them, sends only what it sets; the TypeScript types
  mark those members optional.
- **Query strings are strict.** A route takes only its own parameters,
  each at most once, and a route with none takes no query string; anything
  else is 400 "Invalid request parameters" naming the parameter. The
  probe, `GET /api/live`, takes any query string.
- An unknown path is 404, and so is a path that is not in canonical form
  (`//`, `.`, `..`), rather than net/http's redirect.
- **Different from Haruspex:** ids are UUID strings. Dates are `YYYY-MM-DD`
  and times of day are `HH:MM`, both without a zone (they are read in the
  user's timezone). Timestamps are RFC 3339, UTC with `Z` in responses.
- A row the caller cannot see is 404, never 403, so the API does not reveal
  that it exists.
- Lists take `limit` (absent or 0 is the default of 200; maximum 1000) and
  `offset` *(my call)*, and `sort`/`order` with keys from an allowlist.
  Rows with equal sort keys are ordered by id, so that a page neither
  repeats nor skips a row, and the id follows `order` as the key does:
  ascending under `order=asc`, descending under `order=desc`, as a task
  list reverses every term (section 7.3, "Listing"). `internal/ops`'
  `TestListPagingIsStable` holds the lists of projects, labels, saved
  filters, comments and task events to it.

### 7.2 Endpoints

This is `api.Routes()`; a test holds a copy of it and fails if a route is
added, removed or reclassified in one place and not the other. Access:

- **public**: no credentials; behind neither the cross-site check nor
  sign-in.
- **sign-in**: `auth`'s routes, top-level navigations that set the session
  themselves; behind neither.
- **sign-out**: behind the cross-site check, not sign-in, so a stale or
  refused session can always sign out.
- **user**: the cross-site check, then sign-in (`auth.Middleware`, then
  `auth.Require`).
- **mcp**: the MCP server's own chain (MCP design, section 5.1): the
  content-type check, the Origin rule, `auth.MCPGate`, which takes only a
  token for `MCP_RESOURCE_URL` and reads no cookie, and the body read;
  each tool checks its own scope and takes its own request slot.

A bearer caller of a user route needs the scope its method needs: `GET`
and `HEAD` need `gray:read`, every other method `gray:write`. So `POST
/filters/validate`, which changes nothing, needs `gray:write`. A cookie
session has both scopes.

| Method | Path | Access | Bearer scope | Operation | Success |
|---|---|---|---|---|---|
| GET | `/api/live` | public | | liveness: answer without touching the database or the pool | 200 `{"status":"ok"}` |
| GET | `/api/v1/config` | public | | public sign-in settings | 200 `PublicConfig` |
| GET | `/oauth/login` | sign-in | | start a browser sign-in | 307 |
| GET | `/oauth/callback` | sign-in | | finish a browser sign-in | 307 |
| POST | `/api/v1/logout` | sign-out | | expire `token` and `refresh_token` | 204 |
| GET | `/api/v1/me` | user | gray:read | `Me` | 200 `User` |
| PATCH | `/api/v1/me` | user | gray:write | `UpdateMe` (`UserPatch`) | 200 `User` |
| GET | `/api/internal/home` | user | gray:read | `Home`; **internal and unstable**: the web app's own (below) | 200 `Home` (`internal/webwire`) |
| GET | `/api/internal/projects/{id}/home` | user | gray:read | `ProjectHome`; **internal and unstable**: the web app's own (below) | 200 `ProjectHome` (`internal/webwire`) |
| POST | `/api/internal/errors` | user | gray:write | an error the web app met, sent on to Sentry (feedback and errors design, 5.1); **internal and unstable** | 204 |
| GET | `/api/v1/projects` | user | gray:read | `ListProjects` | 200 `Project[]` |
| POST | `/api/v1/projects` | user | gray:write | `CreateProject` (`ProjectCreate`) | 200 `Project` |
| GET | `/api/v1/projects/{id}` | user | gray:read | `GetProject` | 200 `Project` |
| PATCH | `/api/v1/projects/{id}` | user | gray:write | `UpdateProject` (`ProjectPatch`) | 200 `Project` |
| DELETE | `/api/v1/projects/{id}` | user | gray:write | `DeleteProject` (soft) | 204 |
| GET | `/api/v1/projects/{id}/labels` | user | gray:read | `ListLabels` | 200 `Label[]` |
| POST | `/api/v1/projects/{id}/labels` | user | gray:write | `CreateLabel` (`LabelCreate`) | 200 `Label` |
| PATCH | `/api/v1/labels/{id}` | user | gray:write | `UpdateLabel` (`LabelPatch`) | 200 `Label` |
| DELETE | `/api/v1/labels/{id}` | user | gray:write | `DeleteLabel` (soft) | 204 |
| GET | `/api/v1/tasks` | user | gray:read | `ListTasks` | 200 `Task[]` |
| POST | `/api/v1/tasks` | user | gray:write | `CreateTask` (`TaskCreate`) | 200 `Task` |
| GET | `/api/v1/tasks/{ref}` | user | gray:read | `GetTask` | 200 `Task` |
| PATCH | `/api/v1/tasks/{ref}` | user | gray:write | `UpdateTask` (`TaskPatch`) | 200 `Task` |
| DELETE | `/api/v1/tasks/{ref}` | user | gray:write | `DeleteTask` (soft) | 204 |
| POST | `/api/v1/tasks/{ref}/complete` | user | gray:write | `CompleteTask` (`CompleteRequest`, body optional) | 200 `Task` |
| POST | `/api/v1/tasks/{ref}/reopen` | user | gray:write | `ReopenTask` (no body, or `{}`) | 200 `Task` |
| POST | `/api/v1/tasks/{ref}/skip` | user | gray:write | `SkipTask` (`CompleteRequest`, body optional) | 200 `Task` |
| POST | `/api/v1/tasks/{ref}/move` | user | gray:write | `MoveTask` (`MoveRequest`) | 200 `MoveResult` |
| PUT | `/api/v1/tasks/{ref}/labels` | user | gray:write | `SetTaskLabels` (`TaskLabelsRequest`; `label_ids` required, `[]` clears) | 200 `Task` |
| GET | `/api/v1/tasks/{ref}/events` | user | gray:read | `ListTaskEvents` | 200 `TaskEvent[]` |
| GET | `/api/v1/tasks/{ref}/record` | user | gray:read | `TaskRecord` (a repeating task's track record; a one-off is `VALIDATION_ERROR`) | 200 `TrackRecord` |
| GET | `/api/v1/tasks/{ref}/comments` | user | gray:read | `ListComments` | 200 `Comment[]` |
| POST | `/api/v1/tasks/{ref}/comments` | user | gray:write | `CreateComment` (`CommentCreate`) | 200 `Comment` |
| PATCH | `/api/v1/comments/{id}` | user | gray:write | `UpdateComment` (`CommentPatch`) | 200 `Comment` |
| DELETE | `/api/v1/comments/{id}` | user | gray:write | `DeleteComment` (soft) | 204 |
| POST | `/api/v1/feedback` | user | gray:write | a person's feedback, sent on to Sentry (`FeedbackCreate`; feedback and errors design, 5.2) | 204 |
| GET | `/api/v1/filters` | user | gray:read | `ListFilters` | 200 `SavedFilter[]` |
| POST | `/api/v1/filters` | user | gray:write | `CreateFilter` (`FilterCreate`) | 200 `SavedFilter` |
| POST | `/api/v1/filters/validate` | user | gray:write | `ValidateFilter` (`FilterValidateRequest`) | 200 `FilterValidation` |
| GET | `/api/v1/filters/{id}` | user | gray:read | `GetFilter` | 200 `SavedFilter` |
| PATCH | `/api/v1/filters/{id}` | user | gray:write | `UpdateFilter` (`FilterPatch`) | 200 `SavedFilter` |
| DELETE | `/api/v1/filters/{id}` | user | gray:write | `DeleteFilter` (soft) | 204 |
| POST | `/mcp` | mcp | per tool | the MCP server's tools (MCP design, section 7) | 200 JSON-RPC |
| GET | `/.well-known/oauth-protected-resource/mcp` | public | | the MCP server's protected-resource metadata (MCP design, 6.2) | 200, or 404 while MCP is off |

The types are `wire`'s, but for the routes under `/api/internal`, whose
types are `internal/webwire`'s. Those routes are the web app's own home
screen, a project's (web design, sections 5 and 8.2; web phase 2 design,
section 10) and its error report, not part of the public API: they are unstable and
may change whenever the web app does, and the CLI and every other client
must not call them. They take no query string. `{id}` is a UUID in its
36-character form;
anything else is 404. `{ref}` is a **task reference**: a full UUID, or a
prefix of one of 4 to 32 hexadecimal digits, case and hyphens ignored, such
as the task's `short_id` (CLI design, section 5). It is resolved among
every task the caller can see, deleted ones included: no match is 404, a
single deleted match is 404 "That task was deleted", and more than one is a
`VALIDATION_ERROR` whose `fields.task` lists the candidates with longer
references. That list is data, one line to an element: first how many
tasks matched, then each candidate as its own short id, a space and its
title (or `(deleted)`), up to ten, then `and N more` when there are more.
A title there is one line: each run of control characters, line and
paragraph separators and white space of any kind is one space, with none
at either end, and it has at most 80 characters, a longer one cut and
ended with `…`, so that no title can add a line, or push its text to where
a terminal wraps it, and pass for another candidate in a client that
prints the list.

`GET /tasks` takes `limit`, `offset`, `sort`, `order`, `where` (a filter of
at most 2,000 bytes before URL-escaping), `filter_id`, `project_id` and
`q` (a title search, section 7.3); every other list takes the first four;
every other route takes no query string.

`GET /api/v1/config` answers, to anyone, `environment` (`ENV`),
`idp_public_url`, `cli_client_id` (null when unset), `api_resource_url`
(null when unset): what a client needs to start a sign-in; and
`feedback`, whether the server sends feedback and error reports to Sentry
(feedback and errors design, 3.3). None of it is secret.

`POST /api/v1/feedback` and `POST /api/internal/errors` touch no database
and send to Sentry through `internal/report` (feedback and errors design,
sections 3 to 5): a feedback is answered 204 only once Sentry has taken
it, 503 `UNKNOWN_ERROR` when it was not sent, 503 `TIMEOUT` when Sentry
did not answer; both answer 503 `UNKNOWN_ERROR` when reporting is off,
and refuse a body over 16 KiB.

Every `DELETE` is a soft delete. A user's personal project cannot be
deleted (400).

### 7.3 Tasks

- **A task on the wire** carries every column of `gray.tasks_computed`
  except `today`: the stored fields, plus `project_name`, `labels` (names),
  `label_ids`, `display_due_date`, `is_overdue`, `is_ready`, `is_recurring`,
  `is_expired`. It also carries `short_id`, its shortest unique reference
  (section 7.2).
- **Field limits** *(settled while building)*, which the server enforces and the
  filter's cost bounds rest on (section 9.2): a title is 1 to 500
  characters after trimming; a description and a comment's body at most
  20,000; a project, label or saved filter's name 1 to 100 after trimming;
  a task has at most 50 labels. None may contain NUL. The database
  enforces the maxima a filter can reach too (section 10, items 14 and
  15): a title's 500, a description's 20,000, a project's and a label's
  100, and 50 live labels a task, so data written by other means cannot
  void the filter's bounds. The rest (not blank, no NUL, a comment's and a
  saved filter's lengths) is the server's alone.
- **A label's name** cannot look like a date shortcut's body, the `3d` of
  `+3d`: one or more ASCII digits and then one of `d`, `w`, `m` or `y`, in
  either case, after trimming (`rules.IsDateShortcutName`), refused on the
  field `name` with "a label cannot be named like a date shortcut, such as
  3d or 2w (digits and then d, w, m or y)", on create and on rename. The
  database refuses a live label so named too (section 10, item 19), and
  gray refuses the name before sending it, in the same words.
- **Listing.** `GET /tasks` takes `where` (a filter expression), or
  `filter_id` (a saved filter), plus optional `project_id`. With neither,
  the filter is the built-in default `is_ready AND completed_at IS NULL`.
  Default order: displayed due date (nulls last), due time (a date's
  untimed tasks after its timed ones), priority, creation time, id. A
  bumped task is ordered as it is shown: on its displayed date, at its own
  due time. `sort=due_date` orders by the same date and time, then id.
  `order=desc` reverses every term, but undated and untimed tasks stay
  last, as missing values do under every key. Before listing, the server
  rolls the user's `bump_next` tasks forward (section 8.4).
- **Searching titles.** `GET /tasks?q=...` lists the tasks whose title
  contains `q`, ignoring case (web design 8.3): 1 to 100 characters after
  trimming, matched by the server with a bound parameter, `%`, `_` and
  backslash escaped (a clause built in the browser would get its escaping
  wrong; web design 4), under the database's own collation (Postgres 18's
  builtin `C.UTF-8` folds case beyond ASCII). It replaces the default
  filter, so it cannot be given with `where` or `filter_id`
  (`VALIDATION_ERROR` naming both); `project_id` narrows it. It covers open
  and completed tasks but not expired ones, as `api.tasks` does; it rolls
  forward first, as every list does; it takes no filter turn, since there
  is no filter; and more than 50,000 matches is a `VALIDATION_ERROR` on
  `q`, as for a filter (`ops.searchTasks`, `store.TaskIDsWithTitle`).
- **Creating.** Required: `title`. `project_id` defaults to the user's
  personal project. `overdue_mode` and `repeat_mode` default from the user's
  new-task settings; if the default overdue mode is `bump_next` and the task
  does not repeat, `stay` is used (schema design, section 6.1). A
  repeating task requires a due date, no more than 50 years before today,
  which bounds every search of its rule. A `bump_next` task's rule must
  have an occurrence after its due date and, when it is overdue, one on or
  after today, or roll-forward could never move it. `label_ids` puts labels
  on the task in the same transaction. `completed_at` may be supplied, not
  in the future and not before 1900-01-01 00:00 UTC (also a `CHECK`,
  migration 0007), so a later import can create finished tasks.
- **Editing.** `PATCH` changes any subset of the editable fields; a member
  that is absent leaves its field alone, and null clears it where null is
  allowed (title, priority and overdue mode may not be null). Adding or
  removing the repeat rule must leave the row satisfying the schema's
  constraints; the server reports which field is wrong, not a raw
  constraint name. A patch that gives a one-off task a rule and says
  nothing of `repeat_mode` takes it from the user's new-task settings, as
  creating one does. The checks that depend on today run again when a patch
  sets the rule, the due date or the overdue mode.
- **Labels.** `PUT /tasks/{id}/labels` with `label_ids` sets the task's
  labels exactly; labels must belong to the task's project, and are locked
  while the links are written so that a label deleted at the same moment
  cannot be attached. `label_ids` must be present and not null; `[]`
  removes every label.
- **Moving.** `POST /tasks/{id}/move` with `project_id` retires every live
  label link of the task (labels belong to a project), links to deleted
  labels included, then moves the task with its comments and history, and
  returns the names of the live labels removed. This needs the schema
  change in section 10.
- **History.** Completing, skipping, reopening and roll-forward write
  events. A move and a change of labels write none yet: the schema's event
  kinds have none for them, and adding one needs a migration.
- **Track record.** `GET /tasks/{ref}/record` counts a repeating task's
  occurrences done, skipped and missed since its current repeat began
  (when it was made, or when its rule other than an end date, or its
  repeat mode, last changed), over the last 30 and 365 days, with its
  last 14 settled occurrences and the day it was last done. It is
  composed as a task read is, in one transaction: the reference resolved,
  the caller's `bump_next` tasks rolled, then the task and every one of
  its events read and counted by `rules.Record` (track record design,
  sections 3 and 6). The web app does not call it yet; `gray show` does.

### 7.4 Internal routes

Routes under `/api/internal/` are the web app's own (web design 8.2, the
owner's decision), not the public API: unstable, free to change
whenever the web app does, and never called by the CLI or any other
client. There are three, `GET /api/internal/home`,
`GET /api/internal/projects/{id}/home` and `POST /api/internal/errors`,
the web app's report of an error it met (feedback and errors design,
5.1), the one that is not a `GET`. Each is a `user` route, behind the
cross-site check and sign-in like the rest, with its method's scope for a
bearer caller: keeping the CLI off them is its
dependency guard (`TestCLIDependencyGraph` refuses `internal/webwire` in
the gray binary's import graph) and review, not a refusal of bearer
tokens. Their types live in `internal/webwire` (`webwire.Types()`), which
`cmd/gentypes` writes into the web app's one types file, each marked as
not the public API. The app's writes all go through `/api/v1`.

`GET /api/internal/home` answers `Home`: the account's `today`, the
home screen's four sections (Overdue, Today, Ready, Coming up, in that
order; the Overview shows Ready as Beyond, the last group of Coming up:
web design 5), each with its key, name, the SQL clause the screen shows, its
total count, its first 50 tasks and, for Coming up, a count for each of
its seven days (`days`), with `limit`, `hide_when_empty` and
`group_by_day`; and `open_counts`, for each live project of the caller's
that holds an open task, its id and how many (open as `api.tasks` shows
it with `completed_at IS NULL`: not completed, not expired, of a live
project), in order of project id, a project with none absent. A section's tasks are ordered by displayed due date
(undated last), due time (a date's untimed tasks after its timed ones),
priority, creation time and id, ending as a task list's default order
does (7.3, "Listing"), so that a task renamed keeps its place and tasks
otherwise alike come as `gray ls` lists them, in the order they were
added. After the roll-forward, in its own short transaction as a
list's, one statement over `gray.tasks_computed`, as the user, places each
open task in at most one section by the same four rules the screen shows
(`store/home.go` writes each rule twice, as the shown clause and as the
statement's `CASE`, side by side); it reads the view's `today`, never
`CURRENT_DATE`, and takes no filter turn, no role switch and no match
limit (four filtered lists would hold the user's one filter turn and
could pass the request's deadline; web design 4). The rules are by the
displayed due date alone: Overdue is an earlier day, Today today,
whether or not a timed task's time has passed, Coming up the next seven
days, and Ready a ready task due later or never (web design 5); none
reads `is_overdue`, which keeps its meaning for a filter and marks a row
that is late, in Today too. The open counts are a second statement in the
same transaction, after the sections, so that both describe one moment:
one grouped count over `gray.tasks_computed`, which names no label
column, so builds no labels, and takes no filter turn.

`Home` also carries `ever_had_task`: whether any task, open, completed,
expired or deleted, is in a project the caller is a member of, live or
deleted, so false only for an account that has never had one, which the
web app welcomes (web design 5, "A first visit"). A project with an open
task proves it, so when `open_counts` has an entry nothing more is read;
only when none does, a third statement in the same transaction
(`everHadTaskSQL`) reads `gray.tasks` itself, since the view leaves
deleted tasks out, one of the caller's projects at a time by an equality
on `project_id`, and stops at the first task it meets: a new account's
home costs one index probe more, whatever other users hold.
`TestHomeSaysWhetherTheAccountEverHadATask` holds its truth over every
kind of account (none; only completed, only expired, only deleted; only
in a deleted project; in a project shared with it; open), another
user's tasks never counting; `TestEverHadTaskReadsOnlyTheCallersTasks`
its plan, beside another user's 14,000 tasks seeded first, in both
statistics states, with a control that, sequential scans on, reads all of
them for an account with none.

`GET /api/internal/projects/{id}/home` answers `ProjectHome`: `today`,
the project as `GET /api/v1/projects/{id}` gives it, and five sections:
the four above, each holding the project's tasks alone, and Later,
`NOT is_ready AND completed_at IS NULL AND (due_date IS NULL OR due_date >
CURRENT_DATE + 7)`, shown only when it holds a task (`hide_when_empty`).
Later is what the home leaves out: open, not ready, and undated or due
beyond the next seven days. By the displayed due date a task is on an
earlier day, today, one of the next seven or later or never, and Ready
and Later split the last by `is_ready`, which is never null; so the five
are disjoint and hold every open task of the project, and their counts
sum to its entry in the home's `open_counts`. On a project's screen each
shown clause is its rule within the project, which a task list states as
that `where` with the project's `project_id`. It is composed as the home
is: the roll, then, in a second transaction, the user, the project (404
unless row-level security shows it live: unknown, another user's and
deleted alike) and one statement, the home's with `t.project_id = $2` in
its `placed` and Later's branch in its `CASE`; the short ids come from
the window over all of the caller's tasks, as on every list, so that a
task's short id is the same everywhere.

`TestHomeSectionsAreTheirSQL` runs each shown clause through the real
filter path, as a task list's `where`, and requires it to select
exactly the tasks the endpoint put in that section, and to list the first
50 of them in that order, for two users, across a day boundary and a
change of time zone, with timed, bumped, expired, rolled and completed
tasks; and runs each clause with each live project's `project_id` against
that project's home in the same way, requiring its five sections to hold
every open task of the project once and their counts to sum to its open
count, and the open counts to be each project's open tasks, a project
with none, a deleted one and another user's absent.
`TestHomeSectionsOverEveryKindOfTask` does the same over a grid of due
dates, times either side of now, overdue modes and readiness, and places
each task by the rule written out in the test, on the home and on its
project's home, where Later takes what the home leaves out. The plan
tests hold both statements and the counts to reading only the caller's
rows of `gray.tasks`, by an index bounded by the caller's projects, in
both statistics states (`TestHomeReadsOnlyTheCallersTasks`,
`TestHomeBuildsLabelsForThePageOnly`, `everyRequest` and
`shapeRequests`, `api/CLAUDE.md`, "Tests").

### 7.5 The web app's files

The server serves the built web app (web design 8.1) from `WEB_DIST`,
`/app/web` in the image, by a fallback in `internal/api`'s router
(`webapp.go`), not by entries in the route table: a request no route
matches comes there. Served from the API's own origin, the app's session,
the cross-site rule and previews work as they do for the API (web design
4). It answers:

- **The app's page,** `index.html`, read once at start-up, for `GET` and
  `HEAD` of `/` and of any path that is not the server's own (`/api` or
  `/oauth`, or under either, compared ignoring case, so `/API/v1/me` is the
  API's JSON 404, never the page) and has no file extension: so `/task/<id>`
  and `/search` load the app, which routes them. It is sent with
  `Cache-Control: no-store` and the app's policy instead of the API's:
  `default-src 'none'; script-src 'self'; style-src 'self'
  'unsafe-inline'; img-src 'self'; font-src 'self'; connect-src 'self';
  manifest-src 'self'; frame-ancestors 'none'; base-uri 'none';
  form-action 'self'` (`api.AppPolicy()`). Inline styles are allowed,
  since the component primitives insert style elements and a style
  cannot run code; inline script is not (the theme's first-paint script
  is the file `/theme.js`). The built page holds
  `<meta name="gray-account" content="" />` once; when the request
  carries a valid account cookie (section 6.2) the server writes the
  account's tag into its `content`, HTML-escaped, with a `Content-Length`
  of its own, and leaves it empty otherwise. That reads no database and
  calls no identity, so the page is answered at once while the database
  wakes; it stays `no-store`, so no cache keeps a page with a tag in it.
  A build without the element exactly once is served as it is.
- **Files,** from an `os.Root`, so no path, symlink or dot segment leaves
  the directory, and only with an extension in `fileTypes`, each with an
  explicit `Content-Type` (the image has no system table): `.js`, `.css`,
  `.woff2`, `.svg`, `.png`, `.ico`, `.webmanifest`, `.txt`. `.html` and
  `.map` are never served as files. Files under `/assets/`, whose names
  Vite hashes, are `public, max-age=31536000, immutable`; the others (the
  manifest, the icons, `theme.js`) `no-cache`. `/assets` without a slash
  is the assets directory, never the page. `Range` and the conditional
  headers that would answer 412 or 416 in plain text are dropped, so
  every error stays the envelope; `If-Modified-Since` still answers 304.
- **Everything else** is the JSON `NOT_FOUND`: a method other than `GET`
  or `HEAD`, a missing asset, a file of another extension, a directory
  (none is listed), and every path when `WEB_DIST` is missing or has no
  `index.html`, as in tests and under `go run`; the server logs that at
  start-up and serves the API as before.

Every response from the fallback passes through the same outer
middleware (security headers, request id, log), and every one but the
page keeps the API's policy. `TestServerPathsNeverFallThrough` and
`TestWhatIsNeverServed` pin the fallback; `TestSmokeTestKnowsTheAppPolicy`
holds `scripts/smoke-image.sh`'s copy of the policy to the server's, and
the image's smoke test fetches the page (with its empty `gray-account`
element), an asset, a missing asset, a client address, the manifest and
an API path.

## 8. Repeats and overdue behaviour

All date arithmetic is pure code in `internal/rules`, given the rule, the
current due date and today. "Today" is always read from the database in the
user's timezone, the same expression the views use, so Go and SQL can never
disagree about the date.

### 8.1 Rules

- Stored as an iCalendar `RRULE` value without `DTSTART`; the task's due
  date is the anchor. Parsed with an existing Go library
  (`github.com/teambition/rrule-go`), not our own.
- Accepted *(my call)*: `FREQ` of `DAILY`, `WEEKLY`, `MONTHLY` or `YEARLY`
  with `INTERVAL`, `BYDAY`, `BYMONTHDAY`, `BYMONTH`, `BYSETPOS` and `UNTIL`.
  Rejected with a validation error: sub-daily frequencies, and `COUNT`
  (because the anchor moves on every completion, a count would restart; an
  end date does the same job).
- `WKST` (the week's first day) is also accepted and honoured. A leading
  `RRULE:` is refused with a message saying to leave it off. `UNTIL` must
  fall between 1900 and 2200, `INTERVAL` is at most 1,000, a rule is at
  most 500 bytes, and a list may not repeat a value.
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
- **Concurrency.** Every action locks the task's row first and reads its
  latest event only after the lock. A request may name the
  `occurrence_date` it means to complete or skip; one that is not the
  current due date, like completing a completed task, is refused and
  changes nothing, so a request sent twice completes one occurrence. So is
  a completion that would leave the due date where the task's last
  completion, with no edit since, put it: a `from_completion` task, which
  re-anchors at today, completed twice in one day without
  `occurrence_date`.
- **The event-order guard.** An event's `occurred_at` is the time its
  transaction began (`now()`), not the time it committed. A request that
  began first and waited on the lock would otherwise log an event that
  sorts before the one it waited for, and a reopen would undo the wrong
  completion. So complete, skip and reopen refuse a task that already has
  an event stamped at or after their own transaction's start ("The task has
  changed since this request began; try again" for reopen), and
  roll-forward leaves such a task alone. If the database clock stepped
  backwards, actions on recently changed tasks would be refused for the
  size of the step.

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
  - When the most recent event is a completion and the task was changed
    after it, by an edit or a move (its `updated_at` differs from the
    completion's `occurred_at`), reopen is refused with `CONFLICT` (409):
    "This task was edited after it was completed; reopen is no longer
    possible". Restoring the old due date would undo the edit silently. A
    task created already completed, with no completion event, reopens as
    before.

### 8.4 Rolling forward

`ops.RollOverdue(user)` finds the user's incomplete `bump_next` tasks whose
due date is before today, sets each due date to the first occurrence on its
schedule that is **today or later**, and logs one `skipped` event per task
(not one per missed occurrence), marked `rolled_forward` (migration 0015),
so that a task's track record counts it missed, never skipped by the
person. If the rule has no such occurrence, the
task is left as it is. It locks only the rows it moves (`FOR UPDATE SKIP
LOCKED`, re-checking each task's old due date) and is safe to run
concurrently and repeatedly. The list and single-task read operations call
it first, the list in a short transaction of its own that commits before
the filter runs (section 9.3). Nothing calls it on a timer: nothing the
server does on its own may touch the database (section 12).

Its work is bounded, so that one request cannot do unbounded work:

- It moves at most 200 tasks and looks at most at 1,000, read 200 at a
  time. A task it looks at and cannot move counts towards the 1,000 only.
- Tasks whose rule has ended (its `UNTIL` is before today) are not selected
  at all.
- Candidates come most recently overdue first (`due_date DESC`, then id),
  so a handful of long-stuck tasks cannot keep a newly overdue one from
  moving.
- Searching the rules has a time budget of 100 ms per roll, checked before
  each search but the first, so every roll makes progress; when it runs
  out, the moves found so far are applied and the rest wait for the next
  roll. Only the searches count against it, not the database's time,
  which the caps above bound: counting the database's time too, a busy CI
  runner's first page took over 100 ms, and each roll moved one task of
  205.
- Each search jumps the rule's anchor forward by whole periods before it
  walks, so its work does not grow with how long the task has been
  overdue, and it reads at most 20,000 occurrences (about 55 years of a
  daily rule), a backstop that, if reached, leaves the task where it is.
  Validation keeps repeating tasks within 50 years of today (section 7.3).

## 9. Filters

### 9.1 What a filter is

One SQL boolean expression over the columns of `api.tasks`. The same
mechanism serves the default list, ad-hoc `where` parameters and saved
filters.

### 9.2 Validation (`internal/filter`)

Input is at most 2,000 bytes. It is parsed as the `WHERE` clause of a
`SELECT`; the result must be exactly one statement of exactly that shape.
The tree may be at most 50 deep and have at most 500 nodes *(my call)*. The
tree is then walked, and **anything not on the allowlist is refused**: no
blocklist. The allowlist is data, in `internal/filter/allowlist.go`, apart
from the walker. A kind of node, a field set on a node, an operator, a
function, a cast's type or a keyword that it does not name is refused,
including anything a later version of the parser adds, and a node the
walker did not examine fails a count against the parser's own walk.

**Allowed:**

- **Columns:** the 14 columns of `api.tasks`, unqualified. Not a system
  column, not the row itself.
- **Constants:** integers, decimals of at most 40 characters and with no
  exponent (`1e131071` would be a number of 131,072 digits; a quoted number
  with an exponent is refused too, since Postgres may read it as one),
  strings, booleans and `NULL`.
- **Logic and comparisons:** `AND`, `OR`, `NOT`, `IS [NOT] NULL`,
  `IS [NOT] TRUE/FALSE`, `CASE`, `COALESCE`, `NULLIF`, `GREATEST`, `LEAST`,
  `IS [NOT] DISTINCT FROM`, `[NOT] IN (list)` and `[NOT] BETWEEN`.
- **Operators,** each written alone, never as `OPERATOR(...)`: comparison
  (`= <> < <= > >=`), arithmetic (`+ - * / %`, and prefix `+ -`), `||` on
  text, `LIKE` and `ILIKE` and their negations, and the array operators
  `@>`, `<@` and `&&`; `ANY`, `ALL` and `SOME` with the comparisons only.
- **Casts,** with no type modifier, to `date`, `time`, `timestamp`,
  `timestamptz`, `interval`, `text`, `integer`, `bigint`, `numeric`,
  `boolean`, and `text[]`.
- **Date keywords:** `CURRENT_DATE`, and `CURRENT_TIME`,
  `CURRENT_TIMESTAMP`, `LOCALTIME` and `LOCALTIMESTAMP`, each with an
  optional precision from 0 to 6.
- **Functions,** unqualified, with positional arguments and no `OVER`,
  `FILTER`, `DISTINCT`, `ORDER BY`, `WITHIN GROUP`, `VARIADIC` or `(*)`:
  `now`, `date_trunc`, `date_part`, `extract`, `age`, `make_date`,
  `make_interval`, `to_char`, `lower`, `upper`, `length`, `char_length`,
  `btrim`, `ltrim`, `rtrim`, `substring`, `substr`, `left`, `right`,
  `position`, `strpos`, `starts_with`, `abs`, `round`, `ceil`, `floor`,
  `array_length`, `cardinality` and `array_position`, and the SQL forms
  `EXTRACT`, `TRIM`, `SUBSTRING` and `POSITION`. Each function's argument
  lists are fixed, which pins which of Postgres's functions of that name it
  can reach.

**Narrowed,** so that no single call is costly. Without these narrowings,
accepted filters ran for up to 26 seconds and took up to 2.8 GB in one
call (nested `to_char` with a computed format, `trim` with a computed set,
arrays cast from text), and a 912-byte nested `IN` ran the database out of
memory:

- An argument that would make a call costly must be a constant of bounded
  size: a `LIKE` or `ILIKE` pattern, and the text `position` and `strpos`
  look for, at most 128 bytes, with no `ESCAPE`; `to_char`'s format at most
  64 bytes; the characters `btrim`, `ltrim` and `rtrim` remove at most 16
  bytes; the counts and positions of `left`, `right`, `substr` and
  `substring` integers from −100,000 to 100,000; `round`'s places from −100
  to 100; each argument of `make_interval` a number of at most 1,000,000;
  the field of `date_trunc`, `date_part` and `EXTRACT` a constant from a
  fixed list.
- Arrays come only from the column `labels` or from constants: `ARRAY[...]`
  of constants, a string constant cast to `text[]`, and subscripts only on
  `labels` by an integer constant. An array operator joins `labels` and a
  constant array, or two constants; `ANY` and `ALL` take one of those; and
  `array_length`, `cardinality` and `array_position` take `labels` only. An
  array may not be cast to a scalar, joined with `||`, or used where a
  scalar belongs. An untyped string beside `labels` in an array operator, as
  in `labels @> '{a}'`, is accepted and rebuilt with an explicit
  `::text[]` cast.
- A cast to `numeric` may not take text a user wrote (a title, a
  description, a label, or text a function made of them), since numeric
  reads an exponent.
- The items of `IN (...)` must be literal constants, a literal cast to a
  scalar type other than `interval`, or date keywords, alone or plus or
  minus an integer constant; neither side may be an array; and `IN` on a
  `time` or an `interval` must be provably a single `= ANY` (below). The
  left side of `BETWEEN` may not contain another `BETWEEN`.
- **Regular expressions are not supported.** The operators `~`, `~*`, `!~`
  and `!~*`, `SIMILAR TO`, `SUBSTRING` with a pattern and the `regexp_`
  functions are all refused, with "regular expressions are not supported;
  use LIKE or ILIKE". A regular expression's time is not linear in its text
  for every pattern, so no bound on the pattern's length bounds its cost,
  and patterns were measured costing hundreds of times what the cost
  model charged; they are deferred until a bound can be derived from the
  filter's text.

**Never allowed, and each has a test:** subqueries and any reference to a
relation (the expression may name columns of `api.tasks` and nothing
else), parameters (`$1`), set-returning functions, schema-qualified names
(only the parser's own `pg_catalog` names for the SQL forms and keyword
types are accepted), `set_config`, `current_setting`, `pg_sleep`, the
advisory-lock functions (a session-level lock would outlive the request on
a pooled connection and could block migrations), `pg_notify`, the
large-object functions, anything reading files or other databases, string
builders that can allocate without bound (`repeat`, `lpad`, `rpad`,
`replace`, `concat`, `format`), and operators that raise to a power or
take a factorial (`^`, `|/`, `||/`, `@`, `!!`). Also refused: `COLLATE`,
`ROW(...)`, named arguments, `AT TIME ZONE`, `BETWEEN SYMMETRIC`,
`IS UNKNOWN`, array slices, and the spelling `'t'::boolean`, which the
rebuild would change.

**Why cost is bounded before the filter runs.** Postgres checks for the
statement timeout between rows, and inside a row's `WHERE` expression only
where it runs a plan of its own (the subquery behind `labels`), not inside
`LIKE`, a text search, case mapping or the other functions listed. It also
frees what a row's expression allocates only when the row is done. So the
unit that cannot be interrupted is one row's whole `WHERE` expression, and
its time and memory must be bounded from the filter's text alone.

**The cost model** (`internal/filter/cost.go`). For every node, Parse
bounds from the tree two figures: its **size**, the most bytes its value
can have, and its **work**, in units, to evaluate it once. A node's work is
its operands' work, each counted once for every time Postgres may evaluate
it, plus its own: the sizes of its inputs times its factor, plus the size
of its result (memory kept until the row is done), plus one. Duplication
multiplies: `IN`'s left side counts once per item unless a single `= ANY`
is proven, and `BETWEEN`'s left side twice; `CASE`, `AND` and `OR` earn no
discount for short-circuiting. A filter whose work is over **`MaxRowWork`,
4,194,304 units**, is refused as too large.

- **The unit** is 5 ns on the reference machine (Postgres 18.7 in Docker
  on an Apple M4, in an ICU database, the costliest collation provider
  measured), so `MaxRowWork` is about 21 ms of a row's expression there and,
  at a unit a byte, at most 4 MB of the memory it allocates.
- **The factors are measured, and kept as data:** each is the worst time
  per input byte measured over ASCII, 2-byte and 4-byte text at the
  server's limits, divided by 5 ns and rounded up. `upper` is 6 and
  `lower` 5; `LIKE` with an m-byte pattern costs (0.94 + 0.65·m) ns a byte,
  17 at 128 bytes; `ILIKE` is `lower`'s factor plus three times `LIKE`'s;
  `strpos` and `position` cost (0.41 + 0.31·m) ns a byte; numeric `*` and
  `/` are charged the product of their operands' digits over 1,024; every
  other operation measured under 5 ns a byte and has a factor of 1.
  Ordering text (`<`, `<=`, `>`, `>=`, `BETWEEN`, `GREATEST`, `LEAST`,
  and the ordering `ANY` and `ALL`) is rebuilt with `COLLATE "C"` on one
  operand, under which Postgres compares with `memcmp`, and is charged as
  a byte comparison, as equality of text is. So a filter orders text in
  byte order, which for UTF-8 is code point order (`'B' < 'a'`), whatever
  the database's collation.
- **Collations.** Under glibc's locales `strcoll` is quadratic on a letter
  followed by characters it ignores: `description < 'A'` took 37 to 40 s
  for one task, past the statement timeout, and nothing interrupted it.
  `COLLATE "C"` keeps a filter's own orderings away from it; the safety
  check's `collation:` rule (section 5.3) keeps the rest bounded. It
  refuses to start on a database whose default collation is not the
  builtin provider's, ICU's, or libc's `C`, `POSIX` or `C.UTF-8`, or with a
  column in `gray` or `api` whose collation is not one of those or is
  nondeterministic (equality is priced as a byte comparison, which only a
  deterministic collation makes it). The database's collation still
  applies where no filter reaches: `gray.tasks_computed` sorts a task's
  labels by name under it, and `upper`, `lower` and `ILIKE` map case under
  it, which is linear. The deployed database, README's local one and
  every test database are created with the builtin provider's `C.UTF-8`.
- **The sizes** come from the server's field limits (section 7.3) at 4
  bytes a character: a description 80,000 bytes, a title 2,000, a project
  name and one label 400, the labels 20,000; a number, date, time, boolean
  or interval and its text 128; a constant its literal's length; `||` the
  sum of its operands; `upper` and `lower` three times their input (the
  most Unicode's case mapping expands); `to_char` 12 bytes per byte of its
  format; `round` 100 digits more, a quotient 1,024.
- **Proven `= ANY`.** Postgres builds `IN` as one `= ANY`, which evaluates
  the left side once, only when the items share a common type with it;
  otherwise it copies the left side once per item. The model proves it
  from static types (the left side's type known and every item untyped or
  of that type, or all of them integers and numerics), and charges a copy
  per item when it cannot. Counting nodes alone does not catch this: a
  649-byte filter whose `IN` items had no common type took about 2 seconds
  and 390 MB per row.
- **Measured:** the worst filter the model accepts took 4.07 ms and 1.4 MB
  per row, about a quarter of its bound. The largest ordinary filter, four
  `lower(description) LIKE '%x%'` terms joined by `OR`, uses 92% of the
  budget.

**Secondary caps,** a simpler second line that does not depend on the
model: a filter may name `description` at most 4 times, `title` 8, `labels`
8 and `project` 32; and the tree may have at most 2,000 nodes once each
operand Postgres copies is counted once per copy (`IN`'s left side per
item, `BETWEEN`'s twice, a simple `CASE`'s test per `WHEN`). The plan
itself is bounded too, at 40,000 nodes (about 7 ms to plan and start on the
reference machine, work Postgres does before it reads the first row),
counting each column the filter names once at its weight, what its first
reference adds to the plan behind the fence in `api.tasks` (migration
0011), measured in an empty database and three seeded shapes, with
statistics and without, plus a quarter (`labels` 115, `is_overdue` 159,
`is_ready` 37, `due_date` 20, `project` 8, `is_recurring` 4, every other
column 3; `TestColumnsMatchTheView` measures them from the migrated view),
and every reference and copy at 3; plus what Postgres adds that the tree
lacks (3 nodes for each `WHEN` of a simple `CASE`, 1 for a missing `ELSE`,
2 for a date keyword, and 32 for a gating `Result` above the fence). Behind
the fence a column is computed once a row however often the filter names
it, so no filter within the 2,000-node expanded budget counts more than
8,357, and the plan budget refuses nothing while the fence stands; it
stays as the stated bound, which would bind again if the expanded budget
rose past about 9,900 nodes, the weights grew, or the fence went.

**What the bounds rest on.** The model's sizes are the field limits of
section 7.3, which the server enforces on every write and the database
enforces too (migration 0008: length `CHECK`s on the title, the
description and project and label names, and a trigger for 50 live labels
a task), so data written by other means cannot void the bound;
`TestFieldLimitsAgree` fails if the database's limits, the server's and
the model's sizes disagree. Any function or operator added to the
allowlist must be free of side effects, have a measured cost factor and a
bound on its result's size, and take as a bounded constant any argument
that would make it costly.

The SQL that runs is **rebuilt from the validated tree**, never the user's
text. The rebuilt SQL must parse back to the same tree, and is refused if
it is longer than 2,000 bytes.

**Other users' rows.** A policy that calls a function for each row read,
whose selectivity the planner cannot estimate, lets a plan read every
user's tasks, evaluate a filter's cheap, leakproof parts on them before
the policy (a cost that scales with everyone's tasks, and a timing
signal), and build labels slowly, about 0.4 ms per task for each
reference to `labels`. So the policies compare `project_id = ANY
((SELECT gray.member_project_ids())::uuid[])`, an array computed once a
statement that can be an index condition (migration 0011); every request
transaction runs with sequential scans off (5.2); `api.tasks` reads
`gray.tasks_computed` behind a fence, `OFFSET 0`, so a filter's
expressions run only on rows the policies passed, whatever the plan; and
`gray.tasks_computed` looks each link's label up by key. A filter reads
none of another user's rows in the measured shapes, and its time depends
on the caller's data alone; the fence's cost is that every filter reads
all of the caller's tasks, however selective it is: about 1 ms per 1,000
of them without statistics, as the membership design measured it.
`TestRequestsReadOnlyTheCallersRows` holds it, one database per shape, in
both statistics states, and `TestEveryStatementReadsOnlyTheCallersRows`
holds every request's statements in small databases. The bounds above
hold for each row the filter is evaluated on, and the statement timeout
bounds the whole. The view's own sort of a task's labels, by name, runs
under the database's collation, not `COLLATE "C"`; the `collation:` rule
(section 5.3) keeps that collation one whose comparisons are bounded.

Short ids and task references do not share the whole-table cost either
(migration 0009). A task's short id comes from its nearest neighbours in
id order among the tasks the caller can see, deleted ones included, and a
reference matches a range of ids among the same tasks. Both read
`gray.tasks` one of the caller's projects at a time, through the index on
`(project_id, id)`, with bounds written as row comparisons with the
project, which only that index can serve: one index descent per project
for each neighbour, and one range per project for a reference. So the
rows they read, and the short ids they give, depend on the caller's tasks
alone and never on another user's, and their cost grows with the number
of the caller's projects. Matching a prefix along the primary key would
read other users' tasks too, and every task route's time would grow with
every user's tasks. A list finds its page's short ids by one window
(`lag` and `lead` in id order; migration 0011) over the caller's tasks,
read project by project by equality on `project_id`, which costs the
caller's task count once a list rather than two descents per project for
each row of the page; that read has no bound on the id, and reaches the
index only because sequential scans are off (5.2). A get and a resolve
keep the probes.

### 9.3 Execution

A task list is three steps, so that it never waits while holding a
database connection (lists that waited for their turn holding connections
let one user's burst of them stall everyone else's requests for 19 to 40
seconds):

1. A short `WithUser` transaction rolls the user's tasks forward (section
   8.4), looks up and parses a saved filter, checks `project_id`, and
   commits.
2. The filter takes its turn from a limiter, with no connection held: one
   filter at a time per user and four at a time per process. A list that
   does not get its turn within 2 seconds is refused with `BUSY` (429,
   `Retry-After: 1`). The default list takes a turn like any other. Since
   one row's expression cannot be interrupted (9.2), the limiter bounds
   how many such calls run at once.
3. A second `WithUser` transaction runs the filter inside a savepoint, and
   gives the turn back as soon as the database has finished with it:
   1. `SET LOCAL jit = off`, first, so that none of the statements after
      it is compiled either, then `SET LOCAL enable_seqscan = off`, so that
      the filter reads `gray.tasks` through an index whatever the
      transaction set (both repeat what the transaction's first statement
      set, 5.2, so that the filter's settings are whole in themselves);
      set the statement timeout to 2 seconds *(my call)*, with
      `set_config`, so that a test of another limit can give a filter
      more time; set the
      transaction's `TimeZone` to the user's timezone, so
      `CURRENT_DATE` and `now()::date` mean the user's day; and `SET LOCAL
      search_path = pg_catalog, pg_temp`, because the allowlist checks
      names but Postgres resolves functions, operators and types through
      the search path.
   2. `SET LOCAL ROLE gray_filter`.
   3. `SELECT id FROM api.tasks WHERE (<rebuilt expression>)`, with the
      view schema-qualified, through the extended protocol so it is one
      statement, refusing with a validation error if more than 50,000 ids
      come back *(my call)*. The server bounds these statements at 3
      seconds from its own side too; under load that bound can end the
      filter before its statement timeout does, and either way the
      filter has run out of time and the answer is the same ("took too
      long", section 9.4).
   4. Roll back to the savepoint, which restores the role and every
      setting above at once. It runs even when the request has ended, bounded
      at 5 seconds; if it fails, the whole transaction is rolled back.
   5. As `gray_app`, choose the page from the ids and the sort keys alone,
      applying the optional `project_id`, then the sort, then `limit` and
      `offset`; then read the page's tasks from `gray.tasks_computed` by
      id, in the same statement, so that labels are built for the page
      alone, and find their short ids (9.2).

Project scoping, sorting and paging happen last because `api.tasks`
deliberately has no project id, and limiting before them would drop tasks.
The request's own deadline (section 5.3) bounds all of it.

**JIT is off in every transaction (5.2), and again for filters.** Postgres
compiles a large plan before it reads the first row, and the statement
timeout is checked only once the compiler returns: an accepted filter of
under 2,000 bytes, naming `is_overdue` 160 times, compiled for 10.6 to
18.5 seconds with JIT on, against 0.13 s with it off (before the fence),
and no bound on the plan's size that ordinary filters fit under kept
compilation short.

### 9.4 Errors

- A filter that is refused is a `VALIDATION_ERROR` "Invalid filter" with
  `fields.where` holding the reason and, when known, ` (at position N)`,
  in characters. A refusal names the construct ("function `pg_sleep` is
  not allowed"), quotes at most the last part of a name, and is at most
  300 bytes; it never echoes the filter. `POST /filters/validate` answers
  `valid`, or the error's `kind` (`syntax`, `not_allowed`, `too_large`, or
  `internal` for a failure of the parser itself), message and position.
- **Postgres's message is never relayed,** for any error: it can quote any
  amount of the data the filter read (a cast of a description to `numeric`
  printed the whole 80 KB description back). A filter's own errors while
  running are the data exceptions (class 22), the program limits (class 54),
  `0A000`, and five type errors of class 42 that only running the filter
  finds (`42883`, `42804`, `42846`, `42725`, `42P18`). Each gets a fixed
  message of the server's, chosen by SQLSTATE, as a `VALIDATION_ERROR` on
  `where`, or on `filter_id` naming the saved filter. A timeout is "took
  too long", and more than 50,000 matches "matches too many tasks".
- Every other SQLSTATE, `42501` and the rest of class 42 included, means
  the schema or the server is not what the parser expects: it is the
  server's error, `DATABASE_ERROR`, logged at most once a second with its
  SQLSTATE and routine and never its message. For the default list any
  filter error is the server's, except a timeout or more than 50,000
  matches: the size of the caller's own tasks, answered with a
  `VALIDATION_ERROR` that has no `fields`, since the caller gave no filter,
  and says to narrow the list with `where` or `project_id`.

### 9.5 Saved filters

A saved filter is a name and the user's original expression text, owned by
one user. It is validated when saved and **again on every run**, because the
allowlist may change. `POST /filters/validate` checks an expression without
saving it.

## 10. Schema changes in this project

Each is a new migration with the same standing rules as project 1 (RLS
enabled and forced, policies, column-level grants, isolation tests, the
safety check still passing). Items 1 to 12 are migration
`0006_server_schema`, item 13 is `0007_completed_at_check`, items 14 and
15 are `0008_field_limits`, item 16 is `0009_task_neighbour_index`, item
17 is `0010_user_username`, item 18 is `0011_membership_array`, item
19 is `0012_label_names` and item 20 is `0014_label_names_ignore_case`.

1. **`gray.filters`:** `user_id`, `name`, `where_clause`, `position`; unique
   live name per user; visible and writable only by its owner.
2. **`task_events.kind`** gains `reopened`.
3. **Moving labelled tasks** (schema design, section 6.6): replace the
   composite foreign key from `task_labels` to `labels` with a plain key on
   `label_id` plus a trigger that requires a **live** `task_labels` row's
   label to be in the row's project. Soft-deleted rows do not pin a task to
   its old project; a live label still blocks a move, which is why the move
   operation retires the task's live label links first.
4. **Who-did-it columns:** the insert policies on `tasks`, `comments`,
   `task_events` and the functions that create projects require
   `created_by`, `author_id` and `actor_id` to be the current user, so the
   server cannot attribute a row to someone else.
5. **`gray.ensure_user`** looks the user up by `idp_user_id` first and
   inserts only on a miss (keeping `ON CONFLICT` for the race), so the
   timezone trigger does not fire for returning users.
6. **`gray.tasks_computed`** gains `label_ids uuid[]`, in the same order as
   `labels`. `api.tasks` does not.
7. **Hardening** *(my call)*: revoke the default `TEMPORARY` privilege on
   the database from `PUBLIC`, so no weak role can create temporary objects
   that shadow names.
8. **Bounds:** `tasks.ready_lead_days` between 0 and 3,660, and
   `due_date` and `ready_date` between 1900-01-01 and 2200-12-31. Without
   them one task with an absurd lead or date makes the views' date
   arithmetic raise "date out of range" for every read.
9. **Column-level `INSERT` grants:** revoke table-wide `INSERT` from
    `gray_app` and grant it per column, excluding `id`, `created_at`,
    `updated_at` and `deleted_at` on every table, so a server bug cannot
    choose a row's id or backdate it. This goes with item 4.
10. **`task_labels` unique index:** the live unique index becomes
    `(project_id, task_id, label_id)`, so an insert cannot reveal whether
    another user's task carries a label. (Item 18 leads it with
    `task_id`, keeping the same columns.)
11. **`due_time` needs `due_date`:** `CHECK (due_time IS NULL OR due_date
    IS NOT NULL)` on `gray.tasks`.
12. **Tidy:** revoke `EXECUTE` on `gray.current_user_id` and
   `gray.is_project_member` from `gray_views`, which never calls them
   (functions in views and policies run as the caller). (Item 18 drops
   `is_project_member`; its replacement is not granted to `gray_views`
   either.)
13. **`completed_at` lower bound:** `CHECK (completed_at >= TIMESTAMPTZ
    '1900-01-01 00:00:00+00')` on `gray.tasks`, the bound the server
    already applies to a task created completed, so that a row written by
    other means cannot carry a timestamp centuries away.
14. **Field limits in the database:** `CHECK`s that a task's title is at
    most 500 characters and its description at most 20,000
    (`tasks_title_length`, `tasks_description_length`), and a
    project's and a label's name at most 100 (`projects_name_length`,
    `labels_name_length`), counted as `char_length`. The filter's cost
    bound rests on these sizes (section 9.2), so no write path may exceed
    them.
15. **At most 50 live labels on a task**, which a `CHECK` cannot count:
    the trigger `check_task_label_count` on `task_labels`, raising 23514
    as `task_labels_max_per_task` when a row becomes a live link of a task
    that has 50. It first locks the task's row `FOR NO KEY UPDATE`, so two
    writers adding links at once count each other's. The lock is safe at
    `READ COMMITTED` only, the level of every server transaction: there
    the second writer's count is a new statement that sees the first's
    links, where at `REPEATABLE READ` it reads the transaction's snapshot
    and could miss them. It
    runs as the writer, under row-level security, and is not `SECURITY
    DEFINER`; like the other trigger functions it holds no `EXECUTE`
    grant, which Postgres does not check when a trigger fires.
    `TestFieldLimitsAgree` (`internal/dbtest`) holds items 14 and 15, the
    Go limits and the cost model's sizes to one another.
16. **An index on `tasks (project_id, id)`**, replacing the one on
    `project_id`, for short ids and task references (section 9.2).
17. **`users.username`**, identity's username (section 6.1): nullable,
    1 to 100 characters (`users_username_length`), and `UPDATE` granted to
    `gray_app` on that column only.
18. **Membership as an array** (the membership design,
    `2026-12-03-membership-performance-design.md`):
    `gray.member_project_ids()`, a `SECURITY DEFINER` function returning
    the current user's live memberships as a `uuid[]` (`'{}'` with none),
    executable by `gray_app` and `gray_filter` only, replaces
    `gray.is_project_member` in all 17 policies that tested membership,
    which test `X = ANY ((SELECT gray.member_project_ids())::uuid[])`,
    and `is_project_member` is dropped; the live unique index on
    `task_labels` becomes `(task_id, project_id, label_id)`; `api.tasks`
    reads `gray.tasks_computed` behind an `OFFSET 0` fence, with the same
    columns; and `gray.tasks_computed` looks a task's labels up one link at
    a time, by key. The migration locks its seven tables first, all at
    once or none, asking with `NOWAIT` every 50 ms for up to 30 seconds; a
    migration that fails on a lock (55P03, 40P01) is recorded at the
    previous version again, not dirty, so that the next run starts it over.
19. **Label names that look like dates** (the owner's decision for typed
    task entry, where `+name` is a label and `+3d` a date):
    `labels_name_not_a_date_shortcut`, `CHECK (deleted_at IS NOT NULL OR
    name !~ '^[0123456789]+[dDwWmMyY]$')` on `gray.labels`. Any number of
    digits, not only the shortcut's 1 to 4. The bracket expressions list
    literal characters and `~` is case-sensitive, so the rule depends on no
    collation. Live labels only: Postgres checks a `CHECK` against every
    updated row, whatever columns the `UPDATE` sets, so a rule on every row
    would refuse the soft-delete of a label that broke it. Added validated:
    a live label already so named makes the migration fail, applying
    nothing but leaving version 12 recorded as dirty, so the runbook's
    pre-flight query comes first. It locks `gray.labels` with item 18's
    loop. `TestLabelNameRuleAgrees` holds Go's rule and this one to the
    same verdicts.
20. **Label names ignore case** (the owner's decision for typed task
    entry, which matches `+name` ignoring case): the unique index
    `labels_project_id_folded_name_live_key` on `(project_id, folded
    name) WHERE deleted_at IS NULL` replaces 0002's exact one. The folded
    name is typed entry's key in SQL, never looser (schema design 6.6).
    `store` reads the label that has the name first, by the index's own
    expression, and `ops` refuses with 400 `VALIDATION_ERROR` on the field
    `name`, `a label named "urgent" already exists in this project`, the
    existing label as it is spelled; the index's own refusal, which only a
    request racing another reaches, is the same field without the name.
    A label may take its own name in another case; a deleted label's
    name is free. A database whose live labels already clash fails the
    migration, which renames nothing, leaving version 14 recorded as
    dirty, so the runbook's pre-flight query comes first. It locks
    `gray.labels` with item 18's loop.

## 11. Configuration

`internal/config` reads these once at start-up, except `SHUTDOWN_DELAY`,
which `serve` reads itself, and `DATABASE_URL_FILE`, which only `migrate`
reads.

| Variable | Notes |
|---|---|
| `DATABASE_URL` | Required. The `gray_app` connection; never the owner's. Secret |
| `DATABASE_MAX_CONNS` | The pool's size, 8 to 1,000, default 12. Four filters may each hold a connection at once (section 9.3), so the minimum leaves four for everything else |
| `IDP_BASE_URL` | Required. Identity for server-to-server calls |
| `IDP_PUBLIC_URL` | Required. Identity as browsers see it; the expected issuer |
| `IDP_AUDIENCE` | Required. The session tokens' audience, an `https` URI: `https://app.graytasks.com` in production, `https://staging.graytasks.com` in staging |
| `IDP_CLIENT_ID`, `IDP_CLIENT_SECRET` | Browser sign-in fails without them; the server still starts. The secret also keys the cookie seals (section 6.2). Secret |
| `APP_BASE_URL` | Required. This app's public origin, with no path: OAuth redirect, cross-site check; `https` makes cookies `Secure` and `__Host-` |
| `API_RESOURCE_URL` | The audience of bearer tokens; without it bearer requests answer 503 |
| `CLI_CLIENT_ID` | The command-line client's id at identity, which `GET /api/v1/config` gives to anyone. Not secret |
| `ALLOWED_USER_IDS` | Comma-separated identity user ids (`sub`). Empty means open sign-in. A malformed or repeated id stops the server at start |
| `ENV` | Default `local`. Reported by `GET /api/v1/config`; `prod` or `production` makes cookies `Secure` |
| `LOG_LEVEL` | `debug`, `info` (the default), `warn` or `error` |
| `PORT`, `HOST` | Default `3000` and every interface |
| `WEB_DIST` | Default `./web/dist`. The built web app, served by the router's fallback (section 7.5); `/app/web` in the image (`ENV WEB_DIST` in the `Dockerfile`). Missing, or without `index.html`, the server logs it at start-up and answers every app path with the JSON 404 |
| `SHUTDOWN_DELAY` | `serve` only. How long the server keeps serving after SIGTERM, before it stops accepting connections (section 5.3): a Go duration from `0s` to `1m`, default `5s` |
| `SENTRY_DSN`, `SENTRY_DSN_FILE` | Where feedback and error reports go, Sentry's DSN, or a file holding it (one trailing newline dropped), read once at start-up; at most one may be set. Neither, an unreadable file or a DSN that does not parse turns reporting off, and the server starts as before (feedback and errors design, 3.3). The DSN is secret |
| `DATABASE_URL_FILE` | `migrate` only. A file holding the owner's connection string, read once with one trailing newline dropped, as a mounted secret provides it; exactly one of it and `DATABASE_URL` may be set |

A missing required variable, or a malformed one, stops the server at start
with every problem listed at once, and no error quotes a secret. There is
no `.env` loading.

## 12. Keeping the deferred features easy

| Deferred | What keeps it easy |
|---|---|
| Sharing | RLS is membership-based already; adding members is new operations and one policy change for seeing co-members |
| Todoist import | Ordinary create operations; `completed_at` can be supplied |
| Notifications | The append-only event log |

Two of section 2's non-goals are built, each as the layer this section
foresaw: the MCP server (`2026-12-05-mcp-server-design.md`) is a second
thin caller of `ops`, behind a bearer gate of its own; typed entry
(`2026-12-04-typed-entry-design.md`) reads dates and repeats from a task's
text in the CLI and the web app, in front of the API's structured fields.
A background job rolling tasks forward is no longer deferred but ruled
out: nothing the server does on its own, on a timer or at idle, may touch
the database (`k8s/CLAUDE.md`), so overdue tasks roll forward when a
request of their owner's reads them (section 8.4).

## 13. Tests

Real Postgres through `testdb`, as `gray_app`; no mocks of the database.

- **`rules`:** table tests of next-occurrence for every repeat mode,
  including month ends, leap days, `UNTIL`, and each rejected rule form;
  and every shape of rule accepted, through each public function, against
  a naive reading that walks the calendar a day at a time, fuzzed too.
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
- **Plans:** `TestRequestsReadOnlyTheCallersRows` builds one database per
  shape (a two-project caller beside another
  user's 14,000 tasks in one project or over 200, and beside a few) and
  statistics state, and checks, for the list, a get, a resolve,
  roll-forward's read and eight filters, through the store's own
  functions, the rows each reads, that it reads no table of `gray` by a
  sequential scan or along an index without its leading column, where a
  filter's expressions sit (on the fence or above it, under a forced scan
  too), that the membership function runs once a statement, and, in the
  shapes that tempt a scan, a control that scans without the setting.
  `TestListReadsOnlyTheCallersTasks` does the same for the list's window
  beside a one-project caller; `TestListMatchesTheOldList` holds the list
  to its earlier statement, and `TestListBuildsLabelsForThePageOnly` its
  label sub-plans to the page; `TestPoliciesTestMembershipByArray`,
  `TestMemberProjectIDs`, `TestFilterRoleFailsClosed` and
  `TestAPITasksIsFenced` hold the schema. Measurements made by hand carry
  the `measure` build tag.
- **Every statement:** `TestEveryStatementReadsOnlyTheCallersRows` records
  every statement of 27 kinds of request, the writes included, in 40 small
  databases in each statistics state, replays them with `EXPLAIN
  (ANALYZE)`, and requires every scan of a table of `gray` to be an index
  scan bounded by an equality on its index's leading column.
  `TestColumnsMatchTheView` measures the plan model's weights in an empty
  database and three seeded shapes in both statistics states, and checks a
  second reference, copies, and that the model bounds the plan of every
  filter it plans.
- **Migrations:** `TestMigrationsAreOneTransaction` holds every file to one
  transaction, and `TestUpUndoesOnlyALockFailure` the runner to undoing
  the dirty mark of a lock failure alone; migration 0011 is run against
  live requests (`TestMembershipMigrationWaitsOutARequest`,
  `TestMembershipMigrationAndARequestBothComplete`,
  `TestMembershipMigrationGivesUpAndIsRetried`).
- **Generated types:** `cmd/gentypes` is tested against hand-written
  TypeScript for representative types, and CI fails when the committed
  file is stale (`make types-check`). CI also runs the suite under the
  race detector, fuzzes the filter parser and the repeat rules for 30
  seconds each, and runs the parser's and the filter's tests on musl
  (`Go (musl)`).
