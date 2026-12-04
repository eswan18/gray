package filter_test

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/filter"
	"github.com/eswan18/gray/api/internal/filter/filtertest"
	"github.com/eswan18/gray/api/internal/filter/pgparse"
)

// FuzzParse checks properties that hold for any input: Parse never panics
// or crashes; an error is a *filter.Error that names no more than the
// input has; and accepted input rebuilds to SQL that Parse accepts again,
// less its COLLATE "C" clauses, unchanged, and that an independent check of
// its tree finds safe.
func FuzzParse(f *testing.F) {
	for _, s := range accepted {
		f.Add(s)
	}
	for _, r := range rejected {
		f.Add(r.Input)
	}
	for _, r := range longNames {
		f.Add(r.Input)
	}
	for _, p := range positions {
		f.Add(p.input)
	}
	for _, s := range filtertest.OrderingConstructs {
		f.Add(s)
	}
	for _, a := range filtertest.OrderingAttacks {
		f.Add(a.Filter)
	}
	for _, o := range filtertest.ArrayOrderingsNotOfText {
		f.Add(o.Filter)
	}
	for _, attack := range []string{
		filtertest.ReviewAttack("LIKE", "IN", "'1h'::interval"),
		filtertest.ReviewAttack("ILIKE", "NOT IN", "'1h'::interval"),
		filtertest.ReviewAttack("LIKE", "IN", "'09:00'"),
		filtertest.CaseChain(39) + ` LIKE 'x'`,
		`CASE WHEN ` + filtertest.CaseChain(39) + ` ILIKE '%p%' THEN 1 ELSE 1 END BETWEEN 0 AND 2`,
		`priority IN (upper('1')::int4, 2)`,
		`due_time IN (interval '1 hour', interval '2 hours')`,
		`labels @> '{a}'`,
		filtertest.NestedArrayIn(`priority = 1`, 12, 4),
		filtertest.NestedArrayIn(`description LIKE '%b'`, 6, 8),
		filtertest.NestedSimpleCase(3, 8) + ` = 1`,
		`(` + filtertest.NestedSimpleCase(3, 6) + `) BETWEEN 1 AND 2`,
		filtertest.NestedScalarIn(6, 8),
		`priority < 1e131071`,
		`'1e131071' * 2 > 0`,
		`(labels::text || labels::text) LIKE '%a%'`,
		`NULLIF('{a,b}', labels) || NULLIF('{c}', labels) = ''`,
		filtertest.JITAttack(160),
		filtertest.JITAttack(165),
		// Arrays of a few long elements, which the rough estimate once
		// counted by their bytes.
		`labels @> ARRAY['a` + strings.Repeat("%", 800) + `','b']`,
		`description = ANY (ARRAY['` + strings.Repeat("%", 800) + `','b'])`,
		`ARRAY['` + strings.Repeat("x", 900) + `'] <@ labels`,
	} {
		f.Add(attack)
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
		again, err := filter.ParseRebuilt(sql)
		if err != nil {
			t.Fatalf("Parse(%q) rebuilt %q, which Parse refuses: %v", input, sql, err)
		}
		if again.SQL() != sql {
			t.Fatalf("Parse(%q) rebuilt %q, which rebuilds to %q", input, sql, again.SQL())
		}
		if problem := independentCheck(sql); problem != "" {
			t.Fatalf("Parse(%q) accepted SQL %q whose tree has %s", input, sql, problem)
		}
		if work := roughWork(sql); work > 2*filter.MaxRowWork {
			t.Fatalf("Parse(%q) accepted SQL %q whose rough work is %.0f units, over twice the budget", input, sql, work)
		}
		if problem := planProblem(input, sql); problem != "" {
			t.Fatalf("Parse(%q) accepted SQL %q whose %s", input, sql, problem)
		}
	})
}

// planProblem says what is wrong with the plan model's count of input, an
// accepted filter whose rebuilt SQL is sql, or "": it may be no more than
// 4 times the nodes Postgres may evaluate, as evaluatedSize counts them
// apart from the package, plus every column's weight beyond a plain
// reference and what any filter adds around its own nodes. That is the
// bound internal/filter's columnWeights derives,
// which keeps every filter under maxPlanNodes while the expanded-size
// budget holds; it rests on the fence in api.tasks computing a column once
// a row, which only a database can show (TestColumnsMatchTheView).
func planProblem(input, sql string) string {
	plan, err := filter.PlanNodes(input)
	if err != nil {
		return "plan count failed: " + err.Error()
	}
	tree, err := pgparse.ParseWhere(sql)
	if err != nil {
		return "rebuilt SQL fails to parse: " + err.Error()
	}
	if bound := 4*evaluatedSize(tree) + columnExtras() + filter.PlanAroundAFilter; plan > bound {
		return fmt.Sprintf("plan count %d is over 4 times its evaluated size plus the columns' weights and %d, %d",
			plan, filter.PlanAroundAFilter, bound)
	}
	return ""
}

// columnExtras is every column's weight beyond a plain reference, together.
func columnExtras() int {
	total := 0
	for _, c := range filter.Columns {
		total += filter.ColumnWeight(c) - filter.PlainColumnWeight
	}
	return total
}

// The plan model's bound holds for every accepted filter in the tables, and
// for the densest shapes the 2,000-byte input allows; and the columns'
// weights together are what columnWeights' comment says.
func TestPlanNodesAreBoundedByTheEvaluatedSize(t *testing.T) {
	assert.Equal(t, 241, columnExtras(), "update columnWeights' comment and maxPlanNodes' derivation")
	assert.Equal(t, 32, filter.PlanAroundAFilter, "update columnWeights' comment and maxPlanNodes' derivation")
	dense := []string{
		`GREATEST(` + strings.Repeat(`is_overdue, `, 163) + `is_overdue) BETWEEN false AND true`,
		`GREATEST(` + strings.Repeat(`priority, `, 199) + `priority) IN (1, 2, 3, 4)`,
		`CASE 1 ` + strings.Repeat(`WHEN priority THEN priority `, 100) + `END = 1`,
		`CASE priority ` + strings.Repeat(`WHEN 1 THEN 1 `, 140) + `END = 1`,
		`(CASE WHEN true THEN priority END) IN (` + strings.Repeat(`1.5, `, 200) + `'x')`,
		filtertest.JITAttack(160),
	}
	largest := 0
	for _, input := range slices.Concat(accepted, dense) {
		e, err := filter.Parse(input)
		if err != nil {
			continue
		}
		assert.Empty(t, planProblem(input, e.SQL()), input)
		n, err := filter.PlanNodes(input)
		require.NoError(t, err)
		largest = max(largest, n)
	}
	t.Logf("the largest count among them: %d", largest)
}

// independentCheck parses sql and walks its tree with lists and rules
// written apart from the package's own, so that a mistake in the
// package's walker is not mirrored here. It returns what it finds wrong,
// or "".
//
// It sees only the tree. It cannot see what the database does with it
// before the first row: how many nodes the plan of each computed column
// takes (planProblem bounds the package's count from the evaluated size,
// but that the fence computes a column once a row only a database shows),
// or JIT compilation, which took seconds for filters it passes until the
// server turned JIT off. Those are checked against a database, in
// internal/store (filterquery_db_test.go, weights_db_test.go).
func independentCheck(sql string) string {
	tree, err := pgparse.ParseWhere(sql)
	if err != nil {
		return "a parse error: " + err.Error()
	}
	if size := evaluatedSize(tree); size > 2000 {
		return fmt.Sprintf("an evaluated size of %d", size)
	}
	problem := ""
	fail := func(p string) error {
		problem = p
		return errStop
	}
	refs := map[string]int{}
	err = pgparse.Walk(tree, func(n *pgparse.Node, depth int) error {
		if p := orderingProblem(n); p != "" {
			return fail(p)
		}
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
			if name != "array_length" && name != "cardinality" && name != "array_position" {
				for _, a := range fc.GetArgs() {
					if arrayValued(a) {
						return fail("an array passed to " + name)
					}
				}
			}
		case "ColumnRef":
			fields := n.GetColumnRef().GetFields()
			if len(fields) != 1 || !safeColumns[fields[0].GetString_().GetSval()] {
				return fail("a column reference that is not one listed column")
			}
			name := fields[0].GetString_().GetSval()
			refs[name]++
			if limit, ok := map[string]int{"description": 4, "title": 8, "labels": 8}[name]; ok && refs[name] > limit {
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
			} else if arrayValued(tc.GetArg()) {
				return fail("an array cast to " + last)
			}
			if last == "numeric" && textValued(tc.GetArg()) {
				return fail("text cast to numeric")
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
			k := n.GetAConst()
			if k.GetBsval() != nil {
				return fail("a bit string")
			}
			if f := k.GetFval(); f != nil {
				digits := strings.TrimLeft(f.GetFval(), "+-")
				hex := strings.HasPrefix(strings.ToLower(digits), "0x")
				if len(digits) > 40 || (!hex && strings.ContainsAny(digits, "eE")) {
					return fail("the number " + f.GetFval())
				}
			}
			if sv := k.GetSval(); sv != nil && numberWithExponent(sv.GetSval()) {
				return fail("a quoted number with an exponent")
			}
		case "A_Indices":
			if n.GetAIndices().GetIsSlice() {
				return fail("a slice")
			}
		case "CollateClause":
			names := n.GetCollateClause().GetCollname()
			if len(names) != 1 || names[0].GetString_().GetSval() != "C" {
				return fail("a COLLATE other than \"C\"")
			}
		}
		return nil
	})
	if err != nil && !errors.Is(err, errStop) {
		return "a walk error: " + err.Error()
	}
	return problem
}

// orderingProblem says what is wrong with n if it orders values that may be
// text without COLLATE "C" on the operand Parse puts it on, so that
// Postgres would call the locale's strcoll, which under glibc can take
// seconds for one comparison: the left side of <, <=, >, >= (or the right,
// when only it is text), the tested side of BETWEEN, the scalar side of
// ANY and ALL, and an argument of GREATEST and LEAST. It returns "" when
// some operand is certainly not text, since Postgres then compares as that
// type or refuses.
func orderingProblem(n *pgparse.Node) string {
	collated := func(m *pgparse.Node) bool { return m.GetCollateClause() != nil }
	if a := n.GetAExpr(); a != nil {
		op := ""
		if names := a.GetName(); len(names) == 1 {
			op = names[0].GetString_().GetSval()
		}
		l, r := a.GetLexpr(), a.GetRexpr()
		switch kind := a.GetKind().String(); {
		case kind == "AEXPR_OP" && ordering[op] && l != nil:
			if !notText(l) && !notText(r) && !collated(l) && !collated(r) {
				return "an ordering of text without COLLATE \"C\""
			}
		case (kind == "AEXPR_OP_ANY" || kind == "AEXPR_OP_ALL") && ordering[op]:
			if !notText(l) && !notText(r) && !collated(l) {
				return "an ordering of text with ANY or ALL without COLLATE \"C\""
			}
		case kind == "AEXPR_BETWEEN" || kind == "AEXPR_NOT_BETWEEN":
			text := false
			for _, b := range r.GetList().GetItems() {
				text = text || !notText(b)
			}
			if text && !notText(l) && !collated(l) {
				return "a BETWEEN of text without COLLATE \"C\""
			}
		}
		return ""
	}
	if m := n.GetMinMaxExpr(); m != nil {
		for _, a := range m.GetArgs() {
			if notText(a) {
				return ""
			}
		}
		for _, a := range m.GetArgs() {
			if collated(a) {
				return ""
			}
		}
		return "a GREATEST or LEAST of text without COLLATE \"C\""
	}
	return ""
}

// notText reports whether n's value is certainly of a type that is not
// text and has no collation. Where it cannot tell, it says no.
func notText(n *pgparse.Node) bool {
	switch {
	case n == nil:
		return false
	case n.GetAConst() != nil:
		k := n.GetAConst()
		return k.GetIval() != nil || k.GetFval() != nil || k.GetBoolval() != nil
	case n.GetColumnRef() != nil:
		f := n.GetColumnRef().GetFields()
		return len(f) == 1 && map[string]bool{"id": true, "priority": true, "due_date": true, "due_time": true,
			"is_overdue": true, "is_ready": true, "is_recurring": true, "completed_at": true,
			"created_at": true, "updated_at": true}[f[0].GetString_().GetSval()]
	case n.GetTypeCast() != nil:
		names := n.GetTypeCast().GetTypeName().GetNames()
		return names[len(names)-1].GetString_().GetSval() != "text"
	case n.GetSqlvalueFunction() != nil, n.GetBoolExpr() != nil, n.GetNullTest() != nil, n.GetBooleanTest() != nil:
		return true
	case n.GetFuncCall() != nil:
		names := n.GetFuncCall().GetFuncname()
		return map[string]bool{"now": true, "date_trunc": true, "date_part": true, "extract": true, "age": true,
			"make_date": true, "make_interval": true, "length": true, "char_length": true, "position": true,
			"strpos": true, "starts_with": true, "abs": true, "ceil": true, "floor": true, "round": true,
			"array_length": true, "cardinality": true, "array_position": true}[names[len(names)-1].GetString_().GetSval()]
	case n.GetAExpr() != nil:
		a := n.GetAExpr()
		switch a.GetKind().String() {
		case "AEXPR_NULLIF":
			return notText(a.GetLexpr()) || notText(a.GetRexpr())
		case "AEXPR_OP":
			return !(len(a.GetName()) == 1 && a.GetName()[0].GetString_().GetSval() == "||" && a.GetLexpr() != nil)
		}
		return true
	case n.GetCollateClause() != nil:
		return notText(n.GetCollateClause().GetArg())
	case n.GetAArrayExpr() != nil:
		// ARRAY[...] is an array of its elements' common type, which
		// Postgres finds as it does a CASE's (transformArrayExpr calls
		// select_common_type): one element certainly not text makes it an
		// array of a type that is not text, which has no collation (COLLATE
		// on one is an error), or an error. Elements all text or untyped
		// make text[], whose ordering is text's.
		for _, e := range n.GetAArrayExpr().GetElements() {
			if notText(e) {
				return true
			}
		}
		return false
	}
	for _, branch := range valueBranches(n) {
		if notText(branch) {
			return true
		}
	}
	return false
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
	switch op {
	case "+", "-", "*", "/", "%", "||", "~~", "~~*", "!~~", "!~~*":
		if arrayValued(l) || arrayValued(r) {
			return "an array operand of " + op
		}
	}
	switch kind {
	case "AEXPR_OP":
	case "AEXPR_OP_ANY", "AEXPR_OP_ALL":
		if arrayValued(l) {
			return "an array left of ANY or ALL"
		}
		if !map[string]bool{"=": true, "<>": true, "<": true, "<=": true, ">": true, ">=": true}[op] {
			return op + " with ANY or ALL"
		}
		if !labelsColumn(r) && !constantArray(r) {
			return "ANY or ALL over a computed array"
		}
	case "AEXPR_LIKE", "AEXPR_ILIKE", "AEXPR_DISTINCT", "AEXPR_NOT_DISTINCT", "AEXPR_NULLIF":
	case "AEXPR_IN":
		if arrayValued(l) {
			return "an array left of IN"
		}
		for _, item := range r.GetList().GetItems() {
			if hasNode(item, func(m *pgparse.Node) bool { return m.GetColumnRef() != nil }) {
				return "an IN item that refers to a column"
			}
			if arrayValued(item) {
				return "an array IN item"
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
	case "~~", "~~*", "!~~", "!~~*":
		if !stringConstant(r, 128) {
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
		if len(args) != 2 || !stringConstant(args[1], 128) {
			return name + " looking for text that is not a short string constant"
		}
	case "substring":
		switch {
		case len(args) == 2 && integer(args[1]):
		case len(args) == 3 && integer(args[1]) && integer(args[2]):
		default:
			return "substring with a pattern, a regular expression"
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

// integer reports whether n is an integer constant, possibly cast to int4
// or int8.
func integer(n *pgparse.Node) bool {
	if tc := n.GetTypeCast(); tc != nil {
		names := tc.GetTypeName().GetNames()
		last := names[len(names)-1].GetString_().GetSval()
		if len(tc.GetTypeName().GetArrayBounds()) > 0 || (last != "int4" && last != "int8") {
			return false
		}
		n = tc.GetArg()
	}
	return n.GetAConst().GetIval() != nil
}

// arrayValued reports whether n may evaluate to an array.
func arrayValued(n *pgparse.Node) bool {
	switch {
	case n == nil:
		return false
	case labelsColumn(n), n.GetAArrayExpr() != nil:
		return true
	case n.GetTypeCast() != nil:
		return len(n.GetTypeCast().GetTypeName().GetArrayBounds()) > 0
	}
	for _, branch := range valueBranches(n) {
		if arrayValued(branch) {
			return true
		}
	}
	return false
}

// textValued reports whether n may evaluate to text from the user: a text
// column, a string-returning function, a cast to text, ||, a subscript of
// the labels, or a string that is not a plain number.
func textValued(n *pgparse.Node) bool {
	switch {
	case n == nil:
		return false
	case n.GetColumnRef() != nil:
		f := n.GetColumnRef().GetFields()
		return len(f) != 1 || map[string]bool{"id": true, "title": true, "description": true,
			"project": true, "labels": true}[f[0].GetString_().GetSval()]
	case n.GetAConst().GetSval() != nil:
		text := n.GetAConst().GetSval().GetSval()
		_, err := strconv.ParseFloat(strings.TrimSpace(text), 64)
		return err != nil || strings.ContainsAny(text, "eEnNiIxX")
	case n.GetFuncCall() != nil:
		names := n.GetFuncCall().GetFuncname()
		return map[string]bool{"to_char": true, "lower": true, "upper": true, "btrim": true, "ltrim": true,
			"rtrim": true, "substring": true, "substr": true, "left": true, "right": true}[names[len(names)-1].GetString_().GetSval()]
	case n.GetTypeCast() != nil:
		names := n.GetTypeCast().GetTypeName().GetNames()
		return names[len(names)-1].GetString_().GetSval() == "text"
	case n.GetAIndirection() != nil:
		return true
	case n.GetAExpr() != nil && len(n.GetAExpr().GetName()) == 1 && n.GetAExpr().GetName()[0].GetString_().GetSval() == "||":
		return true
	}
	for _, branch := range valueBranches(n) {
		if textValued(branch) {
			return true
		}
	}
	return false
}

// valueBranches are the operands whose value n may take: CASE's results,
// COALESCE's, GREATEST's and LEAST's arguments, and NULLIF's operands.
func valueBranches(n *pgparse.Node) []*pgparse.Node {
	switch {
	case n.GetCaseExpr() != nil:
		branches := []*pgparse.Node{n.GetCaseExpr().GetDefresult()}
		for _, w := range n.GetCaseExpr().GetArgs() {
			branches = append(branches, w.GetCaseWhen().GetResult())
		}
		return branches
	case n.GetCoalesceExpr() != nil:
		return n.GetCoalesceExpr().GetArgs()
	case n.GetMinMaxExpr() != nil:
		return n.GetMinMaxExpr().GetArgs()
	case n.GetAExpr().GetKind().String() == "AEXPR_NULLIF":
		return []*pgparse.Node{n.GetAExpr().GetLexpr(), n.GetAExpr().GetRexpr()}
	case n.GetCollateClause() != nil:
		return []*pgparse.Node{n.GetCollateClause().GetArg()}
	}
	return nil
}

// numberWithExponent reports whether s, as numeric_in would read it, is a
// number written with an exponent. numeric_in allows an underscore only
// between two digits ('1_0E1_0' is a number, '_0E0' and '0_E0' are not).
func numberWithExponent(s string) bool {
	t := strings.TrimSpace(s)
	for i, r := range t {
		if r == '_' && (i == 0 || i == len(t)-1 || !isDigit(t[i-1]) || !isDigit(t[i+1])) {
			return false
		}
	}
	t = strings.ReplaceAll(t, "_", "")
	if !strings.ContainsAny(t, "eE") || strings.ContainsAny(t, "xXpP") {
		return false
	}
	_, err := strconv.ParseFloat(t, 64)
	return err == nil || errors.Is(err, strconv.ErrRange)
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// evaluatedSize counts n's nodes as Postgres may evaluate them, by kind:
// the left side of IN once per item, of BETWEEN twice, and the test of a
// simple CASE once per WHEN. It is written apart from the package's
// expandedSize, by recursion over the kinds rather than from a walk.
func evaluatedSize(n *pgparse.Node) int {
	const limit = 1 << 20
	sum := func(nodes ...*pgparse.Node) int {
		total := 0
		for _, m := range nodes {
			total = min(total+evaluatedSize(m), limit)
		}
		return total
	}
	times := func(k, size int) int { return min(k*size, limit) }
	switch {
	case n == nil || n.GetNode() == nil:
		return 0
	case n.GetAExpr() != nil:
		a := n.GetAExpr()
		left := evaluatedSize(a.GetLexpr())
		switch a.GetKind().String() {
		case "AEXPR_IN":
			left = times(len(a.GetRexpr().GetList().GetItems()), left)
		case "AEXPR_BETWEEN", "AEXPR_NOT_BETWEEN":
			left = times(2, left)
		}
		return min(1+sum(a.GetName()...)+left+sum(a.GetRexpr()), limit)
	case n.GetCaseExpr() != nil:
		e := n.GetCaseExpr()
		total := 1 + times(max(len(e.GetArgs()), 1), evaluatedSize(e.GetArg())) + evaluatedSize(e.GetDefresult())
		for _, w := range e.GetArgs() {
			total = min(total+1+sum(w.GetCaseWhen().GetExpr(), w.GetCaseWhen().GetResult()), limit)
		}
		return total
	case n.GetList() != nil:
		return min(1+sum(n.GetList().GetItems()...), limit)
	case n.GetBoolExpr() != nil:
		return min(1+sum(n.GetBoolExpr().GetArgs()...), limit)
	case n.GetNullTest() != nil:
		return min(1+sum(n.GetNullTest().GetArg()), limit)
	case n.GetBooleanTest() != nil:
		return min(1+sum(n.GetBooleanTest().GetArg()), limit)
	case n.GetCoalesceExpr() != nil:
		return min(1+sum(n.GetCoalesceExpr().GetArgs()...), limit)
	case n.GetMinMaxExpr() != nil:
		return min(1+sum(n.GetMinMaxExpr().GetArgs()...), limit)
	case n.GetAArrayExpr() != nil:
		return min(1+sum(n.GetAArrayExpr().GetElements()...), limit)
	case n.GetAIndirection() != nil:
		total := 1 + evaluatedSize(n.GetAIndirection().GetArg())
		for _, step := range n.GetAIndirection().GetIndirection() {
			total = min(total+1+evaluatedSize(step.GetAIndices().GetUidx()), limit)
		}
		return total
	case n.GetTypeCast() != nil:
		tn := n.GetTypeCast().GetTypeName()
		return min(1+evaluatedSize(n.GetTypeCast().GetArg())+sum(tn.GetNames()...)+sum(tn.GetArrayBounds()...), limit)
	case n.GetFuncCall() != nil:
		return min(1+sum(n.GetFuncCall().GetFuncname()...)+sum(n.GetFuncCall().GetArgs()...), limit)
	case n.GetColumnRef() != nil:
		return min(1+sum(n.GetColumnRef().GetFields()...), limit)
	case n.GetCollateClause() != nil:
		return min(1+evaluatedSize(n.GetCollateClause().GetArg())+sum(n.GetCollateClause().GetCollname()...), limit)
	}
	return 1
}

// roughWork is an upper bound, in the cost model's units, on the work of
// evaluating sql for one task, computed apart from the package's model,
// in floating point and with rounder figures of its own: case mapping at
// 6 a byte and 3× as long; LIKE at 1 + m/7 for a pattern of m bytes;
// ILIKE at 6 + 3 × that; strpos at 1 + m/12; ordering at 1, as bytes,
// since independentCheck holds every ordering of text to COLLATE "C";
// IN's left side once per item unless every item is an untyped string or
// NULL; BETWEEN's twice; and every result's bytes once more. Like
// independentCheck, it cannot see planning or JIT.
func roughWork(sql string) float64 {
	tree, err := pgparse.ParseWhere(sql)
	if err != nil {
		return math.Inf(1)
	}
	_, work := rough(tree)
	return work
}

// elements is how many elements the array n, of size bytes, can hold: an
// ARRAY[...]'s own count, and for anything else one a byte, the most that
// size could be. Counting an ARRAY[...] of long strings by its bytes made
// the estimate of labels @> ARRAY['<800 bytes>', 'b'] 16 million units,
// twice the budget, for what compares its two elements with fifty labels:
// a FuzzParse failure, now among its seeds.
func elements(n *pgparse.Node, size float64) float64 {
	if a := n.GetAArrayExpr(); a != nil {
		return float64(max(len(a.GetElements()), 1))
	}
	return size
}

func rough(n *pgparse.Node) (size, work float64) {
	sum := func(nodes []*pgparse.Node) (sizes, works float64) {
		for _, m := range nodes {
			s, w := rough(m)
			sizes += s
			works += w
		}
		return sizes, works
	}
	constLen := func(n *pgparse.Node) float64 {
		if s := n.GetAConst().GetSval(); s != nil {
			return float64(len(s.GetSval()))
		}
		return 0
	}
	switch {
	case n == nil || n.GetNode() == nil:
		return 0, 0
	case n.GetAConst() != nil:
		if s := n.GetAConst().GetSval(); s != nil {
			return float64(len(s.GetSval())), 0
		}
		return 128, 0
	case n.GetColumnRef() != nil:
		f := n.GetColumnRef().GetFields()
		size := 128.0
		if len(f) == 1 {
			if s, ok := map[string]float64{"description": 80000, "title": 2000, "project": 400, "labels": 20000}[f[0].GetString_().GetSval()]; ok {
				size = s
			}
		}
		return size, size + 1
	case n.GetTypeCast() != nil:
		s, w := rough(n.GetTypeCast().GetArg())
		names := n.GetTypeCast().GetTypeName().GetNames()
		last := names[len(names)-1].GetString_().GetSval()
		size := 128.0
		switch {
		case len(n.GetTypeCast().GetTypeName().GetArrayBounds()) > 0:
			size = s
		case last == "text" || last == "numeric":
			size = math.Max(s, 128)
		}
		return size, w + s + size + 1
	case n.GetAExpr() != nil:
		a := n.GetAExpr()
		op := ""
		if names := a.GetName(); len(names) > 0 {
			op = names[len(names)-1].GetString_().GetSval()
		}
		ls, lw := rough(a.GetLexpr())
		switch a.GetKind().String() {
		case "AEXPR_IN":
			items := a.GetRexpr().GetList().GetItems()
			copies := float64(len(items))
			untyped := true
			for _, item := range items {
				if item.GetAConst() == nil || (item.GetAConst().GetSval() == nil && !item.GetAConst().GetIsnull()) {
					untyped = false
				}
			}
			if untyped || len(items) <= 1 {
				copies = 1
			}
			is, iw := sum(items)
			return 128, copies*lw + iw + float64(len(items))*ls + is + 129
		case "AEXPR_BETWEEN", "AEXPR_NOT_BETWEEN":
			bs, bw := sum(a.GetRexpr().GetList().GetItems())
			return 128, 2*lw + bw + 2*ls + bs + 129
		case "AEXPR_OP_ANY", "AEXPR_OP_ALL":
			rs, rw := rough(a.GetRexpr())
			count, element := 50.0, 400.0
			if !labelsColumn(a.GetRexpr()) {
				count, element = elements(a.GetRexpr(), rs), rs
			}
			return 128, lw + rw + count*(ls+element) + 129
		}
		rs, rw := rough(a.GetRexpr())
		work := lw + rw
		switch op {
		case "||":
			return ls + rs, work + 2*(ls+rs) + 1
		case "*", "/":
			size := ls + rs + 1024
			return size, work + ls + rs + ls*rs/1000 + size + 1
		case "+", "-", "%":
			size := math.Max(ls, rs) + 1
			return size, work + ls + rs + size + 1
		case "~~", "!~~":
			return 128, work + ls*(1+constLen(a.GetRexpr())/7) + rs + 129
		case "~~*", "!~~*":
			return 128, work + ls*(6+3*(1+constLen(a.GetRexpr())/7)) + rs + 129
		case "@>", "<@", "&&":
			// Each element of one array is compared with the whole of the
			// other: at most count times the other's bytes, each way.
			lc, rc := elements(a.GetLexpr(), ls), elements(a.GetRexpr(), rs)
			if labelsColumn(a.GetLexpr()) {
				lc = 50
			}
			if labelsColumn(a.GetRexpr()) {
				rc = 50
			}
			return 128, work + lc*rs + rc*ls + 129
		}
		size := 128.0
		if a.GetKind().String() == "AEXPR_NULLIF" {
			size = math.Max(ls, rs)
		}
		return size, work + ls + rs + size + 1
	case n.GetFuncCall() != nil:
		f := n.GetFuncCall()
		names := f.GetFuncname()
		name := names[len(names)-1].GetString_().GetSval()
		args := f.GetArgs()
		sizes, works, first, last := 0.0, 0.0, 0.0, 0.0
		for i, a := range args {
			s, w := rough(a)
			sizes, works = sizes+s, works+w
			if i == 0 {
				first = s
			}
		}
		if len(args) > 0 {
			last = constLen(args[len(args)-1])
		}
		switch name {
		case "upper", "lower":
			return 3 * first, works + 6*first + 3*first + 1
		case "to_char":
			size := 12 * last
			return size, works + sizes + size + 1
		case "strpos", "position":
			return 128, works + first*(1+last/12) + sizes + 129
		case "substring":
			return first, works + sizes + first + 1
		case "btrim", "ltrim", "rtrim", "substr", "left", "right", "abs", "ceil", "floor":
			return math.Max(first, 128), works + 2*sizes + first + 129
		case "round":
			return first + 228, works + sizes + first + 229
		case "array_position":
			return 128, works + 50*(400+last) + 129
		}
		return 128, works + sizes + 129
	case n.GetCaseExpr() != nil:
		c := n.GetCaseExpr()
		ts, tw := rough(c.GetArg())
		size, work := 128.0, tw
		for _, w := range c.GetArgs() {
			es, ew := rough(w.GetCaseWhen().GetExpr())
			rs, rw := rough(w.GetCaseWhen().GetResult())
			size = math.Max(size, rs)
			work += ew + rw + ts + es + 1
		}
		ds, dw := rough(c.GetDefresult())
		size = math.Max(size, ds)
		return size, work + dw + size + 1
	case n.GetCoalesceExpr() != nil, n.GetMinMaxExpr() != nil:
		args := n.GetCoalesceExpr().GetArgs()
		if n.GetMinMaxExpr() != nil {
			args = n.GetMinMaxExpr().GetArgs()
		}
		size, work := 128.0, 0.0
		for _, a := range args {
			s, w := rough(a)
			size = math.Max(size, s)
			work += w + s
		}
		return size, work + size + 1
	case n.GetAArrayExpr() != nil:
		s, w := sum(n.GetAArrayExpr().GetElements())
		return s, w + 2*s + 1
	case n.GetCollateClause() != nil:
		return rough(n.GetCollateClause().GetArg())
	case n.GetAIndirection() != nil:
		_, w := rough(n.GetAIndirection().GetArg())
		return 400, w + 801
	case n.GetBoolExpr() != nil:
		s, w := sum(n.GetBoolExpr().GetArgs())
		return 128, w + s + 129
	case n.GetNullTest() != nil:
		s, w := rough(n.GetNullTest().GetArg())
		return 128, w + s + 129
	case n.GetBooleanTest() != nil:
		s, w := rough(n.GetBooleanTest().GetArg())
		return 128, w + s + 129
	}
	return 128, 129
}

// ordering are the comparisons that may call the collation's strcoll.
var ordering = map[string]bool{"<": true, "<=": true, ">": true, ">=": true}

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
	"CollateClause": true, // COLLATE "C" only, which Parse adds
}

// forbiddenFragments may not appear in any name in an accepted tree.
var forbiddenFragments = []string{
	"set_config", "current_setting", "sleep", "advisory", "lo_", "pg_read",
	"pg_ls", "pg_stat", "dblink", "notify", "nextval", "currval", "setval",
	"txid", "terminate", "cancel", "backend", "query_to", "xml", "json",
	"regclass", "regproc", "regtype", "oid", "version", "inet_", "random",
	"uuid", "file", "repeat", "lpad", "rpad", "replace", "generate_series",
	"privilege", "pg_get", "timezone", "user", "role", "schema",
	"regex", "similar",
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
	"@>": true, "<@": true, "&&": true,
	"BETWEEN": true, "NOT BETWEEN": true,
}

// The rough work estimate is an upper bound in the same units: no accepted
// filter is over twice the budget by it, and the attacks are over the
// budget by it too.
func TestRoughWork(t *testing.T) {
	for _, input := range accepted {
		e, err := filter.Parse(input)
		require.NoError(t, err)
		assert.LessOrEqual(t, roughWork(e.SQL()), float64(2*filter.MaxRowWork), input)
	}
	for _, attack := range []string{
		filtertest.ReviewAttack("LIKE", "IN", "'09:00'"),
		filtertest.CaseChain(39) + ` LIKE 'x'`,
		`upper(upper(upper(description))) = 'x'`,
		strings.Repeat(`upper(description) ILIKE '%x%' OR `, 3) + `true`,
	} {
		assert.Greater(t, roughWork(attack), float64(filter.MaxRowWork), attack)
	}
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
		// The bounds on each function's arguments.
		`to_char(created_at, description) = ''`,
		`to_char(created_at, '` + strings.Repeat("Y", 65) + `') = ''`,
		`btrim(description, title) = ''`,
		`title LIKE description`,
		// No ordering of text without COLLATE "C", and no other COLLATE.
		`title < 'A'`,
		`'A' > description`,
		`(title || 'x') <= 'y'`,
		`'x' < ANY(labels)`,
		`title >= ALL(ARRAY['a'])`,
		`title BETWEEN 'a' AND 'b'`,
		`'m' NOT BETWEEN title AND 'z'`,
		`GREATEST(title, 'a') = 'b'`,
		`labels < ARRAY['a']`,
		`title COLLATE "en_US" < 'A'`,
		// An ARRAY[...] of text, or of untyped constants alone, is text[].
		`title > ARRAY['a']`,
		`ARRAY['a', NULL] >= labels`,
		`ARRAY[NULL] < ARRAY['b']`,
		`ARRAY['a'::text] BETWEEN labels AND '{z}'`,
		`title < ANY(ARRAY['a', NULL])`,
		`GREATEST(ARRAY['a'], labels) = labels`,
		`labels > COALESCE(ARRAY['a'])`,
		// No regular expression, in any form.
		`description ~ title`,
		`title ~ 'x'`,
		`title !~* 'x'`,
		`substring(title, 'x') = ''`,
		`substring(title FROM 'x' FOR '#') = ''`,
		`regexp_like(title, 'x')`,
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
		// IN and CASE that copy an operand, arrays where scalars belong,
		// numbers with exponents, and casts of text to numeric.
		filtertest.NestedArrayIn(`priority = 1`, 1, 4),
		filtertest.NestedArrayIn(`priority = 1`, 12, 4),
		filtertest.NestedSimpleCase(3, 8) + ` = 1`,
		`(` + filtertest.NestedSimpleCase(3, 6) + `) BETWEEN 1 AND 2`,
		filtertest.NestedScalarIn(6, 8),
		`labels IN ('{a}', '{b}')`,
		`title IN (ARRAY['a'], ARRAY['b'])`,
		`priority < 1e5`,
		`priority < 12345678901234567890123456789012345678901`,
		`'1e131071' * 2 > 0`,
		`title::numeric > 0`,
		`labels::text = ''`,
		`NULLIF('{a,b}', labels) || NULLIF('{c}', labels) = ''`,
		`length(labels) > 1`,
		`labels LIKE 'a%'`,
		strings.Repeat(`'a' = ANY(labels) OR `, 8) + `'a' = ANY(labels)`,
		`title LIKE '` + strings.Repeat("a", 129) + `'`,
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
	// Nor an ordering of an array of a type that is not text, which has no
	// collation, as FuzzParse found with title>(ARRAY[0]).
	for _, o := range filtertest.ArrayOrderingsNotOfText {
		e, err := filter.Parse(o.Filter)
		require.NoError(t, err, o.Filter)
		if problem := independentCheck(e.SQL()); problem != "" {
			t.Errorf("the independent check refuses %q (from %q): %s", e.SQL(), o.Filter, problem)
		}
	}
}
