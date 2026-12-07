package report

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// apiRoot is the module's directory, from this package's.
const apiRoot = "../.."

// serverSources are the non-test Go files of the server's packages: the
// module's but the command-line client's, its test-only packages and the
// generator's.
func serverSources(t *testing.T) map[string]*ast.File {
	t.Helper()
	fset := token.NewFileSet()
	files := map[string]*ast.File{}
	err := filepath.WalkDir(apiRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(apiRoot, path)
		if d.IsDir() {
			switch filepath.ToSlash(rel) {
			case "internal/cli", "cmd/gray", "cmd/gentypes", "internal/clitest", "internal/webtest",
				"internal/mcptest", "internal/deploytest", "internal/testdb", "internal/testlog", "testdata":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		f, err := parser.ParseFile(fset, path, src, 0)
		if err != nil {
			return err
		}
		files[filepath.ToSlash(rel)] = f
		return nil
	})
	require.NoError(t, err)
	require.NotEmpty(t, files)
	return files
}

// slogMessageArg is, for a call of one of slog's logging functions or
// methods, the index of its message argument; ok is false for any other
// call.
func slogMessageArg(call *ast.CallExpr) (int, bool) {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return 0, false
	}
	switch sel.Sel.Name {
	case "Debug", "Info", "Warn", "Error":
		return 0, len(call.Args) >= 1
	case "DebugContext", "InfoContext", "WarnContext", "ErrorContext":
		return 1, len(call.Args) >= 2
	case "Log", "LogAttrs":
		return 2, len(call.Args) >= 3
	}
	return 0, false
}

// An event's message is a log record's message (design 4.1), so every
// message the server logs is a string literal, or a variable or constant
// whose every value is one: never text built from a value, which could
// hold anything a request carried. A call that passes a variable is
// listed in allowedMessageVariables with why its values are literals.
func TestEveryLogMessageIsALiteral(t *testing.T) {
	allowedMessageVariables := map[string]string{
		// auth.go's logAt and session.go's logRefresh take msg from their
		// callers, each a literal; oauth.go and users.go choose one of two
		// literals.
		"internal/auth/auth.go":    "msg is a parameter its callers pass literals to",
		"internal/auth/users.go":   "msg is one of two literals",
		"internal/auth/session.go": "msg is a parameter its callers pass literals to",
		// A warning, never an event, whose phase is one of two literals.
		"cmd/gray-server/serve.go": "a literal and phase, one of two literals",
	}
	var bad []string
	for path, f := range serverSources(t) {
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			i, ok := slogMessageArg(call)
			if !ok {
				return true
			}
			// Only calls whose earlier arguments fit slog's shapes: a
			// string message after a context or a level.
			switch arg := call.Args[i].(type) {
			case *ast.BasicLit:
				if arg.Kind != token.STRING {
					bad = append(bad, path+": a message that is not a string")
				}
			case *ast.Ident:
				if _, ok := allowedMessageVariables[path]; !ok && !isLoggerless(call) {
					bad = append(bad, path+": the message "+arg.Name+" is a variable")
				}
			default:
				if _, ok := allowedMessageVariables[path]; !ok && !isLoggerless(call) {
					bad = append(bad, path+": a message built at run time")
				}
			}
			return true
		})
	}
	assert.Empty(t, bad)
}

// isLoggerless reports whether call is plainly not slog's: a method of
// something else named like it (t.Error, an http.Server's), told apart by
// a first argument that is not a context, a level or a string.
func isLoggerless(call *ast.CallExpr) bool {
	sel := call.Fun.(*ast.SelectorExpr)
	if x, ok := sel.X.(*ast.Ident); ok && x.Name != "slog" && x.Name != "logger" && x.Name != "log" &&
		!strings.HasSuffix(x.Name, "Logger") {
		// h.logger().Error(...) and o.logger().ErrorContext(...) are
		// calls, not identifiers, so they are never skipped here.
		return true
	}
	return false
}

// Every tag the code sets is a named one: set drops any other, silently.
func TestEveryTagIsNamed(t *testing.T) {
	fset := token.NewFileSet()
	pkgs, err := parser.ParseDir(fset, ".", func(fi fs.FileInfo) bool { return !strings.HasSuffix(fi.Name(), "_test.go") }, 0)
	require.NoError(t, err)
	seen := 0
	for _, pkg := range pkgs {
		for _, f := range pkg.Files {
			ast.Inspect(f, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok || sel.Sel.Name != "set" || len(call.Args) != 2 {
					return true
				}
				if lit, ok := call.Args[0].(*ast.BasicLit); ok {
					name, _ := strconv.Unquote(lit.Value)
					assert.True(t, tagNames[name], "the tag %q is not in tagNames", name)
					seen++
				}
				return true
			})
		}
	}
	assert.Greater(t, seen, 10)
	for name := range serverAttrs {
		assert.True(t, tagNames[name], name)
	}
}
