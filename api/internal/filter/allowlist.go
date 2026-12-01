package filter

// This file is the allowlist, as data, apart from the code that walks the
// tree (filter.go), so that it can be audited on its own. A filter may
// contain only what is listed here; anything else is refused, including
// what a later version of the parser adds. The authority for the list is
// section 9.2 of the server design, narrowed by the rule below.
//
// What may be listed. The expression runs as the user, so nothing here may
// have a side effect or read anything but its arguments and the
// transaction's clock. And Postgres checks for the statement timeout only
// between rows and at a few points inside some functions, not inside most
// function calls, so a call that runs for minutes cannot be cancelled. So
// every function and operator listed must cost time and memory linear in
// its input and return no more than a small constant multiple of it, or
// else take the argument that would make it costly as a constant of
// bounded size. Each entry below says which. The limits at the top bound
// the input itself.
//
// Names are as the parser gives them, which is not always as the user
// writes them: the parser folds unquoted names to lower case, spells
// keyword types and SQL-syntax functions with their internal pg_catalog
// names, and writes LIKE as ~~.

const (
	// MaxDescriptionRefs and MaxTitleRefs are how many times a filter may
	// name the two long text columns, description (up to 20,000
	// characters) and title (up to 500). Every string a filter computes
	// is built from these, the labels, and its own constants, so these
	// bound the input of every function in it.
	MaxDescriptionRefs = 4
	MaxTitleRefs       = 8

	// maxFormatBytes bounds to_char's format, which sets the length of
	// its result.
	maxFormatBytes = 64
	// maxTrimBytes bounds the characters btrim, ltrim and rtrim remove,
	// which they compare with every character of the string.
	maxTrimBytes = 16
	// maxPatternBytes bounds a LIKE or regular-expression pattern and the
	// text position and strpos look for. Matching m bytes against n
	// costs up to n times m, and LIKE cannot be cancelled while it runs:
	// measured on Postgres 18 against 80,000 characters, a 1,900-byte
	// pattern took 100 ms for LIKE and 650 ms to compile as a regular
	// expression, and a 256-byte one 18 ms and 2 ms.
	maxPatternBytes = 256
	// maxCount bounds the counts and positions of left, right, substr and
	// substring.
	maxCount = 100_000
	// maxIntervalPart bounds each argument of make_interval.
	maxIntervalPart = 1_000_000
	// maxRoundPlaces bounds round's number of decimal places.
	maxRoundPlaces = 100
	// maxKeywordPrecision is the largest precision a date keyword takes,
	// as in CURRENT_TIMESTAMP(6).
	maxKeywordPrecision = 6
)

// Columns are the column names of api.tasks, in order. A filter may name
// these columns, unqualified, and no others: not a system column such as
// ctid, and not the row itself.
var Columns = []string{"id", "title", "description", "project", "labels", "priority",
	"due_date", "due_time", "is_overdue", "is_ready", "is_recurring",
	"completed_at", "created_at", "updated_at"}

var columns = setOf(Columns...)

// columnRefLimits are the columns a filter may name only a few times.
var columnRefLimits = map[string]int{
	"description": MaxDescriptionRefs,
	"title":       MaxTitleRefs,
}

// labelsColumn is the one column that is an array. An array is the one
// value whose operations can be quadratic, so where an operator or
// function takes an array, it must be this column or a constant array
// from the filter's own text.
const labelsColumn = "labels"

// exprKinds are the kinds of node that may stand as an expression. Each
// computes a value from its children alone. Every other kind is refused,
// among them SubLink (a subquery, which could read any relation), ParamRef,
// RowExpr, CollateClause, NamedArgExpr, GroupingFunc, the XML and JSON
// nodes, and SetToDefault.
var exprKinds = setOf(
	"A_Const",          // a constant
	"ColumnRef",        // a column of api.tasks
	"A_Expr",           // an operator, IN, BETWEEN, LIKE, NULLIF, ANY, ...
	"BoolExpr",         // AND, OR, NOT
	"NullTest",         // IS [NOT] NULL
	"BooleanTest",      // IS [NOT] TRUE, IS [NOT] FALSE
	"CaseExpr",         // CASE
	"CoalesceExpr",     // COALESCE
	"MinMaxExpr",       // GREATEST, LEAST
	"A_ArrayExpr",      // ARRAY[...] of constants
	"A_Indirection",    // a subscript, labels[1]
	"TypeCast",         // x::type, CAST(x AS type), type 'literal'
	"FuncCall",         // a function on the list below
	"SQLValueFunction", // CURRENT_DATE and the other date keywords
)

// nodeFields lists, for each kind of node a filter may contain, the fields
// of its message that may be set. A field not listed, set to anything but
// its zero value, is refused: the parser never sets most of them (xpr,
// casetype, argisrow), and the rest change what the node means (a
// FuncCall's over, agg_filter, agg_order, agg_star, agg_distinct,
// agg_within_group and func_variadic; an A_Const's bsval; an A_Indices's
// is_slice and lidx). The last five kinds are parts that appear only
// inside one of the others.
var nodeFields = map[string][]string{
	"A_Const":          {"ival", "fval", "boolval", "sval", "isnull", "location"},
	"ColumnRef":        {"fields", "location"},
	"A_Expr":           {"kind", "name", "lexpr", "rexpr", "location"},
	"BoolExpr":         {"boolop", "args", "location"},
	"NullTest":         {"arg", "nulltesttype", "location"},
	"BooleanTest":      {"arg", "booltesttype", "location"},
	"CaseExpr":         {"arg", "args", "defresult", "location"},
	"CoalesceExpr":     {"args", "location"},
	"MinMaxExpr":       {"op", "args", "location"},
	"A_ArrayExpr":      {"elements", "location"},
	"A_Indirection":    {"arg", "indirection"},
	"TypeCast":         {"arg", "type_name", "location"},
	"FuncCall":         {"funcname", "args", "funcformat", "location"},
	"SQLValueFunction": {"op", "typmod", "location"},
	"CaseWhen":         {"expr", "result", "location"}, // in CaseExpr.args
	"A_Indices":        {"uidx"},                       // in A_Indirection.indirection
	"List":             {"items"},                      // the list of IN and BETWEEN
	"String":           {"sval"},                       // a part of a name
	"Integer":          {"ival"},                       // an array bound of a cast
}

// typeNameFields are the fields of a cast's TypeName that may be set. Not
// typmods, a type modifier such as numeric(10, 2); not setof, pct_type or
// type_oid.
var typeNameFields = []string{"names", "typemod", "array_bounds", "location"}

// The accepted values of the other nodes' enumerations. Each of these
// nodes evaluates each of its operands at most once, so costs no more than
// its operands together.
var (
	// boolOps: AND, OR and NOT.
	boolOps = setOf("AND_EXPR", "OR_EXPR", "NOT_EXPR")
	// nullTests: IS NULL and IS NOT NULL.
	nullTests = setOf("IS_NULL", "IS_NOT_NULL")
	// booleanTests: IS [NOT] TRUE and IS [NOT] FALSE. Not IS [NOT]
	// UNKNOWN, which the design does not list.
	booleanTests = setOf("IS_TRUE", "IS_NOT_TRUE", "IS_FALSE", "IS_NOT_FALSE")
	// minMaxOps: GREATEST and LEAST.
	minMaxOps = setOf("IS_GREATEST", "IS_LEAST")
)

// The values of a FuncCall's funcformat that a filter may use: a call the
// user wrote as name(args), and one the parser made from SQL syntax such as
// EXTRACT(year FROM d).
const (
	explicitCall  = "COERCE_EXPLICIT_CALL"
	sqlSyntaxCall = "COERCE_SQL_SYNTAX"
)

// Operators, by name, unqualified and never written OPERATOR(...).
// Postgres resolves an operator through the search path, which runs
// filters with only pg_catalog on it, so each name means pg_catalog's
// operators.

// operands is a rule about an operator's operands.
type operands int

const (
	// anyOperands: any allowed expressions.
	anyOperands operands = iota
	// patternOperand: the right operand is a string constant of at most
	// maxPatternBytes.
	patternOperand
	// arrayOperands: each operand is the column labels or a constant
	// array, and at least one is a constant array.
	arrayOperands
	// noArrayOperands: neither operand is, or may be, an array.
	noArrayOperands
)

// binaryOperators may join two operands, under the rule given for each.
var binaryOperators = map[string]operands{
	// Comparisons. A comparison reads each operand at most once, so is
	// linear in them, and returns a boolean.
	"=": anyOperands, "<>": anyOperands, "<": anyOperands, "<=": anyOperands,
	">": anyOperands, ">=": anyOperands,
	// Arithmetic on numbers, dates, times and intervals. Linear in the
	// operands, except numeric * and /, which cost the product of the
	// operands' digits; a numeric here comes from the filter's text or
	// the columns, so has at most about 90,000 digits, and the product of
	// two 40,000-digit numbers took 4 ms on Postgres 18. The result has at
	// most the operands' digits together. Not ^, |/, ||/, @ or the bitwise
	// operators, which the design does not list.
	"+": anyOperands, "-": anyOperands, "*": anyOperands, "/": anyOperands,
	"%": anyOperands,
	// Concatenation of text: linear, and exactly as long as its operands.
	// Not of arrays, which would let a filter build arrays for the
	// quadratic array operators.
	"||": noArrayOperands,
	// LIKE, ILIKE and their negations, as the parser names them, and the
	// regular-expression matches. The pattern is a constant of at most
	// maxPatternBytes, so matching costs at most that many times the
	// length of the text; Postgres can cancel a regular expression while
	// it compiles or runs, but not LIKE. They return a boolean.
	"~~": patternOperand, "~~*": patternOperand, "!~~": patternOperand,
	"!~~*": patternOperand,
	"~":    patternOperand, "~*": patternOperand, "!~": patternOperand,
	"!~*": patternOperand,
	// Contains, is contained by, overlaps. Each costs the product of the
	// arrays' lengths, so one array is a constant from the filter's text
	// and the other the labels or another constant. They return a
	// boolean.
	"@>": arrayOperands, "<@": arrayOperands, "&&": arrayOperands,
}

// prefixOperators may stand before one operand: unary plus and minus,
// linear and the size of the operand.
var prefixOperators = setOf("+", "-")

// quantifiedOperators may be used with ANY or ALL, as in
// 'a' = ANY(labels). Each compares its left operand with every element of
// the array once, and the array must be the labels or a constant array, so
// the cost is linear in both. Not the LIKE and regular-expression
// operators, which would match a column's text against every label as a
// pattern.
var quantifiedOperators = setOf("=", "<>", "<", "<=", ">", ">=")

// aExprKindOperators are the kinds of A_Expr written with SQL syntax that
// a filter may use, and for each, the operator names the parser gives it.
// Each evaluates its operands once, except [NOT] BETWEEN, which Postgres
// rewrites to evaluate its left operand twice; so that left operand may
// not contain another BETWEEN, or the cost would double at each level.
// [NOT] IN evaluates its left operand once only when no item of its list
// refers to a column, so the items may not. Not SIMILAR TO, and not
// BETWEEN SYMMETRIC, which the design does not list.
var aExprKindOperators = map[string][]string{
	"AEXPR_DISTINCT":     {"="},           // IS DISTINCT FROM
	"AEXPR_NOT_DISTINCT": {"="},           // IS NOT DISTINCT FROM
	"AEXPR_NULLIF":       {"="},           // NULLIF(a, b)
	"AEXPR_IN":           {"=", "<>"},     // IN, NOT IN
	"AEXPR_LIKE":         {"~~", "!~~"},   // LIKE, NOT LIKE
	"AEXPR_ILIKE":        {"~~*", "!~~*"}, // ILIKE, NOT ILIKE
	"AEXPR_BETWEEN":      {"BETWEEN"},     // BETWEEN
	"AEXPR_NOT_BETWEEN":  {"NOT BETWEEN"}, // NOT BETWEEN
	"AEXPR_OP":           nil,             // the operators above
	"AEXPR_OP_ANY":       nil,             // quantifiedOperators with ANY
	"AEXPR_OP_ALL":       nil,             // quantifiedOperators with ALL
}

// Casts. A cast parses text into a date, time, number, interval or array,
// or formats a value as text: linear in its input, with a result no more
// than a few times as long (an array of labels as text gains quotes and
// escapes). Not the reg* types, which look names up in the catalog, nor
// oid, name, xml, json, jsonb, bytea, money, char, varchar, smallint or the
// floating-point types.
var (
	// castTypes are the types a filter may cast to, by their names in
	// pg_catalog, written unqualified: date, time, timestamp, timestamptz,
	// interval, text, int4 (integer), int8 (bigint), numeric and bool
	// (boolean). Postgres finds an unqualified type through the search
	// path, which starts with pg_catalog, so each name means pg_catalog's
	// type. A name not in pg_catalog, such as "integer" in quotes, is not
	// listed: it could find a temporary type.
	castTypes = setOf("date", "time", "timestamp", "timestamptz", "interval",
		"text", "int4", "int8", "numeric", "bool")
	// keywordCastTypes are the casts the parser writes as
	// pg_catalog.<name> because the user spelled the type with SQL
	// keywords: integer and int, bigint, boolean, numeric and decimal,
	// interval, time [without time zone], timestamp [without time zone],
	// and timestamp with time zone. The parser gives a user who writes
	// pg_catalog.int4 the same tree, which means the same type.
	keywordCastTypes = setOf("int4", "int8", "bool", "numeric", "interval",
		"time", "timestamp", "timestamptz")
	// arrayCastTypes are the types a filter may cast to a one-dimensional
	// array of: text[] only, and only a string constant, as in
	// '{a,b}'::text[], so that no array is built from a column.
	arrayCastTypes = setOf("text")
)

// dateKeywords are the SQL keywords a filter may use, as the parser names
// them, and whether each takes a precision, which must be from 0 to
// maxKeywordPrecision: CURRENT_DATE, and CURRENT_TIME, CURRENT_TIMESTAMP,
// LOCALTIME and LOCALTIMESTAMP with or without one. Each reads the
// transaction's clock and returns a fixed-size value. Not CURRENT_USER,
// SESSION_USER, USER, CURRENT_ROLE, CURRENT_CATALOG or CURRENT_SCHEMA,
// which describe the session rather than the user's tasks.
var dateKeywords = map[string]bool{
	"SVFOP_CURRENT_DATE":        false,
	"SVFOP_CURRENT_TIME":        false,
	"SVFOP_CURRENT_TIME_N":      true,
	"SVFOP_CURRENT_TIMESTAMP":   false,
	"SVFOP_CURRENT_TIMESTAMP_N": true,
	"SVFOP_LOCALTIME":           false,
	"SVFOP_LOCALTIME_N":         true,
	"SVFOP_LOCALTIMESTAMP":      false,
	"SVFOP_LOCALTIMESTAMP_N":    true,
}

// Functions. A function is called by name, unqualified, with positional
// arguments only and no aggregate or window clause. Postgres finds an
// unqualified function through the search path, which runs filters with
// only pg_catalog on it (functions are never found in pg_temp), so each
// name means pg_catalog's functions of that name. Every function below is
// free of side effects and immutable or stable. Each takes one of the
// argument lists given for it, which pins its arity and so which of
// pg_catalog's functions of that name it can be: an untyped string could
// otherwise reach an overload outside the type list, as length('x',
// 'UTF8') reaches length(bytea, name). See section 9.2 of the server
// design for what is deliberately absent (set_config, current_setting,
// pg_sleep, the advisory locks, pg_notify, the large-object and file
// functions, and repeat, lpad, rpad, replace and concat).

// argKind is what an argument of a function may be.
type argKind int

const (
	// anyArg: any allowed expression.
	anyArg argKind = iota
	// stringArg: a string constant, of at most maxBytes if that is not 0.
	stringArg
	// intArg: an integer constant from min to max.
	intArg
	// numberArg: a number constant whose magnitude is at most maxAbs.
	numberArg
	// fieldArg: a string constant naming one of names, in any case.
	fieldArg
	// labelsArg: the column labels.
	labelsArg
)

// arg is what one argument of a function may be.
type arg struct {
	// role names the argument in messages, as in "the format".
	role     string
	kind     argKind
	maxBytes int
	min, max int64
	maxAbs   float64
	names    map[string]bool
}

// function is a function a filter may call.
type function struct {
	// forms are the argument lists it may take, each by position.
	forms [][]arg
	// hint ends a message about a call that fits none of them.
	hint string
}

var (
	anyValue = arg{kind: anyArg}
	// dateTruncFields are date_trunc's fields.
	dateTruncFields = setOf("microseconds", "milliseconds", "second", "minute",
		"hour", "day", "week", "month", "quarter", "year", "decade", "century",
		"millennium")
	// extractFields are the fields of EXTRACT and date_part.
	extractFields = setOf("century", "day", "decade", "dow", "doy", "epoch",
		"hour", "isodow", "isoyear", "julian", "microseconds", "millennium",
		"milliseconds", "minute", "month", "quarter", "second", "timezone",
		"timezone_hour", "timezone_minute", "week", "year")
	count = arg{role: "count", kind: intArg, min: -maxCount, max: maxCount}
	start = arg{role: "start position", kind: intArg, min: -maxCount, max: maxCount}
)

var functions = map[string]function{
	// now(): the transaction's start time. No input; fixed-size result.
	"now": {forms: [][]arg{{}}},
	// date_trunc(field, value): constant time on a fixed-size date or
	// time; the field is a constant. Not the form with a time zone, for
	// the same reason as AT TIME ZONE.
	"date_trunc": {forms: [][]arg{{{role: "field", kind: fieldArg, names: dateTruncFields}, anyValue}},
		hint: "; the form with a time zone is not allowed"},
	// date_part(field, value) and EXTRACT(field FROM value): constant
	// time on a fixed-size value; the field is a constant.
	"date_part": {forms: [][]arg{{{role: "field", kind: fieldArg, names: extractFields}, anyValue}}},
	"extract":   {forms: [][]arg{{{role: "field", kind: fieldArg, names: extractFields}, anyValue}}},
	// age(a [, b]): constant time on fixed-size dates.
	"age": {forms: [][]arg{{anyValue}, {anyValue, anyValue}}},
	// make_date(year, month, day): constant time; fixed-size result.
	"make_date": {forms: [][]arg{{anyValue, anyValue, anyValue}}},
	// make_interval(years, months, weeks, days, hours, mins, secs):
	// constant time; fixed-size result. Each argument is a constant, so
	// the interval is too.
	"make_interval": {forms: makeIntervalForms()},
	// to_char(value, format): linear in the value; the format is a
	// constant of at most maxFormatBytes, and each of its patterns adds at
	// most a few dozen characters to the result.
	"to_char": {forms: [][]arg{{anyValue, {role: "format", kind: stringArg, maxBytes: maxFormatBytes}}}},
	// lower, upper: linear; a character's case mapping is at most three
	// characters.
	"lower": {forms: [][]arg{{anyValue}}},
	"upper": {forms: [][]arg{{anyValue}}},
	// length, char_length: linear; return a number.
	"length":      {forms: [][]arg{{anyValue}}},
	"char_length": {forms: [][]arg{{anyValue}}},
	// btrim, ltrim, rtrim, and TRIM(...): each character of the string is
	// compared with each character to trim, so those are a constant of
	// at most maxTrimBytes; without them, spaces. The result is no longer
	// than the string.
	"btrim": {forms: trimForms()},
	"ltrim": {forms: trimForms()},
	"rtrim": {forms: trimForms()},
	// substring(s, start [, count]) and SUBSTRING(s FROM start FOR
	// count): linear, no longer than s. substring(s, pattern) and
	// SUBSTRING(s FROM pattern): a regular expression, with the pattern a
	// constant as for ~. Not the SQL regular-expression form,
	// SUBSTRING(s SIMILAR p ESCAPE e), whose tree is the three-text form.
	"substring": {forms: [][]arg{
		{anyValue, start},
		{anyValue, {role: "pattern", kind: stringArg, maxBytes: maxPatternBytes}},
		{anyValue, start, count},
	}, hint: "; SUBSTRING(... SIMILAR ...) is not allowed"},
	// substr(s, start [, count]): linear, no longer than s.
	"substr": {forms: [][]arg{{anyValue, start}, {anyValue, start, count}}},
	// left(s, n), right(s, n): linear, no longer than s.
	"left":  {forms: [][]arg{{anyValue, count}}},
	"right": {forms: [][]arg{{anyValue, count}}},
	// position(s, t), strpos(s, t), and POSITION(t IN s): the text to
	// find is a constant of at most maxPatternBytes, so the search costs
	// at most that many times the length of s; returns a number.
	"position": {forms: [][]arg{{anyValue, {role: "text to find", kind: stringArg, maxBytes: maxPatternBytes}}}},
	"strpos":   {forms: [][]arg{{anyValue, {role: "text to find", kind: stringArg, maxBytes: maxPatternBytes}}}},
	// starts_with(s, prefix): linear in the prefix, a constant; returns a
	// boolean.
	"starts_with": {forms: [][]arg{{anyValue, {role: "prefix", kind: stringArg}}}},
	// abs, ceil, floor: linear in a number's digits, no longer.
	"abs":   {forms: [][]arg{{anyValue}}},
	"ceil":  {forms: [][]arg{{anyValue}}},
	"floor": {forms: [][]arg{{anyValue}}},
	// round(n [, places]): linear; places is a constant, so the result
	// has at most that many more digits.
	"round": {forms: [][]arg{{anyValue}, {anyValue, {role: "number of decimal places", kind: intArg,
		min: -maxRoundPlaces, max: maxRoundPlaces}}}},
	// array_length(labels, 1), cardinality(labels): constant time, read
	// from the array's header; return a number.
	"array_length": {forms: [][]arg{{{role: "array", kind: labelsArg}, {role: "dimension", kind: intArg, min: 1, max: 1}}}},
	"cardinality":  {forms: [][]arg{{{role: "array", kind: labelsArg}}}},
	// array_position(labels, value): compares each label with a constant
	// once, so linear in both; returns a number.
	"array_position": {forms: [][]arg{{{role: "array", kind: labelsArg}, {role: "value to find", kind: stringArg}}}},
}

func makeIntervalForms() [][]arg {
	roles := []string{"years", "months", "weeks", "days", "hours", "minutes", "seconds"}
	forms := [][]arg{{}}
	for i := range roles {
		form := make([]arg, i+1)
		for j := range form {
			form[j] = arg{role: roles[j], kind: numberArg, maxAbs: maxIntervalPart}
		}
		forms = append(forms, form)
	}
	return forms
}

func trimForms() [][]arg {
	return [][]arg{{anyValue}, {anyValue, {role: "characters to trim", kind: stringArg, maxBytes: maxTrimBytes}}}
}

// sqlSyntaxFunctions are the functions a filter may call through SQL
// syntax, with the keyword the user writes. For these forms the parser
// itself writes the call as pg_catalog.<name>, marked as SQL syntax, which
// is the only schema-qualified name a filter may contain. Each is also on
// the list above, and its arguments are checked the same way: EXTRACT(field
// FROM x) is extract(field, x); TRIM([BOTH] chars FROM s) and TRIM(s, chars)
// are btrim(s, chars), TRIM(LEADING ...) ltrim and TRIM(TRAILING ...)
// rtrim; SUBSTRING(s FROM start FOR count) is substring(s, start, count);
// and POSITION(t IN s) is position(s, t). Every other SQL-syntax form is
// refused: AT TIME ZONE and AT LOCAL (timezone), OVERLAY, NORMALIZE,
// IS NORMALIZED, COLLATION FOR, SYSTEM_USER, XMLEXISTS and OVERLAPS.
var sqlSyntaxFunctions = map[string]string{
	"extract":   "EXTRACT",
	"btrim":     "TRIM",
	"ltrim":     "TRIM",
	"rtrim":     "TRIM",
	"substring": "SUBSTRING",
	"position":  "POSITION",
}

func setOf(names ...string) map[string]bool {
	set := make(map[string]bool, len(names))
	for _, n := range names {
		set[n] = true
	}
	return set
}
