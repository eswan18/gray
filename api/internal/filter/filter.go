// Package filter validates a filter, one SQL boolean expression over the
// columns of api.tasks written by a user, and rebuilds from its parse tree
// the SQL that runs, never from the user's text.
//
// The database runs a filter as a weak role, but that role can still call
// functions such as set_config, which could make it another user,
// pg_advisory_lock or pg_sleep, and can still run a single function call
// for minutes, which the statement timeout cannot interrupt. This package
// is what stops a filter from doing either. It is an allowlist
// (allowlist.go): it walks the parse tree and refuses every kind of node,
// every field of a node, every name, and every shape of argument that the
// list does not name. A kind of node it does not recognise is refused,
// never skipped.
//
// The rebuilt SQL is meant to run inside
//
//	SELECT id FROM api.tasks WHERE (<SQL>)
//
// with the search path set to "pg_catalog, pg_temp", so that every
// unqualified function, operator and type name means pg_catalog's.
package filter

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"google.golang.org/protobuf/reflect/protoreflect"

	"github.com/eswan18/gray/api/internal/filter/pgparse"
)

// DefaultTaskFilter is the filter of the default task list.
const DefaultTaskFilter = "is_ready AND completed_at IS NULL"

const (
	// MaxDepth is the deepest a filter's parse tree may be, counted in
	// nodes as pgparse.Walk counts them.
	MaxDepth = 50
	// MaxNodes is the most nodes a filter's parse tree may have.
	MaxNodes = 500
	// maxNameBytes is the most of a name a message quotes.
	maxNameBytes = 63
)

// ErrorKind says why Parse refused a filter.
type ErrorKind string

const (
	// KindSyntax: the input is not one SQL expression.
	KindSyntax ErrorKind = "syntax"
	// KindNotAllowed: the expression uses something not on the allowlist.
	KindNotAllowed ErrorKind = "not_allowed"
	// KindTooLarge: the input or its tree is over a limit.
	KindTooLarge ErrorKind = "too_large"
)

// Error is a filter Parse refused. Its Message is meant for the user who
// wrote the filter: it names what was refused, and quotes nothing of the
// input but one part of a name, of at most 63 bytes.
type Error struct {
	Kind    ErrorKind
	Message string
	// Position is the 1-based position, in characters, in the input of
	// what was refused, or 0 when there is no one position.
	Position int
}

func (e *Error) Error() string {
	if e.Position == 0 {
		return e.Message
	}
	return fmt.Sprintf("%s (at character %d)", e.Message, e.Position)
}

// Expr is a validated filter. Its zero value is not usable.
type Expr struct {
	sql string
}

// SQL returns the filter as SQL text rebuilt from its validated parse
// tree, never the input text. It is one expression, safe to place inside
// "WHERE (" and ")". Every comparison in it that orders text carries
// COLLATE "C" (collate.go), which a user may not write; without those
// clauses, Parse accepts it and rebuilds it unchanged.
func (e Expr) SQL() string { return e.sql }

// Parse validates input against the allowlist (section 9.2 of the server
// design) and rebuilds it as SQL. It returns a *Error for input that is
// not one expression, uses something not on the list, or is over a limit:
// MaxInputBytes of pgparse, MaxDepth, MaxNodes, MaxDescriptionRefs,
// MaxTitleRefs, MaxLabelsRefs, MaxProjectRefs, the expanded-size and plan
// budgets, MaxRowWork, or a rebuilt SQL longer than pgparse.MaxInputBytes.
// Any other error is a failure of the parser, not of the input.
func Parse(input string) (Expr, error) {
	if len(input) > pgparse.MaxInputBytes {
		return Expr{}, tooLarge("the filter is longer than %d bytes", pgparse.MaxInputBytes)
	}
	tree, err := pgparse.ParseWhere(input)
	if err != nil {
		var se *pgparse.SyntaxError
		if errors.As(err, &se) {
			return Expr{}, &Error{Kind: KindSyntax, Message: se.Message, Position: se.Position}
		}
		return Expr{}, fmt.Errorf("filter: parse: %w", err)
	}
	return check(input, tree)
}

// parseRebuilt parses sql, which Parse rebuilt, as Parse would parse it
// without the COLLATE "C" clauses Parse adds: it takes them out of the
// tree and checks and rebuilds the rest. It is for the tests, which hold
// Parse to rebuilding idempotently; it refuses any other COLLATE.
func parseRebuilt(sql string) (Expr, error) {
	tree, err := pgparse.ParseWhere(sql)
	if err != nil {
		return Expr{}, fmt.Errorf("filter: parse rebuilt SQL: %w", err)
	}
	if tree, err = stripCollations(tree); err != nil {
		return Expr{}, err
	}
	return check(sql, tree)
}

// check is Parse after the parser: it checks tree, the parse of input,
// against the allowlist and the budgets, and rebuilds it as SQL.
func check(input string, tree *pgparse.Node) (Expr, error) {
	if err := castArrayLiterals(tree); err != nil {
		return Expr{}, err
	}
	total, depth, err := measure(tree)
	switch {
	case err != nil:
		return Expr{}, err
	case depth > MaxDepth:
		return Expr{}, tooLarge("the filter is nested more than %d levels deep", MaxDepth)
	case total > MaxNodes:
		return Expr{}, tooLarge("the filter has more than %d parts", MaxNodes)
	}
	c := newChecker(input)
	if err := c.expr(tree); err != nil {
		return Expr{}, err
	}
	if err := c.consumedAll(total); err != nil {
		return Expr{}, err
	}
	// Budgets on the tree as Postgres may evaluate it, apart from the
	// rules above that keep Postgres from copying operands: its nodes, the
	// subqueries of labels, and the plan, with each column at its weight
	// in the view.
	expanded, err := expandedSize(tree, func(*pgparse.Node) int { return 1 }, copiesOf, maxExpandedNodes)
	if err != nil {
		return Expr{}, err
	}
	if expanded > maxExpandedNodes {
		return Expr{}, tooLarge("the filter is too complex: Postgres would evaluate more than %d parts of it", maxExpandedNodes)
	}
	labels, err := expandedSize(tree, labelsWeight, planCopiesOf, MaxLabelsRefs)
	if err != nil {
		return Expr{}, err
	}
	if labels > MaxLabelsRefs {
		return Expr{}, tooLarge("a filter may refer to labels at most %d times, counting each copy Postgres "+
			"makes, such as two for the left side of a BETWEEN", MaxLabelsRefs)
	}
	plan, err := planSize(tree, maxPlanNodes)
	if err != nil {
		return Expr{}, err
	}
	if plan > maxPlanNodes {
		return Expr{}, tooLarge("the filter is too complex for the database to plan: it uses computed columns, " +
			"such as is_overdue, is_ready and due_date, too many times")
	}
	// The work of a row's whole expression, which Postgres cannot
	// interrupt (allowlist.go, "The cost model").
	model := &costModel{}
	if model.of(tree).work > MaxRowWork {
		return Expr{}, &Error{Kind: KindTooLarge, Position: c.position(location(model.crossed)),
			Message: "the filter would do too much work on long text, such as the description, for each task; " +
				"use fewer or simpler operations on it"}
	}
	// Every ordering of text compares bytes (collate.go).
	if err := collateOrderings(tree); err != nil {
		return Expr{}, err
	}
	sql, err := pgparse.Deparse(tree)
	switch {
	case errors.Is(err, pgparse.ErrTooDeep):
		return Expr{}, tooLarge("the filter is nested too deeply")
	case errors.Is(err, pgparse.ErrCannotRebuild):
		// The deparser would print SQL that means something else, as it
		// does for 't'::boolean.
		return Expr{}, &Error{Kind: KindNotAllowed,
			Message: "this filter cannot be used as written; try writing it another way"}
	case err != nil:
		return Expr{}, fmt.Errorf("filter: rebuild: %w", err)
	}
	// The rebuilt SQL is held to the input's limit, so that it parses in
	// turn.
	if len(sql) > pgparse.MaxInputBytes {
		return Expr{}, tooLarge("the filter is longer than %d bytes once rebuilt as SQL", pgparse.MaxInputBytes)
	}
	return Expr{sql: sql}, nil
}

func tooLarge(format string, args ...any) *Error {
	return &Error{Kind: KindTooLarge, Message: fmt.Sprintf(format, args...)}
}

// errStop stops a pgparse.Walk early.
var errStop = errors.New("filter: stop")

// measure returns the number of nodes in the tree and its depth, as
// pgparse.Walk counts them. It stops counting once either is over its
// limit.
func measure(tree *pgparse.Node) (nodes, depth int, err error) {
	err = pgparse.Walk(tree, func(_ *pgparse.Node, d int) error {
		nodes++
		depth = max(depth, d)
		if nodes > MaxNodes || depth > MaxDepth {
			return errStop
		}
		return nil
	})
	if err != nil && !errors.Is(err, errStop) {
		return 0, 0, fmt.Errorf("filter: measure: %w", err)
	}
	return nodes, depth, nil
}

// expandedSize returns the total weight of the nodes in tree as Postgres
// may evaluate or plan it: each node once, except that an operand counts
// once for each copy copies says Postgres may make of it, inside any copy
// of its own parent. It stops counting just past limit, so a tree that
// would expand exponentially costs no more to measure than its own size.
//
// pgparse.Walk visits each node before its children, with its depth, so
// the node on a stack whose depth is one less is a node's parent.
func expandedSize(tree *pgparse.Node, weight func(*pgparse.Node) int, copies func(parent, child *pgparse.Node) int,
	limit int) (int, error) {
	type entry struct {
		n     *pgparse.Node
		depth int
		size  int
	}
	var stack []entry
	total := 0
	pop := func() {
		top := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if len(stack) == 0 {
			total = top.size
			return
		}
		parent := &stack[len(stack)-1]
		parent.size = min(parent.size+copies(parent.n, top.n)*top.size, limit+1)
	}
	err := pgparse.Walk(tree, func(n *pgparse.Node, depth int) error {
		for len(stack) > 0 && stack[len(stack)-1].depth >= depth {
			pop()
		}
		stack = append(stack, entry{n: n, depth: depth, size: min(weight(n), limit+1)})
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("filter: expanded size: %w", err)
	}
	for len(stack) > 0 {
		pop()
	}
	return total, nil
}

// labelsWeight counts a reference to labels.
func labelsWeight(n *pgparse.Node) int {
	if isLabels(n) {
		return 1
	}
	return 0
}

// planSize is the plan model's count for tree, which maxPlanNodes bounds
// (see columnWeights): each node at its planWeight, every operand counted
// once for each copy the plan holds of it (planCopiesOf), each reference to
// a column at plainColumnWeight; then, once for each column the filter
// names, however often, the rest of that column's weight, the expression
// the fence in api.tasks computes for it once a row; and planAroundAFilter.
// It stops counting just past limit.
func planSize(tree *pgparse.Node, limit int) (int, error) {
	size, err := expandedSize(tree, planWeight, planCopiesOf, limit)
	if err != nil {
		return 0, err
	}
	size = min(size+planAroundAFilter, limit+1)
	named := map[string]bool{}
	err = pgparse.Walk(tree, func(n *pgparse.Node, _ int) error {
		if fields := n.GetColumnRef().GetFields(); len(fields) == 1 {
			named[fields[0].GetString_().GetSval()] = true
		}
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("filter: plan size: %w", err)
	}
	for name := range named {
		size = min(size+ColumnWeight(name)-plainColumnWeight, limit+1)
	}
	return size, nil
}

// planWeight is a node's own weight in the plan, before planSize adds a
// column's expression once: plainColumnWeight for a column reference,
// sqlValueFunctionWeight for a date keyword, a CASE itself and the nodes
// Postgres adds to it that the parse tree does not have
// (caseNodesPerWhen, caseNodesWithoutElse), and 1 for any other node.
func planWeight(n *pgparse.Node) int {
	if n.GetColumnRef() != nil {
		return plainColumnWeight
	}
	if n.GetSqlvalueFunction() != nil {
		return sqlValueFunctionWeight
	}
	if e := n.GetCaseExpr(); e != nil {
		w := 1
		if e.GetArg() != nil {
			w += caseNodesPerWhen * len(e.GetArgs())
		}
		if e.GetDefresult() == nil {
			w += caseNodesWithoutElse
		}
		return w
	}
	return 1
}

// planAroundAFilter is what any filter may add to the plan beyond its own
// expression: a filter with a condition that names no column, such as
// CURRENT_DATE > '2026-01-01', beside one that does, gets a gating Result
// above the fence for it, which repeats the fence's outputs, a target entry
// and a reference for each of at most 15 columns, besides its own node.
// Measured, such a Result added 19 nodes beyond the conditions themselves;
// it can add at most 31.
const planAroundAFilter = 32

// sqlValueFunctionWeight is a date keyword's weight, such as CURRENT_DATE:
// itself, and the coercion Postgres adds where it meets another type, as
// in COALESCE(CURRENT_DATE, CURRENT_TIMESTAMP), which plans CURRENT_DATE
// as a cast of it to timestamptz. A constant's coercion is folded into the
// constant, and a column's is within plainColumnWeight.
const sqlValueFunctionWeight = 2

// The nodes Postgres's plan of a CASE has that its parse tree does not
// (transformCaseExpr in parse_expr.c). A simple CASE, CASE x WHEN v THEN
// ..., compares x with each WHEN's value: each WHEN plans as a comparison
// of a placeholder for x, a CaseTestExpr, with v, and the placeholder is
// coerced to the comparison's type when x's differs, as for an int2 x and
// a numeric v. A CASE with no ELSE has a NULL constant for its default.
const (
	caseNodesPerWhen     = 3
	caseNodesWithoutElse = 1
)

// planCopiesOf is copiesOf for the plan: what the plan holds, rather than
// what Postgres may evaluate. IN's left side is in it once where the cost
// model proves a single = ANY (provenSingleAny), and a simple CASE's test
// once, since the planner puts its value in each WHEN only when it is a
// constant (eval_const_expressions, CaseExpr), of weight 1.
func planCopiesOf(parent, child *pgparse.Node) int {
	if a := parent.GetAExpr(); a != nil && child == a.GetLexpr() && a.GetKind().String() == "AEXPR_IN" &&
		provenSingleAny(a.GetLexpr(), a.GetRexpr().GetList().GetItems()) {
		return 1
	}
	if e := parent.GetCaseExpr(); e != nil && child == e.GetArg() {
		return 1
	}
	return copiesOf(parent, child)
}

// ColumnType returns the type of column name of api.tasks as this package
// assumes it, in Postgres's short spelling (int2, text[], timestamptz), or
// "" for a name that is not a column. ColumnWeight returns the column's
// weight in the plan model, which bounds the nodes its first reference
// puts in the plan (columnWeights, or plainColumnWeight), or 0;
// PlainColumnWeight is what every later reference, and every copy, is
// charged, and PlanAroundAFilter what any filter is. PlanNodes returns the
// model's count for input, uncapped, whether or not Parse would accept it.
// They are for the tests in internal/store that hold them to the migrated
// view and to the plans Postgres makes.
func ColumnType(name string) string { return columnTypes[name] }

// ColumnWeight: see ColumnType.
func ColumnWeight(name string) int {
	if !columns[name] {
		return 0
	}
	if w, ok := columnWeights[name]; ok {
		return w
	}
	return plainColumnWeight
}

// PlainColumnWeight and PlanAroundAFilter: see ColumnType.
const (
	PlainColumnWeight = plainColumnWeight
	PlanAroundAFilter = planAroundAFilter
)

// PlanNodes: see ColumnType.
func PlanNodes(input string) (int, error) {
	tree, err := pgparse.ParseWhere(input)
	if err != nil {
		return 0, fmt.Errorf("filter: parse: %w", err)
	}
	if err := castArrayLiterals(tree); err != nil {
		return 0, err
	}
	return planSize(tree, math.MaxInt32)
}

// copiesOf returns how many times Postgres may evaluate child, a node
// directly beneath parent, each time it evaluates parent: from
// operandCopies, or 1.
func copiesOf(parent, child *pgparse.Node) int {
	if a := parent.GetAExpr(); a != nil {
		c, ok := operandCopies[a.GetKind().String()]
		if !ok || c.operand != "lexpr" || child != a.GetLexpr() {
			return 1
		}
		if c.perItem {
			return max(len(a.GetRexpr().GetList().GetItems()), 1)
		}
		return c.times
	}
	if e := parent.GetCaseExpr(); e != nil {
		c, ok := operandCopies["CaseExpr"]
		if !ok || c.operand != "arg" || child != e.GetArg() {
			return 1
		}
		if c.perItem {
			return max(len(e.GetArgs()), 1)
		}
		return c.times
	}
	return 1
}

// prefixBytes is the number of bytes pgparse parses before the input. A
// node's location is a byte offset in that text, so subtracting it gives
// an offset in the input. It is measured as the location of x in the parse
// of "x", rather than assumed. It is -1 if that fails.
var prefixBytes = sync.OnceValue(func() int {
	n, err := pgparse.ParseWhere("x")
	if err != nil || n.GetColumnRef() == nil {
		return -1
	}
	return int(n.GetColumnRef().GetLocation())
})

// checker walks a parse tree, refusing anything not on the allowlist.
//
// Its methods recurse through the fields of each kind of node that hold
// expressions; every node they examine they first pass to consume, which
// counts it and checks its fields against nodeFields. consumedAll then
// compares that count with the number of nodes pgparse.Walk finds, so a
// node in a field the walk does not look into is refused, not overlooked.
type checker struct {
	// input is the text that was parsed, used for positions and to see
	// how an operator was written.
	input string
	// offset is prefixBytes, or -1 if it is unknown.
	offset int
	// nodes is the number of nodes consumed so far.
	nodes int
	// refs counts the references to each column in columnRefLimits.
	refs map[string]int
}

func newChecker(input string) *checker {
	return &checker{input: input, offset: prefixBytes()}
}

// expr checks n as an expression.
func (c *checker) expr(n *pgparse.Node) error {
	kind := pgparse.Kind(n)
	if !exprKinds[kind] {
		return c.refuseKind(n, kind)
	}
	if err := c.consume(n, kind); err != nil {
		return err
	}
	switch kind {
	case "A_Const":
		return c.aConst(n)
	case "ColumnRef":
		return c.columnRef(n)
	case "A_Expr":
		return c.aExpr(n)
	case "BoolExpr":
		return c.boolExpr(n)
	case "NullTest":
		return c.nullTest(n)
	case "BooleanTest":
		return c.booleanTest(n)
	case "CaseExpr":
		return c.caseExpr(n)
	case "CoalesceExpr":
		return c.exprs(n, n.GetCoalesceExpr().GetArgs(), 1)
	case "MinMaxExpr":
		return c.minMaxExpr(n)
	case "A_ArrayExpr":
		return c.arrayExpr(n)
	case "A_Indirection":
		return c.indirection(n)
	case "TypeCast":
		return c.typeCast(n)
	case "FuncCall":
		return c.funcCall(n)
	case "SQLValueFunction":
		return c.sqlValueFunction(n)
	}
	// A kind on the list that this switch does not handle.
	return c.refuseKind(n, kind)
}

// exprs checks each of list as an expression, after checking that the
// list has at least the given number of them.
func (c *checker) exprs(owner *pgparse.Node, list []*pgparse.Node, least int) error {
	if len(list) < least {
		return c.refuse(owner, "a filter cannot contain this expression: it is missing a part")
	}
	for _, n := range list {
		if err := c.expr(n); err != nil {
			return err
		}
	}
	return nil
}

// part consumes n, which must be a node of kind want: a part of its
// parent, such as a String that is part of a name, rather than an
// expression.
func (c *checker) part(n *pgparse.Node, want string) error {
	if kind := pgparse.Kind(n); kind != want {
		return c.refuseKind(n, kind)
	}
	return c.consume(n, want)
}

// names consumes list, the parts of a name, and returns them.
func (c *checker) names(list []*pgparse.Node) ([]string, error) {
	parts := make([]string, 0, len(list))
	for _, n := range list {
		if err := c.part(n, "String"); err != nil {
			return nil, err
		}
		parts = append(parts, n.GetString_().GetSval())
	}
	return parts, nil
}

// consume counts n, whose kind is kind, and refuses it if a field of its
// message that nodeFields does not list for kind is set.
func (c *checker) consume(n *pgparse.Node, kind string) error {
	c.nodes++
	return c.checkFields(n, inner(n), kind, nodeFields[kind])
}

// consumedAll refuses the tree unless the walk consumed all total nodes
// that pgparse.Walk finds in it.
func (c *checker) consumedAll(total int) error {
	if c.nodes != total {
		return &Error{Kind: KindNotAllowed, Message: "this filter contains a part that cannot be checked"}
	}
	return nil
}

// checkFields refuses m, part of node n, if any field of m but those in
// allowed is set, or m holds fields unknown to this version of the
// library. what names m's kind in fieldRefusals.
func (c *checker) checkFields(n *pgparse.Node, m protoreflect.Message, what string, allowed []string) error {
	if m == nil {
		return c.refuseKind(n, "")
	}
	if len(m.GetUnknown()) > 0 {
		return c.refuse(n, "this filter contains a part that cannot be checked")
	}
	var unlisted string
	m.Range(func(fd protoreflect.FieldDescriptor, _ protoreflect.Value) bool {
		if !slices.Contains(allowed, string(fd.Name())) {
			unlisted = string(fd.Name())
			return false
		}
		return true
	})
	if unlisted == "" {
		return nil
	}
	if message, ok := fieldRefusals[what+"."+unlisted]; ok {
		return c.refuse(n, message)
	}
	return c.refuse(n, fmt.Sprintf("a filter cannot contain this expression (%s with %s)", what, unlisted))
}

// fieldRefusals are the messages for fields of an allowed node that a user
// can set, and that the allowlist refuses.
var fieldRefusals = map[string]string{
	"FuncCall.agg_order":        "a filter cannot use ORDER BY or WITHIN GROUP in a function call",
	"FuncCall.agg_filter":       "a filter cannot use FILTER (WHERE ...) in a function call",
	"FuncCall.over":             "a filter cannot use window functions (OVER)",
	"FuncCall.agg_within_group": "a filter cannot use WITHIN GROUP in a function call",
	"FuncCall.agg_star":         "a filter cannot use (*) in a function call, as in count(*)",
	"FuncCall.agg_distinct":     "a filter cannot use DISTINCT in a function call",
	"FuncCall.func_variadic":    "a filter cannot use VARIADIC in a function call",
	"A_Const.bsval":             "a filter cannot contain bit-string constants such as B'101' or X'1F'",
	"A_Indices.is_slice":        "a filter cannot use array slices such as labels[1:2]; use one subscript",
	"A_Indices.lidx":            "a filter cannot use array slices such as labels[1:2]; use one subscript",
}

func (c *checker) aConst(n *pgparse.Node) error {
	k := n.GetAConst()
	// A constant is either NULL or a value.
	if k.GetIsnull() == (k.GetVal() != nil) {
		return c.refuse(n, "a filter cannot contain this constant")
	}
	// The parser gives an integer that fits 32 bits as ival, and every
	// other number as the text of fval.
	if f := k.GetFval(); f != nil {
		if problem := numberProblem(f.GetFval()); problem != "" {
			return c.refuse(n, problem)
		}
	}
	// Postgres may read an untyped string constant as a number, as in
	// '1e131071' * 2, so a string that numeric_in would read with an
	// exponent is refused too.
	if s := k.GetSval(); s != nil && exponentNumber.MatchString(s.GetSval()) {
		return c.refuse(n, "a filter cannot contain a number with an exponent, even in quotes")
	}
	return nil
}

// numberProblem says what is wrong with text, a number as the parser
// wrote it, or "".
func numberProblem(text string) string {
	digits := strings.TrimLeft(text, "+-")
	radix := len(digits) > 1 && digits[0] == '0' && strings.ContainsRune("xXoObB", rune(digits[1]))
	switch {
	case !radix && strings.ContainsAny(digits, "eE"):
		return "a filter cannot contain a number with an exponent, such as 1e5; write the number out"
	case len(digits) > maxNumberChars:
		return fmt.Sprintf("a filter cannot contain a number longer than %d characters", maxNumberChars)
	}
	return ""
}

// exponentNumber matches text that numeric_in reads as a number with an
// exponent: optional space and sign, digits with an optional point and
// underscores, e and an exponent, and optional space, and nothing else.
// Space is what C's isspace accepts, as numeric_in skips it, vertical tab
// included; Go's \s leaves out the vertical tab.
var exponentNumber = regexp.MustCompile(`(?i)^[ \t\n\v\f\r]*[+-]?(?:[0-9][0-9_]*(?:\.[0-9_]*)?|\.[0-9][0-9_]*)e[+-]?[0-9][0-9_]*[ \t\n\v\f\r]*$`)

func (c *checker) columnRef(n *pgparse.Node) error {
	fields := n.GetColumnRef().GetFields()
	parts := make([]string, 0, len(fields))
	star := false
	for _, f := range fields {
		switch pgparse.Kind(f) {
		case "String":
			parts = append(parts, f.GetString_().GetSval())
		case "A_Star":
			parts = append(parts, "*")
			star = true
		default:
			return c.refuseKind(f, pgparse.Kind(f))
		}
	}
	switch {
	case star:
		return c.refuse(n, "a filter cannot use * in place of a column; name a column")
	case len(parts) == 0:
		return c.refuse(n, "a filter cannot contain an empty column reference")
	case len(parts) > 1:
		return c.refuse(n, fmt.Sprintf("column names cannot be qualified in a filter (%s)", quoted(parts[len(parts)-1])))
	case !columns[parts[0]]:
		return c.refuse(n, fmt.Sprintf("column %s does not exist; the columns are: %s",
			quoted(parts[0]), strings.Join(Columns, ", ")))
	}
	name := parts[0]
	if limit, ok := columnRefLimits[name]; ok {
		if c.refs == nil {
			c.refs = map[string]int{}
		}
		c.refs[name]++
		if c.refs[name] > limit {
			return &Error{Kind: KindTooLarge, Position: c.position(location(n)),
				Message: fmt.Sprintf("a filter may refer to %s at most %d times", name, limit)}
		}
	}
	return c.part(fields[0], "String")
}

// operatorKeywords name the operators the parser writes for SQL keywords,
// in messages.
var operatorKeywords = map[string]string{"~~": "LIKE", "~~*": "ILIKE", "!~~": "NOT LIKE", "!~~*": "NOT ILIKE"}

// operatorName names op in a message: its keyword, or `operator "op"`.
func operatorName(op string) string {
	if keyword, ok := operatorKeywords[op]; ok {
		return keyword
	}
	return "operator " + quoted(op)
}

func (c *checker) aExpr(n *pgparse.Node) error {
	a := n.GetAExpr()
	kind := a.GetKind().String()
	switch kind {
	case "AEXPR_SIMILAR":
		return c.refuse(n, regexRefusal)
	case "AEXPR_BETWEEN_SYM", "AEXPR_NOT_BETWEEN_SYM":
		return c.refuse(n, "BETWEEN SYMMETRIC is not allowed in a filter")
	}
	want, ok := aExprKindOperators[kind]
	if !ok {
		return c.refuse(n, "a filter cannot use this operator")
	}
	parts, err := c.names(a.GetName())
	if err != nil {
		return err
	}
	if len(parts) == 0 {
		return c.refuse(n, "a filter cannot use this operator")
	}
	op := parts[len(parts)-1]
	// ~ before one operand is bitwise not, refused below as a prefix
	// operator; between two it is a regular expression.
	if regexOperators[op] && a.GetLexpr() != nil {
		return c.refuse(n, regexRefusal)
	}
	switch kind {
	case "AEXPR_OP_ANY", "AEXPR_OP_ALL":
		if !quantifiedOperators[op] {
			return c.refuse(n, fmt.Sprintf("%s cannot be used with ANY or ALL in a filter", operatorName(op)))
		}
		fallthrough
	case "AEXPR_OP":
		// OPERATOR(=) parses to the same tree as =, so only the text can
		// tell them apart.
		if c.writtenOperatorSyntax(a.GetLocation()) {
			return c.refuse(n, "a filter cannot use OPERATOR(...); write the operator alone")
		}
	}
	if len(parts) != 1 {
		return c.refuse(n, fmt.Sprintf("operators cannot be schema-qualified in a filter (%s)", quoted(op)))
	}
	if want != nil && !slices.Contains(want, op) {
		return c.refuse(n, fmt.Sprintf("operator %s is not allowed in a filter", quoted(op)))
	}
	lexpr, rexpr := a.GetLexpr(), a.GetRexpr()
	switch kind {
	case "AEXPR_OP":
		if lexpr == nil {
			if !prefixOperators[op] {
				return c.refuse(n, fmt.Sprintf("prefix operator %s is not allowed in a filter", quoted(op)))
			}
			if mayBeArray(rexpr) {
				return c.refuse(n, fmt.Sprintf("%s cannot take an array in a filter", operatorName(op)))
			}
			return c.expr(rexpr)
		}
		rule, ok := binaryOperators[op]
		if !ok {
			return c.refuse(n, fmt.Sprintf("operator %s is not allowed in a filter", quoted(op)))
		}
		if err := c.checkOperands(n, op, rule, lexpr, rexpr); err != nil {
			return err
		}
	case "AEXPR_OP_ANY", "AEXPR_OP_ALL":
		if !isLabels(rexpr) && !isConstantArray(rexpr) {
			return c.refuse(rexpr, "with ANY or ALL, the array must be labels or a constant array, "+
				"such as ARRAY['a', 'b'] or '{a,b}'::text[]")
		}
		if mayBeArray(lexpr) {
			return c.refuse(lexpr, "with ANY or ALL, the left side cannot be an array in a filter")
		}
	case "AEXPR_IN":
		// Postgres evaluates the left operand once only if it can build a
		// single = ANY(ARRAY[...]) of the items: they must have no column
		// in them and a common type with the left operand, and that type
		// must have an array type, so not an array. Otherwise it copies the
		// left operand once per item. The items must be constants, so
		// their types are known; the cost model charges a copy per item
		// unless the single = ANY is proven (provenSingleAny), and IN on a
		// time or interval must be proven.
		if mayBeArray(lexpr) {
			return c.refuse(lexpr, "the left side of IN (...) cannot be an array in a filter")
		}
		items := rexpr.GetList().GetItems()
		for _, item := range items {
			if problem := inItemProblem(item); problem != "" {
				return c.refuse(item, problem)
			}
		}
		if inLeftTypesNeedingProof[valueType(lexpr)] && !provenSingleAny(lexpr, items) {
			return c.refuse(n, "IN (...) on a time or an interval needs items of the same type, "+
				"such as '09:00' or TIME '09:00', in a filter")
		}
		if err := c.expr(lexpr); err != nil {
			return err
		}
		return c.list(n, rexpr, 1, 0)
	case "AEXPR_BETWEEN", "AEXPR_NOT_BETWEEN":
		// Postgres evaluates BETWEEN's left operand twice, so a BETWEEN
		// inside it would double the cost at each level.
		if containsBetween(lexpr) {
			return c.refuse(n, "the left side of BETWEEN cannot contain another BETWEEN in a filter")
		}
		if err := c.expr(lexpr); err != nil {
			return err
		}
		return c.list(n, rexpr, 2, 2)
	case "AEXPR_LIKE", "AEXPR_ILIKE":
		// The parser writes x LIKE y ESCAPE z as x LIKE
		// pg_catalog.like_escape(y, z).
		if f := rexpr.GetFuncCall(); f != nil && len(f.GetFuncname()) == 2 &&
			f.GetFuncname()[1].GetString_().GetSval() == "like_escape" {
			return c.refuse(rexpr, "LIKE ... ESCAPE is not allowed in a filter")
		}
		if err := c.checkOperands(n, op, patternOperand, lexpr, rexpr); err != nil {
			return err
		}
	}
	if err := c.expr(lexpr); err != nil {
		return err
	}
	return c.expr(rexpr)
}

// inItemProblem says what is wrong with item as an item of IN (...), or
// "": an item must be a constant (a string, a number, a boolean or NULL),
// a constant cast to a scalar type other than interval, a date keyword, or
// a date keyword plus or minus an integer constant.
func inItemProblem(item *pgparse.Node) string {
	const constantsOnly = "the items of IN (...) must be constants, such as 1, 'a' or DATE '2026-12-01', " +
		"or CURRENT_DATE plus or minus a number, in a filter"
	switch {
	case item.GetAConst() != nil, item.GetSqlvalueFunction() != nil:
		return ""
	case item.GetTypeCast() != nil:
		tc := item.GetTypeCast()
		switch {
		case tc.GetArg().GetAConst() == nil:
			return constantsOnly
		case len(tc.GetTypeName().GetArrayBounds()) > 0:
			return "the items of IN (...) cannot be arrays in a filter"
		case valueType(item) == "interval":
			return "the items of IN (...) cannot be intervals in a filter"
		}
		return ""
	case item.GetAExpr() != nil:
		a := item.GetAExpr()
		names := a.GetName()
		if a.GetKind().String() == "AEXPR_OP" && len(names) == 1 &&
			(names[0].GetString_().GetSval() == "+" || names[0].GetString_().GetSval() == "-") &&
			a.GetLexpr().GetSqlvalueFunction() != nil && a.GetRexpr().GetAConst().GetIval() != nil {
			return ""
		}
	}
	if mayBeArray(item) {
		return "the items of IN (...) cannot be arrays in a filter"
	}
	return constantsOnly
}

// castArrayLiterals rewrites labels @> '{a}', and the same with <@ and &&,
// as labels @> '{a}'::text[]: an untyped string beside the labels in an
// array operator is an array of text, and the rebuilt SQL says so.
func castArrayLiterals(tree *pgparse.Node) error {
	var found []*pgparse.Node
	err := pgparse.Walk(tree, func(n *pgparse.Node, _ int) error {
		a := n.GetAExpr()
		if a == nil || a.GetKind().String() != "AEXPR_OP" || len(a.GetName()) != 1 {
			return nil
		}
		switch a.GetName()[0].GetString_().GetSval() {
		case "@>", "<@", "&&":
			if isLabels(a.GetLexpr()) && a.GetRexpr().GetAConst().GetSval() != nil ||
				isLabels(a.GetRexpr()) && a.GetLexpr().GetAConst().GetSval() != nil {
				found = append(found, n)
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("filter: cast array literals: %w", err)
	}
	for _, n := range found {
		a := n.GetAExpr()
		if a.GetRexpr().GetAConst().GetSval() != nil {
			if a.Rexpr, err = castToTextArray(a.GetRexpr()); err != nil {
				return err
			}
		} else if a.Lexpr, err = castToTextArray(a.GetLexpr()); err != nil {
			return err
		}
	}
	return nil
}

// castToTextArray returns literal cast to text[], at literal's location.
func castToTextArray(literal *pgparse.Node) (*pgparse.Node, error) {
	cast, err := pgparse.ParseWhere("''::text[]")
	if err != nil || cast.GetTypeCast() == nil {
		return nil, fmt.Errorf("filter: parse the text[] cast: %v", err)
	}
	loc := literal.GetAConst().GetLocation()
	tc := cast.GetTypeCast()
	tc.Arg = literal
	tc.Location = loc
	tc.TypeName.Location = loc
	return cast, nil
}

// writtenOperatorSyntax reports whether the operator at location was
// written OPERATOR(...), or its text cannot be found to tell.
func (c *checker) writtenOperatorSyntax(location int32) bool {
	if location < 0 || c.offset < 0 {
		return true
	}
	offset := int(location) - c.offset
	if offset < 0 || offset >= len(c.input) {
		return true
	}
	text := c.input[offset:]
	return len(text) >= len("operator") && strings.EqualFold(text[:len("operator")], "operator")
}

// checkOperands checks the operands of the binary operator op, at n,
// against rule.
func (c *checker) checkOperands(n *pgparse.Node, op string, rule operands, lexpr, rexpr *pgparse.Node) error {
	switch rule {
	case anyOperands:
		return nil
	case patternOperand:
		if s := rexpr.GetAConst().GetSval(); s == nil || len(s.GetSval()) > maxPatternBytes {
			return c.refuse(rexpr, fmt.Sprintf("the pattern of %s must be a string constant of at most %d bytes",
				operatorName(op), maxPatternBytes))
		}
		if mayBeArray(lexpr) {
			return c.refuse(lexpr, fmt.Sprintf("%s cannot take an array in a filter", operatorName(op)))
		}
		return nil
	case arrayOperands:
		for _, operand := range []*pgparse.Node{lexpr, rexpr} {
			if !isLabels(operand) && !isConstantArray(operand) {
				return c.refuse(operand, fmt.Sprintf("each side of %s must be labels or a constant array, "+
					"such as ARRAY['a', 'b'] or '{a,b}'::text[]", op))
			}
		}
		if !isConstantArray(lexpr) && !isConstantArray(rexpr) {
			return c.refuse(n, fmt.Sprintf("one side of %s must be a constant array, such as ARRAY['a', 'b']", op))
		}
		return nil
	case scalarOperands:
		if mayBeArray(lexpr) || mayBeArray(rexpr) {
			return c.refuse(n, fmt.Sprintf("%s cannot take an array in a filter", operatorName(op)))
		}
		return nil
	}
	return c.refuse(n, fmt.Sprintf("operator %s is not allowed in a filter", quoted(op)))
}

// isLabels reports whether n is the column labels.
func isLabels(n *pgparse.Node) bool {
	fields := n.GetColumnRef().GetFields()
	return len(fields) == 1 && fields[0].GetString_().GetSval() == labelsColumn
}

// isScalarConstant reports whether n is a constant, or a constant cast to a
// type that is not an array.
func isScalarConstant(n *pgparse.Node) bool {
	if n.GetAConst() != nil {
		return true
	}
	tc := n.GetTypeCast()
	return tc != nil && tc.GetArg().GetAConst() != nil && len(tc.GetTypeName().GetArrayBounds()) == 0
}

// isConstantArray reports whether n is an ARRAY[...] of scalar constants,
// or a string constant cast to an array.
func isConstantArray(n *pgparse.Node) bool {
	if a := n.GetAArrayExpr(); a != nil {
		for _, e := range a.GetElements() {
			if !isScalarConstant(e) {
				return false
			}
		}
		return true
	}
	tc := n.GetTypeCast()
	return tc != nil && len(tc.GetTypeName().GetArrayBounds()) > 0 && tc.GetArg().GetAConst().GetSval() != nil
}

// mayBeArray reports whether n is, or may evaluate to, an array: the
// labels, an ARRAY[...], a cast to an array, or a CASE, COALESCE, GREATEST,
// LEAST or NULLIF any of whose operands may be one of those. No allowed
// function returns an array, and every operator but a comparison refuses
// an array operand, so nothing else can be one.
func mayBeArray(n *pgparse.Node) bool {
	switch {
	case n == nil:
		return false
	case isLabels(n), n.GetAArrayExpr() != nil:
		return true
	case n.GetTypeCast() != nil:
		return len(n.GetTypeCast().GetTypeName().GetArrayBounds()) > 0
	case n.GetCoalesceExpr() != nil:
		return slices.ContainsFunc(n.GetCoalesceExpr().GetArgs(), mayBeArray)
	case n.GetMinMaxExpr() != nil:
		return slices.ContainsFunc(n.GetMinMaxExpr().GetArgs(), mayBeArray)
	case n.GetCaseExpr() != nil:
		e := n.GetCaseExpr()
		return mayBeArray(e.GetDefresult()) || slices.ContainsFunc(e.GetArgs(), func(w *pgparse.Node) bool {
			return mayBeArray(w.GetCaseWhen().GetResult())
		})
	case n.GetAExpr().GetKind().String() == "AEXPR_NULLIF":
		// NULLIF('{a}', labels) is an array: an untyped constant takes
		// the other operand's type.
		return mayBeArray(n.GetAExpr().GetLexpr()) || mayBeArray(n.GetAExpr().GetRexpr())
	}
	return false
}

// mayBeText reports whether n's value may be text a user wrote, which
// could hold an exponent: a column of textColumns or an element of
// labels; a function of textFunctions; a cast to text; ||; a string
// constant that is not a plain number; or a CASE, COALESCE, GREATEST,
// LEAST or NULLIF that may yield one of those. Any other function,
// operator, cast or test returns a number, date, time, interval or
// boolean, whatever its arguments.
func mayBeText(n *pgparse.Node) bool {
	switch {
	case n == nil:
		return false
	case n.GetColumnRef() != nil:
		fields := n.GetColumnRef().GetFields()
		return len(fields) != 1 || textColumns[fields[0].GetString_().GetSval()]
	case n.GetAConst() != nil:
		s := n.GetAConst().GetSval()
		return s != nil && (len(s.GetSval()) > maxNumberChars || !plainNumber.MatchString(s.GetSval()))
	case n.GetFuncCall() != nil:
		names := n.GetFuncCall().GetFuncname()
		return len(names) == 0 || textFunctions[names[len(names)-1].GetString_().GetSval()]
	case n.GetTypeCast() != nil:
		names := n.GetTypeCast().GetTypeName().GetNames()
		return len(names) == 0 || names[len(names)-1].GetString_().GetSval() == "text"
	case n.GetAExpr() != nil:
		a := n.GetAExpr()
		names := a.GetName()
		if a.GetKind().String() == "AEXPR_NULLIF" {
			return mayBeText(a.GetLexpr()) || mayBeText(a.GetRexpr())
		}
		return len(names) == 1 && names[0].GetString_().GetSval() == "||"
	case n.GetAIndirection() != nil:
		return mayBeText(n.GetAIndirection().GetArg())
	case n.GetCoalesceExpr() != nil:
		return slices.ContainsFunc(n.GetCoalesceExpr().GetArgs(), mayBeText)
	case n.GetMinMaxExpr() != nil:
		return slices.ContainsFunc(n.GetMinMaxExpr().GetArgs(), mayBeText)
	case n.GetCaseExpr() != nil:
		e := n.GetCaseExpr()
		return mayBeText(e.GetDefresult()) || slices.ContainsFunc(e.GetArgs(), func(w *pgparse.Node) bool {
			return mayBeText(w.GetCaseWhen().GetResult())
		})
	}
	return false
}

// plainNumber matches a number with no exponent, as text.
var plainNumber = regexp.MustCompile(`^[ \t\n\v\f\r]*[+-]?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)[ \t\n\v\f\r]*$`)

// containsBetween reports whether a [NOT] BETWEEN is in n's subtree.
func containsBetween(n *pgparse.Node) bool {
	return containsNode(n, func(m *pgparse.Node) bool {
		switch m.GetAExpr().GetKind().String() {
		case "AEXPR_BETWEEN", "AEXPR_NOT_BETWEEN", "AEXPR_BETWEEN_SYM", "AEXPR_NOT_BETWEEN_SYM":
			return true
		}
		return false
	})
}

// containsNode reports whether a node of n's subtree, n included,
// satisfies match. It reports true if the walk fails, so a caller refuses.
func containsNode(n *pgparse.Node, match func(*pgparse.Node) bool) bool {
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

// list checks n, the right side of IN or BETWEEN, which must be a List of
// at least least expressions and, unless most is 0, at most most.
func (c *checker) list(owner, n *pgparse.Node, least, most int) error {
	if err := c.part(n, "List"); err != nil {
		return err
	}
	items := n.GetList().GetItems()
	if most > 0 && len(items) > most {
		return c.refuse(owner, "a filter cannot contain this expression: it has too many parts")
	}
	return c.exprs(owner, items, least)
}

func (c *checker) boolExpr(n *pgparse.Node) error {
	b := n.GetBoolExpr()
	op := b.GetBoolop().String()
	switch {
	case !boolOps[op]:
		return c.refuse(n, "a filter cannot contain this boolean expression")
	case op == "NOT_EXPR" && len(b.GetArgs()) != 1:
		return c.refuse(n, "a filter cannot contain this expression: NOT takes one operand")
	case op == "NOT_EXPR":
		return c.expr(b.GetArgs()[0])
	}
	return c.exprs(n, b.GetArgs(), 2)
}

func (c *checker) nullTest(n *pgparse.Node) error {
	t := n.GetNullTest()
	if !nullTests[t.GetNulltesttype().String()] {
		return c.refuse(n, "a filter cannot contain this test")
	}
	return c.expr(t.GetArg())
}

func (c *checker) booleanTest(n *pgparse.Node) error {
	t := n.GetBooleanTest()
	switch test := t.GetBooltesttype().String(); {
	case booleanTests[test]:
		return c.expr(t.GetArg())
	case test == "IS_UNKNOWN" || test == "IS_NOT_UNKNOWN":
		return c.refuse(n, "IS UNKNOWN is not allowed in a filter; use IS NULL")
	}
	return c.refuse(n, "a filter cannot contain this test")
}

func (c *checker) caseExpr(n *pgparse.Node) error {
	e := n.GetCaseExpr()
	if arg := e.GetArg(); arg != nil {
		if err := c.expr(arg); err != nil {
			return err
		}
	}
	if len(e.GetArgs()) == 0 {
		return c.refuse(n, "a filter cannot contain CASE without WHEN")
	}
	for _, w := range e.GetArgs() {
		if err := c.part(w, "CaseWhen"); err != nil {
			return err
		}
		if err := c.expr(w.GetCaseWhen().GetExpr()); err != nil {
			return err
		}
		if err := c.expr(w.GetCaseWhen().GetResult()); err != nil {
			return err
		}
	}
	if d := e.GetDefresult(); d != nil {
		return c.expr(d)
	}
	return nil
}

func (c *checker) minMaxExpr(n *pgparse.Node) error {
	e := n.GetMinMaxExpr()
	if !minMaxOps[e.GetOp().String()] {
		return c.refuse(n, "a filter cannot contain this expression")
	}
	return c.exprs(n, e.GetArgs(), 1)
}

// arrayExpr checks ARRAY[...], whose elements must be constants, so that
// no array is built from a column.
func (c *checker) arrayExpr(n *pgparse.Node) error {
	elements := n.GetAArrayExpr().GetElements()
	for _, e := range elements {
		if !isScalarConstant(e) {
			return c.refuse(e, "the elements of ARRAY[...] must be constants in a filter")
		}
	}
	return c.exprs(n, elements, 0)
}

// indirection checks a subscript, which is allowed only on labels, by
// integer constants.
func (c *checker) indirection(n *pgparse.Node) error {
	ind := n.GetAIndirection()
	if len(ind.GetIndirection()) == 0 {
		return c.refuse(n, "a filter cannot contain an empty subscript")
	}
	for _, step := range ind.GetIndirection() {
		switch kind := pgparse.Kind(step); kind {
		case "A_Indices":
			if err := c.part(step, kind); err != nil {
				return err
			}
			if index := step.GetAIndices().GetUidx(); index.GetAConst().GetIval() == nil {
				return c.refuse(index, "a subscript must be an integer constant in a filter, as in labels[1]")
			}
		case "String":
			return c.refuse(n, "a filter cannot select a field of a value, as in (x).field")
		case "A_Star":
			return c.refuse(n, "a filter cannot use (...).*")
		default:
			return c.refuseKind(step, kind)
		}
	}
	if !isLabels(ind.GetArg()) {
		return c.refuse(n, "a filter can take a subscript only of labels, as in labels[1]")
	}
	if err := c.expr(ind.GetArg()); err != nil {
		return err
	}
	for _, step := range ind.GetIndirection() {
		if err := c.expr(step.GetAIndices().GetUidx()); err != nil {
			return err
		}
	}
	return nil
}

func (c *checker) typeCast(n *pgparse.Node) error {
	tc := n.GetTypeCast()
	tn := tc.GetTypeName()
	if tn == nil {
		return c.refuse(n, "a filter cannot contain a cast without a type")
	}
	parts, err := c.names(tn.GetNames())
	if err != nil {
		return err
	}
	if len(parts) == 0 {
		return c.refuse(n, "a filter cannot contain a cast without a type")
	}
	bounds := tn.GetArrayBounds()
	var ok bool
	switch {
	case len(parts) == 1:
		ok = castTypes[parts[0]]
	case len(parts) == 2 && parts[0] == "pg_catalog" && keywordCastTypes[parts[1]]:
		ok = true
	default:
		if _, keyword := keywordTypeNames[parts[len(parts)-1]]; !keyword || len(parts) != 2 || parts[0] != "pg_catalog" {
			return c.refuseAt(tn.GetLocation(), fmt.Sprintf("cannot cast to a schema-qualified type in a filter (%s)",
				quoted(parts[len(parts)-1])))
		}
	}
	name := typeDisplayName(parts, bounds)
	if ok && len(bounds) > 0 {
		// One dimension, written [] with no size, of a listed type.
		ok = len(bounds) == 1 && arrayCastTypes[parts[len(parts)-1]] &&
			pgparse.Kind(bounds[0]) == "Integer" && bounds[0].GetInteger().GetIval() == -1
	}
	if !ok {
		return c.refuseAt(tn.GetLocation(), fmt.Sprintf("cannot cast to %s", quoted(name)))
	}
	if len(tn.GetTypmods()) > 0 || tn.GetTypemod() != -1 {
		return c.refuseAt(tn.GetLocation(), fmt.Sprintf("cannot cast to %s with a type modifier", quoted(name)))
	}
	if len(bounds) > 0 && tc.GetArg().GetAConst().GetSval() == nil {
		return c.refuse(n, "a filter can cast only a string constant to text[], as in '{a,b}'::text[]")
	}
	if len(bounds) == 0 && mayBeArray(tc.GetArg()) {
		return c.refuse(n, fmt.Sprintf("a filter cannot cast an array to %s", quoted(name)))
	}
	if parts[len(parts)-1] == numericType && mayBeText(tc.GetArg()) {
		return c.refuse(n, "a filter can cast to numeric only a number, not text, "+
			"because text can hold an exponent")
	}
	if err := c.checkFields(n, tn.ProtoReflect(), "TypeName", typeNameFields); err != nil {
		return err
	}
	for _, b := range bounds {
		if err := c.part(b, "Integer"); err != nil {
			return err
		}
	}
	return c.expr(tc.GetArg())
}

// typeDisplayName names a cast's type for a message, as the user most
// likely wrote it: its last part, or its keyword spelling.
func typeDisplayName(parts []string, bounds []*pgparse.Node) string {
	name := parts[len(parts)-1]
	if len(parts) == 2 && parts[0] == "pg_catalog" {
		if keyword, ok := keywordTypeNames[parts[1]]; ok {
			name = keyword
		}
	}
	for _, b := range bounds {
		if size := b.GetInteger().GetIval(); size >= 0 {
			name += fmt.Sprintf("[%d]", size)
		} else {
			name += "[]"
		}
	}
	return name
}

// keywordTypeNames are the types the parser writes as pg_catalog.<name>
// when the user spells them with SQL keywords, with a usual spelling.
var keywordTypeNames = map[string]string{
	"bit": "bit", "bool": "boolean", "bpchar": "char", "float4": "real",
	"float8": "double precision", "int2": "smallint", "int4": "integer",
	"int8": "bigint", "interval": "interval", "json": "json",
	"numeric": "numeric", "record": "record", "time": "time",
	"timestamp": "timestamp", "timestamptz": "timestamp with time zone",
	"timetz": "time with time zone", "varbit": "bit varying",
	"varchar": "varchar",
}

func (c *checker) funcCall(n *pgparse.Node) error {
	f := n.GetFuncCall()
	parts, err := c.names(f.GetFuncname())
	if err != nil {
		return err
	}
	var name, display string
	switch format := f.GetFuncformat().String(); {
	case len(parts) == 1 && format == explicitCall:
		// name(args), as the user wrote it.
		name, display = parts[0], parts[0]
	case len(parts) == 2 && parts[0] == "pg_catalog" && format == sqlSyntaxCall:
		// SQL syntax, such as EXTRACT(year FROM d), which the parser
		// itself writes as a call to pg_catalog.extract.
		keyword, ok := sqlSyntaxFunctions[parts[1]]
		if !ok {
			if syntax, ok := sqlSyntaxNames[parts[1]]; ok {
				return c.refuse(n, syntax+" is not allowed in a filter")
			}
			return c.refuse(n, fmt.Sprintf("function %s is not allowed in a filter", quoted(parts[1])))
		}
		name, display = parts[1], keyword
	case len(parts) > 1:
		return c.refuse(n, fmt.Sprintf("function names cannot be schema-qualified in a filter (%s)",
			quoted(parts[len(parts)-1])))
	default:
		return c.refuse(n, "a filter cannot contain this function call")
	}
	fn, ok := functions[name]
	switch {
	case !ok && regexFunctions[name]:
		return c.refuse(n, regexRefusal)
	case !ok:
		return c.refuse(n, fmt.Sprintf("function %s is not allowed in a filter", quoted(name)))
	}
	// An argument of a kind that is never allowed, such as a named
	// argument, gets its own message rather than one about the form.
	for _, a := range f.GetArgs() {
		if kind := pgparse.Kind(a); !exprKinds[kind] {
			return c.refuseKind(a, kind)
		}
	}
	if err := c.checkArgs(n, display, fn, f.GetArgs()); err != nil {
		return err
	}
	return c.exprs(n, f.GetArgs(), 0)
}

// checkArgs refuses a call of fn, written as name, at n, whose arguments
// fit none of fn's forms.
func (c *checker) checkArgs(n *pgparse.Node, name string, fn function, args []*pgparse.Node) error {
	var fitting [][]arg
	for _, form := range fn.forms {
		if len(form) == len(args) {
			fitting = append(fitting, form)
		}
	}
	if len(fitting) == 0 {
		return c.refuse(n, fmt.Sprintf("%s takes %s in a filter%s", name, arities(fn.forms), fn.hint))
	}
	for _, form := range fitting {
		if fits(form, args) {
			return nil
		}
	}
	for _, r := range fn.refused {
		if len(r.form) == len(args) && fits(r.form, args) {
			return c.refuse(n, r.message)
		}
	}
	// Name the first argument that no form of this length accepts.
	for i, a := range args {
		var wants []arg
		accepted := false
		for _, form := range fitting {
			if argFits(form[i], a) {
				accepted = true
				break
			}
			if !slices.ContainsFunc(wants, func(w arg) bool { return describe(w) == describe(form[i]) }) {
				wants = append(wants, form[i])
			}
		}
		if accepted {
			continue
		}
		if len(wants) == 1 && wants[0].role != "" {
			return c.refuse(a, fmt.Sprintf("in %s, the %s must be %s%s", name, wants[0].role, describe(wants[0]), fn.hint))
		}
		descriptions := make([]string, len(wants))
		for j, w := range wants {
			descriptions[j] = describe(w)
		}
		return c.refuse(a, fmt.Sprintf("in %s, argument %d must be %s%s", name, i+1,
			strings.Join(descriptions, " or "), fn.hint))
	}
	return c.refuse(n, fmt.Sprintf("the arguments of %s do not fit any form it takes in a filter%s", name, fn.hint))
}

// fits reports whether args fit form.
func fits(form []arg, args []*pgparse.Node) bool {
	for i, a := range args {
		if !argFits(form[i], a) {
			return false
		}
	}
	return true
}

// argFits reports whether n is what a allows.
func argFits(a arg, n *pgparse.Node) bool {
	k := n.GetAConst()
	switch a.kind {
	case anyArg:
		return !mayBeArray(n)
	case stringArg:
		s := k.GetSval()
		return s != nil && (a.maxBytes == 0 || len(s.GetSval()) <= a.maxBytes)
	case intArg:
		i, ok := integerConstant(n)
		return ok && i >= a.min && i <= a.max
	case numberArg:
		if i := k.GetIval(); i != nil {
			return math.Abs(float64(i.GetIval())) <= a.maxAbs
		}
		if f := k.GetFval(); f != nil {
			v, err := strconv.ParseFloat(f.GetFval(), 64)
			return err == nil && math.Abs(v) <= a.maxAbs
		}
		return false
	case fieldArg:
		s := k.GetSval()
		return s != nil && a.names[strings.ToLower(s.GetSval())]
	case labelsArg:
		return isLabels(n)
	}
	return false
}

// integerConstant returns the value of n if it is an integer constant,
// or one cast to an integer type, as the parser writes the count of
// SUBSTRING(s FOR n).
func integerConstant(n *pgparse.Node) (int64, bool) {
	if tc := n.GetTypeCast(); tc != nil {
		names := tc.GetTypeName().GetNames()
		if len(tc.GetTypeName().GetArrayBounds()) > 0 || len(names) == 0 || len(names) > 2 ||
			(len(names) == 2 && names[0].GetString_().GetSval() != "pg_catalog") ||
			!integerCastTypes[names[len(names)-1].GetString_().GetSval()] {
			return 0, false
		}
		n = tc.GetArg()
	}
	i := n.GetAConst().GetIval()
	if i == nil {
		return 0, false
	}
	return int64(i.GetIval()), true
}

// describe says what a allows, for a message.
func describe(a arg) string {
	switch a.kind {
	case anyArg:
		return "a value that is not an array"
	case stringArg:
		if a.maxBytes > 0 {
			return fmt.Sprintf("a string constant of at most %d bytes", a.maxBytes)
		}
		return "a string constant"
	case intArg:
		if a.min == a.max {
			return fmt.Sprintf("the number %d", a.min)
		}
		return fmt.Sprintf("an integer constant from %d to %d", a.min, a.max)
	case numberArg:
		bound := strconv.FormatFloat(a.maxAbs, 'f', -1, 64)
		return fmt.Sprintf("a number constant from -%s to %s", bound, bound)
	case fieldArg:
		names := make([]string, 0, len(a.names))
		for name := range a.names {
			names = append(names, name)
		}
		slices.Sort(names)
		return "one of " + strings.Join(names, ", ")
	case labelsArg:
		return "the column labels"
	}
	return "an expression"
}

// arities says how many arguments forms take, for a message.
func arities(forms [][]arg) string {
	var counts []int
	for _, form := range forms {
		if !slices.Contains(counts, len(form)) {
			counts = append(counts, len(form))
		}
	}
	slices.Sort(counts)
	plural := func(n int) string {
		if n == 1 {
			return "1 argument"
		}
		return fmt.Sprintf("%d arguments", n)
	}
	switch {
	case len(counts) == 1 && counts[0] == 0:
		return "no arguments"
	case len(counts) == 1:
		return plural(counts[0])
	case len(counts) == 2:
		return fmt.Sprintf("%d or %s", counts[0], plural(counts[1]))
	}
	return fmt.Sprintf("%d to %s", counts[0], plural(counts[len(counts)-1]))
}

// sqlSyntaxNames name the SQL-syntax forms that the parser writes as
// calls to pg_catalog functions not on the allowlist, for messages.
var sqlSyntaxNames = map[string]string{
	"timezone":         "AT TIME ZONE",
	"overlay":          "OVERLAY",
	"normalize":        "NORMALIZE",
	"is_normalized":    "IS NORMALIZED",
	"pg_collation_for": "COLLATION FOR",
	"system_user":      "SYSTEM_USER",
	"xmlexists":        "XMLEXISTS",
	"overlaps":         "OVERLAPS",
}

func (c *checker) sqlValueFunction(n *pgparse.Node) error {
	v := n.GetSqlvalueFunction()
	op := v.GetOp().String()
	keyword := strings.TrimSuffix(strings.TrimPrefix(op, "SVFOP_"), "_N")
	takesPrecision, ok := dateKeywords[op]
	switch {
	case !ok:
		return c.refuse(n, keyword+" is not allowed in a filter")
	case takesPrecision && (v.GetTypmod() < 0 || v.GetTypmod() > maxKeywordPrecision):
		return c.refuse(n, fmt.Sprintf("the precision of %s must be from 0 to %d", keyword, maxKeywordPrecision))
	case !takesPrecision && v.GetTypmod() != -1:
		return c.refuse(n, keyword+" takes no precision here")
	}
	return nil
}

// kindRefusals are the messages for kinds of node a user can write and the
// allowlist refuses. Every other kind gets a generic message.
var kindRefusals = map[string]string{
	"SubLink":       "a filter cannot contain a subquery",
	"ParamRef":      "a filter cannot contain a parameter such as $1",
	"RowExpr":       "a filter cannot contain a row constructor such as ROW(1, 2)",
	"CollateClause": "a filter cannot use COLLATE; it orders text by its bytes, which is code point order",
	"NamedArgExpr":  "a filter cannot use named arguments such as days => 3; pass arguments by position",
	"GroupingFunc":  "a filter cannot use GROUPING",
	"SetToDefault":  "a filter cannot use DEFAULT",
	"XmlExpr":       "a filter cannot contain XML expressions",
	"XmlSerialize":  "a filter cannot contain XML expressions",
}

// refuseKind refuses n, a node of a kind not allowed where it is.
func (c *checker) refuseKind(n *pgparse.Node, kind string) error {
	if message, ok := kindRefusals[kind]; ok {
		return c.refuse(n, message)
	}
	switch {
	case strings.HasPrefix(kind, "Json"):
		return c.refuse(n, "a filter cannot contain JSON expressions")
	case kind == "":
		return c.refuse(n, "a filter cannot contain this expression: it is missing a part")
	}
	return c.refuse(n, fmt.Sprintf("a filter cannot contain this kind of expression (%s)", kind))
}

// quoted returns name, cut to maxNameBytes on a character boundary,
// quoted and escaped for a message.
func quoted(name string) string {
	if len(name) > maxNameBytes {
		cut := maxNameBytes
		for cut > 0 && !utf8.RuneStart(name[cut]) {
			cut--
		}
		name = name[:cut]
	}
	return strconv.Quote(name)
}

// refuse returns a not_allowed error at n's position in the input.
func (c *checker) refuse(n *pgparse.Node, message string) error {
	return c.refuseAt(location(n), message)
}

// refuseAt returns a not_allowed error at location, a byte offset in the
// text pgparse parsed.
func (c *checker) refuseAt(location int32, message string) error {
	return &Error{Kind: KindNotAllowed, Message: message, Position: c.position(location)}
}

// position converts location, a byte offset in the text pgparse parsed or
// -1, to a 1-based character position in the input, or 0.
func (c *checker) position(location int32) int {
	if location < 0 || c.offset < 0 {
		return 0
	}
	offset := int(location) - c.offset
	if offset < 0 || offset > len(c.input) {
		return 0
	}
	return utf8.RuneCountInString(c.input[:offset]) + 1
}

// location returns the location of n or, if n has none, of the first node
// beneath it that has one; or -1. A position is only a help to the user,
// so a failed walk gives none rather than an error.
func location(n *pgparse.Node) int32 {
	found := int32(-1)
	err := pgparse.Walk(n, func(m *pgparse.Node, _ int) error {
		if l := ownLocation(m); l >= 0 {
			found = l
			return errStop
		}
		return nil
	})
	if err != nil && !errors.Is(err, errStop) {
		return -1
	}
	return found
}

// ownLocation returns the location field of n's message, or -1 if it has
// none.
func ownLocation(n *pgparse.Node) int32 {
	m := inner(n)
	if m == nil {
		return -1
	}
	fd := m.Descriptor().Fields().ByName("location")
	if fd == nil || fd.Kind() != protoreflect.Int32Kind || !m.Has(fd) {
		return -1
	}
	return int32(m.Get(fd).Int())
}

// inner returns the message n holds, such as its A_Expr, or nil.
func inner(n *pgparse.Node) protoreflect.Message {
	if n == nil {
		return nil
	}
	m := n.ProtoReflect()
	fd := m.WhichOneof(m.Descriptor().Oneofs().ByName("node"))
	if fd == nil {
		return nil
	}
	return m.Get(fd).Message()
}
