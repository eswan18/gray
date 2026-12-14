package dbtest

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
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

// Memberships are written only by the SECURITY DEFINER functions.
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

// appUpdatableColumns lists, per table, the only columns gray_app may
// UPDATE. Never among them: id, created_at, updated_at (the trigger sets it),
// created_by, author_id, actor_id, idp_user_id, personal_project_id,
// filters.user_id, and the children's task_id, label_id and project_id.
// users.username is identity's username, which only sign-in writes, on the
// signed-in user's own row (migration 0010). account_access's are an
// owner's decision alone: whose row it is, its username and its note are
// never rewritten.
var appUpdatableColumns = map[string][]string{
	"images":         {"task_id", "comment_id", "deleted_at", "purged_at"},
	"account_access": {"standing", "grant_reason", "decided_at"},
	"users": {"display_name", "timezone", "new_task_repeat_mode",
		"new_task_overdue_mode", "deleted_at", "username"},
	"projects":        {"name", "deleted_at"},
	"project_members": nil,
	"tasks": {"project_id", "title", "description", "priority", "due_date", "due_time",
		"ready_date", "ready_lead_days", "rrule", "repeat_mode", "overdue_mode",
		"completed_at", "parent_task_id", "position", "assignee_id", "deleted_at"},
	"task_events": nil,
	"labels":      {"name", "deleted_at"},
	"task_labels": {"deleted_at"},
	"comments":    {"body", "deleted_at"},
	"filters":     {"name", "where_clause", "position", "deleted_at"},
}

func TestAppRoleUpdatableColumns(t *testing.T) {
	requireAppColumns(t, testdb.Fresh(t), "UPDATE", appUpdatableColumns)
}

// appInsertableColumns lists, per table, the only columns gray_app may
// INSERT. Never among them: id, created_at, updated_at and deleted_at, so a
// server bug cannot choose a row's id, backdate it or create it deleted; nor
// task_events.occurred_at, whose default is the record of when it happened.
// Who did it (created_by, author_id, actor_id, filters.user_id) is
// insertable, and the INSERT policies require it to be the current user.
// An account asks for access with its own id, its username and a note; its
// standing is the default, pending, which the INSERT policy requires.
var appInsertableColumns = map[string][]string{
	"images":          {"created_by", "media_type", "data", "object_size"},
	"account_access":  {"idp_user_id", "username", "note"},
	"users":           nil,
	"projects":        nil,
	"project_members": nil,
	"tasks": {"project_id", "title", "description", "priority", "due_date", "due_time",
		"ready_date", "ready_lead_days", "rrule", "repeat_mode", "overdue_mode",
		"completed_at", "created_by", "parent_task_id", "position", "assignee_id"},
	"task_events": {"task_id", "project_id", "kind", "occurrence_date", "actor_id", "rolled_forward"},
	"labels":      {"project_id", "name"},
	"task_labels": {"task_id", "label_id", "project_id"},
	"comments":    {"task_id", "project_id", "author_id", "body"},
	"filters":     {"user_id", "name", "where_clause", "position"},
}

func TestAppRoleInsertableColumns(t *testing.T) {
	requireAppColumns(t, testdb.Fresh(t), "INSERT", appInsertableColumns)
}

// requireAppColumns asserts that the columns of the tables in gray on which
// gray_app holds privilege, whether granted on the column or on its whole
// table, are exactly want.
func requireAppColumns(t *testing.T, db *testdb.DB, privilege string, want map[string][]string) {
	t.Helper()
	rows, err := db.Owner.Query(context.Background(), `
		SELECT c.relname::text, a.attname::text
		FROM pg_class c
		JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum > 0 AND NOT a.attisdropped
		WHERE c.relnamespace = 'gray'::regnamespace AND c.relkind = 'r'
		  AND has_column_privilege('gray_app', c.oid, a.attnum, $1)`, privilege)
	require.NoError(t, err)
	type column struct{ Table, Name string }
	granted, err := pgx.CollectRows(rows, pgx.RowToStructByPos[column])
	require.NoError(t, err)

	got := map[string][]string{}
	for _, c := range granted {
		require.Contains(t, want, c.Table, "%s on a column of an unlisted table", privilege)
		got[c.Table] = append(got[c.Table], c.Name)
	}
	for table, columns := range want {
		assert.ElementsMatch(t, columns, got[table], "gray_app's %s columns of %s", privilege, table)
	}
}

// The policies let a user update their own user row and their projects, but
// the column grants keep who they are, which project is personal and who
// made a project out of gray_app's reach. Otherwise one mass-assignment bug
// would let a user claim a victim's idp_user_id before the victim's first
// sign-in, after which ensure_user would return the attacker's id.
func TestAppRoleCannotRewriteIdentityColumns(t *testing.T) {
	db := testdb.Fresh(t)
	a, b := newAccount(t, db), newAccount(t, db)
	past := time.Now().Add(-24 * time.Hour)
	for _, c := range []struct {
		table, column string
		value         any
		allowed       bool
	}{
		{"users", "id", uuid.New(), false},
		{"users", "created_at", past, false},
		{"users", "updated_at", past, false},
		{"users", "idp_user_id", "victim|" + uuid.NewString(), false},
		{"users", "personal_project_id", b.project, false},
		{"users", "display_name", "Renamed", true},
		{"users", "username", "renamed", true},
		{"users", "timezone", "Europe/Paris", true},
		{"users", "new_task_repeat_mode", "after_today", true},
		{"users", "new_task_overdue_mode", "expire", true},
		{"users", "deleted_at", time.Now(), true},
		{"projects", "id", uuid.New(), false},
		{"projects", "created_at", past, false},
		{"projects", "updated_at", past, false},
		{"projects", "created_by", b.user, false},
		{"projects", "name", "Renamed", true},
		{"projects", "deleted_at", time.Now(), true},
	} {
		t.Run(c.table+"."+c.column, func(t *testing.T) {
			sql := fmt.Sprintf(`UPDATE %s SET %s = $2 WHERE id = $1`,
				pgx.Identifier{"gray", c.table}.Sanitize(), pgx.Identifier{c.column}.Sanitize())
			n, err := execAs(t, db, a.user, sql, a.rows[c.table], c.value)
			if !c.allowed {
				requirePermissionDenied(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, int64(1), n, "rows affected")
		})
	}
}

// gray_app cannot set a child's project_id, yet moving a task still carries
// its comments and events along: ON UPDATE CASCADE runs with the child
// table owner's rights, not gray_app's.
func TestMovingTaskCarriesItsChildren(t *testing.T) {
	db := testdb.Fresh(t)
	ctx := context.Background()
	user := db.NewUser(t, "UTC")
	personal := db.PersonalProject(t, user)

	var work, task, comment, event uuid.UUID
	require.NoError(t, db.AsUser(t, user, func(tx pgx.Tx) error {
		s := idScanner{tx: tx}
		work = s.id(`SELECT gray.create_project('Work')`)
		task = s.id(`
			INSERT INTO gray.tasks (project_id, title, overdue_mode, created_by)
			VALUES ($1, 'unlabelled', 'stay', $2) RETURNING id`, personal, user)
		comment = s.id(`
			INSERT INTO gray.comments (task_id, project_id, author_id, body)
			VALUES ($1, $2, $3, 'a comment') RETURNING id`, task, personal, user)
		event = s.id(`
			INSERT INTO gray.task_events (task_id, project_id, kind, actor_id)
			VALUES ($1, $2, 'completed', $3) RETURNING id`, task, personal, user)
		return s.err
	}))

	var moved int64
	require.NoError(t, db.AsUser(t, user, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE gray.tasks SET project_id = $1 WHERE id = $2`, work, task)
		moved = tag.RowsAffected()
		return err
	}))
	assert.Equal(t, int64(1), moved, "tasks moved")

	var commentProject, eventProject uuid.UUID
	require.NoError(t, db.Owner.QueryRow(ctx, `
		SELECT (SELECT project_id FROM gray.comments WHERE id = $1),
		       (SELECT project_id FROM gray.task_events WHERE id = $2)`,
		comment, event).Scan(&commentProject, &eventProject))
	assert.Equal(t, work, commentProject, "comment's project_id")
	assert.Equal(t, work, eventProject, "event's project_id")
}

// Every privilege any role holds on any table in gray, at table or column
// level. gray_app holds exactly its grants (which columns it may update is
// TestAppRoleUpdatableColumns'); gray_views reads the tables its views read;
// gray_filter and PUBLIC hold nothing.
func TestTablePrivileges(t *testing.T) {
	db := testdb.Fresh(t)
	roles := []string{"gray_app", "gray_views", "gray_filter", "public"}
	privileges := []string{"SELECT", "INSERT", "UPDATE", "DELETE", "TRUNCATE", "REFERENCES", "TRIGGER"}
	holds := map[string]map[string][]string{
		"gray_app": {
			"images":          {"SELECT", "INSERT", "UPDATE"},
			"account_access":  {"SELECT", "INSERT", "UPDATE"},
			"users":           {"SELECT", "UPDATE"},
			"projects":        {"SELECT", "UPDATE"},
			"project_members": {"SELECT"},
			"tasks":           {"SELECT", "INSERT", "UPDATE"},
			"task_events":     {"SELECT", "INSERT"},
			"labels":          {"SELECT", "INSERT", "UPDATE"},
			"task_labels":     {"SELECT", "INSERT", "UPDATE"},
			"comments":        {"SELECT", "INSERT", "UPDATE"},
			"filters":         {"SELECT", "INSERT", "UPDATE"},
		},
		"gray_views": {
			"users":       {"SELECT"},
			"projects":    {"SELECT"},
			"tasks":       {"SELECT"},
			"labels":      {"SELECT"},
			"task_labels": {"SELECT"},
		},
	}

	// has_any_column_privilege is also true when the whole table is granted,
	// but it only knows the privileges that can be granted per column.
	rows, err := db.Owner.Query(context.Background(), `
		SELECT c.relname || ' ' || r.role || ' ' || p.privilege
		FROM pg_class c
		CROSS JOIN unnest($1::text[]) AS r(role)
		CROSS JOIN unnest($2::text[]) AS p(privilege)
		WHERE c.relnamespace = 'gray'::regnamespace AND c.relkind = 'r'
		  AND CASE WHEN p.privilege IN ('SELECT', 'INSERT', 'UPDATE', 'REFERENCES')
		           THEN has_any_column_privilege(r.role, c.oid, p.privilege)
		           ELSE has_table_privilege(r.role, c.oid, p.privilege)
		      END`, roles, privileges)
	require.NoError(t, err)
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	require.NoError(t, err)

	var want []string
	for role, tables := range holds {
		for table, held := range tables {
			for _, privilege := range held {
				want = append(want, table+" "+role+" "+privilege)
			}
		}
	}
	assert.ElementsMatch(t, want, got)
}

// Who may read each view, and that nobody may write through either.
// gray_views owns both, so it holds every privilege on them by ownership; it
// still cannot write through them, because neither view is updatable and
// neither has a trigger, which pg_relation_is_updatable checks for any role.
func TestViewPrivileges(t *testing.T) {
	db := testdb.Fresh(t)
	ctx := context.Background()
	roles := []string{"gray_app", "gray_views", "gray_filter", "public"}
	privileges := []string{"SELECT", "INSERT", "UPDATE", "DELETE", "TRUNCATE",
		"REFERENCES", "TRIGGER", "MAINTAIN"}
	views := []string{"api.tasks", "gray.tasks_computed"}

	want := []string{
		"api.tasks gray_app SELECT",
		"api.tasks gray_filter SELECT",
		"gray.tasks_computed gray_app SELECT",
	}
	for _, view := range views {
		for _, privilege := range privileges {
			want = append(want, view+" gray_views "+privilege)
		}
	}

	rows, err := db.Owner.Query(ctx, `
		SELECT v.name || ' ' || r.role || ' ' || p.privilege
		FROM unnest($1::text[]) AS v(name)
		CROSS JOIN unnest($2::text[]) AS r(role)
		CROSS JOIN unnest($3::text[]) AS p(privilege)
		WHERE CASE WHEN p.privilege IN ('SELECT', 'INSERT', 'UPDATE', 'REFERENCES')
		           THEN has_any_column_privilege(r.role, v.name::regclass, p.privilege)
		           ELSE has_table_privilege(r.role, v.name::regclass, p.privilege)
		      END`, views, roles, privileges)
	require.NoError(t, err)
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	require.NoError(t, err)
	assert.ElementsMatch(t, want, got)

	for _, view := range views {
		var events int
		require.NoError(t, db.Owner.QueryRow(ctx,
			`SELECT pg_relation_is_updatable($1::regclass, true)`, view).Scan(&events))
		assert.Zero(t, events, "%s can be written through", view)
	}
}

// USAGE and CREATE on the two schemas. gray_filter has nothing in gray,
// and gray_views keeps no CREATE once it owns the views.
func TestSchemaPrivileges(t *testing.T) {
	db := testdb.Fresh(t)
	rows, err := db.Owner.Query(context.Background(), `
		SELECT s.name || ' ' || r.role || ' ' || p.privilege
		FROM unnest('{gray,api}'::text[]) AS s(name)
		CROSS JOIN unnest('{gray_app,gray_views,gray_filter,public}'::text[]) AS r(role)
		CROSS JOIN unnest('{USAGE,CREATE}'::text[]) AS p(privilege)
		WHERE has_schema_privilege(r.role, s.name, p.privilege)`)
	require.NoError(t, err)
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{
		"gray gray_app USAGE",
		"api gray_app USAGE",
		"gray gray_views USAGE",
		"api gray_filter USAGE",
	}, got)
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

// gray_app may call every function but the trigger functions; gray_filter
// only the two that the views and the policies of the tables it reads call; gray_views and PUBLIC none.
// A function in a view or a policy runs as the caller, not as the
// view's owner, so gray_views never calls them. Nobody needs EXECUTE on a
// trigger function: Postgres does not check it when the trigger fires.
func TestFunctionGrants(t *testing.T) {
	db := testdb.Fresh(t)
	roles := []string{"gray_app", "gray_views", "gray_filter", "public"}
	want := map[string][]bool{
		"gray.current_user_id()":             {true, false, true, false},
		"gray.member_project_ids()":          {true, false, true, false},
		"gray.ensure_user(text, text, text)": {true, false, false, false},
		"gray.current_account()":             {true, false, false, false},
		"gray.current_account_is_owner()":    {true, false, false, false},
		"gray.create_project(text)":          {true, false, false, false},
		"gray.check_iana_timezone()":         {false, false, false, false},
		"gray.check_task_label_in_project()": {false, false, false, false},
		"gray.check_task_label_count()":      {false, false, false, false},
		"gray.guard_image()":                 {false, false, false, false},
		"gray.set_updated_at()":              {false, false, false, false},
		"gray.set_repeat_changed_at()":       {false, false, false, false},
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
