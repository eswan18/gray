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
	for _, r := range longNames {
		f.Add(r.input)
	}
	for _, p := range positions {
		f.Add(p.input)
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

// independentCheck parses sql and walks its tree with lists and rules
// written apart from the package's own, so that a mistake in the
// package's walker is not mirrored here. It returns what it finds wrong,
// or "".
func independentCheck(sql string) string {
	tree, err := pgparse.ParseWhere(sql)
	if err != nil {
		return "a parse error: " + err.Error()
	}
	problem := ""
	fail := func(p string) error {
		problem = p
		return errStop
	}
	refs := map[string]int{}
	err = pgparse.Walk(tree, func(n *pgparse.Node, depth int) error {
		kind := pgparse.Kind(n)
		if !safeKinds[kind] {
			return fail("a " + kind + " node")
		}
		if depth > 50 {
			return fail("depth over 50")
		}
		switch kind {
		case "String":
			s := strings.ToLower(n.GetString_().GetSval())
			for _, bad := range forbiddenFragments {
				if strings.Contains(s, bad) {
					return fail("the name " + s)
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
				return fail("a qualified or unusual function call")
			}
			if fc.GetOver() != nil || fc.GetAggFilter() != nil || len(fc.GetAggOrder()) > 0 ||
				fc.GetAggStar() || fc.GetAggDistinct() || fc.GetAggWithinGroup() || fc.GetFuncVariadic() {
				return fail("an aggregate or window call")
			}
			name := names[len(names)-1].GetString_().GetSval()
			if !safeFunctions[name] {
				return fail("the function " + name)
			}
			if p := checkCallArgs(name, fc.GetArgs()); p != "" {
				return fail(p)
			}
		case "ColumnRef":
			fields := n.GetColumnRef().GetFields()
			if len(fields) != 1 || !safeColumns[fields[0].GetString_().GetSval()] {
				return fail("a column reference that is not one listed column")
			}
			name := fields[0].GetString_().GetSval()
			refs[name]++
			if limit, ok := map[string]int{"description": 4, "title": 8}[name]; ok && refs[name] > limit {
				return fail("too many references to " + name)
			}
		case "TypeCast":
			tc := n.GetTypeCast()
			tn := tc.GetTypeName()
			names := tn.GetNames()
			last := names[len(names)-1].GetString_().GetSval()
			if !safeTypes[last] || len(names) > 2 ||
				(len(names) == 2 && names[0].GetString_().GetSval() != "pg_catalog") ||
				len(tn.GetTypmods()) > 0 || tn.GetSetof() || tn.GetPctType() {
				return fail("a cast to " + last)
			}
			if len(tn.GetArrayBounds()) > 0 {
				if last != "text" || len(tn.GetArrayBounds()) > 1 {
					return fail("a cast to an array of " + last)
				}
				if tc.GetArg().GetAConst().GetSval() == nil {
					return fail("an array cast of something other than a string constant")
				}
			}
		case "A_ArrayExpr":
			for _, e := range n.GetAArrayExpr().GetElements() {
				if !constantScalar(e) {
					return fail("an array element that is not a constant")
				}
			}
		case "A_Indirection":
			if !labelsColumn(n.GetAIndirection().GetArg()) {
				return fail("a subscript of something other than labels")
			}
			for _, step := range n.GetAIndirection().GetIndirection() {
				if step.GetAIndices().GetUidx().GetAConst().GetIval() == nil {
					return fail("a subscript that is not an integer constant")
				}
			}
		case "A_Expr":
			if p := checkAExpr(n); p != "" {
				return fail(p)
			}
		case "SQLValueFunction":
			v := n.GetSqlvalueFunction()
			op := v.GetOp().String()
			if !strings.Contains(op, "DATE") && !strings.Contains(op, "TIME") {
				return fail("the keyword " + op)
			}
			if v.GetTypmod() < -1 || v.GetTypmod() > 6 {
				return fail("a keyword precision out of range")
			}
		case "A_Const":
			if n.GetAConst().GetBsval() != nil {
				return fail("a bit string")
			}
		case "A_Indices":
			if n.GetAIndices().GetIsSlice() {
				return fail("a slice")
			}
		}
		return nil
	})
	if err != nil && !errors.Is(err, errStop) {
		return "a walk error: " + err.Error()
	}
	return problem
}

// checkAExpr checks an operator, its kind, and the form of its operands.
func checkAExpr(n *pgparse.Node) string {
	a := n.GetAExpr()
	kind := a.GetKind().String()
	if len(a.GetName()) != 1 {
		return "a qualified operator"
	}
	op := a.GetName()[0].GetString_().GetSval()
	if !safeOperators[op] {
		return "the operator " + op
	}
	l, r := a.GetLexpr(), a.GetRexpr()
	switch kind {
	case "AEXPR_OP":
	case "AEXPR_OP_ANY", "AEXPR_OP_ALL":
		if !map[string]bool{"=": true, "<>": true, "<": true, "<=": true, ">": true, ">=": true}[op] {
			return op + " with ANY or ALL"
		}
		if !labelsColumn(r) && !constantArray(r) {
			return "ANY or ALL over a computed array"
		}
	case "AEXPR_LIKE", "AEXPR_ILIKE", "AEXPR_DISTINCT", "AEXPR_NOT_DISTINCT", "AEXPR_NULLIF":
	case "AEXPR_IN":
		for _, item := range r.GetList().GetItems() {
			if hasNode(item, func(m *pgparse.Node) bool { return m.GetColumnRef() != nil }) {
				return "an IN item that refers to a column"
			}
		}
	case "AEXPR_BETWEEN", "AEXPR_NOT_BETWEEN":
		if hasNode(l, func(m *pgparse.Node) bool { return strings.Contains(m.GetAExpr().GetKind().String(), "BETWEEN") }) {
			return "a BETWEEN inside the left side of a BETWEEN"
		}
	default:
		return "an A_Expr of kind " + kind
	}
	switch op {
	case "~~", "~~*", "!~~", "!~~*", "~", "~*", "!~", "!~*":
		if !stringConstant(r, 256) {
			return "a pattern that is not a short string constant"
		}
	case "@>", "<@", "&&":
		if !(labelsColumn(l) || constantArray(l)) || !(labelsColumn(r) || constantArray(r)) ||
			!(constantArray(l) || constantArray(r)) {
			return "an array operator over a computed array"
		}
	case "||":
		for _, side := range []*pgparse.Node{l, r} {
			if labelsColumn(side) || side.GetAArrayExpr() != nil ||
				len(side.GetTypeCast().GetTypeName().GetArrayBounds()) > 0 {
				return "|| joining arrays"
			}
		}
	}
	return ""
}

// checkCallArgs checks the arguments of the functions whose cost depends
// on one of them.
func checkCallArgs(name string, args []*pgparse.Node) string {
	switch name {
	case "to_char":
		if len(args) != 2 || !stringConstant(args[1], 64) {
			return "to_char with a format that is not a short string constant"
		}
	case "btrim", "ltrim", "rtrim":
		if len(args) > 2 || (len(args) == 2 && !stringConstant(args[1], 16)) {
			return name + " with characters that are not a short string constant"
		}
	case "position", "strpos":
		if len(args) != 2 || !stringConstant(args[1], 256) {
			return name + " looking for text that is not a short string constant"
		}
	case "substring":
		switch {
		case len(args) == 2 && (args[1].GetAConst().GetIval() != nil || stringConstant(args[1], 256)):
		case len(args) == 3 && args[1].GetAConst().GetIval() != nil && args[2].GetAConst().GetIval() != nil:
		default:
			return "substring with a computed pattern or the SIMILAR form"
		}
	case "lower", "upper", "length", "char_length", "abs", "ceil", "floor":
		if len(args) != 1 {
			return name + " with other than one argument"
		}
	case "array_length", "cardinality", "array_position":
		if len(args) == 0 || !labelsColumn(args[0]) {
			return name + " of something other than labels"
		}
	}
	return ""
}

func labelsColumn(n *pgparse.Node) bool {
	f := n.GetColumnRef().GetFields()
	return len(f) == 1 && f[0].GetString_().GetSval() == "labels"
}

func stringConstant(n *pgparse.Node, maxBytes int) bool {
	s := n.GetAConst().GetSval()
	return s != nil && len(s.GetSval()) <= maxBytes
}

func constantScalar(n *pgparse.Node) bool {
	if n.GetAConst() != nil {
		return true
	}
	tc := n.GetTypeCast()
	return tc != nil && tc.GetArg().GetAConst() != nil && len(tc.GetTypeName().GetArrayBounds()) == 0
}

func constantArray(n *pgparse.Node) bool {
	if a := n.GetAArrayExpr(); a != nil {
		for _, e := range a.GetElements() {
			if !constantScalar(e) {
				return false
			}
		}
		return true
	}
	tc := n.GetTypeCast()
	return tc != nil && len(tc.GetTypeName().GetArrayBounds()) > 0 && tc.GetArg().GetAConst().GetSval() != nil
}

func hasNode(n *pgparse.Node, match func(*pgparse.Node) bool) bool {
	found := false
	err := pgparse.Walk(n, func(m *pgparse.Node, _ int) error {
		if match(m) {
			found = true
			return errStop
		}
		return nil
	})
	return found || (err != nil && !errors.Is(err, errStop))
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
	"strpos": true, "starts_with": true, "abs": true,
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
		// The cost rules of fix round 1.
		`to_char(created_at, description) = ''`,
		`to_char(created_at, '` + strings.Repeat("Y", 65) + `') = ''`,
		`btrim(description, title) = ''`,
		`title LIKE description`,
		`description ~ title`,
		`title LIKE '` + strings.Repeat("a", 257) + `'`,
		`'x' LIKE ANY(labels)`,
		`priority + ANY(ARRAY[1]) = 1`,
		`'x' = ANY(ARRAY[title])`,
		`'x' = ANY(COALESCE(labels, '{}'))`,
		`description::text[] IS NULL`,
		`ARRAY[title] IS NULL`,
		`labels && labels`,
		`labels || 'x' = labels`,
		`labels[priority] = 'x'`,
		`(ARRAY['a'])[1] = 'a'`,
		`substring(title FROM title) = ''`,
		`substring(title, 'a', '#') = ''`,
		`strpos(description, title) > 0`,
		`length('x', 'UTF8') = 1`,
		`concat(title) = ''`,
		`CURRENT_TIMESTAMP(99999) > created_at`,
		`priority IN (1, priority)`,
		`(priority BETWEEN 1 AND 2) BETWEEN false AND true`,
		`description || description || description || description || description = ''`,
		strings.Repeat(`title = 'x' OR `, 8) + `title = 'x'`,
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
