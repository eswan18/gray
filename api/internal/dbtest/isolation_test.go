package dbtest

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/testdb"
)

// insufficientPrivilege is the SQLSTATE of both a missing grant and a
// row-level security policy violation.
const insufficientPrivilege = "42501"

// grayTables lists every table in schema gray.
var grayTables = []string{"users", "projects", "project_members", "tasks",
	"task_events", "labels", "task_labels", "comments", "filters", "images"}

// edits is an ordinary edit of each table: on a table gray_app may update, it
// sets a column gray_app may update.
var edits = map[string]string{
	"users":           "display_name = 'edited'",
	"projects":        "name = 'edited'",
	"project_members": "role = 'member'",
	"tasks":           "title = 'edited'",
	"task_events":     "kind = 'skipped'",
	"labels":          "name = 'edited'",
	"task_labels":     "deleted_at = NULL",
	"comments":        "body = 'edited'",
	"images":          "deleted_at = now()",
	"filters":         "name = 'edited'",
}

// account is a user with one row in every table, keyed by table name in
// rows: the user, their personal project and membership, a task with a
// label, a comment and a completion event, and a saved filter.
type account struct {
	user, project, task uuid.UUID
	rows                map[string]uuid.UUID
}

// newAccount signs a user up and seeds their rows as that user, so the
// policies' write paths are exercised too.
func newAccount(t *testing.T, db *testdb.DB) account {
	t.Helper()
	user := db.NewUser(t, "UTC")
	a := account{user: user, project: db.PersonalProject(t, user)}
	var membership, label, taskLabel, comment, event, filter uuid.UUID
	err := db.AsUser(t, user, func(tx pgx.Tx) error {
		s := idScanner{tx: tx}
		membership = s.id(`
			SELECT id FROM gray.project_members WHERE project_id = $1 AND user_id = $2`,
			a.project, user)
		a.task = s.id(`
			INSERT INTO gray.tasks (project_id, title, overdue_mode, created_by)
			VALUES ($1, 'a task', 'stay', $2) RETURNING id`, a.project, user)
		label = s.id(`
			INSERT INTO gray.labels (project_id, name) VALUES ($1, 'errands') RETURNING id`,
			a.project)
		taskLabel = s.id(`
			INSERT INTO gray.task_labels (task_id, label_id, project_id)
			VALUES ($1, $2, $3) RETURNING id`, a.task, label, a.project)
		comment = s.id(`
			INSERT INTO gray.comments (task_id, project_id, author_id, body)
			VALUES ($1, $2, $3, 'a comment') RETURNING id`, a.task, a.project, user)
		event = s.id(`
			INSERT INTO gray.task_events (task_id, project_id, kind, actor_id)
			VALUES ($1, $2, 'completed', $3) RETURNING id`, a.task, a.project, user)
		filter = s.id(`
			INSERT INTO gray.filters (user_id, name, where_clause)
			VALUES ($1, 'overdue', 'is_overdue') RETURNING id`, user)
		return s.err
	})
	require.NoError(t, err, "seed account")
	a.rows = map[string]uuid.UUID{
		"users": user, "projects": a.project, "project_members": membership,
		"tasks": a.task, "task_events": event, "labels": label,
		"task_labels": taskLabel, "comments": comment, "filters": filter,
	}
	return a
}

// Some migration tests seed newAccount before the images table exists.
func accountWithImage(t *testing.T, db *testdb.DB) account {
	t.Helper()
	a := newAccount(t, db)
	require.NoError(t, db.AsUser(t, a.user, func(tx pgx.Tx) error {
		s := idScanner{tx: tx}
		a.rows["images"] = s.id(`INSERT INTO gray.images (created_by, media_type, data)
			VALUES ($1, 'image/png', 'x') RETURNING id`, a.user)
		return s.err
	}))
	return a
}

// The app needs UPDATE on the two parent columns to save a draft. Even
// with that grant, the database must disallow changing the parent later.
func TestImageMayBeBoundOnlyOnce(t *testing.T) {
	db := testdb.Fresh(t)
	a, b := accountWithImage(t, db), newAccount(t, db)
	bind := func(task, comment any) error {
		t.Helper()
		return db.AsUser(t, a.user, func(tx pgx.Tx) error {
			tag, err := tx.Exec(context.Background(), `UPDATE gray.images SET task_id=$1, comment_id=$2 WHERE id=$3`,
				task, comment, a.rows["images"])
			if err == nil {
				require.EqualValues(t, 1, tag.RowsAffected())
			}
			return err
		})
	}
	requirePolicyViolation(t, bind(b.task, nil))
	_, err := db.Owner.Exec(context.Background(), `INSERT INTO gray.project_members (project_id,user_id,role)
		VALUES ($1, $2, 'member')`, b.project, a.user)
	require.NoError(t, err)
	// A can see both tasks, but may neither claim B's comment nor
	// associate a comment with a task it does not belong to.
	requireSQLState(t, bind(b.task, b.rows["comments"]), insufficientPrivilege)
	requireSQLState(t, bind(b.task, a.rows["comments"]), insufficientPrivilege)
	require.NoError(t, bind(a.task, nil))
	requireSQLState(t, bind(b.task, nil), insufficientPrivilege)
	requireSQLState(t, bind(a.task, a.rows["comments"]), insufficientPrivilege)
	requireSQLState(t, bind(nil, nil), insufficientPrivilege)
}

// TestUsersAreIsolated checks, for every table, that user A can read and
// soft-delete A's rows but cannot read, update, soft-delete or insert B's.
func TestUsersAreIsolated(t *testing.T) {
	db := testdb.Fresh(t)
	a, b := accountWithImage(t, db), accountWithImage(t, db)

	// The insert A attempts on each table, naming B's project, or B, where
	// the table has one, and A wherever it names who did it, so that only
	// the foreign project or user can be what refuses it. gray_app cannot
	// insert into the first three at all.
	type refusal int
	const (
		byGrant  refusal = iota // a missing grant
		byPolicy                // a row-level security policy
		byLabel                 // the label trigger, which runs before the policy
	)
	type insert struct {
		sql  string
		args []any
		by   refusal
	}
	inserts := map[string]insert{
		"users": {`INSERT INTO gray.users (idp_user_id, timezone, personal_project_id)
			VALUES ('intruder', 'UTC', $1)`, []any{b.project}, byGrant},
		"projects": {`INSERT INTO gray.projects (name, created_by) VALUES ('intruder', $1)`,
			[]any{a.user}, byGrant},
		"project_members": {`INSERT INTO gray.project_members (project_id, user_id, role)
			VALUES ($1, $2, 'owner')`, []any{b.project, a.user}, byGrant},
		"tasks": {`INSERT INTO gray.tasks (project_id, title, overdue_mode, created_by)
			VALUES ($1, 'intruder', 'stay', $2)`, []any{b.project, a.user}, byPolicy},
		"task_events": {`INSERT INTO gray.task_events (task_id, project_id, kind, actor_id)
			VALUES ($1, $2, 'completed', $3)`, []any{b.task, b.project, a.user}, byPolicy},
		"labels": {`INSERT INTO gray.labels (project_id, name) VALUES ($1, 'intruder')`,
			[]any{b.project}, byPolicy},
		// A cannot see B's label, which the label trigger refuses before the
		// policy is reached; TestTaskLabelsInsertPolicyBeneathTrigger covers
		// the policy.
		"task_labels": {`INSERT INTO gray.task_labels (task_id, label_id, project_id)
			VALUES ($1, $2, $3)`, []any{b.task, b.rows["labels"], b.project}, byLabel},
		"comments": {`INSERT INTO gray.comments (task_id, project_id, body, author_id)
			VALUES ($1, $2, 'intruder', $3)`, []any{b.task, b.project, a.user}, byPolicy},
		"images": {`INSERT INTO gray.images(created_by,media_type,data) VALUES ($1,'image/png','x')`, []any{b.user}, byPolicy},
		"filters": {`INSERT INTO gray.filters (user_id, name, where_clause)
			VALUES ($1, 'intruder', 'true')`, []any{b.user}, byPolicy},
	}

	for _, table := range grayTables {
		t.Run(table, func(t *testing.T) {
			name := pgx.Identifier{"gray", table}.Sanitize()
			edit := fmt.Sprintf(`UPDATE %s SET %s WHERE id = $1`, name, edits[table])
			softDelete := fmt.Sprintf(`UPDATE %s SET deleted_at = now() WHERE id = $1`, name)

			t.Run("read", func(t *testing.T) {
				var ids []uuid.UUID
				require.NoError(t, db.AsUser(t, a.user, selectIDs(table, &ids)))
				assert.ElementsMatch(t, []uuid.UUID{a.rows[table]}, ids)
			})

			for _, c := range []struct {
				name, sql string
				row       uuid.UUID
				want      int64
			}{
				{"update", edit, b.rows[table], 0},
				{"soft delete", softDelete, b.rows[table], 0},
				// A policy that hid deleted rows would refuse this.
				{"own soft delete", softDelete, a.rows[table], 1},
			} {
				t.Run(c.name, func(t *testing.T) {
					n, err := execAs(t, db, a.user, c.sql, c.row)
					if len(appUpdatableColumns[table]) == 0 {
						requirePermissionDenied(t, err)
						return
					}
					require.NoError(t, err)
					assert.Equal(t, c.want, n, "rows affected")
				})
			}

			t.Run("insert", func(t *testing.T) {
				ins, ok := inserts[table]
				require.True(t, ok, "no insert for %s", table)
				_, err := execAs(t, db, a.user, ins.sql, ins.args...)
				switch ins.by {
				case byGrant:
					requirePermissionDenied(t, err)
				case byPolicy:
					requirePolicyViolation(t, err)
				case byLabel:
					requirePgError(t, err, checkViolation, labelInProject)
				}
			})
		})
	}
}

func TestNobodySeesNothing(t *testing.T) {
	db := testdb.Fresh(t)
	accountWithImage(t, db)
	for _, table := range grayTables {
		var ids []uuid.UUID
		require.NoError(t, db.AsNobody(t, selectIDs(table, &ids)), table)
		assert.Empty(t, ids, table)
	}
}

// A setting that is not a uuid fails closed, without error.
func TestMalformedSettingIsNobody(t *testing.T) {
	db := testdb.Fresh(t)
	accountWithImage(t, db)
	for _, raw := range []string{"", "not-a-uuid"} {
		for _, table := range grayTables {
			var ids []uuid.UUID
			require.NoError(t, db.AsSetting(t, raw, selectIDs(table, &ids)), "%q %s", raw, table)
			assert.Empty(t, ids, "%q %s", raw, table)
		}
	}
}

// A task cannot be moved into a project its user is not a member of. The
// task has no label, since a task with a live label cannot change project at
// all.
func TestCannotMoveTaskIntoForeignProject(t *testing.T) {
	db := testdb.Fresh(t)
	ctx := context.Background()
	a, b := newAccount(t, db), newAccount(t, db)
	var task uuid.UUID
	require.NoError(t, db.AsUser(t, a.user, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `
			INSERT INTO gray.tasks (project_id, title, overdue_mode, created_by)
			VALUES ($1, 'unlabelled', 'stay', $2) RETURNING id`, a.project, a.user).Scan(&task)
	}))

	_, err := execAs(t, db, a.user,
		`UPDATE gray.tasks SET project_id = $1 WHERE id = $2`, b.project, task)
	requirePolicyViolation(t, err)
}

// The WITH CHECK half of an UPDATE policy on its own. An UPDATE that reads no
// column of its table (no WHERE, no RETURNING) is checked against the UPDATE
// policies only. One that reads a column is also checked against the SELECT
// policies, which refuse a foreign project by themselves, so
// TestCannotMoveTaskIntoForeignProject cannot tell whether WITH CHECK works.
func TestUpdateCheckRefusesForeignProject(t *testing.T) {
	db := testdb.Fresh(t)
	ctx := context.Background()
	user, stranger := db.NewUser(t, "UTC"), db.NewUser(t, "UTC")
	project, foreign := db.PersonalProject(t, user), db.PersonalProject(t, stranger)

	// The user's only task and only label, attached to nothing, so moving
	// them could fail for no other reason.
	require.NoError(t, db.AsUser(t, user, func(tx pgx.Tx) error {
		s := idScanner{tx: tx}
		s.id(`INSERT INTO gray.tasks (project_id, title, overdue_mode, created_by)
			VALUES ($1, 'unlabelled', 'stay', $2) RETURNING id`, project, user)
		s.id(`INSERT INTO gray.labels (project_id, name) VALUES ($1, 'unused') RETURNING id`,
			project)
		return s.err
	}))

	t.Run("tasks", func(t *testing.T) {
		_, err := execAs(t, db, user, `UPDATE gray.tasks SET project_id = $1`, foreign)
		requirePolicyViolation(t, err)
	})

	// gray_app may not update labels.project_id, so the grant refuses first.
	// Granting it in this test's own database reaches the policy beneath,
	// which must hold should a later grant widen.
	t.Run("labels", func(t *testing.T) {
		move := `UPDATE gray.labels SET project_id = $1`
		_, err := execAs(t, db, user, move, foreign)
		requirePermissionDenied(t, err)

		_, err = db.Owner.Exec(ctx, `GRANT UPDATE (project_id) ON gray.labels TO gray_app`)
		require.NoError(t, err)
		_, err = execAs(t, db, user, move, foreign)
		requirePolicyViolation(t, err)
	})
}

// The USING half of an UPDATE policy on its own. An UPDATE that reads no
// column of its table (no WHERE, no RETURNING, a SET that reads no column) is
// filtered by the UPDATE policies only. Every other probe here has WHERE id = ..., which
// adds the SELECT policies, so none can tell whether USING works. A's update
// must change A's row and leave B's alone.
func TestUpdateUsingLimitsUnfilteredUpdates(t *testing.T) {
	db := testdb.Fresh(t)
	ctx := context.Background()
	a, b := accountWithImage(t, db), accountWithImage(t, db)
	for _, c := range []struct {
		table, set string
		changed    string // true of a row the update reached
	}{
		{"users", "display_name = 'x'", "display_name = 'x'"},
		{"projects", "name = 'x'", "name = 'x'"},
		{"task_labels", "deleted_at = now()", "deleted_at IS NOT NULL"},
		{"comments", "body = 'x'", "body = 'x'"},
		{"images", "deleted_at = now()", "deleted_at IS NOT NULL"},
		{"filters", "name = 'x'", "name = 'x'"},
	} {
		t.Run(c.table, func(t *testing.T) {
			name := pgx.Identifier{"gray", c.table}.Sanitize()
			var n int64
			require.NoError(t, db.AsUser(t, a.user, func(tx pgx.Tx) error {
				tag, err := tx.Exec(ctx, fmt.Sprintf(`UPDATE %s SET %s`, name, c.set))
				n = tag.RowsAffected()
				return err
			}))
			assert.Equal(t, int64(1), n, "rows affected")

			var aChanged, bChanged bool
			require.NoError(t, db.Owner.QueryRow(ctx, fmt.Sprintf(`
				SELECT (SELECT %[2]s FROM %[1]s WHERE id = $1),
				       (SELECT %[2]s FROM %[1]s WHERE id = $2)`, name, c.changed),
				a.rows[c.table], b.rows[c.table]).Scan(&aChanged, &bChanged))
			assert.True(t, aChanged, "A's row unchanged")
			assert.False(t, bChanged, "B's row changed")
		})
	}
}

// Every UPDATE policy tests the new row as it tests the old one. Outside
// tasks, gray_app can set no column a policy reads, so no probe as gray_app
// reaches those WITH CHECK clauses; this pins them on every table.
func TestUpdatePoliciesCheckNewRowsLikeOld(t *testing.T) {
	db := testdb.Fresh(t)
	rows, err := db.Owner.Query(context.Background(), `
		SELECT tablename::text, coalesce(qual, ''), coalesce(with_check, '')
		FROM pg_policies
		WHERE schemaname = 'gray' AND cmd = 'UPDATE'
		ORDER BY tablename`)
	require.NoError(t, err)
	type policy struct{ Table, Using, Check string }
	got, err := pgx.CollectRows(rows, pgx.RowToStructByPos[policy])
	require.NoError(t, err)

	tables := make([]string, len(got))
	for i, p := range got {
		tables[i] = p.Table
		assert.NotEmpty(t, p.Using, "%s: UPDATE policy has no USING", p.Table)
		assert.Equal(t, p.Using, p.Check, "%s: WITH CHECK differs from USING", p.Table)
	}
	assert.Equal(t, []string{"account_access", "comments", "filters", "images", "labels", "projects", "task_labels", "tasks", "users"}, tables)
}

func TestSharedProjectIsVisibleToBothMembers(t *testing.T) {
	db := testdb.Fresh(t)
	ctx := context.Background()
	a, b := newAccount(t, db), newAccount(t, db)

	var before []uuid.UUID
	require.NoError(t, db.AsUser(t, b.user, selectIDs("tasks", &before)))
	require.ElementsMatch(t, []uuid.UUID{b.task}, before, "B's tasks before sharing")

	_, err := db.Owner.Exec(ctx, `
		INSERT INTO gray.project_members (project_id, user_id, role)
		VALUES ($1, $2, 'member')`, a.project, b.user)
	require.NoError(t, err)

	var bTasks, bProjects, aTasks []uuid.UUID
	require.NoError(t, db.AsUser(t, b.user, selectIDs("tasks", &bTasks)))
	require.NoError(t, db.AsUser(t, b.user, selectIDs("projects", &bProjects)))
	require.NoError(t, db.AsUser(t, a.user, selectIDs("tasks", &aTasks)))
	assert.ElementsMatch(t, []uuid.UUID{a.task, b.task}, bTasks, "B's tasks")
	assert.ElementsMatch(t, []uuid.UUID{a.project, b.project}, bProjects, "B's projects")
	assert.ElementsMatch(t, []uuid.UUID{a.task}, aTasks, "A's tasks")
}

// Only a live membership grants access: gray.member_project_ids(), which
// every membership policy compares with, lists live memberships only.
func TestDeletedMembershipGrantsNothing(t *testing.T) {
	db := testdb.Fresh(t)
	a, b := newAccount(t, db), newAccount(t, db)
	// Inserted live and then soft-deleted, as every deleted row is.
	_, err := db.Owner.Exec(context.Background(), `
		INSERT INTO gray.project_members (project_id, user_id, role) VALUES ($1, $2, 'member')`, a.project, b.user)
	require.NoError(t, err)
	_, err = db.Owner.Exec(context.Background(), `
		UPDATE gray.project_members SET deleted_at = now() WHERE project_id = $1 AND user_id = $2`, a.project, b.user)
	require.NoError(t, err)

	var tasks []uuid.UUID
	require.NoError(t, db.AsUser(t, b.user, selectIDs("tasks", &tasks)))
	assert.ElementsMatch(t, []uuid.UUID{b.task}, tasks)
}

// selectIDs returns a transaction body that reads every id in table it can
// see into ids.
func selectIDs(table string, ids *[]uuid.UUID) func(pgx.Tx) error {
	return func(tx pgx.Tx) error {
		rows, err := tx.Query(context.Background(),
			"SELECT id FROM "+pgx.Identifier{"gray", table}.Sanitize())
		if err != nil {
			return err
		}
		*ids, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		return err
	}
}

// errRollback makes AsUser roll back a transaction whose body succeeded.
var errRollback = errors.New("roll back")

// execAs runs one statement as user in a transaction that is then rolled
// back, so each attempt leaves the data as it was, and returns the rows it
// affected.
func execAs(t *testing.T, db *testdb.DB, user uuid.UUID, sql string, args ...any) (int64, error) {
	t.Helper()
	var n int64
	err := db.AsUser(t, user, func(tx pgx.Tx) error {
		tag, err := tx.Exec(context.Background(), sql, args...)
		if err != nil {
			return err
		}
		n = tag.RowsAffected()
		return errRollback
	})
	if errors.Is(err, errRollback) {
		return n, nil
	}
	return n, err
}

// idScanner runs queries that return one id, stopping at the first error.
type idScanner struct {
	tx  pgx.Tx
	err error
}

func (s *idScanner) id(sql string, args ...any) uuid.UUID {
	var id uuid.UUID
	if s.err == nil {
		s.err = s.tx.QueryRow(context.Background(), sql, args...).Scan(&id)
	}
	return id
}

// requirePolicyViolation asserts that a row-level security policy refused
// the statement.
func requirePolicyViolation(t *testing.T, err error) {
	t.Helper()
	requireInsufficientPrivilege(t, err, "row-level security policy")
}

// requirePermissionDenied asserts that the statement was refused for lack of
// a grant.
func requirePermissionDenied(t *testing.T, err error) {
	t.Helper()
	requireInsufficientPrivilege(t, err, "permission denied")
}

func requireInsufficientPrivilege(t *testing.T, err error, reason string) {
	t.Helper()
	var pgErr *pgconn.PgError
	require.ErrorAs(t, err, &pgErr)
	assert.Equal(t, insufficientPrivilege, pgErr.Code, pgErr.Message)
	assert.Contains(t, pgErr.Message, reason)
}
