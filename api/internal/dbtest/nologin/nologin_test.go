// Package nologin checks how the migrations create the gray_* roles. It is
// its own package so that its test binary starts its own cluster, where
// the roles do not exist until this test runs the migrations. Add no other
// tests here: roles are cluster-wide, and a test that ran first would
// create them.
package nologin

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/migrate"
	"github.com/eswan18/gray/api/internal/testdb"
)

// Passwords live in pg_authid, which only a superuser can read, so this
// cannot assert that the migrations set no password; it checks the login
// flag the migrations create the roles with.
func TestMigrationsCreateRolesWithoutLogin(t *testing.T) {
	db := testdb.Unmigrated(t)
	ctx := context.Background()

	var existing int
	require.NoError(t, db.Owner.QueryRow(ctx, `
		SELECT count(*) FROM pg_roles
		WHERE rolname IN ('gray_app','gray_views','gray_filter')`).Scan(&existing))
	require.Zero(t, existing, "roles already exist; this test must be alone in its binary")

	// Run migrate.Up directly: testdb.Fresh would enable gray_app's login.
	require.NoError(t, migrate.Up(ctx, db.OwnerURL))

	rows, err := db.Owner.Query(ctx, `
		SELECT rolname, rolcanlogin FROM pg_roles
		WHERE rolname IN ('gray_app','gray_views','gray_filter')
		ORDER BY rolname`)
	require.NoError(t, err)
	type role struct {
		Name     string
		CanLogin bool
	}
	got, err := pgx.CollectRows(rows, pgx.RowToStructByPos[role])
	require.NoError(t, err)

	want := []string{"gray_app", "gray_filter", "gray_views"}
	require.Len(t, got, len(want))
	for i, r := range got {
		assert.Equal(t, want[i], r.Name)
		assert.False(t, r.CanLogin, "%s rolcanlogin", r.Name)
	}
}
