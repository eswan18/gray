package filter

// This file is the allowlist, as data, apart from the code that walks the
// tree (filter.go), so that it can be audited on its own. A filter may
// contain only what is listed here; anything else is refused, including
// what a later version of the parser adds. The authority for the list is
// section 9.2 of the server design. Nothing here may be added without
// checking that it is free of side effects, uses bounded memory, and reads
// nothing but its arguments: the expression runs as the user, and anything
// else it could reach is another user's data or the server's session.
//
// Names are as the parser gives them, which is not always as the user
// writes them: the parser folds unquoted names to lower case, spells
// keyword types and SQL-syntax functions with their internal pg_catalog
// names, and writes LIKE as ~~.

// Columns are the column names of api.tasks, in order. A filter may name
// these columns, unqualified, and no others: not a system column such as
// ctid, and not the row itself.
var Columns = []string{"id", "title", "description", "project", "labels", "priority",
	"due_date", "due_time", "is_overdue", "is_ready", "is_recurring",
	"completed_at", "created_at", "updated_at"}

var columns = setOf(Columns...)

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
	"A_ArrayExpr",      // ARRAY[...]
	"A_Indirection",    // a subscript, x[i]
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

// aExprKinds are the kinds of A_Expr a filter may use, each a comparison
// of its operands: the operators below, = ANY(array) and = ALL(array),
// IS [NOT] DISTINCT FROM, NULLIF, [NOT] IN (list), [NOT] LIKE, [NOT] ILIKE
// and [NOT] BETWEEN. Not SIMILAR TO, and not BETWEEN SYMMETRIC.
var aExprKinds = setOf(
	"AEXPR_OP", "AEXPR_OP_ANY", "AEXPR_OP_ALL", "AEXPR_DISTINCT",
	"AEXPR_NOT_DISTINCT", "AEXPR_NULLIF", "AEXPR_IN", "AEXPR_LIKE",
	"AEXPR_ILIKE", "AEXPR_BETWEEN", "AEXPR_NOT_BETWEEN",
)

// Operators, by name, unqualified. Postgres resolves an operator through
// the search path, which runs filters with only pg_catalog on it, so each
// name means pg_catalog's operators: on the types a filter can produce,
// they compare, compute arithmetic, concatenate, or match patterns, with no
// side effects. Concatenation's result is no longer than its operands
// together, which are bounded by the row and the filter's own text.
var (
	comparisonOperators = []string{"=", "<>", "<", "<=", ">", ">="}
	// LIKE, ILIKE and their negations, as the parser names them, and the
	// regular-expression matches.
	matchOperators = []string{"~~", "~~*", "!~~", "!~~*", "~", "~*", "!~", "!~*"}
	// arithmeticOperators: +, -, *, /, %. Not ^, |/, ||/, @ or the bitwise
	// operators, which the design does not list.
	arithmeticOperators = []string{"+", "-", "*", "/", "%"}
	// arrayOperators: contains, is contained by, overlaps.
	arrayOperators = []string{"@>", "<@", "&&"}

	// binaryOperators may join two operands.
	binaryOperators = setOf(concat(comparisonOperators, matchOperators,
		arithmeticOperators, arrayOperators, []string{"||"})...)
	// prefixOperators may stand before one operand.
	prefixOperators = setOf("+", "-")
	// quantifiedOperators may be used with ANY or ALL: those that answer
	// true or false of two values.
	quantifiedOperators = setOf(concat(comparisonOperators, matchOperators)...)
)

// booleanTests are the tests IS [NOT] TRUE and IS [NOT] FALSE. Not
// IS [NOT] UNKNOWN, which the design does not list.
var booleanTests = setOf("IS_TRUE", "IS_NOT_TRUE", "IS_FALSE", "IS_NOT_FALSE")

// Casts. A cast runs the target type's input function, or a cast function
// between two built-in types; for these types, those only parse and
// convert, with results of bounded size. Not the reg* types, which look
// names up in the catalog, nor oid, name, xml, json, jsonb, bytea, money,
// char, varchar, smallint or the floating-point types.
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
	// array of: text[] only.
	arrayCastTypes = setOf("text")
)

// dateKeywords are the SQL keywords a filter may use, as the parser names
// them: CURRENT_DATE, CURRENT_TIME, CURRENT_TIMESTAMP, LOCALTIME and
// LOCALTIMESTAMP, the last four with or without a precision, as in
// CURRENT_TIME(3). Each reads the transaction's clock. Not CURRENT_USER,
// SESSION_USER, USER, CURRENT_ROLE, CURRENT_CATALOG or CURRENT_SCHEMA,
// which describe the session rather than the user's tasks.
var dateKeywords = setOf(
	"SVFOP_CURRENT_DATE",
	"SVFOP_CURRENT_TIME", "SVFOP_CURRENT_TIME_N",
	"SVFOP_CURRENT_TIMESTAMP", "SVFOP_CURRENT_TIMESTAMP_N",
	"SVFOP_LOCALTIME", "SVFOP_LOCALTIME_N",
	"SVFOP_LOCALTIMESTAMP", "SVFOP_LOCALTIMESTAMP_N",
)

// functions a filter may call by name, unqualified, with positional
// arguments only and no aggregate or window clause. Postgres finds an
// unqualified function through the search path, which runs filters with
// only pg_catalog on it (functions are never found in pg_temp), so each
// name means pg_catalog's functions of that name. Each is free of side
// effects, reads nothing but its arguments and the transaction's clock,
// and returns one value of bounded size. Any function added must be
// checked for the same properties; see section 9.2 of the server design
// for what is deliberately absent (set_config, current_setting, pg_sleep,
// the advisory locks, pg_notify, the large-object and file functions, and
// repeat, lpad, rpad and replace, whose results can grow without bound).
var functions = setOf(concat(
	// Dates and times: fixed-size results; to_char's is bounded by the
	// length of its format.
	[]string{"now", "date_trunc", "date_part", "extract", "age", "make_date",
		"make_interval", "to_char"},
	// Strings: results no longer than their arguments together. trim is
	// SQL syntax, below; there is no function called trim.
	[]string{"lower", "upper", "length", "char_length", "btrim", "ltrim",
		"rtrim", "substring", "substr", "left", "right", "position", "strpos",
		"concat", "starts_with"},
	// Numbers.
	[]string{"abs", "round", "ceil", "floor"},
	// Arrays: sizes and searches, which return one number.
	[]string{"array_length", "cardinality", "array_position"},
)...)

// sqlSyntaxFunctions are the functions a filter may call through SQL
// syntax. For these forms the parser itself writes the call as
// pg_catalog.<name>, marked as SQL syntax, which is the only
// schema-qualified name a filter may contain. Each maps to the form the
// user writes; each function is also on the list above. Every other
// SQL-syntax form is refused: AT TIME ZONE and AT LOCAL (timezone),
// OVERLAY, NORMALIZE, IS NORMALIZED, COLLATION FOR, SYSTEM_USER,
// XMLEXISTS and OVERLAPS.
var sqlSyntaxFunctions = map[string]string{
	"extract":   "EXTRACT(field FROM source)",
	"btrim":     "TRIM([BOTH] [characters] FROM string), or TRIM(string [, characters])",
	"ltrim":     "TRIM(LEADING [characters] FROM string)",
	"rtrim":     "TRIM(TRAILING [characters] FROM string)",
	"substring": "SUBSTRING(string FROM start FOR count), and its FROM pattern and SIMILAR forms",
	"position":  "POSITION(substring IN string)",
}

func setOf(names ...string) map[string]bool {
	set := make(map[string]bool, len(names))
	for _, n := range names {
		set[n] = true
	}
	return set
}

func concat(lists ...[]string) []string {
	var all []string
	for _, l := range lists {
		all = append(all, l...)
	}
	return all
}
