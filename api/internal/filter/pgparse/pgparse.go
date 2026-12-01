// Package pgparse parses a filter, one SQL boolean expression, with
// Postgres's own parser, and rebuilds SQL text from a parse tree.
//
// The parser is libpg_query, through github.com/pganalyze/pg_query_go/v6,
// which compiles it with cgo: a program that imports this package needs a
// C compiler to build, and links libc. Only this package imports the
// library; everything else uses Node, Walk and Kind.
//
// The C parser and deparser recurse as deep as the expression nests, with
// no check on their stack that works here, and a stack overflow in C kills
// the process; recover cannot catch it. So this package bounds what reaches them: ParseWhere refuses
// input longer than MaxInputBytes, Deparse refuses a tree deeper than
// MaxDepth, and the package raises the default stack of the threads the Go
// runtime creates (see CheckStack). Those bounds were measured on musl,
// whose default thread stack is the smallest; do not raise them without
// re-running TestWorstCaseShapes there.
package pgparse

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"unicode/utf8"

	nodes "github.com/pganalyze/pg_query_go/v6"
	pgqueryparser "github.com/pganalyze/pg_query_go/v6/parser"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// Node is a node of Postgres's raw parse tree. Its Node field holds one of
// the tree's node types, such as *pg_query.Node_AExpr; each has a getter,
// such as GetAExpr, that returns nil for every other type.
type Node = nodes.Node

const (
	// MaxInputBytes is the longest expression ParseWhere accepts.
	MaxInputBytes = 2000
	// MaxDepth is the deepest tree, counted in Nodes as Walk counts them,
	// that Deparse accepts.
	MaxDepth = 200
)

var (
	// ErrTooDeep is returned, wrapped, by Deparse for a tree deeper than
	// MaxDepth.
	ErrTooDeep = errors.New("pgparse: the expression is nested too deeply")
	// ErrCannotRebuild is returned, wrapped, by Deparse when the SQL it
	// rebuilds would not parse back to the same tree.
	ErrCannotRebuild = errors.New("pgparse: the expression cannot be rebuilt as SQL")
)

// Kind returns the name of n's node type, the message its Node field
// holds, such as "A_Expr", "FuncCall" or "ColumnRef". It returns "" for a
// nil or empty node.
func Kind(n *Node) string {
	if n.GetNode() == nil {
		return ""
	}
	m := n.ProtoReflect()
	return string(m.WhichOneof(m.Descriptor().Oneofs().ByName("node")).Message().Name())
}

var nodeName = (&nodes.Node{}).ProtoReflect().Descriptor().FullName()

// Walk calls visit for n and for every Node beneath it, each before its
// children and children in field order, with its depth: 1 for n, 2 for the
// nodes directly beneath it, and so on. It looks through every field of
// every message in the tree, so it also finds the Nodes held by messages
// that are not Nodes, such as a TypeCast's TypeName or a FuncCall's
// WindowDef; visit sees only the Nodes, and such a message's own fields
// are its parent's to check. Walk stops at, and returns, the first error
// visit returns.
//
// Walk recurses in Go, whose stacks grow as needed. The deepest tree
// ParseWhere returned for any input of MaxInputBytes was 2,001 Nodes deep,
// and protobuf refuses to unpack a parse nested past 10,000 messages.
func Walk(n *Node, visit func(n *Node, depth int) error) error {
	if n == nil {
		return nil
	}
	return walk(n.ProtoReflect(), 0, visit)
}

func walk(m protoreflect.Message, depth int, visit func(*Node, int) error) error {
	if m.Descriptor().FullName() == nodeName {
		depth++
		if err := visit(m.Interface().(*Node), depth); err != nil {
			return err
		}
	}
	fields := m.Descriptor().Fields()
	for i := range fields.Len() {
		fd := fields.Get(i)
		if fd.Message() == nil || !m.Has(fd) {
			continue
		}
		v := m.Get(fd)
		switch {
		case fd.IsMap():
			// The tree has no maps; refuse one rather than skip it.
			return fmt.Errorf("pgparse: walk: unexpected map field %s", fd.FullName())
		case fd.IsList():
			for j := range v.List().Len() {
				if err := walk(v.List().Get(j).Message(), depth, visit); err != nil {
					return err
				}
			}
		default:
			if err := walk(v.Message(), depth, visit); err != nil {
				return err
			}
		}
	}
	return nil
}

// SyntaxError reports input that is not exactly one SQL expression.
type SyntaxError struct {
	// Message is Postgres's message, or pgparse's own. Postgres's ends
	// without the input it quotes after "at or near", which would include
	// the text that wraps the expression.
	Message string
	// Position is the 1-based position, in characters, in the expression
	// at which the error was found; one past the last character means the
	// end of the input, and 0 means the error has no one position.
	Position int
}

func (e *SyntaxError) Error() string {
	if e.Position == 0 {
		return e.Message
	}
	return fmt.Sprintf("%s (at character %d)", e.Message, e.Position)
}

// The expression is parsed as the WHERE clause of this statement. The
// parentheses keep it one expression, and the closing one goes on its own
// line so that a trailing "--" comment cannot hide it.
const (
	wherePrefix = "SELECT 1 WHERE ("
	whereSuffix = "\n)"
	// The deparser prints the same statement without the parentheses.
	deparsedPrefix = "SELECT 1 WHERE "
)

var prefixLength = utf8.RuneCountInString(wherePrefix)

// ParseWhere parses expr as the WHERE clause of "SELECT 1 WHERE (expr)" and
// returns the clause's node. It returns a *SyntaxError unless the input
// parses to exactly one SELECT statement of exactly that shape: no other
// clause, and no second statement. It refuses input longer than
// MaxInputBytes before the parser sees any of it.
func ParseWhere(expr string) (*Node, error) {
	if len(expr) > MaxInputBytes {
		return nil, &SyntaxError{Message: fmt.Sprintf("the expression is longer than %d bytes", MaxInputBytes)}
	}
	return parseWhere(expr, whereSuffix)
}

// parseWhere has no limit on the input's size: Deparse uses it to check
// text it rebuilt from a tree whose depth it has already bounded.
func parseWhere(expr, suffix string) (*Node, error) {
	if err := checkText(expr); err != nil {
		return nil, err
	}
	tree, err := parse(wherePrefix + expr + suffix)
	if err != nil {
		var pe *pgqueryparser.Error
		if errors.As(err, &pe) {
			return nil, newSyntaxError(expr, pe)
		}
		return nil, fmt.Errorf("pgparse: parse: %w", err)
	}
	want, err := template()
	if err != nil {
		return nil, err
	}
	var sel *nodes.SelectStmt
	if len(tree.GetStmts()) == 1 {
		sel = tree.GetStmts()[0].GetStmt().GetSelectStmt()
	}
	if sel == nil || sel.GetWhereClause() == nil {
		return nil, &SyntaxError{Message: "expected one expression, not other clauses or statements"}
	}
	// Apart from its WHERE clause, the statement must equal the template
	// field for field, so any clause the input adds, now or in a later
	// version of the parser, is refused.
	where := sel.WhereClause
	sel.WhereClause = nil
	same := proto.Equal(sel, want.GetStmts()[0].GetStmt().GetSelectStmt())
	sel.WhereClause = where
	if !same {
		return nil, &SyntaxError{Message: "expected one expression, not other clauses or statements"}
	}
	return where, nil
}

// checkText refuses input the parser would misread. The parser reads a C
// string, which ends at a NUL byte and so would silently drop the rest.
func checkText(expr string) error {
	position := 0
	for i, r := range expr {
		position++
		if r == 0 {
			return &SyntaxError{Message: "the expression contains a NUL character", Position: position}
		}
		if r == utf8.RuneError {
			if _, size := utf8.DecodeRuneInString(expr[i:]); size == 1 {
				return &SyntaxError{Message: "the expression is not valid UTF-8", Position: position}
			}
		}
	}
	return nil
}

// locationText is the end of a Postgres syntax error message, which quotes
// the input from the error onwards, including the text that wraps it.
var locationText = regexp.MustCompile(`(?s) at (?:or near ".*"|end of input)$`)

func newSyntaxError(expr string, pe *pgqueryparser.Error) *SyntaxError {
	message := locationText.ReplaceAllString(pe.Message, "")
	position := 0
	if pe.Cursorpos > 0 {
		end := utf8.RuneCountInString(expr) + 1
		position = max(pe.Cursorpos-prefixLength, 1)
		if position >= end {
			// The error lies in the text after the input.
			position = end
			message += " at end of input"
		}
	}
	return &SyntaxError{Message: message, Position: position}
}

// template is the parse of the statement ParseWhere expects, with no WHERE
// clause: what every accepted input must parse to apart from that clause.
var template = sync.OnceValues(func() (*nodes.ParseResult, error) {
	tree, err := parse(wherePrefix + "true" + whereSuffix)
	if err != nil {
		return nil, fmt.Errorf("pgparse: parse the template statement: %w", err)
	}
	tree.GetStmts()[0].GetStmt().GetSelectStmt().WhereClause = nil
	return tree, nil
})

// Deparse returns SQL text for the expression n. It works from the tree
// alone, and it checks its result: the text, wrapped in parentheses,
// parses back to a tree equal to n apart from source positions, or Deparse
// returns an error wrapping ErrCannotRebuild. It refuses a tree deeper than
// MaxDepth, with an error wrapping ErrTooDeep, before the deparser sees it.
func Deparse(n *Node) (string, error) {
	if n.GetNode() == nil {
		return "", errors.New("pgparse: deparse: empty node")
	}
	// Walk stops one level past the limit, so this costs little however
	// deep the tree is.
	err := Walk(n, func(_ *Node, depth int) error {
		if depth > MaxDepth {
			return fmt.Errorf("%w: deeper than %d", ErrTooDeep, MaxDepth)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return rebuild(n)
}

// rebuild is Deparse without its limit on depth.
func rebuild(n *Node) (string, error) {
	want, err := template()
	if err != nil {
		return "", err
	}
	// The deparser takes whole statements, so it is given the template
	// with n as its WHERE clause, and its output is cut after the prefix.
	tree := proto.CloneOf(want)
	tree.GetStmts()[0].GetStmt().GetSelectStmt().WhereClause = n
	sql, err := deparse(tree)
	if err != nil {
		return "", fmt.Errorf("pgparse: deparse: %w", err)
	}
	text, ok := strings.CutPrefix(sql, deparsedPrefix)
	if !ok {
		return "", errors.New("pgparse: deparse: unexpected statement from the deparser")
	}
	// Wrapped with a bare ")" rather than ParseWhere's "\n)", so that the
	// text is also safe where nothing protects the closing parenthesis.
	back, err := parseWhere(text, ")")
	var se *SyntaxError
	if errors.As(err, &se) {
		// The SyntaxError is not wrapped, because from Deparse it would
		// blame the input.
		return "", fmt.Errorf("%w: the rebuilt SQL does not parse: %v", ErrCannotRebuild, se)
	}
	if err != nil {
		return "", err
	}
	if !equalIgnoringLocations(n, back) {
		return "", fmt.Errorf("%w: the rebuilt SQL parses to a different expression", ErrCannotRebuild)
	}
	return text, nil
}

// parse and deparse call the library. recoverInto turns a panic in the
// library's Go code, or in protobuf's, into an error. It cannot catch a
// fault in the C code, such as a stack overflow, which kills the process:
// the limits on input size, tree depth and thread stack guard against that.
func parse(sql string) (tree *nodes.ParseResult, err error) {
	defer recoverInto(&err)
	return nodes.Parse(sql)
}

func deparse(tree *nodes.ParseResult) (sql string, err error) {
	defer recoverInto(&err)
	return nodes.Deparse(tree)
}

func recoverInto(err *error) {
	if r := recover(); r != nil {
		*err = fmt.Errorf("the parser panicked: %v", r)
	}
}

// equalIgnoringLocations reports whether two trees are equal apart from
// their source positions.
func equalIgnoringLocations(a, b *Node) bool {
	a, b = proto.CloneOf(a), proto.CloneOf(b)
	clearLocations(a.ProtoReflect())
	clearLocations(b.ProtoReflect())
	return proto.Equal(a, b)
}

func clearLocations(m protoreflect.Message) {
	m.Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		name := string(fd.Name())
		switch {
		case fd.Kind() == protoreflect.Int32Kind && (name == "location" || strings.HasSuffix(name, "_location")):
			m.Clear(fd)
		case fd.Kind() != protoreflect.MessageKind:
		case fd.IsList():
			for i := range v.List().Len() {
				clearLocations(v.List().Get(i).Message())
			}
		default:
			clearLocations(v.Message())
		}
		return true
	})
}
