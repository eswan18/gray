package dbtest

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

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

// gray_app may SET ROLE gray_filter to run a filter, but must not inherit
// gray_filter's privileges outside that switch.
func TestAppCanSetRoleToFilterWithoutInheriting(t *testing.T) {
	db := testdb.Fresh(t)
	var canSet, inherits bool
	require.NoError(t, db.Owner.QueryRow(context.Background(), `
		SELECT pg_has_role('gray_app', 'gray_filter', 'SET'),
		       pg_has_role('gray_app', 'gray_filter', 'USAGE')`).Scan(&canSet, &inherits))
	assert.True(t, canSet, "gray_app cannot SET ROLE gray_filter")
	assert.False(t, inherits, "gray_app inherits gray_filter's privileges")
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
