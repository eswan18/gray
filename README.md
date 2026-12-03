# Gray Tasks

Task management that fades into the background.

Gray Tasks is an open-source to-do app. Its defining feature is that you
filter your tasks with a real SQL `WHERE` clause, run against a public view
of your tasks, instead of learning a bespoke query language.

So far this repository holds the database layer (the Postgres schema, its
roles and row-level security policies, a migration runner, a schema safety
check, and the tests that prove one user cannot reach another's data), the
server, with its JSON API, and what deploys it: the image, its Cloud Build
configurations and the Kubernetes manifests (see "Deploying"). The CLI and
web app are not built yet.

## Layout

- `api/` is the Go module `github.com/eswan18/gray/api`.
  - `cmd/gray-server/` is the server binary, with two subcommands: `serve`
    runs the API, and `migrate` applies the migrations.
  - `cmd/gentypes/` writes the web app's TypeScript types from the Go wire
    types (see "Generated TypeScript types").
  - `internal/api/` is the HTTP API: the route table, what each route is
    behind, and one thin handler per operation. `internal/ops/` holds the
    operations, `internal/store/` their SQL, `internal/auth/` sign-in,
    `internal/httpx/` the HTTP plumbing and the error codes,
    `internal/config/` the environment, `internal/db/` the connection pool,
    `internal/filter/` the filter's checks and cost model,
    `internal/filter/pgparse/` the Postgres parser (the only package that
    imports it), `internal/rules/` the repeat rules, and `wire/` the request
    and response types, with the generated `wire/types.gen.ts`.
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
- `Dockerfile` builds the server's image; `.dockerignore` is an allow-list
  that sends only `api/` to the build.
- `scripts/smoke-image.sh` is the image's smoke test.
- `cloudbuild.yaml` and `cloudbuild-preview.yaml` are the mainline and the
  preview builds Cloud Build runs.
- `k8s/` holds the Kubernetes manifests: `base/` (what every environment
  and every preview shares), the `staging/` and `prod/` overlays, and
  `argocd/` (the Applications and staging's Image Updater, applied by hand).
- `Makefile` has the targets `types`, `types-check`, `image` and
  `smoke-image`.
- `docs/superpowers/specs/` and `docs/superpowers/plans/` hold the design
  documents and implementation plans. The server's is
  `docs/superpowers/specs/2026-11-30-server-design.md`.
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
```

Each test binary starts one `postgres:18-alpine` container through
Testcontainers, and each test creates its own database in it by running the
real migrations. They run as an owner role that, like Neon's `neondb_owner`,
can create roles and bypass row-level security but is not a superuser: a
superuser would hide ownership and grant mistakes.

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
- The fuzzer writes any input that fails to
  `api/internal/filter/testdata/fuzz/FuzzParse/`; commit it, once fixed, as a
  seed.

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
| `CLI_CLIENT_ID` | no | | The CLI's client id at identity, which `GET /api/v1/config` gives to anyone so the CLI can start a sign-in. Not secret |
| `ALLOWED_USER_IDS` | no | | Comma-separated identity user ids (`sub`) that may sign in; empty means anyone with an identity account |
| `ENV` | no | `local` | The environment's name, which `GET /api/v1/config` reports; `prod` or `production` makes cookies `Secure` even over plain http |
| `LOG_LEVEL` | no | `info` | `debug`, `info`, `warn` or `error` |
| `HOST`, `PORT` | no | every interface, `3000` | Where to listen |
| `SHUTDOWN_DELAY` | no | `5s` | How long the server keeps serving, not ready, after SIGINT or SIGTERM, before it drains: a Go duration from `0s` to `1m`. The platform's grace period must exceed it plus 20 seconds |
| `WEB_DIST` | no | `./web/dist` | The built web app. Read, but not used until the web app exists |
| `SENTRY_DSN` | no | | Read, but not used yet: Sentry is not wired in. Secret |

`GRAY_REQUIRE_DOCKER` is for the tests only, and `DATABASE_URL_FILE` for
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
  statements, ran out of time. A row the caller may not see is 404,
  exactly as if it did not exist.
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
- **Filters.** `GET /api/v1/tasks?where=...` takes a SQL `WHERE` clause over
  `api.tasks`, which the server checks against an allowlist and a cost
  model, rebuilds, and runs as a role that can read only the caller's tasks.
  A filter compares text in byte order, which is Unicode code point order,
  whatever the language: `'B' < 'a'`, and `'Z' < 'a' < 'é'`. Regular
  expressions (`~`, `SIMILAR TO`, the `regexp_` functions) are not
  supported; use `LIKE` or `ILIKE`. A filter that runs out of its time is
  a `VALIDATION_ERROR` saying it took too long.

## Generated TypeScript types

`api/wire/types.gen.ts` holds the TypeScript types of every request and
response, and the union of the error codes, generated from the Go types in
`api/wire` and the constants in `api/internal/httpx`. Never edit it by hand.
After changing a wire type or an error code, run, from the repository root:

```sh
make types          # writes api/wire/types.gen.ts
make types-check    # fails, showing what differs, when it is stale; CI runs it
```

A new struct in `api/wire` must be added to `wire.Types()`, and a patch
member the server refuses as null to `wire.NonNullable()`; tests fail until
it is. Once the web app exists the file moves to `web/src/api/types.gen.ts`
(`TYPES_FILE` in the `Makefile`).

## Continuous integration

`.github/workflows/pr-checks.yml` runs on every pull request and every push
to `main`, as four jobs:

- **`Go`:** `gofmt`, `go vet`, `make types-check`, the tests, the tests
  again under the race detector, and 30 seconds of fuzzing the filter
  parser, all with cgo and Docker. It installs a pinned `kustomize`,
  checked against its SHA-256, so the manifest tests run here too and
  cannot skip.
- **`Go (musl)`:** the filter parser's and the filter's tests on Alpine,
  whose small default thread stacks are the parser's worst case.
- **`Image`:** builds the image from the `Dockerfile`, with no registry
  and no cache, and runs `scripts/smoke-image.sh` against it. It pushes
  nothing.
- **`Secrets`:** a secret scan of the full git history.

The `main` ruleset should require `Go` and `Secrets` by name. `Go (musl)`
and `Image` are not required yet: add each to the ruleset once it has
reported on a pull request, since a rule that names a check that has never
run waits for it forever. Keep all four names stable, for the same reason.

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
| `ENV`, `APP_BASE_URL`, `IDP_PUBLIC_URL`, `IDP_BASE_URL`, `IDP_AUDIENCE`, `API_RESOURCE_URL`, `CLI_CLIENT_ID`, `ALLOWED_USER_IDS`, `DATABASE_MAX_CONNS` | `gray-<env>-env-config` (`k8s/<env>/configmap-env.yaml`) |
| `DATABASE_URL`, `IDP_CLIENT_ID`, `IDP_CLIENT_SECRET` | the Secret `gray-<env>-secrets`, which the class of the same name syncs from Secret Manager |
| `DATABASE_URL_FILE` | the `gray-migrate` Job only, naming the file its own class mounts |

`SHUTDOWN_DELAY`, `LOG_LEVEL`, `HOST`, `WEB_DIST` and `SENTRY_DSN` are not
set, so they keep their defaults. The pod's 40-second grace period is
sized for `SHUTDOWN_DELAY`'s default of 5 seconds plus the 20-second
drain. No ConfigMap may hold a secret or `DATABASE_URL_FILE`.

### Checking the deployment's files

```sh
cd api && GRAY_REQUIRE_KUSTOMIZE=1 go test -count=1 ./internal/deploytest/
make smoke-image                          # from the root; needs docker, curl and openssl
make smoke-image PLATFORM=linux/amd64     # the cluster's architecture, emulated on an arm64 machine
```

The manifest tests render every overlay, the base on its own and the base
as bifrost renders a preview, and check what a careless edit would break:
the preview constraints above, the sync waves, that the owner's connection
string reaches only the Job and only as a file, that each environment
names only its own secrets, and that each environment's and a preview's
configuration loads through `internal/config`.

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
  pause waits for the database to resume (a few hundred milliseconds, by
  Neon's account). A resume slower than the server's 5-second connect
  timeout would fail that one request with `500 DATABASE_ERROR`.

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
error together with the text of the failing migration. Every later run
refuses to go on: it exits 1 and logs, for version 4,
`Dirty database version 4. Fix and force version.` The schema safety check
reports the same state as a `migration:` problem.

There are no down migrations, so recovery is by hand:

1. Find and fix the cause of the failure.
2. Repair whatever the failed migration left half-done. The runner sends
   each migration file to Postgres as one batch of statements, which
   Postgres runs as a single transaction, so a migration that failed on one
   of its statements normally left none of its changes behind. If the
   command was stopped instead, by its time limit, a signal or the platform,
   the migration may have committed just before the stop. Check which of its
   changes exist. The database must end either exactly as the previous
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
