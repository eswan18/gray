package schemacheck_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/migrate"
	"github.com/eswan18/gray/api/internal/schemacheck"
	"github.com/eswan18/gray/api/internal/testdb"
)

// Each negative test takes its own database, breaks one thing as the owner
// and runs the check as gray_app, as the server will.
//
// Roles are cluster-wide and every database in this test binary shares
// them, so a test that changes a role undoes it when it ends (alterRoles).
// No test here runs in parallel.

// check runs the check as gray_app against the build's newest migration.
func check(db *testdb.DB) error {
	return schemacheck.Check(context.Background(), db.App, migrate.LatestVersion())
}

// ownerExec runs each statement as the owner, which can break anything.
func ownerExec(t *testing.T, db *testdb.DB, statements ...string) {
	t.Helper()
	for _, sql := range statements {
		_, err := db.Owner.Exec(context.Background(), sql)
		require.NoError(t, err, sql)
	}
}

// alterRoles runs do as the owner now and undo when the test ends. Use it
// for every change to a role's attributes or memberships.
func alterRoles(t *testing.T, db *testdb.DB, do, undo string) {
	t.Helper()
	ownerExec(t, db, do)
	t.Cleanup(func() {
		if _, err := db.Owner.Exec(context.Background(), undo); err != nil {
			t.Errorf("undo %q: %v", do, err)
		}
	})
}

// problems returns the problems in err, which must be a *schemacheck.Error.
func problems(t *testing.T, err error) []string {
	t.Helper()
	var checkErr *schemacheck.Error
	require.ErrorAs(t, err, &checkErr)
	return checkErr.Problems
}

// requireOneProblem asserts that err reports exactly one problem, which
// starts with prefix and mentions each of names.
func requireOneProblem(t *testing.T, err error, prefix string, names ...string) string {
	t.Helper()
	got := problems(t, err)
	require.Len(t, got, 1, "problems: %q", got)
	assert.True(t, strings.HasPrefix(got[0], prefix), "problem %q lacks prefix %q", got[0], prefix)
	for _, name := range names {
		assert.Contains(t, got[0], name)
	}
	return got[0]
}

// The migration owner's membership of gray_views, which lets it hand the
// views over, is expected and is not a problem.
func TestCheckPassesOnMigratedDatabase(t *testing.T) {
	db := testdb.Fresh(t)
	var ownerIsMember bool
	require.NoError(t, db.Owner.QueryRow(context.Background(),
		`SELECT pg_has_role(current_user, 'gray_views', 'MEMBER')`).Scan(&ownerIsMember))
	require.True(t, ownerIsMember, "the owner is not a member of gray_views")
	require.NoError(t, check(db))
}

func TestCheckAsOwnerFails(t *testing.T) {
	db := testdb.Fresh(t)
	var owner string
	require.NoError(t, db.Owner.QueryRow(context.Background(), `SELECT current_user`).Scan(&owner))
	err := schemacheck.Check(context.Background(), db.Owner, migrate.LatestVersion())
	problem := requireOneProblem(t, err, "role:", owner)
	assert.Contains(t, problem, "BYPASSRLS")
	assert.Contains(t, problem, "owns")
	assert.Contains(t, problem, "member of gray_views")
}

func TestCheckAppRoleOwnsRelation(t *testing.T) {
	db := testdb.Fresh(t)
	// Handing a table to gray_app needs the owner to be able to SET ROLE
	// gray_app, and gray_app to hold CREATE on the table's schema.
	alterRoles(t, db,
		`GRANT gray_app TO CURRENT_USER WITH SET TRUE, INHERIT FALSE`,
		`REVOKE gray_app FROM CURRENT_USER`)
	ownerExec(t, db,
		`CREATE TABLE public.app_owned (id int)`,
		`GRANT CREATE ON SCHEMA public TO gray_app`,
		`ALTER TABLE public.app_owned OWNER TO gray_app`,
		`REVOKE CREATE ON SCHEMA public FROM gray_app`)
	requireOneProblem(t, check(db), "role:", "gray_app", "public.app_owned")
}

// The app must never be able to become the views' owner, directly or
// through another role.
func TestCheckAppRoleMemberOfViewsRole(t *testing.T) {
	for _, c := range []struct{ name, grantee string }{
		{"direct", "gray_app"},
		{"through gray_filter", "gray_filter"},
	} {
		t.Run(c.name, func(t *testing.T) {
			db := testdb.Fresh(t)
			alterRoles(t, db,
				`GRANT gray_views TO `+c.grantee,
				`REVOKE gray_views FROM `+c.grantee)
			requireOneProblem(t, check(db), "role:", "gray_app", "member of gray_views")
		})
	}
}

// The view owner's membership of gray_views (it can SET ROLE to it) is
// expected; what gray_views owns is not, beyond the views.
func TestCheckViewsRoleOwnsTable(t *testing.T) {
	db := testdb.Fresh(t)
	ownerExec(t, db,
		`GRANT CREATE ON SCHEMA gray TO gray_views`,
		`ALTER TABLE gray.tasks OWNER TO gray_views`,
		`REVOKE CREATE ON SCHEMA gray FROM gray_views`)
	requireOneProblem(t, check(db), "role:", "gray_views", "table gray.tasks")
}

func TestCheckRoleAttributes(t *testing.T) {
	for _, c := range []struct {
		role, do, undo, want string
	}{
		{"gray_filter", "LOGIN", "NOLOGIN", "can log in"},
		{"gray_filter", "BYPASSRLS", "NOBYPASSRLS", "BYPASSRLS"},
		{"gray_views", "LOGIN", "NOLOGIN", "can log in"},
		{"gray_views", "BYPASSRLS", "NOBYPASSRLS", "BYPASSRLS"},
		{"gray_app", "BYPASSRLS", "NOBYPASSRLS", "BYPASSRLS"},
	} {
		t.Run(c.role+" "+c.do, func(t *testing.T) {
			db := testdb.Fresh(t)
			alterRoles(t, db,
				fmt.Sprintf(`ALTER ROLE %s %s`, c.role, c.do),
				fmt.Sprintf(`ALTER ROLE %s %s`, c.role, c.undo))
			requireOneProblem(t, check(db), "role:", c.role, c.want)
		})
	}
}

// One table with several row-level security problems is one problem that
// lists them all.
func TestCheckTableWithoutRLS(t *testing.T) {
	db := testdb.Fresh(t)
	ownerExec(t, db, `CREATE TABLE gray.loose (id int)`)
	problem := requireOneProblem(t, check(db), "rls:", "gray.loose")
	assert.Contains(t, problem, "not enabled")
	assert.Contains(t, problem, "not forced")
	assert.Contains(t, problem, "no policy")
}

func TestCheckTableNotForced(t *testing.T) {
	db := testdb.Fresh(t)
	ownerExec(t, db, `ALTER TABLE gray.tasks NO FORCE ROW LEVEL SECURITY`)
	problem := requireOneProblem(t, check(db), "rls:", "gray.tasks", "not forced")
	assert.NotContains(t, problem, "not enabled")
	assert.NotContains(t, problem, "no policy")
}

func TestCheckTableNotEnabled(t *testing.T) {
	db := testdb.Fresh(t)
	ownerExec(t, db, `ALTER TABLE gray.users DISABLE ROW LEVEL SECURITY`)
	problem := requireOneProblem(t, check(db), "rls:", "gray.users", "not enabled")
	assert.NotContains(t, problem, "not forced")
	assert.NotContains(t, problem, "no policy")
}

func TestCheckTableWithoutPolicy(t *testing.T) {
	db := testdb.Fresh(t)
	ownerExec(t, db,
		`CREATE TABLE gray.unguarded (id int)`,
		`ALTER TABLE gray.unguarded ENABLE ROW LEVEL SECURITY`,
		`ALTER TABLE gray.unguarded FORCE ROW LEVEL SECURITY`)
	problem := requireOneProblem(t, check(db), "rls:", "gray.unguarded", "no policy")
	assert.NotContains(t, problem, "not enabled")
	assert.NotContains(t, problem, "not forced")
}

// A view the owner runs reads the tables with the owner's rights, which
// bypass row-level security.
func TestCheckOwnerRunView(t *testing.T) {
	for _, c := range []struct{ name, sql string }{
		{"api.leak", `CREATE VIEW api.leak AS SELECT * FROM gray.tasks`},
		{"gray.leak", `CREATE VIEW gray.leak AS SELECT * FROM gray.tasks`},
		{"api.leak", `CREATE VIEW api.leak WITH (security_invoker = off) AS SELECT * FROM gray.tasks`},
	} {
		t.Run(c.sql, func(t *testing.T) {
			db := testdb.Fresh(t)
			ownerExec(t, db, c.sql)
			requireOneProblem(t, check(db), "view:", c.name)
		})
	}
}

// An invoker view checks its tables as its caller, so its owner does not
// matter. Postgres stores the option as written, so "on" and "yes" must
// count as true.
func TestCheckInvokerViewPasses(t *testing.T) {
	db := testdb.Fresh(t)
	ownerExec(t, db,
		`CREATE VIEW api.invoker_on WITH (security_invoker = on) AS SELECT * FROM gray.tasks`,
		`CREATE VIEW gray.invoker_yes WITH (security_invoker = yes) AS SELECT * FROM gray.tasks`,
		`CREATE VIEW api.invoker_bare WITH (security_invoker) AS SELECT * FROM gray.tasks`)
	require.NoError(t, check(db))
}

func TestCheckExtraDefiner(t *testing.T) {
	for _, c := range []struct{ name, sql string }{
		{"gray.extra()", `CREATE FUNCTION gray.extra() RETURNS int
			LANGUAGE sql SECURITY DEFINER SET search_path = gray, pg_temp AS 'SELECT 1'`},
		{"api.extra()", `CREATE FUNCTION api.extra() RETURNS int
			LANGUAGE sql SECURITY DEFINER SET search_path = gray, pg_temp AS 'SELECT 1'`},
		// An overload of an allowed name is not one of the allowed three.
		{"gray.create_project(text, text)", `CREATE FUNCTION gray.create_project(a text, b text) RETURNS uuid
			LANGUAGE sql SECURITY DEFINER SET search_path = gray, pg_temp AS 'SELECT NULL::uuid'`},
	} {
		t.Run(c.name, func(t *testing.T) {
			db := testdb.Fresh(t)
			ownerExec(t, db, c.sql)
			requireOneProblem(t, check(db), "definer:", c.name)
		})
	}
}

func TestCheckDefinerWithoutSearchPath(t *testing.T) {
	for _, alter := range []string{
		`RESET search_path`,
		`SET search_path = public, gray, pg_temp`,
		`SET search_path = pg_temp, gray`,
		`SET search_path = gray`,
		// One schema named "gray, pg_temp", not two.
		`SET search_path = 'gray, pg_temp'`,
	} {
		t.Run(alter, func(t *testing.T) {
			db := testdb.Fresh(t)
			ownerExec(t, db, `ALTER FUNCTION gray.is_project_member(uuid) `+alter)
			requireOneProblem(t, check(db), "definer:", "gray.is_project_member(uuid)", "search_path")
		})
	}
}

// The rule is about the schemas the path lists, not how it was spelled.
func TestCheckDefinerSearchPathSpelling(t *testing.T) {
	db := testdb.Fresh(t)
	ownerExec(t, db, `ALTER FUNCTION gray.is_project_member(uuid) SET search_path TO "gray","pg_temp"`)
	require.NoError(t, check(db))
}

func TestCheckPublicExecute(t *testing.T) {
	db := testdb.Fresh(t)
	ownerExec(t, db, `GRANT EXECUTE ON FUNCTION gray.ensure_user(text, text, text) TO PUBLIC`)
	requireOneProblem(t, check(db), "execute:", "gray.ensure_user")
}

func TestCheckVersionBehind(t *testing.T) {
	db := testdb.Fresh(t)
	latest := migrate.LatestVersion()
	err := schemacheck.Check(context.Background(), db.App, latest+1)
	requireOneProblem(t, err, "migration:", fmt.Sprint(latest), fmt.Sprint(latest+1))
}

func TestCheckVersionAhead(t *testing.T) {
	db := testdb.Fresh(t)
	latest := migrate.LatestVersion()
	err := schemacheck.Check(context.Background(), db.App, latest-1)
	requireOneProblem(t, err, "migration:", fmt.Sprint(latest), fmt.Sprint(latest-1))
}

func TestCheckDirty(t *testing.T) {
	db := testdb.Fresh(t)
	ownerExec(t, db, `UPDATE public.schema_migrations SET dirty = true`)
	requireOneProblem(t, check(db), "migration:", "dirty: true")
}

func TestCheckReportsEveryProblem(t *testing.T) {
	db := testdb.Fresh(t)
	ownerExec(t, db,
		`CREATE TABLE gray.loose_a (id int)`,
		`CREATE TABLE gray.loose_b (id int)`,
		`UPDATE public.schema_migrations SET dirty = true`)
	err := check(db)
	got := problems(t, err)
	require.Len(t, got, 3, "problems: %q", got)
	assert.True(t, strings.HasPrefix(got[0], "rls:"), got[0])
	assert.Contains(t, got[0], "gray.loose_a")
	assert.True(t, strings.HasPrefix(got[1], "rls:"), got[1])
	assert.Contains(t, got[1], "gray.loose_b")
	assert.True(t, strings.HasPrefix(got[2], "migration:"), got[2])
	for _, problem := range got {
		assert.Contains(t, err.Error(), problem)
	}
}

// failingQuerier passes queries through to Querier, except the one numbered
// failAt (from zero), which fails. A negative failAt fails none; calls
// counts the queries made.
type failingQuerier struct {
	schemacheck.Querier
	failAt, calls int
}

var errInjected = errors.New("injected query failure")

func (q *failingQuerier) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	n := q.calls
	q.calls++
	if n == q.failAt {
		return nil, errInjected
	}
	return q.Querier.Query(ctx, sql, args...)
}

// A catalog query that fails is an error, never a pass and never a problem.
func TestCheckQueryFailureIsAnError(t *testing.T) {
	db := testdb.Fresh(t)
	counter := &failingQuerier{Querier: db.App, failAt: -1}
	require.NoError(t, schemacheck.Check(context.Background(), counter, migrate.LatestVersion()))
	require.Positive(t, counter.calls)

	for i := range counter.calls {
		t.Run(fmt.Sprintf("query %d", i), func(t *testing.T) {
			q := &failingQuerier{Querier: db.App, failAt: i}
			err := schemacheck.Check(context.Background(), q, migrate.LatestVersion())
			require.ErrorIs(t, err, errInjected)
			var checkErr *schemacheck.Error
			assert.False(t, errors.As(err, &checkErr), "a failed query is reported as a problem")
		})
	}

	// A real failure too: the context is already done.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := schemacheck.Check(ctx, db.App, migrate.LatestVersion())
	require.Error(t, err)
	var checkErr *schemacheck.Error
	assert.False(t, errors.As(err, &checkErr), "a failed query is reported as a problem")
}
