package store

import (
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"sort"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// notInEveryRequest are the exported functions of store that take a
// transaction but that everyRequest need not call, each with the reason.
// Add one only when its statements are, word for word, those of a function
// everyRequest does call.
var notInEveryRequest = map[string]string{
	"TaskIDsMatchingWithin": "TaskIDsMatching's statements with another time limit; TaskIDsMatching is run",
}

// Every exported function of store that takes a pgx.Tx, which is every one
// that sends a statement, is called by a request of everyRequest's, and so
// has its statements' plans checked by
// TestEveryStatementReadsOnlyTheCallersRows, or is in notInEveryRequest
// with a reason. A new kind of request that calls a new function cannot be
// forgotten there. It reads the source: the functions of store's non-test
// files, and the calls in everyRequest's body in statements_db_test.go.
func TestEveryRequestCallsEveryStoreFunction(t *testing.T) {
	takesTx := storeFunctionsTakingTx(t)
	require.Contains(t, takesTx, "GetTask", "the source reading finds nothing")
	called := callsIn(t, "statements_db_test.go", "everyRequest")
	require.Contains(t, called, "GetMe", "the source reading finds no call")
	var missing []string
	for _, name := range takesTx {
		_, exempt := notInEveryRequest[name]
		if !called[name] && !exempt {
			missing = append(missing, name)
		}
	}
	assert.Empty(t, missing, "store functions no request of everyRequest calls: add a request that does, as internal/ops "+
		"composes it, or list the function in notInEveryRequest with why")
	for name, reason := range notInEveryRequest {
		assert.NotEmpty(t, reason, "%s is listed with no reason", name)
		assert.Contains(t, takesTx, name, "%s is listed but is no exported function that takes a pgx.Tx", name)
		assert.False(t, called[name], "%s is listed but everyRequest calls it", name)
	}
}

// storeFunctionsTakingTx names, sorted, the exported functions of store's
// non-test files that have a parameter of type pgx.Tx.
func storeFunctionsTakingTx(t *testing.T) []string {
	t.Helper()
	var names []string
	for _, f := range parseDir(t, ".") {
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv != nil || !fn.Name.IsExported() {
				continue
			}
			for _, field := range fn.Type.Params.List {
				if sel, ok := field.Type.(*ast.SelectorExpr); ok && sel.Sel.Name == "Tx" {
					if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == "pgx" {
						names = append(names, fn.Name.Name)
						break
					}
				}
			}
		}
	}
	sort.Strings(names)
	return slices.Compact(names)
}

// callsIn names the functions called by name, unqualified, anywhere in the
// body of function fn in file.
func callsIn(t *testing.T, file, fn string) map[string]bool {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.SkipObjectResolution)
	require.NoError(t, err)
	called := map[string]bool{}
	for _, decl := range f.Decls {
		d, ok := decl.(*ast.FuncDecl)
		if !ok || d.Name.Name != fn {
			continue
		}
		ast.Inspect(d.Body, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok {
				if id, ok := call.Fun.(*ast.Ident); ok {
					called[id.Name] = true
				}
			}
			return true
		})
		return called
	}
	require.Failf(t, "no function", "%s has no function %s", file, fn)
	return nil
}
