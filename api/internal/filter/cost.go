package filter

import (
	"github.com/eswan18/gray/api/internal/filter/pgparse"
)

// This file is the cost model the data in allowlist.go describes: for a
// validated tree, the most bytes each expression's value can have, and the
// work of evaluating the filter's whole expression for one task.

// estimate bounds one expression: the most bytes its value can have, and
// the work of evaluating it once, in units.
type estimate struct {
	size int64
	work int64
}

// saturation caps sizes and work, so that no sum or product overflows; any
// value at it is far over MaxRowWork.
const saturation = int64(1) << 40

func plus(xs ...int64) int64 {
	total := int64(0)
	for _, x := range xs {
		total = min(total+min(x, saturation), saturation)
	}
	return total
}

func times(a, b int64) int64 {
	if a == 0 || b == 0 {
		return 0
	}
	if a >= saturation/b {
		return saturation
	}
	return a * b
}

// costModel computes estimates for a tree that has passed the checker.
type costModel struct {
	// crossed is the first node finished whose work is over MaxRowWork:
	// where the filter's running total crosses the budget.
	crossed *pgparse.Node
}

// of returns n's estimate.
func (m *costModel) of(n *pgparse.Node) estimate {
	e := m.compute(n)
	if e.work > MaxRowWork && m.crossed == nil {
		m.crossed = n
	}
	return e
}

// own is a node's own cost: the bytes of its inputs at factor, and the
// bytes of its result, which Postgres keeps until the row is done, and one
// unit for the node itself.
func own(inputs, factor, result int64) int64 {
	return plus(times(inputs, factor), result, 1)
}

func (m *costModel) compute(n *pgparse.Node) estimate {
	switch {
	case n == nil:
		return estimate{}
	case n.GetAConst() != nil:
		// A constant is made when the statement is planned, not per row.
		if s := n.GetAConst().GetSval(); s != nil {
			return estimate{size: int64(len(s.GetSval()))}
		}
		return estimate{size: smallBytes}
	case n.GetColumnRef() != nil:
		// Fetching a long column decompresses or copies it.
		size := columnSize(n)
		return estimate{size: size, work: own(size, copyFactor, 0)}
	case n.GetSqlvalueFunction() != nil:
		return estimate{size: smallBytes, work: own(0, copyFactor, smallBytes)}
	case n.GetTypeCast() != nil:
		return m.typeCast(n)
	case n.GetAExpr() != nil:
		return m.aExpr(n)
	case n.GetBoolExpr() != nil:
		return m.sumOf(n.GetBoolExpr().GetArgs(), 1)
	case n.GetNullTest() != nil:
		return m.sumOf([]*pgparse.Node{n.GetNullTest().GetArg()}, 1)
	case n.GetBooleanTest() != nil:
		return m.sumOf([]*pgparse.Node{n.GetBooleanTest().GetArg()}, 1)
	case n.GetCaseExpr() != nil:
		return m.caseExpr(n)
	case n.GetCoalesceExpr() != nil:
		return m.branches(n.GetCoalesceExpr().GetArgs(), false)
	case n.GetMinMaxExpr() != nil:
		// GREATEST and LEAST compare their arguments.
		return m.branches(n.GetMinMaxExpr().GetArgs(), true)
	case n.GetAArrayExpr() != nil:
		var e estimate
		for _, element := range n.GetAArrayExpr().GetElements() {
			el := m.of(element)
			e.size = plus(e.size, el.size)
			e.work = plus(e.work, el.work)
		}
		e.work = plus(e.work, own(e.size, copyFactor, e.size))
		return e
	case n.GetAIndirection() != nil:
		// A subscript of the labels: one label.
		arg := m.of(n.GetAIndirection().GetArg())
		return estimate{size: labelBytes, work: plus(arg.work, own(labelBytes, copyFactor, labelBytes))}
	case n.GetFuncCall() != nil:
		return m.funcCall(n)
	}
	// The checker lets nothing else through; if it did, refuse it.
	return estimate{size: saturation, work: saturation}
}

// columnSize is the most bytes the column n names can hold.
func columnSize(n *pgparse.Node) int64 {
	fields := n.GetColumnRef().GetFields()
	if len(fields) == 1 {
		if size, ok := columnBytes[fields[0].GetString_().GetSval()]; ok {
			return size
		}
	}
	return smallBytes
}

// sumOf is a node whose operands are list, with a small result: its work
// is theirs, and its own cost reads their results at perByte.
func (m *costModel) sumOf(list []*pgparse.Node, perByte int64) estimate {
	work, inputs := int64(0), int64(0)
	for _, operand := range list {
		e := m.of(operand)
		work = plus(work, e.work)
		inputs = plus(inputs, e.size)
	}
	return estimate{size: smallBytes, work: plus(work, own(inputs, perByte, smallBytes))}
}

// branches is COALESCE, GREATEST or LEAST: the largest of its operands,
// with every operand evaluated; GREATEST and LEAST also order them.
func (m *costModel) branches(list []*pgparse.Node, compare bool) estimate {
	var e estimate
	inputs := int64(0)
	for _, operand := range list {
		o := m.of(operand)
		e.size = max(e.size, o.size)
		e.work = plus(e.work, o.work)
		inputs = plus(inputs, o.size)
	}
	if !compare {
		inputs = 0
	}
	e.work = plus(e.work, own(inputs, orderingFactor(list...), e.size))
	return e
}

func (m *costModel) caseExpr(n *pgparse.Node) estimate {
	c := n.GetCaseExpr()
	var e estimate
	// A simple CASE evaluates its test once and compares it with each
	// WHEN; operandCopies counts it per WHEN in the node budget only.
	test := m.of(c.GetArg())
	e.work = test.work
	for _, w := range c.GetArgs() {
		when := m.of(w.GetCaseWhen().GetExpr())
		result := m.of(w.GetCaseWhen().GetResult())
		e.size = max(e.size, result.size)
		e.work = plus(e.work, when.work, result.work)
		if c.GetArg() != nil {
			e.work = plus(e.work, own(plus(test.size, when.size), copyFactor, 0))
		}
	}
	if d := c.GetDefresult(); d != nil {
		def := m.of(d)
		e.size = max(e.size, def.size)
		e.work = plus(e.work, def.work)
	}
	e.size = max(e.size, smallBytes)
	e.work = plus(e.work, own(0, copyFactor, e.size))
	return e
}

func (m *costModel) typeCast(n *pgparse.Node) estimate {
	arg := m.of(n.GetTypeCast().GetArg())
	var size int64
	switch target := valueType(n); target {
	case "text[]":
		// An array from a string constant: as long as the constant.
		size = arg.size
	case "text", "numeric":
		// Text, or a number's digits: no longer than the input, or than a
		// fixed-size value's text form.
		size = max(arg.size, smallBytes)
	default:
		size = smallBytes
	}
	return estimate{size: size, work: plus(arg.work, own(arg.size, copyFactor, size))}
}

func (m *costModel) aExpr(n *pgparse.Node) estimate {
	a := n.GetAExpr()
	op := ""
	if names := a.GetName(); len(names) > 0 {
		op = names[len(names)-1].GetString_().GetSval()
	}
	lexpr, rexpr := a.GetLexpr(), a.GetRexpr()
	switch a.GetKind().String() {
	case "AEXPR_IN":
		left := m.of(lexpr)
		items := rexpr.GetList().GetItems()
		copies := int64(len(items))
		if provenSingleAny(lexpr, items) {
			copies = 1
		}
		work, compared := times(left.work, copies), int64(0)
		for _, item := range items {
			i := m.of(item)
			work = plus(work, i.work)
			compared = plus(compared, left.size, i.size)
		}
		return estimate{size: smallBytes, work: plus(work, own(compared, copyFactor, smallBytes))}
	case "AEXPR_BETWEEN", "AEXPR_NOT_BETWEEN":
		// Postgres evaluates the left side twice, once for each bound, and
		// orders it against each.
		left := m.of(lexpr)
		bounds := rexpr.GetList().GetItems()
		work, compared := times(left.work, 2), int64(0)
		for _, bound := range bounds {
			b := m.of(bound)
			work = plus(work, b.work)
			compared = plus(compared, left.size, b.size)
		}
		factor := orderingFactor(append([]*pgparse.Node{lexpr}, bounds...)...)
		return estimate{size: smallBytes, work: plus(work, own(compared, factor, smallBytes))}
	case "AEXPR_OP_ANY", "AEXPR_OP_ALL":
		left, array := m.of(lexpr), m.of(rexpr)
		count, element := arrayShape(rexpr, array.size)
		compared := times(count, plus(left.size, element))
		factor := int64(copyFactor)
		if orderingOperators[op] {
			factor = orderingFactor(lexpr, rexpr)
		}
		return estimate{size: smallBytes, work: plus(left.work, array.work, own(compared, factor, smallBytes))}
	}
	if lexpr == nil {
		// A prefix + or -.
		r := m.of(rexpr)
		size := plus(r.size, 1)
		return estimate{size: size, work: plus(r.work, own(r.size, copyFactor, size))}
	}
	l, r := m.of(lexpr), m.of(rexpr)
	work := plus(l.work, r.work)
	inputs := plus(l.size, r.size)
	switch op {
	case "||":
		size := inputs
		return estimate{size: size, work: plus(work, own(inputs, copyFactor, size))}
	case "+", "-", "%":
		size := plus(max(l.size, r.size), 1)
		return estimate{size: size, work: plus(work, own(inputs, copyFactor, size))}
	case "*", "/":
		size := inputs
		if op == "/" {
			size = plus(l.size, quotientDigits)
		}
		digits := times(l.size, r.size) / mulDigitsPerUnit
		return estimate{size: size, work: plus(work, digits, own(inputs, copyFactor, size))}
	case "~~", "!~~":
		return estimate{size: smallBytes, work: plus(work, own(l.size, likeFactor(r.size), smallBytes), r.size)}
	case "~~*", "!~~*":
		return estimate{size: smallBytes, work: plus(work, own(l.size, ilikeFactor(r.size), smallBytes), r.size)}
	case "@>", "<@", "&&":
		// Each element of one array is compared with each of the other.
		lc, _ := arrayShape(lexpr, l.size)
		rc, _ := arrayShape(rexpr, r.size)
		compared := plus(times(lc, r.size), times(rc, l.size))
		return estimate{size: smallBytes, work: plus(work, own(compared, copyFactor, smallBytes))}
	}
	// A comparison, IS [NOT] DISTINCT FROM, or NULLIF, which yields its
	// left operand. Equality compares bytes; ordering may call strcoll.
	size := int64(smallBytes)
	if a.GetKind().String() == "AEXPR_NULLIF" {
		size = max(l.size, r.size)
	}
	factor := int64(copyFactor)
	if orderingOperators[op] {
		factor = orderingFactor(lexpr, rexpr)
	}
	return estimate{size: size, work: plus(work, own(inputs, factor, size))}
}

// orderingOperators order their operands, by the collation if they are
// text.
var orderingOperators = setOf("<", "<=", ">", ">=")

// orderingFactor is the factor of ordering operands: orderFactor if they
// may be text, which they are unless the model knows one of them has a type
// that is not text, since then Postgres orders them as that type.
func orderingFactor(operands ...*pgparse.Node) int64 {
	for _, n := range operands {
		switch valueType(n) {
		case "", "unknown", "text", "text[]":
		default:
			return copyFactor
		}
	}
	return orderFactor
}

// factorOf is the factor for a time per byte in hundredths of a
// nanosecond: that time in units, rounded up, and at least 1.
func factorOf(centinanos int64) int64 {
	return max((centinanos+unitCentinanos-1)/unitCentinanos, 1)
}

// likeFactor is LIKE's factor for a pattern of patternBytes.
func likeFactor(patternBytes int64) int64 {
	return factorOf(plus(likeCentinanos, times(likePatternCentinanos, patternBytes)))
}

// ilikeFactor is ILIKE's: it case-maps its subject with lower, then
// matches the result, up to caseExpansion times longer.
func ilikeFactor(patternBytes int64) int64 {
	return factorOf(lowerCentinanos) + caseExpansion*likeFactor(patternBytes)
}

// searchFactor is strpos's and position's for a needle of needleBytes.
func searchFactor(needleBytes int64) int64 {
	return factorOf(plus(searchCentinanos, times(searchPatternCentinanos, needleBytes)))
}

// arrayShape bounds an array operand of size bytes: how many elements it
// has, and the bytes of each.
func arrayShape(n *pgparse.Node, size int64) (count, element int64) {
	switch {
	case isLabels(n):
		return labelsCount, labelBytes
	case n.GetAArrayExpr() != nil:
		return int64(max(len(n.GetAArrayExpr().GetElements()), 1)), size
	}
	// A string constant cast to an array: at most one element for every
	// two bytes, none longer than the string.
	return (size + 1) / 2, size
}

func (m *costModel) funcCall(n *pgparse.Node) estimate {
	f := n.GetFuncCall()
	names := f.GetFuncname()
	fn := functions[names[len(names)-1].GetString_().GetSval()]
	args := f.GetArgs()
	estimates := make([]estimate, len(args))
	work, inputs := int64(0), int64(0)
	for i, a := range args {
		estimates[i] = m.of(a)
		work = plus(work, estimates[i].work)
		inputs = plus(inputs, estimates[i].size)
	}
	first := estimate{}
	if len(estimates) > 0 {
		first = estimates[0]
	}
	size, factor := int64(smallBytes), int64(copyFactor)
	switch fn.cost {
	case costFixed, costScan, costLabelsHeader:
	case costCaseMap:
		size, factor = times(first.size, caseExpansion), factorOf(upperCentinanos)
		if names[len(names)-1].GetString_().GetSval() == "lower" {
			factor = factorOf(lowerCentinanos)
		}
	case costTrim:
		size = first.size
	case costSlice:
		size = first.size
		if count, ok := sliceCount(names[len(names)-1].GetString_().GetSval(), args); ok && count >= 0 {
			size = min(first.size, times(count, 4))
		}
	case costSearch:
		if len(args) == 2 {
			factor = searchFactor(estimates[1].size)
		}
	case costToChar:
		if len(args) == 2 {
			size = times(estimates[1].size, toCharItemBytes)
		}
	case costNumber:
		size = max(first.size, smallBytes)
	case costRound:
		size = plus(max(first.size, smallBytes), maxRoundPlaces)
	case costLabelsScan:
		value := int64(0)
		if len(estimates) == 2 {
			value = estimates[1].size
		}
		inputs = times(labelsCount, plus(labelBytes, value))
	default:
		return estimate{size: saturation, work: saturation}
	}
	return estimate{size: size, work: plus(work, own(inputs, factor, size))}
}

// sliceCount returns the constant count of characters a call of name
// keeps, if it has one: the second argument of left and right, the third
// of substr and substring.
func sliceCount(name string, args []*pgparse.Node) (int64, bool) {
	at := 2
	if name == "left" || name == "right" {
		at = 1
	}
	if len(args) <= at {
		return 0, false
	}
	return integerConstant(args[at])
}

// valueType returns the type of n's value, as Postgres would resolve it,
// or "" if that is not known here: "unknown" for an untyped literal or
// NULL, which takes its type from where it stands.
func valueType(n *pgparse.Node) string {
	switch {
	case n == nil:
		return ""
	case n.GetAConst() != nil:
		k := n.GetAConst()
		switch {
		case k.GetIval() != nil:
			return "int4"
		case k.GetFval() != nil:
			return "numeric"
		case k.GetBoolval() != nil:
			return "bool"
		}
		return "unknown"
	case n.GetColumnRef() != nil:
		fields := n.GetColumnRef().GetFields()
		if len(fields) == 1 {
			return columnTypes[fields[0].GetString_().GetSval()]
		}
		return ""
	case n.GetTypeCast() != nil:
		tn := n.GetTypeCast().GetTypeName()
		names := tn.GetNames()
		if len(names) == 0 {
			return ""
		}
		name := names[len(names)-1].GetString_().GetSval()
		if len(tn.GetArrayBounds()) > 0 {
			return name + "[]"
		}
		return name
	case n.GetSqlvalueFunction() != nil:
		return keywordTypes[n.GetSqlvalueFunction().GetOp().String()]
	case n.GetBoolExpr() != nil, n.GetNullTest() != nil, n.GetBooleanTest() != nil:
		return "bool"
	case n.GetAIndirection() != nil:
		return "text"
	case n.GetFuncCall() != nil:
		names := n.GetFuncCall().GetFuncname()
		if len(names) == 0 {
			return ""
		}
		return functions[names[len(names)-1].GetString_().GetSval()].returns
	case n.GetAExpr() != nil:
		a := n.GetAExpr()
		op := ""
		if names := a.GetName(); len(names) == 1 {
			op = names[0].GetString_().GetSval()
		}
		switch kind := a.GetKind().String(); {
		case kind == "AEXPR_NULLIF":
			return valueType(a.GetLexpr())
		case kind != "AEXPR_OP":
			// IN, BETWEEN, LIKE, ILIKE, IS DISTINCT FROM, ANY and ALL.
			return "bool"
		}
		switch op {
		case "=", "<>", "<", "<=", ">", ">=", "~~", "~~*", "!~~", "!~~*", "@>", "<@", "&&":
			return "bool"
		case "||":
			return "text"
		case "+", "-":
			if a.GetLexpr() != nil && valueType(a.GetLexpr()) == "date" && valueType(a.GetRexpr()) == "int4" {
				// CURRENT_DATE + 1.
				return "date"
			}
		}
		return ""
	case n.GetCaseExpr() != nil:
		c := n.GetCaseExpr()
		results := []*pgparse.Node{c.GetDefresult()}
		for _, w := range c.GetArgs() {
			results = append(results, w.GetCaseWhen().GetResult())
		}
		return sameType(results)
	case n.GetCoalesceExpr() != nil:
		return sameType(n.GetCoalesceExpr().GetArgs())
	case n.GetMinMaxExpr() != nil:
		return sameType(n.GetMinMaxExpr().GetArgs())
	}
	return ""
}

// sameType returns the type all of list has, ignoring missing operands, or
// "".
func sameType(list []*pgparse.Node) string {
	common := ""
	for _, n := range list {
		if n == nil {
			continue
		}
		t := valueType(n)
		if t == "" || (common != "" && t != common) {
			return ""
		}
		common = t
	}
	return common
}

// provenSingleAny reports whether Postgres builds IN's items into one
// = ANY, evaluating lexpr once: there is at most one item, or every item is
// an untyped literal or has lexpr's own type, or all are numbers. See the
// types in allowlist.go.
func provenSingleAny(lexpr *pgparse.Node, items []*pgparse.Node) bool {
	if len(items) <= 1 {
		return true
	}
	left := valueType(lexpr)
	if left == "" || left == "unknown" {
		return false
	}
	for _, item := range items {
		switch t := valueType(item); {
		case t == "unknown", t == left:
		case numberTypes[left] && numberTypes[t]:
		default:
			return false
		}
	}
	return true
}
