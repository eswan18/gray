package ops_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/filter"
	"github.com/eswan18/gray/api/internal/filter/filtertest"
	"github.com/eswan18/gray/api/internal/ops"
	"github.com/eswan18/gray/api/wire"
)

// hostileFilters are filters that must never run: every filter of the
// tables of refusals that internal/filter's tests use, filtertest.Rejected
// and filtertest.LongNames, shared rather than copied so that they cannot
// drift apart, except the empty filter, which a task list takes as the
// default; and the end-to-end additions below.
func hostileFilters() []string {
	var filters []string
	for _, r := range slices.Concat(filtertest.Rejected, filtertest.LongNames) {
		if r.Input != "" {
			filters = append(filters, r.Input)
		}
	}
	return append(filters, endToEndFilters...)
}

// endToEndFilters are the end-to-end additions: calls a filter role could
// make that change the session, take locks, signal or write, and filters
// whose cost is not bounded by the size of a row.
var endToEndFilters = []string{
	`set_config('role', 'gray_app', true) = 'x'`,
	`pg_advisory_lock(1) IS NULL`,
	`pg_notify('c','p') IS NULL`,
	`lo_creat(0) > 0`,
	`pg_sleep(5) IS NULL`,
	`id IN (SELECT id FROM gray.tasks)`,
	`to_char(due_date, description) = ''`,
	`to_char(created_at, title) = ''`,
	`btrim(description, left(description, 10000)) = ''`,
	`description::text[] && description::text[]`,
	`ARRAY[description]::text = ''`,
	`title LIKE description`,
	`title LIKE '` + strings.Repeat("a", 257) + `'`,
	`title ~ '` + strings.Repeat("a", 257) + `'`,
	`strpos(title, '` + strings.Repeat("a", 257) + `') > 0`,
}

// ordinaryFilters are filters a user might write, each accepted by
// filter.Parse and each matching some of the tasks seedAlike makes, so that
// running one as A while B's matching tasks exist shows whether any of B's
// come back. Together they use every allowed function, every allowed
// operator family, CASE, COALESCE, NULLIF, GREATEST, LEAST, IN, BETWEEN, IS
// [NOT] DISTINCT FROM, ANY and ALL, array literals and subscripts, every
// allowed cast and the date keywords. TestAcceptedFiltersSeeOnlyTheCallersTasks
// runs the rest of filtertest.Accepted, most of which match nothing here.
var ordinaryFilters = []string{
	// The default, everything, and the design's examples.
	`true`,
	filter.DefaultTaskFilter,
	`due_date < CURRENT_DATE + 7`,
	`'urgent' = ANY(labels)`,
	`title ILIKE '%task%' AND NOT is_overdue`,
	`CASE WHEN priority = 1 THEN true ELSE false END`,
	`due_date BETWEEN CURRENT_DATE AND CURRENT_DATE + 7`,
	`labels @> ARRAY['urgent']`,
	`coalesce(description, '') ILIKE '%tax%'`,
	`date_trunc('week', created_at) = date_trunc('week', now())`,
	`priority IN (1, 2)`,
	`labels[1] = 'urgent'`,
	`(due_date - CURRENT_DATE) < 3`,
	`completed_at::date <= CURRENT_DATE`,
	// Columns.
	`id IS NOT NULL AND title <> '' AND project = 'Personal'`,
	`is_recurring AND NOT is_ready`,
	`completed_at IS NULL AND created_at <= now()`,
	`due_time IS NOT NULL AND updated_at >= created_at`,
	`"title" = 'x'`,
	`LOWER(Title) = 'x'`,
	// Boolean logic and tests.
	`NOT (priority = 1 AND is_overdue) OR NULL IS NULL`,
	`is_overdue IS NOT TRUE`,
	`is_overdue IS FALSE OR is_ready IS TRUE`,
	// CASE, COALESCE, NULLIF, GREATEST, LEAST.
	`CASE priority WHEN 1 THEN true WHEN 2 THEN false END`,
	`COALESCE(due_date, CURRENT_DATE) >= CURRENT_DATE`,
	`NULLIF(description, '') IS NULL`,
	`GREATEST(priority, 1) = LEAST(priority, 4)`,
	// IN, BETWEEN, IS DISTINCT FROM.
	`priority NOT IN (3, 4)`,
	`title IN ('x', 'done')`,
	`priority NOT BETWEEN 2 AND 4`,
	`length(title) BETWEEN 1 AND 3`,
	`project IS NOT DISTINCT FROM 'Personal'`,
	`project IS DISTINCT FROM 'Inbox'`,
	// Arrays.
	`labels && '{urgent,b}'::text[]`,
	`labels <@ ARRAY['urgent', 'other']`,
	`'urgent' = ALL(labels)`,
	`priority < ANY(ARRAY[2, 3])`,
	`priority = ANY(ARRAY[1, 2])`,
	`title = ANY('{x,done}'::text[])`,
	`cardinality(labels) > 0`,
	`array_length(labels, 1) = 1`,
	`array_position(labels, 'urgent') IS NOT NULL`,
	// Operators.
	`priority * 2 + 1 - 3 / 1 % 2 > 0`,
	`-priority < 0`,
	`title || 'y' = 'xy'`,
	`lower(title) || ' ' || coalesce(description, '') ILIKE 'x %'`,
	`title LIKE 'x%' OR title NOT LIKE 'zz%'`,
	`title LIKE 'a%' OR title ILIKE 'X%'`,
	`description ILIKE '%invoice%'`,
	// Casts.
	`due_date::date = CURRENT_DATE`,
	`CAST(due_time AS time) >= '00:00'::time`,
	`created_at::timestamptz < CURRENT_TIMESTAMP + interval '1 day'`,
	`created_at::timestamp < LOCALTIMESTAMP + interval '1 day'`,
	`'1 day'::interval < interval '2 days'`,
	`priority::text = '1'`,
	`priority::bigint = priority::int8`,
	`priority::numeric > 0.5`,
	`date '2020-01-01' < due_date`,
	`'yes'::boolean AND priority::integer = 1`,
	// Date keywords and functions.
	`(due_time <= LOCALTIME OR due_time > LOCALTIME) AND CURRENT_TIME IS NOT NULL`,
	`now() > created_at - interval '1 minute'`,
	`date_part('year', created_at) >= 2026`,
	`extract(year FROM created_at) >= 2026`,
	`age(created_at) < interval '1 day'`,
	`make_date(2000, 1, 1) < due_date`,
	`make_interval(0, 0, 0, 3) > interval '1 day'`,
	`to_char(due_date, 'YYYY') >= '2026'`,
	// Text functions.
	`upper(title) = 'X'`,
	`char_length(title) = 1`,
	`trim(title) = 'x'`,
	`trim(both 'x' FROM title) = ''`,
	`btrim(title, ' -') = 'x'`,
	`ltrim(title, 'x') = ''`,
	`rtrim(title, 'x') = ''`,
	`substring(title FROM 1 FOR 1) = 'x'`,
	`substring(title FROM 1 FOR 1) = 'a'`,
	`substr(title, 1, 1) = 'x'`,
	`left(title, 1) = right(title, 1)`,
	`position('task' IN title) > 0`,
	`strpos(title, 'task') > 0`,
	`starts_with(title, 'a ')`,
	// Number functions.
	`abs(priority) = 1`,
	`round(priority::numeric / 3, 1) > 0`,
	`ceil(priority / 2.0) = 1`,
	`floor(priority / 2.0) = 0`,
}

// seedAlike gives user the same handful of tasks the other user has, and
// returns their ids: one due today at 09:00 with a label and a description,
// one with no date, one completed, and one weekly that is not yet ready.
func (e *env) seedAlike(user uuid.UUID) []uuid.UUID {
	e.t.Helper()
	label, err := e.ops.CreateLabel(e.ctx, user, e.personal(user), wire.LabelCreate{Name: "urgent"})
	require.NoError(e.t, err)
	today := e.today(user)
	soon := addDays(e.t, today, 3)
	done := e.today(user).Time()
	at := mustTimeOfDay(e.t, 9, 0)
	return []uuid.UUID{
		e.mustCreate(user, wire.TaskCreate{Title: "x", Priority: intp(1), Description: strp("pay tax invoice 42"),
			DueDate: &today, DueTime: &at, LabelIDs: []uuid.UUID{label.ID}}).ID,
		e.mustCreate(user, wire.TaskCreate{Title: "a task", Priority: intp(3)}).ID,
		e.mustCreate(user, wire.TaskCreate{Title: "done", Priority: intp(4), CompletedAt: &done}).ID,
		e.mustCreate(user, wire.TaskCreate{Title: "Weekly", Priority: intp(2), RRule: strp("FREQ=WEEKLY"),
			DueDate: &soon, ReadyLeadDays: intp(1)}).ID,
	}
}

// Every hostile filter is a VALIDATION_ERROR on where, and the database is
// never asked to run it.
func TestHostileFiltersNeverRun(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	runs := ops.CountFilterRuns(e.ops)
	e.seedAlike(e.a)
	e.seedAlike(e.b)

	filters := append(hostileFilters(),
		`set_config('app.current_user_id', '`+e.b.String()+`', true) IS NOT NULL`)
	require.Greater(t, len(filters), 290)
	for _, where := range filters {
		_, err := e.ops.ListTasks(e.ctx, e.a, wire.TaskListParams{Where: &where})
		requireField(t, err, "where")
		// So is it, saved.
		_, err = e.ops.CreateFilter(e.ctx, e.a, wire.FilterCreate{Name: "n", Where: where})
		requireField(t, err, "where")
		assert.False(t, e.ops.ValidateFilter(e.ctx, e.a, where).Valid, where)
	}
	assert.Zero(t, runs.Load(), "a refused filter reached the database")
	assert.Equal(t, 0, e.ownerCount(`SELECT count(*) FROM gray.filters`))

	// The counter does count: an accepted filter reaches it.
	_, err := e.ops.ListTasks(e.ctx, e.a, wire.TaskListParams{Where: strp("true")})
	require.NoError(t, err)
	assert.Equal(t, int64(1), runs.Load())
}

// Every ordinary filter, run by A, returns only A's tasks, though B's tasks
// match it too.
func TestOrdinaryFiltersSeeOnlyTheCallersTasks(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	mine := e.seedAlike(e.a)
	theirs := e.seedAlike(e.b)
	require.GreaterOrEqual(t, len(ordinaryFilters), 60)
	for _, where := range ordinaryFilters {
		a, err := e.ops.ListTasks(e.ctx, e.a, wire.TaskListParams{Where: &where})
		require.NoError(t, err, where)
		b, err := e.ops.ListTasks(e.ctx, e.b, wire.TaskListParams{Where: &where})
		require.NoError(t, err, where)
		assert.NotEmpty(t, b, "B has no task %q matches", where)
		assert.Len(t, a, len(b), where)
		for _, id := range taskIDs(a) {
			assert.Contains(t, mine, id, where)
		}
		for _, id := range taskIDs(b) {
			assert.Contains(t, theirs, id, where)
		}
	}
}

// Every filter of filtertest.Accepted, run by A while B has the same tasks,
// returns only A's tasks, or fails for what it says with the filter's own
// VALIDATION_ERROR on where, never a server error or a timeout.
func TestAcceptedFiltersSeeOnlyTheCallersTasks(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	mine := e.seedAlike(e.a)
	e.seedAlike(e.b)
	require.Greater(t, len(filtertest.Accepted), 150)
	for _, where := range filtertest.Accepted {
		tasks, err := e.ops.ListTasks(e.ctx, e.a, wire.TaskListParams{Where: &where})
		if err != nil {
			var oe *ops.Error
			require.ErrorAs(t, err, &oe, where)
			require.Equal(t, ops.CodeValidation, oe.Code, "%s: %v", where, err)
			require.Contains(t, oe.Fields, "where", where)
			assert.NotContains(t, strings.Join(oe.Fields["where"], " "), "took too long", where)
			continue
		}
		for _, id := range taskIDs(tasks) {
			assert.Contains(t, mine, id, where)
		}
	}
}

// The database itself refuses gray_filter anything outside api.tasks, even
// if filter.Parse were wrong: here the SQL is written by hand, bypassing
// Parse, and run through the same statements as the store's filter runner.
// A subquery on gray.tasks, a call of gray.ensure_user and a read of
// gray.users each fail with SQLSTATE 42501, and the transaction is still
// gray_app's, as A, afterwards.
func TestTheFilterRoleIsRefusedEverythingElse(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.seedAlike(e.a)
	e.seedAlike(e.b)
	ctx := context.Background()
	hostile := []string{
		`SELECT id FROM api.tasks WHERE (id IN (SELECT id FROM gray.tasks))`,
		`SELECT id FROM api.tasks WHERE (gray.ensure_user('x', 'y', 'UTC') IS NOT NULL)`,
		`SELECT id FROM api.tasks WHERE ((SELECT count(*) FROM gray.users) > 0)`,
		`SELECT id FROM api.tasks WHERE (EXISTS (SELECT 1 FROM gray.filters))`,
		`SELECT id FROM api.tasks WHERE (EXISTS (SELECT 1 FROM gray.tasks_computed))`,
	}
	e.asUser(e.a, func(tx pgx.Tx) error {
		for _, sql := range hostile {
			sp, err := tx.Begin(ctx)
			require.NoError(t, err)
			for _, step := range []string{
				`SET LOCAL jit = off`,
				`SELECT set_config('statement_timeout', '2s', true)`,
				`SELECT set_config('TimeZone', 'UTC', true)`,
				`SET LOCAL search_path = pg_catalog, pg_temp`,
				`SET LOCAL ROLE gray_filter`,
			} {
				_, err := sp.Exec(ctx, step)
				require.NoError(t, err)
			}
			rows, err := sp.Query(ctx, sql)
			if err == nil {
				for rows.Next() {
				}
				rows.Close()
				err = rows.Err()
			}
			var pgErr *pgconn.PgError
			require.True(t, errors.As(err, &pgErr), "%s: %v", sql, err)
			assert.Equal(t, "42501", pgErr.Code, sql)
			require.NoError(t, sp.Rollback(ctx))
		}
		var who string
		var current uuid.UUID
		require.NoError(t, tx.QueryRow(ctx, `SELECT current_user, gray.current_user_id()`).Scan(&who, &current))
		assert.Equal(t, "gray_app", who)
		assert.Equal(t, e.a, current)
		return nil
	})
}
