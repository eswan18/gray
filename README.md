# Gray Tasks

Task management that fades into the background.

Gray Tasks is an open-source to-do app. Its defining feature is that you
filter your tasks with a real SQL `WHERE` clause, run against a public view
of your tasks, instead of learning a bespoke query language.

So far this repository holds the database layer: the Postgres schema, its
roles and row-level security policies, a migration runner, a schema safety
check, and the tests that prove one user cannot reach another's data. The
server, CLI and web app are not built yet.

## Layout

- `api/` is the Go module `github.com/eswan18/gray/api`.
  - `cmd/gray-server/` is the server binary. Its only subcommand today is
    `migrate`.
  - `migrations/` holds the SQL migrations, `NNNN_name.up.sql`, which are
    embedded in the binary. There are no down migrations.
  - `internal/migrate/` applies the embedded migrations.
  - `internal/schemacheck/` is the schema safety check: given a database
    connection, it lists every way the schema has become unsafe to serve
    from, such as a table without row-level security or a view whose owner
    could bypass it. Every view must be either `security_invoker` or owned
    by `gray_views`, a role that cannot bypass row-level security. The
    existing views are owned by `gray_views` and are not `security_invoker`,
    and a view in `api` cannot be `security_invoker`: such a view checks its
    tables against the role reading it, and the role that runs users'
    filters holds no privilege on the tables.
  - `internal/testdb/` gives each test its own freshly migrated Postgres
    database.
  - `internal/dbtest/` tests the schema's behaviour: isolation between users,
    privileges, constraints, functions, the views and the filter role.
    `internal/dbtest/nologin/` is a package of its own so that its test
    binary meets a database cluster where the roles do not exist yet.
- `docs/superpowers/specs/` and `docs/superpowers/plans/` hold the design
  documents and implementation plans.
- `.github/workflows/pr-checks.yml` runs formatting, vet, the tests and a
  secret scan of the full git history on every pull request and every push
  to `main`. It also runs the filter parser's tests on Alpine (musl), whose
  small default thread stacks are the parser's worst case.

## Running the tests

You need Go (the version is in `api/go.mod`), a C compiler, because the
filter parser is a C library built with cgo, and a running Docker daemon.

```sh
cd api
gofmt -l .          # prints nothing when every file is formatted
go vet ./...
go test -count=1 ./...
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
- `TestCheckForeignTable` always skips: creating a foreign table needs a
  foreign data wrapper, which only a superuser can create. The tests use a
  superuser only to create the owner role and the test databases. Migrations
  and seeding run as the owner, which cannot create a foreign data wrapper,
  and the behaviour under test runs as `gray_app`, the role the server uses.

## Applying migrations

From `api/`, with the database owner's connection string in `DATABASE_URL`:

```sh
DATABASE_URL='postgres://<owner-role>:<password>@<host>/<database>' go run ./cmd/gray-server migrate
```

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
