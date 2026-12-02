package schemacheck_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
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

// createRole creates a NOLOGIN role with attrs as the owner and drops it,
// with every membership it is part of, when the test ends.
func createRole(t *testing.T, db *testdb.DB, name, attrs string) {
	t.Helper()
	alterRoles(t, db,
		fmt.Sprintf(`CREATE ROLE %s NOLOGIN %s`, name, attrs),
		fmt.Sprintf(`DROP ROLE %s`, name))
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
	assert.Contains(t, problem, "CREATEROLE")
	assert.Contains(t, problem, "owns")
	assert.Contains(t, problem, "gray_views")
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
	t.Run("direct", func(t *testing.T) {
		db := testdb.Fresh(t)
		alterRoles(t, db, `GRANT gray_views TO gray_app`, `REVOKE gray_views FROM gray_app`)
		requireOneProblem(t, check(db), "role:", "gray_app", "member of", "gray_views")
	})
	t.Run("through another role", func(t *testing.T) {
		db := testdb.Fresh(t)
		createRole(t, db, "gray_test_mid", "")
		ownerExec(t, db, `GRANT gray_views TO gray_test_mid`, `GRANT gray_test_mid TO gray_app`)
		requireOneProblem(t, check(db), "role:", "gray_app", "member of", "gray_views", "gray_test_mid")
	})
}

// A role the app can become, by any chain of memberships, would let it
// escape row-level security with one SET ROLE. Only gray_filter is allowed.
func TestCheckAppRoleMemberOfStrongRole(t *testing.T) {
	t.Run("direct", func(t *testing.T) {
		db := testdb.Fresh(t)
		createRole(t, db, "gray_test_strong", "BYPASSRLS")
		ownerExec(t, db, `GRANT gray_test_strong TO gray_app`)
		requireOneProblem(t, check(db), "role:", "gray_app", "member of", "gray_test_strong")
	})
	t.Run("through another role", func(t *testing.T) {
		db := testdb.Fresh(t)
		createRole(t, db, "gray_test_strong", "BYPASSRLS")
		createRole(t, db, "gray_test_mid", "")
		ownerExec(t, db, `GRANT gray_test_strong TO gray_test_mid`, `GRANT gray_test_mid TO gray_app`)
		requireOneProblem(t, check(db), "role:", "gray_app", "member of", "gray_test_mid", "gray_test_strong")
	})
}

// gray_filter must be a member of no role. gray_app is a member of
// gray_filter, so it gains the same membership, which is a second, separate
// problem: gray_app could SET ROLE to it.
func TestCheckFilterRoleMemberOfRole(t *testing.T) {
	db := testdb.Fresh(t)
	createRole(t, db, "gray_test_other", "")
	ownerExec(t, db, `GRANT gray_test_other TO gray_filter`)
	got := problems(t, check(db))
	require.Len(t, got, 2, "problems: %q", got)
	for i, role := range []string{"gray_app", "gray_filter"} {
		assert.True(t, strings.HasPrefix(got[i], "role: "+role+" "), got[i])
		assert.Contains(t, got[i], "member of")
		assert.Contains(t, got[i], "gray_test_other")
	}
}

func TestCheckViewsRoleMemberOfRole(t *testing.T) {
	db := testdb.Fresh(t)
	createRole(t, db, "gray_test_other", "")
	ownerExec(t, db, `GRANT gray_test_other TO gray_views`)
	requireOneProblem(t, check(db), "role:", "gray_views", "member of", "gray_test_other")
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

// gray_views may own views in gray and api only. The view rule accepts this
// view, since gray_views owns it; the role rule does not.
func TestCheckViewsRoleOwnsViewElsewhere(t *testing.T) {
	db := testdb.Fresh(t)
	ownerExec(t, db,
		`CREATE VIEW public.views_owned AS SELECT 1 AS x`,
		`GRANT CREATE ON SCHEMA public TO gray_views`,
		`ALTER VIEW public.views_owned OWNER TO gray_views`,
		`REVOKE CREATE ON SCHEMA public FROM gray_views`)
	requireOneProblem(t, check(db), "role:", "gray_views", "view public.views_owned")
}

// REPLICATION and CREATEDB are missing here: the test owner, like Neon's
// neondb_owner, has neither, and Postgres lets only a role that has one of
// them give it to another. TestRoleAttributeProblems, in roles_test.go,
// covers them.
func TestCheckRoleAttributes(t *testing.T) {
	for _, c := range []struct {
		role, do, undo, want string
	}{
		{"gray_filter", "LOGIN", "NOLOGIN", "can log in"},
		{"gray_filter", "BYPASSRLS", "NOBYPASSRLS", "BYPASSRLS"},
		{"gray_filter", "CREATEROLE", "NOCREATEROLE", "CREATEROLE"},
		{"gray_views", "LOGIN", "NOLOGIN", "can log in"},
		{"gray_views", "BYPASSRLS", "NOBYPASSRLS", "BYPASSRLS"},
		{"gray_views", "CREATEROLE", "NOCREATEROLE", "CREATEROLE"},
		{"gray_app", "BYPASSRLS", "NOBYPASSRLS", "BYPASSRLS"},
		{"gray_app", "CREATEROLE", "NOCREATEROLE", "CREATEROLE"},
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

// A role with several attributes it must not have is one problem that lists
// them all.
func TestCheckRoleAttributesCombined(t *testing.T) {
	for _, role := range []string{"gray_app", "gray_filter"} {
		t.Run(role, func(t *testing.T) {
			db := testdb.Fresh(t)
			alterRoles(t, db,
				fmt.Sprintf(`ALTER ROLE %s BYPASSRLS CREATEROLE`, role),
				fmt.Sprintf(`ALTER ROLE %s NOBYPASSRLS NOCREATEROLE`, role))
			requireOneProblem(t, check(db), "role:", role, "BYPASSRLS", "CREATEROLE")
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

func TestCheckPartitionedTableWithoutRLS(t *testing.T) {
	db := testdb.Fresh(t)
	ownerExec(t, db, `CREATE TABLE gray.parted (id int) PARTITION BY RANGE (id)`)
	requireOneProblem(t, check(db), "rls:", "gray.parted", "not enabled", "not forced", "no policy")
}

// Schema api holds only views, so a table there is a problem however well
// its row-level security is set up.
func TestCheckTableInAPI(t *testing.T) {
	t.Run("with row-level security", func(t *testing.T) {
		db := testdb.Fresh(t)
		ownerExec(t, db,
			`CREATE TABLE api.stray (id int)`,
			`ALTER TABLE api.stray ENABLE ROW LEVEL SECURITY`,
			`ALTER TABLE api.stray FORCE ROW LEVEL SECURITY`,
			`CREATE POLICY stray_select ON api.stray FOR SELECT USING (true)`)
		problem := requireOneProblem(t, check(db), "rls:", "api.stray", "only views")
		assert.NotContains(t, problem, "not enabled")
	})
	t.Run("without row-level security", func(t *testing.T) {
		db := testdb.Fresh(t)
		ownerExec(t, db, `CREATE TABLE api.stray (id int)`)
		requireOneProblem(t, check(db), "rls:", "api.stray", "only views",
			"not enabled", "not forced", "no policy")
	})
}

// Row-level security cannot be enabled on a foreign table, so one in gray
// or api is a problem. Every foreign data wrapper needs a superuser to
// create, and tests use a superuser only to create the owner role and the
// databases, so this test, which runs as the owner, cannot create one.
func TestCheckForeignTable(t *testing.T) {
	db := testdb.Fresh(t)
	_, err := db.Owner.Exec(context.Background(), `CREATE EXTENSION postgres_fdw`)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "42501" { // insufficient_privilege
		t.Skip("skipping: creating a foreign table needs a foreign data wrapper, and " +
			"postgres_fdw needs a superuser to create, which the test owner is not")
	}
	require.NoError(t, err)
	ownerExec(t, db,
		`CREATE SERVER loopback FOREIGN DATA WRAPPER postgres_fdw`,
		`CREATE FOREIGN TABLE gray.remote (id int) SERVER loopback`)
	requireOneProblem(t, check(db), "rls:", "gray.remote", "foreign table")
}

// A view the owner runs reads the tables with the owner's rights, which
// bypass row-level security.
func TestCheckOwnerRunView(t *testing.T) {
	for _, c := range []struct{ name, sql string }{
		{"api.leak", `CREATE VIEW api.leak AS SELECT * FROM gray.tasks`},
		{"gray.leak", `CREATE VIEW gray.leak AS SELECT * FROM gray.tasks`},
		{"public.leak", `CREATE VIEW public.leak AS SELECT * FROM gray.tasks`},
		{"api.leak", `CREATE VIEW api.leak WITH (security_invoker = off) AS SELECT * FROM gray.tasks`},
	} {
		t.Run(c.sql, func(t *testing.T) {
			db := testdb.Fresh(t)
			ownerExec(t, db, c.sql)
			requireOneProblem(t, check(db), "view:", c.name)
		})
	}
}

// A database whose default collation is a libc locale other than C, POSIX
// or C.UTF-8 is refused, with that one problem, by the check as a whole.
// postgres:18-alpine accepts en_US.utf8 as a name; musl's strcoll compares
// it as bytes, but the rule goes by the name, since glibc's does not.
// TestCheckPassesOnMigratedDatabase is the other side: every test database
// is created with the builtin provider's C.UTF-8.
func TestCheckDatabaseWithUnboundedCollation(t *testing.T) {
	db := testdb.FreshLibc(t, "en_US.utf8")
	requireOneProblem(t, check(db), "collation: the database's default collation is libc", `"en_US.utf8"`,
		"cannot be bounded")
}

// A column in gray with an unbounded collation, or a nondeterministic one,
// is refused by the check as a whole, one problem each; a column with C or
// the builtin provider's C.UTF-8 is not.
func TestCheckColumnsWithUnsafeCollations(t *testing.T) {
	db := testdb.Fresh(t)
	ownerExec(t, db,
		`CREATE COLLATION gray.probe_libc (provider = libc, locale = 'en_US.utf8')`,
		`CREATE COLLATION gray.probe_ci (provider = icu, locale = 'und-u-ks-level2', deterministic = false)`,
		`ALTER TABLE gray.comments
			ADD COLUMN probe_libc text COLLATE gray.probe_libc,
			ADD COLUMN probe_ci text COLLATE gray.probe_ci,
			ADD COLUMN probe_c text COLLATE "C",
			ADD COLUMN probe_builtin text COLLATE pg_c_utf8`)
	got := problems(t, check(db))
	require.Len(t, got, 2, "problems: %q", got)
	assert.Equal(t, "collation: column gray.comments.probe_ci has collation gray.probe_ci, which is nondeterministic; "+
		"the filter prices equality of text as a byte comparison", got[0])
	assert.True(t, strings.HasPrefix(got[1],
		`collation: column gray.comments.probe_libc has collation gray.probe_libc, libc "en_US.utf8"; `), got[1])
}

// With standard_conforming_strings off, a backslash in a string literal is an
// escape, so a LIKE pattern written as 'pg\_temp%' loses its backslash and its
// underscore matches any character. The check must not depend on the
// setting: it still passes on the migrated database, and still reports a
// view in a schema whose name differs from a system prefix only there.
func TestCheckWithoutStandardConformingStrings(t *testing.T) {
	for _, schema := range []string{"pgxtemp1", "pgxtoast1"} {
		t.Run(schema, func(t *testing.T) {
			db := testdb.Fresh(t)
			ctx := context.Background()
			conn, err := pgx.Connect(ctx, db.AppURL)
			require.NoError(t, err)
			t.Cleanup(func() {
				if err := conn.Close(ctx); err != nil {
					t.Errorf("close connection: %v", err)
				}
			})
			_, err = conn.Exec(ctx, `SET standard_conforming_strings = off`)
			require.NoError(t, err)
			var setting string
			require.NoError(t, conn.QueryRow(ctx, `SHOW standard_conforming_strings`).Scan(&setting))
			require.Equal(t, "off", setting)

			require.NoError(t, schemacheck.Check(ctx, conn, migrate.LatestVersion()))

			ownerExec(t, db,
				`CREATE SCHEMA `+schema,
				`CREATE VIEW `+schema+`.leak AS SELECT * FROM gray.tasks`)
			err = schemacheck.Check(ctx, conn, migrate.LatestVersion())
			requireOneProblem(t, err, "view:", schema+".leak")
		})
	}
}

// A temporary object lives in its session's pg_temp_N schema, which the view
// and definer rules skip as a system schema. A temporary view the owner
// creates reads gray.tasks with the owner's rights, and a temporary SECURITY
// DEFINER function is on no allowlist, yet neither is reported, whatever
// standard_conforming_strings is on the checking connection.
func TestCheckIgnoresTemporarySchema(t *testing.T) {
	db := testdb.Fresh(t)
	ctx := context.Background()

	// A temporary schema's objects last only as long as the session that
	// created them, so the owner's connection stays out of the pool, and
	// open, until the test ends.
	owner, err := db.Owner.Acquire(ctx)
	require.NoError(t, err)
	t.Cleanup(owner.Release)
	for _, sql := range []string{
		`CREATE TEMP VIEW temp_leak AS SELECT * FROM gray.tasks`,
		`CREATE FUNCTION pg_temp.temp_definer() RETURNS int LANGUAGE sql SECURITY DEFINER AS 'SELECT 1'`,
	} {
		_, err := owner.Exec(ctx, sql)
		require.NoError(t, err, sql)
	}
	rows, err := owner.Query(ctx, `
		SELECT n.nspname FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE c.oid = 'pg_temp.temp_leak'::regclass
		UNION ALL
		SELECT n.nspname FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace
		WHERE p.oid = 'pg_temp.temp_definer()'::regprocedure`)
	require.NoError(t, err)
	schemas, err := pgx.CollectRows(rows, pgx.RowTo[string])
	require.NoError(t, err)
	require.Len(t, schemas, 2)
	for _, schema := range schemas {
		require.True(t, strings.HasPrefix(schema, "pg_temp_"), "object is in schema %s", schema)
	}

	// Through db.App, with the server's default settings.
	require.NoError(t, check(db))

	for _, setting := range []string{"on", "off"} {
		t.Run("standard_conforming_strings "+setting, func(t *testing.T) {
			conn, err := pgx.Connect(ctx, db.AppURL)
			require.NoError(t, err)
			t.Cleanup(func() {
				if err := conn.Close(ctx); err != nil {
					t.Errorf("close connection: %v", err)
				}
			})
			_, err = conn.Exec(ctx, `SET standard_conforming_strings = `+setting)
			require.NoError(t, err)
			var got string
			require.NoError(t, conn.QueryRow(ctx, `SHOW standard_conforming_strings`).Scan(&got))
			require.Equal(t, setting, got)

			require.NoError(t, schemacheck.Check(ctx, conn, migrate.LatestVersion()))
		})
	}
}

// A materialized view keeps the rows it was refreshed with and is read
// without row-level security, so one is a problem wherever it is.
func TestCheckMaterializedView(t *testing.T) {
	for _, name := range []string{"gray.snapshot", "api.snapshot", "public.snapshot"} {
		t.Run(name, func(t *testing.T) {
			db := testdb.Fresh(t)
			ownerExec(t, db, `CREATE MATERIALIZED VIEW `+name+` AS SELECT * FROM gray.tasks`)
			requireOneProblem(t, check(db), "view:", name, "materialized view")
		})
	}
}

// Objects that belong to an extension are the platform's, not the schema's,
// and are skipped, except in gray and api: there an owner could otherwise
// hide an object from the check by adding it to an extension. Each object
// here is reported until it joins one, and in gray and api after too.
func TestCheckExtensionObjects(t *testing.T) {
	for _, c := range []struct {
		schema   string
		reported bool
	}{
		{"public", false},
		{"gray", true},
		{"api", true},
	} {
		t.Run(c.schema, func(t *testing.T) {
			db := testdb.Fresh(t)
			view := c.schema + ".ext_view"
			snapshot := c.schema + ".ext_snapshot"
			definer := c.schema + ".ext_definer()"
			ownerExec(t, db,
				`CREATE EXTENSION pgcrypto`,
				`CREATE VIEW `+view+` AS SELECT * FROM gray.tasks`,
				`CREATE MATERIALIZED VIEW `+snapshot+` AS SELECT * FROM gray.tasks`,
				`CREATE FUNCTION `+definer+` RETURNS int LANGUAGE sql SECURITY DEFINER AS 'SELECT 1'`)
			before := problems(t, check(db))
			require.Len(t, before, 3, "problems before joining the extension: %q", before)
			for i, want := range []struct{ prefix, name string }{
				{"view:", snapshot},
				{"view:", view},
				{"definer:", definer},
			} {
				assert.True(t, strings.HasPrefix(before[i], want.prefix), before[i])
				assert.Contains(t, before[i], want.name)
			}

			ownerExec(t, db,
				`ALTER EXTENSION pgcrypto ADD VIEW `+view,
				`ALTER EXTENSION pgcrypto ADD MATERIALIZED VIEW `+snapshot,
				`ALTER EXTENSION pgcrypto ADD FUNCTION `+definer)
			if c.reported {
				require.Equal(t, before, problems(t, check(db)))
			} else {
				require.NoError(t, check(db))
			}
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
		{"public.extra()", `CREATE FUNCTION public.extra() RETURNS int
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

func TestCheckNoMigrationRecorded(t *testing.T) {
	db := testdb.Fresh(t)
	ownerExec(t, db, `DELETE FROM public.schema_migrations`)
	requireOneProblem(t, check(db), "migration:", "0 rows", fmt.Sprint(migrate.LatestVersion()))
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
