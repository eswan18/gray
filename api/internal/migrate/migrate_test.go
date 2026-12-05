package migrate_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/url"
	"slices"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/golang-migrate/migrate/v4/database"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/migrate"
	"github.com/eswan18/gray/api/internal/testdb"
)

func TestUpAppliesEverythingAndIsRepeatable(t *testing.T) {
	db := testdb.Unmigrated(t)
	ctx := context.Background()
	require.NoError(t, migrate.Up(ctx, db.OwnerURL))
	require.NoError(t, migrate.Up(ctx, db.OwnerURL)) // nothing pending: still nil

	var version uint
	var dirty bool
	require.NoError(t, db.Owner.QueryRow(ctx,
		`SELECT version, dirty FROM public.schema_migrations`).Scan(&version, &dirty))
	assert.Equal(t, migrate.LatestVersion(), version)
	assert.False(t, dirty)
}

// Several runs that start together on one database, as when two copies of
// the server deploy at once, apply each migration once: golang-migrate's
// advisory lock makes every run but one wait, and each waiting run then finds
// nothing pending. A migration applied twice would fail, since 0001 creates
// schemas that already exist.
func TestUpConcurrentRunsApplyEachMigrationOnce(t *testing.T) {
	const runs = 8
	db := testdb.Unmigrated(t)
	ctx := context.Background()

	start := make(chan struct{})
	errs := make([]error, runs)
	var wg sync.WaitGroup
	for i := range runs {
		wg.Go(func() {
			<-start
			errs[i] = migrate.Up(ctx, db.OwnerURL)
		})
	}
	close(start)
	wg.Wait()
	for i, err := range errs {
		assert.NoError(t, err, "run %d", i)
	}

	rows, err := db.Owner.Query(ctx, `SELECT version, dirty FROM public.schema_migrations`)
	require.NoError(t, err)
	type state struct {
		Version uint
		Dirty   bool
	}
	states, err := pgx.CollectRows(rows, pgx.RowToStructByPos[state])
	require.NoError(t, err)
	assert.Equal(t, []state{{migrate.LatestVersion(), false}}, states)
}

// Roles are cluster-wide, so the migrations of a second database in the same
// cluster meet them already created and must not try to create them again.
func TestUpOnSecondDatabaseInSameCluster(t *testing.T) {
	testdb.Fresh(t)
	testdb.Fresh(t) // fails the test itself if migrate.Up errors
}

// record is a row of public.schema_migrations.
type record struct {
	Version uint
	Dirty   bool
}

// records reads public.schema_migrations.
func records(t *testing.T, db *testdb.DB) []record {
	t.Helper()
	rows, err := db.Owner.Query(context.Background(), `SELECT version, dirty FROM public.schema_migrations`)
	require.NoError(t, err)
	got, err := pgx.CollectRows(rows, pgx.RowToStructByPos[record])
	require.NoError(t, err)
	return got
}

// tableExists reports whether table exists in db.
func tableExists(t *testing.T, db *testdb.DB, table string) bool {
	t.Helper()
	var exists bool
	require.NoError(t, db.Owner.QueryRow(context.Background(), `SELECT to_regclass($1) IS NOT NULL`, table).Scan(&exists))
	return exists
}

// waitForTheTest is a statement that makes a migration file wait until the
// test lets it go on (whileWaiting).
const waitForTheTest = `SELECT pg_advisory_xact_lock(4242, 4242);`

// whileWaiting runs up while the test holds the advisory lock that
// waitForTheTest waits for, runs during once a migration file waits for it,
// then lets the file go on, and returns up's error.
func whileWaiting(t *testing.T, db *testdb.DB, up func() error, during func(ctx context.Context)) error {
	t.Helper()
	ctx := context.Background()
	conn, err := db.Owner.Acquire(ctx)
	require.NoError(t, err)
	defer conn.Release()
	_, err = conn.Exec(ctx, `SELECT pg_advisory_lock(4242, 4242)`)
	require.NoError(t, err)
	done := make(chan error, 1)
	go func() { done <- up() }()
	// A deadline that only bounds a hang. pg_locks shows every database's
	// locks, and parallel subtests wait for the same key in theirs, so only
	// a waiter in this database counts: another's had let a file go on
	// before it was even marked dirty.
	deadline := time.Now().Add(time.Minute)
	for waiting := false; !waiting; {
		select {
		case err := <-done:
			require.FailNow(t, "the migration ended before it waited", "%v", err)
		default:
		}
		require.True(t, time.Now().Before(deadline), "the migration never waited")
		require.NoError(t, db.Owner.QueryRow(ctx, `SELECT EXISTS (SELECT FROM pg_locks WHERE locktype = 'advisory'
			AND database = (SELECT oid FROM pg_database WHERE datname = current_database())
			AND classid = 4242 AND objid = 4242 AND objsubid = 2 AND NOT granted)`).Scan(&waiting))
		if !waiting {
			time.Sleep(20 * time.Millisecond)
		}
	}
	during(ctx)
	_, err = conn.Exec(ctx, `SELECT pg_advisory_unlock(4242, 4242)`)
	require.NoError(t, err)
	return <-done
}

// A migration that fails only because a request held a table it needed,
// SQLSTATE 55P03 or 40P01, has been rolled back whole when its file is one
// transaction, so Up records the previous version again, not dirty, and
// still fails; the next run starts the migration over. The first migration
// failing so leaves no version at all. Any other failure keeps
// golang-migrate's dirty mark, which refuses every later run until a person
// repairs it: another SQLSTATE, a statement timeout among them; a lock
// failure in a file Postgres may have committed part of; a lock failure
// recording the version after the file has committed, which comes from
// another query than the file; and one while the record names another
// version than the file's. Migration 0011 giving up on its locks is
// TestMembershipMigrationGivesUpAndIsRetried, in internal/dbtest.
func TestUpUndoesOnlyALockFailure(t *testing.T) {
	const first = `CREATE TABLE public.first ();`
	const second = `CREATE TABLE public.second ();`
	// The third is two statements, as a migration the recovery may undo
	// is, so that only the file check stops it being undone in its case.
	const third = `CREATE TABLE public.third (); COMMENT ON TABLE public.third IS 'the third';`
	file := func(sql string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(sql + "\n")} }
	failing := func(sql, condition string) *fstest.MapFile {
		return file(sql + "\nDO $$ BEGIN RAISE " + condition + "; END $$;")
	}
	for _, c := range []struct {
		name   string
		files  fstest.MapFS
		code   string
		record []record
		left   []string // what the failure left behind; every other table of first, second and third is absent
		says   string   // a part of the error's text, when the recovery explains itself
		// during, when set, runs while the file waits for the test
		// (whileWaiting), and returns what to do once Up has returned.
		during func(t *testing.T, ctx context.Context, db *testdb.DB) (after func())
	}{
		{name: "a deadlock", files: fstest.MapFS{"1_first.up.sql": file(first), "2_second.up.sql": failing(second, "deadlock_detected")},
			code: "40P01", record: []record{{1, false}}, left: []string{"public.first"}, says: "recorded again, not dirty"},
		{name: "a lock timeout", files: fstest.MapFS{"1_first.up.sql": file(first), "2_second.up.sql": failing(second, "lock_not_available")},
			code: "55P03", record: []record{{1, false}}, left: []string{"public.first"}, says: "recorded again, not dirty"},
		{name: "the first migration's lock timeout", files: fstest.MapFS{"1_first.up.sql": failing(first, "lock_not_available")},
			code: "55P03", record: []record{}, says: "recorded again, not dirty"},
		{name: "another error", files: fstest.MapFS{"1_first.up.sql": file(first), "2_second.up.sql": failing(second, "division_by_zero")},
			code: "22012", record: []record{{2, true}}, left: []string{"public.first"}},
		{name: "a statement timeout", files: fstest.MapFS{"1_first.up.sql": file(first), "2_second.up.sql": failing(second, "query_canceled")},
			code: "57014", record: []record{{2, true}}, left: []string{"public.first"}},
		{
			// The review's file: Postgres runs one statement outside a
			// transaction block, so the DO block's COMMIT keeps the table.
			name: "a lock failure in a file of one statement",
			files: fstest.MapFS{"1_first.up.sql": file(first),
				"2_second.up.sql": file(`DO $$ BEGIN CREATE TABLE public.second (); COMMIT; RAISE lock_not_available; END $$`)},
			code: "55P03", record: []record{{2, true}}, left: []string{"public.first", "public.second"},
			says: "it is 1 statement, which Postgres runs outside a transaction block",
		},
		{
			name: "a lock failure in a file that commits",
			files: fstest.MapFS{"1_first.up.sql": file(first),
				"2_second.up.sql": failing(second+"\nCOMMIT;\n"+third, "lock_not_available")},
			code: "55P03", record: []record{{2, true}}, left: []string{"public.first", "public.second"},
			says: "its statement 2 begins COMMIT",
		},
		{
			// The file runs and commits, and then recording it as done
			// waits for a request that holds public.schema_migrations, until
			// the file's own lock timeout: a lock failure, from another
			// query than the file's, after the migration committed. The
			// request still holds the table while Up returns, so a wrongful
			// undo could not record anything either:
			// TestUndoLockFailureActsOnlyOnItsFilesOwnError holds the check
			// on the query without it.
			name: "a lock failure recording the version",
			files: fstest.MapFS{"1_first.up.sql": file(first),
				"2_second.up.sql": file(second + "\n" + waitForTheTest + "\nSET lock_timeout = '100ms';")},
			code: "55P03", record: []record{{2, true}}, left: []string{"public.first", "public.second"},
			during: func(t *testing.T, ctx context.Context, db *testdb.DB) func() {
				tx, err := db.Owner.Begin(ctx)
				require.NoError(t, err)
				_, err = tx.Exec(ctx, `LOCK TABLE public.schema_migrations IN ACCESS SHARE MODE`)
				require.NoError(t, err)
				return func() { require.NoError(t, tx.Rollback(ctx)) }
			},
		},
		{
			// Someone records version 3 while 2 runs: the record is not the
			// failed file's, so nothing says the database is as 2's
			// predecessor left it.
			name: "a lock failure while the record names another version",
			files: fstest.MapFS{"1_first.up.sql": file(first),
				"2_second.up.sql": failing(second+"\n"+waitForTheTest, "lock_not_available"), "3_third.up.sql": file(third)},
			code: "55P03", record: []record{{3, true}}, left: []string{"public.first"},
			during: func(t *testing.T, ctx context.Context, db *testdb.DB) func() {
				_, err := db.Owner.Exec(ctx, `UPDATE public.schema_migrations SET version = 3`)
				require.NoError(t, err)
				return func() {}
			},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			db := testdb.Unmigrated(t)
			up := func() error { return migrate.UpFrom(ctx, db.OwnerURL, c.files) }
			var err error
			if c.during == nil {
				err = up()
			} else {
				var after func()
				err = whileWaiting(t, db, up, func(ctx context.Context) { after = c.during(t, ctx, db) })
				after()
			}
			assert.ErrorContains(t, err, "(SQLSTATE "+c.code+")")
			if c.says != "" {
				assert.ErrorContains(t, err, c.says)
			}
			assert.Equal(t, c.record, records(t, db), "public.schema_migrations")
			for _, table := range []string{"public.first", "public.second", "public.third"} {
				assert.Equal(t, slices.Contains(c.left, table), tableExists(t, db, table), "%s exists", table)
			}

			// The next run, once the lock is to be had, which the files
			// now succeeding stand for.
			fixed := fstest.MapFS{"1_first.up.sql": file(first), "2_second.up.sql": file(second)}
			err = migrate.UpFrom(ctx, db.OwnerURL, fixed)
			if len(c.record) > 0 && c.record[0].Dirty {
				assert.ErrorContains(t, err, fmt.Sprintf("Dirty database version %d", c.record[0].Version))
				return
			}
			require.NoError(t, err)
			assert.True(t, tableExists(t, db, "public.second"))
		})
	}
}

// The recovery's guards one at a time, each against an error made to pass
// every other: it undoes only a lock failure whose query is the whole text
// of the migration the record names, while that record is dirty. A lock
// failure in recording a version after its file has committed comes from
// another query (a TRUNCATE of the record), and so would one statement of a
// file, were golang-migrate to send a file a statement at a time; the
// record can name another migration, or be clean, when someone else has
// written it meanwhile. TestUpUndoesOnlyALockFailure has the first and the
// third from a real run, where the lock that failed the TRUNCATE would also
// have kept a wrongful undo from recording anything.
func TestUndoLockFailureActsOnlyOnItsFilesOwnError(t *testing.T) {
	const second = "CREATE TABLE public.second ();\nCOMMENT ON TABLE public.second IS 'the second';\n"
	const third = "CREATE TABLE public.third ();\nCOMMENT ON TABLE public.third IS 'the third';\n"
	files := fstest.MapFS{
		"1_first.up.sql":  {Data: []byte("CREATE TABLE public.first ();\nCOMMENT ON TABLE public.first IS 'the first';\n")},
		"2_second.up.sql": {Data: []byte(second)},
		"3_third.up.sql":  {Data: []byte(third)},
	}
	failure := func(query, code string) error {
		return database.Error{OrigErr: &pgconn.PgError{Severity: "ERROR", Message: "failed", Code: code},
			Err: "migration failed", Query: []byte(query)}
	}
	for _, c := range []struct {
		name   string
		dirty  bool
		err    error
		record record
	}{
		{"the file's own lock failure", true, failure(second, "55P03"), record{1, false}},
		{"its own deadlock", true, failure(second, "40P01"), record{1, false}},
		{"its own statement timeout", true, failure(second, "57014"), record{2, true}},
		{"a lock failure of another query", true, failure(`TRUNCATE "public"."schema_migrations"`, "55P03"), record{2, true}},
		{"a lock failure of one of its statements", true, failure("CREATE TABLE public.second ();", "55P03"), record{2, true}},
		{"a lock failure of another migration", true, failure(third, "55P03"), record{2, true}},
		{"its own lock failure, the record clean", false, failure(second, "55P03"), record{2, false}},
		{"its own lock failure, as a pointer", true, ptr(failure(second, "55P03").(database.Error)), record{2, true}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			db := testdb.Unmigrated(t)
			require.NoError(t, migrate.UpFrom(ctx, db.OwnerURL, fstest.MapFS{
				"1_first.up.sql": files["1_first.up.sql"], "2_second.up.sql": files["2_second.up.sql"]}))
			_, err := db.Owner.Exec(ctx, `UPDATE public.schema_migrations SET dirty = $1`, c.dirty)
			require.NoError(t, err)
			err = migrate.UndoLockFailure(db.OwnerURL, files, c.err)
			assert.ErrorContains(t, err, "failed")
			assert.Equal(t, []record{c.record}, records(t, db))
		})
	}
}

func ptr[T any](v T) *T { return &v }

// What undoLockFailure relies on, in Postgres itself: a file of two
// statements or more runs as one transaction, in which nothing commits
// partway. A DO block's or a procedure's COMMIT fails with 2D000, and
// CONCURRENTLY and VACUUM refuse to run, with 25001; the file's first
// statement is rolled back with the rest. A file of one statement is not so
// held: "a lock failure in a file of one statement", above.
func TestSeveralStatementsCannotCommitPartway(t *testing.T) {
	const commits = `CREATE TABLE public.third (); COMMIT; RAISE lock_not_available;`
	for _, c := range []struct {
		name, setup, statement, code string
	}{
		{"a DO block's COMMIT", "SELECT 1;", `DO $$ BEGIN ` + commits + ` END $$;`, "2D000"},
		{"a procedure's COMMIT", `CREATE PROCEDURE public.commits() LANGUAGE plpgsql AS $$ BEGIN ` + commits + ` END $$;`,
			`CALL public.commits();`, "2D000"},
		{"CREATE INDEX CONCURRENTLY", "SELECT 1;", `CREATE INDEX CONCURRENTLY second_x ON public.second (x);`, "25001"},
		{"REINDEX CONCURRENTLY", "SELECT 1;", `REINDEX TABLE CONCURRENTLY public.second;`, "25001"},
		{"VACUUM", "SELECT 1;", `VACUUM public.second;`, "25001"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			db := testdb.Unmigrated(t)
			err := migrate.UpFrom(ctx, db.OwnerURL, fstest.MapFS{
				"1_setup.up.sql":  {Data: []byte(c.setup + "\nCREATE TABLE public.first ();")},
				"2_second.up.sql": {Data: []byte("CREATE TABLE public.second (x int);\n" + c.statement)},
			})
			assert.ErrorContains(t, err, "(SQLSTATE "+c.code+")")
			assert.Equal(t, []record{{2, true}}, records(t, db))
			assert.False(t, tableExists(t, db, "public.second"), "the file's first statement was committed")
			assert.False(t, tableExists(t, db, "public.third"), "the DO block or the procedure committed")
		})
	}
}

// Up succeeds only when the record it leaves is the newest version and not
// dirty, whatever golang-migrate answered. golang-migrate refuses to start
// on a dirty record itself, so Up's own check after it is a second line:
// here a trigger on golang-migrate's table marks every record written to it
// dirty, so golang-migrate applies the migration, answers success, and
// leaves a dirty record, and Up must still fail, naming the version.
func TestUpFailsOnARecordLeftDirty(t *testing.T) {
	ctx := context.Background()
	db := testdb.Unmigrated(t)
	err := migrate.UpFrom(ctx, db.OwnerURL, fstest.MapFS{"1_dirty.up.sql": {Data: []byte(`
CREATE FUNCTION public.always_dirty() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    NEW.dirty := true;
    RETURN NEW;
END
$$;
CREATE TRIGGER always_dirty BEFORE INSERT ON public.schema_migrations
    FOR EACH ROW EXECUTE FUNCTION public.always_dirty();
`)}})
	assert.EqualError(t, err, "migrate: version 1 is recorded as dirty")
	assert.Equal(t, []record{{1, true}}, records(t, db))
}

// The same for a record of another version than the newest: a trigger
// records each version as the one before it, so golang-migrate applies
// the migration, answers success, and leaves the record at 0.
func TestUpFailsOnARecordOfAnotherVersion(t *testing.T) {
	ctx := context.Background()
	db := testdb.Unmigrated(t)
	err := migrate.UpFrom(ctx, db.OwnerURL, fstest.MapFS{"1_behind.up.sql": {Data: []byte(`
CREATE FUNCTION public.one_behind() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    NEW.version := NEW.version - 1;
    RETURN NEW;
END
$$;
CREATE TRIGGER one_behind BEFORE INSERT ON public.schema_migrations
    FOR EACH ROW EXECUTE FUNCTION public.one_behind();
`)}})
	assert.EqualError(t, err, "migrate: recorded version is 0, want 1")
	assert.Equal(t, []record{{0, false}}, records(t, db))
}

func TestUpRefusesAnOwnerThatCannotBypassRLS(t *testing.T) {
	db := testdb.Unmigrated(t)
	err := migrate.Up(context.Background(), weakURL(t, db))
	assert.ErrorContains(t, err, "bypass")
}

// weakURL creates a role with LOGIN CREATEROLE NOBYPASSRLS that owns nothing
// and returns a connection string for it to db's database.
func weakURL(t *testing.T, db *testdb.DB) string {
	t.Helper()
	ctx := context.Background()
	name := "weak_" + randomHex(t, 6)
	password := randomHex(t, 16)
	_, err := db.Owner.Exec(ctx, fmt.Sprintf(
		`CREATE ROLE %s LOGIN CREATEROLE NOBYPASSRLS PASSWORD '%s'`,
		pgx.Identifier{name}.Sanitize(), password))
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := db.Owner.Exec(context.Background(),
			`DROP ROLE `+pgx.Identifier{name}.Sanitize())
		assert.NoError(t, err)
	})

	u, err := url.Parse(db.OwnerURL)
	require.NoError(t, err)
	u.User = url.UserPassword(name, password)
	return u.String()
}

func randomHex(t *testing.T, n int) string {
	t.Helper()
	b := make([]byte, n)
	_, err := rand.Read(b)
	require.NoError(t, err)
	return hex.EncodeToString(b)
}
