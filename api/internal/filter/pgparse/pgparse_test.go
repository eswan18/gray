package pgparse_test

import (
	"errors"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	pg "github.com/pganalyze/pg_query_go/v6"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/filter/pgparse"
)

// This test comes first so that, run alone or with the others, it is the
// first use of the package in its binary, which parses the template
// statement once (go test -race checks the sharing).
func TestConcurrentFirstUse(t *testing.T) {
	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := range errs {
		wg.Go(func() {
			n, err := pgparse.ParseWhere("priority = " + strconv.Itoa(i))
			if err == nil {
				_, err = pgparse.Deparse(n)
			}
			errs[i] = err
		})
	}
	wg.Wait()
	for _, err := range errs {
		require.NoError(t, err)
	}
}

// rebuild parses expr, deparses it, and checks that the result parses again
// and deparses to the same text.
func rebuild(t *testing.T, expr string) string {
	t.Helper()
	n, err := pgparse.ParseWhere(expr)
	require.NoError(t, err, expr)
	out, err := pgparse.Deparse(n)
	require.NoError(t, err, expr)
	again, err := pgparse.ParseWhere(out)
	require.NoError(t, err, "%q was rebuilt as %q", expr, out)
	out2, err := pgparse.Deparse(again)
	require.NoError(t, err, out)
	assert.Equal(t, out, out2, "rebuilding %q is not stable", expr)
	return out
}

func TestParseWhereAcceptsOneExpression(t *testing.T) {
	for _, expr := range []string{
		`due_date < CURRENT_DATE + 7`,
		`'urgent' = ANY(labels)`,
		`title ILIKE '%tax%' AND NOT is_overdue`,
		`CASE WHEN priority = 1 THEN true ELSE false END`,
	} {
		t.Run(expr, func(t *testing.T) { rebuild(t, expr) })
	}
}

// Every construct the filter allowlist names survives the parser and the
// deparser, so the grammar the library embeds accepts all of them.
func TestDeparseRebuildsAllowlistedSyntax(t *testing.T) {
	for _, expr := range []string{
		`due_date IS NULL OR due_date IS NOT NULL`,
		`is_overdue IS TRUE OR is_overdue IS NOT FALSE`,
		`is_overdue IS NOT TRUE AND is_overdue IS FALSE`,
		`COALESCE(priority, 4) <= 2`,
		`NULLIF(title, '') IS NULL`,
		`GREATEST(priority, 1) = LEAST(priority, 4)`,
		`priority IN (1, 2) AND priority NOT IN (3, 4)`,
		`priority BETWEEN 1 AND 3 OR priority NOT BETWEEN 2 AND 4`,
		`project IS DISTINCT FROM 'Inbox' OR project IS NOT DISTINCT FROM NULL`,
		`labels @> ARRAY['a', 'b'] AND labels <@ ARRAY['a'] AND labels && ARRAY['x']`,
		`labels[1] = 'a'`,
		`(ARRAY['a', 'b'])[1] = 'a'`,
		`'a' = ALL(labels)`,
		`priority * 2 + 1 - 3 / 1 % 2 > 0`,
		`title || 'x' = 'yx'`,
		`title LIKE 'a%' OR title NOT LIKE 'b%' OR title ILIKE 'c%' OR title NOT ILIKE 'd%'`,
		`title ~ '^a' OR title ~* '^b' OR title !~ '^c' OR title !~* '^d'`,
		`due_date::date = CURRENT_DATE`,
		`CAST(due_time AS time) < LOCALTIME`,
		`created_at::timestamp < LOCALTIMESTAMP`,
		`created_at::timestamptz < CURRENT_TIMESTAMP`,
		`'1 day'::interval < interval '2 days'`,
		`priority::text = '1'`,
		`priority::integer = priority::bigint`,
		`priority::numeric > 0.5`,
		`'yes'::boolean`,
		`'{a}'::text[] = labels`,
		`due_time > CURRENT_TIME`,
		`now() > created_at`,
		`date_trunc('week', due_date) = date_trunc('week', now())`,
		`date_part('dow', due_date) = 1`,
		`extract(year FROM due_date) = 2026`,
		`age(due_date) < interval '7 days'`,
		`make_date(2026, 1, 1) < due_date`,
		`make_interval(days => 3) > interval '1 day'`,
		`to_char(due_date, 'YYYY') = '2026'`,
		`lower(title) = upper(title)`,
		`length(title) > char_length(title)`,
		`trim(title) = btrim(title)`,
		`ltrim(title) = rtrim(title)`,
		`trim(both 'x' FROM title) = ''`,
		`substring(title FROM 1 FOR 3) = substr(title, 1, 3)`,
		`left(title, 1) = right(title, 1)`,
		`position('a' IN title) > strpos(title, 'b')`,
		`concat(title, 'x') <> ''`,
		`starts_with(title, 'a')`,
		`abs(priority) = round(1.5)`,
		`ceil(1.2) = floor(2.2)`,
		`array_length(labels, 1) = cardinality(labels)`,
		`array_position(labels, 'a') = 1`,
		`-1 < priority AND 1.5e3 > 0`,
		`E'a\nb' <> title`,
		`$$it's$$ = title`,
		`NOT (priority = 1 AND is_overdue) OR NULL IS NULL`,
		`CASE priority WHEN 1 THEN true END`,
	} {
		t.Run(expr, func(t *testing.T) { rebuild(t, expr) })
	}
}

// requireSyntaxError checks that err is a *pgparse.SyntaxError.
func requireSyntaxError(t *testing.T, err error, msgAndArgs ...any) *pgparse.SyntaxError {
	t.Helper()
	require.Error(t, err, msgAndArgs...)
	var se *pgparse.SyntaxError
	require.True(t, errors.As(err, &se), "want a *SyntaxError, got %T: %v", err, err)
	return se
}

func TestParseWhereRejectsSecondStatement(t *testing.T) {
	for _, expr := range []string{
		`true; DROP TABLE x`,
		`true); DROP TABLE x; SELECT (1`,
		`true); SELECT (1`,
		`true); (SELECT 1`,
	} {
		t.Run(expr, func(t *testing.T) {
			_, err := pgparse.ParseWhere(expr)
			requireSyntaxError(t, err, expr)
		})
	}
}

func TestParseWhereRejectsExtraClauses(t *testing.T) {
	for _, expr := range []string{
		`true ORDER BY 1`,
		`true LIMIT 1`,
		`true UNION SELECT 1`,
		`true FOR UPDATE`,
		`true GROUP BY 1`,
		// The same clauses, closing the parenthesis that wraps the input.
		`true) ORDER BY (1`,
		`true) LIMIT (1`,
		`true) OFFSET (1`,
		`true) GROUP BY (1`,
		`true) GROUP BY (`,
		`true) HAVING (true`,
		`true) WINDOW w AS (`,
		`true) UNION SELECT (1`,
		`true) UNION (SELECT 1`,
		`true) INTERSECT SELECT (1`,
		`true) EXCEPT SELECT (1`,
		`true) FOR UPDATE LIMIT (1`,
	} {
		t.Run(expr, func(t *testing.T) {
			_, err := pgparse.ParseWhere(expr)
			requireSyntaxError(t, err, expr)
		})
	}

	// Closing the wrapping parenthesis and opening another leaves one
	// expression, which is accepted.
	assert.Equal(t, "true OR true", rebuild(t, `true) OR (true`))
}

func TestParseWhereCommentCannotEscape(t *testing.T) {
	for _, expr := range []string{
		"true -- ",
		"true /* ",
		"true -- ) OR (false",
		"true /* ) OR (false */",
		"true --\n) ORDER BY (1",
		"true /* */) LIMIT (1",
	} {
		t.Run(expr, func(t *testing.T) {
			n, err := pgparse.ParseWhere(expr)
			if err != nil {
				requireSyntaxError(t, err, expr)
				return
			}
			out, err := pgparse.Deparse(n)
			require.NoError(t, err)
			assert.Equal(t, "true", out)
		})
	}
}

func TestParseWhereSyntaxErrorHasPosition(t *testing.T) {
	for _, tc := range []struct {
		expr     string
		message  string
		position int
	}{
		{`due_date <`, "syntax error at end of input", 11},
		{`due_date < AND x`, "syntax error", 12},
		// Positions count characters, not bytes.
		{`'é€' = x AND AND y`, "syntax error", 14},
		// The message does not quote the input after the error, nor the
		// text that wraps it.
		{`title = 'abc`, "unterminated quoted string", 9},
		{`true /* `, "unterminated /* comment", 6},
		{`(true`, "syntax error at end of input", 6},
	} {
		t.Run(tc.expr, func(t *testing.T) {
			_, err := pgparse.ParseWhere(tc.expr)
			se := requireSyntaxError(t, err, tc.expr)
			assert.Equal(t, tc.message, se.Message)
			assert.Equal(t, tc.position, se.Position)
		})
	}
}

func TestParseWhereEmpty(t *testing.T) {
	for _, expr := range []string{"", "   "} {
		_, err := pgparse.ParseWhere(expr)
		se := requireSyntaxError(t, err, "%q", expr)
		assert.Equal(t, len(expr)+1, se.Position, "%q", expr)
	}
}

// The parser reads a C string, which would end at a NUL byte and silently
// drop the rest of the input.
func TestParseWhereRejectsNUL(t *testing.T) {
	_, err := pgparse.ParseWhere("true)\x00 AND (false")
	se := requireSyntaxError(t, err)
	assert.Equal(t, 6, se.Position)
}

func TestParseWhereRejectsInvalidUTF8(t *testing.T) {
	_, err := pgparse.ParseWhere("title = '\xff'")
	se := requireSyntaxError(t, err)
	assert.Equal(t, 10, se.Position)
}

// Deparse works from the tree alone: comments, case and spacing in the
// input do not reach its output.
func TestDeparseUsesOnlyTheTree(t *testing.T) {
	assert.Equal(t, "true AND false", rebuild(t, "TRUE /* note */ AND\n\tfalse -- trailing"))
}

// Deparse strips a fixed prefix from the deparsed statement. Input that
// contains the same text must not confuse it.
func TestDeparsePrefixCannotBeConfused(t *testing.T) {
	for _, expr := range []string{
		`title = 'SELECT 1 WHERE '`,
		`"SELECT 1 WHERE " = title`,
		`'SELECT 1 WHERE (' = title AND 'x' <> ') OR (true'`,
	} {
		t.Run(expr, func(t *testing.T) {
			assert.Equal(t, expr, rebuild(t, expr))
		})
	}
}

// Deparse refuses a tree whose SQL would parse back to a different tree.
// No parse produces this tree: the parser folds "-(-1)" to the constant 1.
func TestDeparseRefusesTreeItCannotRebuild(t *testing.T) {
	n := &pg.Node{Node: &pg.Node_AExpr{AExpr: &pg.A_Expr{
		Kind:  pg.A_Expr_Kind_AEXPR_OP,
		Name:  []*pg.Node{{Node: &pg.Node_String_{String_: &pg.String{Sval: "-"}}}},
		Rexpr: &pg.Node{Node: &pg.Node_AConst{AConst: &pg.A_Const{Val: &pg.A_Const_Ival{Ival: &pg.Integer{Ival: -1}}}}},
	}}}
	_, err := pgparse.Deparse(n)
	require.ErrorIs(t, err, pgparse.ErrCannotRebuild)
	assert.ErrorContains(t, err, "parses to a different expression")
}

// The deparser prints the cast 't'::boolean as true, which means the same
// but parses to a different tree, so Deparse refuses it. If a later
// version of the library keeps the cast, move this to the accepted ones.
func TestDeparseRefusesRewrittenExpression(t *testing.T) {
	n, err := pgparse.ParseWhere(`'t'::boolean`)
	require.NoError(t, err)
	_, err = pgparse.Deparse(n)
	require.ErrorIs(t, err, pgparse.ErrCannotRebuild)
	assert.ErrorContains(t, err, "parses to a different expression")
	var se *pgparse.SyntaxError
	assert.False(t, errors.As(err, &se), "a Deparse failure is not the input's syntax error")
}

func TestDeparseNil(t *testing.T) {
	_, err := pgparse.Deparse(nil)
	require.Error(t, err)
	_, err = pgparse.Deparse(&pgparse.Node{})
	require.Error(t, err)
}

type visited struct {
	kind  string
	depth int
}

// walkAll returns every node Walk visits under the parse of expr.
func walkAll(t *testing.T, expr string) []visited {
	t.Helper()
	n, err := pgparse.ParseWhere(expr)
	require.NoError(t, err, expr)
	var got []visited
	require.NoError(t, pgparse.Walk(n, func(n *pgparse.Node, depth int) error {
		got = append(got, visited{pgparse.Kind(n), depth})
		return nil
	}))
	return got
}

func kinds(vs []visited) []string {
	var ks []string
	for _, v := range vs {
		ks = append(ks, v.kind)
	}
	return ks
}

// Walk visits each node before its children, children in field order.
func TestWalkVisitsEveryNodeInOrder(t *testing.T) {
	assert.Equal(t, []visited{
		{"BoolExpr", 1},
		{"A_Expr", 2},
		{"String", 3}, // the operator's name
		{"FuncCall", 3},
		{"String", 4}, // the function's name
		{"ColumnRef", 4},
		{"String", 5}, // the column's name
		{"A_Const", 3},
		{"BoolExpr", 2},
		{"ColumnRef", 3},
		{"String", 4},
	}, walkAll(t, `lower(title) = 'a' AND NOT is_overdue`))
}

// Walk reaches the nodes held by messages that are not nodes themselves,
// such as a cast's type name and a function's window, and the nodes of a
// subquery, so a check that refuses unknown kinds sees all of them.
func TestWalkReachesEveryNode(t *testing.T) {
	// The type's name, pg_catalog.numeric, and its modifiers 10 and 2 sit
	// in TypeCast's TypeName.
	assert.Equal(t, []string{
		"A_Expr", "String",
		"TypeCast", "ColumnRef", "String", "String", "String", "A_Const", "A_Const",
		"A_Const",
	}, kinds(walkAll(t, `x::numeric(10, 2) > 0`)))
	// The partition column sits in FuncCall's WindowDef.
	assert.Contains(t, walkAll(t, `count(*) OVER (PARTITION BY project) > 1`), visited{"ColumnRef", 3})
	assert.Subset(t, kinds(walkAll(t, `EXISTS (SELECT 1 FROM gray.tasks)`)),
		[]string{"SubLink", "SelectStmt", "ResTarget", "RangeVar"})
}

func TestWalkStopsAtFirstError(t *testing.T) {
	n, err := pgparse.ParseWhere(`a = 1 AND b = 2`)
	require.NoError(t, err)
	stop := errors.New("stop")
	calls := 0
	err = pgparse.Walk(n, func(*pgparse.Node, int) error {
		calls++
		if calls == 3 {
			return stop
		}
		return nil
	})
	require.ErrorIs(t, err, stop)
	assert.Equal(t, 3, calls)
}

func TestKind(t *testing.T) {
	n, err := pgparse.ParseWhere(`priority = 1`)
	require.NoError(t, err)
	assert.Equal(t, "A_Expr", pgparse.Kind(n))
	assert.Empty(t, pgparse.Kind(nil))
	assert.Empty(t, pgparse.Kind(&pgparse.Node{}))
	require.NoError(t, pgparse.Walk(nil, func(*pgparse.Node, int) error {
		t.Error("Walk visited a nil tree")
		return nil
	}))
}

// Only pgparse may import the parser library; everything else uses
// pgparse.Node, Walk and Kind.
func TestLibraryImportedOnlyHere(t *testing.T) {
	// go test runs a test in its package's directory.
	here, err := filepath.Abs(".")
	require.NoError(t, err)
	root := filepath.Join(here, "..", "..", "..")
	goMod, err := os.ReadFile(filepath.Join(root, "go.mod"))
	require.NoError(t, err, "run this test with go test")
	require.Contains(t, string(goMod), "module github.com/eswan18/gray/api\n", "run this test with go test")
	fset := token.NewFileSet()
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path == here {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, imp := range f.Imports {
			p, _ := strconv.Unquote(imp.Path.Value)
			if strings.HasPrefix(p, "github.com/pganalyze/") {
				t.Errorf("%s imports %s; use pgparse instead", path, p)
			}
		}
		return nil
	})
	require.NoError(t, err)
}
