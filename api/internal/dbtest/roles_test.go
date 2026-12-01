package dbtest

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/migrate"
	"github.com/eswan18/gray/api/internal/testdb"
)

var grayRoles = []string{"gray_app", "gray_filter", "gray_views"}

func TestRolesAreWeak(t *testing.T) {
	db := testdb.Fresh(t)
	rows, err := db.Owner.Query(context.Background(), `
		SELECT rolname, rolsuper, rolbypassrls, rolcreatedb, rolcreaterole, rolinherit
		FROM pg_roles WHERE rolname IN ('gray_app','gray_views','gray_filter')
		ORDER BY rolname`)
	require.NoError(t, err)

	type role struct {
		Name                                            string
		Super, BypassRLS, CreateDB, CreateRole, Inherit bool
	}
	got, err := pgx.CollectRows(rows, pgx.RowToStructByPos[role])
	require.NoError(t, err)

	require.Len(t, got, 3)
	for i, r := range got {
		assert.Equal(t, grayRoles[i], r.Name)
		assert.False(t, r.Super, "%s rolsuper", r.Name)
		assert.False(t, r.BypassRLS, "%s rolbypassrls", r.Name)
		assert.False(t, r.CreateDB, "%s rolcreatedb", r.Name)
		assert.False(t, r.CreateRole, "%s rolcreaterole", r.Name)
		assert.False(t, r.Inherit, "%s rolinherit", r.Name)
	}
}

// Must not run in parallel with other tests: roles are cluster-wide, so
// turning gray_app's login off breaks every other database's AppURL until
// the cleanup restores it.
//
// Passwords live in pg_authid, which only a superuser can read, so this
// asserts the login flag only. When an earlier test in this binary already
// created the roles, Up does not recreate them, and the test then shows
// that Up does not turn login back on.
func TestMigrationsSetNoPasswordAndNoLogin(t *testing.T) {
	db := testdb.Unmigrated(t)
	ctx := context.Background()

	// An earlier test's Fresh may already have enabled gray_app's login.
	// Reset it so that only migrate.Up decides the outcome.
	var exists bool
	require.NoError(t, db.Owner.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'gray_app')`).Scan(&exists))
	if exists {
		_, err := db.Owner.Exec(ctx, `ALTER ROLE gray_app NOLOGIN PASSWORD NULL`)
		require.NoError(t, err)
	}
	t.Cleanup(func() { db.EnableAppLogin(t) })

	// Run migrate.Up directly so testdb does not enable gray_app's login.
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

	require.Len(t, got, 3)
	for i, r := range got {
		assert.Equal(t, grayRoles[i], r.Name)
		assert.False(t, r.CanLogin, "%s rolcanlogin", r.Name)
	}
}

func TestSchemasExistAndPublicHasNoAccess(t *testing.T) {
	db := testdb.Fresh(t)
	ctx := context.Background()
	for _, schema := range []string{"gray", "api"} {
		// has_schema_privilege raises an error if the schema does not exist.
		// The role name 'public' means the PUBLIC pseudo-role.
		var usage, create bool
		require.NoError(t, db.Owner.QueryRow(ctx, `
			SELECT has_schema_privilege('public', $1, 'USAGE'),
			       has_schema_privilege('public', $1, 'CREATE')`,
			schema).Scan(&usage, &create), schema)
		assert.False(t, usage, "PUBLIC has USAGE on schema %s", schema)
		assert.False(t, create, "PUBLIC has CREATE on schema %s", schema)
	}
}

// A function a later migration creates in gray must not be callable by
// PUBLIC before that migration grants EXECUTE to specific roles.
func TestNewFunctionsInGrayAreNotExecutableByPublic(t *testing.T) {
	db := testdb.Fresh(t)
	ctx := context.Background()
	_, err := db.Owner.Exec(ctx,
		`CREATE FUNCTION gray.probe() RETURNS int LANGUAGE sql AS 'SELECT 1'`)
	require.NoError(t, err)

	var canExecute bool
	require.NoError(t, db.Owner.QueryRow(ctx,
		`SELECT has_function_privilege('public', 'gray.probe()', 'EXECUTE')`).Scan(&canExecute))
	assert.False(t, canExecute, "PUBLIC can execute a new function in gray")
}
