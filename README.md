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
  - `cmd/gray-server/` is the server binary: `serve` runs it, `migrate`
    applies the migrations. `cmd/gray/` is the command-line client,
    built from `internal/cli/` and the packages under it; it links nothing
    of the server's but `wire`, and builds with cgo off. `cmd/gentypes/`
    writes the web app's TypeScript types (see "Generated TypeScript
    types").
  - `internal/api/` is the HTTP API: the route table and one thin handler
    per operation; `internal/api/webapp.go` serves the built web app.
    `internal/ops/` holds the operations, `internal/store/` their SQL,
    `internal/auth/` sign-in, `internal/httpx/` the HTTP plumbing and the
    error codes, `internal/config/` the environment, `internal/db/` the
    connection pool, `internal/filter/` the filter's checks and cost model
    (`internal/filter/pgparse/`, the only importer of the Postgres parser),
    `internal/rules/` the repeat rules, `internal/report/` what is sent to
    Sentry, and `wire/` the request and response types. `internal/webwire/`
    holds the types of the web app's own routes, under `/api/internal`.
  - `internal/mcp/` is the MCP server at `/mcp`, each tool a thin caller of
    `internal/ops`.
  - `migrations/` holds the SQL migrations, `NNNN_name.up.sql`, embedded in
    the binary; there are no down migrations. `internal/migrate/` applies
    them. `internal/schemacheck/` is the schema safety check, which the
    server runs at start-up and refuses to start if it fails: no table
    without row-level security, no view that could bypass it, no default
    collation under which comparing text takes time no length bounds.
  - The tests: `internal/testdb/` gives each test its own freshly migrated
    Postgres database; `internal/dbtest/` tests the schema (isolation
    between users, privileges, constraints, functions, the views, the
    filter role); `internal/clitest/` runs gray against the real server,
    `internal/mcptest/` drives `/mcp` with the MCP SDK's client, and
    `internal/webtest/` drives the built web app in a pinned headless
    Chrome, each in-process over a test database and a stub identity;
    `internal/deploytest/` checks the deployment's files.
- `web/` is the web app: React and TypeScript, built by Vite. `src/api`
  holds the one client every request goes through, `src/features` the
  screens, `src/ui` the shared controls, `src/theme` the tokens and
  themes, `src/lib` the rest. `web/README.md` holds its dependency rule.
- `Dockerfile` builds the server's image, with the web app;
  `cloudbuild.yaml` and `cloudbuild-preview.yaml` are the mainline and
  preview builds; `k8s/` holds the Kubernetes manifests (`base/`, the
  `staging/` and `prod/` overlays, and `argocd/`).
- `scripts/` holds the image's smoke test, the fetch of the end-to-end
  suite's browser, and the CPU-limited test run.
- `install.sh` installs the command-line client from a release, which
  `.github/workflows/release.yml` publishes when a version is tagged.
- `docs/`: `cli.md` is gray's manual, `mcp.md` the MCP server's,
  `deploy-runbook.md` the owner's runbook for everything done by hand,
  and `web-accessible-names.md` the roles and names the web app's
  end-to-end suite finds its elements by.
- The rules for changing any of it are in `CLAUDE.md`, and in the
  `CLAUDE.md` beside each area's files.

## Running the tests

You need Go (the version is in `api/go.mod`), a C compiler, because the
filter parser is a C library built with cgo, and a running Docker daemon,
in which each test binary starts one `postgres:18-alpine` container and
each test its own freshly migrated database; the web app's tests need Node
too (the version in `web/.nvmrc`). From `api/`:

```sh
go test -count=1 ./...
```

The commands CI runs, and the rules for every run, are in the root
`CLAUDE.md`, "Commands". A fuzzer writes any input that fails to its
package's `testdata/fuzz/`; commit it, once fixed, as a seed.

## Running the server

From `api/`, with the configuration below in the environment:

```sh
go run ./cmd/gray-server serve
```

At start-up the server checks, in order, that the pool is large enough,
that the C thread stack is large enough for the filter parser, that it can
reach the database (trying again for up to 35 seconds while it cannot),
and that the schema safety check passes as the role it
connects as. It refuses to start, exiting 1, on any failure, and lists
every problem the safety check found. It never applies migrations. It then
listens on `HOST:PORT`.

On SIGINT or SIGTERM it keeps serving for `SHUTDOWN_DELAY` (5 seconds by
default), so that whatever routes requests to it can stop doing so; then
it stops accepting
connections, waits up to 20 seconds for requests in flight, closes its
database connections and exits 0.

`GET /api/live`, which needs no credentials, answers `200
{"status":"ok"}` whenever the process can answer at all; it never touches
the database. Use it for every probe and every periodic check: the
deployment's start-up, liveness and readiness probes all ask it. No route
touches the database without a caller, so nothing anonymous can keep a
database that suspends when idle, as Neon's does, from suspending. Since
the server listens only once its start-up checks of the database have
passed, an answer from `/api/live` means the database was reachable and
at the right migration when the server started; to see that it answers
now, make a signed-in request, such as `gray whoami`.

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
3. Apply the migrations as its superuser, `postgres`, as
   `docs/deploy-runbook.md`, "Applying migrations", describes, to the
   database `gray` on `localhost:5432` with `sslmode=disable`.
4. Give `gray_app` a login and a password, as the runbook's "The one
   manual step" describes.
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
| `OWNER_USER_IDS` | in production | | Comma-separated identity user ids (`sub`) of Gray's owners, who may always use it and alone decide who else may (see "Who may use Gray"). Empty means anyone with an identity account may use Gray and nobody is an owner; with `ENV` `prod` or `production` the server refuses to start without one |
| `ENV` | no | `local` | The environment's name, which `GET /api/v1/config` reports; `prod` or `production` makes cookies `Secure` even over plain http |
| `LOG_LEVEL` | no | `info` | `debug`, `info`, `warn` or `error` |
| `HOST`, `PORT` | no | every interface, `3000` | Where to listen |
| `SHUTDOWN_DELAY` | no | `5s` | How long the server keeps serving after SIGINT or SIGTERM, before it drains: a Go duration from `0s` to `1m`. The platform's grace period must exceed it plus 20 seconds |
| `WEB_DIST` | no | `./web/dist` | The built web app, which the server serves at `/` (`/app/web` in the image). Missing, or without `index.html`, the server logs it at start-up and answers the app's paths with the JSON 404 |
| `IMAGE_BUCKET` | staging and production | | Name of the private GCS bucket for task images. The server uses Application Default Credentials. Local development without a bucket and Bifrost previews keep their images in their own database. |
| `SENTRY_DSN`, `SENTRY_DSN_FILE` | no | | Where feedback and error reports go (Sentry), or a file holding it, as a mounted secret provides it; at most one. Neither, an unreadable file or a DSN that is not `https://KEY@HOST/PROJECT` turns reporting off and the server starts as before (see "What leaves your browser and the server"). The DSN is secret |

`GRAY_REQUIRE_DOCKER`, `GRAY_REQUIRE_KUSTOMIZE`, `GRAY_REQUIRE_BROWSER`
and `GRAY_WEB_DIST` are for the tests only, and `DATABASE_URL_FILE` for
`migrate` only (`docs/deploy-runbook.md`, "Applying migrations").

### The API in brief

The API is JSON under `/api/v1`; the route table is
`api/internal/api/routes.go`.

- **Callers.** A browser signs in through `/oauth/login` and holds identity's
  tokens in cookies; the CLI sends a bearer token, which needs the scope
  `gray:read` for `GET` and `HEAD` and `gray:write` for everything else.
  Every request but a `GET` or `HEAD` needs `Content-Type:
  application/json`, and a cookie request a same-origin `Origin` or
  `Sec-Fetch-Site` too. If another tab switches accounts, a pending edit
  from the old page is refused and that page reloads for the current account.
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
- **Feedback.** `POST /api/v1/feedback` takes `kind` (`bug` or `idea`),
  `message` (1 to 4,000 characters) and an optional `context`, and sends
  it on to the owner through Sentry: 204 only once Sentry has taken it;
  503 `UNKNOWN_ERROR` when it was not sent, or reporting is off; 503
  `TIMEOUT` when Sentry did not answer, so it may or may not have
  arrived. `GET /api/v1/config`'s `feedback` says whether the server
  sends reports at all. The web app reports its own errors through
  `POST /api/internal/errors`.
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
screen for each project, with its labels, quick add adding to it, and
the Overview's sections narrowed to it, then Later, what is not ready
yet; a screen for each
saved filter, the server's run of its saved clause; on desktop an icon
rail at the left that opens on hover or the keyboard's focus and can be
kept open (`[`), and on a phone a "Go to" sheet from the screen's name in
the header, each counting what Today, Upcoming and each project hold;
`g` then a key to go to a screen; a Manage screen where projects, their
labels and saved filters are created, renamed and deleted (a project's
own screen renames and deletes it from its ⋮, a saved filter's edits and
deletes it, and a search's clause can be saved as a filter); completion
with undo; a task panel that edits every field, with comments; a menu of
quick actions on every task row (complete, skip, quick due dates or the
full date and repeat picker, priority, project, labels, delete), from the
row's ⋮, a right-click, the `.` key, or a finger held on the row on a phone; a task
opened over the list it came from; search by title or by a raw `WHERE` clause, narrowed to a project
from that project's "Show all"; light and dark themes; keyboard
shortcuts on desktop (`?` lists them); and a phone layout that installs
to the home screen.

Quick add reads a typed line as the CLI's add does (`docs/cli.md`,
"Typing a task's details"): typing `Call dentist due tom 2pm p2 +health`
shows chips under the field for the due date, the priority and the label, each
with a × that keeps its words in the title instead, and Enter adds what
the chips show. A label may be typed `#health` as well as `+health`.
Once the title has a word, a "Details" field under it (Tab reaches it)
takes the task's description. Only the title is scanned for dates, labels
and other shortcuts. Enter in Details adds the task too, and Shift+Enter starts a new line (on a phone, return
starts a new line and Add adds).

A task's description supports Markdown, including emphasis, code, lists,
task lists, quotes, headings, tables and links. Line breaks stay in place.
Comments use plain text. Raw HTML appears as text, and only `http` and
`https` addresses become links. Gray never loads remote images.

### Adding screenshots and photos

Paste a screenshot, drop an image file, or use the image button in
Details, a task description or a comment. A comment can be just an image.
Titles stay text-only. When you drag a file over Gray, labels show where
to drop it and the rest of the page dims. Drop on the description to edit
it, on the Comments section to attach the image to a comment draft, or on
Quick Add to put it in Details for a new task.

Click a preview or saved image to view it over the page. Click a large
image again to switch between fitting the screen and actual size. Press
Escape, click outside the image, or use the close button to return to your
work. To remove an image while editing, click the × on its preview.

Each description or comment can hold up to eight images. Gray accepts PNG,
JPEG, WebP and GIF files up to 20 MiB each. The browser makes a still image
up to 720 KiB, reducing quality or dimensions if needed. The filename is
visible to readers. In staging and production each uploader has 256 MiB
for drafts and saved images they can still access. Local databases and
previews without a bucket have a 32 MiB allowance per uploader.

Until you save, only you can see the upload. Unsaved uploads expire after
24 hours. Saving gives access to everyone who can see the task. Moving the
task changes who can see its images too. Removing an image or deleting its
comment, task or project makes the old image link stop working.

Staging and production store the images in separate private Google Cloud
Storage buckets. The database records the attachment and its permissions.
Deleted files remain recoverable by an operator for 90 days in production
and seven days in staging. See [the runbook](docs/deploy-runbook.md#task-image-storage)
for setup and recovery.

### Who may use Gray

Identity lets anyone register, so an identity account alone does not let
anyone into Gray. The owners (`OWNER_USER_IDS`) always may. Anyone else
signs in, is told Gray is invite-only, and may ask its owners to let them
in, once, with a note of up to 500 characters; they then see their
request waiting whenever they come back, and get no Gray account (no
projects, no tasks) until an owner approves. An owner is told of a new
request as a "Report a problem" is told (Sentry user feedback: the
account's identity username and user id, and the note), and decides it
on the Access page, from the account menu: Approve, Decline, or, once
approved, Revoke. A declined or revoked account is told only that it is
not invited, and cannot ask again; an owner can still approve it. A
decision takes effect at the account's next request, or within 30
seconds if the server that answers it is not the one the owner used. The
command line and the MCP server never ask for access: they need an
account an owner has let in.

An account that has never had a task is welcomed on the Overview
("Welcome to Gray Tasks!") with an example of typing tasks that plays
under it, and lines to try in its own field, until its first task is
added. Anyone can see it again from the account menu, "Show the
introduction".

### What it keeps on the device

To open at once, without waiting for the database to wake, the app keeps
the last Overview it showed in the browser's local storage: the tasks'
titles, projects, labels and dates of the Overview's sections (up to 200
open tasks, never a description's words or a comment: only whether each
task has a description), the projects, the saved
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

### What leaves your browser and the server

Nothing, unless the server has a Sentry DSN (`SENTRY_DSN`). With one,
three things go to the owner's Sentry project, always through Gray's own
server (the page never talks to Sentry, and loads nothing from it):

- **A report you send** with "Report a problem" in the account menu, or
  `gray feedback`: your message, whether it is a bug or an idea, your
  identity username (so that a reply can find you), which screen you were
  on (its kind, such as "a task", never its address), the app's version,
  and your browser's name and version.
- **A request for access** (see "Who may use Gray"): the asking
  account's identity username and user id and its note, sent to the
  owners.
- **Errors.** The server's own failures (by their kind and where in the
  code, never the request's data), and an error the web app meets in your
  browser: the error's name, the first line of its message with any
  address, email address, id, long number or long quoted text removed,
  cut to 200 characters, where in the app's code it happened, the screen's
  kind, and your browser's name. Each names your account by an opaque tag,
  never by who you are.

Never your tasks, projects, labels, comments, filters, searches, the
page's address, cookies, tokens or headers. A test feeds each a request
full of such things and checks that none leaves.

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
macOS and Linux. Install it with

```sh
curl -fsSL https://graytasks.com/install.sh | sh
```

which puts the latest release, its checksum verified, in
`~/.local/bin/gray`, or build it from source with `make cli` (or `make
install`, to the same place). `docs/cli.md` is its manual, and says how
the script works ("Installing it"); `docs/deploy-runbook.md` says how a
release is cut ("Releasing the command-line client").

## The MCP server

An assistant (Claude on claude.ai and in its phone apps, or Claude Code)
reads and changes the signed-in person's tasks, projects, labels and saved
filters through Gray's MCP server, at `https://app.graytasks.com/mcp`. Every
tool calls the same operations the API does, and row-level security
decides what it may see and change. `docs/mcp.md` says how to connect an
assistant and what the tools offer; the owner's steps to register it are in
`docs/deploy-runbook.md`, "MCP: register, connect, check".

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
to `main`, and reports six checks: `Go`, `Go (musl)`, `Image`, `Secrets`,
`CLI` and `Web`. What each runs, and the ruleset that requires them, are
in the root `CLAUDE.md`, "Repository".
`.github/workflows/release.yml` runs only on a pushed version tag, and
publishes the command-line client's release (`docs/deploy-runbook.md`,
"Releasing the command-line client").

## Deploying

Gray runs on the owner's GKE platform, deployed by ArgoCD: staging at
`https://staging.graytasks.com`, reachable only on the tailnet, and
production at `https://app.graytasks.com`, through a Cloudflare tunnel.
Every push to `main` builds an image that staging takes by itself;
`bif promote gray` gives production the image staging runs, and a
Kubernetes Job applies the release's migrations before the new server
starts. `docs/deploy-runbook.md` is the owner's runbook: how a release
reaches production, the environment's configuration, applying migrations
and recovering from a failed one, backups, rolling back, and everything
else done by hand.
