package db_test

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

	"github.com/eswan18/gray/api/internal/db"
	"github.com/eswan18/gray/api/internal/testdb"
)

func TestAsViolationClassifiesBySQLState(t *testing.T) {
	const rlsMessage = `new row violates row-level security policy for table "tasks"`
	for _, c := range []struct {
		code, routine, message string
		want                   db.ViolationKind
	}{
		{"23505", "", "duplicate key value violates unique constraint", db.Unique},
		{"23503", "", "insert or update violates foreign key constraint", db.ForeignKey},
		{"23514", "", "new row violates check constraint", db.Check},

		// 42501 by the routine that raised it, where Postgres names one.
		{"42501", "ExecWithCheckOptions", rlsMessage, db.RLSRefusal},
		{"42501", "ExecWithCheckOptions", "la nouvelle ligne viole la politique", db.RLSRefusal},
		{"42501", "aclcheck_error", "permission denied for table tasks", db.PermissionDenied},
		{"42501", "aclcheck_error", rlsMessage, db.PermissionDenied},
		{"42501", "exec_stmt_raise", rlsMessage, db.PermissionDenied},
		{"42501", "exec_stmt_raise", "create_project needs a current user", db.PermissionDenied},
		// Without one, by the message prefix.
		{"42501", "", rlsMessage, db.RLSRefusal},
		{"42501", "", `new row violates row-level security policy "p" for table "tasks"`, db.RLSRefusal},
		{"42501", "", `new row violates row-level security policy (USING expression) for table "tasks"`, db.RLSRefusal},
		{"42501", "", "permission denied for table tasks", db.PermissionDenied},
		{"42501", "", "permission denied for column id of relation tasks", db.PermissionDenied},
		{"42501", "", "only the owner may do that", db.PermissionDenied},
		{"42501", "", "", db.PermissionDenied},

		{"22023", "", `time zone "Mars/Olympus" is not an IANA time zone name`, db.InvalidParameter},
		{"57014", "", "canceling statement due to statement timeout", db.Timeout},
		{"57014", "", "canceling statement due to user request", db.Timeout},
		{"55P03", "", "canceling statement due to lock timeout", db.Timeout},
		{"40001", "", "could not serialize access due to concurrent update", db.SerializationFailure},
		{"40P01", "", "deadlock detected", db.Deadlock},
		{"22012", "", "division by zero", db.Other},
		{"P0001", "", "raised", db.Other},
		{"XX000", "", "internal error", db.Other},
	} {
		t.Run(c.code+" "+c.routine+" "+c.message, func(t *testing.T) {
			pgErr := &pgconn.PgError{
				Code: c.code, Message: c.message, Routine: c.routine,
				ConstraintName: "some_constraint", TableName: "some_table",
			}
			for _, err := range []error{pgErr, fmt.Errorf("wrapped: %w", pgErr)} {
				v, ok := db.AsViolation(err)
				require.True(t, ok)
				assert.Equal(t, c.want, v.Kind, "got %s", v.Kind)
				assert.Equal(t, "some_constraint", v.Constraint)
				assert.Equal(t, "some_table", v.Table)
				assert.Equal(t, c.message, v.Message)
			}
		})
	}
}

func TestAsViolationIgnoresOtherErrors(t *testing.T) {
	for _, err := range []error{nil, errors.New("plain"), context.DeadlineExceeded, pgx.ErrNoRows} {
		v, ok := db.AsViolation(err)
		assert.False(t, ok, "%v", err)
		assert.Equal(t, db.Violation{}, v)
	}
}

func TestViolationKindString(t *testing.T) {
	assert.Equal(t, "RLSRefusal", db.RLSRefusal.String())
	assert.Equal(t, "PermissionDenied", db.PermissionDenied.String())
	assert.Equal(t, "ViolationKind(0)", db.ViolationKind(0).String())
}

// fixture is two users, each with a task and a label in their own personal
// project.
type fixture struct {
	pool                            *db.Pool
	alice, bob                      uuid.UUID
	aliceProject, bobProject        uuid.UUID
	aliceTask, aliceLabel, bobLabel uuid.UUID
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	ctx := context.Background()
	tdb := testdb.Fresh(t)
	f := fixture{pool: open(t, tdb)}
	f.alice = tdb.NewUser(t, "UTC")
	f.bob = tdb.NewUser(t, "UTC")
	f.aliceProject = tdb.PersonalProject(t, f.alice)
	f.bobProject = tdb.PersonalProject(t, f.bob)
	require.NoError(t, f.pool.WithUser(ctx, f.alice, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `
			INSERT INTO gray.tasks (project_id, title, overdue_mode, created_by)
			VALUES ($1, 'task', 'stay', $2) RETURNING id`, f.aliceProject, f.alice).Scan(&f.aliceTask); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `INSERT INTO gray.labels (project_id, name) VALUES ($1, 'mine') RETURNING id`,
			f.aliceProject).Scan(&f.aliceLabel)
	}))
	require.NoError(t, f.pool.WithUser(ctx, f.bob, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `INSERT INTO gray.labels (project_id, name) VALUES ($1, 'theirs') RETURNING id`,
			f.bobProject).Scan(&f.bobLabel)
	}))
	return f
}

// asAlice runs sql as Alice and returns the classified failure.
func (f fixture) asAlice(t *testing.T, sql string, args ...any) db.Violation {
	t.Helper()
	v, _ := f.run(t, f.alice, sql, args...)
	return v
}

// run runs sql as user, or as nobody for uuid.Nil, and returns the
// classified failure and the routine Postgres says raised it.
func (f fixture) run(t *testing.T, user uuid.UUID, sql string, args ...any) (db.Violation, string) {
	t.Helper()
	ctx := context.Background()
	fn := func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, sql, args...)
		return err
	}
	var err error
	if user == uuid.Nil {
		err = f.pool.WithNobody(ctx, fn)
	} else {
		err = f.pool.WithUser(ctx, user, fn)
	}
	require.Error(t, err)
	v, ok := db.AsViolation(err)
	require.True(t, ok, "not a Postgres error: %v", err)
	var pgErr *pgconn.PgError
	require.True(t, errors.As(err, &pgErr))
	return v, pgErr.Routine
}

// Each kind, produced by the real schema as gray_app.
func TestAsViolationOnTheRealSchema(t *testing.T) {
	f := newFixture(t)

	t.Run("Unique", func(t *testing.T) {
		v := f.asAlice(t, `INSERT INTO gray.labels (project_id, name) VALUES ($1, 'mine')`, f.aliceProject)
		assert.Equal(t, db.Unique, v.Kind)
		assert.Equal(t, "labels_project_id_folded_name_live_key", v.Constraint)
		assert.Equal(t, "labels", v.Table)
	})

	t.Run("ForeignKey", func(t *testing.T) {
		v := f.asAlice(t, `
			INSERT INTO gray.tasks (project_id, title, overdue_mode, created_by, parent_task_id)
			VALUES ($1, 'orphan', 'stay', $2, $3)`, f.aliceProject, f.alice, uuid.New())
		assert.Equal(t, db.ForeignKey, v.Kind)
		assert.Equal(t, "tasks_parent_task_id_fkey", v.Constraint)
		assert.Equal(t, "tasks", v.Table)
	})

	t.Run("Check", func(t *testing.T) {
		v := f.asAlice(t, `UPDATE gray.tasks SET priority = 9 WHERE id = $1`, f.aliceTask)
		assert.Equal(t, db.Check, v.Kind)
		assert.Equal(t, "tasks_priority_check", v.Constraint)
		assert.Equal(t, "tasks", v.Table)
	})

	// The trigger raises check_violation with a constraint name, as a CHECK
	// would, when a label from another project is attached.
	t.Run("Check raised by the label trigger", func(t *testing.T) {
		v := f.asAlice(t, `
			INSERT INTO gray.task_labels (task_id, label_id, project_id)
			VALUES ($1, $2, $3)`, f.aliceTask, f.bobLabel, f.aliceProject)
		assert.Equal(t, db.Check, v.Kind)
		assert.Equal(t, "task_labels_label_in_project", v.Constraint)
		assert.Equal(t, "task_labels", v.Table)
	})

	// A policy's WITH CHECK refuses a task in Bob's project. The routine
	// names below are what Postgres 18 reports; AsViolation relies on them.
	t.Run("RLSRefusal", func(t *testing.T) {
		v, routine := f.run(t, f.alice, `
			INSERT INTO gray.tasks (project_id, title, overdue_mode, created_by)
			VALUES ($1, 'intruder', 'stay', $2)`, f.bobProject, f.alice)
		assert.Equal(t, db.RLSRefusal, v.Kind)
		assert.Equal(t, "ExecWithCheckOptions", routine)
		assert.Contains(t, v.Message, "new row violates row-level security policy")
	})

	t.Run("RLSRefusal on UPDATE", func(t *testing.T) {
		v, routine := f.run(t, f.alice, `UPDATE gray.tasks SET project_id = $2 WHERE id = $1`,
			f.aliceTask, f.bobProject)
		assert.Equal(t, db.RLSRefusal, v.Kind)
		assert.Equal(t, "ExecWithCheckOptions", routine)
	})

	// gray_app has no DELETE on anything.
	t.Run("PermissionDenied", func(t *testing.T) {
		v, routine := f.run(t, f.alice, `DELETE FROM gray.tasks WHERE id = $1`, f.aliceTask)
		assert.Equal(t, db.PermissionDenied, v.Kind)
		assert.Equal(t, "aclcheck_error", routine)
		assert.Contains(t, v.Message, "permission denied")
	})

	t.Run("PermissionDenied on a column", func(t *testing.T) {
		v, routine := f.run(t, f.alice, `UPDATE gray.tasks SET created_by = $2 WHERE id = $1`, f.aliceTask, f.alice)
		assert.Equal(t, db.PermissionDenied, v.Kind)
		assert.Equal(t, "aclcheck_error", routine)
	})

	// A function's own refusal: create_project raises 42501 with no
	// current user.
	t.Run("PermissionDenied raised by a function", func(t *testing.T) {
		v, routine := f.run(t, uuid.Nil, `SELECT gray.create_project('p')`)
		assert.Equal(t, db.PermissionDenied, v.Kind)
		assert.Equal(t, "exec_stmt_raise", routine)
	})

	// Even when its message reads like a policy's, a function's 42501 is
	// not a policy's refusal.
	t.Run("PermissionDenied raised with a policy's message", func(t *testing.T) {
		v, routine := f.run(t, f.alice, `DO $$ BEGIN
			RAISE EXCEPTION 'new row violates row-level security policy for table "tasks"'
				USING ERRCODE = 'insufficient_privilege';
			END $$`)
		assert.Equal(t, db.PermissionDenied, v.Kind)
		assert.Equal(t, "exec_stmt_raise", routine)
	})

	t.Run("InvalidParameter", func(t *testing.T) {
		v := f.asAlice(t, `UPDATE gray.users SET timezone = 'Mars/Olympus' WHERE id = $1`, f.alice)
		assert.Equal(t, db.InvalidParameter, v.Kind)
	})

	t.Run("Timeout", func(t *testing.T) {
		ctx := context.Background()
		err := f.pool.WithUser(ctx, f.alice, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, `SET LOCAL statement_timeout = '50ms'`); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, `SELECT pg_sleep(5)`)
			return err
		})
		v, ok := db.AsViolation(err)
		require.True(t, ok, "%v", err)
		assert.Equal(t, db.Timeout, v.Kind)
	})

	t.Run("Other", func(t *testing.T) {
		v := f.asAlice(t, `SELECT 1 / 0`)
		assert.Equal(t, db.Other, v.Kind)
	})
}

// LogAttrs logs a Postgres error by its identifiers and the error's text
// with the Postgres error's cut out, never its message or detail; a
// wrapper that copied the message into its own text gets no text at all;
// any other error is logged as it is.
func TestLogAttrsNeverHoldPostgresText(t *testing.T) {
	const message, detail = "duplicate key value violates something-private", "Key (name)=(private-value) exists."
	pgErr := &pgconn.PgError{Severity: "ERROR", Code: "23505", Message: message, Detail: detail,
		ConstraintName: "labels_project_id_folded_name_live_key", TableName: "labels", SchemaName: "gray",
		ColumnName: "name", Routine: "_bt_check_unique"}
	attrs := func(err error) map[string]any {
		got := db.LogAttrs(err)
		require.Zero(t, len(got)%2)
		m := map[string]any{}
		for i := 0; i < len(got); i += 2 {
			m[got[i].(string)] = got[i+1]
		}
		return m
	}

	got := attrs(fmt.Errorf("store: create a label: %w", pgErr))
	assert.Equal(t, map[string]any{"sqlstate": "23505", "constraint": "labels_project_id_folded_name_live_key",
		"table": "labels", "schema": "gray", "column": "name", "routine": "_bt_check_unique",
		"error": "store: create a label: (Postgres error 23505)"}, got)

	copied := fmt.Errorf("wrapped: %w", &copier{text: "it said " + message, err: pgErr})
	got = attrs(copied)
	assert.Equal(t, "23505", got["sqlstate"])
	assert.NotContains(t, fmt.Sprint(got), message)
	assert.NotContains(t, fmt.Sprint(got), "private")

	plain := errors.New("dial tcp 127.0.0.1:1: connect: connection refused")
	assert.Equal(t, map[string]any{"error": plain}, attrs(plain))
}

// copier is a wrapper that copies its cause's message into its own text,
// as golang-migrate's database.Error does, and still unwraps to it.
type copier struct {
	text string
	err  error
}

func (c *copier) Error() string { return c.text }
func (c *copier) Unwrap() error { return c.err }
