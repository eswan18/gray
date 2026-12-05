package filter

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The allowlist is users' SQL's security boundary, so a change to it must be
// seen, not merely pass: a function, operator, cast target, type, keyword or
// kind of node added to it, or a rule loosened, passes every test that
// checks only what is refused today. These tests pin it exactly. When one
// fails, the allowlist changed: update the want lists only once the change
// has been reviewed as a security change (api/CLAUDE.md, "Never add a function
// or operator to the filter allowlist without a measured cost factor and a
// size bound").
//
// They pin what a filter may contain and how each piece is bounded, never
// the cost model's weights or the plan budget (columnWeights, maxPlanNodes),
// which have tests of their own.

// sortedKeys returns m's keys in order.
func sortedKeys[V any](m map[string]V) []string {
	return slices.Sorted(maps.Keys(m))
}

// costClassNames name each costClass for the signatures below.
var costClassNames = map[costClass]string{
	costFixed:        "fixed",
	costScan:         "scan",
	costCaseMap:      "case map",
	costTrim:         "trim",
	costSlice:        "slice",
	costSearch:       "search",
	costToChar:       "to_char",
	costNumber:       "number",
	costRound:        "round",
	costLabelsHeader: "labels header",
	costLabelsScan:   "labels scan",
}

// argSignature writes one argument's rule: what it may be and its bounds.
func argSignature(a arg) string {
	switch a.kind {
	case anyArg:
		return "any"
	case stringArg:
		if a.maxBytes > 0 {
			return fmt.Sprintf("string<=%d", a.maxBytes)
		}
		return "string"
	case intArg:
		return fmt.Sprintf("int[%d..%d]", a.min, a.max)
	case numberArg:
		return "number<=" + strconv.FormatFloat(a.maxAbs, 'f', -1, 64)
	case fieldArg:
		return "field{" + strings.Join(sortedKeys(a.names), ",") + "}"
	case labelsArg:
		return "labels"
	}
	return fmt.Sprintf("unknown kind %d", a.kind)
}

// functionSignature writes a function's whole rule: each form it may take,
// what it returns, and how its cost is bounded.
func functionSignature(name string, f function) string {
	var forms []string
	for _, form := range f.forms {
		var args []string
		for _, a := range form {
			args = append(args, argSignature(a))
		}
		forms = append(forms, "("+strings.Join(args, ", ")+")")
	}
	returns := f.returns
	if returns == "" {
		returns = "?"
	}
	cost, ok := costClassNames[f.cost]
	if !ok {
		cost = fmt.Sprintf("cost class %d", f.cost)
	}
	return fmt.Sprintf("%s %s -> %s [%s]", name, strings.Join(forms, " | "), returns, cost)
}

var operandRuleNames = map[operands]string{
	anyOperands:    "any",
	scalarOperands: "scalar",
	patternOperand: "pattern",
	arrayOperands:  "array",
}

func TestTheAllowlistIsExactly(t *testing.T) {
	const changed = "the filter allowlist changed: review it as a security change, then update this list"

	assert.Equal(t, []string{"id", "title", "description", "project", "labels", "priority",
		"due_date", "due_time", "is_overdue", "is_ready", "is_recurring",
		"completed_at", "created_at", "updated_at"}, Columns, changed)
	assert.Equal(t, sortedKeys(columns), slices.Sorted(slices.Values(Columns)))
	assert.Equal(t, []string{"description", "labels", "project", "title"}, sortedKeys(columnRefLimits), changed)
	assert.Equal(t, "labels", labelsColumn, changed)
	assert.Equal(t, []string{"description", "id", "labels", "project", "title"}, sortedKeys(textColumns), changed)
	assert.Equal(t, []string{"btrim", "left", "lower", "ltrim", "right", "rtrim", "substr", "substring",
		"to_char", "upper"}, sortedKeys(textFunctions), changed)

	assert.Equal(t, []string{"A_ArrayExpr", "A_Const", "A_Expr", "A_Indirection", "BoolExpr", "BooleanTest",
		"CaseExpr", "CoalesceExpr", "ColumnRef", "FuncCall", "MinMaxExpr", "NullTest", "SQLValueFunction",
		"TypeCast"}, sortedKeys(exprKinds), changed)
	var fields []string
	for _, kind := range sortedKeys(nodeFields) {
		fields = append(fields, kind+": "+strings.Join(nodeFields[kind], ", "))
	}
	assert.Equal(t, []string{
		"A_ArrayExpr: elements, location",
		"A_Const: ival, fval, boolval, sval, isnull, location",
		"A_Expr: kind, name, lexpr, rexpr, location",
		"A_Indices: uidx",
		"A_Indirection: arg, indirection",
		"BoolExpr: boolop, args, location",
		"BooleanTest: arg, booltesttype, location",
		"CaseExpr: arg, args, defresult, location",
		"CaseWhen: expr, result, location",
		"CoalesceExpr: args, location",
		"ColumnRef: fields, location",
		"FuncCall: funcname, args, funcformat, location",
		"Integer: ival",
		"List: items",
		"MinMaxExpr: op, args, location",
		"NullTest: arg, nulltesttype, location",
		"SQLValueFunction: op, typmod, location",
		"String: sval",
		"TypeCast: arg, type_name, location",
	}, fields, changed)
	assert.Equal(t, []string{"names", "typemod", "array_bounds", "location"}, typeNameFields, changed)

	assert.Equal(t, []string{"AND_EXPR", "NOT_EXPR", "OR_EXPR"}, sortedKeys(boolOps), changed)
	assert.Equal(t, []string{"IS_NOT_NULL", "IS_NULL"}, sortedKeys(nullTests), changed)
	assert.Equal(t, []string{"IS_FALSE", "IS_NOT_FALSE", "IS_NOT_TRUE", "IS_TRUE"}, sortedKeys(booleanTests), changed)
	assert.Equal(t, []string{"IS_GREATEST", "IS_LEAST"}, sortedKeys(minMaxOps), changed)
	assert.Equal(t, "COERCE_EXPLICIT_CALL", explicitCall, changed)
	assert.Equal(t, "COERCE_SQL_SYNTAX", sqlSyntaxCall, changed)

	var ops []string
	for _, op := range sortedKeys(binaryOperators) {
		rule, ok := operandRuleNames[binaryOperators[op]]
		require.True(t, ok, "operator %s has a rule this test does not know", op)
		ops = append(ops, op+" "+rule)
	}
	assert.Equal(t, []string{
		"!~~ pattern", "!~~* pattern", "% scalar", "&& array", "* scalar", "+ scalar", "- scalar",
		"/ scalar", "< any", "<= any", "<> any", "<@ array", "= any", "> any", ">= any", "@> array",
		"|| scalar", "~~ pattern", "~~* pattern",
	}, ops, changed)
	assert.Equal(t, []string{"+", "-"}, sortedKeys(prefixOperators), changed)
	assert.Equal(t, []string{"<", "<=", "<>", "=", ">", ">="}, sortedKeys(quantifiedOperators), changed)
	var kinds []string
	for _, kind := range sortedKeys(aExprKindOperators) {
		kinds = append(kinds, kind+": "+strings.Join(aExprKindOperators[kind], ", "))
	}
	assert.Equal(t, []string{
		"AEXPR_BETWEEN: BETWEEN",
		"AEXPR_DISTINCT: =",
		"AEXPR_ILIKE: ~~*, !~~*",
		"AEXPR_IN: =, <>",
		"AEXPR_LIKE: ~~, !~~",
		"AEXPR_NOT_BETWEEN: NOT BETWEEN",
		"AEXPR_NOT_DISTINCT: =",
		"AEXPR_NULLIF: =",
		"AEXPR_OP: ",
		"AEXPR_OP_ALL: ",
		"AEXPR_OP_ANY: ",
	}, kinds, changed)

	assert.Equal(t, []string{"bool", "date", "int4", "int8", "interval", "numeric", "text", "time", "timestamp",
		"timestamptz"}, sortedKeys(castTypes), changed)
	assert.Equal(t, []string{"bool", "int4", "int8", "interval", "numeric", "time", "timestamp", "timestamptz"},
		sortedKeys(keywordCastTypes), changed)
	assert.Equal(t, []string{"text"}, sortedKeys(arrayCastTypes), changed)
	assert.Equal(t, "numeric", numericType, changed)
	assert.Equal(t, []string{"int4", "int8"}, sortedKeys(integerCastTypes), changed)

	var keywords []string
	for _, k := range sortedKeys(dateKeywords) {
		keywords = append(keywords, fmt.Sprintf("%s precision=%t", k, dateKeywords[k]))
	}
	assert.Equal(t, []string{
		"SVFOP_CURRENT_DATE precision=false",
		"SVFOP_CURRENT_TIME precision=false",
		"SVFOP_CURRENT_TIMESTAMP precision=false",
		"SVFOP_CURRENT_TIMESTAMP_N precision=true",
		"SVFOP_CURRENT_TIME_N precision=true",
		"SVFOP_LOCALTIME precision=false",
		"SVFOP_LOCALTIMESTAMP precision=false",
		"SVFOP_LOCALTIMESTAMP_N precision=true",
		"SVFOP_LOCALTIME_N precision=true",
	}, keywords, changed)

	var sigs []string
	for _, name := range sortedKeys(functions) {
		sigs = append(sigs, functionSignature(name, functions[name]))
	}
	assert.Equal(t, wantFunctions, sigs, changed)
	var syntax []string
	for _, name := range sortedKeys(sqlSyntaxFunctions) {
		syntax = append(syntax, name+" "+sqlSyntaxFunctions[name])
	}
	assert.Equal(t, []string{"btrim TRIM", "extract EXTRACT", "ltrim TRIM", "position POSITION",
		"rtrim TRIM", "substring SUBSTRING"}, syntax, changed)
}

// wantFunctions is every function a filter may call, with every form it
// may take and the bounds on each argument.
var wantFunctions = []string{
	"abs (any) -> ? [number]",
	"age (any) | (any, any) -> interval [fixed]",
	"array_length (labels, int[1..1]) -> int4 [labels header]",
	"array_position (labels, string) -> int4 [labels scan]",
	"btrim (any) | (any, string<=16) -> text [trim]",
	"cardinality (labels) -> int4 [labels header]",
	"ceil (any) -> ? [number]",
	"char_length (any) -> int4 [scan]",
	"date_part (field{century,day,decade,dow,doy,epoch,hour,isodow,isoyear,julian,microseconds,millennium," +
		"milliseconds,minute,month,quarter,second,timezone,timezone_hour,timezone_minute,week,year}, any) -> ? [fixed]",
	"date_trunc (field{century,day,decade,hour,microseconds,millennium,milliseconds,minute,month,quarter,second," +
		"week,year}, any) -> ? [fixed]",
	"extract (field{century,day,decade,dow,doy,epoch,hour,isodow,isoyear,julian,microseconds,millennium," +
		"milliseconds,minute,month,quarter,second,timezone,timezone_hour,timezone_minute,week,year}, any) -> numeric [fixed]",
	"floor (any) -> ? [number]",
	"left (any, int[-100000..100000]) -> text [slice]",
	"length (any) -> int4 [scan]",
	"lower (any) -> text [case map]",
	"ltrim (any) | (any, string<=16) -> text [trim]",
	"make_date (any, any, any) -> date [fixed]",
	"make_interval () | (number<=1000000) | (number<=1000000, number<=1000000) | " +
		"(number<=1000000, number<=1000000, number<=1000000) | " +
		"(number<=1000000, number<=1000000, number<=1000000, number<=1000000) | " +
		"(number<=1000000, number<=1000000, number<=1000000, number<=1000000, number<=1000000) | " +
		"(number<=1000000, number<=1000000, number<=1000000, number<=1000000, number<=1000000, number<=1000000) | " +
		"(number<=1000000, number<=1000000, number<=1000000, number<=1000000, number<=1000000, number<=1000000, " +
		"number<=1000000) -> interval [fixed]",
	"now () -> timestamptz [fixed]",
	"position (any, string<=128) -> int4 [search]",
	"right (any, int[-100000..100000]) -> text [slice]",
	"round (any) | (any, int[-100..100]) -> ? [round]",
	"rtrim (any) | (any, string<=16) -> text [trim]",
	"starts_with (any, string) -> bool [scan]",
	"strpos (any, string<=128) -> int4 [search]",
	"substr (any, int[-100000..100000]) | (any, int[-100000..100000], int[-100000..100000]) -> text [slice]",
	"substring (any, int[-100000..100000]) | (any, int[-100000..100000], int[-100000..100000]) -> text [slice]",
	"to_char (any, string<=64) -> text [to_char]",
	"upper (any) -> text [case map]",
}

// textFunctions are where Parse learns that a call yields text: mayBeText
// refuses a cast of one to numeric, which would read an exponent from a
// user's text, and collate.go orders one under COLLATE "C". So every
// function that returns text must be on it, and only those.
func TestTextFunctionsAreTheFunctionsThatReturnText(t *testing.T) {
	for _, name := range sortedKeys(functions) {
		assert.Equal(t, functions[name].returns == "text", textFunctions[name],
			"%s returns %q but textFunctions has it %t", name, functions[name].returns, textFunctions[name])
	}
	for _, name := range sortedKeys(textFunctions) {
		_, ok := functions[name]
		assert.True(t, ok, "%s is in textFunctions but not on the allowlist", name)
	}
}

// callOf writes a call of name in form, with an argument each rule accepts:
// title for any value, so that the call yields text a user wrote.
func callOf(name string, form []arg) string {
	var args []string
	for _, a := range form {
		switch a.kind {
		case anyArg:
			args = append(args, "title")
		case stringArg:
			args = append(args, "'x'")
		case intArg:
			args = append(args, strconv.FormatInt(min(max(1, a.min), a.max), 10))
		case numberArg:
			args = append(args, "1")
		case fieldArg:
			args = append(args, "'"+sortedKeys(a.names)[0]+"'")
		case labelsArg:
			args = append(args, "labels")
		}
	}
	return name + "(" + strings.Join(args, ", ") + ")"
}

// Whatever a function's place on the lists, a call of one that returns
// text, in every form it may take, is treated as text: a cast of it to
// numeric is refused, and an ordering of it compares bytes. (right(title,
// 20)::numeric passed every other test when right was missing from
// textFunctions: a 131,072-digit number from an eight-character title,
// multiplied with no interrupt.)
func TestEveryCallThatReturnsTextIsText(t *testing.T) {
	checked := 0
	for _, name := range sortedKeys(functions) {
		if functions[name].returns != "text" {
			continue
		}
		for _, form := range functions[name].forms {
			call := callOf(name, form)
			for _, cast := range []string{`(` + call + `)::numeric > 0`, `CAST(` + call + ` AS decimal) > 0`,
				`coalesce(` + call + `, '0')::numeric > 0`} {
				_, err := Parse(cast)
				fe := requireNotAllowed(t, err, cast)
				assert.Contains(t, fe.Message, "a filter can cast to numeric only a number, not text", cast)
			}
			ordering := call + ` < 'a'`
			e, err := Parse(ordering)
			require.NoError(t, err, ordering)
			assert.Contains(t, e.SQL(), `COLLATE "C"`, ordering)
			checked++
		}
	}
	assert.Greater(t, checked, 10)
}

// COALESCE, GREATEST, LEAST, NULLIF and CASE yield one of their operands,
// so any of them with text among its operands is text: a cast of it to
// numeric is refused wherever the text stands.
func TestValuesThatMayYieldTextAreNotCastToNumeric(t *testing.T) {
	for _, input := range []string{
		`coalesce(title, '')::numeric > 0`,
		`coalesce(priority::text, description)::numeric > 0`,
		`coalesce(NULL, NULL, labels[1])::numeric > 0`,
		`greatest(title, '0')::numeric > 0`,
		`greatest('0', '1', project)::numeric > 0`,
		`least('1', description)::numeric > 0`,
		`least(right(title, 3), '9')::numeric > 0`,
		`nullif(title, 'x')::numeric > 0`,
		`CASE WHEN is_ready THEN 1::text ELSE title END::numeric > 0`,
		`greatest(coalesce(NULL, CASE WHEN true THEN lower(title) END), '1')::numeric > 0`,
	} {
		_, err := Parse(input)
		fe := requireNotAllowed(t, err, input)
		assert.Contains(t, fe.Message, "a filter can cast to numeric only a number, not text", input)
	}
	// Of numbers alone, they may be.
	for _, input := range []string{
		`coalesce(priority, 0)::numeric > 0`,
		`greatest(priority, 1)::numeric > 0`,
		`least('1', 2)::numeric > 0`,
	} {
		_, err := Parse(input)
		assert.NoError(t, err, input)
	}
}

// A type a user spells with SQL keywords is written pg_catalog.<name> by
// the parser, and a user may write that too; under any other schema the
// same name could be a type of its own (in pg_temp, say, where PUBLIC's
// TEMP privilege may not be revocable on Neon), so it is refused.
func TestKeywordCastTypesResolveOnlyInPgCatalog(t *testing.T) {
	for _, name := range sortedKeys(keywordCastTypes) {
		_, err := Parse(`NULL::pg_catalog.` + name + ` IS NULL`)
		assert.NoError(t, err, "pg_catalog.%s", name)
		for _, schema := range []string{"public", "pg_temp", "gray", "api", "a", `"pg_catalog "`} {
			for _, input := range []string{
				`NULL::` + schema + `.` + name + ` IS NULL`,
				`CAST(NULL AS ` + schema + `.` + name + `) IS NULL`,
			} {
				_, err := Parse(input)
				fe := requireNotAllowed(t, err, input)
				assert.Contains(t, fe.Message, "cannot cast to a schema-qualified type in a filter", input)
			}
		}
	}
}

// The reg* types look names up in the catalog: a cast to one probes for a
// role, a relation, a function or a schema by name. None may be cast to,
// alone, qualified or as an array.
func TestNoCastToAnObjectIdentifierType(t *testing.T) {
	for _, name := range []string{"regclass", "regcollation", "regconfig", "regdictionary", "regnamespace",
		"regoper", "regoperator", "regproc", "regprocedure", "regrole", "regtype", "oid", "xid", "cid", "tid",
		"xid8", "pg_lsn", "name"} {
		for _, input := range []string{
			`'gray_app'::` + name + ` IS NULL`,
			`CAST('gray_app' AS ` + name + `) IS NULL`,
			`'{gray_app}'::` + name + `[] IS NULL`,
			`'gray_app'::pg_catalog.` + name + ` IS NULL`,
		} {
			_, err := Parse(input)
			fe := requireNotAllowed(t, err, input)
			assert.Contains(t, fe.Message, "cannot cast to", input)
		}
	}
}
