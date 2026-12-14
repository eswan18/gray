package ops

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/rules"
	"github.com/eswan18/gray/api/internal/store"
	"github.com/eswan18/gray/api/internal/testdb"
)

// marker is in every synthetic error's message and detail, to show that
// neither is logged or shown: a Postgres message can quote a value from the
// request.
const marker = "zz-request-content-zz"

func pgErr(code, constraint string) error {
	return fmt.Errorf("store: wrapped: %w", &pgconn.PgError{
		Code: code, ConstraintName: constraint, TableName: "t", Routine: "r",
		Message: "message " + marker, Detail: "detail " + marker,
	})
}

func testOps(buf *bytes.Buffer) *Ops {
	return &Ops{log: slog.New(slog.NewJSONHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug}))}
}

func TestErrorTranslation(t *testing.T) {
	cases := []struct {
		name     string
		err      error
		timezone bool // the operation writes users.timezone
		code     string
		fields   map[string][]string
		logged   bool // at error level
	}{
		{"not found", store.ErrNotFound, false, CodeNotFound, nil, false},
		{"wrapped not found", fmt.Errorf("x: %w", store.ErrNotFound), false, CodeNotFound, nil, false},
		{"an ops error passes through", Validation("v", map[string][]string{"f": {"m"}}), false, CodeValidation,
			map[string][]string{"f": {"m"}}, false},
		{"live label name, ignoring case", pgErr("23505", "labels_project_id_folded_name_live_key"), false, CodeValidation,
			map[string][]string{"name": {"a label of this name, ignoring case, already exists in this project"}}, false},
		{"a label's name taken", fmt.Errorf("store: create a label: %w", &store.LabelNameTakenError{Existing: "Urgent"}), false,
			CodeValidation, map[string][]string{"name": {`a label named "Urgent" already exists in this project`}}, false},
		{"live filter name", pgErr("23505", "filters_user_id_name_live_key"), false, CodeValidation,
			map[string][]string{"name": {"already in use"}}, false},
		{"live task label", pgErr("23505", "task_labels_task_id_project_id_label_id_live_key"), false, CodeValidation,
			map[string][]string{"label_ids": {"a label was put on the task twice at once; try again"}}, false},
		{"another unique", pgErr("23505", "users_idp_user_id_key"), false, CodeDatabase, nil, true},
		{"a check name under unique", pgErr("23505", "tasks_priority_check"), false, CodeDatabase, nil, true},
		{"repeat mode check", pgErr("23514", "users_new_task_repeat_mode_check"), false, CodeValidation,
			map[string][]string{"new_task_repeat_mode": {"new_task_repeat_mode must be schedule, after_today or from_completion"}}, false},
		{"label not in project", pgErr("23514", "task_labels_label_in_project"), false, CodeValidation,
			map[string][]string{"label_ids": {"a label must belong to the task's project"}}, false},
		{"priority check", pgErr("23514", "tasks_priority_check"), false, CodeValidation,
			map[string][]string{"priority": {"priority must be 1, 2, 3 or 4"}}, false},
		{"label named like a date", pgErr("23514", "labels_name_not_a_date_shortcut"), false, CodeValidation,
			map[string][]string{"name": {rules.DateShortcutNameMessage}}, false},
		{"unknown check", pgErr("23514", "project_members_role_check"), false, CodeDatabase, nil, true},
		{"a unique name under check", pgErr("23514", "labels_project_id_folded_name_live_key"), false, CodeDatabase, nil, true},
		{"the exact label index migration 0014 dropped", pgErr("23505", "labels_project_id_name_live_key"), false, CodeDatabase, nil, true},
		{"rls refusal", &pgconn.PgError{Code: "42501", Routine: "ExecWithCheckOptions",
			Message: "new row violates row-level security policy " + marker}, false, CodeNotFound, nil, false},
		{"permission denied", &pgconn.PgError{Code: "42501", Routine: "aclcheck_error", Message: "permission denied " + marker},
			false, CodeDatabase, nil, true},
		{"foreign key", pgErr("23503", "comments_task_fkey"), false, CodeNotFound, nil, false},
		{"timezone", pgErr("22023", ""), true, CodeValidation,
			map[string][]string{"timezone": {"not a recognised timezone"}}, false},
		{"22023 elsewhere", pgErr("22023", ""), false, CodeDatabase, nil, true},
		{"statement timeout", pgErr("57014", ""), false, CodeTimeout, nil, false},
		{"lock timeout", pgErr("55P03", ""), false, CodeTimeout, nil, false},
		{"serialization", pgErr("40001", ""), false, CodeDatabase, nil, true},
		{"deadlock", pgErr("40P01", ""), false, CodeDatabase, nil, true},
		{"other", pgErr("22P02", ""), false, CodeDatabase, nil, true},
		{"not from postgres", errors.New("conn closed"), false, CodeDatabase, nil, true},
		// A connection the database did not answer within its connect
		// timeout, as while it wakes from suspension (db.TimedOut), with the
		// request's own context still live.
		{"a connection not made in time", fmt.Errorf("db: begin transaction: failed to connect: %w",
			context.DeadlineExceeded), false, CodeTimeout, nil, false},
		{"a connection refused", errors.New("db: begin transaction: failed to connect: connection refused"),
			false, CodeDatabase, nil, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			o := testOps(&buf)
			var err error
			if tc.timezone {
				err = o.failTimezone(context.Background(), "op name", tc.err)
			} else {
				err = o.fail(context.Background(), "op name", tc.err)
			}
			var e *Error
			require.ErrorAs(t, err, &e)
			assert.Equal(t, tc.code, e.Code)
			assert.Equal(t, tc.fields, e.Fields)

			// Nothing internal reaches the caller.
			shown := e.Message + fmt.Sprint(e.Fields)
			assert.NotContains(t, shown, marker)
			assert.NotContains(t, shown, "_key")
			assert.NotContains(t, shown, "_check")
			assert.NotContains(t, shown, "label_in_project")

			logs := buf.String()
			assert.NotContains(t, logs, marker, "a Postgres message or detail was logged")
			if tc.logged {
				assert.Contains(t, logs, `"level":"ERROR"`)
				assert.Contains(t, logs, `"op":"op name"`)
			} else {
				assert.NotContains(t, logs, `"level":"ERROR"`)
			}
		})
	}
}

// The log line of a Postgres error names what a developer needs: the
// SQLSTATE, the kind, and the constraint and table.
func TestErrorLogNamesTheCause(t *testing.T) {
	var buf bytes.Buffer
	o := testOps(&buf)
	_ = o.fail(context.Background(), "create label", pgErr("23514", "some_unknown_check"))
	logs := buf.String()
	for _, want := range []string{`"sqlstate":"23514"`, `"kind":"Check"`, `"constraint":"some_unknown_check"`, `"table":"t"`, `"routine":"r"`} {
		assert.Contains(t, logs, want)
	}
}

// A request whose context has ended is a DATABASE_ERROR, not logged as an
// error: the client went away, and nothing is wrong with the server.
func TestErrorOfACancelledRequest(t *testing.T) {
	var buf bytes.Buffer
	o := testOps(&buf)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, cause := range []error{context.Canceled, pgErr("57014", ""), errors.New("conn closed")} {
		err := o.fail(ctx, "op", cause)
		var e *Error
		require.ErrorAs(t, err, &e)
		assert.Equal(t, CodeDatabase, e.Code)
	}
	assert.NotContains(t, buf.String(), `"level":"ERROR"`)

	// But the request's own validation and not-found answers are kept.
	var e *Error
	require.ErrorAs(t, o.fail(ctx, "op", store.ErrNotFound), &e)
	assert.Equal(t, CodeNotFound, e.Code)
}

// Every constraint the translation names exists in the migrated schema, as
// a unique index, a CHECK constraint or the name the label trigger raises,
// so a typo cannot silently turn a field error into a 500.
func TestMappedConstraintsExist(t *testing.T) {
	tdb := testdb.Fresh(t)
	ctx := context.Background()
	exists := func(sql, name string) bool {
		var ok bool
		require.NoError(t, tdb.Owner.QueryRow(ctx, sql, name).Scan(&ok))
		return ok
	}
	for name := range uniqueFields {
		assert.True(t, exists(`SELECT EXISTS (SELECT 1 FROM pg_indexes WHERE schemaname = 'gray' AND indexname = $1)`, name), name)
	}
	for name := range checkFields {
		ok := exists(`SELECT EXISTS (
			SELECT 1 FROM pg_constraint c JOIN pg_namespace n ON n.oid = c.connamespace
			WHERE n.nspname = 'gray' AND c.contype = 'c' AND c.conname = $1)`, name) ||
			exists(`SELECT EXISTS (
				SELECT 1 FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace
				WHERE n.nspname = 'gray' AND p.prosrc LIKE '%CONSTRAINT = ''' || $1 || '''%')`, name)
		assert.True(t, ok, name)
	}

	// And every CHECK on a table the server writes is mapped, so a new one
	// is not missed.
	rows, err := tdb.Owner.Query(ctx, `
		SELECT c.conname FROM pg_constraint c
		JOIN pg_class r ON r.oid = c.conrelid JOIN pg_namespace n ON n.oid = r.relnamespace
		WHERE n.nspname = 'gray' AND c.contype = 'c'
		  AND r.relname IN ('users', 'projects', 'tasks', 'labels', 'task_labels', 'comments', 'filters', 'images')`)
	require.NoError(t, err)
	defer rows.Close()
	for rows.Next() {
		var name string
		require.NoError(t, rows.Scan(&name))
		_, ok := checkFields[name]
		assert.True(t, ok, "CHECK %s is not mapped to a field", name)
	}
	require.NoError(t, rows.Err())
	assert.False(t, strings.Contains(fmt.Sprint(checkFields), marker))

	// The database's refusals say what the server's own checks say.
	assert.Equal(t, tooManyLabelsMsg(), checkFields["task_labels_max_per_task"].message)
	errs := fieldErrors{}
	normalizeText(errs, "name", strings.Repeat("x", maxName+1), maxName)
	assert.Equal(t, errs["name"], []string{checkFields["projects_name_length"].message})
	assert.Equal(t, errs["name"], []string{checkFields["labels_name_length"].message})
	errs = fieldErrors{}
	labelName(errs, " 3d ")
	assert.Equal(t, errs["name"], []string{checkFields["labels_name_not_a_date_shortcut"].message})
}

// Each constraint a refusal can name is mapped to a field about that
// constraint: one of the columns it constrains, by its name on the wire,
// so that a broken limit on the title is never reported on the
// description. A constraint on several columns, such as "a repeating task
// needs a due date" on rrule and due_date, is mapped to the column the
// caller must change, as subjectOf says; a new one must be added there.
// The label trigger's names are about task_labels.label_id, label_ids on
// the wire.
func TestEachMappedConstraintNamesItsOwnField(t *testing.T) {
	tdb := testdb.Fresh(t)
	ctx := context.Background()
	wireName := func(column string) string {
		if column == "label_id" {
			return "label_ids"
		}
		return column
	}
	subjectOf := map[string]string{
		"images_data":                          "data",
		"tasks_repeating_needs_due_date":       "due_date",
		"tasks_repeating_needs_repeat_mode":    "repeat_mode",
		"tasks_repeat_mode_repeating_only":     "repeat_mode",
		"tasks_bump_next_repeating_only":       "overdue_mode",
		"tasks_ready_date_one_off_only":        "ready_date",
		"tasks_ready_lead_days_repeating_only": "ready_lead_days",
		"tasks_due_time_needs_due_date":        "due_time",
		// On live labels only, so it names deleted_at too; the name is what
		// the caller must change.
		"labels_name_not_a_date_shortcut": "name",
	}
	triggerFields := map[string]string{
		"task_labels_label_in_project": "label_ids",
		"task_labels_max_per_task":     "label_ids",
	}
	columnsOf := func(sql, name string) []string {
		t.Helper()
		var cols []string
		require.NoError(t, tdb.Owner.QueryRow(ctx, sql, name).Scan(&cols))
		return cols
	}
	for name, f := range checkFields {
		if want, ok := triggerFields[name]; ok {
			assert.Equal(t, want, f.field, name)
			continue
		}
		cols := columnsOf(`
			SELECT coalesce(array_agg(a.attname::text ORDER BY a.attnum), '{}')
			FROM pg_constraint c JOIN pg_namespace n ON n.oid = c.connamespace
			JOIN pg_attribute a ON a.attrelid = c.conrelid AND a.attnum = ANY (c.conkey)
			WHERE n.nspname = 'gray' AND c.contype = 'c' AND c.conname = $1`, name)
		require.NotEmpty(t, cols, "%s is neither a CHECK on gray's tables nor the label trigger's", name)
		if len(cols) > 1 {
			want, ok := subjectOf[name]
			if assert.True(t, ok, "%s constrains %v: say in subjectOf which one the caller must change", name, cols) {
				assert.Contains(t, cols, want, name)
				assert.Equal(t, want, f.field, "%s constrains %v", name, cols)
			}
			continue
		}
		assert.Equal(t, wireName(cols[0]), f.field, "%s constrains %s", name, cols[0])
	}
	for name := range subjectOf {
		assert.Contains(t, checkFields, name, "subjectOf names %s, which checkFields does not map", name)
	}
	// An index's key columns, and the columns its key expressions read, such
	// as the name migration 0014's index folds: each key as
	// pg_get_indexdef shows it, a column's name or an expression naming
	// columns; not those of its predicate.
	for name, f := range uniqueFields {
		cols := columnsOf(`
			SELECT coalesce(array_agg(a.attname::text ORDER BY a.attnum), '{}')
			FROM pg_class i JOIN pg_namespace n ON n.oid = i.relnamespace JOIN pg_index x ON x.indexrelid = i.oid
			JOIN pg_attribute a ON a.attrelid = x.indrelid AND a.attnum > 0 AND NOT a.attisdropped
			WHERE n.nspname = 'gray' AND i.relname = $1
			  AND EXISTS (SELECT 1 FROM generate_series(1, x.indnkeyatts) k
			              WHERE pg_get_indexdef(i.oid, k, false) ~ ('\m' || a.attname || '\M'))`, name)
		require.NotEmpty(t, cols, name)
		var onWire []string
		for _, c := range cols {
			onWire = append(onWire, wireName(c))
		}
		assert.Contains(t, onWire, f.field, "%s is on %v", name, cols)
	}
}
