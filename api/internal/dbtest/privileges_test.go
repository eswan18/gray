package dbtest

import (
	"context"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/migrate"
	"github.com/eswan18/gray/api/internal/testdb"
)

// Soft delete is enforced by privilege: gray_app cannot DELETE even its own
// rows.
func TestAppRoleCannotDelete(t *testing.T) {
	db := testdb.Fresh(t)
	a := newAccount(t, db)
	for _, table := range grayTables {
		_, err := execAs(t, db, a.user, fmt.Sprintf(`DELETE FROM %s WHERE id = $1`,
			pgx.Identifier{"gray", table}.Sanitize()), a.rows[table])
		requirePermissionDenied(t, err)
	}
}

func TestTaskEventsAreAppendOnly(t *testing.T) {
	db := testdb.Fresh(t)
	a := newAccount(t, db)
	_, err := execAs(t, db, a.user,
		`UPDATE gray.task_events SET kind = 'skipped' WHERE id = $1`, a.rows["task_events"])
	requirePermissionDenied(t, err)
}

// Memberships are written only by the SECURITY DEFINER functions (spec 5.3).
func TestAppRoleCannotWriteMemberships(t *testing.T) {
	db := testdb.Fresh(t)
	a, b := newAccount(t, db), newAccount(t, db)
	insert := `INSERT INTO gray.project_members (project_id, user_id, role) VALUES ($1, $2, 'member')`
	for _, c := range []struct {
		name string
		sql  string
		args []any
	}{
		{"join another's project", insert, []any{b.project, a.user}},
		{"add a member to own project", insert, []any{a.project, b.user}},
		{"change own role", `UPDATE gray.project_members SET role = 'member' WHERE id = $1`,
			[]any{a.rows["project_members"]}},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := execAs(t, db, a.user, c.sql, c.args...)
			requirePermissionDenied(t, err)
		})
	}
}

func TestAppRoleOwnsNothing(t *testing.T) {
	db := testdb.Fresh(t)
	rows, err := db.Owner.Query(context.Background(),
		`SELECT relname FROM pg_class WHERE relowner = 'gray_app'::regrole`)
	require.NoError(t, err)
	owned, err := pgx.CollectRows(rows, pgx.RowTo[string])
	require.NoError(t, err)
	assert.Empty(t, owned)
}

// gray_app may call every function; gray_views and gray_filter only the two
// that policies call; PUBLIC none (spec 5.3).
func TestFunctionGrants(t *testing.T) {
	db := testdb.Fresh(t)
	roles := []string{"gray_app", "gray_views", "gray_filter", "public"}
	want := map[string][]bool{
		"gray.current_user_id()":             {true, true, true, false},
		"gray.is_project_member(uuid)":       {true, true, true, false},
		"gray.ensure_user(text, text, text)": {true, false, false, false},
		"gray.create_project(text)":          {true, false, false, false},
	}
	for fn, canExecute := range want {
		for i, role := range roles {
			var got bool
			require.NoError(t, db.Owner.QueryRow(context.Background(),
				`SELECT has_function_privilege($1, $2, 'EXECUTE')`, role, fn).Scan(&got),
				"%s %s", role, fn)
			assert.Equal(t, canExecute[i], got, "%s EXECUTE on %s", role, fn)
		}
	}
}

// The safety check reads the applied migration version as gray_app.
func TestAppRoleCanReadMigrationVersion(t *testing.T) {
	db := testdb.Fresh(t)
	var version int64
	require.NoError(t, db.App.QueryRow(context.Background(),
		`SELECT version FROM public.schema_migrations`).Scan(&version))
	assert.EqualValues(t, migrate.LatestVersion(), version)
}
