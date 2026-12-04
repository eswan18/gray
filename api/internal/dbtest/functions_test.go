package dbtest

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/testdb"
)

// ensureUser calls gray.ensure_user as gray_app.
func ensureUser(db *testdb.DB, idpUserID, timezone string) (uuid.UUID, error) {
	var id uuid.UUID
	err := db.App.QueryRow(context.Background(),
		`SELECT gray.ensure_user($1, 'Test user', $2)`, idpUserID, timezone).Scan(&id)
	return id, err
}

// requireOneUserAndProject asserts that exactly one user has idpUserID, with
// id user, and that exactly one project and one membership were made for it.
func requireOneUserAndProject(t *testing.T, db *testdb.DB, idpUserID string, user uuid.UUID) {
	t.Helper()
	var users, projects, memberships int
	require.NoError(t, db.Owner.QueryRow(context.Background(), `
		SELECT (SELECT count(*) FROM gray.users WHERE idp_user_id = $1),
		       (SELECT count(*) FROM gray.projects WHERE created_by = $2),
		       (SELECT count(*) FROM gray.project_members WHERE user_id = $2)`,
		idpUserID, user).Scan(&users, &projects, &memberships))
	assert.Equal(t, 1, users, "users")
	assert.Equal(t, 1, projects, "projects")
	assert.Equal(t, 1, memberships, "memberships")
}

func TestEnsureUserIsIdempotent(t *testing.T) {
	db := testdb.Fresh(t)
	idp := "idempotent|" + uuid.NewString()
	first, err := ensureUser(db, idp, "UTC")
	require.NoError(t, err)
	second, err := ensureUser(db, idp, "UTC")
	require.NoError(t, err)
	assert.Equal(t, first, second)
	requireOneUserAndProject(t, db, idp, first)
}

func TestEnsureUserConcurrent(t *testing.T) {
	db := testdb.Fresh(t)
	idp := "concurrent|" + uuid.NewString()
	const callers = 8
	ids := make([]uuid.UUID, callers)
	errs := make([]error, callers)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range callers {
		wg.Go(func() {
			<-start
			ids[i], errs[i] = ensureUser(db, idp, "UTC")
		})
	}
	close(start)
	wg.Wait()

	for i := range callers {
		require.NoError(t, errs[i], "caller %d", i)
		assert.Equal(t, ids[0], ids[i], "caller %d", i)
	}
	requireOneUserAndProject(t, db, idp, ids[0])
}

func TestEnsureUserCreatesPersonalProject(t *testing.T) {
	db := testdb.Fresh(t)
	user := db.NewUser(t, "UTC")
	var name, role string
	var createdBy, member uuid.UUID
	var members int
	require.NoError(t, db.Owner.QueryRow(context.Background(), `
		SELECT p.name, p.created_by, m.user_id, m.role,
		       (SELECT count(*) FROM gray.project_members WHERE project_id = p.id)
		FROM gray.users u
		JOIN gray.projects p ON p.id = u.personal_project_id
		JOIN gray.project_members m ON m.project_id = p.id
		WHERE u.id = $1`, user).Scan(&name, &createdBy, &member, &role, &members))
	assert.Equal(t, "Personal", name)
	assert.Equal(t, user, createdBy, "created_by")
	assert.Equal(t, user, member, "member")
	assert.Equal(t, "owner", role)
	assert.Equal(t, 1, members, "memberships of the personal project")
}

func TestEnsureUserUsesNewTaskDefaults(t *testing.T) {
	db := testdb.Fresh(t)
	user := db.NewUser(t, "UTC")
	var repeatMode, overdueMode string
	require.NoError(t, db.Owner.QueryRow(context.Background(), `
		SELECT new_task_repeat_mode, new_task_overdue_mode FROM gray.users WHERE id = $1`,
		user).Scan(&repeatMode, &overdueMode))
	assert.Equal(t, "schedule", repeatMode)
	assert.Equal(t, "stay", overdueMode)
}

// The users table's check accepts any zone Postgres does, abbreviations
// included; its time zone trigger accepts only IANA Area/Location names and
// UTC, and ensure_user relies on the trigger for a new user. A returning
// user's zone is not checked (TestEnsureUserReturningUserIgnoresTimezone).
func TestEnsureUserAcceptsOnlyIANATimezones(t *testing.T) {
	db := testdb.Fresh(t)
	for _, c := range []struct {
		timezone string
		ok       bool
	}{
		{"America/Chicago", true},
		{"UTC", true},
		{"EST", false},     // an abbreviation, and a legacy tz database zone
		{"EST5EDT", false}, // a POSIX-style legacy zone
		{"PDT", false},     // an abbreviation only
		{"UTC+3", false},   // a POSIX offset
		{"Mars/Phobos", false},
		// Where the zone directory has them (Debian's does; this image's
		// does not), pg_timezone_names lists these copies of every zone.
		{"posix/America/Chicago", false},
		{"right/America/Chicago", false},
	} {
		t.Run(c.timezone, func(t *testing.T) {
			idp := "tz|" + uuid.NewString()
			user, err := ensureUser(db, idp, c.timezone)
			if !c.ok {
				requirePgError(t, err, invalidParameterValue, "")
				var users int
				require.NoError(t, db.Owner.QueryRow(context.Background(),
					`SELECT count(*) FROM gray.users WHERE idp_user_id = $1`, idp).Scan(&users))
				assert.Zero(t, users, "users created")
				return
			}
			require.NoError(t, err)
			var stored string
			require.NoError(t, db.Owner.QueryRow(context.Background(),
				`SELECT timezone FROM gray.users WHERE id = $1`, user).Scan(&stored))
			assert.Equal(t, c.timezone, stored)
		})
	}
}

// The time zone rule binds every write to users.timezone, not only
// ensure_user's.
func TestTimezoneUpdatesMustBeIANA(t *testing.T) {
	db := testdb.Fresh(t)
	user := db.NewUser(t, "UTC")
	update := `UPDATE gray.users SET timezone = $2 WHERE id = $1`

	_, err := execAs(t, db, user, update, user, "EST")
	requirePgError(t, err, invalidParameterValue, "")

	n, err := execAs(t, db, user, update, user, "Europe/Paris")
	require.NoError(t, err)
	assert.Equal(t, int64(1), n, "rows affected")

	// The owner is bound too.
	_, err = insertUserWithTimezone(context.Background(), db, "EST")
	requirePgError(t, err, invalidParameterValue, "")
}

func TestCreateProjectNeedsAUser(t *testing.T) {
	db := testdb.Fresh(t)
	create := func(tx pgx.Tx) error {
		var id uuid.UUID
		return tx.QueryRow(context.Background(),
			`SELECT gray.create_project('Work')`).Scan(&id)
	}
	requirePgError(t, db.AsNobody(t, create), insufficientPrivilege, "")
	requirePgError(t, db.AsSetting(t, "", create), insufficientPrivilege, "")
	requirePgError(t, db.AsSetting(t, "not-a-uuid", create), insufficientPrivilege, "")

	var projects int
	require.NoError(t, db.Owner.QueryRow(context.Background(),
		`SELECT count(*) FROM gray.projects`).Scan(&projects))
	assert.Zero(t, projects)
}

func TestCreateProjectMakesCallerOwner(t *testing.T) {
	db := testdb.Fresh(t)
	ctx := context.Background()
	user := db.NewUser(t, "UTC")

	var project, createdBy uuid.UUID
	var name string
	type membership struct {
		User uuid.UUID
		Role string
	}
	var members []membership
	require.NoError(t, db.AsUser(t, user, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT gray.create_project('Work')`).Scan(&project); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT name, created_by FROM gray.projects WHERE id = $1`,
			project).Scan(&name, &createdBy); err != nil {
			return err
		}
		rows, err := tx.Query(ctx,
			`SELECT user_id, role FROM gray.project_members WHERE project_id = $1`, project)
		if err != nil {
			return err
		}
		members, err = pgx.CollectRows(rows, pgx.RowToStructByPos[membership])
		return err
	}))
	assert.Equal(t, "Work", name)
	assert.Equal(t, user, createdBy, "created_by")
	assert.Equal(t, []membership{{user, "owner"}}, members)
}

func TestCurrentUserID(t *testing.T) {
	db := testdb.Fresh(t)
	user := uuid.New()
	read := func(got **uuid.UUID) func(pgx.Tx) error {
		return func(tx pgx.Tx) error {
			return tx.QueryRow(context.Background(), `SELECT gray.current_user_id()`).Scan(got)
		}
	}

	var asUser, asNobody, asEmpty, asMalformed *uuid.UUID
	require.NoError(t, db.AsUser(t, user, read(&asUser)))
	require.NoError(t, db.AsNobody(t, read(&asNobody)))
	require.NoError(t, db.AsSetting(t, "", read(&asEmpty)))
	require.NoError(t, db.AsSetting(t, "not-a-uuid", read(&asMalformed)))
	if assert.NotNil(t, asUser) {
		assert.Equal(t, user, *asUser)
	}
	assert.Nil(t, asNobody, "no setting")
	assert.Nil(t, asEmpty, "empty setting")
	assert.Nil(t, asMalformed, "malformed setting")
}

// current_user_id runs with its caller's search_path, on which pg_temp comes
// first for type names unless listed. Its names are bound when it is created,
// so a temporary type named uuid changes nothing.
//
// gray_app may not create temporary objects (TestNoTemporaryObjects), which
// already prevents this. Granting it TEMPORARY on this test's own database
// reaches the function's own defence, which must hold should that grant ever
// return, as it may where the owner cannot revoke it.
func TestCurrentUserIDIgnoresCallerSearchPath(t *testing.T) {
	db := testdb.Fresh(t)
	ctx := context.Background()
	_, err := db.Owner.Exec(ctx, `
		DO $$ BEGIN
			EXECUTE format('GRANT TEMPORARY ON DATABASE %I TO gray_app', current_database());
		END $$`)
	require.NoError(t, err)

	user := uuid.New()
	var got *uuid.UUID
	err = db.AsUser(t, user, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `CREATE TYPE pg_temp.uuid AS (shadow int)`); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT gray.current_user_id()`).Scan(&got); err != nil {
			return err
		}
		return errRollback // drop the type with the transaction
	})
	require.ErrorIs(t, err, errRollback)
	if assert.NotNil(t, got) {
		assert.Equal(t, user, *got)
	}
}

// The SECURITY DEFINER allowlist (spec 5.3). Any other definer function, in
// any schema, fails this test.
func TestOnlyThreeDefinerFunctions(t *testing.T) {
	db := testdb.Fresh(t)
	rows, err := db.Owner.Query(context.Background(), `
		SELECT n.nspname || '.' || p.proname, coalesce(p.proconfig, '{}')
		FROM pg_proc p
		JOIN pg_namespace n ON n.oid = p.pronamespace
		WHERE p.prosecdef
		  AND n.nspname NOT IN ('pg_catalog', 'information_schema')
		ORDER BY 1`)
	require.NoError(t, err)
	type definer struct {
		Name   string
		Config []string
	}
	got, err := pgx.CollectRows(rows, pgx.RowToStructByPos[definer])
	require.NoError(t, err)

	want := []string{"gray.create_project", "gray.ensure_user", "gray.member_project_ids"}
	names := make([]string, len(got))
	for i, fn := range got {
		names[i] = fn.Name
		assert.Equal(t, []string{"gray", "pg_temp"}, searchPath(fn.Config), "%s search_path", fn.Name)
	}
	assert.Equal(t, want, names)
}

// searchPath returns the schemas a function's search_path setting lists, or
// nil when it sets none.
func searchPath(config []string) []string {
	for _, setting := range config {
		value, ok := strings.CutPrefix(setting, "search_path=")
		if !ok {
			continue
		}
		schemas := strings.Split(value, ",")
		for i, s := range schemas {
			schemas[i] = strings.TrimSpace(s)
		}
		return schemas
	}
	return nil
}
