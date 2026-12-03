package migrate_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/url"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/jackc/pgx/v5"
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

// A migration that fails only because a request held a table it needed,
// SQLSTATE 55P03 or 40P01, has been rolled back whole, so Up records the
// previous version again, not dirty, and still fails; the next run starts
// the migration over. The first migration failing so leaves no version at
// all. Any other failure keeps golang-migrate's dirty mark, which refuses
// every later run until a person repairs it. Migration 0011 giving up on
// its locks is TestMembershipMigrationGivesUpAndIsRetried, in
// internal/dbtest.
func TestUpUndoesOnlyALockFailure(t *testing.T) {
	ctx := context.Background()
	const first = `CREATE TABLE public.first ();`
	const second = `CREATE TABLE public.second ();`
	failing := func(sql, condition string) *fstest.MapFile {
		return &fstest.MapFile{Data: []byte(sql + "\nDO $$ BEGIN RAISE " + condition + "; END $$;\n")}
	}
	ok := func(sql string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(sql + "\n")} }
	type record struct {
		Version uint
		Dirty   bool
	}
	for _, c := range []struct {
		name   string
		files  fstest.MapFS
		code   string
		record []record
	}{
		{"a deadlock", fstest.MapFS{"1_first.up.sql": ok(first), "2_second.up.sql": failing(second, "deadlock_detected")},
			"40P01", []record{{1, false}}},
		{"a lock timeout", fstest.MapFS{"1_first.up.sql": ok(first), "2_second.up.sql": failing(second, "lock_not_available")},
			"55P03", []record{{1, false}}},
		{"the first migration's lock timeout", fstest.MapFS{"1_first.up.sql": failing(first, "lock_not_available")},
			"55P03", []record{}},
		{"another error", fstest.MapFS{"1_first.up.sql": ok(first), "2_second.up.sql": failing(second, "division_by_zero")},
			"22012", []record{{2, true}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			db := testdb.Unmigrated(t)
			err := migrate.UpFrom(ctx, db.OwnerURL, c.files)
			assert.ErrorContains(t, err, "(SQLSTATE "+c.code+")")
			rows, err := db.Owner.Query(ctx, `SELECT version, dirty FROM public.schema_migrations`)
			require.NoError(t, err)
			got, err := pgx.CollectRows(rows, pgx.RowToStructByPos[record])
			require.NoError(t, err)
			assert.Equal(t, c.record, got, "public.schema_migrations")
			// The failed file left nothing behind: it was one transaction.
			failed := "public.second"
			if len(c.files) == 1 {
				failed = "public.first"
			}
			var exists bool
			require.NoError(t, db.Owner.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, failed).Scan(&exists))
			assert.False(t, exists, "%s exists", failed)

			// The next run, once the lock is to be had, which the files
			// now succeeding stand for.
			fixed := fstest.MapFS{"1_first.up.sql": ok(first), "2_second.up.sql": ok(second)}
			err = migrate.UpFrom(ctx, db.OwnerURL, fixed)
			if len(c.record) > 0 && c.record[0].Dirty {
				assert.ErrorContains(t, err, "Dirty database version 2")
				return
			}
			require.NoError(t, err)
			require.NoError(t, db.Owner.QueryRow(ctx, `SELECT to_regclass('public.second') IS NOT NULL`).Scan(&exists))
			assert.True(t, exists)
		})
	}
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
