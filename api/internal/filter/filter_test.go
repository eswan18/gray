package filter_test

import (
	"errors"
	"regexp"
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
	`priority NOT BETWEEN 2 AND 4`,
	`project IS DISTINCT FROM 'Inbox'`,
	`project IS NOT DISTINCT FROM NULL`,
	// Arrays: literals, subscripts, ANY and ALL.
	`labels <@ ARRAY['a'] AND labels && ARRAY['x']`,
	`(ARRAY['a', 'b'])[1] = 'a'`,
	`labels[1] = labels[2]`,
	`labels[priority + 1] = 'x'`,
	`ARRAY[ARRAY[1, 2], ARRAY[3, 4]] IS NOT NULL`,
	`ARRAY[]::text[] = labels`,
	`'a' = ALL(labels)`,
	`'a' = SOME(labels)`,
	`'a' <> ALL(labels)`,
	`priority < ANY(ARRAY[1, 2])`,
	`'a%' LIKE ANY(labels)`,
	`'^a' ~ ANY(labels)`,

	// Operators.
	`title = 'x' OR title <> 'x' OR title != 'x'`,
	`priority < 1 OR priority <= 1 OR priority > 1 OR priority >= 1`,
	`priority * 2 + 1 - 3 / 1 % 2 > 0`,
	`-priority < 0 AND +priority > 0 AND - - priority > 0`,
	`title || 'x' = 'yx'`,
	`labels || ARRAY['x'] = labels`,
	`title LIKE 'a%' OR title NOT LIKE 'b%'`,
	`title ILIKE 'c%' OR title NOT ILIKE 'd%'`,
	`title ~~ 'a%' OR title ~~* 'a%' OR title !~~ 'a%' OR title !~~* 'a%'`,
	`title ~ '^a' OR title ~* '^b' OR title !~ '^c' OR title !~* '^d'`,
	`title OPERATOR(=) 'x'`,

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
	`CAST(priority AS integer) = 1`,
	`priority::bigint = priority::int8`,
	`priority::numeric > 0.5`,
	`priority::decimal > 0.5`,
	`'yes'::boolean`,
	`'yes'::bool`,
	`'{a}'::text[] = labels`,
	`labels::text ARRAY = labels`,
	`date '2026-01-01' < due_date`,
	`timestamp '2026-01-01' < created_at`,
	`timestamptz '2026-01-01' < created_at`,
	`created_at::"timestamp" < now()`,

	// Date keywords, with and without a precision.
	`due_date = CURRENT_DATE`,
	`due_time > CURRENT_TIME AND due_time > CURRENT_TIME(3)`,
	`created_at < CURRENT_TIMESTAMP AND created_at < CURRENT_TIMESTAMP(0)`,
	`due_time > LOCALTIME AND due_time > LOCALTIME(2)`,
	`created_at < LOCALTIMESTAMP AND created_at < LOCALTIMESTAMP(2)`,

	// Constants.
	`priority = 0x1F OR priority = 0o17 OR priority = 0b101 OR priority = 1_000`,
	`priority = 99999999999999999999 OR priority = 1.5e3 OR priority = .5 OR priority = -1`,
	`E'a\nb' <> title AND U&'\0041' <> title AND $$it's$$ <> title AND $t$x$t$ <> title`,
	`title = '-- not a comment' OR title = '/* nor this */' OR title = ')'`,
	`title = 'a\b'`,
	`is_ready = true AND is_overdue = false AND NULL IS NULL`,

	// Every allowed function.
	`now() > created_at`,
	`date_trunc('day', due_date) = date_trunc('day', now())`,
	`date_part('dow', due_date) = 1`,
	`extract(year FROM due_date) = 2026`,
	`"extract"('year', due_date) = 2026`,
	`age(due_date) < interval '7 days'`,
	`make_date(2026, 1, 1) < due_date`,
	`make_interval(0, 0, 0, 3) > interval '1 day'`,
	`to_char(due_date, 'YYYY') = '2026'`,
	`lower(title) = upper(title)`,
	`length(title) > char_length(title)`,
	`btrim(title) = ltrim(title) AND rtrim(title) = ''`,
	`trim(title) = 'x'`,
	`trim(title, 'x') = ''`,
	`trim(both 'x' FROM title) = ''`,
	`trim(leading 'x' FROM title) = ''`,
	`trim(trailing FROM title) = ''`,
	`substring(title FROM 1 FOR 3) = substr(title, 1, 3)`,
	`substring(title, 1, 3) = ''`,
	`substring(title FROM 'a.c') = ''`,
	`substring(title SIMILAR 'a' ESCAPE '#') = ''`,
	`left(title, 1) = right(title, 1)`,
	`position('a' IN title) > strpos(title, 'b')`,
	`"position"(title, 'a') > 0`,
	`concat(title, 'x', priority) <> ''`,
	`starts_with(title, 'a')`,
	`abs(priority) = round(1.5) AND round(1.25, 1) > 1`,
	`ceil(1.2) = floor(2.2)`,
	`array_length(labels, 1) = cardinality(labels)`,
	`array_position(labels, 'a') = 1`,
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
	{`pg_catalog.pg_sleep(1) IS NULL`, notAllowed, `function names cannot be schema-qualified in a filter ("pg_catalog.pg_sleep")`},
	{`repeat('x', 1000000000) = ''`, notAllowed, `function "repeat" is not allowed`},
	{`lpad('x', 1000000000) = ''`, notAllowed, `function "lpad" is not allowed`},
	{`rpad('x', 1000000000) = ''`, notAllowed, `function "rpad" is not allowed`},
	{`replace(title, 'a', 'bb') = ''`, notAllowed, `function "replace" is not allowed`},
	{`generate_series(1, 10) = 1`, notAllowed, `function "generate_series" is not allowed`},
	{`tasks.title = 'x'`, notAllowed, `a column name cannot be qualified ("tasks.title")`},
	{`api.tasks.title = 'x'`, notAllowed, `a column name cannot be qualified ("api.tasks.title")`},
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
	{`title OPERATOR(pg_catalog.=) 'x'`, notAllowed, `operator "pg_catalog.=" cannot be schema-qualified in a filter`},
	{strings.Repeat("true AND ", 223)[:2001], filter.KindTooLarge, `the filter is longer than 2000 bytes`},
	{strings.Repeat("(", 60) + strings.Repeat("NOT ", 51) + "true" + strings.Repeat(")", 60), filter.KindTooLarge, `the filter is nested more than 50 levels deep`},
	{`due_date <`, filter.KindSyntax, `syntax error at end of input`},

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
	{`"pg_catalog"."set_config"('a','b',true) IS NULL`, notAllowed, `schema-qualified in a filter ("pg_catalog.set_config")`},
	{`U&"set\005fconfig"('a','b',true) IS NULL`, notAllowed, `function "set_config"`},
	{`set_config /* x */ ('a','b',true) IS NULL`, notAllowed, `function "set_config"`},
	{"set_config\n\t('a','b',true) IS NULL", notAllowed, `function "set_config"`},
	{`pg_catalog /* x */ . set_config('a','b',true) IS NULL`, notAllowed, `schema-qualified`},
	{`'set_config'::regproc IS NULL`, notAllowed, `cannot cast to "regproc"`},
	{`'pg_sleep'::regproc::oid > 0`, notAllowed, `cannot cast to "oid"`},
	{`pg_catalog.int4pl(1,1) = 2`, notAllowed, `schema-qualified in a filter ("pg_catalog.int4pl")`},
	{`int4pl(1,1) = 2`, notAllowed, `function "int4pl"`},
	{`textcat(title, 'x') = 'y'`, notAllowed, `function "textcat"`},
	{`now = 1`, notAllowed, `column "now" does not exist`},
	{`title() = 'x'`, notAllowed, `function "title"`},
	{`"title"('x') IS NULL`, notAllowed, `function "title"`},
	{`"Title" = 'x'`, notAllowed, `column "Title" does not exist`},
	{`"LOWER"(title) = 'x'`, notAllowed, `function "LOWER"`},
	{`"trim"(title) = 'x'`, notAllowed, `function "trim"`},
	{`pg_catalog.lower(title) = 'x'`, notAllowed, `schema-qualified in a filter ("pg_catalog.lower")`},
	{`pg_catalog.btrim(title) = 'x'`, notAllowed, `schema-qualified in a filter ("pg_catalog.btrim")`},
	{`pg_catalog.extract('year', due_date) = 1`, notAllowed, `schema-qualified in a filter ("pg_catalog.extract")`},
	{`gray.current_user_id() IS NULL`, notAllowed, `schema-qualified in a filter ("gray.current_user_id")`},
	{`TREAT(title AS text) = 'x'`, notAllowed, `schema-qualified in a filter ("pg_catalog.text")`},

	// Columns: qualified, whole-row, star and system columns.
	{`tasks IS NULL`, notAllowed, `column "tasks" does not exist`},
	{`tasks.* IS NULL`, notAllowed, `a filter cannot use "tasks.*"; name a column`},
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
	{`title::pg_catalog.text = 'x'`, notAllowed, `cannot cast to "pg_catalog.text"`},
	{`due_date::pg_catalog.date = CURRENT_DATE`, notAllowed, `cannot cast to "pg_catalog.date"`},
	{`title::pg_catalog.regclass IS NULL`, notAllowed, `cannot cast to "pg_catalog.regclass"`},
	{`title::gray.users IS NULL`, notAllowed, `cannot cast to "gray.users"`},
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
	{`OPERATOR(pg_catalog.-) priority = 1`, notAllowed, `operator "pg_catalog.-" cannot be schema-qualified`},
	{`priority OPERATOR(pg_catalog.+) 1 = 2`, notAllowed, `operator "pg_catalog.+" cannot be schema-qualified`},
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
		`title OPERATOR(=) 'x'`:                           `title = 'x'`,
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

// Position is the 1-based character position in the input of the
// construct refused, or 0.
func TestErrorPositions(t *testing.T) {
	for _, tc := range []struct {
		input    string
		position int
	}{
		{`due_date <`, 11},
		{`due_date < < 1`, 12},
		{`pg_sleep(1) IS NULL`, 1},
		{`title = 'x' AND pg_sleep(1) IS NULL`, 17},
		// Multibyte characters before the refused construct: positions
		// count characters, not bytes.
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
		// No location in the tree: the parser gives AT LOCAL's call none.
		{`created_at AT LOCAL > now()`, 0},
		// Limits have no one position.
		{strings.Repeat("NOT ", 60) + "true", 0},
		{strings.Repeat("x", 2001), 0},
	} {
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
	for _, r := range rejected {
		_, err := filter.Parse(r.input)
		require.Error(t, err)
		assert.LessOrEqual(t, len(err.Error()), 300, "%q gives %q", r.input, err)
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
