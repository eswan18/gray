package client

import (
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestClientKnowsEveryServerCode keeps the client's copy of the envelope
// codes exact: the client may not import internal/httpx, so it reads the
// server's constants from the source.
func TestClientKnowsEveryServerCode(t *testing.T) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "../../httpx/errors.go", nil, 0)
	require.NoError(t, err)
	var server []string
	for _, decl := range f.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok || gd.Tok != token.CONST {
			continue
		}
		for _, spec := range gd.Specs {
			vs := spec.(*ast.ValueSpec)
			for i, name := range vs.Names {
				if !strings.HasPrefix(name.Name, "Code") || i >= len(vs.Values) {
					continue
				}
				lit, ok := vs.Values[i].(*ast.BasicLit)
				require.True(t, ok && lit.Kind == token.STRING, "%s must be a string literal", name.Name)
				v, err := strconv.Unquote(lit.Value)
				require.NoError(t, err)
				server = append(server, v)
			}
		}
	}
	require.NotEmpty(t, server)
	slices.Sort(server)
	known := KnownCodes()
	slices.Sort(known)
	assert.Equal(t, server, known)
	assert.Len(t, server, 8)
}
