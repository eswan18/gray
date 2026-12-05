package filter

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/eswan18/gray/api/internal/filter/pgparse"
)

// nodeKinds returns every kind of node the parser library defines, by
// name, with its message's descriptor.
func nodeKinds(t *testing.T) map[string]protoreflect.FieldDescriptor {
	t.Helper()
	oneof := (&pgparse.Node{}).ProtoReflect().Descriptor().Oneofs().ByName("node")
	require.NotNil(t, oneof)
	kinds := map[string]protoreflect.FieldDescriptor{}
	for i := range oneof.Fields().Len() {
		fd := oneof.Fields().Get(i)
		kinds[string(fd.Message().Name())] = fd
	}
	require.Greater(t, len(kinds), 200, "the library defines a few hundred node kinds")
	return kinds
}

// emptyNode returns a node of the given kind with nothing else set.
func emptyNode(fd protoreflect.FieldDescriptor) *pgparse.Node {
	n := &pgparse.Node{}
	m := n.ProtoReflect()
	m.Set(fd, protoreflect.ValueOfMessage(m.NewField(fd).Message()))
	return n
}

func requireNotAllowed(t *testing.T, err error, msgAndArgs ...any) *Error {
	t.Helper()
	require.Error(t, err, msgAndArgs...)
	var fe *Error
	require.True(t, errors.As(err, &fe), "want a *Error, got %T: %v", err, err)
	assert.Equal(t, KindNotAllowed, fe.Kind, msgAndArgs...)
	return fe
}

// Every kind of node the library defines is refused as an expression,
// whether or not this package mentions it, unless it is on the list. Of
// the kinds on the list, only an empty ARRAY[] is complete with nothing
// set; the others refuse their empty form too.
func TestEveryNodeKindIsRefusedUnlessAllowed(t *testing.T) {
	for kind, fd := range nodeKinds(t) {
		n := emptyNode(fd)
		require.Equal(t, kind, pgparse.Kind(n))
		c := &checker{}
		err := c.expr(n)
		if kind == "A_ArrayExpr" {
			assert.NoError(t, err)
			continue
		}
		fe := requireNotAllowed(t, err, "kind %s", kind)
		if !exprKinds[kind] {
			assert.NotEmpty(t, fe.Message)
		}
	}
	// And a nil or empty node.
	requireNotAllowed(t, (&checker{}).expr(nil))
	requireNotAllowed(t, (&checker{}).expr(&pgparse.Node{}))
}

// The allowlist names only kinds and fields that exist, so a typo cannot
// silently refuse, or mean something else.
func TestAllowlistNamesRealKindsAndFields(t *testing.T) {
	kinds := nodeKinds(t)
	for kind, fields := range nodeFields {
		fd, ok := kinds[kind]
		require.True(t, ok, "no node kind %q", kind)
		for _, f := range fields {
			assert.NotNil(t, fd.Message().Fields().ByName(protoreflect.Name(f)), "%s has no field %q", kind, f)
		}
	}
	for kind := range exprKinds {
		assert.Contains(t, nodeFields, kind, "expression kind %s has no fields listed", kind)
	}
	typeName := kinds["TypeCast"].Message().Fields().ByName("type_name").Message()
	require.NotNil(t, typeName)
	for _, f := range typeNameFields {
		assert.NotNil(t, typeName.Fields().ByName(protoreflect.Name(f)), "TypeName has no field %q", f)
	}
}

// parsed returns the tree of expr, which must parse.
func parsed(t *testing.T, expr string) *pgparse.Node {
	t.Helper()
	n, err := pgparse.ParseWhere(expr)
	require.NoError(t, err)
	return n
}

// inner returns the message n holds, for a test to change.
func innerOf(n *pgparse.Node) protoreflect.Message {
	m := n.ProtoReflect()
	return m.Get(m.WhichOneof(m.Descriptor().Oneofs().ByName("node"))).Message()
}

func setField(t *testing.T, m protoreflect.Message, name string, v protoreflect.Value) {
	t.Helper()
	fd := m.Descriptor().Fields().ByName(protoreflect.Name(name))
	require.NotNil(t, fd, "no field %q", name)
	m.Set(fd, v)
}

// checkTree runs the whole check Parse runs on n, the parse of input.
func checkTree(input string, n *pgparse.Node) error {
	total, _, err := measure(n)
	if err != nil {
		return err
	}
	c := newChecker(input)
	if err := c.expr(n); err != nil {
		return err
	}
	return c.consumedAll(total)
}

// A field the parser never sets, or one a later version of the library
// adds, is refused on every allowed kind: the walker checks fields against
// a list, not just kinds. Each tree is accepted unchanged, so the change
// is what is refused.
func TestUnlistedFieldsAreRefused(t *testing.T) {
	unknown := protoreflect.RawFields{0xf8, 0x01, 0x01} // field 31, varint 1
	for _, tc := range []struct {
		name, expr string
		change     func(t *testing.T, n *pgparse.Node)
	}{
		{"an expression in an unlisted field", `true AND true`, func(t *testing.T, n *pgparse.Node) {
			setField(t, innerOf(n), "xpr", protoreflect.ValueOfMessage(parsed(t, `pg_sleep(1)`).ProtoReflect()))
		}},
		{"an unlisted flag", `title IS NULL`, func(t *testing.T, n *pgparse.Node) {
			setField(t, innerOf(n), "argisrow", protoreflect.ValueOfBool(true))
		}},
		{"an unlisted scalar", `CASE WHEN true THEN 1 END = 1`, func(t *testing.T, n *pgparse.Node) {
			setField(t, innerOf(n.GetAExpr().GetLexpr()), "casetype", protoreflect.ValueOfUint32(16))
		}},
		{"a TypeName flag", `title::text = 'x'`, func(t *testing.T, n *pgparse.Node) {
			setField(t, n.GetAExpr().GetLexpr().GetTypeCast().GetTypeName().ProtoReflect(), "setof", protoreflect.ValueOfBool(true))
		}},
		{"a TypeName with an OID", `title::text = 'x'`, func(t *testing.T, n *pgparse.Node) {
			setField(t, n.GetAExpr().GetLexpr().GetTypeCast().GetTypeName().ProtoReflect(), "type_oid", protoreflect.ValueOfUint32(2205))
		}},
		{"unknown fields", `title = 'x'`, func(t *testing.T, n *pgparse.Node) {
			innerOf(n.GetAExpr().GetLexpr()).SetUnknown(unknown)
		}},
		{"unknown fields on a TypeName", `title::text = 'x'`, func(t *testing.T, n *pgparse.Node) {
			n.GetAExpr().GetLexpr().GetTypeCast().GetTypeName().ProtoReflect().SetUnknown(unknown)
		}},
		{"a second column name part", `title = 'x'`, func(t *testing.T, n *pgparse.Node) {
			col := n.GetAExpr().GetLexpr().GetColumnRef()
			col.Fields = append(col.Fields, col.Fields[0])
		}},
		{"a precision on a keyword that takes none", `due_date = CURRENT_DATE`, func(t *testing.T, n *pgparse.Node) {
			setField(t, innerOf(n.GetAExpr().GetRexpr()), "typmod", protoreflect.ValueOfInt32(3))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.NoError(t, checkTree(tc.expr, parsed(t, tc.expr)))
			n := parsed(t, tc.expr)
			tc.change(t, n)
			requireNotAllowed(t, checkTree(tc.expr, n))
		})
	}
}

// The walker accounts for every node beneath the root: if it skipped one,
// consumedAll would refuse the tree.
func TestConsumedAllCountsEveryNode(t *testing.T) {
	for _, expr := range []string{
		`due_date < CURRENT_DATE + 7`,
		`CASE priority WHEN 1 THEN labels[1] ELSE NULLIF(title, '') END = 'x'`,
		`'{a}'::text[] && labels AND priority IN (1, 2) AND priority BETWEEN 1 AND 2`,
		`trim(both 'x' FROM title) = lower(coalesce(project, ''))`,
		`to_char(due_date, 'YYYY') = substring(title FROM 1 FOR 4)`,
	} {
		n := parsed(t, expr)
		total, _, err := measure(n)
		require.NoError(t, err)
		c := newChecker(expr)
		require.NoError(t, c.expr(n))
		assert.Equal(t, total, c.nodes, expr)
		require.NoError(t, c.consumedAll(total))
		requireNotAllowed(t, c.consumedAll(total+1))
	}
}

// A message quotes at most maxNameBytes of a name, cut on a character
// boundary and escaped.
func TestQuotedCutsLongNames(t *testing.T) {
	assert.Equal(t, `"title"`, quoted("title"))
	assert.Equal(t, `"a\nb"`, quoted("a\nb"))
	assert.Equal(t, `"a\x00b"`, quoted("a\x00b"))
	cut := quoted(strings.Repeat("é", 40)) // 80 bytes; 63 would split a character
	assert.True(t, utf8.ValidString(cut))
	assert.Equal(t, `"`+strings.Repeat("é", 31)+`"`, cut)
	assert.Equal(t, `"`+strings.Repeat("x", maxNameBytes)+`"`, quoted(strings.Repeat("x", 200)))
}

// Whether an operator was written OPERATOR(...) is read from the input; if
// the text cannot be found, the answer is yes, so the operator is refused.
func TestWrittenOperatorSyntaxFailsClosed(t *testing.T) {
	c := newChecker("a = b")
	require.GreaterOrEqual(t, c.offset, 0)
	at := func(i int) int32 { return int32(c.offset + i) }
	assert.False(t, c.writtenOperatorSyntax(at(2)))
	assert.True(t, c.writtenOperatorSyntax(-1))
	assert.True(t, c.writtenOperatorSyntax(at(100)))
	assert.True(t, c.writtenOperatorSyntax(at(-1)))
	assert.True(t, (&checker{input: "a = b", offset: -1}).writtenOperatorSyntax(at(2)))
	c = newChecker("a oPeRaToR(=) b")
	assert.True(t, c.writtenOperatorSyntax(at(2)))
}

// The function list is complete: every function has a form, every
// SQL-syntax function is on it, and every constrained argument has a role
// to name it by in messages.
func TestFunctionFormsAreComplete(t *testing.T) {
	for name, fn := range functions {
		assert.NotEmpty(t, fn.forms, name)
		for _, form := range fn.forms {
			for _, a := range form {
				if a.kind != anyArg {
					assert.NotEmpty(t, a.role, "%s has an argument with no role", name)
				}
			}
		}
	}
	for name := range sqlSyntaxFunctions {
		assert.Contains(t, functions, name)
	}
	assert.NotContains(t, functions, "concat")
}

// The expanded-size budget stands on its own: computed on trees that the
// other rules would refuse, it still counts each operand Postgres copies
// once per copy, so the review's attack is over budget even without the
// rule about arrays in IN.
func TestExpandedSize(t *testing.T) {
	size := func(t *testing.T, expr string) int {
		t.Helper()
		n, err := expandedSize(parsed(t, expr), func(*pgparse.Node) int { return 1 }, copiesOf, maxExpandedNodes)
		require.NoError(t, err)
		return n
	}
	// Counted by hand, as pgparse.Walk counts nodes.
	assert.Equal(t, 5, size(t, `priority = 1`))           // A_Expr, its name, ColumnRef and its name, A_Const
	assert.Equal(t, 12, size(t, `priority IN (1, 2, 3)`)) // the ColumnRef and its name three times
	assert.Equal(t, 9, size(t, `priority BETWEEN 1 AND 2`))
	assert.Equal(t, 11, size(t, `CASE priority WHEN 1 THEN 2 WHEN 3 THEN 4 END`))
	assert.Equal(t, 23, size(t, `(priority IN (1, 2)) IN (true, false)`))

	// The review's attack, and its variant with LIKE at the leaf, are far
	// over the budget; one level of it is not.
	review := func(leaf string, levels, items int) string {
		arrays := make([]string, items)
		for i := range arrays {
			arrays[i] = "ARRAY['a']"
		}
		x := leaf
		for range levels {
			x = "(CASE WHEN " + x + " THEN labels END)IN(" + strings.Join(arrays, ",") + ")"
		}
		return x
	}
	assert.Less(t, size(t, review(`priority = 1`, 1, 4)), maxExpandedNodes)
	assert.Greater(t, size(t, review(`priority = 1`, 12, 4)), maxExpandedNodes)
	assert.Greater(t, size(t, review(`description LIKE '%b'`, 6, 8)), maxExpandedNodes)
	// The count stops just past the budget, so it cannot overflow.
	assert.Equal(t, maxExpandedNodes+1, size(t, review(`priority = 1`, 12, 4)))
}

// The same walk, weighted, counts the plan and the labels: the plan each
// node at its planWeight and each column the filter names, once, at the
// rest of its weight; the labels each reference, times the copies Postgres
// may make of it.
func TestWeightedSize(t *testing.T) {
	weighed := func(t *testing.T, expr string, weight func(*pgparse.Node) int, limit int) int {
		t.Helper()
		n, err := expandedSize(parsed(t, expr), weight, planCopiesOf, limit)
		require.NoError(t, err)
		return n
	}
	// plan is the model's count less planAroundAFilter, which every filter
	// adds.
	plan := func(expr string) int {
		t.Helper()
		n, err := planSize(parsed(t, expr), maxPlanNodes)
		require.NoError(t, err)
		if n > maxPlanNodes {
			return n
		}
		return n - planAroundAFilter
	}
	// is_overdue's expression, once: 159 less the 3 its reference counts.
	const overdue = 159 - plainColumnWeight
	// A_Expr, its name, ColumnRef at 3 and its name, A_Const; and is_overdue's
	// expression.
	assert.Equal(t, 7+overdue, plan(`is_overdue = true`))
	// A plain column is its reference alone.
	assert.Equal(t, 7, plan(`priority = 1`))
	// A column named three times is computed once.
	assert.Equal(t, 1+3*4+overdue, plan(`is_overdue AND is_overdue AND is_overdue`))
	assert.Equal(t, 1+2*4+overdue+37-plainColumnWeight, plan(`is_overdue AND is_ready`))
	// A date keyword counts 2, for the cast Postgres may put on it.
	assert.Equal(t, 1+1+2+3+1, plan(`CURRENT_DATE < created_at`))
	// BETWEEN's left side twice: 2 × (3 + 1) + the A_Expr, its name, its
	// list and two bounds.
	assert.Equal(t, 13+overdue, plan(`is_overdue BETWEEN false AND true`))
	// GREATEST of k: 1 + k × 4, twice.
	assert.Equal(t, 2*(1+160*4)+5+overdue, plan(`GREATEST(`+strings.Repeat(`is_overdue, `, 159)+`is_overdue) BETWEEN false AND true`))
	// is_overdue named 164 times under a BETWEEN, the densest filter the
	// 2,000-byte input allows: a model that charged every reference the
	// column's whole expression counted it 19,687 before the fence, and
	// 20,015 with the weights first measured behind it.
	assert.Equal(t, 2*(1+164*4)+5+overdue, plan(`GREATEST(`+strings.Repeat(`is_overdue, `, 163)+`is_overdue) BETWEEN false AND true`))
	// Counted once per item of an IN that may not be one = ANY; once for
	// one that is.
	assert.Equal(t, 5*(1+150*4)+3+5+overdue, plan(`GREATEST(`+strings.Repeat(`is_overdue, `, 149)+`is_overdue) IN (1, 2, 3, 4, 5)`))
	assert.Equal(t, 1+150*4+3+5+overdue, plan(`GREATEST(`+strings.Repeat(`is_overdue, `, 149)+`is_overdue) IN (true, false, true, false, true)`))
	// A simple CASE's test is planned once, and the CASE counts what
	// Postgres adds to it: 3 for each WHEN and 1 for the missing ELSE; a
	// searched CASE, only the 1.
	assert.Equal(t, 1+2*3+1+4+2*3+overdue, plan(`CASE is_overdue WHEN true THEN 1 WHEN false THEN 2 END`))
	assert.Equal(t, 1+2*3+4+2*3+1+overdue, plan(`CASE is_overdue WHEN true THEN 1 WHEN false THEN 2 ELSE 3 END`))
	// = and its name, the CASE and its NULL default, the WHEN, priority = 1
	// (7), and two constants.
	assert.Equal(t, 2+2+1+7+2, plan(`CASE WHEN priority = 1 THEN 1 END = 1`))
	// Every filter counts planAroundAFilter.
	n, err := planSize(parsed(t, `true`), maxPlanNodes)
	require.NoError(t, err)
	assert.Equal(t, 1+planAroundAFilter, n)
	// The count stops just past its limit however much a tree copies: here
	// the review's attack, which Parse refuses on other grounds first.
	x := `priority = 1`
	for range 12 {
		x = "(CASE WHEN " + x + " THEN labels END)IN(ARRAY['a'],ARRAY['a'],ARRAY['a'],ARRAY['a'])"
	}
	assert.Equal(t, maxPlanNodes+1, plan(x))

	labels := func(expr string) int { return weighed(t, expr, labelsWeight, MaxLabelsRefs) }
	assert.Equal(t, 0, labels(`priority = 1`))
	assert.Equal(t, 2, labels(`labels[1] = 'a' OR 'b' = ANY(labels)`))
	assert.Equal(t, 2, labels(`labels[1] BETWEEN 'a' AND 'b'`))
	assert.Equal(t, 1, labels(`labels[1] IN ('a', 'b', 'c')`))
	assert.Equal(t, 3, labels(`labels[1] IN ('a', 'b', 1)`))
	assert.Equal(t, MaxLabelsRefs+1, labels(`labels[1] IN (`+strings.Repeat(`1, `, 20)+`1)`))

	// Every column has a weight of at least 1, and only columns have
	// weights.
	for _, c := range Columns {
		assert.GreaterOrEqual(t, ColumnWeight(c), 1, c)
		assert.NotEmpty(t, ColumnType(c), c)
	}
	for c := range columnWeights {
		assert.True(t, columns[c], c)
	}
	assert.Zero(t, ColumnWeight("nope"))
	assert.Empty(t, ColumnType("nope"))
}

// Without the rule about arrays in IN, the budget alone refuses the
// review's attack: a checker that skips that rule is simulated by measuring
// the attack tree after the rest of Parse would have accepted it.
func TestBudgetRefusesAttackWithoutInRule(t *testing.T) {
	x := `priority = 1`
	for range 12 {
		x = "(CASE WHEN " + x + " THEN priority END)IN(1,2,3,4)"
	}
	// This scalar form passes every rule but the budget.
	_, err := Parse(x)
	fe := &Error{}
	require.ErrorAs(t, err, &fe)
	assert.Equal(t, KindTooLarge, fe.Kind)
	assert.Contains(t, fe.Message, "Postgres would evaluate more than")
}
