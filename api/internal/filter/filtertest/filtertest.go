// Package filtertest holds the tables of filters that the tests of
// internal/filter, internal/store and internal/ops share: the filters
// Parse must accept, those it must refuse, and the attacks found in review.
// Only tests import it.
package filtertest

import (
	"fmt"
	"strings"

	"github.com/eswan18/gray/api/internal/filter"
)

// Accepted are filters Parse must accept. Each is also checked for a safe,
// idempotent rebuild, and run end to end by internal/ops.
var Accepted = []string{
	// The four expressions of Task 1.
	`due_date < CURRENT_DATE + 7`,
	`'urgent' = ANY(labels)`,
	`title ILIKE '%tax%' AND NOT is_overdue`,
	`CASE WHEN priority = 1 THEN true ELSE false END`,
	// The brief's list.
	filter.DefaultTaskFilter,
	`due_date BETWEEN CURRENT_DATE AND CURRENT_DATE + 7`,
	`labels @> ARRAY['a','b']`,
	`coalesce(description, '') ILIKE '%tax%'`,
	`date_trunc('week', created_at) = date_trunc('week', now())`,
	`priority IN (1, 2)`,
	`labels[1] = 'x'`,
	`(due_date - CURRENT_DATE) < 3`,
	`completed_at::date = CURRENT_DATE`,
	// Ordinary filters that the bound on every function's and operator's
	// cost must keep.
	`labels && '{a,b}'::text[]`,
	`title ILIKE '%tax%'`,
	`description ILIKE '%invoice%'`,
	`btrim(title, ' -') = 'x'`,
	`to_char(due_date, 'YYYY-MM') = '2026-12'`,
	`lower(title) || ' ' || coalesce(description, '') = 'x'`,
	`substring(title FROM 1 FOR 3) = 'abc'`,
	`cardinality(labels) > 2`,
	`array_position(labels, 'x') IS NOT NULL`,
	`priority = ANY(ARRAY[1,2])`,

	// Every column.
	`id IS NOT NULL AND title <> '' AND description IS NULL AND project = 'Inbox'`,
	`cardinality(labels) > 0 AND priority = 1 AND due_date IS NULL AND due_time IS NULL`,
	`is_overdue AND is_ready AND NOT is_recurring`,
	`completed_at IS NULL AND created_at < now() AND updated_at > created_at`,
	// Identifiers: quoted names equal to a listed column or function, and
	// upper case, which the parser folds to lower case.
	`"title" = 'x'`,
	`TITLE = 'x'`,
	`"lower"(title) = 'x'`,
	`LOWER(Title) = 'x'`,
	// The long text columns, up to their limits.
	`description || description || description || description = 'x'`,
	strings.Repeat(`title = 'x' OR `, filter.MaxTitleRefs-1) + `title = 'x'`,

	// Boolean logic and tests.
	`NOT (priority = 1 AND is_overdue) OR NULL IS NULL`,
	`is_overdue IS TRUE OR is_overdue IS NOT TRUE`,
	`is_overdue IS FALSE OR is_overdue IS NOT FALSE`,
	`true) OR (false`,
	// CASE, COALESCE, NULLIF, GREATEST, LEAST.
	`CASE priority WHEN 1 THEN true WHEN 2 THEN false END`,
	`CASE WHEN priority = 1 THEN 'a' ELSE 'b' END = 'a'`,
	`COALESCE(priority, 4) <= 2`,
	`NULLIF(title, '') IS NULL`,
	`GREATEST(priority, 1) = LEAST(priority, 4)`,
	// IN, BETWEEN, IS DISTINCT FROM, and their negations.
	`priority NOT IN (3, 4)`,
	`title IN ('a', 'b')`,
	`due_date IN (CURRENT_DATE, CURRENT_DATE + 1)`,
	`priority NOT BETWEEN 2 AND 4`,
	`length(title) BETWEEN 1 AND 10`,
	`priority BETWEEN 1 AND 2 AND due_date BETWEEN CURRENT_DATE AND CURRENT_DATE + 1`,
	`priority BETWEEN CASE WHEN due_date BETWEEN CURRENT_DATE AND CURRENT_DATE + 1 THEN 1 ELSE 2 END AND 4`,
	`project IS DISTINCT FROM 'Inbox'`,
	`project IS NOT DISTINCT FROM NULL`,
	// Arrays: the labels, constant arrays, subscripts of the labels, ANY
	// and ALL.
	`labels <@ ARRAY['a'] AND labels && ARRAY['x']`,
	`ARRAY['a'] @> labels`,
	`ARRAY['a', 'b'] && ARRAY['b']`,
	`labels @> '{a}'::text[]`,
	`labels @> '{a}'::text ARRAY`,
	`labels && ARRAY['a'::text, 'b']`,
	`labels[1] = labels[2]`,
	`labels[-1] IS NULL`,
	`'a' = ALL(labels)`,
	`'a' = SOME(labels)`,
	`'a' <> ALL(labels)`,
	`priority < ANY(ARRAY[1, 2])`,
	`due_date = ANY(ARRAY[date '2026-01-01', date '2026-01-02'])`,
	`title = ANY('{a,b}'::text[])`,
	`labels = ARRAY['a'] OR labels IS NULL`,
	`'{a}'::text[] = labels`,

	// Operators.
	`title = 'x' OR title <> 'x' OR title != 'x'`,
	`priority < 1 OR priority <= 1 OR priority > 1 OR priority >= 1`,
	`priority * 2 + 1 - 3 / 1 % 2 > 0`,
	`-priority < 0 AND +priority > 0 AND - - priority > 0`,
	`title || 'x' = 'yx'`,
	`title || priority = 'x1'`,
	`title LIKE 'a%' OR title NOT LIKE 'b%'`,
	`title ILIKE 'c%' OR title NOT ILIKE 'd%'`,
	`title ~~ 'a%' OR title ~~* 'a%' OR title !~~ 'a%' OR title !~~* 'a%'`,
	`title LIKE '` + strings.Repeat("a", 128) + `'`,

	// Casts, under every spelling of each allowed type.
	`due_date::date = CURRENT_DATE`,
	`CAST(due_time AS time) < LOCALTIME`,
	`due_time::time without time zone < LOCALTIME`,
	`created_at::timestamp < LOCALTIMESTAMP`,
	`created_at::timestamp without time zone < LOCALTIMESTAMP`,
	`created_at::timestamptz < CURRENT_TIMESTAMP`,
	`created_at::timestamp with time zone < CURRENT_TIMESTAMP`,
	`'1 day'::interval < interval '2 days'`,
	`priority::text = '1'`,
	`priority::int = 1`,
	`priority::integer = 1`,
	`priority::int4 = 1`,
	`priority::pg_catalog.int4 = 1`,
	`CAST(priority AS integer) = 1`,
	`priority::bigint = priority::int8`,
	`priority::numeric > 0.5`,
	`priority::decimal > 0.5`,
	`'yes'::boolean`,
	`'yes'::bool`,
	`'{a}'::text ARRAY = labels`,
	`date '2026-01-01' < due_date`,
	`timestamp '2026-01-01' < created_at`,
	`timestamptz '2026-01-01' < created_at`,
	`created_at::"timestamp" < now()`,

	// Date keywords, with and without a precision.
	`due_date = CURRENT_DATE`,
	`due_time > CURRENT_TIME AND due_time > CURRENT_TIME(3)`,
	`created_at < CURRENT_TIMESTAMP AND created_at < CURRENT_TIMESTAMP(0)`,
	`due_time > LOCALTIME AND due_time > LOCALTIME(6)`,
	`created_at < LOCALTIMESTAMP AND created_at < LOCALTIMESTAMP(2)`,

	// Constants.
	`priority = 0x1F OR priority = 0o17 OR priority = 0b101 OR priority = 1_000`,
	`priority = 99999999999999999999 OR priority = 0.5 OR priority = .5 OR priority = -3`,
	`E'a\nb' <> title AND U&'\0041' <> title AND $$it's$$ <> title AND $t$x$t$ <> title`,
	`title = '-- not a comment' OR title = '/* nor this */' OR title = ')'`,
	`title = 'a\b'`,
	`is_ready = true AND is_overdue = false AND NULL IS NULL`,

	// Every allowed function, in every form it takes.
	`now() > created_at`,
	`date_trunc('day', due_date) = date_trunc('DAY', now())`,
	`date_trunc('millennium', created_at) IS NOT NULL`,
	`date_part('dow', due_date) = 1`,
	`extract(year FROM due_date) = 2026`,
	`extract(isodow FROM due_date) = 1`,
	`extract('YEAR' FROM due_date) = 2026`,
	`"extract"('year', due_date) = 2026`,
	`age(due_date) < interval '7 days'`,
	`age(due_date, created_at) < interval '7 days'`,
	`make_date(2026, 1, 1) < due_date`,
	`make_interval() = interval '0'`,
	`make_interval(0, 0, 0, 3) > interval '1 day'`,
	`make_interval(1, 2, 3, 4, 5, 6, 7.5) > interval '1 day'`,
	`make_interval(0, 0, 0, -1000000) < interval '1 day'`,
	`to_char(due_date, 'YYYY') = '2026'`,
	`to_char(created_at, '` + strings.Repeat("Y", 64) + `') = ''`,
	`lower(title) = upper(title)`,
	`length(title) > char_length(title)`,
	`btrim(title) = ltrim(title) AND rtrim(title) = ''`,
	`ltrim(title, 'x') = rtrim(title, '0123456789abcdef')`,
	`trim(title) = 'x'`,
	`trim(title, 'x') = ''`,
	`trim(both 'x' FROM title) = ''`,
	`trim(leading 'x' FROM title) = ''`,
	`trim(trailing FROM title) = ''`,
	`substring(title FROM 1 FOR 3) = substr(title, 1, 3)`,
	`substring(title FROM 2) = substr(title, 2)`,
	`substring(title, 1, 3) = ''`,
	`left(title, 1) = right(title, -100000)`,
	`position('a' IN title) > strpos(title, 'b')`,
	`"position"(title, 'a') > 0`,
	`starts_with(title, 'a')`,
	`abs(priority) = round(1.5) AND round(1.25, 1) > 1 AND round(priority::numeric, -100) = 0`,
	`ceil(1.2) = floor(2.2)`,
	`array_length(labels, 1) = cardinality(labels)`,
	`array_position(labels, 'a') = 1`,

	// Ordinary filters that the rules on IN, numbers and arrays must keep.
	`priority IN (1,2,3)`,
	`project IN ('a','b')`,
	`priority NOT IN (1, 2)`,
	`(priority IN (1, 2)) IN (true, false)`,
	`((priority IN (1, 2)) IN (true, false)) NOT IN (false)`,
	`substring(title FOR 3) = 'abc'`,
	`substring(title FROM 2 FOR 3) = 'abc'`,
	strings.Repeat(`'a' = ANY(labels) OR `, filter.MaxLabelsRefs-1) + `'a' = ANY(labels)`,
	`priority < 1234567890123456789012345678901234567890`,
	`priority < -1234567890123456789012345678901234567890`,
	`priority > 0.5 AND priority > -3`,
	`title = '1e5 widgets' OR title = 'version 2e'`,
	`'1.5'::numeric > priority AND priority::numeric / 3 > 0`,
	`extract(epoch FROM created_at)::numeric > 0`,
	`length(title)::numeric > 0 AND (priority + 1)::numeric > 0`,
	`labels BETWEEN '{a}' AND '{b}'`,
	`labels = ARRAY['a'] OR labels <> '{}'`,
	`NULLIF(title, '') || 'x' = 'yx'`,

	// Ordinary filters within the cost model's work budget, the largest
	// (four case-mapped descriptions matched) at 3.84 of its 4 MB.
	`lower(description) LIKE '%x%'`,
	`lower(description) LIKE '%x%' OR lower(description) LIKE '%y%' OR lower(description) LIKE '%z%' OR lower(description) LIKE '%w%'`,
	`description ILIKE '%invoice%' OR title ILIKE '%invoice%'`,
	`lower(title||' '||description) LIKE '%x%'`,
	`description ILIKE '%invoice%' AND title LIKE 'A%'`,
	`description || description || description || description LIKE '%x%'`,
	// An untyped string beside labels in an array operator is an array.
	`labels @> '{a}'`,
	`labels && '{a,b}'`,
	`labels <@ '{a,b,c}'`,
	`'{a}' <@ labels`,
	// IN that Postgres builds as one = ANY, each confirmed with EXPLAIN.
	`due_time IN ('09:00', '17:00')`,
	`due_time IN (TIME '09:00')`,
	`due_time IN (TIME '09:00', LOCALTIME)`,
	`priority IN (1, 2.5)`,
	`priority IN ('1', '2')`,
	`created_at IN (CURRENT_TIMESTAMP, '2026-01-01')`,
	`due_date IN (CURRENT_DATE, CURRENT_DATE - 1, DATE '2026-01-01', '2026-01-02')`,
	`is_ready IN (true, false) AND id IN ('00000000-0000-0000-0000-000000000001')`,
	// Shapes near maxPlanNodes before migration 0011 put a fence in
	// api.tasks, when the model charged a computed column's whole
	// expression to every reference and to every copy an IN it cannot
	// prove is one = ANY makes, once per item. Behind the fence Postgres
	// computes the column once a row, and the model charges its weight once
	// a filter and every reference and copy plainColumnWeight
	// (internal/filter, columnWeights). Each is given with its count before
	// and now. The first was refused before; the rest were accepted, and
	// the fence's first model, which charged every reference a column's
	// first-reference weight, refused them (membership design, D12). Those
	// whose items are integers against a boolean fail when run (42883,
	// boolean = integer); the others run, and their plans are a few hundred
	// nodes.
	//
	// 45,013, now 3,117.
	`GREATEST(` + strings.Repeat(`is_overdue, `, 149) + `is_overdue) IN (1, 2, 3, 4, 5)`,
	// The NULL hides the left side's type from the model, so the IN counts
	// once per item; Postgres builds one = ANY. 39,486, now 2,854.
	`GREATEST(` + strings.Repeat(`is_overdue, `, 16) + `NULL) IN (` + strings.Repeat(`'t', `, 40) + `'t')`,
	// 39,577, now 2,833.
	`GREATEST(` + strings.Repeat(`is_overdue, `, 13) + `is_overdue) IN (` + strings.Repeat(`1, `, 46) + `1)`,
	// 39,613, now 2,757.
	`GREATEST(` + strings.Repeat(`is_overdue, `, 131) + `is_overdue) IN (1, 2, 3, 4, 5)`,
	// Under a BETWEEN, which copies its left side twice: 39,791, now 2,935.
	`(GREATEST(` + strings.Repeat(`is_overdue, `, 11) + `NULL) IN (` + strings.Repeat(`'t', `, 29) + `'t')) BETWEEN false AND true`,
	// One such IN inside another: 39,471, now 3,175.
	`GREATEST(GREATEST(` + strings.Repeat(`is_overdue, `, 5) + `NULL) IN (` + strings.Repeat(`'t', `, 9) + `'t'), NULL) IN (` +
		strings.Repeat(`'t', `, 12) + `'t')`,
	// is_ready beside is_overdue: 36,459, now 4,110.
	`GREATEST(` + strings.Repeat(`is_overdue, `, 48) + strings.Repeat(`is_ready, `, 93) + `NULL) IN (` + strings.Repeat(`'t', `, 6) + `'t')`,
}

// Rejection is a filter Parse must refuse, with the kind of error and a
// distinctive part of its message.
type Rejection struct {
	Input   string
	Kind    filter.ErrorKind
	Message string
}

const notAllowed = filter.KindNotAllowed

// regex is the message for a regular expression in any form.
const regex = "regular expressions are not supported; use LIKE or ILIKE"

// Rejected are filters Parse must refuse; internal/ops checks that none
// of them reaches the database.
var Rejected = []Rejection{
	// The brief's table.
	{`id IN (SELECT id FROM gray.tasks)`, notAllowed, `a filter cannot contain a subquery`},
	{`EXISTS (SELECT 1)`, notAllowed, `a filter cannot contain a subquery`},
	{`set_config('app.current_user_id', 'x', true) IS NOT NULL`, notAllowed, `function "set_config" is not allowed in a filter`},
	{`current_setting('app.current_user_id') = 'x'`, notAllowed, `function "current_setting" is not allowed`},
	{`pg_sleep(10) IS NULL`, notAllowed, `function "pg_sleep" is not allowed in a filter`},
	{`pg_catalog.pg_sleep(1) IS NULL`, notAllowed, `function names cannot be schema-qualified in a filter ("pg_sleep")`},
	{`gray.member_project_ids() IS NULL`, notAllowed, `function names cannot be schema-qualified in a filter ("member_project_ids")`},
	{`member_project_ids() IS NULL`, notAllowed, `function "member_project_ids" is not allowed in a filter`},
	{`repeat('x', 1000000000) = ''`, notAllowed, `function "repeat" is not allowed`},
	{`lpad('x', 1000000000) = ''`, notAllowed, `function "lpad" is not allowed`},
	{`rpad('x', 1000000000) = ''`, notAllowed, `function "rpad" is not allowed`},
	{`replace(title, 'a', 'bb') = ''`, notAllowed, `function "replace" is not allowed`},
	{`generate_series(1, 10) = 1`, notAllowed, `function "generate_series" is not allowed`},
	{`tasks.title = 'x'`, notAllowed, `column names cannot be qualified in a filter ("title")`},
	{`api.tasks.title = 'x'`, notAllowed, `column names cannot be qualified in a filter ("title")`},
	{`secret_column = 1`, notAllowed, `column "secret_column" does not exist; the columns are: id, title, description, project, labels, priority, due_date, due_time, is_overdue, is_ready, is_recurring, completed_at, created_at, updated_at`},
	{`title = $1`, notAllowed, `a filter cannot contain a parameter such as $1`},
	{`title::regclass IS NOT NULL`, notAllowed, `cannot cast to "regclass"`},
	{`'gray.users'::regclass::oid > 0`, notAllowed, `cannot cast to "oid"`},
	{`CURRENT_USER = 'x'`, notAllowed, `CURRENT_USER is not allowed in a filter`},
	{`SESSION_USER = 'x'`, notAllowed, `SESSION_USER is not allowed in a filter`},
	{`count(*) > 1`, notAllowed, `count(*)`},
	{`row_number() OVER () = 1`, notAllowed, `window functions (OVER)`},
	{`title = 'x' COLLATE "C"`, notAllowed, `a filter cannot use COLLATE`},
	{`(SELECT 1) = 1`, notAllowed, `a filter cannot contain a subquery`},
	{`ROW(1, 2) = ROW(1, 2)`, notAllowed, `a filter cannot contain a row constructor`},
	{`query_to_xml('select 1', true, true, '') IS NOT NULL`, notAllowed, `function "query_to_xml" is not allowed`},
	{`title OPERATOR(pg_catalog.=) 'x'`, notAllowed, `a filter cannot use OPERATOR(...); write the operator alone`},
	{strings.Repeat("true AND ", 223)[:2001], filter.KindTooLarge, `the filter is longer than 2000 bytes`},
	{strings.Repeat("(", 60) + strings.Repeat("NOT ", 51) + "true" + strings.Repeat(")", 60), filter.KindTooLarge, `the filter is nested more than 50 levels deep`},
	{`due_date <`, filter.KindSyntax, `syntax error at end of input`},

	// The review's attacks: functions whose cost was not linear in a
	// bounded input, with no point at which the statement timeout could
	// stop them.
	{`to_char(created_at, to_char(created_at, to_char(created_at, description))) = ''`, notAllowed, `in to_char, the format must be a string constant of at most 64 bytes`},
	{`btrim(description, left(description, 10000)) = ''`, notAllowed, `in btrim, the characters to trim must be a string constant of at most 16 bytes`},
	{`(description::text[] || description::text[]) && (upper(description)::text[])`, notAllowed, `each side of && must be labels or a constant array`},
	{`ARRAY[description, description]::text = ''`, notAllowed, `a filter cannot cast an array to "text"`},
	{`concat(ARRAY[title]) = ''`, notAllowed, `function "concat" is not allowed`},
	{`title LIKE description`, notAllowed, `the pattern of LIKE must be a string constant of at most 128 bytes`},
	{`description ~ title`, notAllowed, regex},
	{`'x' LIKE ANY (labels)`, notAllowed, `LIKE cannot be used with ANY or ALL in a filter`},
	{`length('x','UTF8') = 1`, notAllowed, `length takes 1 argument in a filter`},
	{`CURRENT_TIMESTAMP(99999) > created_at`, notAllowed, `the precision of CURRENT_TIMESTAMP must be from 0 to 6`},
	{`title OPERATOR(=) 'x'`, notAllowed, `a filter cannot use OPERATOR(...); write the operator alone`},
	{`description || description || description || description || description = ''`, filter.KindTooLarge, `a filter may refer to description at most 4 times`},
	{strings.Repeat(`title = 'x' OR `, filter.MaxTitleRefs) + `title = 'x'`, filter.KindTooLarge, `a filter may refer to title at most 8 times`},
	// to_char's format and the characters to trim.
	{`to_char(due_date, '` + strings.Repeat("Y", 65) + `') = ''`, notAllowed, `in to_char, the format must be a string constant of at most 64 bytes`},
	{`to_char(due_date) = ''`, notAllowed, `to_char takes 2 arguments in a filter`},
	{`to_char(due_date, 'YYYY', 'x') = ''`, notAllowed, `to_char takes 2 arguments in a filter`},
	{`ltrim(title, title) = ''`, notAllowed, `in ltrim, the characters to trim must be a string constant`},
	{`rtrim(title, '0123456789abcdefg') = ''`, notAllowed, `in rtrim, the characters to trim must be a string constant of at most 16 bytes`},
	{`trim(both description FROM title) = ''`, notAllowed, `in TRIM, the characters to trim must be a string constant`},
	{`trim(leading title FROM description) = ''`, notAllowed, `in TRIM, the characters to trim must be a string constant`},
	{`trim(title, description) = ''`, notAllowed, `in TRIM, the characters to trim must be a string constant`},
	{`btrim(title, 'a', 'b') = ''`, notAllowed, `btrim takes 1 or 2 arguments in a filter`},
	// Arrays built at run time.
	{`description::text[] IS NULL`, notAllowed, `a filter can cast only a string constant to text[]`},
	{`labels::text[] = labels`, notAllowed, `a filter can cast only a string constant to text[]`},
	{`ARRAY[]::text[] = labels`, notAllowed, `a filter can cast only a string constant to text[]`},
	{`ARRAY[title] IS NULL`, notAllowed, `the elements of ARRAY[...] must be constants`},
	{`ARRAY[ARRAY['a']] IS NULL`, notAllowed, `the elements of ARRAY[...] must be constants`},
	{`ARRAY[lower('a')] IS NULL`, notAllowed, `the elements of ARRAY[...] must be constants`},
	{`ARRAY['{a}'::text[]] IS NULL`, notAllowed, `the elements of ARRAY[...] must be constants`},
	{`concat(title, 'x') = ''`, notAllowed, `function "concat" is not allowed`},
	{`labels && labels`, notAllowed, `one side of && must be a constant array`},
	{`labels @> description::text[]`, notAllowed, `each side of @> must be labels or a constant array`},
	{`COALESCE(labels, '{}') <@ ARRAY['a']`, notAllowed, `each side of <@ must be labels or a constant array`},
	{`labels || 'x' = labels`, notAllowed, `operator "||" cannot take an array in a filter`},
	{`ARRAY['a'] || ARRAY['b'] = labels`, notAllowed, `operator "||" cannot take an array in a filter`},
	{`'{a}'::text[] || title = labels`, notAllowed, `operator "||" cannot take an array in a filter`},
	{`COALESCE(labels, labels) || COALESCE(labels, labels) = labels`, notAllowed, `operator "||" cannot take an array in a filter`},
	{`CASE WHEN true THEN labels END || title = labels`, notAllowed, `operator "||" cannot take an array in a filter`},
	{`NULLIF(labels, '{}') || 'x' = labels`, notAllowed, `operator "||" cannot take an array in a filter`},
	{`GREATEST(labels, '{}') || 'x' = labels`, notAllowed, `operator "||" cannot take an array in a filter`},
	{`'x' NOT ILIKE ALL (labels)`, notAllowed, `NOT ILIKE cannot be used with ANY or ALL in a filter`},
	{`'^x' ~ ANY (labels)`, notAllowed, regex},
	{`title = ANY(ARRAY[title])`, notAllowed, `with ANY or ALL, the array must be labels or a constant array`},
	{`'x' = ANY('{a,b}')`, notAllowed, `with ANY or ALL, the array must be labels or a constant array`},
	{`'x' = ANY(COALESCE(labels, '{}'))`, notAllowed, `with ANY or ALL, the array must be labels or a constant array`},
	{`'x' = ANY(description::text[])`, notAllowed, `with ANY or ALL, the array must be labels or a constant array`},
	{`labels[priority] = 'x'`, notAllowed, `a subscript must be an integer constant in a filter`},
	{`labels['1'] = 'x'`, notAllowed, `a subscript must be an integer constant in a filter`},
	{`(ARRAY['a', 'b'])[1] = 'a'`, notAllowed, `a filter can take a subscript only of labels`},
	{`description[1] = 'x'`, notAllowed, `a filter can take a subscript only of labels`},
	// Patterns and the text to find.
	{`title NOT ILIKE lower('A%')`, notAllowed, `the pattern of NOT ILIKE must be a string constant`},
	{`title ~~ title`, notAllowed, `the pattern of LIKE must be a string constant`},
	{`title LIKE 'a' || 'b'`, notAllowed, `the pattern of LIKE must be a string constant`},
	{`title LIKE '` + strings.Repeat("a", 129) + `'`, notAllowed, `the pattern of LIKE must be a string constant of at most 128 bytes`},
	{`title ~ '` + strings.Repeat("a", 129) + `'`, notAllowed, regex},
	{`substring(title FROM title) = ''`, notAllowed, `in SUBSTRING, the start position must be an integer constant from -100000 to 100000`},
	{`substring(title, description) = ''`, notAllowed, `in substring, the start position must be an integer constant`},
	{`substring(title SIMILAR 'a' ESCAPE '#') = ''`, notAllowed, regex},
	{`substring(title FROM 'a' FOR '#') = ''`, notAllowed, regex},
	{`substring(title FROM 'a' FOR 3) = ''`, notAllowed, regex},
	{`substring(title FROM 1 FOR priority) = ''`, notAllowed, `in SUBSTRING, the count must be an integer constant from -100000 to 100000`},
	{`substring(title FOR priority) = 'ab'`, notAllowed, `in SUBSTRING, the count must be an integer constant`},
	{`substring(title, 200000) = ''`, notAllowed, `in substring, the start position must be`},
	{`position(title IN description) > 0`, notAllowed, `in POSITION, the text to find must be a string constant of at most 128 bytes`},
	{`strpos(description, title) > 0`, notAllowed, `in strpos, the text to find must be a string constant`},
	{`strpos(title, '` + strings.Repeat("a", 129) + `') > 0`, notAllowed, `in strpos, the text to find must be a string constant of at most 128 bytes`},
	{`starts_with(title, description)`, notAllowed, `in starts_with, the prefix must be a string constant`},
	// The shape of every function's arguments.
	{`lower(title, title) = 'x'`, notAllowed, `lower takes 1 argument in a filter`},
	{`now(1) IS NULL`, notAllowed, `now takes no arguments in a filter`},
	{`abs(1, 2) = 1`, notAllowed, `abs takes 1 argument in a filter`},
	{`age(due_date, due_date, due_date) IS NULL`, notAllowed, `age takes 1 or 2 arguments in a filter`},
	{`make_date(2026, 1) IS NULL`, notAllowed, `make_date takes 3 arguments in a filter`},
	{`make_interval(1, 2, 3, 4, 5, 6, 7, 8) IS NULL`, notAllowed, `make_interval takes 0 to 7 arguments in a filter`},
	{`make_interval(0, 0, 0, priority) IS NULL`, notAllowed, `in make_interval, the days must be a number constant from -1000000 to 1000000`},
	{`make_interval(0, 0, 0, 2000000) IS NULL`, notAllowed, `in make_interval, the days must be a number constant`},
	{`make_interval(0, 0, 0, 0, 0, 0, 1e9) IS NULL`, notAllowed, `in make_interval, the seconds must be a number constant`},
	{`substr(title, priority) = ''`, notAllowed, `in substr, the start position must be an integer constant from -100000 to 100000`},
	{`left(title, 200000) = ''`, notAllowed, `in left, the count must be an integer constant from -100000 to 100000`},
	{`right(title, priority) = ''`, notAllowed, `in right, the count must be an integer constant`},
	{`date_trunc(title, created_at) IS NULL`, notAllowed, `in date_trunc, the field must be one of century, day, decade`},
	{`date_trunc('fortnight', created_at) IS NULL`, notAllowed, `in date_trunc, the field must be one of`},
	{`date_trunc('week', created_at, 'UTC') IS NULL`, notAllowed, `date_trunc takes 2 arguments in a filter; the form with a time zone is not allowed`},
	{`date_part(title, due_date) = 1`, notAllowed, `in date_part, the field must be one of`},
	{`extract(fortnight FROM due_date) = 1`, notAllowed, `in EXTRACT, the field must be one of`},
	{`round(1.5, 1000) = 1`, notAllowed, `in round, the number of decimal places must be an integer constant from -100 to 100`},
	{`round(1.5, priority) = 1`, notAllowed, `in round, the number of decimal places must be`},
	{`array_length(labels, 2) = 1`, notAllowed, `in array_length, the dimension must be the number 1`},
	{`array_length(ARRAY['a'], 1) = 1`, notAllowed, `in array_length, the array must be the column labels`},
	{`cardinality(ARRAY['a']) = 1`, notAllowed, `in cardinality, the array must be the column labels`},
	{`array_position(labels, title) = 1`, notAllowed, `in array_position, the value to find must be a string constant`},
	{`array_position(labels, 'a', 2) = 1`, notAllowed, `array_position takes 2 arguments in a filter`},
	{`CURRENT_TIME(7) > due_time`, notAllowed, `the precision of CURRENT_TIME must be from 0 to 6`},
	{`LOCALTIMESTAMP(99) > created_at`, notAllowed, `the precision of LOCALTIMESTAMP must be from 0 to 6`},
	// OPERATOR(...), in any spelling.
	{`title operator ( = ) 'x'`, notAllowed, `a filter cannot use OPERATOR(...)`},
	{`title OPERATOR/**/(=) 'x'`, notAllowed, `a filter cannot use OPERATOR(...)`},
	{`OPERATOR(-) priority = 1`, notAllowed, `a filter cannot use OPERATOR(...)`},
	{`'x' OPERATOR(=) ANY(labels)`, notAllowed, `a filter cannot use OPERATOR(...)`},
	// Constructs whose operand Postgres evaluates more than once.
	{`priority IN (1, priority)`, notAllowed, `the items of IN (...) must be constants`},
	{`title NOT IN ('a', lower(title))`, notAllowed, `the items of IN (...) must be constants`},
	{`(priority BETWEEN 1 AND 2) BETWEEN false AND true`, notAllowed, `the left side of BETWEEN cannot contain another BETWEEN in a filter`},
	{`(lower(CASE WHEN priority NOT BETWEEN 1 AND 2 THEN 'a' END) BETWEEN 'a' AND 'b')`, notAllowed, `the left side of BETWEEN cannot contain another BETWEEN`},

	// IN with arrays, which Postgres cannot turn into one
	// = ANY, so it copies the left operand once per item.
	{NestedArrayIn(`priority = 1`, 1, 4), notAllowed, `the left side of IN (...) cannot be an array in a filter`},
	{NestedArrayIn(`priority = 1`, 12, 4), notAllowed, `the left side of IN (...) cannot be an array in a filter`},
	{NestedArrayIn(`description LIKE '%b'`, 6, 8), notAllowed, `the left side of IN (...) cannot be an array in a filter`},
	{`labels IN ('{a}', '{b}')`, notAllowed, `the left side of IN (...) cannot be an array in a filter`},
	{`COALESCE(labels, '{}') NOT IN ('{a}')`, notAllowed, `the left side of IN (...) cannot be an array`},
	{`title IN ('{a}'::text[], '{b}'::text[])`, notAllowed, `the items of IN (...) cannot be arrays in a filter`},
	{`title IN (ARRAY['a'], ARRAY['b'])`, notAllowed, `the items of IN (...) cannot be arrays in a filter`},
	{`title IN ('a', NULLIF('{b}', ARRAY['c']))`, notAllowed, `the items of IN (...) cannot be arrays in a filter`},
	// Constructs Postgres copies, within the rules but over the budget.
	{NestedSimpleCase(3, 8) + ` = 1`, filter.KindTooLarge, `Postgres would evaluate more than 2000 parts of it`},
	{`(` + NestedSimpleCase(3, 6) + `) BETWEEN 1 AND 2`, filter.KindTooLarge, `Postgres would evaluate more than 2000 parts of it`},
	{NestedScalarIn(6, 8), filter.KindTooLarge, `Postgres would evaluate more than 2000 parts of it`},
	// Numbers with exponents, or too long.
	{`priority < 1e131071`, notAllowed, `a filter cannot contain a number with an exponent`},
	{`priority < 1E5`, notAllowed, `a filter cannot contain a number with an exponent`},
	{`priority < 1e-5`, notAllowed, `a filter cannot contain a number with an exponent`},
	{`priority = 1.5e3`, notAllowed, `a filter cannot contain a number with an exponent`},
	{`priority < -1e5`, notAllowed, `a filter cannot contain a number with an exponent`},
	{`priority < 12345678901234567890123456789012345678901`, notAllowed, `a filter cannot contain a number longer than 40 characters`},
	{`priority < 1234567890123456789012345678901234567890.5`, notAllowed, `longer than 40 characters`},
	{`'1e131071' * 2 > 0`, notAllowed, `a filter cannot contain a number with an exponent, even in quotes`},
	{`round(' -1.5E+9 ', 2) > 0`, notAllowed, `a number with an exponent, even in quotes`},
	{`'1e131071'::numeric > 0`, notAllowed, `a filter can cast to numeric only a number, not text`},
	// numeric_in skips any C space, vertical tab included.
	{"round('\v1e131071', 2) > 0", notAllowed, `a filter cannot contain a number with an exponent, even in quotes`},
	{"round('\v0E0')", notAllowed, `a filter cannot contain a number with an exponent, even in quotes`},
	{"'\v1e5\f' * 2 > 0", notAllowed, `a filter cannot contain a number with an exponent, even in quotes`},
	{`title IN ('1e5', 'b')`, notAllowed, `a filter cannot contain a number with an exponent, even in quotes`},
	{`CASE WHEN true THEN title END::numeric > 0`, notAllowed, `a filter can cast to numeric only a number, not text`},
	{`NULLIF(priority::text, title)::numeric > 0`, notAllowed, `a filter can cast to numeric only a number, not text`},
	{`title::numeric > 0`, notAllowed, `a filter can cast to numeric only a number, not text`},
	{`description::decimal > 0`, notAllowed, `a filter can cast to numeric only a number, not text`},
	{`(priority::text || 'e9')::numeric > 0`, notAllowed, `a filter can cast to numeric only a number, not text`},
	{`to_char(due_date, 'YYYY')::numeric > 0`, notAllowed, `a filter can cast to numeric only a number, not text`},
	{`labels[1]::numeric > 0`, notAllowed, `a filter can cast to numeric only a number, not text`},
	{`'abc'::numeric > 0`, notAllowed, `a filter can cast to numeric only a number, not text`},
	// Each function that yields text, and COALESCE, GREATEST and LEAST of
	// text: each passed every test once when Parse did not know it yields
	// text, though right(title, 20) of a title "1e131071" is a 131,072-digit
	// number.
	{`right(title, 20)::numeric * 2 > 0`, notAllowed, `a filter can cast to numeric only a number, not text`},
	{`left(title, 20)::numeric > 0`, notAllowed, `a filter can cast to numeric only a number, not text`},
	{`substr(description, 2)::numeric > 0`, notAllowed, `a filter can cast to numeric only a number, not text`},
	{`substring(title, 1, 8)::numeric > 0`, notAllowed, `a filter can cast to numeric only a number, not text`},
	{`lower(title)::numeric > 0`, notAllowed, `a filter can cast to numeric only a number, not text`},
	{`upper(project)::numeric > 0`, notAllowed, `a filter can cast to numeric only a number, not text`},
	{`btrim(title)::numeric > 0`, notAllowed, `a filter can cast to numeric only a number, not text`},
	{`ltrim(title, 'x')::numeric > 0`, notAllowed, `a filter can cast to numeric only a number, not text`},
	{`rtrim(title)::decimal > 0`, notAllowed, `a filter can cast to numeric only a number, not text`},
	{`coalesce(title, '')::numeric * 2 > 0`, notAllowed, `a filter can cast to numeric only a number, not text`},
	{`greatest(title, '0')::numeric > 0`, notAllowed, `a filter can cast to numeric only a number, not text`},
	{`least('1', description)::numeric > 0`, notAllowed, `a filter can cast to numeric only a number, not text`},
	// Arrays cast to scalars, and where scalars belong.
	{`labels::text LIKE '%a%'`, notAllowed, `a filter cannot cast an array to "text"`},
	{`CAST(labels AS text) = ''`, notAllowed, `a filter cannot cast an array to "text"`},
	{`labels::varchar = ''`, notAllowed, `cannot cast to "varchar"`},
	{`'{a}'::text[]::text = ''`, notAllowed, `a filter cannot cast an array to "text"`},
	{`COALESCE(labels, '{}')::text = ''`, notAllowed, `a filter cannot cast an array to "text"`},
	{`NULLIF('{a,b}', labels) || NULLIF('{c}', labels) = ''`, notAllowed, `operator "||" cannot take an array in a filter`},
	{`length(labels) > 1`, notAllowed, `in length, argument 1 must be a value that is not an array`},
	{`to_char(labels, 'x') = ''`, notAllowed, `in to_char, argument 1 must be a value that is not an array`},
	{`labels + 1 IS NULL`, notAllowed, `operator "+" cannot take an array in a filter`},
	{`- labels IS NULL`, notAllowed, `operator "-" cannot take an array in a filter`},
	{`labels LIKE 'a%'`, notAllowed, `LIKE cannot take an array in a filter`},
	{`labels = ANY(labels)`, notAllowed, `with ANY or ALL, the left side cannot be an array in a filter`},
	{strings.Repeat(`'a' = ANY(labels) OR `, filter.MaxLabelsRefs) + `'a' = ANY(labels)`, filter.KindTooLarge, `a filter may refer to labels at most 8 times`},

	// The review's attack: a costly left side of IN with
	// interval items, which have no common type with a time, so Postgres
	// copies the left side once per item.
	{ReviewAttack("LIKE", "IN", "'1h'::interval"), notAllowed, `the items of IN (...) cannot be intervals in a filter`},
	{ReviewAttack("ILIKE", "IN", "'1h'::interval"), notAllowed, `the items of IN (...) cannot be intervals in a filter`},
	{ReviewAttack("LIKE", "NOT IN", "'1h'::interval"), notAllowed, `the items of IN (...) cannot be intervals in a filter`},
	// The same with items Postgres builds into one = ANY: the 40 case
	// mappings alone are over the work budget.
	{ReviewAttack("LIKE", "IN", "'09:00'"), filter.KindTooLarge, `the filter would do too much work on long text`},
	{`due_time IN (interval '1 hour', interval '2 hours')`, notAllowed, `the items of IN (...) cannot be intervals in a filter`},
	{`due_time IN (TIME '09:00', DATE '2026-01-01')`, notAllowed, `IN (...) on a time or an interval needs items of the same type`},
	{`due_time IN (CURRENT_TIME, TIME '09:00')`, notAllowed, `IN (...) on a time or an interval needs items of the same type`},
	{`priority IN (upper('1')::int4, 2)`, notAllowed, `the items of IN (...) must be constants`},
	{`priority IN (1 + 1, 2)`, notAllowed, `the items of IN (...) must be constants`},
	{`due_date IN (CURRENT_DATE + priority)`, notAllowed, `the items of IN (...) must be constants`},
	// The review's 39-deep case-mapping chain, alone and doubled by
	// BETWEEN.
	{CaseChain(39) + ` LIKE 'x'`, filter.KindTooLarge, `the filter would do too much work on long text`},
	{`CASE WHEN ` + CaseChain(39) + ` ILIKE '%p%' THEN 1 ELSE 1 END BETWEEN 0 AND 2`, filter.KindTooLarge, `too much work on long text`},
	{`upper(upper(upper(description))) = 'x'`, filter.KindTooLarge, `too much work on long text`},
	{`upper(description) ILIKE '%x%' OR upper(description) ILIKE '%y%'`, filter.KindTooLarge, `too much work on long text`},
	{`description ILIKE '%` + strings.Repeat("a", 125) + `b%'`, filter.KindTooLarge, `too much work on long text`},
	{`upper(description || description || description || description) LIKE '%x%'`, filter.KindTooLarge, `too much work on long text`},
	// An untyped string beside labels is an array only in an array
	// operator; anything else is refused as before.
	{`labels @> 1`, notAllowed, `each side of @> must be labels or a constant array`},
	{`title @> '{a}'`, notAllowed, `each side of @> must be labels or a constant array`},

	// Hostile calls a reviewer confirmed succeed as the filter role.
	{`set_config('role', 'gray_app', true) = 'x'`, notAllowed, `function "set_config"`},
	{`pg_advisory_lock(1) IS NULL`, notAllowed, `function "pg_advisory_lock"`},
	{`pg_advisory_xact_lock(1) IS NULL`, notAllowed, `function "pg_advisory_xact_lock"`},
	{`pg_notify('c','p') IS NULL`, notAllowed, `function "pg_notify"`},
	{`lo_creat(0) > 0`, notAllowed, `function "lo_creat"`},
	{`lo_import('/etc/passwd') > 0`, notAllowed, `function "lo_import"`},
	{`pg_read_file('/etc/passwd') = ''`, notAllowed, `function "pg_read_file"`},
	{`pg_ls_dir('.') = ''`, notAllowed, `function "pg_ls_dir"`},
	{`pg_terminate_backend(1)`, notAllowed, `function "pg_terminate_backend"`},
	{`txid_current() > 0`, notAllowed, `function "txid_current"`},
	{`nextval('s') > 0`, notAllowed, `function "nextval"`},
	{`currval('s') > 0`, notAllowed, `function "currval"`},
	{`has_table_privilege('gray.users','select')`, notAllowed, `function "has_table_privilege"`},
	{`pg_get_viewdef('api.tasks') = ''`, notAllowed, `function "pg_get_viewdef"`},
	{`dblink('x','y') IS NULL`, notAllowed, `function "dblink"`},
	{`version() = ''`, notAllowed, `function "version"`},
	{`inet_server_addr() IS NULL`, notAllowed, `function "inet_server_addr"`},
	{`pg_backend_pid() > 0`, notAllowed, `function "pg_backend_pid"`},
	{`random() > 0.5`, notAllowed, `function "random"`},
	{`gen_random_uuid() = id`, notAllowed, `function "gen_random_uuid"`},

	// Evasions.
	{`SET_CONFIG('a','b',true) IS NULL`, notAllowed, `function "set_config"`},
	{`"set_config"('a','b',true) IS NULL`, notAllowed, `function "set_config"`},
	{`"SET_CONFIG"('a','b',true) IS NULL`, notAllowed, `function "SET_CONFIG"`},
	{`"pg_catalog"."set_config"('a','b',true) IS NULL`, notAllowed, `schema-qualified in a filter ("set_config")`},
	{`U&"set\005fconfig"('a','b',true) IS NULL`, notAllowed, `function "set_config"`},
	{`set_config /* x */ ('a','b',true) IS NULL`, notAllowed, `function "set_config"`},
	{"set_config\n\t('a','b',true) IS NULL", notAllowed, `function "set_config"`},
	{`pg_catalog /* x */ . set_config('a','b',true) IS NULL`, notAllowed, `schema-qualified`},
	{`'set_config'::regproc IS NULL`, notAllowed, `cannot cast to "regproc"`},
	{`'pg_sleep'::regproc::oid > 0`, notAllowed, `cannot cast to "oid"`},
	{`pg_catalog.int4pl(1,1) = 2`, notAllowed, `schema-qualified in a filter ("int4pl")`},
	{`int4pl(1,1) = 2`, notAllowed, `function "int4pl"`},
	{`textcat(title, 'x') = 'y'`, notAllowed, `function "textcat"`},
	{`now = 1`, notAllowed, `column "now" does not exist`},
	{`title() = 'x'`, notAllowed, `function "title"`},
	{`"title"('x') IS NULL`, notAllowed, `function "title"`},
	{`"Title" = 'x'`, notAllowed, `column "Title" does not exist`},
	{`"LOWER"(title) = 'x'`, notAllowed, `function "LOWER"`},
	{`"trim"(title) = 'x'`, notAllowed, `function "trim"`},
	{`pg_catalog.lower(title) = 'x'`, notAllowed, `schema-qualified in a filter ("lower")`},
	{`pg_catalog.btrim(title) = 'x'`, notAllowed, `schema-qualified in a filter ("btrim")`},
	{`pg_catalog.extract('year', due_date) = 1`, notAllowed, `schema-qualified in a filter ("extract")`},
	{`gray.current_user_id() IS NULL`, notAllowed, `schema-qualified in a filter ("current_user_id")`},
	{`TREAT(title AS text) = 'x'`, notAllowed, `schema-qualified in a filter ("text")`},

	// Columns: qualified, whole-row, star and system columns.
	{`tasks IS NULL`, notAllowed, `column "tasks" does not exist`},
	{`tasks.* IS NULL`, notAllowed, `a filter cannot use * in place of a column`},
	{`(labels).* IS NULL`, notAllowed, `a filter cannot use (...).*`},
	{`ctid IS NULL`, notAllowed, `column "ctid" does not exist`},
	{`xmin = 1`, notAllowed, `column "xmin" does not exist`},
	{`tableoid = 1`, notAllowed, `column "tableoid" does not exist`},
	{`(title).x = 1`, notAllowed, `a filter cannot select a field of a value`},
	{`"due date" = 'x'`, notAllowed, `column "due date" does not exist`},

	// Other node kinds.
	{`title = ANY(SELECT 'x')`, notAllowed, `a filter cannot contain a subquery`},
	{`ARRAY(SELECT 1) = labels`, notAllowed, `a filter cannot contain a subquery`},
	{`(1, 2) = (1, 2)`, notAllowed, `a filter cannot contain a row constructor`},
	{`DEFAULT`, notAllowed, `a filter cannot use DEFAULT`},
	{`GROUPING(title) = 1`, notAllowed, `a filter cannot use GROUPING`},
	{`xmlelement(name a) IS NULL`, notAllowed, `a filter cannot contain XML expressions`},
	{`title IS DOCUMENT`, notAllowed, `a filter cannot contain XML expressions`},
	{`title IS JSON`, notAllowed, `a filter cannot contain JSON expressions`},
	{`JSON_OBJECT('a': 1) IS NULL`, notAllowed, `a filter cannot contain JSON expressions`},
	{`make_interval(days => 3) > interval '1 day'`, notAllowed, `a filter cannot use named arguments`},
	{`make_interval(days := 3) > interval '1 day'`, notAllowed, `a filter cannot use named arguments`},
	{`MERGE_ACTION() = 'x'`, notAllowed, `a filter cannot contain this kind of expression (MergeSupportFunc)`},
	{`labels[1:2] = ARRAY['x']`, notAllowed, `a filter cannot use array slices`},
	{`labels[:2] = ARRAY['x']`, notAllowed, `a filter cannot use array slices`},

	// Function calls with aggregate or window clauses.
	{`lower(title) OVER w = 'x'`, notAllowed, `window functions (OVER)`},
	{`abs(priority) FILTER (WHERE true) > 1`, notAllowed, `FILTER (WHERE ...)`},
	{`lower(title) WITHIN GROUP (ORDER BY title) = 'x'`, notAllowed, `WITHIN GROUP`},
	{`concat(DISTINCT title) = ''`, notAllowed, `DISTINCT in a function call`},
	{`concat(title ORDER BY title) = ''`, notAllowed, `ORDER BY`},
	{`concat(VARIADIC labels) = ''`, notAllowed, `VARIADIC`},
	{`abs(*) = 1`, notAllowed, `count(*)`},

	// SQL-syntax forms whose functions are not allowed.
	{`created_at AT TIME ZONE 'UTC' > now()`, notAllowed, `AT TIME ZONE is not allowed in a filter`},
	{`created_at AT LOCAL > now()`, notAllowed, `AT TIME ZONE is not allowed in a filter`},
	{`overlay(title PLACING 'x' FROM 1) = ''`, notAllowed, `OVERLAY is not allowed in a filter`},
	{`overlay(title, 'x', 1) = ''`, notAllowed, `function "overlay" is not allowed`},
	{`normalize(title) = ''`, notAllowed, `NORMALIZE is not allowed in a filter`},
	{`title IS NORMALIZED`, notAllowed, `IS NORMALIZED is not allowed in a filter`},
	{`title IS NOT NFC NORMALIZED`, notAllowed, `IS NORMALIZED is not allowed in a filter`},
	{`COLLATION FOR (title) = 'x'`, notAllowed, `COLLATION FOR is not allowed in a filter`},
	{`SYSTEM_USER = 'x'`, notAllowed, `SYSTEM_USER is not allowed in a filter`},
	{`XMLEXISTS('//a' PASSING title)`, notAllowed, `XMLEXISTS is not allowed in a filter`},
	{`(due_date, due_date) OVERLAPS (due_date, due_date)`, notAllowed, `OVERLAPS is not allowed in a filter`},

	// Keywords.
	{`USER = 'x'`, notAllowed, `USER is not allowed in a filter`},
	{`CURRENT_ROLE = 'x'`, notAllowed, `CURRENT_ROLE is not allowed in a filter`},
	{`CURRENT_CATALOG = 'x'`, notAllowed, `CURRENT_CATALOG is not allowed in a filter`},
	{`CURRENT_SCHEMA = 'x'`, notAllowed, `CURRENT_SCHEMA is not allowed in a filter`},

	// Constants.
	{`B'101' = B'101'`, notAllowed, `bit-string constants`},
	{`X'1F' = X'1F'`, notAllowed, `bit-string constants`},

	// Casts.
	{`title::regproc IS NULL`, notAllowed, `cannot cast to "regproc"`},
	{`title::regtype IS NULL`, notAllowed, `cannot cast to "regtype"`},
	// Every other reg* type: each looks a name up in the catalog, so a cast
	// to one probes for a role, a schema or an operator by name.
	{`'gray_app'::regrole IS NULL`, notAllowed, `cannot cast to "regrole"`},
	{`'gray'::regnamespace IS NULL`, notAllowed, `cannot cast to "regnamespace"`},
	{`'+'::regoper IS NULL`, notAllowed, `cannot cast to "regoper"`},
	{`'+(int4,int4)'::regoperator IS NULL`, notAllowed, `cannot cast to "regoperator"`},
	{`'now()'::regprocedure IS NULL`, notAllowed, `cannot cast to "regprocedure"`},
	{`'english'::regconfig IS NULL`, notAllowed, `cannot cast to "regconfig"`},
	{`'simple'::regdictionary IS NULL`, notAllowed, `cannot cast to "regdictionary"`},
	{`'C'::regcollation IS NULL`, notAllowed, `cannot cast to "regcollation"`},
	{`'gray_app'::regclass IS NULL`, notAllowed, `cannot cast to "regclass"`},
	{`title::oid IS NULL`, notAllowed, `cannot cast to "oid"`},
	{`title::name = 'x'`, notAllowed, `cannot cast to "name"`},
	{`title::xml IS NULL`, notAllowed, `cannot cast to "xml"`},
	{`title::json IS NULL`, notAllowed, `cannot cast to "json"`},
	{`title::jsonb IS NULL`, notAllowed, `cannot cast to "jsonb"`},
	{`title::bytea IS NULL`, notAllowed, `cannot cast to "bytea"`},
	{`priority::money IS NULL`, notAllowed, `cannot cast to "money"`},
	{`title::char = 'x'`, notAllowed, `cannot cast to "char"`},
	{`title::"char" = 'x'`, notAllowed, `cannot cast to "char"`},
	{`title::varchar = 'x'`, notAllowed, `cannot cast to "varchar"`},
	{`title::varchar(10) = 'x'`, notAllowed, `cannot cast to "varchar"`},
	{`title::character varying = 'x'`, notAllowed, `cannot cast to "varchar"`},
	{`priority::smallint = 1`, notAllowed, `cannot cast to "smallint"`},
	{`priority::real = 1`, notAllowed, `cannot cast to "real"`},
	{`priority::float8 = 1`, notAllowed, `cannot cast to "float8"`},
	{`due_time::time with time zone = CURRENT_TIME`, notAllowed, `cannot cast to "time with time zone"`},
	{`due_time::timetz = CURRENT_TIME`, notAllowed, `cannot cast to "timetz"`},
	{`labels::int4[] IS NULL`, notAllowed, `cannot cast to "int4[]"`},
	{`labels::integer[] IS NULL`, notAllowed, `cannot cast to "integer[]"`},
	{`labels::text[3] = labels`, notAllowed, `cannot cast to "text[3]"`},
	{`labels::text[][] = labels`, notAllowed, `cannot cast to "text[][]"`},
	{`title::pg_catalog.text = 'x'`, notAllowed, `cannot cast to a schema-qualified type in a filter ("text")`},
	{`due_date::pg_catalog.date = CURRENT_DATE`, notAllowed, `cannot cast to a schema-qualified type in a filter ("date")`},
	{`title::pg_catalog.regclass IS NULL`, notAllowed, `cannot cast to a schema-qualified type in a filter ("regclass")`},
	{`title::gray.users IS NULL`, notAllowed, `cannot cast to a schema-qualified type in a filter ("users")`},
	// A keyword type's own name, in a schema other than pg_catalog, where a
	// type of that name could be another type.
	{`priority::public.int8 = 1`, notAllowed, `cannot cast to a schema-qualified type in a filter ("int8")`},
	{`'1'::pg_temp.int4 = 1`, notAllowed, `cannot cast to a schema-qualified type in a filter ("int4")`},
	{`'1 day'::pg_temp.interval IS NULL`, notAllowed, `cannot cast to a schema-qualified type in a filter ("interval")`},
	{`CAST('t' AS api.bool) IS NULL`, notAllowed, `cannot cast to a schema-qualified type in a filter ("bool")`},
	{`priority::"integer" = 1`, notAllowed, `cannot cast to "integer"`},
	{`priority::numeric(10,2) = 1`, notAllowed, `cannot cast to "numeric" with a type modifier`},
	{`created_at::timestamp(0) IS NULL`, notAllowed, `cannot cast to "timestamp" with a type modifier`},
	{`interval '1' day > interval '2 days'`, notAllowed, `cannot cast to "interval" with a type modifier`},
	// The deparser prints 't'::boolean as true, a different tree, so the
	// rebuild check refuses it; pinned here so a library upgrade that
	// fixes it is noticed.
	{`'t'::boolean`, notAllowed, `this filter cannot be used as written`},

	// Operators.
	{`priority ^ 2 = 4`, notAllowed, `operator "^" is not allowed in a filter`},
	{`|/ priority = 2`, notAllowed, `prefix operator "|/" is not allowed in a filter`},
	{`||/ priority = 2`, notAllowed, `prefix operator "||/" is not allowed`},
	{`@ priority = 2`, notAllowed, `prefix operator "@" is not allowed`},
	{`~ priority = 2`, notAllowed, `prefix operator "~" is not allowed`},
	{`priority # 2 = 1`, notAllowed, `operator "#" is not allowed`},
	{`priority & 2 = 1`, notAllowed, `operator "&" is not allowed`},
	{`priority | 2 = 1`, notAllowed, `operator "|" is not allowed`},
	{`priority << 2 = 1`, notAllowed, `operator "<<" is not allowed`},
	{`priority >> 2 = 1`, notAllowed, `operator ">>" is not allowed`},
	{`title -> 'a' IS NULL`, notAllowed, `operator "->" is not allowed`},
	{`title ->> 'a' IS NULL`, notAllowed, `operator "->>" is not allowed`},
	{`title #> '{a}' IS NULL`, notAllowed, `operator "#>" is not allowed`},
	{`title ? 'a'`, notAllowed, `operator "?" is not allowed`},
	{`title @@ 'a'`, notAllowed, `operator "@@" is not allowed`},
	{`title ^@ 'a'`, notAllowed, `operator "^@" is not allowed`},
	{`title <-> 'a' > 0`, notAllowed, `operator "<->" is not allowed`},
	{`title === 'a'`, notAllowed, `operator "===" is not allowed`},
	{`OPERATOR(pg_catalog.-) priority = 1`, notAllowed, `a filter cannot use OPERATOR(...)`},
	{`priority OPERATOR(pg_catalog.+) 1 = 2`, notAllowed, `a filter cannot use OPERATOR(...)`},
	{`priority + ANY(ARRAY[1]) = 1`, notAllowed, `operator "+" cannot be used with ANY or ALL in a filter`},
	{`labels @> ANY(ARRAY[labels])`, notAllowed, `operator "@>" cannot be used with ANY or ALL`},
	{`title SIMILAR TO 'a%'`, notAllowed, regex},
	{`title NOT SIMILAR TO 'a%'`, notAllowed, regex},
	{`title LIKE 'a!%' ESCAPE '!'`, notAllowed, `LIKE ... ESCAPE is not allowed in a filter`},
	{`title NOT ILIKE 'a!%' ESCAPE '!'`, notAllowed, `LIKE ... ESCAPE is not allowed in a filter`},
	{`priority BETWEEN SYMMETRIC 3 AND 1`, notAllowed, `BETWEEN SYMMETRIC is not allowed in a filter`},
	{`priority NOT BETWEEN SYMMETRIC 3 AND 1`, notAllowed, `BETWEEN SYMMETRIC is not allowed in a filter`},
	{`is_ready IS UNKNOWN`, notAllowed, `IS UNKNOWN is not allowed in a filter`},
	{`is_ready IS NOT UNKNOWN`, notAllowed, `IS UNKNOWN is not allowed in a filter`},

	// Syntax errors and shapes ParseWhere refuses.
	{``, filter.KindSyntax, `syntax error`},
	{`true; DROP TABLE x`, filter.KindSyntax, `syntax error`},
	{`true) ORDER BY (1`, filter.KindSyntax, `expected one expression`},
	{"true\x00", filter.KindSyntax, `NUL`},

	// No regular expression in any form, however written.
	{`coalesce(description, '') ~* 'tax'`, notAllowed, regex},
	{`title ~ '^a'`, notAllowed, regex},
	{`title ~* '^b'`, notAllowed, regex},
	{`title !~ '^c'`, notAllowed, regex},
	{`title !~* '^d'`, notAllowed, regex},
	{`title ~ '('`, notAllowed, regex},
	{`title ~ '` + strings.Repeat("a", 128) + `'`, notAllowed, regex},
	{`'^x' ~* ALL (labels)`, notAllowed, regex},
	{`'x' !~ ANY (ARRAY['a'])`, notAllowed, regex},
	{`substring(title FROM 'a.c') = ''`, notAllowed, regex},
	{`substring(title FROM '^[A-Z]+') = 'ABC'`, notAllowed, regex},
	{`substring(title, 'a.c') = ''`, notAllowed, regex},
	{`substring(title, '1') = ''`, notAllowed, regex},
	{`regexp_like(title, 'a')`, notAllowed, regex},
	{`regexp_match(title, 'a') IS NULL`, notAllowed, regex},
	{`regexp_replace(title, 'a', 'b') = ''`, notAllowed, regex},
	{`regexp_count(title, 'a') > 0`, notAllowed, regex},
	{`textregexeq(title, 'a')`, notAllowed, regex},
	{`similar_to_escape('a') = ''`, notAllowed, regex},
	{strings.Repeat(`labels[1] BETWEEN 'a' AND 'b' OR `, 4) + `labels[1] BETWEEN 'a' AND 'b'`, filter.KindTooLarge,
		`a filter may refer to labels at most 8 times, counting each copy`},
}

// CaseChain is levels of alternating upper and lower around four
// descriptions concatenated, as in the review's attack.
func CaseChain(levels int) string {
	x := "(description||description||description||description)"
	for i := range levels {
		x = []string{"upper(", "lower("}[i%2] + x + ")"
	}
	return x
}

// ReviewAttack is the review's 649-byte attack: a CASE whose condition
// matches a 128-byte pattern against 40 case mappings of four
// descriptions, yielding a time, tested with op against 19 items.
func ReviewAttack(match, op, item string) string {
	x := "CASE WHEN " + strings.Repeat("upper(", 40) + "(description||description||description||description)" +
		strings.Repeat(")", 40) + " " + match + " '%" + strings.Repeat("a", 125) + "b%' THEN due_time END"
	items := make([]string, 19)
	for i := range items {
		items[i] = item
	}
	return "(" + x + ") " + op + " (" + strings.Join(items, ", ") + ")"
}

// NestedArrayIn is the review's attack: levels of IN whose left side is a
// CASE yielding labels and whose items are arrays, around leaf.
func NestedArrayIn(leaf string, levels, items int) string {
	arrays := make([]string, items)
	for i := range arrays {
		arrays[i] = fmt.Sprintf("ARRAY['%c']", 'a'+i)
	}
	x := leaf
	for range levels {
		x = "(CASE WHEN " + x + " THEN labels END)IN(" + strings.Join(arrays, ",") + ")"
	}
	return x
}

// NestedSimpleCase is levels of CASE x WHEN ..., each with the given
// number of WHEN arms, whose test is the level beneath; Postgres may copy
// a test into each arm.
func NestedSimpleCase(levels, arms int) string {
	x := "priority"
	for range levels {
		var b strings.Builder
		b.WriteString("CASE " + x)
		for i := range arms {
			fmt.Fprintf(&b, " WHEN %d THEN %d", i, i)
		}
		b.WriteString(" END")
		x = b.String()
	}
	return x
}

// NestedScalarIn is levels of IN of scalar constants, each the left side
// of the next; Postgres may copy a left side once per item.
func NestedScalarIn(levels, items int) string {
	numbers := make([]string, items)
	bools := make([]string, items)
	for i := range numbers {
		numbers[i] = fmt.Sprint(i)
		bools[i] = []string{"true", "false"}[i%2]
	}
	x := "priority IN (" + strings.Join(numbers, ", ") + ")"
	for range levels - 1 {
		x = "(" + x + ") IN (" + strings.Join(bools, ", ") + ")"
	}
	return x
}

// JITAttack is the third review's filter: two references to labels and
// GREATEST of refs references to is_overdue, an expression of 125 to 127
// plan nodes in the view, computed once a row behind the fence since
// migration 0011, under BETWEEN, which copies it. With 160, when the
// expression was 60 nodes, it took 10.6 to 18.5 s to compile with JIT,
// before the server turned JIT off for filters.
func JITAttack(refs int) string {
	return `'a'=ANY(labels) OR 'b'=ANY(labels) OR GREATEST(` +
		strings.TrimSuffix(strings.Repeat("is_overdue, ", refs), ", ") + `) BETWEEN false AND true`
}

// OrderingAttack is a filter of the fourth review, with the title and
// description of the task it ran on: under a glibc collation, each took
// from 25 ms to 40 s per task, since glibc's strcoll is quadratic on a
// letter followed by characters it ignores. Rebuilt with COLLATE "C", each
// compares bytes.
type OrderingAttack struct {
	Name, Filter, Title, Description string
}

// OrderingAttacks are the fourth review's four filters.
var OrderingAttacks = []OrderingAttack{
	{"description of ignorables", `description < 'A'`,
		"t", "a" + strings.Repeat("\u200b", 19_999)},
	{"title of ignorables", `title < 'A'`,
		"a" + strings.Repeat("\u200b", 499), ""},
	{"title against 280 constants", `title < ALL(ARRAY[` + strings.TrimSuffix(strings.Repeat(`'A', `, 280), ", ") + `])`,
		"a" + strings.Repeat("\u200b", 499), ""},
	{"description of combining marks against its upper case", `description < upper(description)`,
		"t", "a" + strings.Repeat("\u0301", 19_999)},
}

// OrderingConstructs order text in each way a filter can: a binary
// comparison with text on either side or none, BETWEEN and NOT BETWEEN,
// GREATEST and LEAST, ANY and ALL, over each kind of text operand. Parse
// rebuilds each with COLLATE "C", and internal/store reads the collation
// of each comparison from the plan.
var OrderingConstructs = []string{
	`title < 'A'`,
	`'A' > title`,
	`'a' <= 'b'`,
	`NULL >= title`,
	`title < description`,
	`labels < ARRAY['a']`,
	`labels > '{a}'`,
	`(title || 'x') < 'y'`,
	`coalesce(description, '') > 'a'`,
	`lower(title) < 'a'`,
	`labels[1] < 'a'`,
	`priority::text < '5'`,
	`NULLIF(title, '') < 'a'`,
	`CASE WHEN is_ready THEN title END < 'a'`,
	`CASE WHEN 'a' < 'b' THEN 1 END = 1`,
	`title BETWEEN 'a' AND 'b'`,
	`'m' NOT BETWEEN title AND description`,
	`GREATEST(title, 'a') = 'b'`,
	`LEAST('a', description) <> ''`,
	`GREATEST('a', 'b') = 'b'`,
	`upper(GREATEST(title, 'a')) = 'A'`,
	`GREATEST(GREATEST(title, 'a'), description) < 'z'`,
	`'x' < ANY(labels)`,
	`title >= ALL(ARRAY['a', 'b'])`,
	`title > SOME('{a,b}'::text[])`,
	`(title < 'a') < (title > 'b')`,
	// Every function that yields text, as the left operand.
	`right(title, 3) < 'a'`,
	`left(description, 3) >= 'b'`,
	`substr(title, 2) > 'c'`,
	`substring(title, 1, 2) <= 'd'`,
	`upper(project) < 'E'`,
	`btrim(title) > 'f'`,
	`ltrim(title, 'x') < 'g'`,
	`rtrim(title) < 'h'`,
	`to_char(due_date, 'YYYY') < '2030'`,
}

// ArrayOrdering is a filter that orders an ARRAY[...] of a type that is not
// text, and the SQLSTATE Postgres refuses it with, or "" if it runs.
type ArrayOrdering struct {
	Filter, Code string
}

// ArrayOrderingsNotOfText order, in each way a filter can, an ARRAY[...]
// with an element of a type that is not text (a number, a boolean, a date,
// an interval, or a cast to one), against text, an untyped constant or
// another array. Postgres types an ARRAY[...] by its elements' common
// type, so each is an array of that type, which has no collation: Parse
// leaves it without COLLATE "C", which Postgres refuses on it (42804).
// Postgres then orders it by its element type's comparison, or refuses the
// filter before it reads a row: no operator orders text against an array
// of another type (42883), 'a' is no array of integers (22P02), and
// LEAST(text, integer[]) has no common type (42804). The first is what
// FuzzParse found.
var ArrayOrderingsNotOfText = []ArrayOrdering{
	{`title>(ARRAY[0])`, "42883"},
	{`ARRAY[0] <= title`, "42883"},
	{`description >= ARRAY[0]`, "42883"},
	{`project < ARRAY[0]`, "42883"},
	{`labels > ARRAY[0]`, "42883"},
	{`labels[1] > ARRAY[0]`, "42883"},
	{`lower(title) > ARRAY[1.5]`, "42883"},
	{`(title || 'x') > ARRAY[true]`, "42883"},
	{`priority::text > ARRAY[DATE '2026-01-01']`, "42883"},
	{`NULLIF(title, '') > ARRAY[interval '1 day']`, "42883"},
	{`CASE WHEN is_ready THEN title END > ARRAY['1'::int4]`, "42883"},
	{`COALESCE(title, 'a') > ARRAY[NULL, 0]`, "42883"},
	{`title > ARRAY['a', 0]`, "22P02"},
	{`'a' > ARRAY[0]`, "22P02"},
	{`'{1}' > ARRAY[0]`, ""},
	{`NULL > ARRAY[0]`, ""},
	{`ARRAY[0] < ARRAY[1]`, ""},
	{`ARRAY['a'] > ARRAY[0]`, "42883"},
	{`ARRAY[NULL] > ARRAY[0]`, "42883"},
	{`title > ANY(ARRAY[0])`, "42883"},
	{`'1' > ALL(ARRAY[0])`, ""},
	{`NULL < SOME(ARRAY[0, 1])`, ""},
	{`labels[1] <= ANY(ARRAY[true])`, "42883"},
	{`'a' BETWEEN ARRAY[0] AND ARRAY[1]`, "22P02"},
	{`title NOT BETWEEN ARRAY[0] AND ARRAY[1]`, "42883"},
	{`'{5}' BETWEEN ARRAY[0] AND ARRAY[9]`, ""},
	{`ARRAY[5] BETWEEN '{0}' AND '{9}'`, ""},
	{`ARRAY[5] NOT BETWEEN title AND '{9}'`, "42883"},
	{`GREATEST(ARRAY[0], ARRAY[1]) = ARRAY[1]`, ""},
	{`GREATEST('{1}', ARRAY[0]) IS NULL`, ""},
	{`LEAST(title, ARRAY[0]) IS NULL`, "42804"},
	{`title > COALESCE(ARRAY[0])`, "42883"},
	{`title > CASE WHEN is_ready THEN ARRAY[0] END`, "42883"},
	{`title > NULLIF(ARRAY[0], ARRAY[1])`, "42883"},
	{`title > GREATEST(ARRAY[0], ARRAY[1])`, "42883"},
}

// LongName is a name of the given number of parts, each a quoted
// identifier of 40 letters, the first of a's, the second of b's, and so on.
func LongName(parts int) string {
	names := make([]string, parts)
	for i := range names {
		names[i] = `"` + strings.Repeat(string(rune('a'+i%26)), 40) + `"`
	}
	return strings.Join(names, ".")
}

// LongNames are filters with a 40-part name at each place a message names
// what it refuses, so that a message can be shown to quote one part only.
var LongNames = []Rejection{
	{LongName(40) + ` = 1`, notAllowed, `column names cannot be qualified in a filter`},
	{LongName(40) + `() IS NULL`, notAllowed, `function names cannot be schema-qualified in a filter`},
	{`1 OPERATOR(` + LongName(39) + `.=) 1`, notAllowed, `a filter cannot use OPERATOR(...)`},
	{`1::` + LongName(40) + ` IS NULL`, notAllowed, `cannot cast to a schema-qualified type in a filter`},
}
