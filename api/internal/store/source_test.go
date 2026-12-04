package store

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestSQLIsNotBuiltFromInput scans the non-test source of internal/store and
// internal/ops and fails if SQL could be built from anything but constants
// and a sort-column map. It is a syntactic check, kept simple; what it
// checks:
//
//  1. ops runs no SQL: it calls no method named Query, QueryRow, Exec,
//     SendBatch, CopyFrom or Prepare. Its SQL lives in store.
//  2. store uses none of the usual ways to build a string at run time:
//     fmt.Sprintf and the other fmt functions but Errorf, strings.Join,
//     Repeat, Replace and ReplaceAll, strings.Builder, bytes.Buffer, and the
//     template packages. It calls no SendBatch, CopyFrom or Prepare.
//  3. In store, the SQL argument of every Query, QueryRow and Exec call is a
//     string literal or a package-level constant, except in queryList.
//  4. queryList, the one function that assembles SQL at run time, joins
//     only string literals, fields of its listQuery parameter, and local
//     variables assigned only string literals or entries of that
//     parameter's sorts map, so a sort key from a request can choose a
//     column but never become one.
//  5. Every listQuery is a package-level variable whose fields are string
//     literals, constants, or a map literal of string literals.
//  6. The one exception to rule 3 is the function queryFilter in store's
//     filterquery.go, which runs a user's filter. Its body must be exactly
//     return x.Query(ctx, A + p.SQL() + B), where A and B are string
//     literals or package-level constants and p is its one parameter of
//     type filter.Expr, which only filter.Parse can make. No other code in
//     store or ops may call a method named SQL with no arguments, so a
//     filter's SQL cannot be carried into any other statement.
//
// What it does not catch: SQL smuggled through a method value, reflection,
// another package, or a function that is not named as above. Those would
// stand out in review, which this backs up rather than replaces.
func TestSQLIsNotBuiltFromInput(t *testing.T) {
	for _, dir := range []string{".", "../ops"} {
		files := parseDir(t, dir)
		require.NotEmpty(t, files, dir)
		problems := checkSQLSource(files, filepath.Base(mustAbs(t, dir)))
		assert.Empty(t, problems, "in %s", dir)
	}
}

// TestSQLSourceCheckFires shows that each rule of checkSQLSource fires.
func TestSQLSourceCheckFires(t *testing.T) {
	cases := []struct {
		name, pkg, src, want string
	}{
		{"ops runs SQL", "ops", `package ops
func f() { tx.Exec(ctx, "DELETE FROM gray.tasks") }`, "rule 1"},
		{"ops queries", "ops", `package ops
func f() { tx.QueryRow(ctx, q) }`, "rule 1"},
		{"Sprintf", "store", `package store
import "fmt"
func f(s string) string { return fmt.Sprintf("SELECT %s", s) }`, "rule 2"},
		{"Join", "store", `package store
import "strings"
func f(s []string) string { return strings.Join(s, ",") }`, "rule 2"},
		{"Builder", "store", `package store
import "strings"
var b strings.Builder`, "rule 2"},
		{"template", "store", `package store
import "text/template"`, "rule 2"},
		{"batch", "store", `package store
func f() { tx.SendBatch(ctx, b) }`, "rule 2"},
		{"variable SQL", "store", `package store
func f(q string) { tx.Query(ctx, q) }`, "rule 3"},
		{"concatenated SQL", "store", `package store
const base = "SELECT 1"
func f(s string) { tx.Exec(ctx, base+s) }`, "rule 3"},
		{"local constant", "store", `package store
func f() { const q = "SELECT 1"; tx.Exec(ctx, q) }`, "rule 3"},
		{"queryList joins a parameter", "store", `package store
func queryList(ctx any, tx any, q listQuery, p Page) { sql := q.query + p.Sort; tx.Query(ctx, sql) }`, "rule 4"},
		{"queryList joins a variable from input", "store", `package store
func queryList(ctx any, tx any, q listQuery, p Page) { col := p.Sort; sql := q.query + col; tx.Query(ctx, sql) }`, "rule 4"},
		{"listQuery from input", "store", `package store
func f(s string) listQuery { return listQuery{query: s} }`, "rule 5"},
		{"listQuery field from a variable", "store", `package store
var x = "a"
var q = listQuery{query: x}`, "rule 5"},
		{"listQuery map from a variable", "store", `package store
var x = "a"
var q = listQuery{sorts: map[string]string{"name": x}}`, "rule 5"},
		{"filter SQL used elsewhere in store", "store", `package store
func f(e filter.Expr) { tx.Query(ctx, "SELECT " + e.SQL()) }`, "rule 6"},
		{"filter SQL used in ops", "ops", `package ops
func f(e filter.Expr) string { return e.SQL() }`, "rule 6"},
		{"queryFilter outside filterquery.go", "store", `package store
func queryFilter(ctx any, tx any, expr filter.Expr) (any, error) { return tx.Query(ctx, a+expr.SQL()+b) }`, "rule 3"},
	}
	// The same, in filterquery.go, where queryFilter is held to rule 6.
	filterCases := []struct{ name, src string }{
		{"a string parameter", `func queryFilter(ctx any, tx any, s string) (any, error) { return tx.Query(ctx, a+s+b) }`},
		{"a variable joined in", `func queryFilter(ctx any, tx any, expr filter.Expr) (any, error) { return tx.Query(ctx, a+expr.SQL()+v+b) }`},
		{"SQL of something else", `func queryFilter(ctx any, tx any, expr filter.Expr) (any, error) { return tx.Query(ctx, a+other.SQL()+b) }`},
		{"two statements", `func queryFilter(ctx any, tx any, expr filter.Expr) (any, error) { q := a+expr.SQL()+b; return tx.Query(ctx, q) }`},
		{"arguments too", `func queryFilter(ctx any, tx any, expr filter.Expr, x any) (any, error) { return tx.Query(ctx, a+expr.SQL()+b, x) }`},
		{"no constant after", `func queryFilter(ctx any, tx any, expr filter.Expr) (any, error) { return tx.Query(ctx, a+expr.SQL()) }`},
		{"Exec", `func queryFilter(ctx any, tx any, expr filter.Expr) (any, error) { return tx.Exec(ctx, a+expr.SQL()+b) }`},
		{"another filter.Expr", `func queryFilter(ctx any, tx any, expr, other filter.Expr) (any, error) { return tx.Query(ctx, a+other.SQL()+b) }`},
	}
	for _, tc := range filterCases {
		src := "package store\nconst a, b = \"x\", \"y\"\nvar v = \"z\"\n" + tc.src
		cases = append(cases, struct{ name, pkg, src, want string }{"queryFilter: " + tc.name, "store", src, "rule 6"})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			name := "x.go"
			if strings.HasPrefix(tc.name, "queryFilter: ") {
				name = "filterquery.go"
			}
			fset := token.NewFileSet()
			f, err := parser.ParseFile(fset, name, tc.src, 0)
			require.NoError(t, err)
			problems := checkSQLSource(map[string]*ast.File{name: f}, tc.pkg)
			require.NotEmpty(t, problems)
			assert.Contains(t, strings.Join(problems, "\n"), tc.want)
		})
	}

	// And it accepts the allowed forms.
	ok := `package store
const q = "SELECT 1"
var list = listQuery{query: "SELECT 2", page: q, sorts: map[string]string{"name": "l.name"}}
func f() { tx.Exec(ctx, q); tx.QueryRow(ctx, "SELECT 3") }
func queryList(ctx any, tx any, q listQuery, p Page) {
	column, ok := q.sorts[p.Sort]
	direction := " ASC"
	if p.Desc { direction = " DESC" }
	sql := q.query + " ORDER BY " + column + direction
	tx.Query(ctx, sql)
}`
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "x.go", ok, 0)
	require.NoError(t, err)
	assert.Empty(t, checkSQLSource(map[string]*ast.File{"x.go": f}, "store"))

	// And queryFilter's one allowed form, in filterquery.go.
	okFilter := `package store
const a, b = "x", "y"
func queryFilter(ctx context.Context, tx pgx.Tx, expr filter.Expr) (pgx.Rows, error) {
	return tx.Query(ctx, a+expr.SQL()+b)
}`
	f, err = parser.ParseFile(fset, "filterquery.go", okFilter, 0)
	require.NoError(t, err)
	assert.Empty(t, checkSQLSource(map[string]*ast.File{"filterquery.go": f}, "store"))
}

// filterFunc and filterFile name the one function that may join a filter's
// SQL into a statement (rule 6).
const (
	filterFunc = "queryFilter"
	filterFile = "filterquery.go"
)

// isFilterFunc reports whether fn, in the file named name, is the one
// function rule 6 governs.
func isFilterFunc(name string, fn *ast.FuncDecl, pkg string) bool {
	return pkg == "store" && fn.Recv == nil && fn.Name.Name == filterFunc && filepath.Base(name) == filterFile
}

// isSQLCall reports whether e is a call x.SQL() with no arguments, and
// returns x.
func isSQLCall(e ast.Expr) (ast.Expr, bool) {
	call, ok := e.(*ast.CallExpr)
	if !ok || len(call.Args) != 0 {
		return nil, false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "SQL" {
		return nil, false
	}
	return sel.X, true
}

// checkQueryFilter applies rule 6 to queryFilter: its body is exactly
// return x.Query(ctx, A + p.SQL() + B), with A and B literals or constants
// and p its one filter.Expr parameter.
func checkQueryFilter(name string, fn *ast.FuncDecl, consts map[string]bool) []string {
	bad := []string{name + ": rule 6: " + filterFunc + " must be exactly " +
		"return tx.Query(ctx, CONST + expr.SQL() + CONST), with expr its one filter.Expr parameter"}
	param := ""
	exprs := 0
	for _, field := range fn.Type.Params.List {
		sel, ok := field.Type.(*ast.SelectorExpr)
		if ok && isIdent(sel.X, "filter") && sel.Sel.Name == "Expr" {
			exprs += len(field.Names)
			if len(field.Names) == 1 {
				param = field.Names[0].Name
			}
		}
	}
	if exprs != 1 || param == "" || len(fn.Body.List) != 1 {
		return bad
	}
	ret, ok := fn.Body.List[0].(*ast.ReturnStmt)
	if !ok || len(ret.Results) != 1 {
		return bad
	}
	call, ok := ret.Results[0].(*ast.CallExpr)
	if !ok || len(call.Args) != 2 {
		return bad
	}
	if sel, ok := call.Fun.(*ast.SelectorExpr); !ok || sel.Sel.Name != "Query" {
		return bad
	}
	// A + p.SQL() + B parses as (A + p.SQL()) + B.
	outer, ok := call.Args[1].(*ast.BinaryExpr)
	if !ok || outer.Op != token.ADD {
		return bad
	}
	inner, ok := outer.X.(*ast.BinaryExpr)
	if !ok || inner.Op != token.ADD {
		return bad
	}
	constant := func(e ast.Expr) bool {
		if isStringLit(e) {
			return true
		}
		id, ok := e.(*ast.Ident)
		return ok && consts[id.Name] && !declaredIn(fn, id.Name)
	}
	recv, ok := isSQLCall(inner.Y)
	if !ok || !isIdent(recv, param) || !constant(inner.X) || !constant(outer.Y) {
		return bad
	}
	return nil
}

func mustAbs(t *testing.T, dir string) string {
	t.Helper()
	abs, err := filepath.Abs(dir)
	require.NoError(t, err)
	return abs
}

// parseDir parses the non-test Go files in dir.
func parseDir(t *testing.T, dir string) map[string]*ast.File {
	t.Helper()
	names, err := filepath.Glob(filepath.Join(dir, "*.go"))
	require.NoError(t, err)
	fset := token.NewFileSet()
	files := map[string]*ast.File{}
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		require.NoError(t, err)
		f, err := parser.ParseFile(fset, name, src, 0)
		require.NoError(t, err)
		files[name] = f
	}
	return files
}

var (
	runSQL          = map[string]bool{"Query": true, "QueryRow": true, "Exec": true}
	otherSQL        = map[string]bool{"SendBatch": true, "CopyFrom": true, "Prepare": true}
	stringBuilders  = map[string]bool{"Join": true, "Repeat": true, "Replace": true, "ReplaceAll": true, "Builder": true}
	templatePackage = map[string]bool{"text/template": true, "html/template": true}
)

// checkSQLSource applies the rules of TestSQLIsNotBuiltFromInput to the
// files of package pkg ("store" or "ops") and returns every problem.
func checkSQLSource(files map[string]*ast.File, pkg string) []string {
	var problems []string
	report := func(name, rule, msg string) {
		problems = append(problems, name+": "+rule+": "+msg)
	}

	// Package-level constants, across the package's files.
	consts := map[string]bool{}
	for _, f := range files {
		for _, d := range f.Decls {
			if g, ok := d.(*ast.GenDecl); ok && g.Tok == token.CONST {
				for _, s := range g.Specs {
					for _, n := range s.(*ast.ValueSpec).Names {
						consts[n.Name] = true
					}
				}
			}
		}
	}

	for name, f := range files {
		for _, imp := range f.Imports {
			path, _ := strconv.Unquote(imp.Path.Value)
			if pkg == "store" && templatePackage[path] {
				report(name, "rule 2", "imports "+path)
			}
		}

		// Rule 5: listQuery literals only at package level, made of constants.
		packageLevel := map[*ast.CompositeLit]bool{}
		for _, d := range f.Decls {
			g, ok := d.(*ast.GenDecl)
			if !ok || g.Tok != token.VAR {
				continue
			}
			for _, s := range g.Specs {
				for _, v := range s.(*ast.ValueSpec).Values {
					if cl, ok := v.(*ast.CompositeLit); ok && isIdent(cl.Type, "listQuery") {
						packageLevel[cl] = true
						for _, elt := range cl.Elts {
							val := elt
							if kv, ok := elt.(*ast.KeyValueExpr); ok {
								val = kv.Value
							}
							if !constantValue(val, consts) {
								report(name, "rule 5", "a listQuery field is not a literal or a constant")
							}
						}
					}
				}
			}
		}

		ast.Inspect(f, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.CompositeLit:
				if isIdent(n.Type, "listQuery") && !packageLevel[n] {
					report(name, "rule 5", "a listQuery is made outside a package-level var")
				}
			case *ast.SelectorExpr:
				if pkg != "store" {
					break
				}
				if x, ok := n.X.(*ast.Ident); ok {
					switch {
					case x.Name == "fmt" && n.Sel.Name != "Errorf":
						report(name, "rule 2", "uses fmt."+n.Sel.Name)
					case x.Name == "strings" && stringBuilders[n.Sel.Name]:
						report(name, "rule 2", "uses strings."+n.Sel.Name)
					case x.Name == "bytes" && (n.Sel.Name == "Buffer" || n.Sel.Name == "Join"):
						report(name, "rule 2", "uses bytes."+n.Sel.Name)
					}
				}
			case *ast.CallExpr:
				sel, ok := n.Fun.(*ast.SelectorExpr)
				if !ok {
					break
				}
				method := sel.Sel.Name
				switch {
				case pkg == "ops" && (runSQL[method] || otherSQL[method]):
					report(name, "rule 1", "ops calls "+method+"; SQL belongs in store")
				case pkg == "store" && otherSQL[method]:
					report(name, "rule 2", "store calls "+method)
				}
			}
			return true
		})

		// Rule 6: a filter's SQL is read nowhere but queryFilter.
		for _, d := range f.Decls {
			if fn, ok := d.(*ast.FuncDecl); ok && isFilterFunc(name, fn, pkg) {
				continue
			}
			ast.Inspect(d, func(n ast.Node) bool {
				if e, ok := n.(ast.Expr); ok {
					if _, ok := isSQLCall(e); ok {
						report(name, "rule 6", "calls SQL() outside "+filterFunc+" in "+filterFile)
					}
				}
				return true
			})
		}

		if pkg != "store" {
			continue
		}
		for _, d := range f.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			if isFilterFunc(name, fn, pkg) {
				problems = append(problems, checkQueryFilter(name, fn, consts)...)
				continue
			}
			if fn.Name.Name == "queryList" {
				problems = append(problems, checkQueryList(name, fn, consts)...)
				continue
			}
			// Rule 3.
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok || !runSQL[sel.Sel.Name] || len(call.Args) < 2 {
					return true
				}
				arg := call.Args[1]
				if lit, ok := arg.(*ast.BasicLit); ok && lit.Kind == token.STRING {
					return true
				}
				if id, ok := arg.(*ast.Ident); ok && consts[id.Name] && !declaredIn(fn, id.Name) {
					return true
				}
				report(name, "rule 3", fn.Name.Name+" passes "+sel.Sel.Name+" SQL that is not a literal or a package-level constant")
				return true
			})
		}
	}
	return problems
}

// checkQueryList applies rule 4 to queryList.
func checkQueryList(name string, fn *ast.FuncDecl, consts map[string]bool) []string {
	var problems []string
	// The listQuery parameter's name.
	param := ""
	for _, field := range fn.Type.Params.List {
		if isIdent(field.Type, "listQuery") && len(field.Names) == 1 {
			param = field.Names[0].Name
		}
	}
	// Each local variable's assignments: allowed only if every one is a
	// string literal or an index into param's sorts map.
	allowed := map[string]bool{}
	disallowed := map[string]bool{}
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		as, ok := n.(*ast.AssignStmt)
		if !ok {
			return true
		}
		for i, lhs := range as.Lhs {
			id, ok := lhs.(*ast.Ident)
			if !ok {
				continue
			}
			var rhs ast.Expr
			switch {
			case len(as.Rhs) == len(as.Lhs):
				rhs = as.Rhs[i]
			case len(as.Rhs) == 1 && i == 0:
				rhs = as.Rhs[0] // v, ok := m[k]
			default:
				continue // the ok of v, ok := m[k]
			}
			if isStringLit(rhs) || isSortsIndex(rhs, param) || isConcatOfAllowed(rhs, param, allowed, consts) {
				allowed[id.Name] = true
			} else {
				disallowed[id.Name] = true
			}
		}
		return true
	})
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		// The SQL it runs is itself an allowed operand.
		if call, ok := n.(*ast.CallExpr); ok {
			if sel, ok := call.Fun.(*ast.SelectorExpr); ok && runSQL[sel.Sel.Name] && len(call.Args) >= 2 &&
				!allowedOperand(call.Args[1], param, allowed, disallowed, consts) {
				problems = append(problems, name+": rule 4: queryList runs SQL that is not built from allowed parts")
			}
			return true
		}
		be, ok := n.(*ast.BinaryExpr)
		if !ok || be.Op != token.ADD {
			return true
		}
		for _, operand := range []ast.Expr{be.X, be.Y} {
			if _, nested := operand.(*ast.BinaryExpr); nested {
				continue // checked on its own visit
			}
			if !allowedOperand(operand, param, allowed, disallowed, consts) {
				problems = append(problems, name+": rule 4: queryList joins something that is not a literal, a field of "+
					"its listQuery, or a column from the sorts map")
			}
		}
		return true
	})
	return problems
}

func allowedOperand(e ast.Expr, param string, allowed, disallowed map[string]bool, consts map[string]bool) bool {
	switch e := e.(type) {
	case *ast.BasicLit:
		return e.Kind == token.STRING
	case *ast.ParenExpr:
		return allowedOperand(e.X, param, allowed, disallowed, consts)
	case *ast.SelectorExpr:
		x, ok := e.X.(*ast.Ident)
		return ok && x.Name == param && param != ""
	case *ast.Ident:
		return consts[e.Name] || (allowed[e.Name] && !disallowed[e.Name])
	}
	return false
}

// isConcatOfAllowed reports whether e is a + of allowed operands, as in
// sql := q.query + " ORDER BY " + column.
func isConcatOfAllowed(e ast.Expr, param string, allowed map[string]bool, consts map[string]bool) bool {
	be, ok := e.(*ast.BinaryExpr)
	if !ok || be.Op != token.ADD {
		return false
	}
	for _, operand := range []ast.Expr{be.X, be.Y} {
		if inner, ok := operand.(*ast.BinaryExpr); ok {
			if !isConcatOfAllowed(inner, param, allowed, consts) {
				return false
			}
			continue
		}
		if !allowedOperand(operand, param, allowed, map[string]bool{}, consts) {
			return false
		}
	}
	return true
}

func isSortsIndex(e ast.Expr, param string) bool {
	ix, ok := e.(*ast.IndexExpr)
	if !ok {
		return false
	}
	sel, ok := ix.X.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "sorts" {
		return false
	}
	x, ok := sel.X.(*ast.Ident)
	return ok && x.Name == param && param != ""
}

func isStringLit(e ast.Expr) bool {
	lit, ok := e.(*ast.BasicLit)
	return ok && lit.Kind == token.STRING
}

func isIdent(e ast.Expr, name string) bool {
	id, ok := e.(*ast.Ident)
	return ok && id.Name == name
}

// constantValue reports whether e is a string literal, a package-level
// constant, or a map literal whose keys and values are string literals or
// constants.
func constantValue(e ast.Expr, consts map[string]bool) bool {
	switch e := e.(type) {
	case *ast.BasicLit:
		return e.Kind == token.STRING
	case *ast.Ident:
		return consts[e.Name]
	case *ast.CompositeLit:
		if _, ok := e.Type.(*ast.MapType); !ok {
			return false
		}
		for _, elt := range e.Elts {
			kv, ok := elt.(*ast.KeyValueExpr)
			if !ok || !constantValue(kv.Key, consts) || !constantValue(kv.Value, consts) {
				return false
			}
		}
		return true
	}
	return false
}

// declaredIn reports whether name is a parameter of fn or declared inside
// its body, shadowing any package-level constant of that name.
func declaredIn(fn *ast.FuncDecl, name string) bool {
	found := false
	for _, field := range fn.Type.Params.List {
		for _, id := range field.Names {
			if id.Name == name {
				found = true
			}
		}
	}
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.AssignStmt:
			if n.Tok == token.DEFINE {
				for _, l := range n.Lhs {
					if isIdent(l, name) {
						found = true
					}
				}
			}
		case *ast.ValueSpec:
			for _, id := range n.Names {
				if id.Name == name {
					found = true
				}
			}
		}
		return true
	})
	return found
}

// TestFilterSequence pins the statements that run a filter: setUpFilter
// runs exactly the six settings, in order, each a constant with the
// expected text, and TaskIDsMatching, through taskIDsMatching with the
// filter's 2-second statement timeout and the server's 3-second deadline,
// opens the savepoint, sets up the filter in it, and runs the filter in
// it, in that order. JIT goes off first, so that no statement after it is
// compiled, and sequential scans second, both inside the savepoint, so
// that rolling back the savepoint restores them with the rest.
func TestFilterSequence(t *testing.T) {
	assert.Equal(t, `SELECT set_config('statement_timeout', $1, true)`, filterTimeoutSQL)
	assert.Equal(t, 2*time.Second, filterStatementTimeout)
	assert.Equal(t, 3*time.Second, filterQueryTimeout)
	assert.Equal(t, `SELECT set_config('TimeZone', $1, true)`, filterTimezoneSQL)
	assert.Equal(t, `SET LOCAL search_path = pg_catalog, pg_temp`, filterSearchPathSQL)
	assert.Equal(t, `SET LOCAL jit = off`, filterJITSQL)
	assert.Equal(t, `SET LOCAL enable_seqscan = off`, filterSeqScanSQL)
	assert.Equal(t, `SET LOCAL ROLE gray_filter`, filterRoleSQL)
	// The query around the filter: Postgres stops at one more match than
	// may match, so a filter that matches too many costs no more than
	// reading that many, and the count read back tells the limit from more.
	assert.Equal(t, "SELECT id FROM api.tasks WHERE (", filterSelectSQL)
	assert.Equal(t, "\n) LIMIT 50001", filterEndSQL)
	assert.Equal(t, 50_000, MaxFilterMatches)

	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "filterquery.go", nil, 0)
	require.NoError(t, err)
	funcs := map[string]*ast.FuncDecl{}
	for _, d := range f.Decls {
		if fd, ok := d.(*ast.FuncDecl); ok {
			funcs[fd.Name.Name] = fd
		}
	}
	// calls lists, in source order, the calls in fn's body: the method or
	// function name, and its arguments printed as identifiers where they
	// are.
	type call struct {
		name string
		args []string
	}
	calls := func(fn *ast.FuncDecl) []call {
		var out []call
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			ce, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			c := call{}
			switch fun := ce.Fun.(type) {
			case *ast.Ident:
				c.name = fun.Name
			case *ast.SelectorExpr:
				c.name = fun.Sel.Name
			}
			for _, a := range ce.Args {
				if id, ok := a.(*ast.Ident); ok {
					c.args = append(c.args, id.Name)
				} else {
					c.args = append(c.args, "")
				}
			}
			out = append(out, c)
			return true
		})
		return out
	}

	setUp := funcs["setUpFilter"]
	require.NotNil(t, setUp)
	var execs []string
	for _, c := range calls(setUp) {
		if c.name == "Exec" {
			require.GreaterOrEqual(t, len(c.args), 2)
			execs = append(execs, c.args[1])
		}
	}
	assert.Equal(t, []string{"filterJITSQL", "filterSeqScanSQL", "filterTimeoutSQL", "filterTimezoneSQL",
		"filterSearchPathSQL", "filterRoleSQL"}, execs)

	exported := funcs["TaskIDsMatching"]
	require.NotNil(t, exported)
	inner := calls(exported)
	require.Len(t, inner, 1)
	assert.Equal(t, call{name: "taskIDsMatching", args: []string{"ctx", "tx", "expr", "timezone", "filterStatementTimeout", "filterQueryTimeout"}}, inner[0])

	run := funcs["taskIDsMatching"]
	require.NotNil(t, run)
	var order []string
	for _, c := range calls(run) {
		switch c.name {
		case "Begin", "setUpFilter", "queryFilter":
			order = append(order, c.name)
			if c.name != "Begin" {
				require.GreaterOrEqual(t, len(c.args), 2)
				assert.Equal(t, "sp", c.args[1], "%s runs in the filter's savepoint", c.name)
			}
		}
	}
	assert.Equal(t, []string{"Begin", "setUpFilter", "queryFilter"}, order)
}
