package typed

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestTypedReadsNoClock: the package is pure (design 6). Its non-test files
// read no clock, no zone, no environment and nothing outside the process,
// and import nothing but these: the standard library's pure packages, wire,
// dates, uuid and norm.
func TestTypedReadsNoClock(t *testing.T) {
	banned := map[string]bool{"time.Now": true, "time.Local": true, "time.Since": true, "time.Until": true,
		"time.LoadLocation": true, "time.Sleep": true, "time.After": true, "time.Tick": true, "time.NewTimer": true}
	allowed := map[string]bool{"regexp": true, "slices": true, "strconv": true, "strings": true, "time": true,
		"unicode": true, "unicode/utf8": true,
		"github.com/eswan18/gray/api/wire":               true,
		"github.com/eswan18/gray/api/internal/cli/dates": true,
		"github.com/google/uuid":                         true,
		"golang.org/x/text/unicode/norm":                 true}
	files, err := filepath.Glob("*.go")
	require.NoError(t, err)
	fset := token.NewFileSet()
	checked := 0
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		require.NoError(t, err)
		checked++
		for _, imp := range f.Imports {
			path, _ := strconv.Unquote(imp.Path.Value)
			assert.True(t, allowed[path], "%s imports %s", name, path)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok {
				if id, ok := sel.X.(*ast.Ident); ok && banned[id.Name+"."+sel.Sel.Name] {
					t.Errorf("%s: %s.%s", fset.Position(sel.Pos()), id.Name, sel.Sel.Name)
				}
			}
			return true
		})
	}
	assert.GreaterOrEqual(t, checked, 3)
}
