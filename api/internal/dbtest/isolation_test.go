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
	"task_events", "labels", "task_labels", "comments"}

// appCanUpdate lists the tables gray_app holds UPDATE on.
var appCanUpdate = map[string]bool{
	"users": true, "projects": true, "tasks": true,
	"labels": true, "task_labels": true, "comments": true,
}

// account is a user with one row in every table, keyed by table name in
// rows: the user, their personal project and membership, and a task with a
// label, a comment and a completion event.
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
	var membership, label, taskLabel, comment, event uuid.UUID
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
		return s.err
	})
	require.NoError(t, err, "seed account")
	a.rows = map[string]uuid.UUID{
		"users": user, "projects": a.project, "project_members": membership,
		"tasks": a.task, "task_events": event, "labels": label,
		"task_labels": taskLabel, "comments": comment,
	}
	return a
}

// TestUsersAreIsolated checks, for every table, that user A can read and
// soft-delete A's rows but cannot read, update, soft-delete or insert B's.
func TestUsersAreIsolated(t *testing.T) {
	db := testdb.Fresh(t)
	a, b := newAccount(t, db), newAccount(t, db)

	// The insert A attempts on each table, naming B's project where the
	// table has one. gray_app cannot insert into the first three at all.
	type insert struct {
		sql      string
		args     []any
		byPolicy bool // refused by a policy rather than a missing grant
	}
	inserts := map[string]insert{
		"users": {`INSERT INTO gray.users (idp_user_id, timezone, personal_project_id)
			VALUES ('intruder', 'UTC', $1)`, []any{b.project}, false},
		"projects": {`INSERT INTO gray.projects (name, created_by) VALUES ('intruder', $1)`,
			[]any{a.user}, false},
		"project_members": {`INSERT INTO gray.project_members (project_id, user_id, role)
			VALUES ($1, $2, 'owner')`, []any{b.project, a.user}, false},
		"tasks": {`INSERT INTO gray.tasks (project_id, title, overdue_mode)
			VALUES ($1, 'intruder', 'stay')`, []any{b.project}, true},
		"task_events": {`INSERT INTO gray.task_events (task_id, project_id, kind)
			VALUES ($1, $2, 'completed')`, []any{b.task, b.project}, true},
		"labels": {`INSERT INTO gray.labels (project_id, name) VALUES ($1, 'intruder')`,
			[]any{b.project}, true},
		"task_labels": {`INSERT INTO gray.task_labels (task_id, label_id, project_id)
			VALUES ($1, $2, $3)`, []any{b.task, b.rows["labels"], b.project}, true},
		"comments": {`INSERT INTO gray.comments (task_id, project_id, body)
			VALUES ($1, $2, 'intruder')`, []any{b.task, b.project}, true},
	}

	for _, table := range grayTables {
		t.Run(table, func(t *testing.T) {
			name := pgx.Identifier{"gray", table}.Sanitize()
			touch := fmt.Sprintf(`UPDATE %s SET updated_at = now() WHERE id = $1`, name)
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
				{"update", touch, b.rows[table], 0},
				{"soft delete", softDelete, b.rows[table], 0},
				// A policy that hid deleted rows would refuse this (spec 5.3).
				{"own soft delete", softDelete, a.rows[table], 1},
			} {
				t.Run(c.name, func(t *testing.T) {
					n, err := execAs(t, db, a.user, c.sql, c.row)
					if !appCanUpdate[table] {
						requirePermissionDenied(t, err)
						return
					}
					require.NoError(t, err)
					assert.Equal(t, c.want, n, "rows affected")
				})
			}

			t.Run("insert", func(t *testing.T) {
				ins := inserts[table]
				_, err := execAs(t, db, a.user, ins.sql, ins.args...)
				if ins.byPolicy {
					requirePolicyViolation(t, err)
				} else {
					requirePermissionDenied(t, err)
				}
			})
		})
	}
}

func TestNobodySeesNothing(t *testing.T) {
	db := testdb.Fresh(t)
	newAccount(t, db)
	for _, table := range grayTables {
		var ids []uuid.UUID
		require.NoError(t, db.AsNobody(t, selectIDs(table, &ids)), table)
		assert.Empty(t, ids, table)
	}
}

// Review Focus 2: a setting that is not a uuid fails closed, without error.
func TestMalformedSettingIsNobody(t *testing.T) {
	db := testdb.Fresh(t)
	newAccount(t, db)
	for _, raw := range []string{"", "not-a-uuid"} {
		for _, table := range grayTables {
			var ids []uuid.UUID
			require.NoError(t, db.AsSetting(t, raw, selectIDs(table, &ids)), "%q %s", raw, table)
			assert.Empty(t, ids, "%q %s", raw, table)
		}
	}
}

// Review Focus 3: a task cannot be moved into a project its user is not a
// member of. The task has no label, since a labelled task cannot change
// project at all (spec 12).
func TestCannotMoveTaskIntoForeignProject(t *testing.T) {
	db := testdb.Fresh(t)
	ctx := context.Background()
	a, b := newAccount(t, db), newAccount(t, db)
	var task uuid.UUID
	require.NoError(t, db.AsUser(t, a.user, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `
			INSERT INTO gray.tasks (project_id, title, overdue_mode)
			VALUES ($1, 'unlabelled', 'stay') RETURNING id`, a.project).Scan(&task)
	}))

	_, err := execAs(t, db, a.user,
		`UPDATE gray.tasks SET project_id = $1 WHERE id = $2`, b.project, task)
	requirePolicyViolation(t, err)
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

// Only a live membership grants access (gray.is_project_member).
func TestDeletedMembershipGrantsNothing(t *testing.T) {
	db := testdb.Fresh(t)
	a, b := newAccount(t, db), newAccount(t, db)
	_, err := db.Owner.Exec(context.Background(), `
		INSERT INTO gray.project_members (project_id, user_id, role, deleted_at)
		VALUES ($1, $2, 'member', now())`, a.project, b.user)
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
