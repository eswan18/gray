package ops_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/db"
	"github.com/eswan18/gray/api/internal/ops"
	"github.com/eswan18/gray/api/internal/store"
	"github.com/eswan18/gray/api/internal/testdb"
	"github.com/eswan18/gray/api/wire"
)

// env is one test database with two users, A and B, and an Ops on a pool
// opened by db.Open, so every statement runs in QueryExecModeExec as in
// production.
type env struct {
	t    *testing.T
	ctx  context.Context
	tdb  *testdb.DB
	ops  *ops.Ops
	a, b uuid.UUID
}

func newEnv(t *testing.T) *env {
	t.Helper()
	tdb := testdb.Fresh(t)
	ctx := context.Background()
	pool, err := db.Open(ctx, tdb.AppURL)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	o := ops.New(pool)
	// No test built on env is about the filter's timeout (review M8).
	ops.GenerousFilterTime(o)
	return &env{
		t:   t,
		ctx: ctx,
		tdb: tdb,
		ops: o,
		a:   tdb.NewUser(t, "UTC"),
		b:   tdb.NewUser(t, "UTC"),
	}
}

// requireCode asserts that err is an *ops.Error with code, and returns it.
func requireCode(t *testing.T, err error, code string) *ops.Error {
	t.Helper()
	require.Error(t, err)
	var e *ops.Error
	require.ErrorAs(t, err, &e)
	require.Equal(t, code, e.Code, "error: %v, fields: %v", e, e.Fields)
	return e
}

func requireNotFound(t *testing.T, err error) {
	t.Helper()
	e := requireCode(t, err, ops.CodeNotFound)
	assert.Empty(t, e.Fields)
}

// requireField asserts that err is a VALIDATION_ERROR naming field, and
// that, when contains is given, one of the field's messages contains it.
func requireField(t *testing.T, err error, field string, contains ...string) *ops.Error {
	t.Helper()
	e := requireCode(t, err, ops.CodeValidation)
	require.Contains(t, e.Fields, field, "fields: %v", e.Fields)
	for _, c := range contains {
		found := false
		for _, m := range e.Fields[field] {
			if strings.Contains(m, c) {
				found = true
			}
		}
		assert.True(t, found, "no message for %s contains %q: %v", field, c, e.Fields[field])
	}
	return e
}

// asUser runs fn as gray_app with user as the current user, as the server
// would; it fails the test on error.
func (e *env) asUser(user uuid.UUID, fn func(tx pgx.Tx) error) {
	e.t.Helper()
	require.NoError(e.t, e.tdb.AsUser(e.t, user, fn))
}

// getLabel reads a live label as user, through gray_app and row-level
// security, as the label routes find one; NOT_FOUND when user cannot see it.
func (e *env) getLabel(user, id uuid.UUID) (wire.Label, error) {
	var l wire.Label
	err := e.tdb.AsUser(e.t, user, func(tx pgx.Tx) error {
		var err error
		l, err = store.GetLabel(e.ctx, tx, id)
		return err
	})
	return l, asNotFound(err)
}

// getComment reads a live comment of a live task as user, through gray_app
// and row-level security, as ListComments finds one; NOT_FOUND when user
// cannot see it.
func (e *env) getComment(user, id uuid.UUID) (wire.Comment, error) {
	var c wire.Comment
	err := e.tdb.AsUser(e.t, user, func(tx pgx.Tx) error {
		err := tx.QueryRow(e.ctx, `
			SELECT c.id, c.task_id, c.author_id, c.body, c.created_at, c.updated_at
			FROM gray.comments c
			WHERE c.id = $1 AND c.deleted_at IS NULL
			  AND EXISTS (SELECT 1 FROM gray.tasks_computed t WHERE t.id = c.task_id)`, id).
			Scan(&c.ID, &c.TaskID, &c.AuthorID, &c.Body, &c.CreatedAt, &c.UpdatedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return ops.NotFound()
		}
		c.CreatedAt, c.UpdatedAt = c.CreatedAt.UTC(), c.UpdatedAt.UTC()
		return err
	})
	return c, err
}

// asNotFound is err, with the store's not-found as the operations answer
// it.
func asNotFound(err error) error {
	if errors.Is(err, store.ErrNotFound) {
		return ops.NotFound()
	}
	return err
}

// seedTask inserts a one-off task in projectID as user, through gray_app and
// row-level security, and returns its id.
func (e *env) seedTask(user, projectID uuid.UUID, title string) uuid.UUID {
	e.t.Helper()
	var id uuid.UUID
	e.asUser(user, func(tx pgx.Tx) error {
		return tx.QueryRow(e.ctx, `
			INSERT INTO gray.tasks (project_id, title, overdue_mode, created_by)
			VALUES ($1, $2, 'stay', gray.current_user_id())
			RETURNING id`, projectID, title).Scan(&id)
	})
	return id
}

// attachLabel puts labelID on taskID as user, through gray_app.
func (e *env) attachLabel(user, taskID, labelID, projectID uuid.UUID) {
	e.t.Helper()
	e.asUser(user, func(tx pgx.Tx) error {
		_, err := tx.Exec(e.ctx, `
			INSERT INTO gray.task_labels (task_id, label_id, project_id) VALUES ($1, $2, $3)`,
			taskID, labelID, projectID)
		return err
	})
}

// deleteTask soft-deletes taskID as user, through gray_app.
func (e *env) deleteTask(user, taskID uuid.UUID) {
	e.t.Helper()
	e.asUser(user, func(tx pgx.Tx) error {
		tag, err := tx.Exec(e.ctx, `UPDATE gray.tasks SET deleted_at = now() WHERE id = $1`, taskID)
		if err == nil && tag.RowsAffected() != 1 {
			e.t.Fatalf("deleteTask: %d rows", tag.RowsAffected())
		}
		return err
	})
}

// addMember makes user a member of projectID. gray_app cannot write
// project_members, so this seeds as the owner.
func (e *env) addMember(projectID, user uuid.UUID) {
	e.t.Helper()
	_, err := e.tdb.Owner.Exec(e.ctx, `
		INSERT INTO gray.project_members (project_id, user_id, role) VALUES ($1, $2, 'member')`,
		projectID, user)
	require.NoError(e.t, err)
}

// taskLabels reads the task's labels and label_ids from gray.tasks_computed
// as user.
func (e *env) taskLabels(user, taskID uuid.UUID) ([]string, []uuid.UUID) {
	e.t.Helper()
	var names []string
	var ids []uuid.UUID
	e.asUser(user, func(tx pgx.Tx) error {
		return tx.QueryRow(e.ctx, `SELECT labels, label_ids FROM gray.tasks_computed WHERE id = $1`, taskID).
			Scan(&names, &ids)
	})
	return names, ids
}

// ownerCount runs a count query as the owner, which sees every row.
func (e *env) ownerCount(sql string, args ...any) int {
	e.t.Helper()
	var n int
	require.NoError(e.t, e.tdb.Owner.QueryRow(e.ctx, sql, args...).Scan(&n))
	return n
}

// personal is user's personal project.
func (e *env) personal(user uuid.UUID) uuid.UUID {
	e.t.Helper()
	return e.tdb.PersonalProject(e.t, user)
}
