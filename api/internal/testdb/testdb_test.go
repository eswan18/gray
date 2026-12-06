package testdb_test

import (
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/testdb"
)

// Every RLS test relies on the owner mirroring neondb_owner. A superuser
// owner would hide ownership and grant problems, so those tests would pass
// without proving anything (spec 10).
func TestOwnerBypassesRLSWithoutBeingSuperuser(t *testing.T) {
	db := testdb.Fresh(t)
	var super, bypassRLS, createRole bool
	require.NoError(t, db.Owner.QueryRow(context.Background(), `
		SELECT rolsuper, rolbypassrls, rolcreaterole
		FROM pg_roles WHERE rolname = current_user`).Scan(&super, &bypassRLS, &createRole))
	assert.False(t, super, "owner is a superuser")
	assert.True(t, bypassRLS, "owner cannot bypass RLS")
	assert.True(t, createRole, "owner cannot create roles")
}

// Every test database, migrated or not, has the builtin provider's C.UTF-8
// as its default collation, which the safety check's collation: rule
// accepts; FreshLibc's has the libc locale it was given.
func TestDatabasesHaveABoundedCollation(t *testing.T) {
	collation := func(db *testdb.DB) (provider, locale, collate string) {
		t.Helper()
		require.NoError(t, db.Owner.QueryRow(context.Background(), `
			SELECT datlocprovider::text, coalesce(datlocale, ''), datcollate
			FROM pg_database WHERE datname = current_database()`).Scan(&provider, &locale, &collate))
		return provider, locale, collate
	}
	for name, db := range map[string]*testdb.DB{"Fresh": testdb.Fresh(t), "Unmigrated": testdb.Unmigrated(t)} {
		provider, locale, _ := collation(db)
		assert.Equal(t, "b", provider, name)
		assert.Equal(t, "C.UTF-8", locale, name)
	}
	provider, locale, collate := collation(testdb.FreshLibc(t, "en_US.utf8"))
	assert.Equal(t, "c", provider)
	assert.Empty(t, locale)
	assert.Equal(t, "en_US.utf8", collate)
}

// Unanalyzed leaves a database whose tables have no statistics however many
// rows they get, and Analyze gives them statistics.
func TestStatisticsStates(t *testing.T) {
	db := testdb.Fresh(t)
	db.Unanalyzed(t)
	ctx := context.Background()
	user := db.NewUser(t, "UTC")
	_, err := db.Owner.Exec(ctx, `INSERT INTO gray.tasks (project_id, title, overdue_mode, created_by)
		SELECT $1, 't' || g, 'stay', $2 FROM generate_series(1, 100) g`, db.PersonalProject(t, user), user)
	require.NoError(t, err)
	db.RequireNoStatistics(t)
	db.Analyze(t)
	var n int
	require.NoError(t, db.Owner.QueryRow(ctx,
		`SELECT count(*) FROM pg_stats WHERE schemaname = 'gray' AND tablename = 'tasks'`).Scan(&n))
	assert.Positive(t, n)
}

// CollideTaskIDs gives each task gray_app makes an id that begins with the
// short id each earlier task had as it was made: the first "d00d1…", the
// next "d00d01…", then "d00d001…"; the owner's are random still.
func TestCollideTaskIDs(t *testing.T) {
	db := testdb.Fresh(t)
	testdb.CollideTaskIDs(t, db)
	ctx := context.Background()
	user := db.NewUser(t, "UTC")
	project := db.PersonalProject(t, user)
	var hexes []string
	for _, title := range []string{"one", "two", "three"} {
		require.NoError(t, db.AsUser(t, user, func(tx pgx.Tx) error {
			var hex string
			err := tx.QueryRow(ctx, `INSERT INTO gray.tasks (project_id, title, overdue_mode, created_by)
				VALUES ($1, $2, 'stay', $3) RETURNING replace(id::text, '-', '')`, project, title, user).Scan(&hex)
			hexes = append(hexes, hex)
			return err
		}))
	}
	require.Len(t, hexes, 3)
	for i, prefix := range []string{"d00d1", "d00d01", "d00d001"} {
		assert.True(t, strings.HasPrefix(hexes[i], prefix), "%s starts %s", hexes[i], prefix)
	}
	var owners string
	require.NoError(t, db.Owner.QueryRow(ctx, `INSERT INTO gray.tasks (project_id, title, overdue_mode, created_by)
		VALUES ($1, 'owner''s', 'stay', $2) RETURNING replace(id::text, '-', '')`, project, user).Scan(&owners))
	assert.False(t, strings.HasPrefix(owners, "d00d0001"), owners)
}

// A transaction body that panics (or calls t.FailNow) must still return its
// connection to the pool, or closing the pool at cleanup waits forever.
func TestAsUserReleasesConnectionWhenFnPanics(t *testing.T) {
	db := testdb.Fresh(t)
	user := db.NewUser(t, "UTC")
	assert.Panics(t, func() {
		_ = db.AsUser(t, user, func(pgx.Tx) error { panic("boom") })
	})
	assert.Zero(t, db.App.Stat().AcquiredConns(), "connections still acquired")
}
