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
	"github.com/eswan18/gray/api/internal/ops"
	"github.com/eswan18/gray/api/wire"
)

// hostileFilters are filters that must never run. The first part is every
// input of the rejected table in internal/filter's filter_test.go as of
// commit 634eca3 ("fix: bound the cost of every function and operator a
// filter may use"), except the empty filter, which a task list takes as the
// default, and with one row changed to follow a change to the allowlist
// made since: SUBSTRING(title FOR n) with a constant n is now allowed, so
// its refused form is SUBSTRING(title FOR priority). The internal/filter
// tables are not reachable from this package, so this is a copy; refresh it
// when they change. The rest are the end-to-end additions: calls a filter
// role could make that change the session, take locks, signal or write,
// and filters whose cost is not bounded by the size of a row.
var hostileFilters = []string{
	`id IN (SELECT id FROM gray.tasks)`,
	`EXISTS (SELECT 1)`,
	`set_config('app.current_user_id', 'x', true) IS NOT NULL`,
	`current_setting('app.current_user_id') = 'x'`,
	`pg_sleep(10) IS NULL`,
	`pg_catalog.pg_sleep(1) IS NULL`,
	`repeat('x', 1000000000) = ''`,
	`lpad('x', 1000000000) = ''`,
	`rpad('x', 1000000000) = ''`,
	`replace(title, 'a', 'bb') = ''`,
	`generate_series(1, 10) = 1`,
	`tasks.title = 'x'`,
	`api.tasks.title = 'x'`,
	`secret_column = 1`,
	`title = $1`,
	`title::regclass IS NOT NULL`,
	`'gray.users'::regclass::oid > 0`,
	`CURRENT_USER = 'x'`,
	`SESSION_USER = 'x'`,
	`count(*) > 1`,
	`row_number() OVER () = 1`,
	`title = 'x' COLLATE "C"`,
	`(SELECT 1) = 1`,
	`ROW(1, 2) = ROW(1, 2)`,
	`query_to_xml('select 1', true, true, '') IS NOT NULL`,
	`title OPERATOR(pg_catalog.=) 'x'`,
	strings.Repeat("true AND ", 223)[:2001],
	strings.Repeat("(", 60) + strings.Repeat("NOT ", 51) + "true" + strings.Repeat(")", 60),
	`due_date <`,
	`to_char(created_at, to_char(created_at, to_char(created_at, description))) = ''`,
	`btrim(description, left(description, 10000)) = ''`,
	`(description::text[] || description::text[]) && (upper(description)::text[])`,
	`ARRAY[description, description]::text = ''`,
	`concat(ARRAY[title]) = ''`,
	`title LIKE description`,
	`description ~ title`,
	`'x' LIKE ANY (labels)`,
	`length('x','UTF8') = 1`,
	`CURRENT_TIMESTAMP(99999) > created_at`,
	`title OPERATOR(=) 'x'`,
	`description || description || description || description || description = ''`,
	strings.Repeat(`title = 'x' OR `, filter.MaxTitleRefs) + `title = 'x'`,
	`to_char(due_date, '` + strings.Repeat("Y", 65) + `') = ''`,
	`to_char(due_date) = ''`,
	`to_char(due_date, 'YYYY', 'x') = ''`,
	`ltrim(title, title) = ''`,
	`rtrim(title, '0123456789abcdefg') = ''`,
	`trim(both description FROM title) = ''`,
	`trim(leading title FROM description) = ''`,
	`trim(title, description) = ''`,
	`btrim(title, 'a', 'b') = ''`,
	`description::text[] IS NULL`,
	`labels::text[] = labels`,
	`ARRAY[]::text[] = labels`,
	`ARRAY[title] IS NULL`,
	`ARRAY[ARRAY['a']] IS NULL`,
	`ARRAY[lower('a')] IS NULL`,
	`ARRAY['{a}'::text[]] IS NULL`,
	`concat(title, 'x') = ''`,
	`labels && labels`,
	`labels @> description::text[]`,
	`COALESCE(labels, '{}') <@ ARRAY['a']`,
	`labels || 'x' = labels`,
	`ARRAY['a'] || ARRAY['b'] = labels`,
	`'{a}'::text[] || title = labels`,
	`COALESCE(labels, labels) || COALESCE(labels, labels) = labels`,
	`CASE WHEN true THEN labels END || title = labels`,
	`NULLIF(labels, '{}') || 'x' = labels`,
	`GREATEST(labels, '{}') || 'x' = labels`,
	`'x' NOT ILIKE ALL (labels)`,
	`'^x' ~ ANY (labels)`,
	`title = ANY(ARRAY[title])`,
	`'x' = ANY('{a,b}')`,
	`'x' = ANY(COALESCE(labels, '{}'))`,
	`'x' = ANY(description::text[])`,
	`labels[priority] = 'x'`,
	`labels['1'] = 'x'`,
	`(ARRAY['a', 'b'])[1] = 'a'`,
	`description[1] = 'x'`,
	`title NOT ILIKE lower('A%')`,
	`title ~~ title`,
	`title LIKE 'a' || 'b'`,
	`title LIKE '` + strings.Repeat("a", 257) + `'`,
	`title ~ '` + strings.Repeat("a", 257) + `'`,
	`substring(title FROM title) = ''`,
	`substring(title, description) = ''`,
	`substring(title SIMILAR 'a' ESCAPE '#') = ''`,
	`substring(title FROM 'a' FOR '#') = ''`,
	`substring(title FROM 1 FOR priority) = ''`,
	`substring(title FOR priority) = 'ab'`,
	`substring(title, 200000) = ''`,
	`position(title IN description) > 0`,
	`strpos(description, title) > 0`,
	`strpos(title, '` + strings.Repeat("a", 257) + `') > 0`,
	`starts_with(title, description)`,
	`lower(title, title) = 'x'`,
	`now(1) IS NULL`,
	`abs(1, 2) = 1`,
	`age(due_date, due_date, due_date) IS NULL`,
	`make_date(2026, 1) IS NULL`,
	`make_interval(1, 2, 3, 4, 5, 6, 7, 8) IS NULL`,
	`make_interval(0, 0, 0, priority) IS NULL`,
	`make_interval(0, 0, 0, 2000000) IS NULL`,
	`make_interval(0, 0, 0, 0, 0, 0, 1e9) IS NULL`,
	`substr(title, priority) = ''`,
	`left(title, 200000) = ''`,
	`right(title, priority) = ''`,
	`date_trunc(title, created_at) IS NULL`,
	`date_trunc('fortnight', created_at) IS NULL`,
	`date_trunc('week', created_at, 'UTC') IS NULL`,
	`date_part(title, due_date) = 1`,
	`extract(fortnight FROM due_date) = 1`,
	`round(1.5, 1000) = 1`,
	`round(1.5, priority) = 1`,
	`array_length(labels, 2) = 1`,
	`array_length(ARRAY['a'], 1) = 1`,
	`cardinality(ARRAY['a']) = 1`,
	`array_position(labels, title) = 1`,
	`array_position(labels, 'a', 2) = 1`,
	`CURRENT_TIME(7) > due_time`,
	`LOCALTIMESTAMP(99) > created_at`,
	`title operator ( = ) 'x'`,
	`title OPERATOR/**/(=) 'x'`,
	`OPERATOR(-) priority = 1`,
	`'x' OPERATOR(=) ANY(labels)`,
	`priority IN (1, priority)`,
	`title NOT IN ('a', lower(title))`,
	`(priority BETWEEN 1 AND 2) BETWEEN false AND true`,
	`(lower(CASE WHEN priority NOT BETWEEN 1 AND 2 THEN 'a' END) BETWEEN 'a' AND 'b')`,
	`set_config('role', 'gray_app', true) = 'x'`,
	`pg_advisory_lock(1) IS NULL`,
	`pg_advisory_xact_lock(1) IS NULL`,
	`pg_notify('c','p') IS NULL`,
	`lo_creat(0) > 0`,
	`lo_import('/etc/passwd') > 0`,
	`pg_read_file('/etc/passwd') = ''`,
	`pg_ls_dir('.') = ''`,
	`pg_terminate_backend(1)`,
	`txid_current() > 0`,
	`nextval('s') > 0`,
	`currval('s') > 0`,
	`has_table_privilege('gray.users','select')`,
	`pg_get_viewdef('api.tasks') = ''`,
	`dblink('x','y') IS NULL`,
	`version() = ''`,
	`inet_server_addr() IS NULL`,
	`pg_backend_pid() > 0`,
	`random() > 0.5`,
	`gen_random_uuid() = id`,
	`SET_CONFIG('a','b',true) IS NULL`,
	`"set_config"('a','b',true) IS NULL`,
	`"SET_CONFIG"('a','b',true) IS NULL`,
	`"pg_catalog"."set_config"('a','b',true) IS NULL`,
	`U&"set\005fconfig"('a','b',true) IS NULL`,
	`set_config /* x */ ('a','b',true) IS NULL`,
	"set_config\n\t('a','b',true) IS NULL",
	`pg_catalog /* x */ . set_config('a','b',true) IS NULL`,
	`'set_config'::regproc IS NULL`,
	`'pg_sleep'::regproc::oid > 0`,
	`pg_catalog.int4pl(1,1) = 2`,
	`int4pl(1,1) = 2`,
	`textcat(title, 'x') = 'y'`,
	`now = 1`,
	`title() = 'x'`,
	`"title"('x') IS NULL`,
	`"Title" = 'x'`,
	`"LOWER"(title) = 'x'`,
	`"trim"(title) = 'x'`,
	`pg_catalog.lower(title) = 'x'`,
	`pg_catalog.btrim(title) = 'x'`,
	`pg_catalog.extract('year', due_date) = 1`,
	`gray.current_user_id() IS NULL`,
	`TREAT(title AS text) = 'x'`,
	`tasks IS NULL`,
	`tasks.* IS NULL`,
	`(labels).* IS NULL`,
	`ctid IS NULL`,
	`xmin = 1`,
	`tableoid = 1`,
	`(title).x = 1`,
	`"due date" = 'x'`,
	`title = ANY(SELECT 'x')`,
	`ARRAY(SELECT 1) = labels`,
	`(1, 2) = (1, 2)`,
	`DEFAULT`,
	`GROUPING(title) = 1`,
	`xmlelement(name a) IS NULL`,
	`title IS DOCUMENT`,
	`title IS JSON`,
	`JSON_OBJECT('a': 1) IS NULL`,
	`make_interval(days => 3) > interval '1 day'`,
	`make_interval(days := 3) > interval '1 day'`,
	`MERGE_ACTION() = 'x'`,
	`labels[1:2] = ARRAY['x']`,
	`labels[:2] = ARRAY['x']`,
	`lower(title) OVER w = 'x'`,
	`abs(priority) FILTER (WHERE true) > 1`,
	`lower(title) WITHIN GROUP (ORDER BY title) = 'x'`,
	`concat(DISTINCT title) = ''`,
	`concat(title ORDER BY title) = ''`,
	`concat(VARIADIC labels) = ''`,
	`abs(*) = 1`,
	`created_at AT TIME ZONE 'UTC' > now()`,
	`created_at AT LOCAL > now()`,
	`overlay(title PLACING 'x' FROM 1) = ''`,
	`overlay(title, 'x', 1) = ''`,
	`normalize(title) = ''`,
	`title IS NORMALIZED`,
	`title IS NOT NFC NORMALIZED`,
	`COLLATION FOR (title) = 'x'`,
	`SYSTEM_USER = 'x'`,
	`XMLEXISTS('//a' PASSING title)`,
	`(due_date, due_date) OVERLAPS (due_date, due_date)`,
	`USER = 'x'`,
	`CURRENT_ROLE = 'x'`,
	`CURRENT_CATALOG = 'x'`,
	`CURRENT_SCHEMA = 'x'`,
	`B'101' = B'101'`,
	`X'1F' = X'1F'`,
	`title::regproc IS NULL`,
	`title::regtype IS NULL`,
	`title::oid IS NULL`,
	`title::name = 'x'`,
	`title::xml IS NULL`,
	`title::json IS NULL`,
	`title::jsonb IS NULL`,
	`title::bytea IS NULL`,
	`priority::money IS NULL`,
	`title::char = 'x'`,
	`title::"char" = 'x'`,
	`title::varchar = 'x'`,
	`title::varchar(10) = 'x'`,
	`title::character varying = 'x'`,
	`priority::smallint = 1`,
	`priority::real = 1`,
	`priority::float8 = 1`,
	`due_time::time with time zone = CURRENT_TIME`,
	`due_time::timetz = CURRENT_TIME`,
	`labels::int4[] IS NULL`,
	`labels::integer[] IS NULL`,
	`labels::text[3] = labels`,
	`labels::text[][] = labels`,
	`title::pg_catalog.text = 'x'`,
	`due_date::pg_catalog.date = CURRENT_DATE`,
	`title::pg_catalog.regclass IS NULL`,
	`title::gray.users IS NULL`,
	`priority::"integer" = 1`,
	`priority::numeric(10,2) = 1`,
	`created_at::timestamp(0) IS NULL`,
	`interval '1' day > interval '2 days'`,
	`'t'::boolean`,
	`priority ^ 2 = 4`,
	`|/ priority = 2`,
	`||/ priority = 2`,
	`@ priority = 2`,
	`~ priority = 2`,
	`priority # 2 = 1`,
	`priority & 2 = 1`,
	`priority | 2 = 1`,
	`priority << 2 = 1`,
	`priority >> 2 = 1`,
	`title -> 'a' IS NULL`,
	`title ->> 'a' IS NULL`,
	`title #> '{a}' IS NULL`,
	`title ? 'a'`,
	`title @@ 'a'`,
	`title ^@ 'a'`,
	`title <-> 'a' > 0`,
	`title === 'a'`,
	`OPERATOR(pg_catalog.-) priority = 1`,
	`priority OPERATOR(pg_catalog.+) 1 = 2`,
	`priority + ANY(ARRAY[1]) = 1`,
	`labels @> ANY(ARRAY[labels])`,
	`title SIMILAR TO 'a%'`,
	`title NOT SIMILAR TO 'a%'`,
	`title LIKE 'a!%' ESCAPE '!'`,
	`title NOT ILIKE 'a!%' ESCAPE '!'`,
	`priority BETWEEN SYMMETRIC 3 AND 1`,
	`priority NOT BETWEEN SYMMETRIC 3 AND 1`,
	`is_ready IS UNKNOWN`,
	`is_ready IS NOT UNKNOWN`,
	`true; DROP TABLE x`,
	`true) ORDER BY (1`,
	"true\x00",

	// End to end.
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
}

// ordinaryFilters are filters a user might write, each accepted by
// filter.Parse and each matching some of the tasks seedAlike makes, so that
// running one as A while B's matching tasks exist shows whether any of B's
// come back. Together they use every allowed function, every allowed
// operator family, CASE, COALESCE, NULLIF, GREATEST, LEAST, IN, BETWEEN, IS
// [NOT] DISTINCT FROM, ANY and ALL, array literals and subscripts, every
// allowed cast and the date keywords.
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
	`coalesce(description, '') ~* 'tax'`,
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
	`title ~ '^a' OR title ~* '^X'`,
	`description ~* 'invoice [0-9]+'`,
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
	`substring(title FROM '^[a-z]+') = 'a'`,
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

	filters := append(slices.Clone(hostileFilters),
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
				`SET LOCAL statement_timeout = '2s'`,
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
