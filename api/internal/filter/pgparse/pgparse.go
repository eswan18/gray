// Package pgparse parses a filter, one SQL boolean expression, with
// Postgres's own parser, and rebuilds SQL text from a parse tree.
//
// The parser is libpg_query, compiled to WebAssembly and run by wazero
// through github.com/wasilibs/go-pgquery, so it can be built without a C
// toolchain. The WebAssembly module is compiled on first use, which takes
// about half a second, so a program that never parses never pays for it.
// Concurrent first uses wait for one compilation. Its tree types
// come from github.com/pganalyze/pg_query_go/v6. Only this package imports
// either library; everything else uses Node.
//
// go-pgquery imports pg_query_go for those types, and pg_query_go's root
// package builds libpg_query's C code whenever cgo is enabled. Build with
// CGO_ENABLED=0 to keep the build free of C.
package pgparse

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"unicode/utf8"

	nodes "github.com/pganalyze/pg_query_go/v6"
	pgquery "github.com/wasilibs/go-pgquery"
	pgqueryparser "github.com/wasilibs/go-pgquery/parser"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// Node is a node of Postgres's raw parse tree. Its Node field holds one of
// the tree's node types, such as *pg_query.Node_AExpr; each has a getter,
// such as GetAExpr, that returns nil for every other type.
type Node = nodes.Node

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
// clause, and no second statement.
func ParseWhere(expr string) (*Node, error) {
	return parseWhere(expr, whereSuffix)
}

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
// returns an error.
func Deparse(n *Node) (string, error) {
	if n.GetNode() == nil {
		return "", errors.New("pgparse: deparse: empty node")
	}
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
		// Not wrapped: a SyntaxError from Deparse would blame the input.
		return "", fmt.Errorf("pgparse: deparse: the rebuilt SQL does not parse: %v", se)
	}
	if err != nil {
		return "", err
	}
	if !equalIgnoringLocations(n, back) {
		return "", errors.New("pgparse: deparse: the rebuilt SQL parses to a different expression")
	}
	return text, nil
}

// parse and deparse call the library, turning a panic in it into an error.
// Always go-pgquery's functions: pg_query_go's own run its C build.
func parse(sql string) (tree *nodes.ParseResult, err error) {
	defer recoverInto(&err)
	return pgquery.Parse(sql)
}

func deparse(tree *nodes.ParseResult) (sql string, err error) {
	defer recoverInto(&err)
	return pgquery.Deparse(tree)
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
