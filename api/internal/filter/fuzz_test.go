package filter_test

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/eswan18/gray/api/internal/filter"
	"github.com/eswan18/gray/api/internal/filter/pgparse"
)

// FuzzParse checks properties that hold for any input: Parse never panics
// or crashes; an error is a *filter.Error that names no more than the
// input has; and accepted input rebuilds to SQL that Parse accepts again,
// unchanged, and that an independent check of its tree finds safe.
func FuzzParse(f *testing.F) {
	for _, s := range accepted {
		f.Add(s)
	}
	for _, r := range rejected {
		f.Add(r.input)
	}
	f.Fuzz(func(t *testing.T, input string) {
		e, err := filter.Parse(input)
		if err != nil {
			var fe *filter.Error
			if !errors.As(err, &fe) {
				t.Fatalf("Parse(%q) returned %T, not a *filter.Error: %v", input, err, err)
			}
			switch fe.Kind {
			case filter.KindSyntax, filter.KindNotAllowed, filter.KindTooLarge:
			default:
				t.Fatalf("Parse(%q): unknown kind %q", input, fe.Kind)
			}
			if fe.Message == "" {
				t.Fatalf("Parse(%q): empty message", input)
			}
			if fe.Position < 0 || fe.Position > utf8.RuneCountInString(input)+1 {
				t.Fatalf("Parse(%q): position %d is outside the input", input, fe.Position)
			}
			if e.SQL() != "" {
				t.Fatalf("Parse(%q) failed but returned SQL %q", input, e.SQL())
			}
			return
		}
		sql := e.SQL()
		if sql == "" {
			t.Fatalf("Parse(%q) succeeded with no SQL", input)
		}
		if problems := sqlProblems(sql); len(problems) > 0 {
			t.Fatalf("Parse(%q) rebuilt unsafe SQL %q: %v", input, sql, problems)
		}
		again, err := filter.Parse(sql)
		if err != nil {
			t.Fatalf("Parse(%q) rebuilt %q, which Parse refuses: %v", input, sql, err)
		}
		if again.SQL() != sql {
			t.Fatalf("Parse(%q) rebuilt %q, which rebuilds to %q", input, sql, again.SQL())
		}
		if problem := independentCheck(sql); problem != "" {
			t.Fatalf("Parse(%q) accepted SQL %q whose tree has %s", input, sql, problem)
		}
	})
}

// independentCheck parses sql and walks its tree with lists written apart
// from the package's own, so that a mistake in the package's walker is not
// mirrored here. It returns what it finds wrong, or "".
func independentCheck(sql string) string {
	tree, err := pgparse.ParseWhere(sql)
	if err != nil {
		return "a parse error: " + err.Error()
	}
	problem := ""
	err = pgparse.Walk(tree, func(n *pgparse.Node, depth int) error {
		kind := pgparse.Kind(n)
		if !safeKinds[kind] {
			problem = "a " + kind + " node"
			return errStop
		}
		if depth > 50 {
			problem = "depth over 50"
			return errStop
		}
		switch kind {
		case "String":
			s := strings.ToLower(n.GetString_().GetSval())
			for _, bad := range forbiddenFragments {
				if strings.Contains(s, bad) {
					problem = "the name " + s
					return errStop
				}
			}
		case "FuncCall":
			fc := n.GetFuncCall()
			names := fc.GetFuncname()
			switch {
			case len(names) == 1 && fc.GetFuncformat().String() == "COERCE_EXPLICIT_CALL":
			case len(names) == 2 && names[0].GetString_().GetSval() == "pg_catalog" &&
				fc.GetFuncformat().String() == "COERCE_SQL_SYNTAX":
			default:
				problem = "a qualified or unusual function call"
				return errStop
			}
			if fc.GetOver() != nil || fc.GetAggFilter() != nil || len(fc.GetAggOrder()) > 0 ||
				fc.GetAggStar() || fc.GetAggDistinct() || fc.GetAggWithinGroup() || fc.GetFuncVariadic() {
				problem = "an aggregate or window call"
				return errStop
			}
			if !safeFunctions[names[len(names)-1].GetString_().GetSval()] {
				problem = "the function " + names[len(names)-1].GetString_().GetSval()
				return errStop
			}
		case "ColumnRef":
			fields := n.GetColumnRef().GetFields()
			if len(fields) != 1 || !safeColumns[fields[0].GetString_().GetSval()] {
				problem = "a column reference that is not one listed column"
				return errStop
			}
		case "TypeCast":
			tn := n.GetTypeCast().GetTypeName()
			names := tn.GetNames()
			last := names[len(names)-1].GetString_().GetSval()
			if !safeTypes[last] || len(names) > 2 ||
				(len(names) == 2 && names[0].GetString_().GetSval() != "pg_catalog") ||
				len(tn.GetTypmods()) > 0 || tn.GetSetof() || tn.GetPctType() {
				problem = "a cast to " + last
				return errStop
			}
			if len(tn.GetArrayBounds()) > 0 && (last != "text" || len(tn.GetArrayBounds()) > 1) {
				problem = "a cast to an array of " + last
				return errStop
			}
		case "A_Expr":
			a := n.GetAExpr()
			if len(a.GetName()) != 1 || !safeOperators[a.GetName()[0].GetString_().GetSval()] {
				problem = "an operator that is not listed"
				return errStop
			}
			if strings.Contains(a.GetKind().String(), "SIMILAR") || strings.Contains(a.GetKind().String(), "SYM") {
				problem = "an A_Expr of kind " + a.GetKind().String()
				return errStop
			}
		case "SQLValueFunction":
			op := n.GetSqlvalueFunction().GetOp().String()
			if !strings.Contains(op, "DATE") && !strings.Contains(op, "TIME") {
				problem = "the keyword " + op
				return errStop
			}
		case "A_Const":
			if n.GetAConst().GetBsval() != nil {
				problem = "a bit string"
				return errStop
			}
		case "A_Indices":
			if n.GetAIndices().GetIsSlice() {
				problem = "a slice"
				return errStop
			}
		}
		return nil
	})
	if err != nil && !errors.Is(err, errStop) {
		return "a walk error: " + err.Error()
	}
	return problem
}

var errStop = errors.New("stop")

// The lists below are this test's own; they are deliberately not shared
// with the package's allowlist.
var safeKinds = map[string]bool{
	"A_Expr": true, "BoolExpr": true, "NullTest": true, "BooleanTest": true,
	"CaseExpr": true, "CaseWhen": true, "CoalesceExpr": true, "MinMaxExpr": true,
	"A_ArrayExpr": true, "A_Indirection": true, "A_Indices": true,
	"ColumnRef": true, "A_Const": true, "TypeCast": true, "FuncCall": true,
	"SQLValueFunction": true, "List": true, "String": true, "Integer": true,
}

// forbiddenFragments may not appear in any name in an accepted tree.
var forbiddenFragments = []string{
	"set_config", "current_setting", "sleep", "advisory", "lo_", "pg_read",
	"pg_ls", "pg_stat", "dblink", "notify", "nextval", "currval", "setval",
	"txid", "terminate", "cancel", "backend", "query_to", "xml", "json",
	"regclass", "regproc", "regtype", "oid", "version", "inet_", "random",
	"uuid", "file", "repeat", "lpad", "rpad", "replace", "generate_series",
	"privilege", "pg_get", "timezone", "user", "role", "schema",
}

var safeFunctions = map[string]bool{
	"now": true, "date_trunc": true, "date_part": true, "extract": true,
	"age": true, "make_date": true, "make_interval": true, "to_char": true,
	"lower": true, "upper": true, "length": true, "char_length": true,
	"btrim": true, "ltrim": true, "rtrim": true, "substring": true,
	"substr": true, "left": true, "right": true, "position": true,
	"strpos": true, "concat": true, "starts_with": true, "abs": true,
	"round": true, "ceil": true, "floor": true, "array_length": true,
	"cardinality": true, "array_position": true,
}

var safeColumns = map[string]bool{
	"id": true, "title": true, "description": true, "project": true,
	"labels": true, "priority": true, "due_date": true, "due_time": true,
	"is_overdue": true, "is_ready": true, "is_recurring": true,
	"completed_at": true, "created_at": true, "updated_at": true,
}

var safeTypes = map[string]bool{
	"date": true, "time": true, "timestamp": true, "timestamptz": true,
	"interval": true, "text": true, "int4": true, "int8": true,
	"numeric": true, "bool": true,
}

var safeOperators = map[string]bool{
	"=": true, "<>": true, "<": true, "<=": true, ">": true, ">=": true,
	"+": true, "-": true, "*": true, "/": true, "%": true, "||": true,
	"~~": true, "~~*": true, "!~~": true, "!~~*": true,
	"~": true, "~*": true, "!~": true, "!~*": true,
	"@>": true, "<@": true, "&&": true,
	"BETWEEN": true, "NOT BETWEEN": true,
}

// The independent check refuses what it must, so a pass means something.
func TestIndependentCheckRefuses(t *testing.T) {
	for _, sql := range []string{
		`pg_sleep(1) IS NULL`,
		`pg_catalog.lower(title) = 'x'`,
		`set_config('a', 'b', true) IS NULL`,
		`count(*) > 0`,
		`row_number() OVER () = 1`,
		`tasks.title = 'x'`,
		`ctid IS NULL`,
		`title::regclass IS NULL`,
		`priority::numeric(10, 2) = 1`,
		`labels::int4[] IS NULL`,
		`priority ^ 2 = 1`,
		`title SIMILAR TO 'x'`,
		`CURRENT_USER = 'x'`,
		`B'1' = B'1'`,
		`labels[1:2] IS NULL`,
		`(SELECT 1) = 1`,
		`title = $1`,
		`created_at AT TIME ZONE 'UTC' > now()`,
	} {
		if independentCheck(sql) == "" {
			t.Errorf("the independent check accepts %q", sql)
		}
	}
	for _, sql := range accepted {
		e, err := filter.Parse(sql)
		if err != nil {
			continue
		}
		if problem := independentCheck(e.SQL()); problem != "" {
			t.Errorf("the independent check refuses %q (from %q): %s", e.SQL(), sql, problem)
		}
	}
}
