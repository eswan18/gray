package dbtest

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/testdb"
)

// asFilter runs fn as user in a gray_app transaction that has switched to
// gray_filter, as the server runs a user's filter (spec 5.1). Like AsUser,
// it commits when fn returns nil and returns fn's error otherwise. A switch
// that did not take fails the test, so fn never runs as gray_app.
func asFilter(t *testing.T, db *testdb.DB, user uuid.UUID, fn func(pgx.Tx) error) error {
	t.Helper()
	return db.AsUser(t, user, func(tx pgx.Tx) error {
		ctx := context.Background()
		if _, err := tx.Exec(ctx, `SET LOCAL ROLE gray_filter`); err != nil {
			return err
		}
		var role string
		if err := tx.QueryRow(ctx, `SELECT current_user`).Scan(&role); err != nil {
			return err
		}
		// assert, not require: callers run this from subtests with their
		// parent's t, where FailNow must not be called.
		if !assert.Equal(t, "gray_filter", role, "current_user after SET LOCAL ROLE gray_filter") {
			return errors.New("asFilter: the switch to gray_filter did not take")
		}
		return fn(tx)
	})
}

// queryIDs returns a transaction body that reads the ids sql returns into ids.
func queryIDs(sql string, ids *[]uuid.UUID) func(pgx.Tx) error {
	return func(tx pgx.Tx) error {
		rows, err := tx.Query(context.Background(), sql)
		if err != nil {
			return err
		}
		*ids, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		return err
	}
}

func TestFilterRoleSeesOwnTasksOnly(t *testing.T) {
	filterRoleSeesOwnTasksOnly(t, testdb.Fresh(t))
}

// filterRoleSeesOwnTasksOnly is TestFilterRoleSeesOwnTasksOnly's body, which
// TestNeon (neon_test.go) also runs.
func filterRoleSeesOwnTasksOnly(t *testing.T, db *testdb.DB) {
	a, b := newAccount(t, db), newAccount(t, db)
	var role string
	var ids []uuid.UUID
	require.NoError(t, asFilter(t, db, a.user, func(tx pgx.Tx) error {
		if err := tx.QueryRow(context.Background(), `SELECT current_user`).Scan(&role); err != nil {
			return err
		}
		return queryIDs(`SELECT id FROM api.tasks`, &ids)(tx)
	}))
	assert.Equal(t, "gray_filter", role, "the filter's role")
	assert.ElementsMatch(t, []uuid.UUID{a.task}, ids)
	assert.NotContains(t, ids, b.task)
}

// A filter runs as gray_filter, which holds nothing in schema gray: it can
// read neither a table nor gray.tasks_computed, and cannot call the functions
// that write. Each statement runs in its own transaction.
//
// The database does not stop a filter undoing the switch. gray_filter can
// RESET ROLE, since the session is still gray_app's, and can call set_config
// to change role or app.current_user_id. What prevents that is the server's
// parser, which allows only allowlisted functions in a single expression
// (spec 5.1), so nothing here asserts that those are blocked.
func TestFilterRoleCannotTouchTables(t *testing.T) {
	filterRoleCannotTouchTables(t, testdb.Fresh(t))
}

// filterRoleCannotTouchTables is TestFilterRoleCannotTouchTables' body, which
// TestNeon (neon_test.go) also runs.
func filterRoleCannotTouchTables(t *testing.T, db *testdb.DB) {
	a := newAccount(t, db)
	run := func(sql string) error {
		return asFilter(t, db, a.user, func(tx pgx.Tx) error {
			_, err := tx.Exec(context.Background(), sql)
			return err
		})
	}

	for _, sql := range []string{
		`SELECT id FROM gray.tasks`,
		`SELECT id FROM gray.users`,
		`SELECT id FROM gray.tasks_computed`,
		`SELECT gray.ensure_user('x', 'y', 'UTC')`,
		// A user is set, so create_project's own refusal when there is none
		// cannot be what fails here: that one is not "permission denied".
		`SELECT gray.create_project('x')`,
		// The policies' membership function: gray_filter reaches it only
		// through the policies, never by name (migration 0011).
		`SELECT gray.member_project_ids()`,
	} {
		t.Run(sql, func(t *testing.T) {
			requirePermissionDenied(t, run(sql))
		})
	}

	// api.tasks is not insertable, which Postgres may report before it checks
	// privileges, so any refusal will do.
	t.Run("INSERT INTO api.tasks", func(t *testing.T) {
		require.Error(t, run(`INSERT INTO api.tasks (title) VALUES ('x')`))
	})
}

// Through api.tasks, as gray_filter, a transaction with no current user, a
// malformed one, or one whose memberships are all deleted sees nothing:
// gray.member_project_ids() is '{}' for each, and project_id = ANY ('{}') is
// false in every policy (migration 0011). TestDeletedMembershipGrantsNothing
// covers the same through gray_app.
func TestFilterRoleFailsClosed(t *testing.T) {
	db := testdb.Fresh(t)
	ctx := context.Background()
	a := newAccount(t, db)
	// A user with a task in their personal project, who was a member of a's
	// project too, and is a member of nothing now.
	gone := db.NewUser(t, "UTC")
	_, err := db.Owner.Exec(ctx, `
		INSERT INTO gray.tasks (project_id, title, overdue_mode, created_by)
		VALUES ($1, 'a task', 'stay', $2)`, db.PersonalProject(t, gone), gone)
	require.NoError(t, err)
	_, err = db.Owner.Exec(ctx, `
		INSERT INTO gray.project_members (project_id, user_id, role) VALUES ($1, $2, 'member')`, a.project, gone)
	require.NoError(t, err)
	_, err = db.Owner.Exec(ctx, `UPDATE gray.project_members SET deleted_at = now() WHERE user_id = $1`, gone)
	require.NoError(t, err)

	asFilterRole := func(fn func(pgx.Tx) error) func(pgx.Tx) error {
		return func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, `SET LOCAL ROLE gray_filter`); err != nil {
				return err
			}
			return fn(tx)
		}
	}
	for name, run := range map[string]func(func(pgx.Tx) error) error{
		"no current user":          func(fn func(pgx.Tx) error) error { return db.AsNobody(t, asFilterRole(fn)) },
		"a malformed one":          func(fn func(pgx.Tx) error) error { return db.AsSetting(t, "not-a-uuid", asFilterRole(fn)) },
		"only deleted memberships": func(fn func(pgx.Tx) error) error { return db.AsUser(t, gone, asFilterRole(fn)) },
	} {
		var ids []uuid.UUID
		require.NoError(t, run(queryIDs(`SELECT id FROM api.tasks`, &ids)), name)
		assert.Empty(t, ids, name)
	}

	// The control: a member sees the task.
	var ids []uuid.UUID
	require.NoError(t, asFilter(t, db, a.user, queryIDs(`SELECT id FROM api.tasks`, &ids)))
	assert.Equal(t, []uuid.UUID{a.task}, ids)
}

// api.tasks belongs to gray_views, and so does gray.tasks_computed, which it
// reads: both run with gray_views' rights, which a filter's role lacks
// (spec 5.4). gray_views owns nothing else and keeps no CREATE on either
// schema once the migration has handed the views over.
func TestApiViewOwnedByWeakRole(t *testing.T) {
	apiViewOwnedByWeakRole(t, testdb.Fresh(t))
}

// apiViewOwnedByWeakRole is TestApiViewOwnedByWeakRole's body, which TestNeon
// (neon_test.go) also runs. It reads only through db.Owner.
func apiViewOwnedByWeakRole(t *testing.T, db *testdb.DB) {
	ctx := context.Background()

	var owner string
	require.NoError(t, db.Owner.QueryRow(ctx, `
		SELECT viewowner FROM pg_views WHERE schemaname = 'api' AND viewname = 'tasks'`).Scan(&owner))
	assert.Equal(t, "gray_views", owner, "owner of api.tasks")

	// pg_shdepend records the owner of every object owned by a role other
	// than the bootstrap superuser, so this is everything gray_views owns in
	// this database and among the cluster's shared objects.
	rows, err := db.Owner.Query(ctx, `
		SELECT pg_describe_object(classid, objid, objsubid)
		FROM pg_shdepend
		WHERE refclassid = 'pg_authid'::regclass
		  AND refobjid = 'gray_views'::regrole
		  AND deptype = 'o'
		  AND dbid IN (0, (SELECT oid FROM pg_database WHERE datname = current_database()))`)
	require.NoError(t, err)
	owned, err := pgx.CollectRows(rows, pgx.RowTo[string])
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"view api.tasks", "view gray.tasks_computed"}, owned)

	for _, schema := range []string{"api", "gray"} {
		var create bool
		require.NoError(t, db.Owner.QueryRow(ctx,
			`SELECT has_schema_privilege('gray_views', $1, 'CREATE')`, schema).Scan(&create))
		assert.False(t, create, "gray_views has CREATE on schema %s", schema)
	}
}

// gray_app reads both views. Both run with gray_views' rights, which do not
// bypass row-level security, so gray_app sees only the current user's tasks
// through either, and none as nobody.
func TestAppRoleReadsBothViews(t *testing.T) {
	db := testdb.Fresh(t)
	a, b := newAccount(t, db), newAccount(t, db)
	for _, view := range []string{"gray.tasks_computed", "api.tasks"} {
		t.Run(view, func(t *testing.T) {
			sql := "SELECT id FROM " + view
			var asA, asB, asNobody []uuid.UUID
			require.NoError(t, db.AsUser(t, a.user, queryIDs(sql, &asA)))
			require.NoError(t, db.AsUser(t, b.user, queryIDs(sql, &asB)))
			require.NoError(t, db.AsNobody(t, queryIDs(sql, &asNobody)))
			assert.ElementsMatch(t, []uuid.UUID{a.task}, asA, "A's tasks")
			assert.ElementsMatch(t, []uuid.UUID{b.task}, asB, "B's tasks")
			assert.Empty(t, asNobody, "nobody's tasks")
		})
	}
}
