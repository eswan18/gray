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
// bounded size. Each entry below says which; the cost model then bounds
// what they cost together, per row.
//
// Ordering text is not linear under every collation: glibc's strcoll is
// quadratic on a letter followed by characters it ignores, and took 40 s
// for one comparison of a 20,000-character description. So every
// comparison that orders text is rebuilt with COLLATE "C", under which it
// is memcmp (collate.go), and the cost model charges it as one. A filter's
// ordering of text is byte order, which for UTF-8 is code point order,
// whatever the database's locale.
//
// The unit that cannot be interrupted is a row's whole expression, not one
// call: Postgres checks for the statement timeout between rows, and inside
// a row's WHERE expression only where it runs a plan of its own (the scan
// of a task's labels), not inside LIKE, a text search, case mapping or any
// other function listed here, and it frees what a row's expression
// allocates only when the row is done. So Parse bounds, from the tree
// alone, the bytes every expression can produce and the work of evaluating
// a row's whole expression, and refuses a filter whose work is over
// MaxRowWork (see "The cost model" below). The bound rests on the limits on
// what a task holds, which the server enforces and the database enforces
// too (migration 0008's CHECK constraints and label-count trigger): a
// title of at most 500 characters, a description of at most 20,000,
// project and label names of at most 100, and at most 50 live labels on a
// task. TestFieldLimitsAgree (internal/dbtest) fails if the database's
// limits, the server's and the sizes below disagree.
//
// Names are as the parser gives them, which is not always as the user
// writes them: the parser folds unquoted names to lower case, spells
// keyword types and SQL-syntax functions with their internal pg_catalog
// names, and writes LIKE as ~~.

const (
	// MaxDescriptionRefs, MaxTitleRefs, MaxLabelsRefs and MaxProjectRefs
	// are how many times a filter may name the columns description (up to
	// 20,000 characters), title (up to 500), labels (up to 50 labels of up
	// to 100 characters each) and project (up to 100). They are a second,
	// simpler line; the cost model is what the bound rests on. Labels is
	// also counted as the plan copies it (planCopiesOf): behind the fence in
	// api.tasks (migration 0011) the array is built once a row, but each
	// copy of an expression over it, such as a BETWEEN's left side, is
	// evaluated on its own, over up to 50 labels, so the count keeps the
	// work on labels a row in step with what Postgres runs. Before the
	// fence each copy was a subquery of its own, planned and started for
	// the statement, which was the count's first reason: eight planned in
	// under 0.5 ms on the reference machine.
	MaxDescriptionRefs = 4
	MaxTitleRefs       = 8
	MaxLabelsRefs      = 8
	MaxProjectRefs     = 32

	// maxExpandedNodes bounds the parse tree as Postgres may evaluate it:
	// its nodes, with each operand that Postgres copies (operandCopies)
	// counted once for each copy.
	maxExpandedNodes = 2000
	// maxPlanNodes bounds the plan model's count of the same tree
	// (planSize): what Postgres plans and prepares before it reads a row,
	// which no statement timeout interrupts quickly. Since the fence in
	// api.tasks, no filter within maxExpandedNodes can reach it. See
	// columnWeights.
	maxPlanNodes = 40_000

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
	// maxPatternBytes bounds a LIKE or ILIKE pattern and the text position
	// and strpos look for. Matching m bytes against n costs
	// up to n times m (see likePatternCentinanos), which the cost model
	// charges; the bound keeps a single pattern from dominating it.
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
	"project":     MaxProjectRefs,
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
	// operand at most once, so is linear in them, and returns a boolean:
	// equality compares bytes, and ordering does too, under the COLLATE
	// "C" that collate.go adds where the operands may be text.
	"=": anyOperands, "<>": anyOperands, "<": anyOperands, "<=": anyOperands,
	">": anyOperands, ">=": anyOperands,
	// Arithmetic on numbers, dates, times and intervals. Linear, except
	// numeric * and /, which cost the product of the operands' digits, as
	// the cost model charges (mulDigitsPerUnit). A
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
	// LIKE, ILIKE and their negations, as the parser names them. The
	// pattern is a constant of at most maxPatternBytes, so matching costs
	// at most that many times the length of the text, and the cost model
	// charges that (likeCentinanos) against the row's budget: Postgres
	// cannot interrupt LIKE (like_match.c). They return a boolean. Not the
	// regular-expression matches (regexOperators).
	"~~": patternOperand, "~~*": patternOperand, "!~~": patternOperand,
	"!~~*": patternOperand,
	// Contains, is contained by, overlaps. Each costs the product of the
	// arrays' lengths: one array is a constant from the filter's text and
	// the other the labels, at most 50, or another constant. They return a
	// boolean.
	"@>": arrayOperands, "<@": arrayOperands, "&&": arrayOperands,
}

// regexRefusal is the message for a regular expression in any form: the
// operators ~, ~*, !~ and !~*, SIMILAR TO, SUBSTRING with a pattern, and
// the regexp functions. A regular expression's time is not linear in its
// text for every pattern, so no constant bound on the pattern bounds it,
// and review measured them hundreds of times over what the cost model
// charged; LIKE and ILIKE cover what a filter needs.
const regexRefusal = "regular expressions are not supported; use LIKE or ILIKE"

// regexOperators are the regular-expression matches, refused with
// regexRefusal however they are used.
var regexOperators = setOf("~", "~*", "!~", "!~*")

// regexFunctions are the functions that match a regular expression,
// refused with regexRefusal rather than as any other function not listed.
var regexFunctions = setOf("regexp_count", "regexp_instr", "regexp_like",
	"regexp_match", "regexp_matches", "regexp_replace", "regexp_split_to_array",
	"regexp_split_to_table", "regexp_substr", "textregexeq", "textregexne",
	"texticregexeq", "texticregexne", "textregexsubstr", "similar_escape",
	"similar_to_escape")

// prefixOperators may stand before one operand, which is not an array:
// unary plus and minus, linear and the size of the operand.
var prefixOperators = setOf("+", "-")

// quantifiedOperators may be used with ANY or ALL, as in
// 'a' = ANY(labels). Each compares its left operand, which is not an
// array, with every element of the array once, and the array must be the
// labels (at most 50) or a constant array, so the cost is linear in both.
// Not the LIKE operators, which would use each label as a pattern.
var quantifiedOperators = setOf("=", "<>", "<", "<=", ">", ">=")

// aExprKindOperators are the kinds of A_Expr written with SQL syntax that
// a filter may use, and for each, the operator names the parser gives it.
// See operandCopies for which copy an operand. [NOT] IN builds a single
// = ANY, which evaluates its left operand once, only when its items have no
// column in them and share a common type with the left operand, and that
// type has an array type (so is not an array: Postgres has no array of
// arrays); otherwise it copies the left operand once per item. So an item
// must be a constant, not an interval (inItemProblem), and the left
// operand may not be an array; IN on a time or an interval must be proven
// a single = ANY; and the cost model charges a copy per item unless it is
// proven (provenSingleAny). BETWEEN's left operand may not contain another
// BETWEEN. Not SIMILAR TO, and not BETWEEN SYMMETRIC, which the design does
// not list.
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
	// returns is its result's type, or "" if that depends on its
	// arguments; cost is how its size and work are bounded.
	returns string
	cost    costClass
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
	"now": {forms: [][]arg{{}}, returns: "timestamptz", cost: costFixed},
	// date_trunc(field, value): constant time on a fixed-size date or
	// time; the field is a constant. Not the form with a time zone, for
	// the same reason as AT TIME ZONE.
	"date_trunc": {forms: [][]arg{{{role: "field", kind: fieldArg, names: dateTruncFields}, anyValue}},
		hint: "; the form with a time zone is not allowed", cost: costFixed},
	// date_part(field, value) and EXTRACT(field FROM value): constant
	// time on a fixed-size value; the field is a constant.
	"date_part": {forms: [][]arg{{{role: "field", kind: fieldArg, names: extractFields}, anyValue}}, cost: costFixed},
	"extract":   {forms: [][]arg{{{role: "field", kind: fieldArg, names: extractFields}, anyValue}}, returns: "numeric", cost: costFixed},
	// age(a [, b]): constant time on fixed-size dates.
	"age": {forms: [][]arg{{anyValue}, {anyValue, anyValue}}, returns: "interval", cost: costFixed},
	// make_date(year, month, day): constant time; fixed-size result.
	"make_date": {forms: [][]arg{{anyValue, anyValue, anyValue}}, returns: "date", cost: costFixed},
	// make_interval(years, months, weeks, days, hours, mins, secs):
	// constant time; fixed-size result. Each argument is a constant, so
	// the interval is too.
	"make_interval": {forms: makeIntervalForms(), returns: "interval", cost: costFixed},
	// to_char(value, format): linear in the value; the format is a
	// constant of at most maxFormatBytes, and no pattern in it adds more
	// than a few dozen characters to the result.
	"to_char": {forms: [][]arg{{anyValue, {role: "format", kind: stringArg, maxBytes: maxFormatBytes}}},
		returns: "text", cost: costToChar},
	// lower, upper: linear; a character's case mapping is at most three
	// characters, and mapping the result again does not grow it.
	"lower": {forms: [][]arg{{anyValue}}, returns: "text", cost: costCaseMap},
	"upper": {forms: [][]arg{{anyValue}}, returns: "text", cost: costCaseMap},
	// length, char_length: linear; return a number.
	"length":      {forms: [][]arg{{anyValue}}, returns: "int4", cost: costScan},
	"char_length": {forms: [][]arg{{anyValue}}, returns: "int4", cost: costScan},
	// btrim, ltrim, rtrim, and TRIM(...): each character of the string is
	// compared with each character to trim, so those are a constant of
	// at most maxTrimBytes; without them, spaces. The result is no longer
	// than the string.
	"btrim": {forms: trimForms(), returns: "text", cost: costTrim},
	"ltrim": {forms: trimForms(), returns: "text", cost: costTrim},
	"rtrim": {forms: trimForms(), returns: "text", cost: costTrim},
	// substring(s, start [, count]), SUBSTRING(s FROM start [FOR count])
	// and SUBSTRING(s FOR count): linear, no longer than s. Not the forms
	// with a text pattern, substring(s, pattern), SUBSTRING(s FROM
	// pattern), SUBSTRING(s FROM p FOR e) and SUBSTRING(s SIMILAR p ESCAPE
	// e), which parses to the same tree: each is a regular expression.
	"substring": {forms: [][]arg{
		{anyValue, start},
		{anyValue, start, count},
	}, refused: []refusedForm{
		{form: []arg{anyValue, anyString}, message: regexRefusal},
		{form: []arg{anyValue, anyValue, anyString}, message: regexRefusal},
		{form: []arg{anyValue, anyString, anyValue}, message: regexRefusal},
	}, returns: "text", cost: costSlice},
	// substr(s, start [, count]): linear, no longer than s.
	"substr": {forms: [][]arg{{anyValue, start}, {anyValue, start, count}}, returns: "text", cost: costSlice},
	// left(s, n), right(s, n): linear, no longer than s.
	"left":  {forms: [][]arg{{anyValue, count}}, returns: "text", cost: costSlice},
	"right": {forms: [][]arg{{anyValue, count}}, returns: "text", cost: costSlice},
	// position(s, t), strpos(s, t), and POSITION(t IN s): the text to
	// find is a constant of at most maxPatternBytes, so the search costs
	// at most that many times the length of s; returns a number.
	"position": {forms: [][]arg{{anyValue, {role: "text to find", kind: stringArg, maxBytes: maxPatternBytes}}},
		returns: "int4", cost: costSearch},
	"strpos": {forms: [][]arg{{anyValue, {role: "text to find", kind: stringArg, maxBytes: maxPatternBytes}}},
		returns: "int4", cost: costSearch},
	// starts_with(s, prefix): linear in the prefix, a constant; returns a
	// boolean.
	"starts_with": {forms: [][]arg{{anyValue, {role: "prefix", kind: stringArg}}}, returns: "bool", cost: costScan},
	// abs, ceil, floor: linear in a number's digits, no longer.
	"abs":   {forms: [][]arg{{anyValue}}, cost: costNumber},
	"ceil":  {forms: [][]arg{{anyValue}}, cost: costNumber},
	"floor": {forms: [][]arg{{anyValue}}, cost: costNumber},
	// round(n [, places]): linear; places is a constant, so the result
	// has at most that many more digits.
	"round": {forms: [][]arg{{anyValue}, {anyValue, {role: "number of decimal places", kind: intArg,
		min: -maxRoundPlaces, max: maxRoundPlaces}}}, cost: costRound},
	// array_length(labels, 1), cardinality(labels): constant time, read
	// from the array's header; return a number.
	"array_length": {forms: [][]arg{{{role: "array", kind: labelsArg}, {role: "dimension", kind: intArg, min: 1, max: 1}}},
		returns: "int4", cost: costLabelsHeader},
	"cardinality": {forms: [][]arg{{{role: "array", kind: labelsArg}}}, returns: "int4", cost: costLabelsHeader},
	// array_position(labels, value): compares each of at most 50 labels
	// with a constant once; returns a number.
	"array_position": {forms: [][]arg{{{role: "array", kind: labelsArg}, {role: "value to find", kind: stringArg}}},
		returns: "int4", cost: costLabelsScan},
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

// The cost model. For every expression in a filter, Parse bounds the most
// bytes its value can have (its size) and the work of evaluating it once
// (its work, in units), and refuses a filter whose root's work is over
// MaxRowWork. A node's work is its operands' work, each counted once for
// every time Postgres may evaluate it (operandCopies, and IN's left side
// once per item unless a single = ANY is proven; CASE, AND and OR earn no
// discount for short-circuiting), plus its own cost: the sizes of its
// inputs times its factor, plus the size of its result, which is memory
// Postgres keeps until the row is done.
//
// A unit is 5 ns of time on the reference machine: Postgres 18.7 under
// Docker on an Apple M4, ICU collation, the costliest of the providers
// measured for case mapping. (glibc's case mapping measured at most 2.6 ns
// a byte, on text of ignorable and combining characters too.) Each factor is the worst time per byte of input
// measured, over 20 rows at the server's limits of ASCII, 2-byte and 4-byte
// text, divided by 5 ns and rounded up, and at least 1. So MaxRowWork is
// at most about 21 ms of a row's expression there, and the memory it
// allocates, at a unit a byte, at most 4 MB.
const (
	// MaxRowWork bounds the work of a filter's whole expression for one
	// task, in units.
	MaxRowWork = 4 << 20

	// labelBytes and labelsCount bound one label (100 characters at 4
	// bytes) and the labels on a task.
	labelBytes  = 400
	labelsCount = 50
	// smallBytes bounds a value of a fixed-size type (an integer, a
	// number of at most 40 characters, a boolean, a date, time, timestamp
	// or interval) and its text form; the longest, an interval's, is under
	// 100 bytes.
	smallBytes = 128
	// caseExpansion bounds the bytes of upper or lower over the bytes of
	// its input. ICU and the builtin provider's full mapping turn ΐ (2
	// bytes) into three code points (6 bytes), the most in Unicode's
	// SpecialCasing; an ICU locale can add more for lower (Lithuanian Ì
	// becomes three code points, 5 bytes from 2) or turn one byte into two
	// (Turkish I to ı); libc maps a character to one character, at most 2×
	// the bytes. Measured: upper of ΐ 3.0×, lower of İ 1.5×.
	caseExpansion = 3
	// toCharItemBytes bounds to_char's result per byte of its format:
	// formatting.c allocates DCH_MAX_ITEM_SIZ, 12 bytes, per format byte
	// for a date or time (line 4076), and NUM_MAX_ITEM_SIZ, 8, for a number
	// (line 6433).
	toCharItemBytes = 12
	// quotientDigits bounds the digits a numeric division adds: its scale
	// is at most NUMERIC_MAX_DISPLAY_SCALE, 1,000.
	quotientDigits = 1024

	// unitCentinanos is a unit, 5 ns, in hundredths of a nanosecond; the
	// times below are in the same hundredths, per byte of input, and a
	// factor is a time divided by the unit and rounded up (factorOf).
	unitCentinanos = 500
	// copyFactor is the factor of everything not listed below, all
	// measured at under 5 ns a byte: fetching a column, 0.32 ns a byte;
	// copying and ||, 0.30; =, 0.33; length, 0.95; btrim with 16
	// characters, 4.1; = ANY, 0.76; && over 50 labels each side, 0.20 per
	// byte of the pairs it compares; to_char, and numeric + - %. Equality
	// of text is a byte comparison: for a deterministic collation, texteq
	// and textne compare the lengths and then memcmp the bytes (varlena.c of
	// Postgres 18, lines 1739 to 1790), and = ANY, IN, IS DISTINCT FROM,
	// NULLIF, a simple CASE and the array operators all call texteq
	// (arrayfuncs.c takes the element type's equality from the type cache).
	// The collations a filter can reach are the database's default, which
	// is deterministic, and the "C" of collate.go; a user cannot write
	// COLLATE. Ordering text is a byte comparison too, under that "C"
	// (varstr_cmp, line 1666, takes memcmp for it): 0.16 ns a byte
	// measured under glibc, against seconds for one comparison without it.
	copyFactor = 1
	// upperCentinanos and lowerCentinanos are case mapping at its worst,
	// where characters expand: ICU's upper of ΐ took 25.5 ns per input
	// byte, its lower of İ 20.5 (ASCII 2.6 to 3.9, 4-byte text 5.0 to
	// 5.6).
	upperCentinanos = 2550
	lowerCentinanos = 2048
	// likeCentinanos and likePatternCentinanos: LIKE took 0.94 + 0.65·m ns
	// per byte of its subject for a pattern of m bytes (82.9 ns at m =
	// 128). ILIKE case-maps its subject with lower and then matches the
	// result, up to caseExpansion times longer (it took 87.0 ns a byte at m
	// = 128, and 3.4 to 5.3 with a short pattern).
	likeCentinanos        = 94
	likePatternCentinanos = 65
	// searchCentinanos and searchPatternCentinanos: strpos and position
	// took 0.41 + 0.31·m ns per byte for a needle of m bytes (40.0 at m =
	// 128).
	searchCentinanos        = 41
	searchPatternCentinanos = 31
	// mulDigitsPerUnit: numeric * and / cost the product of their
	// operands' digits; two 2,000-digit numbers multiplied in 10.6 µs, about
	// a·b/1,900 units, charged a·b/1,024.
	mulDigitsPerUnit = 1024
)

// columnBytes are the most bytes a column's value has: description,
// title, project and labels from the server's limits at 4 bytes a
// character; every other column is a fixed-size value of smallBytes.
var columnBytes = map[string]int64{
	"description": 80_000,
	"title":       2_000,
	"project":     labelBytes,
	"labels":      labelsCount * labelBytes,
}

// columnWeights and plainColumnWeight are the plan model's weights
// (planSize), for maxPlanNodes. api.tasks reads gray.tasks_computed behind
// a fence (migration 0011): a sub-query ending in OFFSET 0, which Postgres
// plans on its own and never flattens into the filter's query. It computes
// each column the filter names once a row, its whole expression, and
// leaves out the rest; above it, every reference to a column, and every
// copy of one that BETWEEN, an IN Postgres does not build as one = ANY, or
// the filter's own text makes, refers to the sub-query's output, one node.
// So planSize charges each column the filter names its weight once, and
// every reference and every copy plainColumnWeight. That rests on the
// fence computing a column once a row however often the filter names it,
// which TestColumnsMatchTheView (internal/store) holds: a second reference
// adds at most two nodes, and so does a copy that BETWEEN, IN or CASE
// makes, and without the OFFSET 0 the second-reference check fails.
//
// A weight is the most the column's first reference added to the plan of
// Postgres 18, as debug_print_plan prints it, beyond a filter that names
// id, in TestColumnsMatchTheView's databases: an empty one, and three
// seeded shapes, each with statistics and without. A plan's shape follows
// the statistics, and its nodes with it: labels measured 72 to 92, project
// 2 to 6, is_overdue 125 to 127, is_ready 23 to 29, due_date 16,
// is_recurring 1 to 3, and every other column at most 2. Each weight is
// that most plus a quarter, rounded up, for shapes no fixture made. The
// labels are a subquery, planned and started once, with the membership
// InitPlans of the task_labels and labels policies.
//
// What maxPlanNodes bounds, and why it cannot bind. planSize counts no
// operand more often than maxExpandedNodes' count does (planCopiesOf never
// returns more than copiesOf), and each node at most 3: a column
// reference 3, a date keyword 2, and any other node 1, but a CASE, which
// adds 3 for each WHEN of a simple CASE, whose own nodes, at least 3, are
// counted too, and 1 for a missing ELSE, against its own node. So the
// expanded tree's nodes count at most 4 times: 8,000, as maxExpandedNodes
// allows 2,000. The columns' weights beyond plainColumnWeight, every
// column named, add 325, and planAroundAFilter 32. No filter Parse accepts
// counts more than 8,357, a fifth of maxPlanNodes: the expanded-size budget
// refuses first, and the plan budget never does. It stays as the stated
// bound on what Postgres plans before the first row, which would bind again
// if maxExpandedNodes rose past about 9,900, if the weights grew past the
// room the expanded budget leaves, or if the fence went and each reference
// brought its column's expression again. FuzzParse holds every count to 4
// times the evaluated size plus 357.
//
// Planning and starting a filter took about 0.18 µs per weighted node on
// the reference machine with JIT off, measured before the fence, when
// every reference brought its column's expression (is_overdue, is_ready,
// due_date, 960 references each), so maxPlanNodes is about 7 ms there, a
// third of the 20 ms a filter may spend before its first row, and 8,357
// about 1.5 ms. With JIT on, 160 references to is_overdue compiled for 4.1
// s, and 800 to priority for 1.2 s: no bound on the plan that ordinary
// filters fit under keeps compilation short, so the server turns JIT off
// for every transaction and again for every filter (internal/db,
// firstStatement; internal/store, filterquery.go).
var columnWeights = map[string]int{
	"labels":       115,
	"project":      8,
	"due_date":     20,
	"is_overdue":   159,
	"is_ready":     37,
	"is_recurring": 4,
}

// plainColumnWeight is the weight of a column columnWeights does not list,
// whose first reference measured at most 2 nodes, and what planSize charges
// every reference and every copy of any column, which measured at most 2.
const plainColumnWeight = 3

// costClass is how a function's result size and own cost are computed.
type costClass int

const (
	// costFixed: a fixed-size result, computed by reading its inputs once.
	costFixed costClass = iota
	// costScan: a small result (a number or boolean), computed by
	// reading its inputs once.
	costScan
	// costCaseMap: upper and lower, caseExpansion times as long as the
	// input, at upperCentinanos or lowerCentinanos.
	costCaseMap
	// costTrim: no longer than the string, read once.
	costTrim
	// costSlice: left, right, substr and substring: no longer than the
	// string, or than 4 bytes for each character of a constant,
	// non-negative count.
	costSlice
	// costSearch: strpos and position, at the search factor for the
	// needle's length.
	costSearch
	// costToChar: at most toCharItemBytes per byte of the format.
	costToChar
	// costNumber: abs, ceil and floor, as long as the number.
	costNumber
	// costRound: the number and up to maxRoundPlaces digits more.
	costRound
	// costLabelsHeader: array_length and cardinality read the array's
	// header only.
	costLabelsHeader
	// costLabelsScan: array_position compares each label with the value.
	costLabelsScan
)

// Types, for proving that IN builds a single = ANY: Postgres does when the
// items with no column in them share a common type with the left side and
// that type has an array type (transformAExprIn); then it evaluates the
// left side once. A filter's IN is proven when every item is an untyped
// literal (string or NULL, which takes the left side's type) or has the
// left side's own type, or the left side and every item are integers or
// numerics, whose common type is the widest of them.
var (
	// columnTypes are the types of the columns of api.tasks.
	columnTypes = map[string]string{
		"id": "uuid", "title": "text", "description": "text", "project": "text",
		"labels": "text[]", "priority": "int2", "due_date": "date", "due_time": "time",
		"is_overdue": "bool", "is_ready": "bool", "is_recurring": "bool",
		"completed_at": "timestamptz", "created_at": "timestamptz", "updated_at": "timestamptz",
	}
	// keywordTypes are the types of the date keywords.
	keywordTypes = map[string]string{
		"SVFOP_CURRENT_DATE": "date", "SVFOP_CURRENT_TIME": "timetz", "SVFOP_CURRENT_TIME_N": "timetz",
		"SVFOP_CURRENT_TIMESTAMP": "timestamptz", "SVFOP_CURRENT_TIMESTAMP_N": "timestamptz",
		"SVFOP_LOCALTIME": "time", "SVFOP_LOCALTIME_N": "time",
		"SVFOP_LOCALTIMESTAMP": "timestamp", "SVFOP_LOCALTIMESTAMP_N": "timestamp",
	}
	// numberTypes have a common type among themselves: the widest.
	numberTypes = setOf("int2", "int4", "int8", "numeric")
	// inLeftTypesNeedingProof are the types whose IN must be proven a
	// single = ANY: with time or interval items, Postgres finds no common
	// type and copies the left side once per item.
	inLeftTypesNeedingProof = setOf("time", "timetz", "interval")
)
