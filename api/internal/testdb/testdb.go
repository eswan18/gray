// Package testdb gives tests their own Postgres database, built by running
// the real migrations as a non-superuser owner that mirrors Neon's
// neondb_owner (spec 10).
//
// Each test binary starts one postgres:18-alpine container on first use;
// Testcontainers' reaper removes it when the binary exits. When Docker
// answers that the image does not exist, which a create racing another
// binary's pull of it can be told, the start pulls it and tries once more
// (startPostgres); and a start that still fails, whatever with (a timeout
// under load, most often), is tried once more as a whole (startTwice).
// Every call then creates a new database in that container. Roles are
// cluster-wide, so all databases in one binary share gray_owner, gray_app
// and the rest.
//
// Every database is created from template0 with the builtin provider's
// C.UTF-8 as its default collation, as README tells a local database to be
// and as the deploy creates one: the container's own default, libc's
// en_US.utf8, is one the schema safety check's collation: rule refuses.
// FreshLibc makes a database with a libc locale instead, for the tests of
// that rule.
//
// Without Docker, a test that asks for a database is skipped, unless the
// environment variable GRAY_REQUIRE_DOCKER is 1, as it is in CI; then it
// fails.
package testdb

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/eswan18/gray/api/internal/migrate"
)

const (
	image     = "postgres:18-alpine"
	ownerRole = "gray_owner"
	appRole   = "gray_app"
)

// DB is one test database. Owner connects as gray_owner, which owns
// everything and bypasses row-level security; use it only to seed and
// assert. App connects as gray_app.
type DB struct {
	OwnerURL, AppURL string
	Owner, App       *pgxpool.Pool

	name string // the database's name
}

// builtinLocale is how every database is created but FreshLibc's: from
// template0, which any locale may be created from, with the builtin
// provider's C.UTF-8, which compares text by code point, in time bounded by
// its length.
const builtinLocale = `TEMPLATE template0 LOCALE_PROVIDER builtin BUILTIN_LOCALE 'C.UTF-8'`

// Fresh returns a new, fully migrated database with gray_app able to log in.
// When Docker is unavailable it skips the test, or fails it if
// GRAY_REQUIRE_DOCKER is 1.
func Fresh(t testing.TB) *DB {
	t.Helper()
	db := newDB(t, migrate.Up, builtinLocale)
	if os.Getenv(collideEnv) == "1" {
		CollideTaskIDs(t, db)
	}
	return db
}

// collideEnv names the environment variable that, set to 1, makes Fresh
// give each database CollideTaskIDs' ids (api/CLAUDE.md, "Tests").
const collideEnv = "GRAY_TASK_IDS_COLLIDE"

// CollideTaskIDs makes the id of each task gray_app makes in db "d00d", a
// zero for each task its maker can see (every task a short id counts,
// deleted ones too), "1", then random digits. The short id a task has as
// it is made, "d00d" and its zeros, then begins every id made after it and
// names them all, where with random ids it names a later task one time in
// 65,536 for each task made; a short id read again still names its task
// alone. Past a maker's 26th task, and for the owner's inserts, ids are
// random.
func CollideTaskIDs(t testing.TB, db *DB) {
	t.Helper()
	_, err := db.Owner.Exec(context.Background(), `
		CREATE FUNCTION gray.colliding_task_id() RETURNS uuid LANGUAGE plpgsql VOLATILE AS $f$
		DECLARE
			n int;
		BEGIN
			IF current_user <> 'gray_app' THEN
				RETURN gen_random_uuid();
			END IF;
			SELECT count(*) INTO n FROM gray.tasks;
			IF n > 26 THEN
				RETURN gen_random_uuid();
			END IF;
			RETURN ('d00d' || repeat('0', n) || '1' || left(replace(gen_random_uuid()::text, '-', ''), 27 - n))::uuid;
		END
		$f$;
		REVOKE EXECUTE ON FUNCTION gray.colliding_task_id() FROM PUBLIC;
		GRANT EXECUTE ON FUNCTION gray.colliding_task_id() TO gray_app;
		ALTER TABLE gray.tasks ALTER COLUMN id SET DEFAULT gray.colliding_task_id();`)
	if err != nil {
		t.Fatalf("testdb: colliding task ids: %v", err)
	}
}

// AtVersion is Fresh with a database migrated only as far as version, for
// tests of a later migration against a database it has yet to run on.
func AtVersion(t testing.TB, version uint) *DB {
	t.Helper()
	return newDB(t, func(ctx context.Context, databaseURL string) error {
		return migrate.UpTo(ctx, databaseURL, version)
	}, builtinLocale)
}

// FreshLibc is Fresh with a database whose default collation is the libc
// locale named, such as en_US.utf8, which postgres:18-alpine accepts as a
// name. It is for the tests of the safety check's collation: rule, which
// refuses every libc locale but C, POSIX and C.UTF-8.
func FreshLibc(t testing.TB, locale string) *DB {
	t.Helper()
	return newDB(t, migrate.Up, `TEMPLATE template0 LOCALE_PROVIDER libc LOCALE `+quoteLiteral(locale))
}

// Unmigrated returns a new, empty database owned by gray_owner. App and
// AppURL are unset. When Docker is unavailable it skips the test, or fails it
// if GRAY_REQUIRE_DOCKER is 1.
func Unmigrated(t testing.TB) *DB {
	t.Helper()
	return newDB(t, nil, builtinLocale)
}

// quoteLiteral is s as an SQL string literal.
func quoteLiteral(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

// cluster is the container shared by every database in this test binary.
type cluster struct {
	// superURL connects as the container's superuser to the postgres
	// database. It is used only to create gray_owner and test databases.
	superURL      *url.URL
	ownerPassword string
	// ctr is the container, in which tests run Postgres's own client
	// programs (container.go).
	ctr *postgres.PostgresContainer
	// appPassword is generated once per binary and never rotated: roles are
	// cluster-wide, so changing it would break earlier databases' AppURL.
	appPassword string
}

var (
	clusterOnce sync.Once
	shared      *cluster
	sharedErr   error

	// roleMu serialises the steps that change cluster-wide roles. Concurrent
	// migrations in different databases would race to create and alter the
	// same role rows.
	roleMu sync.Mutex
)

// errDockerUnavailable marks a cluster start that failed because there is
// no Docker to run the container in.
var errDockerUnavailable = errors.New("docker is unavailable")

// requireDockerEnv names the environment variable that, set to 1, makes a
// test that needs Docker fail instead of skip when Docker is unavailable. CI
// sets it, so no database test can skip there unnoticed.
const requireDockerEnv = "GRAY_REQUIRE_DOCKER"

// dockerRequired reports whether GRAY_REQUIRE_DOCKER is set to 1.
func dockerRequired() bool {
	return os.Getenv(requireDockerEnv) == "1"
}

// dockerMissing ends t, which needs Docker, when Docker is unavailable
// because of cause: it fails t when require is set and skips it otherwise.
func dockerMissing(t testing.TB, require bool, cause error) {
	t.Helper()
	if require {
		t.Fatalf("testdb: this test needs Docker, and %s=1 forbids skipping it: %v",
			requireDockerEnv, cause)
	} else {
		t.Skipf("testdb: skipping, this test needs Docker: %v", cause)
	}
}

func getCluster(t testing.TB) *cluster {
	t.Helper()
	clusterOnce.Do(func() { shared, sharedErr = startCluster() })
	if errors.Is(sharedErr, errDockerUnavailable) {
		dockerMissing(t, dockerRequired(), sharedErr)
	}
	if sharedErr != nil {
		t.Fatalf("testdb: %v", sharedErr)
	}
	return shared
}

// startTry is how long one try at starting the container may take.
const startTry = 3 * time.Minute

func startCluster() (*cluster, error) {
	// Two tries at the start and a minute for the rest.
	ctx, cancel := context.WithTimeout(context.Background(), 2*startTry+time.Minute)
	defer cancel()

	if err := dockerHealth(ctx); err != nil {
		return nil, fmt.Errorf("%w: %w", errDockerUnavailable, err)
	}

	superPassword, err := randomHex(16)
	if err != nil {
		return nil, err
	}
	ctr, err := startTwice(ctx, os.Stderr, startTry, func(ctx context.Context) (*postgres.PostgresContainer, error) {
		return startPostgres(ctx, func(ctx context.Context) (*postgres.PostgresContainer, error) {
			return postgres.Run(ctx, image,
				postgres.WithDatabase("postgres"),
				postgres.WithUsername("postgres"),
				postgres.WithPassword(superPassword),
				postgres.BasicWaitStrategies(),
			)
		}, pullWithDocker)
	}, removeContainer)
	if err != nil {
		return nil, fmt.Errorf("start %s container: %w", image, err)
	}
	connString, err := ctr.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		return nil, fmt.Errorf("get container connection string: %w", err)
	}
	superURL, err := url.Parse(connString)
	if err != nil {
		return nil, fmt.Errorf("parse container connection string: %w", err)
	}

	c := &cluster{superURL: superURL, ctr: ctr}
	if c.ownerPassword, err = randomHex(16); err != nil {
		return nil, err
	}
	if c.appPassword, err = randomHex(16); err != nil {
		return nil, err
	}

	// The test owner mirrors neondb_owner: it can create roles and bypasses
	// RLS, but is not a superuser (spec 10).
	err = c.superExec(ctx, fmt.Sprintf(
		`CREATE ROLE %s LOGIN CREATEROLE BYPASSRLS NOSUPERUSER PASSWORD '%s'`,
		ownerRole, c.ownerPassword))
	if err != nil {
		return nil, fmt.Errorf("create %s: %w", ownerRole, err)
	}
	return c, nil
}

// startTwice runs start, and runs it once more when it fails, each try
// under a context of its own that ends after try, and returns the first
// container that starts. It removes what a failed try left (remove, given
// the try's container, which may be the zero value), and says on log how
// long each failed try took, and the one after it.
//
// Under load, a start has failed though nothing was wrong but time: the
// reaper's start timed out, and the wait for the server to be ready, and a
// creation has taken 53 seconds. Every test in the binary fails with its
// start, so one try more is worth its wait.
func startTwice[C any](ctx context.Context, log io.Writer, try time.Duration,
	start func(context.Context) (C, error), remove func(C)) (C, error) {
	var first error
	for n := 1; ; n++ {
		began := time.Now()
		tryCtx, cancel := context.WithTimeout(ctx, try)
		ctr, err := start(tryCtx)
		cancel()
		took := time.Since(began).Round(time.Millisecond)
		switch {
		case err == nil && n == 1:
			return ctr, nil
		case err == nil:
			fmt.Fprintf(log, "testdb: %s started on the second try, in %s\n", image, took)
			return ctr, nil
		}
		fmt.Fprintf(log, "testdb: try %d of 2 at starting %s failed after %s: %v\n", n, image, took, err)
		remove(ctr)
		if n == 2 {
			var none C
			return none, fmt.Errorf("%w; and once more: %w", first, err)
		}
		first = err
	}
}

// removeContainer removes a container that failed to start, if one was
// created; the reaper would remove it when the binary exits.
func removeContainer(ctr *postgres.PostgresContainer) {
	if ctr != nil {
		_ = testcontainers.TerminateContainer(ctr)
	}
}

// dockerHealth reports whether a Docker daemon is reachable.
func dockerHealth(ctx context.Context) (err error) {
	provider, err := testcontainers.ProviderDefault.GetProvider()
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, provider.Close()) }()
	return provider.Health(ctx)
}

// newDB creates a database with locale, the CREATE DATABASE options that
// set its encoding's locale, and migrates it with apply unless apply is nil.
func newDB(t testing.TB, apply func(ctx context.Context, databaseURL string) error, locale string) *DB {
	t.Helper()
	c := getCluster(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	suffix, err := randomHex(8)
	if err != nil {
		t.Fatalf("testdb: %v", err)
	}
	name := "gray_test_" + suffix
	err = c.superExec(ctx, fmt.Sprintf(`CREATE DATABASE %s OWNER %s %s`,
		pgx.Identifier{name}.Sanitize(), ownerRole, locale))
	if err != nil {
		t.Fatalf("testdb: create database %s: %v", name, err)
	}

	db := &DB{OwnerURL: c.url(ownerRole, c.ownerPassword, name), name: name}
	if apply != nil {
		roleMu.Lock()
		err := apply(ctx, db.OwnerURL)
		roleMu.Unlock()
		if err != nil {
			t.Fatalf("testdb: migrate database %s: %v", name, err)
		}
	}

	db.Owner = connect(t, ctx, db.OwnerURL, ownerRole)
	if apply == nil {
		return db
	}

	if err := enableAppLogin(ctx, db.Owner, c.appPassword); err != nil {
		t.Fatalf("testdb: %v", err)
	}
	db.AppURL = c.url(appRole, c.appPassword, name)
	db.App = connect(t, ctx, db.AppURL, appRole)
	return db
}

// enableAppLogin runs as gray_owner, which created gray_app and so holds
// ADMIN OPTION on it.
func enableAppLogin(ctx context.Context, owner *pgxpool.Pool, password string) error {
	roleMu.Lock()
	defer roleMu.Unlock()
	_, err := owner.Exec(ctx, fmt.Sprintf(`ALTER ROLE %s LOGIN PASSWORD '%s'`, appRole, password))
	if err != nil {
		return fmt.Errorf("enable %s login: %w", appRole, err)
	}
	return nil
}

// connect opens a pool, checks that it can log in, and closes it when the
// test ends.
func connect(t testing.TB, ctx context.Context, connString, role string) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.New(ctx, connString)
	if err != nil {
		t.Fatalf("testdb: open %s pool: %v", role, err)
	}
	t.Cleanup(pool.Close)
	if err := pool.Ping(ctx); err != nil {
		t.Fatalf("testdb: connect as %s: %v", role, err)
	}
	return pool
}

// NewUser signs up a new user through gray.ensure_user, as gray_app, with a
// random idp_user_id, and returns the user's id.
func (db *DB) NewUser(t testing.TB, timezone string) uuid.UUID {
	t.Helper()
	suffix, err := randomHex(16)
	if err != nil {
		t.Fatalf("testdb: %v", err)
	}
	var id uuid.UUID
	err = db.App.QueryRow(context.Background(), `SELECT gray.ensure_user($1, $2, $3)`,
		"test|"+suffix, "Test user", timezone).Scan(&id)
	if err != nil {
		t.Fatalf("testdb: create user: %v", err)
	}
	return id
}

// PersonalProject returns the personal project of userID, read as that user.
func (db *DB) PersonalProject(t testing.TB, userID uuid.UUID) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	err := db.AsUser(t, userID, func(tx pgx.Tx) error {
		return tx.QueryRow(context.Background(),
			`SELECT personal_project_id FROM gray.users WHERE id = $1`, userID).Scan(&id)
	})
	if err != nil {
		t.Fatalf("testdb: read personal project of user %s: %v", userID, err)
	}
	return id
}

// AsUser runs fn in a gray_app transaction whose app.current_user_id is
// userID, set transaction-locally as the server sets it (spec 5.3). It
// commits when fn returns nil and rolls back otherwise, and returns fn's or
// the commit's error.
func (db *DB) AsUser(t testing.TB, userID uuid.UUID, fn func(tx pgx.Tx) error) error {
	t.Helper()
	setting := userID.String()
	return db.inAppTx(t, &setting, fn)
}

// AsNobody is AsUser for a transaction that never sets app.current_user_id.
func (db *DB) AsNobody(t testing.TB, fn func(tx pgx.Tx) error) error {
	t.Helper()
	return db.inAppTx(t, nil, fn)
}

// AsSetting is AsUser with app.current_user_id set to raw, which need not be
// a uuid.
func (db *DB) AsSetting(t testing.TB, raw string, fn func(tx pgx.Tx) error) error {
	t.Helper()
	return db.inAppTx(t, &raw, fn)
}

// inAppTx begins a transaction on App, sets app.current_user_id to *setting
// for that transaction unless setting is nil, and runs fn. It commits when fn
// returns nil and rolls back otherwise, and returns fn's or the commit's
// error. Failing to begin, to set the setting or to roll back fails the test.
func (db *DB) inAppTx(t testing.TB, setting *string, fn func(tx pgx.Tx) error) error {
	t.Helper()
	ctx := context.Background()
	tx, err := db.App.Begin(ctx)
	if err != nil {
		t.Fatalf("testdb: begin %s transaction: %v", appRole, err)
	}
	// Releases the connection if fn panics or calls t.FailNow, which return
	// past the rollback and commit below. After either of those it is a no-op
	// whose error (pgx.ErrTxClosed) is deliberately ignored.
	defer func() { _ = tx.Rollback(ctx) }()
	if setting != nil {
		_, err = tx.Exec(ctx, `SELECT set_config('app.current_user_id', $1, true)`, *setting)
		if err != nil {
			rollback(t, ctx, tx)
			t.Fatalf("testdb: set app.current_user_id: %v", err)
		}
	}
	if err := fn(tx); err != nil {
		rollback(t, ctx, tx)
		return err
	}
	return tx.Commit(ctx)
}

// grayTables are the tables in schema gray, for the statistics helpers.
var grayTables = []string{"gray.users", "gray.projects", "gray.project_members", "gray.tasks",
	"gray.task_events", "gray.labels", "gray.task_labels", "gray.comments", "gray.filters"}

// Unanalyzed turns autovacuum off on every table in gray, as the owner, so
// that the database stays as one Postgres has never analyzed however many
// rows it gets, and fails the test if any table has statistics already.
// Call it before seeding. It changes this database's tables, not a role.
func (db *DB) Unanalyzed(t testing.TB) {
	t.Helper()
	ctx := context.Background()
	for _, table := range grayTables {
		if _, err := db.Owner.Exec(ctx, `ALTER TABLE `+table+` SET (autovacuum_enabled = false)`); err != nil {
			t.Fatalf("testdb: turn autovacuum off on %s: %v", table, err)
		}
	}
	db.RequireNoStatistics(t)
}

// RequireNoStatistics fails the test if Postgres holds statistics on any
// column of a table in gray.
func (db *DB) RequireNoStatistics(t testing.TB) {
	t.Helper()
	var n int
	if err := db.Owner.QueryRow(context.Background(),
		`SELECT count(*) FROM pg_stats WHERE schemaname = 'gray'`).Scan(&n); err != nil {
		t.Fatalf("testdb: read pg_stats: %v", err)
	}
	if n != 0 {
		t.Fatalf("testdb: %d columns in gray have statistics; the database is not unanalyzed", n)
	}
}

// Analyze gathers statistics on every table in gray, as the owner. A table
// under 30,000 rows (300 times the default statistics target) is read
// whole, so its statistics are the same on every run.
func (db *DB) Analyze(t testing.TB) {
	t.Helper()
	if _, err := db.Owner.Exec(context.Background(), `ANALYZE `+strings.Join(grayTables, ", ")); err != nil {
		t.Fatalf("testdb: analyze: %v", err)
	}
}

// LimitCPU limits the container this database lives in to cpus CPUs with
// docker update, for a measurement made by hand. The container is every
// database's in this test binary, so a test that calls it runs alone
// (-run). It finds the container by the host port in OwnerURL.
func (db *DB) LimitCPU(t testing.TB, cpus string) {
	t.Helper()
	u, err := url.Parse(db.OwnerURL)
	if err != nil {
		t.Fatalf("testdb: parse the owner's URL: %v", err)
	}
	out, err := exec.Command("docker", "ps", "--format", "{{.ID}} {{.Ports}}").Output()
	if err != nil {
		t.Fatalf("testdb: docker ps: %v", err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		id, ports, _ := strings.Cut(line, " ")
		if strings.Contains(ports, ":"+u.Port()+"->5432/tcp") {
			if out, err := exec.Command("docker", "update", "--cpus", cpus, id).CombinedOutput(); err != nil {
				t.Fatalf("testdb: docker update --cpus %s %s: %v: %s", cpus, id, err, out)
			}
			return
		}
	}
	t.Fatalf("testdb: no container publishes port %s", u.Port())
}

func rollback(t testing.TB, ctx context.Context, tx pgx.Tx) {
	t.Helper()
	if err := tx.Rollback(ctx); err != nil {
		t.Fatalf("testdb: roll back %s transaction: %v", appRole, err)
	}
}

func (c *cluster) superExec(ctx context.Context, sql string) (err error) {
	conn, err := pgx.Connect(ctx, c.superURL.String())
	if err != nil {
		return fmt.Errorf("connect as superuser: %w", err)
	}
	defer func() { err = errors.Join(err, conn.Close(ctx)) }()
	_, err = conn.Exec(ctx, sql)
	return err
}

// url returns a connection string to database on the container as role.
func (c *cluster) url(role, password, database string) string {
	u := *c.superURL
	u.User = url.UserPassword(role, password)
	u.Path = "/" + database
	return u.String()
}

func randomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate random bytes: %w", err)
	}
	return hex.EncodeToString(b), nil
}
