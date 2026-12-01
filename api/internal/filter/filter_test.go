package filter_test

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/filter"
	"github.com/eswan18/gray/api/internal/filter/pgparse"
)

// accepted are expressions Parse must accept. Each is also checked for a
// safe, idempotent rebuild.
var accepted = []string{
	// The four expressions of Task 1.
	`due_date < CURRENT_DATE + 7`,
	`'urgent' = ANY(labels)`,
	`title ILIKE '%tax%' AND NOT is_overdue`,
	`CASE WHEN priority = 1 THEN true ELSE false END`,
	// The brief's list.
	filter.DefaultTaskFilter,
	`due_date BETWEEN CURRENT_DATE AND CURRENT_DATE + 7`,
	`labels @> ARRAY['a','b']`,
	`coalesce(description, '') ~* 'tax'`,
	`date_trunc('week', created_at) = date_trunc('week', now())`,
	`priority IN (1, 2)`,
	`labels[1] = 'x'`,
	`(due_date - CURRENT_DATE) < 3`,
	`completed_at::date = CURRENT_DATE`,
	// Ordinary filters that the cost rules of fix round 1 must keep.
	`labels && '{a,b}'::text[]`,
	`title ILIKE '%tax%'`,
	`description ~* 'invoice [0-9]+'`,
	`btrim(title, ' -') = 'x'`,
	`to_char(due_date, 'YYYY-MM') = '2026-12'`,
	`lower(title) || ' ' || coalesce(description, '') = 'x'`,
	`substring(title FROM 1 FOR 3) = 'abc'`,
	`substring(title FROM '^[A-Z]+') = 'ABC'`,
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
	`title ~ '^a' OR title ~* '^b' OR title !~ '^c' OR title !~* '^d'`,
	`title LIKE '` + strings.Repeat("a", 128) + `'`,
	`title ~ '` + strings.Repeat("a", 128) + `'`,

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
	`substring(title FROM 'a.c') = ''`,
	`substring(title, 'a.c') = ''`,
	`left(title, 1) = right(title, -100000)`,
	`position('a' IN title) > strpos(title, 'b')`,
	`"position"(title, 'a') > 0`,
	`starts_with(title, 'a')`,
	`abs(priority) = round(1.5) AND round(1.25, 1) > 1 AND round(priority::numeric, -100) = 0`,
	`ceil(1.2) = floor(2.2)`,
	`array_length(labels, 1) = cardinality(labels)`,
	`array_position(labels, 'a') = 1`,

	// Fix round 2: ordinary filters the new rules must keep.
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

	// Fix round 3: ordinary filters within the work budget, the largest
	// (four case-mapped descriptions matched) at 3.84 of its 4 MB.
	`lower(description) LIKE '%x%'`,
	`lower(description) LIKE '%x%' OR lower(description) LIKE '%y%' OR lower(description) LIKE '%z%' OR lower(description) LIKE '%w%'`,
	`description ILIKE '%invoice%' OR title ILIKE '%invoice%'`,
	`lower(title||' '||description) LIKE '%x%'`,
	`description ~* 'invoice [0-9]+' AND title ~ '^[A-Z]'`,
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
}

// rejection is an expression Parse must refuse, with the kind of error and
// a distinctive part of its message.
type rejection struct {
	input   string
	kind    filter.ErrorKind
	message string
}

const notAllowed = filter.KindNotAllowed

var rejected = []rejection{
	// The brief's table.
	{`id IN (SELECT id FROM gray.tasks)`, notAllowed, `a filter cannot contain a subquery`},
	{`EXISTS (SELECT 1)`, notAllowed, `a filter cannot contain a subquery`},
	{`set_config('app.current_user_id', 'x', true) IS NOT NULL`, notAllowed, `function "set_config" is not allowed in a filter`},
	{`current_setting('app.current_user_id') = 'x'`, notAllowed, `function "current_setting" is not allowed`},
	{`pg_sleep(10) IS NULL`, notAllowed, `function "pg_sleep" is not allowed in a filter`},
	{`pg_catalog.pg_sleep(1) IS NULL`, notAllowed, `function names cannot be schema-qualified in a filter ("pg_sleep")`},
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

	// Fix round 1. The review's attacks: functions whose cost was not
	// linear in a bounded input, with no point at which the statement
	// timeout could stop them.
	{`to_char(created_at, to_char(created_at, to_char(created_at, description))) = ''`, notAllowed, `in to_char, the format must be a string constant of at most 64 bytes`},
	{`btrim(description, left(description, 10000)) = ''`, notAllowed, `in btrim, the characters to trim must be a string constant of at most 16 bytes`},
	{`(description::text[] || description::text[]) && (upper(description)::text[])`, notAllowed, `each side of && must be labels or a constant array`},
	{`ARRAY[description, description]::text = ''`, notAllowed, `a filter cannot cast an array to "text"`},
	{`concat(ARRAY[title]) = ''`, notAllowed, `function "concat" is not allowed`},
	{`title LIKE description`, notAllowed, `the pattern of LIKE must be a string constant of at most 128 bytes`},
	{`description ~ title`, notAllowed, `the pattern of operator "~" must be a string constant of at most 128 bytes`},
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
	{`'^x' ~ ANY (labels)`, notAllowed, `operator "~" cannot be used with ANY or ALL in a filter`},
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
	{`title ~ '` + strings.Repeat("a", 129) + `'`, notAllowed, `the pattern of operator "~" must be a string constant of at most 128 bytes`},
	{`substring(title FROM title) = ''`, notAllowed, `in SUBSTRING, argument 2 must be an integer constant from -100000 to 100000 or a string constant of at most 128 bytes`},
	{`substring(title, description) = ''`, notAllowed, `in substring, argument 2 must be an integer constant`},
	{`substring(title SIMILAR 'a' ESCAPE '#') = ''`, notAllowed, `they match SQL regular expressions`},
	{`substring(title FROM 'a' FOR '#') = ''`, notAllowed, `they match SQL regular expressions`},
	{`substring(title FROM 'a' FOR 3) = ''`, notAllowed, `they match SQL regular expressions`},
	{`substring(title FROM 1 FOR priority) = ''`, notAllowed, `in SUBSTRING, the count must be an integer constant from -100000 to 100000`},
	{`substring(title FOR priority) = 'ab'`, notAllowed, `in SUBSTRING, the count must be an integer constant`},
	{`substring(title, 200000) = ''`, notAllowed, `in substring, argument 2 must be`},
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

	// Fix round 2. IN with arrays, which Postgres cannot turn into one
	// = ANY, so it copies the left operand once per item.
	{nestedArrayIn(`priority = 1`, 1, 4), notAllowed, `the left side of IN (...) cannot be an array in a filter`},
	{nestedArrayIn(`priority = 1`, 12, 4), notAllowed, `the left side of IN (...) cannot be an array in a filter`},
	{nestedArrayIn(`description LIKE '%b'`, 6, 8), notAllowed, `the left side of IN (...) cannot be an array in a filter`},
	{`labels IN ('{a}', '{b}')`, notAllowed, `the left side of IN (...) cannot be an array in a filter`},
	{`COALESCE(labels, '{}') NOT IN ('{a}')`, notAllowed, `the left side of IN (...) cannot be an array`},
	{`title IN ('{a}'::text[], '{b}'::text[])`, notAllowed, `the items of IN (...) cannot be arrays in a filter`},
	{`title IN (ARRAY['a'], ARRAY['b'])`, notAllowed, `the items of IN (...) cannot be arrays in a filter`},
	{`title IN ('a', NULLIF('{b}', ARRAY['c']))`, notAllowed, `the items of IN (...) cannot be arrays in a filter`},
	// Constructs Postgres copies, within the rules but over the budget.
	{nestedSimpleCase(3, 8) + ` = 1`, filter.KindTooLarge, `Postgres would evaluate more than 2000 parts of it`},
	{`(` + nestedSimpleCase(3, 6) + `) BETWEEN 1 AND 2`, filter.KindTooLarge, `Postgres would evaluate more than 2000 parts of it`},
	{nestedScalarIn(6, 8), filter.KindTooLarge, `Postgres would evaluate more than 2000 parts of it`},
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

	// Fix round 3. The review's attack: a costly left side of IN with
	// interval items, which have no common type with a time, so Postgres
	// copies the left side once per item.
	{reviewAttack("LIKE", "IN", "'1h'::interval"), notAllowed, `the items of IN (...) cannot be intervals in a filter`},
	{reviewAttack("ILIKE", "IN", "'1h'::interval"), notAllowed, `the items of IN (...) cannot be intervals in a filter`},
	{reviewAttack("LIKE", "NOT IN", "'1h'::interval"), notAllowed, `the items of IN (...) cannot be intervals in a filter`},
	// The same with items Postgres builds into one = ANY: the 40 case
	// mappings alone are over the work budget.
	{reviewAttack("LIKE", "IN", "'09:00'"), filter.KindTooLarge, `the filter would do too much work on long text`},
	{`due_time IN (interval '1 hour', interval '2 hours')`, notAllowed, `the items of IN (...) cannot be intervals in a filter`},
	{`due_time IN (TIME '09:00', DATE '2026-01-01')`, notAllowed, `IN (...) on a time or an interval needs items of the same type`},
	{`due_time IN (CURRENT_TIME, TIME '09:00')`, notAllowed, `IN (...) on a time or an interval needs items of the same type`},
	{`priority IN (upper('1')::int4, 2)`, notAllowed, `the items of IN (...) must be constants`},
	{`priority IN (1 + 1, 2)`, notAllowed, `the items of IN (...) must be constants`},
	{`due_date IN (CURRENT_DATE + priority)`, notAllowed, `the items of IN (...) must be constants`},
	// The review's 39-deep case-mapping chain, alone and doubled by
	// BETWEEN.
	{caseChain(39) + ` LIKE 'x'`, filter.KindTooLarge, `the filter would do too much work on long text`},
	{`CASE WHEN ` + caseChain(39) + ` ILIKE '%p%' THEN 1 ELSE 1 END BETWEEN 0 AND 2`, filter.KindTooLarge, `too much work on long text`},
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
	{`title SIMILAR TO 'a%'`, notAllowed, `SIMILAR TO is not allowed in a filter`},
	{`title NOT SIMILAR TO 'a%'`, notAllowed, `SIMILAR TO is not allowed in a filter`},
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
}

// caseChain is levels of alternating upper and lower around four
// descriptions concatenated, as in the review's attack.
func caseChain(levels int) string {
	x := "(description||description||description||description)"
	for i := range levels {
		x = []string{"upper(", "lower("}[i%2] + x + ")"
	}
	return x
}

// reviewAttack is the review's 649-byte attack: a CASE whose condition
// matches a 128-byte pattern against 40 case mappings of four
// descriptions, yielding a time, tested with op against 19 items.
func reviewAttack(match, op, item string) string {
	x := "CASE WHEN " + strings.Repeat("upper(", 40) + "(description||description||description||description)" +
		strings.Repeat(")", 40) + " " + match + " '%" + strings.Repeat("a", 125) + "b%' THEN due_time END"
	items := make([]string, 19)
	for i := range items {
		items[i] = item
	}
	return "(" + x + ") " + op + " (" + strings.Join(items, ", ") + ")"
}

// nestedArrayIn is the review's attack: levels of IN whose left side is a
// CASE yielding labels and whose items are arrays, around leaf.
func nestedArrayIn(leaf string, levels, items int) string {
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

// nestedSimpleCase is levels of CASE x WHEN ..., each with the given
// number of WHEN arms, whose test is the level beneath; Postgres may copy
// a test into each arm.
func nestedSimpleCase(levels, arms int) string {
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

// nestedScalarIn is levels of IN of scalar constants, each the left side
// of the next; Postgres may copy a left side once per item.
func nestedScalarIn(levels, items int) string {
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

// longName is a name of the given number of parts, each a quoted
// identifier of 40 letters, the first of a's, the second of b's, and so on.
func longName(parts int) string {
	names := make([]string, parts)
	for i := range names {
		names[i] = `"` + strings.Repeat(string(rune('a'+i%26)), 40) + `"`
	}
	return strings.Join(names, ".")
}

// longNames are filters with a 40-part name at each place a message names
// what it refuses, so that a message can be shown to quote one part only.
var longNames = []rejection{
	{longName(40) + ` = 1`, notAllowed, `column names cannot be qualified in a filter`},
	{longName(40) + `() IS NULL`, notAllowed, `function names cannot be schema-qualified in a filter`},
	{`1 OPERATOR(` + longName(39) + `.=) 1`, notAllowed, `a filter cannot use OPERATOR(...)`},
	{`1::` + longName(40) + ` IS NULL`, notAllowed, `cannot cast to a schema-qualified type in a filter`},
}

// requireError checks that err is a *filter.Error of the given kind and
// returns it.
func requireError(t *testing.T, err error, kind filter.ErrorKind) *filter.Error {
	t.Helper()
	require.Error(t, err)
	var fe *filter.Error
	require.True(t, errors.As(err, &fe), "want a *filter.Error, got %T: %v", err, err)
	assert.Equal(t, kind, fe.Kind, "message: %s", fe.Message)
	return fe
}

func TestParseAccepts(t *testing.T) {
	for _, input := range accepted {
		t.Run(input, func(t *testing.T) {
			e, err := filter.Parse(input)
			require.NoError(t, err)
			sql := e.SQL()
			require.NotEmpty(t, sql)
			requireSafeSQL(t, sql)
			// Rebuilding is idempotent: the rebuilt text is accepted and
			// rebuilds to itself.
			again, err := filter.Parse(sql)
			require.NoError(t, err, "SQL() is %q", sql)
			assert.Equal(t, sql, again.SQL())
		})
	}
}

func TestParseRejects(t *testing.T) {
	for _, r := range rejected {
		name := r.input
		if len(name) > 80 {
			name = name[:80]
		}
		t.Run(name, func(t *testing.T) {
			e, err := filter.Parse(r.input)
			fe := requireError(t, err, r.kind)
			assert.Contains(t, fe.Message, r.message)
			assert.Contains(t, err.Error(), fe.Message)
			assert.Empty(t, e.SQL())
		})
	}
}

// The SQL is rebuilt from the tree: comments, spacing, case, quoting and
// the user's spelling of names and casts are not echoed.
func TestSQLIsRebuilt(t *testing.T) {
	for input, want := range map[string]string{
		"TITLE   =   'x' -- comment":                      `title = 'x'`,
		`"title" = 'x' /* c */ AND true`:                  `title = 'x' AND true`,
		`title != 'x'`:                                    `title <> 'x'`,
		`CAST(priority AS integer) = 1`:                   `priority::int = 1`,
		`created_at::timestamp without time zone = now()`: `created_at::timestamp = now()`,
		`trim(title) = 'x'`:                               `TRIM (BOTH  FROM title) = 'x'`,
		`trim(title, 'x') = ''`:                           `TRIM (BOTH 'x' FROM title) = ''`,
		`extract(year FROM due_date) = 2026`:              `extract ('year' FROM due_date) = 2026`,
		`position('a' IN title) > 0`:                      `POSITION('a' IN title) > 0`,
		`substring(title, 1, 3) = ''`:                     `"substring"(title, 1, 3) = ''`,
		`interval '2 days' > age(due_date)`:               `'2 days'::interval > age(due_date)`,
		`priority = 0x1F`:                                 `priority = 31`,
		`title = $$it's$$`:                                `title = 'it''s'`,
		`title = 'a\b'`:                                   `title = E'a\\b'`,
		`true) OR (false`:                                 `true OR false`,
	} {
		t.Run(input, func(t *testing.T) {
			e, err := filter.Parse(input)
			require.NoError(t, err)
			assert.Equal(t, want, e.SQL())
		})
	}
}

// requireSafeSQL checks that sql is safe to place inside
// "SELECT id FROM api.tasks WHERE (" ... ")" with search_path set to
// "pg_catalog, pg_temp".
func requireSafeSQL(t *testing.T, sql string) {
	t.Helper()
	assert.Empty(t, sqlProblems(sql), "SQL %q", sql)
}

// sqlProblems lists what makes sql unsafe to embed: outside its string
// literals and quoted identifiers, a comment, a statement separator, a
// parameter or dollar quote, a backslash, unbalanced parentheses, or a name
// qualified by a schema other than pg_catalog.
func sqlProblems(sql string) []string {
	code, ok := stripLiterals(sql)
	if !ok {
		return []string{"unterminated literal or identifier"}
	}
	var problems []string
	for _, bad := range []string{"--", "/*", "*/", ";", "$", `\`} {
		if strings.Contains(code, bad) {
			problems = append(problems, "contains "+bad)
		}
	}
	depth := 0
	for _, r := range code {
		switch r {
		case '(':
			depth++
		case ')':
			depth--
		}
		if depth < 0 {
			break
		}
	}
	if depth != 0 {
		problems = append(problems, "unbalanced parentheses")
	}
	for _, m := range qualifier.FindAllStringSubmatch(code, -1) {
		if m[1] != "pg_catalog" {
			problems = append(problems, "qualified by "+m[1])
		}
	}
	return problems
}

// qualifier finds a name followed by a dot and another name: a qualified
// name. stripLiterals has replaced each quoted identifier by I.
var qualifier = regexp.MustCompile(`([A-Za-z_][A-Za-z0-9_$]*|I)\s*\.\s*[A-Za-z_"I]`)

// stripLiterals replaces each string literal in sql with L and each quoted
// identifier with I, so what remains is the SQL's code. It reports false
// for an unterminated literal or identifier.
func stripLiterals(sql string) (string, bool) {
	var b strings.Builder
	for i := 0; i < len(sql); {
		c := sql[i]
		switch c {
		case '\'', '"':
			// An E'' literal treats backslash as an escape.
			escapes := c == '\'' && i > 0 && (sql[i-1] == 'E' || sql[i-1] == 'e') &&
				(i == 1 || !isIdentChar(sql[i-2]))
			if escapes {
				s := b.String()
				b.Reset()
				b.WriteString(s[:len(s)-1])
			}
			j := i + 1
			for ; j < len(sql); j++ {
				if escapes && sql[j] == '\\' {
					j++
					continue
				}
				if sql[j] == c {
					if j+1 < len(sql) && sql[j+1] == c {
						j++
						continue
					}
					break
				}
			}
			if j >= len(sql) {
				return "", false
			}
			if c == '\'' {
				b.WriteByte('L')
			} else {
				b.WriteByte('I')
			}
			i = j + 1
		default:
			b.WriteByte(c)
			i++
		}
	}
	return b.String(), true
}

func isIdentChar(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}

// The safety check itself finds what it must.
func TestSQLProblemsFindsUnsafeSQL(t *testing.T) {
	for _, sql := range []string{
		`title = 'x' -- c`,
		`title = 'x' /* c */`,
		`true; SELECT 1`,
		`(title = 'x'`,
		`title = 'x')`,
		`) OR (`,
		`gray.f(1)`,
		`"gray".f(1)`,
		`api . tasks.title = 'x'`,
		`x = $1`,
		`x = $$a$$`,
		`title = 'x`,
		`title = E'x\'`,
		`"title = 'x'`,
	} {
		assert.NotEmpty(t, sqlProblems(sql), "%q", sql)
	}
	for _, sql := range []string{
		`title = '-- /* ; $ \ ) ('`,
		`title = E'it\'s -- \\'`,
		`"a "" ; -- (" = 'x'`,
		`pg_catalog.like_escape('a', 'b') = 'x'`,
		`x = 1.5 AND 'a.b' = title`,
	} {
		assert.Empty(t, sqlProblems(sql), "%q", sql)
	}
}

func TestColumns(t *testing.T) {
	assert.Equal(t, []string{"id", "title", "description", "project", "labels", "priority",
		"due_date", "due_time", "is_overdue", "is_ready", "is_recurring",
		"completed_at", "created_at", "updated_at"}, filter.Columns)
	assert.Equal(t, "is_ready AND completed_at IS NULL", filter.DefaultTaskFilter)
}

// positionCase is an input Parse refuses, with the position its error
// must give.
type positionCase struct {
	input    string
	position int
}

// positions are the positions Parse's errors give: the 1-based character
// position in the input of the construct refused, or of the first thing
// inside it that has one, or 0.
var positions = []positionCase{
	{`due_date <`, 11},
	{`due_date < < 1`, 12},
	{`pg_sleep(1) IS NULL`, 1},
	{`title = 'x' AND pg_sleep(1) IS NULL`, 17},
	// Multibyte characters before the refused construct: positions count
	// characters, not bytes.
	{`'é' = title AND pg_sleep(1) IS NULL`, 17},
	{`'日本' = title AND pg_sleep(1) IS NULL`, 18},
	{`'😀' = title AND nope = 1`, 17},
	{`secret_column = 1`, 1},
	{`title = 'x' OR secret_column = 1`, 16},
	{`priority ^ 2 = 4`, 10},
	{`title::regclass IS NULL`, 8},
	{`title = 'x' AND CURRENT_USER = 'x'`, 17},
	{`title = $1`, 9},
	{`title = 'x' AND EXISTS (SELECT 1)`, 17},
	{`title = 'x' AND count(*) > 1`, 17},
	{`title = 'x' AND B'1' = B'1'`, 17},
	{`title = 'x' AND tasks.title = 'x'`, 17},
	{`created_at AT TIME ZONE 'UTC' > now()`, 12},
	// The argument or operand at fault, not the call or operator.
	{`to_char(due_date, title) = ''`, 19},
	{`title LIKE description`, 12},
	{`labels[priority] = 'x'`, 8},
	{`description || description || description || description || description = ''`, 61},
	// A subscript has no location of its own, so the first thing inside it
	// that has one gives the position.
	{`title = 'x' AND (title).x = 1`, 18},
	{`(ARRAY['a'])[1] = 'a'`, 2},
	// The parser gives AT LOCAL's call no location, so its operand gives
	// the position.
	{`created_at AT LOCAL > now()`, 1},
	// Limits on the whole filter have no one position.
	{strings.Repeat("NOT ", 60) + "true", 0},
	{strings.Repeat("x", 2001), 0},
}

func TestErrorPositions(t *testing.T) {
	for _, tc := range positions {
		t.Run(tc.input[:min(len(tc.input), 60)], func(t *testing.T) {
			_, err := filter.Parse(tc.input)
			require.Error(t, err)
			var fe *filter.Error
			require.True(t, errors.As(err, &fe))
			assert.Equal(t, tc.position, fe.Position, "message: %s", fe.Message)
			if tc.position > 0 {
				assert.Contains(t, err.Error(), "at character")
			}
		})
	}
}

// A message names the refused construct and never quotes the rest of the
// input.
func TestMessagesDoNotEchoInput(t *testing.T) {
	const secret = "a confidential string"
	for _, input := range []string{
		`title = '` + secret + `' AND pg_sleep(1) IS NULL`,
		`title = '` + secret + `' AND nope = 1`,
		`title = '` + secret + `' AND (SELECT 1) = 1`,
		`title = '` + secret + `' AND title::regclass IS NULL`,
		`title = '` + secret + `' AND`,
		`title = '` + secret + `' AND 't'::boolean`,
	} {
		_, err := filter.Parse(input)
		require.Error(t, err)
		assert.NotContains(t, err.Error(), secret)
		assert.NotContains(t, err.Error(), "confidential")
	}
	// Every refusal in every table is short.
	var inputs []string
	for _, r := range slices.Concat(rejected, longNames) {
		inputs = append(inputs, r.input)
	}
	for _, p := range positions {
		inputs = append(inputs, p.input)
	}
	for _, input := range inputs {
		_, err := filter.Parse(input)
		require.Error(t, err)
		assert.LessOrEqual(t, len(err.Error()), 300, "%q gives %q", input, err)
	}
	// A message about a name of many parts quotes the last part only, and
	// at most 63 bytes of it.
	last := strings.Repeat("n", 40) // the 40th part of longName(40)
	for _, r := range longNames {
		t.Run(r.message, func(t *testing.T) {
			_, err := filter.Parse(r.input)
			fe := requireError(t, err, r.kind)
			assert.Contains(t, fe.Message, r.message)
			assert.NotContains(t, fe.Message, strings.Repeat("a", 40), "quotes the first part")
			assert.NotContains(t, fe.Message, strings.Repeat("b", 40), "quotes the second part")
			assert.LessOrEqual(t, len(fe.Message), 120)
			if !strings.Contains(r.input, "OPERATOR") {
				assert.Contains(t, fe.Message, `"`+last+`"`)
			}
		})
	}
}

func TestLimits(t *testing.T) {
	t.Run("size", func(t *testing.T) {
		quoted := func(n int) string { return `title = '` + strings.Repeat("x", n) + `'` }
		_, err := filter.Parse(quoted(pgparse.MaxInputBytes - 10))
		require.NoError(t, err, "exactly %d bytes", pgparse.MaxInputBytes)
		_, err = filter.Parse(quoted(pgparse.MaxInputBytes - 9))
		fe := requireError(t, err, filter.KindTooLarge)
		assert.Equal(t, "the filter is longer than 2000 bytes", fe.Message)
		// The limit is in bytes, not characters.
		_, err = filter.Parse(`title = '` + strings.Repeat("é", 996) + `'`)
		requireError(t, err, filter.KindTooLarge)
	})
	t.Run("depth", func(t *testing.T) {
		// Each NOT is one level, and true one more.
		nots := func(n int) string {
			return strings.Repeat("(", 60) + strings.Repeat("NOT ", n) + "true" + strings.Repeat(")", 60)
		}
		_, err := filter.Parse(nots(filter.MaxDepth - 1))
		require.NoError(t, err, "depth %d", filter.MaxDepth)
		_, err = filter.Parse(nots(filter.MaxDepth))
		fe := requireError(t, err, filter.KindTooLarge)
		assert.Equal(t, "the filter is nested more than 50 levels deep", fe.Message)
		assert.Zero(t, fe.Position)
	})
	t.Run("nodes", func(t *testing.T) {
		// priority IN (...) is 5 nodes (A_Expr, its operator name,
		// ColumnRef, its name, List) and one per item.
		in := func(items int) string {
			return "priority IN (" + strings.Repeat("1,", items-1) + "1)"
		}
		_, err := filter.Parse(in(filter.MaxNodes - 5))
		require.NoError(t, err, "%d nodes", filter.MaxNodes)
		_, err = filter.Parse(in(filter.MaxNodes - 4))
		fe := requireError(t, err, filter.KindTooLarge)
		assert.Equal(t, "the filter has more than 500 parts", fe.Message)
	})
	t.Run("references to the long text columns", func(t *testing.T) {
		refs := func(column string, n int) string {
			return strings.Repeat(column+" = 'x' OR ", n-1) + column + " = 'x'"
		}
		for column, limit := range map[string]int{
			"description": filter.MaxDescriptionRefs,
			"title":       filter.MaxTitleRefs,
			"labels":      filter.MaxLabelsRefs,
			"project":     filter.MaxProjectRefs,
		} {
			_, err := filter.Parse(refs(column, limit))
			require.NoError(t, err, "%d references to %s", limit, column)
			_, err = filter.Parse(refs(column, limit+1))
			fe := requireError(t, err, filter.KindTooLarge)
			assert.Equal(t, fmt.Sprintf("a filter may refer to %s at most %d times", column, limit), fe.Message)
			assert.NotZero(t, fe.Position)
		}
		// Other columns have no limit.
		_, err := filter.Parse(refs("priority", 30))
		require.NoError(t, err)
	})
	t.Run("rebuilt size", func(t *testing.T) {
		// Each backslash is doubled in the rebuilt E'' literal, so the
		// rebuilt text would be longer than any input may be.
		input := `title = '` + strings.Repeat(`\`, 1500) + `'`
		require.LessOrEqual(t, len(input), pgparse.MaxInputBytes)
		_, err := filter.Parse(input)
		fe := requireError(t, err, filter.KindTooLarge)
		assert.Contains(t, fe.Message, "longer than 2000 bytes once rebuilt")
		_, err = filter.Parse(`title = '` + strings.Repeat(`\`, 900) + `'`)
		require.NoError(t, err)
	})
}

// A syntax error's message comes from Postgres, without the text pgparse
// wraps the input in.
func TestSyntaxErrors(t *testing.T) {
	_, err := filter.Parse(`due_date <`)
	fe := requireError(t, err, filter.KindSyntax)
	assert.Equal(t, "syntax error at end of input", fe.Message)
	assert.Equal(t, 11, fe.Position)
	assert.Equal(t, "syntax error at end of input (at character 11)", err.Error())

	_, err = filter.Parse(`title = 'x' ANDD true`)
	fe = requireError(t, err, filter.KindSyntax)
	assert.Equal(t, utf8.RuneCountInString(`title = 'x' `)+1, fe.Position)
}

func TestErrorWithoutPosition(t *testing.T) {
	e := &filter.Error{Kind: filter.KindTooLarge, Message: "m"}
	assert.Equal(t, "m", e.Error())
	e.Position = 3
	assert.Equal(t, "m (at character 3)", e.Error())
}
