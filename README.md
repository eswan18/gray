# Gray Tasks

Task management that fades into the background.

Gray Tasks is an open-source to-do app. Its defining feature is that you
filter your tasks with a real SQL `WHERE` clause, run against a public view
of your tasks, instead of learning a bespoke query language.

This repository holds the database layer (the Postgres schema, its roles
and row-level security policies, a migration runner, a schema safety
check, and the tests that prove one user cannot reach another's data), the
server, with its JSON API, the web app it serves (see "The web app"), what
deploys them: the image, its Cloud Build configurations and the Kubernetes
manifests (see "Deploying"), and `gray`, the command-line client (see "The
command-line client").

## Layout

- `api/` is the Go module `github.com/eswan18/gray/api`.
  - `cmd/gray-server/` is the server binary, with two subcommands: `serve`
    runs the API, and `migrate` applies the migrations.
  - `cmd/gentypes/` writes the web app's TypeScript types from the Go wire
    types (see "Generated TypeScript types").
  - `cmd/gray/` is the command-line client, a second binary in the same
    module, built from `internal/cli/` and the packages under it: `prefs`
    (local preferences and where each server's state lives), `client` (the
    API, its errors and its retries), `store` (tokens, in the keychain or a
    private file), `signin` (signing in, and renewing a sign-in under a
    lock), `dates` (date shortcuts and repeat presets), `render` and
    `termtext` (what gray prints, and the one function that cleans text for
    a terminal) and `picker` (the interactive task picker). `fakeapi`,
    `store/storetest`, `signin/signintest`, `picker/pickertest` and
    `internal/golden` exist only for tests. gray links nothing of the
    server's but `wire`, and builds with cgo off.
  - `internal/clitest/` runs gray against the real server, a test database
    and a stub identity service, in-process.
  - `internal/webwire/` holds the types of the web app's own routes, under
    `/api/internal` (not the public API), apart from `wire`, which the
    CLI imports.
  - `internal/webtest/` is the web app's end-to-end suite: the real server
    in-process over a test database and the stub identity, serving the
    built app, driven in a pinned headless Chrome. Test files only.
  - `internal/api/` is the HTTP API: the route table, what each route is
    behind, and one thin handler per operation. `internal/ops/` holds the
    operations, `internal/store/` their SQL, `internal/auth/` sign-in,
    `internal/httpx/` the HTTP plumbing and the error codes,
    `internal/config/` the environment, `internal/db/` the connection pool,
    `internal/filter/` the filter's checks and cost model,
    `internal/filter/pgparse/` the Postgres parser (the only package that
    imports it), `internal/rules/` the repeat rules, and `wire/` the request
    and response types, from which `web/src/api/types.gen.ts` is generated.
    `internal/api/webapp.go` serves the built web app.
  - `internal/mcp/` is the MCP server at `/mcp` (see "The MCP server"): its
    tools, each a thin caller of `internal/ops`, and the only package that
    imports the MCP SDK. `internal/mcptest/` is its end-to-end suite: the
    real server over a test database and the stub identity, driven by the
    SDK's own client. Test files only.
  - `migrations/` holds the SQL migrations, `NNNN_name.up.sql`, which are
    embedded in the binary. There are no down migrations.
  - `internal/migrate/` applies the embedded migrations.
  - `internal/schemacheck/` is the schema safety check: given a database
    connection, it lists every way the schema has become unsafe to serve
    from, such as a table without row-level security, a view whose owner
    could bypass it, or a default collation under which comparing text
    takes time no length bounds. Every view must be either `security_invoker` or owned
    by `gray_views`, a role that cannot bypass row-level security. The
    existing views are owned by `gray_views` and are not `security_invoker`,
    and a view in `api` cannot be `security_invoker`: such a view checks its
    tables against the role reading it, and the role that runs users'
    filters holds no privilege on the tables. The server runs the check at
    start-up and refuses to start if it fails.
  - `internal/testdb/` gives each test its own freshly migrated Postgres
    database.
  - `internal/dbtest/` tests the schema's behaviour: isolation between users,
    privileges, constraints, functions, the views and the filter role.
    `internal/dbtest/nologin/` is a package of its own so that its test
    binary meets a database cluster where the roles do not exist yet.
  - `internal/deploytest/` tests the deployment's files: the Cloud Build
    configurations and the Kubernetes manifests, rendered with `kustomize`
    as ArgoCD and bifrost render them. It is test-only.
- `web/` is the web app: React and TypeScript, built by Vite. `src/api`
  holds the one client every request goes through, its retry rules and
  request cap, the routes and the generated types; `src/features` the
  screens (home, task panel, search, quick add, account, keyboard, phone);
  `src/ui` the shared controls; `src/theme` the tokens and themes;
  `src/lib` dates, drafts, repeat rules and the rest; `public/` the theme
  script, the manifest and the icons. `web/README.md` holds its
  dependency rule.
- `Dockerfile` builds the server's image, with the web app, in three
  stages; `.dockerignore` is an allow-list that sends only `api/` and
  `web/` (without installed packages, builds or secret-shaped files) to
  the build.
- `scripts/smoke-image.sh` is the image's smoke test, and
  `scripts/fetch-chrome.sh` fetches and checks the browser the end-to-end
  suite drives.
- `cloudbuild.yaml` and `cloudbuild-preview.yaml` are the mainline and the
  preview builds Cloud Build runs.
- `k8s/` holds the Kubernetes manifests: `base/` (what every environment
  and every preview shares), the `staging/` and `prod/` overlays, and
  `argocd/` (the Applications and staging's Image Updater, applied by hand).
- `Makefile` has the targets `types`, `types-check`, `repeat-cases`,
  `repeat-cases-check`, `image` and `smoke-image`; for the command-line
  client `cli`, `install`, `uninstall`, `cli-all`, `cli-check` and
  `cli-test`; and for the web app `web-install`, `web-check`,
  `e2e-browser` and `web-e2e`.
- `docs/superpowers/specs/` and `docs/superpowers/plans/` hold the design
  documents and implementation plans. The server's is
  `docs/superpowers/specs/2026-11-30-server-design.md`, the web app's
  `docs/superpowers/specs/2026-12-03-web-design.md`.
  `docs/web-accessible-names.md` lists the roles and names the web app's
  end-to-end suite finds its elements by; `docs/deploy-runbook.md` is the
  owner's runbook.
- `.github/workflows/pr-checks.yml` is continuous integration (see
  "Continuous integration").

## Running the tests

You need Go (the version is in `api/go.mod`), a C compiler, because the
filter parser is a C library built with cgo, and a running Docker daemon.

```sh
cd api
gofmt -l .          # prints nothing when every file is formatted
go vet ./...
go test -count=1 ./...
go test -race -count=1 ./...
go test -count=1 -run '^$' -fuzz '^FuzzParse$' -fuzztime 30s ./internal/filter/
go test -count=1 -run '^$' -fuzz '^FuzzRepeatRule$' -fuzztime 30s ./internal/rules/
```

Each test binary starts one `postgres:18-alpine` container through
Testcontainers, and each test creates its own database in it by running the
real migrations. They run as an owner role that, like Neon's `neondb_owner`,
can create roles and bypass row-level security but is not a superuser: a
superuser would hide ownership and grant mistakes. Where the image has never
been pulled, the binaries `go test` runs at once each pull it, and one's
start can race another's pull; `testdb` then pulls it itself and starts
once more. `docker pull postgres:18-alpine` first avoids the race, as CI
does.

- Always pass `-count=1`. The test cache cannot see the database, so a cached
  pass proves nothing; and `internal/dbtest/nologin` fails by design when it
  runs a second time in the same binary, because it finds the roles already
  created.
- Without Docker, the database tests skip with a message saying so. Set
  `GRAY_REQUIRE_DOCKER=1` to make them fail instead; CI does.
- The manifest tests (`internal/deploytest`) need `kustomize` on your
  `PATH`, at the version CI pins (5.8.2, in
  `.github/workflows/pr-checks.yml`). Without it they skip with a message
  saying so; set `GRAY_REQUIRE_KUSTOMIZE=1` to make them fail instead, as
  CI does. They need no Docker.
- `TestCheckForeignTable` always skips: creating a foreign table needs a
  foreign data wrapper, which only a superuser can create. The tests use a
  superuser only to create the owner role and the test databases. Migrations
  and seeding run as the owner, which cannot create a foreign data wrapper,
  and the behaviour under test runs as `gray_app`, the role the server uses.
- A fuzzer writes any input that fails to its package's `testdata/fuzz/`
  (`api/internal/filter/testdata/fuzz/FuzzParse/`,
  `api/internal/rules/testdata/fuzz/FuzzRepeatRule/`); commit it, once
  fixed, as a seed.
- The command-line client's own tests need neither Docker nor a C compiler:
  from the repository root, `make cli-test` runs them with cgo off, and
  `make cli-check` vets the client for every platform. Its end-to-end tests,
  against the real server, are `internal/clitest`, which needs both. The
  bash completion test needs bash and the `bash-completion` package, and
  skips without them unless `GRAY_REQUIRE_BASH_COMPLETION=1`, as in the
  `CLI` job, which installs the package.
- The web app's tests need Node (the version in `web/.nvmrc`; `nvm use`
  in `web/` picks it). From the root, once, `make web-install` (`npm ci`
  from the lockfile, install scripts off); then `make web-check` runs the
  lint, the format check, the type check, the unit tests, the build and
  the built output's own test, as the `Web checks` job does. `make web-e2e`
  builds the app, fetches the pinned headless Chrome into `bin/chrome/`
  the first time (`make e2e-browser`, which checks its SHA-256), and runs
  the end-to-end suite, `internal/webtest`, against the real server; it
  needs Docker and a C compiler too, and takes about four minutes. `go test
  ./...` runs that suite too when the built app and the browser are there,
  and skips it otherwise, unless `GRAY_REQUIRE_BROWSER=1`.
- The web app's repeat words are a port of the CLI's, held to the Go's
  own output case by case: `make repeat-cases` writes
  `web/src/lib/repeat-cases.gen.json` from the CLI's tests, and `make
  repeat-cases-check` (which `go test ./...` runs too) fails when it is
  stale. Run `make repeat-cases` after changing `internal/cli/dates`.

## Running the server

From `api/`, with the configuration below in the environment:

```sh
go run ./cmd/gray-server serve
```

At start-up the server checks, in order, that the pool is large enough,
that the C thread stack is large enough for the filter parser, that it can
reach the database, and that the schema safety check passes as the role it
connects as. It refuses to start, exiting 1, on any failure, and lists
every problem the safety check found. It never applies migrations. It then
listens on `HOST:PORT`.

On SIGINT or SIGTERM it keeps serving for `SHUTDOWN_DELAY` (5 seconds by
default), so that whatever routes requests to it can stop doing so (it
answers 503 on `GET /api/health` meanwhile); then it stops accepting
connections, waits up to 20 seconds for requests in flight, closes its
database connections and exits 0.

Two routes need no credentials:

- `GET /api/live` answers `200 {"status":"ok"}` whenever the process can
  answer at all; it never touches the database. Use it for every probe and
  every periodic check: the deployment's start-up, liveness and readiness
  probes all ask it.
- `GET /api/health` answers `200 {"status":"ok"}` while the database
  answers, and 503 otherwise or while the server shuts down; it pings the
  database at most once a second however often it is called. Use it by
  hand. Never point a probe, an uptime check or anything else periodic at
  it: each call that pings wakes the database, and calls every few seconds
  keep a database that suspends when idle, as Neon's does, from ever
  suspending.

### Locally

1. Start Postgres 18, for example `docker run --rm -d --name gray-db -e
   POSTGRES_PASSWORD=<a password> -p 5432:5432 postgres:18-alpine`.
2. Create a database the server will accept. Its default collation must
   be one under which comparing text takes time bounded by its length (the
   safety check's `collation:` rule): the image's default, libc's
   `en_US.utf8`, is refused, so the database `postgres` will not do.
   Create one from `template0` with the builtin provider's `C.UTF-8`, which
   sorts text by code point:

   ```sh
   docker exec gray-db psql -U postgres -c \
     "CREATE DATABASE gray TEMPLATE template0 LOCALE_PROVIDER builtin BUILTIN_LOCALE 'C.UTF-8'"
   ```

   ICU, and libc's `C`, `POSIX` or `C.UTF-8`, are accepted too.
3. Apply the migrations as its superuser, `postgres`, as "Applying
   migrations" below describes, to the database `gray` on `localhost:5432`
   with `sslmode=disable`.
4. Give `gray_app` a login and a password, as "The one manual step" below
   describes.
5. Run `serve` with `DATABASE_URL` naming `gray_app` and its password on
   the database `gray`, and the other required variables. For local
   development `APP_BASE_URL` is `http://localhost:3000`; over plain http
   the cookies are neither `Secure` nor `__Host-` prefixed.
   `IDP_BASE_URL`, `IDP_PUBLIC_URL` and `IDP_AUDIENCE` must be set, but
   identity is first called when a request needs it, so the server starts
   and answers its probes and `GET /api/v1/config` without one. Signing in
   needs a running identity with a web client registered for
   `http://localhost:3000/oauth/callback` and a resource for the audience.

Keep every connection string and password out of the repository, and out
of your shell history where you can: files named `.env*` are ignored by
git.

### Configuration

Every variable is read once at start-up. A missing required variable, or a
malformed one, stops the server with every problem listed at once, and no
error quotes a secret. There is no `.env` loading.

| Variable | Required | Default | Notes |
|---|---|---|---|
| `DATABASE_URL` | yes | | The `gray_app` connection string; never the owner's. Secret |
| `DATABASE_MAX_CONNS` | no | `12` | The most database connections the server opens, from 8 to 1000. Up to four filters may each hold one for a few seconds at once, so the pool needs at least four more for everything else. Signed-in requests together hold at most this many less 4, and sign-in's user lookups at most 2, so the health check always finds a connection |
| `IDP_BASE_URL` | yes | | Identity, for server-to-server calls |
| `IDP_PUBLIC_URL` | yes | | Identity as browsers see it; the tokens' expected issuer |
| `IDP_AUDIENCE` | yes | | The audience of the browser's session tokens, an `https` URI in a deployment, such as `https://app.graytasks.com` |
| `IDP_CLIENT_ID`, `IDP_CLIENT_SECRET` | no | | The web app's client at identity. Browser sign-in fails without them; the server still starts. The secret also keys the seals on the refresh and sign-in cookies, so changing it signs everyone out once. The secret is secret |
| `APP_BASE_URL` | yes | | This app's public origin, with no path: the OAuth redirect, and what the cross-site check compares `Origin` with. `https` makes cookies `Secure` and `__Host-` prefixed |
| `API_RESOURCE_URL` | no | | The audience of bearer tokens (the CLI's). Without it bearer requests answer 503 |
| `MCP_RESOURCE_URL` | no | | The MCP server's resource, `APP_BASE_URL` followed by `/mcp`, and the audience of the tokens `/mcp` accepts. Without it, malformed, or on another origin, `/mcp` answers 503 and the rest of the server runs |
| `CLI_CLIENT_ID` | no | | The CLI's client id at identity, which `GET /api/v1/config` gives to anyone so the CLI can start a sign-in. Not secret |
| `ALLOWED_USER_IDS` | no | | Comma-separated identity user ids (`sub`) that may sign in; empty means anyone with an identity account |
| `ENV` | no | `local` | The environment's name, which `GET /api/v1/config` reports; `prod` or `production` makes cookies `Secure` even over plain http |
| `LOG_LEVEL` | no | `info` | `debug`, `info`, `warn` or `error` |
| `HOST`, `PORT` | no | every interface, `3000` | Where to listen |
| `SHUTDOWN_DELAY` | no | `5s` | How long the server keeps serving, not ready, after SIGINT or SIGTERM, before it drains: a Go duration from `0s` to `1m`. The platform's grace period must exceed it plus 20 seconds |
| `WEB_DIST` | no | `./web/dist` | The built web app, which the server serves at `/` (`/app/web` in the image). Missing, or without `index.html`, the server logs it at start-up and answers the app's paths with the JSON 404 |
| `SENTRY_DSN` | no | | Read, but not used yet: Sentry is not wired in. Secret |

`GRAY_REQUIRE_DOCKER`, `GRAY_REQUIRE_KUSTOMIZE`, `GRAY_REQUIRE_BROWSER`
and `GRAY_WEB_DIST` are for the tests only, and `DATABASE_URL_FILE` for
`migrate` only (below).

### The API in brief

The API is JSON under `/api/v1`; the full route table and its rules are in
section 7 of the server design.

- **Callers.** A browser signs in through `/oauth/login` and holds identity's
  tokens in cookies; the CLI sends a bearer token, which needs the scope
  `gray:read` for `GET` and `HEAD` and `gray:write` for everything else.
  Every request but a `GET` or `HEAD` needs `Content-Type:
  application/json`, and a cookie request a same-origin `Origin` or
  `Sec-Fetch-Site` too.
- **Errors** are `{"error":{"code","message","fields"?}}`, with the codes
  `VALIDATION_ERROR` (400, or 405 with `Allow`), `UNAUTHORIZED` (401, or
  403 with a caller), `NOT_FOUND` (404), `CONFLICT` (409), `BUSY` (429),
  `TIMEOUT` (503), `DATABASE_ERROR` (500) and `UNKNOWN_ERROR` (500). `BUSY`
  and `TIMEOUT` carry `Retry-After: 1`: a client, the CLI included, should
  treat both as retryable and send the request again after that second.
  `BUSY` means the caller already has 4 requests, or 4 request bodies, in
  flight (each user may have 4 at once), too many sign-ins are being
  looked up at once, or a task list found no turn for its filter (one
  filter at a time per user); `TIMEOUT` that the request, or one of its
  statements, ran out of time, or that the database did not answer in
  time, as while it wakes from suspension. A row the caller may not see is
  404, exactly as if it did not exist.
- **Strict input.** A body is one JSON object of at most 1 MiB; a member the
  route does not know, a repeated member, or one that matches only ignoring
  case is refused. A query parameter the route does not take, or one given
  twice, is refused too.
- **Output.** Ids are UUID strings, dates `YYYY-MM-DD`, times of day
  `HH:MM`, timestamps RFC 3339 in UTC; every member is present, `null` for
  no value, and lists are `[]`, never `null`. Lists take `limit` (default
  200, at most 1000), `offset`, `sort` and `order`.
- **Me.** `GET /api/v1/me` answers the caller's settings and `username`,
  the identity service's username for the account, which sign-in stores
  from identity's token (`""` when unknown). `PATCH /api/v1/me` changes
  the settings; the username is identity's, and a body naming it is
  refused.
- **Tasks** are named in paths by a reference: the full UUID, or a prefix of
  at least 4 hex digits such as the task's `short_id`.
- **Title search.** `GET /api/v1/tasks?q=...` lists the tasks whose title
  holds `q`, ignoring case: no filter, so no filter turn.
- **Track record.** `GET /api/v1/tasks/{ref}/record` answers how a
  repeating task's occurrences went since its current repeat began (when
  it was made, or when its rule other than an end date, or its repeat
  mode, last changed): `since` and `since_reason` (`created` or
  `repeat_changed`), `last_30_days` and `last_365_days`, each `from` a day
  with `done`, `skipped` and `missed` counts, `recent`, the last 14
  settled occurrences, oldest first, each a `date` and an `outcome`, and
  `last_done`. Skipped is the person's own skip; missed is an occurrence
  that passed with neither a completion nor a skip: moved on by "Moves to
  the next occurrence", expired, or jumped when the task was done late
  under `after_today`. A one-off is a `VALIDATION_ERROR`.
- **The web app's own routes.** `GET /api/internal/home` answers the web
  app's home screen, with each project's count of open tasks and whether
  the account has ever had a task, and
  `GET /api/internal/projects/{id}/home` a project's own. Everything
  under `/api/internal` is the web app's alone, unstable and free to
  change with it: no other client may call it.
- **The MCP server** is at `/mcp`, beside the API, with sign-in of its
  own: see "The MCP server".
- **Filters.** `GET /api/v1/tasks?where=...` takes a SQL `WHERE` clause over
  `api.tasks`, which the server checks against an allowlist and a cost
  model, rebuilds, and runs as a role that can read only the caller's tasks.
  A filter compares text in byte order, which is Unicode code point order,
  whatever the language: `'B' < 'a'`, and `'Z' < 'a' < 'é'`. Regular
  expressions (`~`, `SIMILAR TO`, the `regexp_` functions) are not
  supported; use `LIKE` or `ILIKE`. A filter that runs out of its time is
  a `VALIDATION_ERROR` saying it took too long.

## The web app

Gray's primary interface, served by the server itself at its own address
(`/`), so it uses the browser session sign-in already sets: the Overview,
quick add and its sections (Overdue, Today, and Coming up, which ends in
Beyond, what is ready beyond the next seven days), each with the SQL that
defines it; Today and Upcoming, each a screen of its own; a
screen for each project, the Overview's sections narrowed to it with a
fifth, Later, its labels, and quick add adding to it; a screen for each
saved filter, the server's run of its saved clause; on desktop an icon
rail at the left that opens on hover or the keyboard's focus and can be
kept open (`[`), and on a phone a "Go to" sheet from the screen's name in
the header, each counting what Today, Upcoming and each project hold;
`g` then a key to go to a screen; a Manage screen where projects, their
labels and saved filters are created, renamed and deleted (a project's
own screen renames and deletes it from its ⋮, a saved filter's edits and
deletes it, and a search's clause can be saved as a filter); completion
with undo; a task panel that edits every field, with comments; a menu of
quick actions on every task row (complete, skip, the due date and its
repeat, priority, project, labels, delete), from the row's ⋮, a
right-click, the `.` key, or a finger held on the row on a phone; a task
opened over the list it came
from; search by title or by a raw `WHERE` clause, narrowed to a project
from that project's "Show all"; light and dark themes; keyboard
shortcuts on desktop (`?` lists them); and a phone layout that installs
to the home screen. The design is
`docs/superpowers/specs/2026-12-03-web-design.md`, which also lists what
is not yet verified on a real phone, and its second phase, the rail, the
screens and managing, `docs/superpowers/specs/2026-12-05-web-phase2-design.md`.

Quick add reads a typed line as the CLI's add does ("Typing a task's
details", below): typing `Call dentist due tom 2pm p2 +health` shows
chips under the field for the due date, the priority and the label, each
with a × that keeps its words in the title instead, and Enter adds what
the chips show. A label may be typed `#health` as well as `+health`.

An account that has never had a task is welcomed on the Overview
("Welcome to Gray Tasks!") with an example of typing tasks that plays
under it, and lines to try in its own field, until its first task is
added. Anyone can see it again from the account menu, "Show the
introduction".

### What it keeps on the device

To open at once, without waiting for the database to wake, the app keeps
the last Overview it showed in the browser's local storage: the tasks'
titles, projects, labels and dates of the Overview's sections (up to 200
open tasks, never a description or a comment), the projects, the saved
filters and the account's settings. It is shown only to the account it
was taken for (the server writes which account the browser holds into
the page, from a signed cookie), only on the day it was taken, marked
"Updating…" until the server's answer replaces it; and it is removed at
sign-out, when the session ends, or when another account signs in. While
it is on the device, anyone with the browser profile's files (or a backup
of them) could read those titles. To keep nothing there on a device,
open the account menu and turn off "Keep my tasks on this device for
faster opening": what is kept goes at once, and that device then opens
on skeletons until the server answers. Besides it, local storage holds
only the theme and whether the rail is kept open; unsent text is kept in
the tab's session storage only.

### Running it locally

The app talks only to its own origin, so in development Vite's server
stands in for the Go server's address and hands it the server's paths:

1. Install Node's packages once, from the root: `make web-install`.
2. Run the Go server as "Running the server" says, but with
   `APP_BASE_URL=http://localhost:5173`, Vite's address, so that the
   cross-site check and sign-in's return see the one origin the browser
   uses. Identity's web client needs
   `http://localhost:5173/oauth/callback` registered as a redirect.
3. `cd web && npm run dev`, and open `http://localhost:5173`. Vite serves
   the app and proxies `/api` and `/oauth` to the server on
   `http://localhost:3000` (`GRAY_API_TARGET` points it elsewhere).

To try the built app as production serves it: `cd web && npm run build`,
then run the server with `WEB_DIST` naming `web/dist` and `APP_BASE_URL`
its own address.

### What it will not do

- No credential in the page: the session is the server's HttpOnly cookie,
  and the app reads no cookie and sends no `Authorization`. No other
  origin, no inline script, no service worker: the page's own
  Content-Security-Policy refuses them.
- No undelete: a project, a label or a saved filter deleted in the app
  (or the CLI) cannot be brought back, so each delete asks first and says
  what goes with it.
- No offline use; changes made elsewhere appear on the next read (after
  every change, and when the app regains focus), not live.
- A raw `WHERE` search takes the user's one filter turn: a second at the
  same moment, in another tab or the CLI, waits up to 2 seconds and is
  then told the server is busy.

## The command-line client

`gray` is Gray Tasks from a terminal: it signs in through your browser,
stays signed in, and adds, lists, edits and completes tasks; it manages
projects, labels, saved filters and your account's settings. It runs on
macOS and Linux. Every rule about tasks lives in the server; gray turns your
arguments into requests and the answers into text, or, with `--json`, the
server's own JSON.

### Building it

There is no packaged release yet (issue #16): build it from source with Go,
the version in `api/go.mod`. No C compiler is needed.

```sh
make cli                   # bin/gray, for this machine
make cli-all               # bin/gray-<os>-<arch> for darwin/arm64, darwin/amd64, linux/amd64, linux/arm64
```

or `cd api && CGO_ENABLED=0 go build ./cmd/gray`. `make install` builds it
and copies it to `~/.local/bin/gray` (`make install BINDIR=/some/dir` for
another place; `make uninstall` removes it), or put `bin/gray` on your
`PATH` yourself. `gray version` says which commit it was built from.

### The server

gray talks to `https://app.graytasks.com` unless `--server URL`,
`GRAY_SERVER` or `gray config set server URL` names another, in that order
of precedence. A server's address must be `https`, or `http` on a loopback
address (`localhost`, `127.0.0.0/8`, `::1`) for development. A server you
name is trusted with your sign-in, so name only one you trust. A server
signs gray in only when it has `CLI_CLIENT_ID` and `API_RESOURCE_URL` set:
registering the CLI's public client at the identity service, with the
redirect `http://127.0.0.1/callback`, the scopes `gray:read gray:write` and
the API's resource, is a step of `docs/deploy-runbook.md`.

### Signing in and out

`gray login` opens your browser at the identity service's sign-in page and
waits, for at most 3 minutes, for the browser to come back to gray on
`127.0.0.1`. The browser is handed a page in a private directory of yours
that sends it to a one-time address of gray's, so that the sign-in address
never appears in another program's arguments, where another user of the
machine could read it. gray serves that address once: if anything else asks
for it, before or after your browser, the sign-in is cancelled for safety,
nothing is kept, and the browser says so; run `gray login` again. Before
storing anything, gray asks the server who signed in, and prints it last:
`Signed in to https://app.graytasks.com as ethan.` It says so when that is
a different account from the one last signed in on this machine.

- `gray login --no-browser` prints the identity service's address instead,
  to open in any browser, on any machine. After you sign in, that browser
  ends at a `127.0.0.1` address that does not load: copy it from the
  address bar and paste it back into gray.
- A browser confined by snap or flatpak (Ubuntu's Firefox, for one) may not
  be able to read the page gray hands it, and shows a "file not found" tab.
  Open the address gray prints instead, or use `--no-browser`.
- Over SSH, or anywhere without a graphical display, use `--no-browser`.
- `gray login` needs a terminal: without one it refuses (exit status 2).

**Where the sign-in is kept.** In the keychain: the macOS Keychain (through
`/usr/bin/security`, given the secret on its standard input, never in its
arguments) or, on Linux, the Secret Service (GNOME Keyring, KWallet), as
service `gray` and account the server's address. Where there is no
keychain, it is kept in a file, `servers/<a hash of the server's
address>/tokens.json` under gray's configuration directory, readable only
by you (mode 0600 in a 0700 directory), and gray says so the first time.
gray refuses a token file anyone else can read, and one in a directory
others can write. `GRAY_TOKEN_STORE` chooses for you:

| `GRAY_TOKEN_STORE` | Where the sign-in is kept |
|---|---|
| unset | the keychain where there is one, else the file |
| `file` | the file, never the keychain: for example over SSH, where the keychain cannot be unlocked |
| `keychain` | the keychain; where there is none, an error before the browser opens |

On macOS gray cannot tell before you sign in whether the keychain is locked
where macOS cannot ask for its password (over SSH): storing then fails after
the browser. Set `GRAY_TOKEN_STORE=file`, or run `security
unlock-keychain` first.

**Staying signed in.** gray renews the sign-in by itself when it has less
than a minute left, at most once per command, and two gray commands never
renew it at once: they take turns under a lock, waiting at most 30 seconds.
If the identity service says the sign-in has ended (it lasts at most 30
days unused, or 90 in all), gray removes this machine's copy and says
`your sign-in has ended; run "gray login"`. Any other failure to renew keeps
it, and the next command tries again.

`gray logout` removes this machine's sign-in, every copy, keychain and file,
and sends nothing to the server or the identity service: the session there
ends when its refresh token expires. gray also remembers, in
`servers/<hash>/account` beside it, which account last signed in (its id at
the server and its name, no secret), so that the next `gray login` can say
when a different account signs in. `gray logout --forget` removes that too.
`gray whoami` shows the server, the account and its time zone.

### Everyday use

```sh
gray add Buy milk --due tomorrow
gray add "Pay rent" --due 2027-01-01 --every month -P Home
gray add Water plants --due sat --every week --ready 1d -l home
gray ls
gray ls --where "priority = 1"
gray show a3f9
gray edit a3f9 --due fri -p 2
gray done a3f9
gray reopen a3f9
gray comment a3f9 Need the oat kind
gray comment list a3f9
gray move a3f9 --project Home
gray rm a3f9
```

`gray ls` shows a task to a line: its short id, its title, ✎ when it has
a note (`-n` on `gray add` or `gray edit`; `gray show` prints it), its
priority when not 4 (`p1` to `p3`), its due date, ↻ when it repeats, ✓
when it is done, and its labels. A column is there only when some task in
the list has something in it. The default list holds only tasks not yet
done; a `--where` or a saved filter that does not say `completed_at IS
NULL` (such as `due_date = CURRENT_DATE`) lists done tasks too, each with
its ✓ (and, in colour, its title dim). A repeating task stays open when
done, its due date moving to the next; it has a ✓ only once its series
has ended. On a narrow terminal the titles are cut first, then the
labels, and where a title would still have fewer than 10 columns gray's
own columns go too: ✎ first, then ↻, the priority, the due date and ✓
last. Piped, nothing is cut. `gray ls --json` gives the server's tasks as
they are, each note in its `description` and each done task's time in
its `completed_at`.

`gray show` on a repeating task ends with its track record: how many of
its occurrences were done, skipped and missed in the last 30 and 365 days,
counted since the task was made or since how it repeats last changed
(its rule other than an end date, or its repeat mode), and its last 14
occurrences, oldest first:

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

Skipped is your own `gray skip`; missed is a date that passed with
neither: the task moved on by itself (`--overdue bump-next`), expired, or
was done late under `--repeat-mode after-today`, which jumps the dates
between. A task that stays overdue on schedule never misses a date: each
stays owed until it is done or skipped. Moving a due date by hand counts
as nothing. A count younger than a window is shown "Since" the day it
began. `gray show --json` adds `track_record`, the server's record, or
`null` for a task that does not repeat. If the record cannot be read the
task is still shown, and gray says so on standard error and exits 1.

Every command has `--help`, with examples. The commands:

| Command | What it does |
|---|---|
| `gray add TITLE...` | Adds a task; prints its short id and how to undo it. Reads markers such as `due tom 2pm`, `p1`, `/Home` and `+errand` in the title (below); `--literal` takes the title as given |
| `gray list` (or `gray ls`) | Lists tasks: by default the ones ready and not completed, by due date and time (a day's untimed tasks after its timed ones); `--where`, `--filter`, `--project`, `--all`, `--sort`, `--desc`, `--limit` |
| `gray show [REF]` | Shows one task in full; for a repeating task, its track record too (below) |
| `gray edit [REF]` | Changes a task: `-t`/`--title`, the dates, the repeat, `-p`, `-n`, `-P` (moves it), `--label`, `--add-label`, `--rm-label` |
| `gray done [REF...]` | Completes tasks; a repeating one moves to its next date |
| `gray skip [REF]` | Moves a repeating task to its next date without completing it |
| `gray reopen [REF]` | Undoes a task's most recent completion |
| `gray move [REF] --project PROJECT` | Moves a task to another project, taking its labels off |
| `gray rm [REF...]` | Deletes tasks, after asking |
| `gray comment [REF] TEXT...` | Comments on a task; `gray comment list [REF]` shows its comments |
| `gray project list`, `gray project add NAME...`, `gray project rename PROJECT NAME...`, `gray project rm PROJECT` | Projects (`gray project ls` is `list`) |
| `gray label list`, `gray label add NAME...`, `gray label rename LABEL NAME...`, `gray label rm LABEL` | Labels, which belong to a project (`gray label ls` is `list`); each takes `--project` |
| `gray filter list`, `gray filter save NAME EXPR`, `gray filter show NAME`, `gray filter rm NAME` | Saved filters (`gray filter ls` is `list`) |
| `gray settings`, `gray settings get [KEY]`, `gray settings set KEY VALUE` | Your account's settings, kept by the server: `timezone`, `display_name`, `new_task_repeat_mode`, `new_task_overdue_mode` |
| `gray config`, `gray config get [KEY]`, `gray config set KEY VALUE` | This machine's preferences, in `config.toml`: `server`, `output`, `color` |
| `gray login`, `gray logout`, `gray whoami` | Signing in and out (above) |
| `gray completion bash`, `gray completion zsh`, `gray completion fish` | Shell completion scripts (below); `gray completion powershell` exists too, though gray does not run on Windows yet |
| `gray version` | gray's version, commit and Go build |
| `gray help [COMMAND]` | The same as `--help` |

Names: a project, a label or a saved filter is named by its name, in any
case, its runs of spaces counting as one, or by its full id. Two that
differ only in case are two of that name: a command that changes anything
then asks for the id; one that only reads takes the one spelled exactly as
you typed it and says so. A label must already exist in the task's project:
gray never creates one for you, and says how. New names may not hold
invisible or control characters, and a label's may not look like a date
shortcut: digits and then `d`, `w`, `m` or `y`, in either case, such as
`3d` or `10W`, since `+3d` is a date. The server refuses such a label
name too.

### Typing a task's details

`gray add` reads markers among its words, and the words left are the
title, so a task can be added the way it is said:

```sh
gray add Call dentist due tom 2pm p2 +home
gray add Fix the sink due fri /Home
gray add Standup every weekday due 9am
gray add Renew passport +3w
```

| Marker | Sets |
|---|---|
| `due DATE`, `due DATE TIME`, `due TIME` | The due date and time: a date as `--due` takes it, a time as `--at` takes it (below), `at` before the time if you like (`due fri at 9:30`). A time alone is today, or tomorrow once it has passed. `du` is `due` typed short: `du fri`, `du tom 2pm` |
| `+3d`, `+2w`, `+1m`, `+1y` | A due date that long after today, with a time after it if you like (`+3w 9am`) |
| `every PERIOD` | A repeat: `every day`, `every 2 weeks`, `every 3d`, `every weekday`, `every mon,wed,fri`, `every month-end`. With no date, it starts on its first day from today |
| `p1` to `p4` | The priority |
| `/PROJECT` | The project, by name in any case |
| `+LABEL` | A label of the task's project, by name in any case; as many as you like. `#LABEL` is one too, inside quotes (below) |

The markers' words compare without case, and a marker may stand anywhere
in the line. Under the action line, gray says what it read, and what each
marker meant:

```
  + Call dentist   b7e2   due Sat 2026-12-05 14:00   (undo: gray rm b7e2)
    read from the title: due tom 2pm (Sat 2026-12-05 14:00), p2, +home
```

A `/name`, `+name` or `#name` that matches none of your projects or
labels, or several, and a date, time or repeat that names nothing
(`due feb 30`, `due tom 25:00`), stay in the title: the task is made with
them there, and a note on stderr says so and how to say what you meant
(`-P`, `-l`, or `--literal`). Two of one marker (two priorities, two due dates), a flag
that disagrees with a marker (`p1` and `-p 2`; `due fri` and `--due mon`)
and a line that leaves nothing for a title are refused, and nothing is
sent; a flag that agrees with a marker is no conflict, and labels from
markers and from `-l` are added together.

This is on by default, so a title that holds a bare `p1`, `due` or `du`
and a date, `every` and a period, or `/`, `+` or `#` and the name of one
of your projects or labels is read, also when a script passes the title.
`gray add --literal` takes the title exactly as given and reads no marker,
as a script that passes arbitrary titles should:

```sh
gray add --literal Read p1 of the report
gray add 'Read "due tomorrow" essay'
gray add "Order a desk /'Home'"
```

A backslash before a word that would be read as a marker keeps the word in
the title, without the backslash: `copy color \#fff` is the title
`copy color #fff`, and `finish \p1 draft` sets no priority. Any other
backslash stays as typed (`C:\temp`, `\#123`, `\due` with no date after
it, `\\#fff`), so a backslash leaves the title only when it changed what was
read. Unquoted, your shell takes the backslash for itself: `\#fff` reaches
gray as `#fff`, a label word, and `\p1` as `p1`. So put the title in single
quotes, or double the backslash (`\\#fff` reaches gray as `\#fff`):

```sh
gray add 'copy color \#fff'
```

Your shell removes the quotes it reads before gray sees them, so quotes
meant for gray (to keep words in the title, or to name a project or label
whose name has spaces) must be inside quotes of the other kind. bash and
zsh both give gray:

| Typed | gray receives | Read as |
|---|---|---|
| `gray add Email /"Side project"` | `Email`, `/Side project` | `/Side`, which names no project: it stays in the title, and the note says how to quote the name |
| `gray add 'Email /"Side project"'` | `Email /"Side project"` | the project Side project |
| `gray add "Email /'Side project'"` | `Email /'Side project'` | the project Side project |
| `gray add Read "due tomorrow" essay` | `Read`, `due tomorrow`, `essay` | due tomorrow, and the title `Read essay` |
| `gray add 'Read "due tomorrow" essay'` | `Read "due tomorrow" essay` | the title as typed |
| `gray add Email /“Side project”` | `Email`, `/“Side`, `project”` | the project Side project: curly quotes are not the shell's |

gray joins its arguments with single spaces and reads the result as one
line. A quote opens only at the start of a word (or after the `/`, `+`
or `#` of a name) and closes only before white space or the end, so
`Anna's` is a word like any other.

`#` is a label's sigil too, as in the web app: `#errand` is `+errand`.
But at the start of a word your shell takes an unquoted `#` for a comment:
bash drops it and every word after it, so `gray add Buy milk #errand` adds
"Buy milk", with no label and no note. zsh with no configuration
(`zsh -f`) passes it on, drops it as bash does once
`interactive_comments` is set, as many configurations set it, and refuses
the line (`bad pattern`) with `extended_glob`. So type `+errand`, or put
the `#` inside quotes:

```sh
gray add 'Water the plants #home'
```

A `#` inside a word (`C#`, `issue#12`) starts no comment, and gray reads
it as a character of the word; and gray reads `#` with only digits after
it (`#123`, `#42`) as title text, with no note, so an issue number stays
as it is. A label whose name is all digits takes `+` (`+2027`).

### References and short ids

Every task gray prints carries a short id, such as `a3f9`: the shortest
prefix of its id, at least 4 hex digits, that no other task of yours shares,
deleted ones included. A reference is any prefix of 4 to 32 hex digits, in
any case, hyphens ignored, or the full id. A reference that matches no task
is "not found"; one that names a deleted task says so; one that could mean
two tasks is an error that lists them, and nothing is changed. Commands
given several references (`gray done a3f9 7c21`) resolve them all first,
and do nothing if any fails. Tasks are not named by their title (issue
#17).

### The picker

A command that acts on one task (`show`, `edit`, `done`, `skip`,
`reopen`, `move`, `rm`, `comment`, `comment list`), given no reference on a
terminal, lists your tasks, as `gray ls` does, for you to pick one;
`reopen` lists the tasks completed for good and the repeating ones, the
most recently changed first. The arrow keys (or `j` and `k`, Ctrl-N and
Ctrl-P) move, Page Up, Page Down, Home and End jump, Enter chooses, and
Escape, `q` or Ctrl-C cancel (exit status 1, "Nothing picked."). Typing
narrows the list to the tasks whose title holds what you type, in any case,
or whose short id begins with it; what you type is text, never a pattern.
`j`, `k` and `q` are keys until you begin typing; `/` begins the filter
without them. Backspace widens it again. An empty list says so (exit status
1). Without a terminal there is no picker: give a reference (exit status 2
otherwise).

Typed-ahead input, and input arriving within a moment of the list or the
question, are ignored: what was typed before the list appeared (an Enter
pressed twice, keys typed while it loaded) is discarded, and so are the
keys of the first 150 ms after it appears, so that nothing can choose a
task you have not seen. For `gray rm`, the question comes after the pick:
gray waits the same moment, then discards what was typed since the pick,
the rest of a paste included, and only then asks. The list holds the first
page of tasks, 200 (20 for `reopen`); when it is full the picker says so
under its keys, since typing narrows only what was listed: find a task
beyond it with `gray ls --where` or `--project`, and pass its reference.
What you type into the picker is at most 200 characters; more is ignored.
The picker draws for the terminal's size when it opens; resizing the
terminal while it is open can leave stray lines on the screen. If gray is
killed (SIGKILL) while the picker is open, it cannot put the terminal
back: run `stty sane`, or `reset`, if the terminal then behaves oddly. On
SIGQUIT it puts the terminal back first, then stops with Go's stack dump,
as SIGQUIT asks; a second Ctrl-C or SIGTERM stops it within a second,
whatever it is waiting on.

### Dates and repeats

Dates are your account's: `today` is today in your Gray time zone (`gray
settings get timezone`), whatever this machine's clock says.

| `--due`, `--ready` on a one-off task, and typed `due` | Means |
|---|---|
| `today` or `tod`, `tomorrow` or `tom`, `yesterday` | As named |
| `mon` … `sun`, or `monday` … `sunday` | The next such day, strictly after today |
| `apr 15` or `15 apr` (`april` too), `4/15` | The next 15 April that is not past |
| `apr 15 2027`, `15 apr 2027`, `4/15/2027` | That date |
| `+3d`, `+2w`, `+1m`, `+1y` | That long after today; months and years keep the day of the month, held to the month's last day |
| `2026-12-05` | That date |
| `12-05` | The next 5 December that is not past |
| `none` | No date (on `edit`, clears it); flags only |

`--at` (and a time after typed `due`) is the time of day it is due:
`14:30` or `9:30` (24-hour), `2pm`, `2:30pm`, `12am`, `noon`. On a
repeating task `--ready` is a lead, such as `2d` or `1w`, before each due
date.

So `gray edit --every` on a one-off task turns its ready date into a lead,
counted back from the due date, and `gray edit --every none` turns a lead
into a ready date, so that the task is ready on the same day, and says so;
a ready date after the due date, or more than 3660 days before it, is
removed instead. `--ready` given with them says what it is to be.
`gray edit --due none` takes the due time with it.

| `--every` | Repeats |
|---|---|
| `day`, `week`, `month`, `year` | Every day, week, month or year |
| `3d`, `2w`, `6m`, `1y` | Every 3 days, and so on, up to 1000 |
| `weekday` | Monday to Friday |
| `mon,wed,fri` | On those days |
| `month-end` | On the last day of every month |
| `none` | No more (on `edit`) |

`--rrule` takes any iCalendar rule the server accepts, as it is, such as
`FREQ=MONTHLY;BYDAY=FR;BYSETPOS=-1`. A repeating task needs a due date. As
the iCalendar standard has it, a monthly repeat on the 29th, 30th or 31st
skips the months that have no such day, and a yearly one on 29 February
repeats only in leap years. `gray add` and `gray edit` make such a task and
warn, naming the first month or year skipped: `warning: this task repeats
on the 31st, so it skips the months that have no 31st (the first is
February 2027); --every month-end repeats on the last day of every month
instead`. They warn, and `gray show` says so, only when a month or year
the repeat lands on, up to 2200-12-31, has no such day: every 12 months
from 31 January lands only on Januaries and skips nothing, and every 4
years from 29 February 2028 skips only 2100. They warn only where the day
is surely the due date's: for a preset's rule, or one of `FREQ` and
`INTERVAL` alone. A rule with other parts, such as `BYMONTHDAY=15` or
`BYDAY=-1FR`, can repeat on another day, and is not warned of. `gray show`
describes a repeat as the server will apply it.

### Filters

`gray ls --where CLAUSE` takes a real SQL `WHERE` clause over your tasks, the
view `api.tasks`, whose columns are `id`, `title`, `description`, `project`,
`labels`, `priority`, `due_date`, `due_time`, `is_overdue`, `is_ready`,
`is_recurring`, `completed_at`, `created_at` and `updated_at`. The server
checks it, and runs it so that it can only ever see your own tasks; a
refused clause is shown with a caret under where it went wrong.

```sh
gray ls --where "due_date <= CURRENT_DATE + 7"
gray ls --where "title ILIKE '%milk%'"
gray ls --where "'errand' = ANY(labels) AND NOT is_overdue"
gray ls --all --sort created_at --desc --limit 20
```

Regular expressions (`~`, `~*`, `SIMILAR TO`) are not supported: use `LIKE`
and `ILIKE`. Text compares by code point, not by your language's rules, so
`'B' < 'a'`: compare `lower(title)` to ignore case. `CURRENT_DATE` is today
in your Gray time zone. A clause is at most 2,000 bytes. `gray filter save
weekly "due_date < CURRENT_DATE + 7"` saves one, which `gray ls --filter
weekly` uses and `gray filter show weekly` prints; saving never replaces
one of the same name.

### Deleting

`gray rm`, `gray project rm`, `gray label rm` and `gray filter rm` ask
first, naming what they delete, and only `y` or `yes` deletes; anything
else, or no answer, deletes nothing (exit status 1). Without a terminal to
ask on they delete nothing unless given `-y`, `--yes` or `--force`, and
never wait (exit status 2): they refuse before sending any request. Nothing deleted can be brought back from the
command line. `gray project rm` deletes the project, and with it removes all
of its tasks, open and completed, its labels and its comments from every
view; your personal project cannot be deleted. Deleting a label takes it
off every task that has it, and its question says so.

### Output

gray prints for a person: tasks one to a line, with relative dates, in
colour on a terminal. `--json` prints the server's JSON for the result
instead, values unchanged, for scripts (`GRAY_OUTPUT=json` or `gray config
set output json` makes it the default). Colour is used on a terminal unless
`NO_COLOR` is set or `TERM` is `dumb`. `never`, from `--color`,
`GRAY_COLOR` or `gray config set color`, turns it off; `always` turns it
on off a terminal too, but only `--color always`, on the command line,
overrides `NO_COLOR` or a dumb `TERM`. Errors and notices
go to standard error, so that standard output is only the result. Text from
the server is cleaned before it reaches your terminal: no title can move
the cursor, change colours or pass for a line of gray's.

| Exit status | Means |
|---|---|
| `0` | Success |
| `1` | Failure, a question answered no, nothing picked, or an interrupt |
| `2` | A usage error: an unknown command or flag, a bad value, a malformed reference, no reference or no `--yes` where there is no terminal |

**"The change may or may not have been made."** A request that changes
something and gets no clear answer (the connection drops, or the server
times out) may have been applied. gray never sends such a request twice when
a second one could act again, and says what to check instead: `Check with:
gray ls`. Look before you try again. `gray done` and `gray skip` send the
date they saw, so a second try cannot complete the next occurrence as well.

### Configuration

`config.toml`, in gray's configuration directory, holds this machine's
preferences: `server`, `output` and `color`. The directory is `gray` in
`~/Library/Application Support` on macOS and in `$XDG_CONFIG_HOME` or
`~/.config` on Linux, or `GRAY_CONFIG_DIR`. It also holds, under
`servers/`, each server's sign-in record and lock. Precedence is the flag,
then the environment, then the file, then the default.

| Variable | What it does |
|---|---|
| `GRAY_SERVER` | The server, overriding `config.toml` (`--server` overrides it) |
| `GRAY_OUTPUT` | `text` or `json` |
| `GRAY_COLOR` | `auto`, `always` or `never` |
| `GRAY_CONFIG_DIR` | gray's configuration directory, an absolute path |
| `GRAY_TOKEN_STORE` | `file` or `keychain` (above) |
| `NO_COLOR` | Any value turns colour off, unless `--color always` |
| `TERM` | `dumb` turns colour off, as `NO_COLOR` does, unless `--color always` |
| `TZ` | Read for this machine's time zone, which the server uses only when it first creates your account |

gray refuses to run with a `GODEBUG` that makes Go print HTTP headers
(`http2debug`), since your sign-in is among them. On Linux, opening the
browser uses `xdg-open`, which follows your `PATH` and `$BROWSER`, and needs
`DISPLAY` or `WAYLAND_DISPLAY`.

### Shell completion

Completion offers commands, flags, short ids of your tasks, and the names of
your projects, labels and saved filters; a name that is not one plain word
is offered by its id, described by its name. It asks the server only with a
sign-in that needs no renewal, for at most 2 seconds, and offers nothing
otherwise.

- **zsh:** `gray completion zsh > "${fpath[1]}/_gray"`, then start a new
  shell (or, for the current one, `source <(gray completion zsh)` after
  `compinit`).
- **bash:** needs the `bash-completion` package (on macOS, Homebrew's
  `bash-completion@2` with bash 4 or later); then `gray completion bash >
  ~/.local/share/bash-completion/completions/gray`, or `source <(gray
  completion bash)` in `~/.bashrc`. macOS's own bash 3.2 has no
  `bash-completion` and prints an error at each Tab: use zsh there.
- **fish:** `gray completion fish > ~/.config/fish/completions/gray.fish`.

### Known limits

- No packaged install, and no Windows support yet: gray is built from
  source for macOS and Linux (issues #16 and #18).
- Tasks are named by reference, never by title (issue #17).
- `gray comment list` shows "you", or the first 8 digits of another
  author's id: the server gives no names yet.
- Nothing deleted can be restored from the command line.
- A create (`add`, `project add`, `label add`, `comment`, `filter save`)
  whose answer was lost is not retried: check with the command gray names
  before running it again.
- `gray reopen`'s picker offers repeating tasks changed lately too, since
  no route lists the tasks completed lately.
- The bash completion script needs `bash-completion`; zsh and fish need
  nothing more.

## The MCP server

An assistant (Claude on claude.ai and in its phone apps, or Claude Code)
reads and changes the signed-in person's tasks, projects, labels and
saved filters through Gray's MCP server, at `https://app.graytasks.com/mcp`
(staging's at `https://staging.graytasks.com/mcp`). "What's on my plate
today?", "move the dentist to Thursday" and "show me what I finished last
week" become questions to the assistant. It is a third front door beside
the web app and the CLI: every tool calls the same operations the API
does, row-level security decides what it may see and change, and it has
no rule of its own. The design is
`docs/superpowers/specs/2026-12-05-mcp-server-design.md`; the owner's steps
to register and connect it are in `docs/deploy-runbook.md`, "MCP:
register, connect, check".

### Connecting

- **claude.ai** (and the phone apps, which use the connectors added
  there): Settings, then Connectors, then add a custom connector with the
  URL `https://app.graytasks.com/mcp`; connect, sign in at identity, and
  allow on its consent screen.
- **Claude Code**: `claude mcp add --transport http gray
  https://app.graytasks.com/mcp`, then `/mcp` in a session to sign in.

An account first made through the MCP server, by its first tool call, is
in UTC, since an assistant sends no time zone: sign in to the web app
first, which sets the browser's, or change the zone there. `get_overview`
says which zone every date is read in.

### What it offers

Twenty-four tools: `get_overview` (today's date and zone and the home
screen's sections), `list_tasks` (a `where` clause, a saved filter or a
title search, a page at a time), `get_task` (with its comments, and its
history on request), `list_projects`, `list_labels`, `list_filters`;
`add_task`, `update_task`, `complete_task`, `skip_task`, `reopen_task`,
`move_task`, `set_task_labels`, `add_comment`; `create_project`,
`rename_project`, `create_label`, `rename_label`, `save_filter`,
`update_filter`; and `delete_task`, `delete_project`, `delete_label`,
`delete_filter`.

- Tasks are named by their short id or full id; projects, labels and
  saved filters by name, ignoring case, or by id, as the CLI names them.
  A rename or a delete takes an id only, and a delete one object at a
  time.
- The four deletes are marked `destructiveHint: true`, so an assistant
  that honours the hint asks before it deletes; no other tool is. An edit
  overwrites what was there, and Gray keeps no copy: each edit tool's
  description says what it overwrites or takes off (`move_task` takes
  every label off; `set_task_labels` replaces the list).
- `complete_task` and `skip_task` name the occurrence they act on, so a
  call sent twice completes one occurrence, never two.
- Not offered: editing or deleting comments, changing settings, the
  typed-entry line, undeleting.

### Sign-in and scopes

`/mcp` is its own OAuth resource, registered with identity: a token for
it works nowhere else in Gray, and the CLI's and the browser's tokens do
not work on it. Its scopes are `gray:read`, for the six read tools, and
`gray:write`, for the rest; neither implies the other. A connection
allowed to read only is refused every change, and a client of the newest
protocol is asked to step up. Only the people `ALLOWED_USER_IDS` lists
may use it, as everywhere. Revoking an assistant's access on identity's
"connected apps" page takes effect when its access token expires, within
the hour; removing a person from `ALLOWED_USER_IDS` locks them out at
their next request.

### Limits

A tool call is a request: it takes one of the person's request slots,
the same four the web app and the CLI share, and a `list_tasks` with a
clause the same filter turn. One message per HTTP request, so one tool
call; the 1 MiB body cap; a write budget of 60 changes at once and then
one a second per person, so a runaway loop is stopped within a minute;
25 tasks a page by default, 100 at most. `tools/list`, `initialize` and
`ping` touch no database, so an idle assistant cannot keep it awake.

### Turning it on and off

The server serves MCP only when `MCP_RESOURCE_URL` is set and is
`APP_BASE_URL` followed by `/mcp`; otherwise `/mcp` answers 503, its
metadata 404, and the start-up line `api: MCP is off; /mcp answers 503`
says why: unset, malformed (naming what is wrong, never quoting the
value), or on another origin. The rest of the server runs either way. A
bifrost preview inherits staging's value, which is not its own origin,
so a preview serves no MCP.

### Known limits

- A create whose answer was lost on the network may be made twice by a
  retry: the descriptions tell the assistant to check first.
- The destructive hint is a hint: a client set to allow deletes without
  asking deletes on the model's word.
- No browser-based MCP client on another origin can use `/mcp`: there is
  no CORS.
- Staging is on the tailnet, so only Claude Code on a tailnet machine can
  reach it; claude.ai cannot.
- A result as large as a 20,000-character description and ten long
  comments may exceed what a client passes to its model; `get_task`'s
  `comments` can ask for fewer.

## Generated TypeScript types

`web/src/api/types.gen.ts` holds the TypeScript types of every request and
response, and the union of the error codes, generated from the Go types in
`api/wire`, those in `api/internal/webwire` (the web app's own routes, under
`/api/internal`, each marked in the file as not the public API) and the
constants in `api/internal/httpx`. Never edit it by hand.
After changing a wire type or an error code, run, from the repository root:

```sh
make types          # writes web/src/api/types.gen.ts
make types-check    # fails, showing what differs, when it is stale; CI runs it
```

A new struct in `api/wire` must be added to `wire.Types()`, one in
`api/internal/webwire` to `webwire.Types()`, and a patch member the server
refuses as null to `wire.NonNullable()`; tests fail until it is.

## Continuous integration

`.github/workflows/pr-checks.yml` runs on every pull request and every push
to `main`. A push to a pull request cancels the run of the push before it;
a run on `main` is never cancelled. Its jobs:

- **`Go tests (…)`:** the tests, and the tests again under the race
  detector, with cgo and Docker, split by package into shards that run at
  once, one job each, so that the run takes about as long as its slowest
  package. A shard runs the packages it names, or, as the rest of its
  run, every package no other shard of its run names, so every package
  runs once in each run and a new one needs no change to the workflow.
  Each shard installs a pinned `kustomize`, checked against its SHA-256,
  so the manifest tests run and cannot skip, and pulls the tests'
  `postgres:18-alpine` once before them. The command-line client's tests
  and its guards (no cgo, no server package in the binary, code that
  differs by operating system kept in its named files) run here, and so
  are required from the start.
- **`Go checks`:** `go mod download`, `gofmt`, `go vet`, `make
  types-check`, and 30 seconds each of fuzzing the filter parser and the
  repeat rules, with cgo. It alone saves the Go jobs' cache of modules and
  builds, which the shards and `Web end to end` restore: when the cache
  missed its key, it builds every package's tests, plain and under the
  race detector, so that the cache holds what every one of them builds.
- **`Go`:** runs once the Go checks and every shard have finished, and
  passes only when every one of them passed. It is the check the ruleset
  requires for all of them.
- **`CLI`:** the command-line client with cgo off, through the `Makefile`:
  `make cli-all` builds it for the four platforms, `make cli-check` vets it
  for each and for Windows and compiles it for Windows, and `make cli-test`
  runs its tests. Run the same targets before a pull request that changes
  the CLI. The job installs the `bash-completion` package and sets
  `GRAY_REQUIRE_BASH_COMPLETION=1`, so the bash completion test, which
  skips elsewhere without the package, runs here or fails.
- **`Go (musl)`:** the filter parser's and the filter's tests on Alpine,
  whose small default thread stacks are the parser's worst case.
- **`Image`:** builds the image from the `Dockerfile`, with no registry
  and no cache, and runs `scripts/smoke-image.sh` against it. It pushes
  nothing.
- **`Web checks`:** the web app, through the same commands as `make
  web-check`: `npm ci` (install scripts off), the lint, the format check,
  the type check, the unit tests, the build and the built output's test.
- **`Web end to end`:** at the same time, the end-to-end suite: `npm ci`
  and the build again, which take seconds, rather than wait for the web
  checks'; Go, with the Go jobs' cache restored (it holds the suite's
  build); the pinned headless Chrome fetched and checked (`make
  e2e-browser`, with the downloaded archive cached by its pin); the tests'
  `postgres:18-alpine` pulled; and `internal/webtest` with
  `GRAY_REQUIRE_DOCKER=1` and `GRAY_REQUIRE_BROWSER=1`, so it cannot skip.
  A failing flow's screenshots are kept as the job's artifact.
- **`Web`:** runs once both web jobs have finished, and passes only when
  both passed, by the same script as `Go`. It is the check that stands
  for them.
- **`Secrets`:** a secret scan of the full git history.

The `main` ruleset requires `Go`, `Go (musl)` and `Secrets` by name.
`Image`, `CLI` and `Web` are not required yet: add each to the ruleset
once it has reported on a pull request, since a rule that names a check
that has never run waits for it forever. `Go checks`, the shards, `Web
checks` and `Web end to end` are never required: `Go` and `Web` stand
for them, and the shards' names follow the shards. Keep the other six
names stable, for the same reason (`TestCIBuildsTheCLI` pins them).

## Deploying

Gray runs on the owner's GKE platform, deployed by ArgoCD: staging at
`https://staging.graytasks.com`, reachable only on the tailnet, and
production at `https://app.graytasks.com`, through a Cloudflare tunnel.
`docs/deploy-runbook.md` is the owner's runbook for everything done by
hand, including the first deploy and rolling back; the design is
`docs/superpowers/specs/2026-12-01-deploy-design.md`.

### From a merge to staging and production

1. Every push to `main` runs Cloud Build's `gray-build` trigger (2nd gen,
   in `us-central1`) on `cloudbuild.yaml`. It builds the image and pushes
   it as `us-central1-docker.pkg.dev/ethans-services/containers/gray:<short SHA>`,
   with the short SHA stamped into the binary, which logs it as `build`
   when it starts. A build with no `SHORT_SHA` fails rather than push an
   untagged image.
2. Staging's Image Updater (`k8s/argocd/image-updater.yaml`) sets the
   `gray-staging` Application's image to the newest tag that is a bare
   short SHA, which only that build pushes.
3. ArgoCD syncs `k8s/staging` with that image, in sync waves: first the
   namespace, the service accounts, the secret classes and the ConfigMaps;
   then the `gray-migrate` Job, an ArgoCD `Sync` hook, which runs
   `gray-server migrate` under its own identity with the owner's
   connection string as a file (`DATABASE_URL_FILE`); then the Deployment,
   which starts one new pod and stops the old one once the new one is
   ready. If the Job fails, the Deployment is not touched and the running
   pod keeps serving; ArgoCD retries the sync up to five times.
4. Production has no Image Updater. `bif promote gray` gives `gray-prod` the
   image staging runs, and ArgoCD does the same in `gray-prod`.

### Previews

bifrost's `bif preview up <branch>` runs the manual `gray-preview-build`
trigger on `cloudbuild-preview.yaml`, which tags the image
`preview-<short SHA>` (never taken by the Image Updater) and reads the
mainline layer cache without writing it. It then renders `k8s/base` alone
with an overlay of its own: a `preview-<tag>` namespace, its image, the
environment from `k8s/staging/configmap-env.yaml` with `APP_BASE_URL` set
to the preview's address, a copy of staging's synced Secret pointing at a
Neon branch of its own, and a `migrate` initContainer that connects as the
owner. So the base must keep to
what that renderer needs: a Deployment and a container both named `gray`,
running the fleet's `gray` image; exactly one volume, `secrets-store`,
mounted once; no `env:` on the container, only `envFrom`; exactly one
ConfigMap; nothing about migrations and no service account; and only
plain relative references inside `k8s/base`.

### Configuration

| Variables | Where they are set |
|---|---|
| `PORT` | `gray-config` (`k8s/base/configmap.yaml`) |
| `ENV`, `APP_BASE_URL`, `IDP_PUBLIC_URL`, `IDP_BASE_URL`, `IDP_AUDIENCE`, `API_RESOURCE_URL`, `MCP_RESOURCE_URL`, `CLI_CLIENT_ID`, `ALLOWED_USER_IDS`, `DATABASE_MAX_CONNS` | `gray-<env>-env-config` (`k8s/<env>/configmap-env.yaml`) |
| `DATABASE_URL`, `IDP_CLIENT_ID`, `IDP_CLIENT_SECRET` | the Secret `gray-<env>-secrets`, which the class of the same name syncs from Secret Manager |
| `DATABASE_URL_FILE` | the `gray-migrate` Job and production's backup only, naming the file the migrate class mounts |

`SHUTDOWN_DELAY`, `LOG_LEVEL`, `HOST` and `SENTRY_DSN` are not set, so
they keep their defaults. `WEB_DIST` is set by the image itself (`ENV
WEB_DIST=/app/web` in the `Dockerfile`), not by a manifest, so previews
serve their branch's web app with nothing more. The pod's 40-second grace period is
sized for `SHUTDOWN_DELAY`'s default of 5 seconds plus the 20-second
drain. No ConfigMap may hold a secret or `DATABASE_URL_FILE`.

### Checking the deployment's files

```sh
cd api && GRAY_REQUIRE_KUSTOMIZE=1 go test -count=1 ./internal/deploytest/
make smoke-image                          # from the root; needs docker, curl, openssl and tar
make smoke-image PLATFORM=linux/amd64     # the cluster's architecture, emulated on an arm64 machine
```

The smoke test also checks the web app in the image: `WEB_DIST`, no Node,
`/app/web` holding only the build's output, and the server answering the
page (with its own policy and `no-store`), an asset (immutable), a missing
asset and an API path (the JSON 404), a client address and the manifest.

The manifest tests render every overlay, the base on its own and the base
as bifrost renders a preview, and check what a careless edit would break:
the preview constraints above, the sync waves, that the owner's connection
string reaches only the migrate Job and production's backup and only as a
file, that the backup runs in production alone and at most once a day,
that every image is pinned, that each environment names only its own
secrets, and that each environment's and a preview's configuration loads
through `internal/config`.

### Backups

Production's database is dumped every night at 06:00 UTC by the CronJob
`gray-backup` (`k8s/prod/backup-cronjob.yaml`): `pg_dump` of the whole
database as the owner, under the migrate Job's account and from the same
file-mounted credential, put by a create-only upload in a private Cloud
Storage bucket that deletes each dump after 90 days. It is the one
periodic job that touches the database, about 0.8 of Neon's 100 free
CU-hours a month; staging and previews have none. Neon's own 6-hour
history is the first resort for undoing a mistake, the dumps the second.
The runbook's "Backups" says where they are, what to do when a night
fails, how to prove once a quarter that a dump restores, and how to
restore one for real; `internal/dbtest` runs the job's scripts and that
restore on every change.

### The web app's first release

Before the first release that holds the web app is promoted to
production, the owner runs the checks in the runbook's "The web app's
first release": the end-to-end suite on the merge commit, Back after a
sign-out in real Safari and Chrome, Cloudflare's Rocket Loader and email
obfuscation off for the zone (the page's policy would block what they
inject), sign-in from the app installed on an iPhone, and a rolling deploy
watched on staging with a tab open.

### Rolling back

Rollback is forward-only past a migration: the server refuses to start
unless the database is at exactly its own migration, so once the migrate
Job has applied a release's migration, no earlier image can run. A release
with no migration rolls back normally; for one with a migration, fix
forward. The runbook's "Rolling back" says how.

### Known limits

- One replica: sign-in's refresh handling needs a shared store before a
  second.
- No rollback past a migration.
- The edge's rate limit on sign-in is per address, so a flood from many
  addresses can still make sign-ins fail while it lasts.
- A preview's application can read the owner credential for its own
  database branch.
- The owner credential is kept from the application's pod, its service
  account and the namespace's default account, but not from cluster
  components that can create pods in the namespace (ArgoCD, and bifrost's
  own service account).
- Staging and previews show identity's consent screen.
- The migrate command gives up after ten minutes, and a second migration
  starting while one runs waits only fifteen seconds for its lock;
  revisit both before a migration that rewrites a large table.
- Neon's free tier suspends a compute after 5 minutes without activity, and
  nothing in the deployment keeps it awake, so the first request after a
  pause waits for the database to resume: a few hundred milliseconds by
  Neon's account, 1 to 3 seconds through sign-in's lookup as production
  has seen it, and once over 5. The lookup and a new connection wait up to
  8 seconds; a resume slower than that fails that one request with `503
  TIMEOUT` and `Retry-After: 1`, which the CLI and the web app send again
  once for a read or a repeatable write, and an MCP tool call is told that
  nothing was done (server design 5.3, "Waking the database").

## Applying migrations

From `api/`, with the database owner's connection string in `DATABASE_URL`:

```sh
DATABASE_URL='postgres://<owner-role>:<password>@<host>/<database>' go run ./cmd/gray-server migrate
```

- Instead of `DATABASE_URL`, `DATABASE_URL_FILE` may name a file holding the
  connection string, as a mounted secret does; the command reads it once
  and drops one trailing newline. Set exactly one of the two: both, or
  neither, is an error naming them. Neither the string nor the file's
  contents is ever printed.
- Connect as the role that owns the database (on Neon, `neondb_owner`). It
  must be a superuser or have `BYPASSRLS`, because the `SECURITY DEFINER`
  functions the migrations create run as their owner and only work if it
  bypasses row-level security. The command refuses to run otherwise.
- On Neon, use the direct endpoint, not the pooled one: the migration lock
  is held for a whole session, and the pooler does not keep sessions.
- The command applies every pending migration under a lock, so two copies
  started together apply each migration once. It exits 0 only when the
  database ends at the newest migration in the binary and is not marked
  dirty, and 1 on any error.
- The command gives up after 10 minutes, and stops at once on SIGINT or
  SIGTERM, exiting 1 in either case. What it logs then does not include the
  connection string.
- Keep the connection string out of the repository. Files named `.env*` are
  ignored by git.

### When a migration fails

The runner, golang-migrate, records each migration as started before it
runs it: it sets the version in `public.schema_migrations` to that
migration's version, marked dirty, and clears the mark only when the
migration has finished. A version is the number at the start of a
migration's file name, so `0004_access_hardening.up.sql` is version 4.

So when a migration fails, the database is left recorded at the failing
version and marked dirty. `gray-server migrate` exits 1 and logs Postgres's
error by its SQLSTATE, constraint, table, schema, column and routine, with
the `line` of the migration that the error's position falls on (1 when
Postgres gives no position), never by Postgres's message or detail or the
migration's text, since a message can quote stored values. To read the
message, run the file by hand in `psql`, as the owner, between `BEGIN;`
and `ROLLBACK;`. Every later run refuses to go on: it exits 1 and logs,
for version 4, `Dirty database version 4. Fix and force version.` The
schema safety check reports the same state as a `migration:` problem.

One failure the command undoes itself: a migration that fails only because
a request held a table it needed, on a lock timeout, a lock it would not
wait for, or a deadlock (SQLSTATE 55P03 or 40P01). A migration file of two
statements or more is one transaction, which Postgres then rolled back
whole, so the command records the previous version again, not dirty, still
exits 1, and says so ("could not lock a table it needed ... recorded again,
not dirty"); the next run, such as the migrate Job's retry, starts the
migration over. It leaves the mark when the file is one statement, which
Postgres runs outside a transaction block, so that part of it may have
committed, or when the file ends its transaction itself, and says that too
("stays recorded as dirty, for a person to repair"). No migration after 11
may be either (`TestMigrationsAreOneTransaction`).
Migrations 11, 12 and 14 are the ones that can fail so: each tries for 30
seconds to lock its tables at a moment no request holds them, and then
gives up; and the two views 11 replaces, which it cannot lock first, can
deadlock it with a request reading one, until Postgres ends one of the two
after a second. Migration 12 also fails, recorded as dirty, while any
live label is named like a date shortcut, and migration 14 while two live
labels of one project share a name ignoring case; run each one's
pre-flight query first (`docs/deploy-runbook.md`, "Migration 12: label
names" and "Migration 14: label names ignore case").

There are no down migrations, so recovery is by hand:

1. Find and fix the cause of the failure.
2. Repair whatever the failed migration left half-done. The runner sends
   each migration file to Postgres as one batch of statements, which
   Postgres runs as a single transaction when the file holds two
   statements or more, so a migration that failed on one of its statements
   normally left none of its changes behind. A file of one statement runs
   outside a transaction block: a `DO` block in it may have committed part
   of its work, and a `CREATE INDEX CONCURRENTLY` may have left an invalid
   index. If the command was stopped instead, by its time limit, a signal
   or the platform, the migration may have committed just before the stop.
   Check which of its changes exist. The database must end either exactly as the previous
   migration left it or exactly as the failed migration would have; undo or
   complete by hand anything in between.
3. As the database owner, record the last migration that is fully applied,
   and clear the mark. For example, if migration 4 left nothing behind:

   ```sql
   UPDATE public.schema_migrations SET version = 3, dirty = false;
   ```

   If migration 4 was in fact fully applied, set `version = 4` instead. If
   no migration is fully applied, because the first one failed, delete the
   row: `DELETE FROM public.schema_migrations;`.
4. Run `gray-server migrate` again. It applies every migration after the
   recorded version.

The message's advice to "force" a version refers to the `force` command of
golang-migrate's own command-line tool, which this project does not ship;
the `UPDATE` in step 3 does the same thing.

## The one manual step

The migrations create the roles `gray_app`, `gray_views` and `gray_filter`
with no password and unable to log in, because no secret may be committed.
Before the server can connect, enable `gray_app`'s login and give it a
password by hand, as the owner:

```sql
ALTER ROLE gray_app LOGIN PASSWORD '<a new, strong password>';
```

Never commit the password; keep it in your secret store. In `psql`, running
`ALTER ROLE gray_app LOGIN;` and then `\password gray_app` sets it without the
password appearing in your shell history or the server's logs.

Roles belong to the whole Postgres cluster, not to one database, so this is
needed once per cluster. On Neon, a branch copies its parent's roles and
their passwords at the moment it is created and does not follow later
changes, so only branches created after this step inherit it. Run the step
again on any branch that was created before it.
