package db

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOpenUsesExecMode(t *testing.T) {
	// Open does not connect, so no database is needed.
	p, err := Open(context.Background(), "postgres://gray_app:pw@127.0.0.1:1/gray?sslmode=disable")
	require.NoError(t, err)
	defer p.Close()
	assert.Equal(t, pgx.QueryExecModeExec, p.pool.Config().ConnConfig.DefaultQueryExecMode)

	// Even when the URL asks for another mode.
	p2, err := Open(context.Background(),
		"postgres://gray_app:pw@127.0.0.1:1/gray?sslmode=disable&default_query_exec_mode=cache_statement")
	require.NoError(t, err)
	defer p2.Close()
	assert.Equal(t, pgx.QueryExecModeExec, p2.pool.Config().ConnConfig.DefaultQueryExecMode)
}

// The type system keeps every query inside WithUser or WithNobody outside
// this package: Pool's only field is unexported, and its only methods are
// these four. Adding a method or an exported field fails here.
func TestPoolExposesNoWayToQuery(t *testing.T) {
	typ := reflect.TypeFor[*Pool]()
	var methods []string
	for i := range typ.NumMethod() {
		methods = append(methods, typ.Method(i).Name)
	}
	assert.Equal(t, []string{"Close", "Ping", "WithNobody", "WithUser"}, methods)

	st := typ.Elem()
	for i := range st.NumField() {
		assert.False(t, st.Field(i).IsExported(), "Pool.%s is exported", st.Field(i).Name)
	}
}

// Inside this package, the only use of the pgx pool that can start work on
// it, other than Ping and Close, is the BeginTx in begin, which WithUser and
// WithNobody share. Every x.pool in the package's code must be the receiver
// of one of those three calls, in that function, so the field cannot be
// aliased or passed on either.
func TestOnlyBeginTouchesThePool(t *testing.T) {
	fset := token.NewFileSet()
	files, err := filepath.Glob("*.go")
	require.NoError(t, err)

	allowed := map[string]string{"BeginTx": "begin", "Ping": "Ping", "Close": "Close"}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		require.NoError(t, err)
		// Every x.pool, and those that are the receiver of an allowed call.
		uses := map[*ast.SelectorExpr]string{}
		approved := map[*ast.SelectorExpr]bool{}
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}
			ast.Inspect(fn, func(n ast.Node) bool {
				sel, ok := n.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				if sel.Sel.Name == "pool" {
					uses[sel] = fn.Name.Name
				}
				if inner, ok := sel.X.(*ast.SelectorExpr); ok && inner.Sel.Name == "pool" &&
					allowed[sel.Sel.Name] == fn.Name.Name {
					approved[inner] = true
				}
				return true
			})
		}
		for sel, fn := range uses {
			if !approved[sel] {
				t.Errorf("%s: %s uses the pgx pool; only %s may", fset.Position(sel.Pos()), fn, allowedList(allowed))
			}
		}
	}
}

func allowedList(m map[string]string) string {
	var out []string
	for method, fn := range m {
		out = append(out, fn+" (pool."+method+")")
	}
	slices.Sort(out)
	return strings.Join(out, ", ")
}

// Outside package db, nothing in the module's non-test code may import
// pgxpool, or it could run a query with no current user. testdb is test
// support and is exempt.
func TestNoOtherPackageImportsPgxpool(t *testing.T) {
	root := filepath.Join("..", "..")
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			if rel == "internal/db" || rel == "internal/testdb" || d.Name() == "testdata" ||
				(rel != "." && strings.HasPrefix(d.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, imp := range f.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			if p == "github.com/jackc/pgx/v5/pgxpool" {
				t.Errorf("%s imports pgxpool; only internal/db may", path)
			}
		}
		return nil
	})
	require.NoError(t, err)
}
