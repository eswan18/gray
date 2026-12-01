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
// bounded size. Each entry below says which.
//
// The input of every call is bounded by the limits below together with
// the server's limits on what a task holds, which nothing in the database
// enforces: a title of at most 500 characters, a description of at most
// 20,000, project and label names of at most 100, and at most 50 labels on
// a task. From those, the longest text any expression in a filter can
// produce is about 720 KB: four descriptions and eight titles, after a case
// mapping that can triple a string's bytes (480 KB and 24 KB); every
// reference to project (each costs at least nine bytes of the filter, as
// in "project||", so at most 222 of them, 133 KB); eight labels (5 KB);
// and what the filter's own 2,000 bytes can turn into, such as constants,
// to_char results, numbers and dates as text (under 80 KB). The worst
// single call on text that long that the statement timeout cannot
// interrupt is LIKE with a pattern of maxPatternBytes: 55 ms on Postgres
// 18 for 660 KB, so about 60 ms.
//
// Names are as the parser gives them, which is not always as the user
// writes them: the parser folds unquoted names to lower case, spells
// keyword types and SQL-syntax functions with their internal pg_catalog
// names, and writes LIKE as ~~.

const (
	// MaxDescriptionRefs, MaxTitleRefs and MaxLabelsRefs are how many
	// times a filter may name the columns description (up to 20,000
	// characters), title (up to 500) and labels (up to 50 labels of up to
	// 100 characters each).
	MaxDescriptionRefs = 4
	MaxTitleRefs       = 8
	MaxLabelsRefs      = 8

	// maxExpandedNodes bounds the parse tree as Postgres may evaluate it:
	// its nodes, with each operand that Postgres copies (operandCopies)
	// counted once for each copy.
	maxExpandedNodes = 2000

	// maxNumberChars bounds a number written in a filter, after its sign;
	// a number may not have an exponent. numeric_in reads "1e131071" as a
	// number of 131,072 digits.
	maxNumberChars = 40
	// maxFormatBytes bounds to_char's format, which sets the length of
	// its result.
	maxFormatBytes = 64
	// maxTrimBytes bounds the characters btrim, ltrim and rtrim remove,
	// which they compare with every character of the string.
	maxTrimBytes = 16
	// maxPatternBytes bounds a LIKE or regular-expression pattern and the
	// text position and strpos look for. Matching m bytes against n costs
	// up to n times m, and Postgres cannot interrupt LIKE or a text search
	// while it runs: against 660 KB, LIKE took 125 ms with a 256-byte
	// pattern and 55 ms with a 128-byte one, and strpos 24 ms with a
	// 128-byte needle.
	maxPatternBytes = 128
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
	"labels":      MaxLabelsRefs,
}

// labelsColumn is the one column that is an array. An array is the one
// value whose operations can be quadratic, and Postgres has no array of
// arrays, so where an operator or function takes an array, it must be this
// column or a constant array from the filter's own text; and an array may
// not be cast to a scalar, concatenated, or stand where a scalar belongs.
const labelsColumn = "labels"

// textColumns and textFunctions are where text a user wrote can come from
// in a filter, apart from string constants. A cast to numeric may not take
// any of them, because numeric_in reads an exponent: from 8 characters of
// a title it would make a number of 131,072 digits.
var (
	textColumns   = setOf("id", "title", "description", "project", "labels")
	textFunctions = setOf("to_char", "lower", "upper", "btrim", "ltrim", "rtrim",
		"substring", "substr", "left", "right")
)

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

// The accepted values of the other nodes' enumerations. Postgres
// evaluates each operand of these nodes at most once (parse_expr.c makes
// no copy of it, and the planner's simplifications in clauses.c make
// none), so each costs no more than its operands together.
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

// operandCopies are the constructs whose operand Postgres may evaluate more
// than once, found by reading parse_expr.c and clauses.c of Postgres 18:
// [NOT] IN evaluates its left operand once per item when it cannot build a
// single = ANY (transformAExprIn copies it per item), and [NOT] BETWEEN
// evaluates it twice (transformAExprBetween copies it before analysing
// either copy). A simple CASE, CASE x WHEN ..., evaluates x once, but the
// planner copies a constant x into every WHEN; it is counted per WHEN to be
// safe. Nothing else in a filter is copied: NULLIF, IS DISTINCT FROM,
// COALESCE, GREATEST and LEAST use each operand once, and the planner
// inlines a SQL function whose parameter is used twice only if the
// argument costs at most ten operators (inline_function); the allowed SQL
// functions (age, date_part, round(numeric)) use each parameter once. The
// tree, so counted, may have at most maxExpandedNodes nodes.
var operandCopies = map[string]copies{
	"AEXPR_IN":          {operand: "lexpr", perItem: true},
	"AEXPR_BETWEEN":     {operand: "lexpr", times: 2},
	"AEXPR_NOT_BETWEEN": {operand: "lexpr", times: 2},
	"CaseExpr":          {operand: "arg", perItem: true},
}

// copies says which operand of a construct Postgres may copy, and how
// many times: once per item of its list or WHEN of its CASE, or times.
type copies struct {
	operand string
	perItem bool
	times   int
}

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
	// scalarOperands: neither operand is, or may be, an array.
	scalarOperands
	// patternOperand: the right operand is a string constant of at most
	// maxPatternBytes, and the left operand is not an array.
	patternOperand
	// arrayOperands: each operand is the column labels or a constant
	// array, and at least one is a constant array.
	arrayOperands
)

// binaryOperators may join two operands, under the rule given for each.
var binaryOperators = map[string]operands{
	// Comparisons, of scalars or of whole arrays. A comparison reads each
	// operand at most once, so is linear in them, and returns a boolean.
	"=": anyOperands, "<>": anyOperands, "<": anyOperands, "<=": anyOperands,
	">": anyOperands, ">=": anyOperands,
	// Arithmetic on numbers, dates, times and intervals. Linear, except
	// numeric * and /, which cost the product of the operands' digits. A
	// number in a filter has at most 40 characters and no exponent, a cast
	// to numeric takes no text, and round adds at most 100 digits, so the
	// digits of every number together are at most a few times the
	// filter's 2,000 bytes; two 40,000-digit numbers multiplied in 4 ms on
	// Postgres 18. A product has at most its operands' digits together, a
	// quotient at most 1,000 more. Not ^, |/, ||/, @, !! or the bitwise
	// operators, which the design does not list.
	"+": scalarOperands, "-": scalarOperands, "*": scalarOperands,
	"/": scalarOperands, "%": scalarOperands,
	// Concatenation of text: linear, and exactly as long as its operands.
	// Not of arrays.
	"||": scalarOperands,
	// LIKE, ILIKE and their negations, as the parser names them, and the
	// regular-expression matches. The pattern is a constant of at most
	// maxPatternBytes, so matching costs at most that many times the
	// length of the text, which is at most about 720 KB (see the top of
	// this file): about 60 ms for LIKE, which Postgres cannot interrupt
	// (like_match.c); Postgres can cancel a regular expression while it
	// compiles or runs. They return a boolean.
	"~~": patternOperand, "~~*": patternOperand, "!~~": patternOperand,
	"!~~*": patternOperand,
	"~":    patternOperand, "~*": patternOperand, "!~": patternOperand,
	"!~*": patternOperand,
	// Contains, is contained by, overlaps. Each costs the product of the
	// arrays' lengths: one array is a constant from the filter's text and
	// the other the labels, at most 50, or another constant. They return a
	// boolean.
	"@>": arrayOperands, "<@": arrayOperands, "&&": arrayOperands,
}

// prefixOperators may stand before one operand, which is not an array:
// unary plus and minus, linear and the size of the operand.
var prefixOperators = setOf("+", "-")

// quantifiedOperators may be used with ANY or ALL, as in
// 'a' = ANY(labels). Each compares its left operand, which is not an
// array, with every element of the array once, and the array must be the
// labels (at most 50) or a constant array, so the cost is linear in both.
// Not the LIKE and regular-expression operators, which would use each
// label as a pattern.
var quantifiedOperators = setOf("=", "<>", "<", "<=", ">", ">=")

// aExprKindOperators are the kinds of A_Expr written with SQL syntax that
// a filter may use, and for each, the operator names the parser gives it.
// See operandCopies for which copy an operand. [NOT] IN builds a single
// = ANY, which evaluates its left operand once, only from items with no
// column in them whose common type has an array type; Postgres has no
// array of arrays. So an item may not refer to a column or be an array,
// and the left operand may not be an array. BETWEEN's left operand may not
// contain another BETWEEN. Not SIMILAR TO, and not BETWEEN SYMMETRIC, which
// the design does not list.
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

// Casts. A cast parses text into a date, time, number, interval or
// array, or formats a scalar as text. Parsing is linear in the text; a
// date, time, timestamp, interval, integer or boolean has a fixed size,
// and a numeric's digits are no more than the text's characters, because
// a cast to numeric takes no text that can hold an exponent (see
// textColumns). Formatting gives at most a few times the characters of the
// value's own text form. An array may not be cast to a scalar: labels::text
// quotes and escapes every label. Not the reg* types, which look names up
// in the catalog, nor oid, name, xml, json, jsonb, bytea, money, char,
// varchar, smallint or the floating-point types.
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
	// numericType is the one type whose size a cast's input sets.
	numericType = "numeric"
	// integerCastTypes are the types a cast of an integer constant may
	// name and still count as an integer constant, as the parser writes
	// SUBSTRING(s FOR n).
	integerCastTypes = setOf("int4", "int8")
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
// 'UTF8') reaches length(bytea, name). An argument that may be any value
// may not be an array, except where a form names the labels. See section
// 9.2 of the server design for what is deliberately absent (set_config,
// current_setting, pg_sleep, the advisory locks, pg_notify, the
// large-object and file functions, and repeat, lpad, rpad, replace and
// concat); no function that raises to a power, takes a factorial, or
// repeats or pads text is on the list.

// argKind is what an argument of a function may be.
type argKind int

const (
	// anyArg: any allowed expression that is not an array.
	anyArg argKind = iota
	// stringArg: a string constant, of at most maxBytes if that is not 0.
	stringArg
	// intArg: an integer constant from min to max, or one cast to an
	// integer type.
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
	// refused are argument lists that are refused with their own
	// message, because the general one would not say why.
	refused []refusedForm
	// hint ends a message about a call that fits none of its forms.
	hint string
}

// refusedForm is an argument list refused with a message.
type refusedForm struct {
	form    []arg
	message string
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
	count     = arg{role: "count", kind: intArg, min: -maxCount, max: maxCount}
	start     = arg{role: "start position", kind: intArg, min: -maxCount, max: maxCount}
	anyString = arg{kind: stringArg}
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
	// constant of at most maxFormatBytes, and no pattern in it adds more
	// than a few dozen characters to the result.
	"to_char": {forms: [][]arg{{anyValue, {role: "format", kind: stringArg, maxBytes: maxFormatBytes}}}},
	// lower, upper: linear; a character's case mapping is at most three
	// characters, and mapping the result again does not grow it.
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
	// substring(s, start [, count]), SUBSTRING(s FROM start [FOR count])
	// and SUBSTRING(s FOR count): linear, no longer than s.
	// substring(s, pattern) and SUBSTRING(s FROM pattern): a regular
	// expression, with the pattern a constant as for ~. Not the SQL
	// regular-expression form, SUBSTRING(s SIMILAR p ESCAPE e), which
	// parses to the same tree as SUBSTRING(s FROM p FOR e).
	"substring": {forms: [][]arg{
		{anyValue, start},
		{anyValue, {role: "pattern", kind: stringArg, maxBytes: maxPatternBytes}},
		{anyValue, start, count},
	}, refused: []refusedForm{
		{form: []arg{anyValue, anyValue, anyString},
			message: "SUBSTRING(... SIMILAR ... ESCAPE ...), and SUBSTRING with a text pattern and FOR, " +
				"are not allowed in a filter: they match SQL regular expressions; " +
				"use SUBSTRING(s FROM pattern) with a POSIX regular expression"},
		{form: []arg{anyValue, anyString, anyValue},
			message: "SUBSTRING(... SIMILAR ... ESCAPE ...), and SUBSTRING with a text pattern and FOR, " +
				"are not allowed in a filter: they match SQL regular expressions; " +
				"use SUBSTRING(s FROM pattern) with a POSIX regular expression"},
	}},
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
	// array_position(labels, value): compares each of at most 50 labels
	// with a constant once; returns a number.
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
// rtrim; SUBSTRING(s FROM start FOR count) is substring(s, start, count),
// and SUBSTRING(s FOR count) substring(s, 1, count::int4); and POSITION(t
// IN s) is position(s, t). Every other SQL-syntax form is refused: AT TIME
// ZONE and AT LOCAL (timezone), OVERLAY, NORMALIZE, IS NORMALIZED,
// COLLATION FOR, SYSTEM_USER, XMLEXISTS and OVERLAPS.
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
