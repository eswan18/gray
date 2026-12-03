package filter

import (
	"errors"
	"fmt"

	"github.com/eswan18/gray/api/internal/filter/pgparse"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// This file makes every comparison that orders text compare bytes.
//
// Ordering text calls the collation's strcoll (varstr_cmp), and under a
// glibc locale strcoll is quadratic on a letter followed by a run of
// characters it ignores: `description < 'A'` took 40 s for one row of 'a'
// and 19,999 zero-width spaces, and nothing interrupted it. So the rebuilt
// SQL gives each such comparison an explicit COLLATE "C", under which
// varstr_cmp is memcmp. A filter's ordering of text is then byte order,
// which for UTF-8 is code point order, whatever the database's locale.
//
// Nothing else a filter may do calls strcoll. Equality (=, <>, IN, IS
// DISTINCT FROM, NULLIF, a simple CASE, = ANY, the array operators @>, <@
// and &&, and array_position) compares bytes for a deterministic collation
// (texteq, and the element type's equality in arrayfuncs.c). LIKE, ILIKE,
// strpos, position, starts_with, trim and || compare or copy bytes or
// characters. upper, lower and ILIKE map case under the database's
// collation, which is linear, and keep it.
//
// The user may not write COLLATE; only this file adds it, after the
// checker and the cost model, which charges ordering as a byte comparison.

// textKind is what the model knows of a value's type, for collation.
type textKind int

const (
	// notText is a value of a type with no collation: a number, a
	// boolean, a date or time, a uuid, or an array of one, such as
	// ARRAY[0]. Comparing it with text is an error, so a comparison with
	// one is never of text, and COLLATE on it is an error too.
	notText textKind = iota
	// textValue is text or an array of text.
	textValue
	// untypedText is a string constant or NULL, which takes the type of
	// what it is compared with; on its own, text. COLLATE on it is kept
	// if it becomes text and dropped if it does not (coerce_type), so it
	// is always safe to put there.
	untypedText
)

// kindOf returns the kind of n's value as Postgres resolves it, for the
// nodes the checker accepts.
func kindOf(n *pgparse.Node) textKind {
	switch {
	case n == nil:
		return untypedText
	case n.GetAConst() != nil:
		k := n.GetAConst()
		if k.GetSval() != nil || k.GetIsnull() {
			return untypedText
		}
		return notText
	case n.GetColumnRef() != nil:
		fields := n.GetColumnRef().GetFields()
		if len(fields) == 1 {
			switch columnTypes[fields[0].GetString_().GetSval()] {
			case "text", "text[]":
				return textValue
			}
		}
		return notText
	case n.GetTypeCast() != nil:
		names := n.GetTypeCast().GetTypeName().GetNames()
		if len(names) > 0 && names[len(names)-1].GetString_().GetSval() == "text" {
			return textValue
		}
		return notText
	case n.GetSqlvalueFunction() != nil:
		return notText
	case n.GetFuncCall() != nil:
		names := n.GetFuncCall().GetFuncname()
		if len(names) > 0 && textFunctions[names[len(names)-1].GetString_().GetSval()] {
			return textValue
		}
		return notText
	case n.GetAExpr() != nil:
		a := n.GetAExpr()
		switch a.GetKind().String() {
		case "AEXPR_NULLIF":
			return combine([]*pgparse.Node{a.GetLexpr(), a.GetRexpr()})
		case "AEXPR_OP":
			if a.GetLexpr() != nil && len(a.GetName()) == 1 && a.GetName()[0].GetString_().GetSval() == "||" {
				return textValue
			}
		}
		// Arithmetic, a prefix sign, and every test (comparisons, IN,
		// BETWEEN, LIKE, IS DISTINCT FROM, ANY and ALL, the array
		// operators), which yield a boolean.
		return notText
	case n.GetBoolExpr() != nil, n.GetNullTest() != nil, n.GetBooleanTest() != nil:
		return notText
	case n.GetCaseExpr() != nil:
		c := n.GetCaseExpr()
		results := []*pgparse.Node{c.GetDefresult()} // nil, an ELSE NULL, if missing
		for _, w := range c.GetArgs() {
			results = append(results, w.GetCaseWhen().GetResult())
		}
		return combine(results)
	case n.GetCoalesceExpr() != nil:
		return combine(n.GetCoalesceExpr().GetArgs())
	case n.GetMinMaxExpr() != nil:
		return combine(n.GetMinMaxExpr().GetArgs())
	case n.GetAArrayExpr() != nil:
		return combine(n.GetAArrayExpr().GetElements())
	case n.GetAIndirection() != nil:
		// A subscript of the labels: one label.
		return textValue
	case n.GetCollateClause() != nil:
		return kindOf(n.GetCollateClause().GetArg())
	}
	// The checker accepts nothing else; were it to, it may be text.
	return textValue
}

// combine is the kind of a value Postgres resolves from list, as
// select_common_type does for CASE, COALESCE, GREATEST, LEAST, NULLIF and
// ARRAY: text if any is text; otherwise not text if any is not; and text
// if all are untyped, since untyped constants alone resolve to text.
func combine(list []*pgparse.Node) textKind {
	seenNotText := false
	for _, n := range list {
		switch kindOf(n) {
		case textValue:
			return textValue
		case notText:
			seenNotText = true
		}
	}
	if seenNotText {
		return notText
	}
	return textValue
}

// orderingOperators are the operators that order their operands, by the
// collation where they are text.
var orderingOperators = setOf("<", "<=", ">", ">=")

// collateTarget is an operand that must carry COLLATE "C", and how to put
// the wrapped operand in its place.
type collateTarget struct {
	operand *pgparse.Node
	set     func(*pgparse.Node)
}

// orderingTarget returns the operand of n to put COLLATE "C" on, if n
// orders values that may be text. One explicit collation on an operand
// decides the comparison's: an explicit collation wins over the implicit
// ones of the other operands (parse_collate.c), and every one this file
// adds is "C", so two never conflict. It goes on an operand that is text
// where there is one, and otherwise on an untyped one.
//
//   - a < b, and <=, >, >=: on a if a is text, else on b if b is text,
//     else on a.
//   - x BETWEEN a AND b, and NOT BETWEEN: on x, which Postgres copies into
//     both comparisons (x >= a AND x <= b).
//   - x < ANY(array), and ALL: on x, the scalar side.
//   - GREATEST(...) and LEAST(...): on the first argument that is text,
//     else on the first. The result then has the collation "C" too, so
//     upper, lower and ILIKE of it map ASCII letters only.
//
// None is needed where an operand is not text: Postgres then compares as
// that type, or refuses the comparison.
func orderingTarget(n *pgparse.Node) (collateTarget, bool) {
	if a := n.GetAExpr(); a != nil {
		l, r := a.GetLexpr(), a.GetRexpr()
		op := ""
		if names := a.GetName(); len(names) == 1 {
			op = names[0].GetString_().GetSval()
		}
		switch a.GetKind().String() {
		case "AEXPR_OP":
			if l == nil || !orderingOperators[op] || kindOf(l) == notText || kindOf(r) == notText {
				return collateTarget{}, false
			}
			if kindOf(l) != textValue && kindOf(r) == textValue {
				return collateTarget{r, func(c *pgparse.Node) { a.Rexpr = c }}, true
			}
			return collateTarget{l, func(c *pgparse.Node) { a.Lexpr = c }}, true
		case "AEXPR_OP_ANY", "AEXPR_OP_ALL":
			if !orderingOperators[op] || kindOf(l) == notText || kindOf(r) == notText {
				return collateTarget{}, false
			}
			return collateTarget{l, func(c *pgparse.Node) { a.Lexpr = c }}, true
		case "AEXPR_BETWEEN", "AEXPR_NOT_BETWEEN":
			if kindOf(l) == notText {
				return collateTarget{}, false
			}
			textBound := false
			for _, b := range r.GetList().GetItems() {
				if kindOf(b) != notText {
					textBound = true
				}
			}
			if !textBound {
				return collateTarget{}, false
			}
			return collateTarget{l, func(c *pgparse.Node) { a.Lexpr = c }}, true
		}
		return collateTarget{}, false
	}
	if m := n.GetMinMaxExpr(); m != nil {
		args := m.GetArgs()
		if len(args) == 0 || combine(args) != textValue {
			return collateTarget{}, false
		}
		for _, a := range args {
			if kindOf(a) == notText {
				return collateTarget{}, false
			}
		}
		at := 0
		for i, a := range args {
			if kindOf(a) == textValue {
				at = i
				break
			}
		}
		return collateTarget{args[at], func(c *pgparse.Node) { m.Args[at] = c }}, true
	}
	return collateTarget{}, false
}

// collateOrderings puts COLLATE "C" on the operand of every comparison in
// tree that orders text. It decides every target before it changes the
// tree, so each decision sees the tree as the checker passed it.
func collateOrderings(tree *pgparse.Node) error {
	var targets []collateTarget
	err := pgparse.Walk(tree, func(n *pgparse.Node, _ int) error {
		if t, ok := orderingTarget(n); ok {
			targets = append(targets, t)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("filter: collate: %w", err)
	}
	for _, t := range targets {
		wrapped, err := collateC(t.operand)
		if err != nil {
			return err
		}
		t.set(wrapped)
	}
	return nil
}

// collateC returns operand wrapped in COLLATE "C", at operand's location,
// built from the parser's own tree for that clause.
func collateC(operand *pgparse.Node) (*pgparse.Node, error) {
	clause, err := pgparse.ParseWhere(`x COLLATE "C"`)
	if err != nil || clause.GetCollateClause() == nil {
		return nil, fmt.Errorf("filter: parse the COLLATE clause: %v", err)
	}
	cc := clause.GetCollateClause()
	cc.Arg = operand
	cc.Location = location(operand)
	return clause, nil
}

// errOtherCollation is stripCollations' answer for a COLLATE that names a
// collation other than "C".
var errOtherCollation = errors.New("filter: a COLLATE other than \"C\"")

// stripCollations returns n with every COLLATE "C" removed, its operand in
// its place: the tree a rebuilt filter had before collateOrderings. It is
// for parseRebuilt, which the tests use; it refuses any other COLLATE.
func stripCollations(n *pgparse.Node) (*pgparse.Node, error) {
	if n == nil {
		return nil, nil
	}
	if cc := n.GetCollateClause(); cc != nil {
		names := cc.GetCollname()
		if len(names) != 1 || names[0].GetString_().GetSval() != "C" {
			return nil, errOtherCollation
		}
		return stripCollations(cc.GetArg())
	}
	m := inner(n)
	if m == nil {
		return n, nil
	}
	var err error
	m.Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		if fd.Kind() != protoreflect.MessageKind {
			return true
		}
		if fd.IsList() {
			list := v.List()
			for i := range list.Len() {
				child, ok := list.Get(i).Message().Interface().(*pgparse.Node)
				if !ok {
					continue
				}
				var stripped *pgparse.Node
				if stripped, err = stripCollations(child); err != nil {
					return false
				}
				list.Set(i, protoreflect.ValueOfMessage(stripped.ProtoReflect()))
			}
			return true
		}
		child, ok := v.Message().Interface().(*pgparse.Node)
		if !ok {
			// A message that is not a node, such as a TypeName; nodes
			// inside it, such as an array bound, cannot hold COLLATE.
			return true
		}
		var stripped *pgparse.Node
		if stripped, err = stripCollations(child); err != nil {
			return false
		}
		m.Set(fd, protoreflect.ValueOfMessage(stripped.ProtoReflect()))
		return true
	})
	if err != nil {
		return nil, err
	}
	return n, nil
}
