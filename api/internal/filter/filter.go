// Package filter validates a filter, one SQL boolean expression over the
// columns of api.tasks written by a user, and rebuilds from its parse tree
// the SQL that runs, never from the user's text.
//
// The database runs a filter as a weak role, but that role can still call
// functions such as set_config, which could make it another user,
// pg_advisory_lock or pg_sleep. This package is what stops a filter from
// calling them. It is an allowlist (allowlist.go): it walks the parse tree
// and refuses every kind of node, every field of a node, and every name
// that the list does not name. A kind of node it does not recognise is
// refused, never skipped.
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
	"slices"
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
// input but a name.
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
// "WHERE (" and ")", and Parse accepts it and rebuilds it unchanged.
func (e Expr) SQL() string { return e.sql }

// Parse validates input against the allowlist (section 9.2 of the server
// design) and rebuilds it as SQL. It returns a *Error for input that is
// not one expression, uses something not on the list, or is over a limit:
// MaxInputBytes of pgparse, MaxDepth, MaxNodes, or a rebuilt SQL longer
// than pgparse.MaxInputBytes. Any other error is a failure of the parser,
// not of the input.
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
	total, depth, err := measure(tree)
	switch {
	case err != nil:
		return Expr{}, err
	case depth > MaxDepth:
		return Expr{}, tooLarge("the filter is nested more than %d levels deep", MaxDepth)
	case total > MaxNodes:
		return Expr{}, tooLarge("the filter has more than %d parts", MaxNodes)
	}
	c := &checker{input: input, offset: prefixBytes()}
	if err := c.expr(tree); err != nil {
		return Expr{}, err
	}
	if err := c.consumedAll(total); err != nil {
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
	// The rebuilt SQL is held to the input's limit, so that Parse accepts
	// it in turn.
	if len(sql) > pgparse.MaxInputBytes {
		return Expr{}, tooLarge("the filter is longer than %d bytes once rebuilt as SQL", pgparse.MaxInputBytes)
	}
	return Expr{sql: sql}, nil
}

func tooLarge(format string, args ...any) *Error {
	return &Error{Kind: KindTooLarge, Message: fmt.Sprintf(format, args...)}
}

// errOverLimit stops measure's walk once the tree is over a limit.
var errOverLimit = errors.New("filter: over a limit")

// measure returns the number of nodes in the tree and its depth, as
// pgparse.Walk counts them. It stops counting once either is over its
// limit.
func measure(tree *pgparse.Node) (nodes, depth int, err error) {
	err = pgparse.Walk(tree, func(_ *pgparse.Node, d int) error {
		nodes++
		depth = max(depth, d)
		if nodes > MaxNodes || depth > MaxDepth {
			return errOverLimit
		}
		return nil
	})
	if err != nil && !errors.Is(err, errOverLimit) {
		return 0, 0, fmt.Errorf("filter: measure: %w", err)
	}
	return nodes, depth, nil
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
	input string
	// offset is prefixBytes, or -1 if it is unknown.
	offset int
	// nodes is the number of nodes consumed so far.
	nodes int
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
		return c.exprs(n, n.GetAArrayExpr().GetElements(), 0)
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
	return nil
}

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
	name := strings.Join(parts, ".")
	switch {
	case star:
		return c.refuse(n, fmt.Sprintf("a filter cannot use %q; name a column", name))
	case len(parts) == 0:
		return c.refuse(n, "a filter cannot contain an empty column reference")
	case len(parts) > 1:
		return c.refuse(n, fmt.Sprintf("a column name cannot be qualified (%q); write the column name alone", name))
	case !columns[name]:
		return c.refuse(n, fmt.Sprintf("column %q does not exist; the columns are: %s", name, strings.Join(Columns, ", ")))
	}
	return c.part(fields[0], "String")
}

func (c *checker) aExpr(n *pgparse.Node) error {
	a := n.GetAExpr()
	kind := a.GetKind().String()
	switch kind {
	case "AEXPR_SIMILAR":
		return c.refuse(n, "SIMILAR TO is not allowed in a filter")
	case "AEXPR_BETWEEN_SYM", "AEXPR_NOT_BETWEEN_SYM":
		return c.refuse(n, "BETWEEN SYMMETRIC is not allowed in a filter")
	}
	if !aExprKinds[kind] {
		return c.refuse(n, "a filter cannot use this operator")
	}
	parts, err := c.names(a.GetName())
	if err != nil {
		return err
	}
	op := strings.Join(parts, ".")
	if len(parts) != 1 {
		return c.refuse(n, fmt.Sprintf("operator %q cannot be schema-qualified in a filter", op))
	}
	lexpr, rexpr := a.GetLexpr(), a.GetRexpr()
	// The operator names the parser gives the SQL-syntax kinds.
	var want []string
	switch kind {
	case "AEXPR_OP":
		if lexpr == nil {
			if !prefixOperators[op] {
				return c.refuse(n, fmt.Sprintf("prefix operator %q is not allowed in a filter", op))
			}
			return c.expr(rexpr)
		}
		if !binaryOperators[op] {
			return c.refuse(n, fmt.Sprintf("operator %q is not allowed in a filter", op))
		}
	case "AEXPR_OP_ANY", "AEXPR_OP_ALL":
		if !quantifiedOperators[op] {
			return c.refuse(n, fmt.Sprintf("operator %q cannot be used with ANY or ALL in a filter", op))
		}
	case "AEXPR_DISTINCT", "AEXPR_NOT_DISTINCT", "AEXPR_NULLIF":
		want = []string{"="}
	case "AEXPR_IN":
		want = []string{"=", "<>"}
	case "AEXPR_LIKE":
		want = []string{"~~", "!~~"}
	case "AEXPR_ILIKE":
		want = []string{"~~*", "!~~*"}
	case "AEXPR_BETWEEN":
		want = []string{"BETWEEN"}
	case "AEXPR_NOT_BETWEEN":
		want = []string{"NOT BETWEEN"}
	default:
		return c.refuse(n, "a filter cannot use this operator")
	}
	if want != nil && !slices.Contains(want, op) {
		return c.refuse(n, fmt.Sprintf("operator %q is not allowed in a filter", op))
	}
	if err := c.expr(lexpr); err != nil {
		return err
	}
	switch kind {
	case "AEXPR_IN":
		return c.list(n, rexpr, 1, 0)
	case "AEXPR_BETWEEN", "AEXPR_NOT_BETWEEN":
		return c.list(n, rexpr, 2, 2)
	case "AEXPR_LIKE", "AEXPR_ILIKE":
		// The parser writes x LIKE y ESCAPE z as x LIKE
		// pg_catalog.like_escape(y, z).
		if f := rexpr.GetFuncCall(); f != nil && len(f.GetFuncname()) == 2 &&
			f.GetFuncname()[1].GetString_().GetSval() == "like_escape" {
			return c.refuse(rexpr, "LIKE ... ESCAPE is not allowed in a filter")
		}
	}
	return c.expr(rexpr)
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
	switch b.GetBoolop().String() {
	case "AND_EXPR", "OR_EXPR":
		return c.exprs(n, b.GetArgs(), 2)
	case "NOT_EXPR":
		if len(b.GetArgs()) != 1 {
			return c.refuse(n, "a filter cannot contain this expression: NOT takes one operand")
		}
		return c.expr(b.GetArgs()[0])
	}
	return c.refuse(n, "a filter cannot contain this boolean expression")
}

func (c *checker) nullTest(n *pgparse.Node) error {
	t := n.GetNullTest()
	switch t.GetNulltesttype().String() {
	case "IS_NULL", "IS_NOT_NULL":
		return c.expr(t.GetArg())
	}
	return c.refuse(n, "a filter cannot contain this test")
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
	switch e.GetOp().String() {
	case "IS_GREATEST", "IS_LEAST":
		return c.exprs(n, e.GetArgs(), 1)
	}
	return c.refuse(n, "a filter cannot contain this expression")
}

func (c *checker) indirection(n *pgparse.Node) error {
	ind := n.GetAIndirection()
	if err := c.expr(ind.GetArg()); err != nil {
		return err
	}
	if len(ind.GetIndirection()) == 0 {
		return c.refuse(n, "a filter cannot contain an empty subscript")
	}
	for _, step := range ind.GetIndirection() {
		switch kind := pgparse.Kind(step); kind {
		case "A_Indices":
			if err := c.part(step, kind); err != nil {
				return err
			}
			if err := c.expr(step.GetAIndices().GetUidx()); err != nil {
				return err
			}
		case "String":
			return c.refuse(n, "a filter cannot select a field of a value, as in (x).field")
		case "A_Star":
			return c.refuse(n, "a filter cannot use (...).*")
		default:
			return c.refuseKind(step, kind)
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
	name := typeDisplayName(parts, bounds)
	var ok bool
	switch {
	case len(parts) == 1:
		ok = castTypes[parts[0]]
	case len(parts) == 2 && parts[0] == "pg_catalog":
		ok = keywordCastTypes[parts[1]]
	}
	if ok && len(bounds) > 0 {
		// One dimension, written [] with no size, of a listed type.
		ok = len(bounds) == 1 && arrayCastTypes[parts[len(parts)-1]] &&
			pgparse.Kind(bounds[0]) == "Integer" && bounds[0].GetInteger().GetIval() == -1
	}
	if !ok {
		return c.refuseAt(tn.GetLocation(), fmt.Sprintf("cannot cast to %q", name))
	}
	if len(tn.GetTypmods()) > 0 || tn.GetTypemod() != -1 {
		return c.refuseAt(tn.GetLocation(), fmt.Sprintf("cannot cast to %q with a type modifier", name))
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
// likely wrote it.
func typeDisplayName(parts []string, bounds []*pgparse.Node) string {
	name := strings.Join(parts, ".")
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
	switch format := f.GetFuncformat().String(); {
	case len(parts) == 1 && format == "COERCE_EXPLICIT_CALL":
		// name(args), as the user wrote it.
		if !functions[parts[0]] {
			return c.refuse(n, fmt.Sprintf("function %q is not allowed in a filter", parts[0]))
		}
	case len(parts) == 2 && parts[0] == "pg_catalog" && format == "COERCE_SQL_SYNTAX":
		// SQL syntax, such as EXTRACT(year FROM d), which the parser
		// itself writes as a call to pg_catalog.extract.
		if _, ok := sqlSyntaxFunctions[parts[1]]; !ok || !functions[parts[1]] {
			if syntax, ok := sqlSyntaxNames[parts[1]]; ok {
				return c.refuse(n, syntax+" is not allowed in a filter")
			}
			return c.refuse(n, fmt.Sprintf("function %q is not allowed in a filter", parts[1]))
		}
	case len(parts) > 1:
		return c.refuse(n, fmt.Sprintf("function names cannot be schema-qualified in a filter (%q)",
			strings.Join(parts, ".")))
	default:
		return c.refuse(n, "a filter cannot contain this function call")
	}
	return c.exprs(n, f.GetArgs(), 0)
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
	op := n.GetSqlvalueFunction().GetOp().String()
	if !dateKeywords[op] {
		keyword := strings.TrimSuffix(strings.TrimPrefix(op, "SVFOP_"), "_N")
		return c.refuse(n, keyword+" is not allowed in a filter")
	}
	return nil
}

// kindRefusals are the messages for kinds of node a user can write and the
// allowlist refuses. Every other kind gets a generic message.
var kindRefusals = map[string]string{
	"SubLink":       "a filter cannot contain a subquery",
	"ParamRef":      "a filter cannot contain a parameter such as $1",
	"RowExpr":       "a filter cannot contain a row constructor such as ROW(1, 2)",
	"CollateClause": "a filter cannot use COLLATE",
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

// location returns the location field of n's message, or -1 if it has
// none.
func location(n *pgparse.Node) int32 {
	m := inner(n)
	if m == nil {
		return -1
	}
	fd := m.Descriptor().Fields().ByName("location")
	if fd == nil || fd.Kind() != protoreflect.Int32Kind {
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
