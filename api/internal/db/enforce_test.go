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
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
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

// The pool's size is always set explicitly: DefaultMaxConns from Open,
// whatever the connection string says, and the configured size from
// OpenWith. pgxpool's own default depends on the machine's CPUs, which
// would make the room left beside the filters vary from host to host.
func TestOpenSetsMaxConnsExplicitly(t *testing.T) {
	const url = "postgres://gray_app:pw@127.0.0.1:1/gray?sslmode=disable"
	p, err := Open(context.Background(), url)
	require.NoError(t, err)
	defer p.Close()
	assert.Equal(t, int32(12), p.pool.Config().MaxConns)
	assert.Equal(t, int32(DefaultMaxConns), p.pool.Config().MaxConns)

	p2, err := Open(context.Background(), url+"&pool_max_conns=2")
	require.NoError(t, err)
	defer p2.Close()
	assert.Equal(t, int32(DefaultMaxConns), p2.pool.Config().MaxConns, "the URL does not choose the size")

	p3, err := OpenWith(context.Background(), url+"&pool_max_conns=2", Options{MaxConns: 20})
	require.NoError(t, err)
	defer p3.Close()
	assert.Equal(t, int32(20), p3.pool.Config().MaxConns)
	assert.Equal(t, pgx.QueryExecModeExec, p3.pool.Config().ConnConfig.DefaultQueryExecMode)

	for _, n := range []int{-1, 1 << 31} {
		_, err := OpenWith(context.Background(), url, Options{MaxConns: n})
		require.Error(t, err, "MaxConns %d", n)
		assert.NotContains(t, err.Error(), "pw@")
	}
}

// The pool closes a connection once it has been idle for 4 minutes and
// keeps no minimum, so an idle server holds nothing open past the 5
// minutes after which the database platform suspends an idle compute.
// The connection string cannot change either. The ping on acquiring a
// connection idle for over a second stays pgxpool's own (no ShouldPing
// set), so a connection the platform closed meanwhile is replaced rather
// than used.
func TestOpenDropsIdleConnectionsBeforeTheDatabaseSuspends(t *testing.T) {
	const url = "postgres://gray_app:pw@127.0.0.1:1/gray?sslmode=disable"
	for _, u := range []string{url, url + "&pool_max_conn_idle_time=1h&pool_min_conns=3&pool_min_idle_conns=2"} {
		p, err := Open(context.Background(), u)
		require.NoError(t, err)
		cfg := p.pool.Config()
		assert.Equal(t, 4*time.Minute, cfg.MaxConnIdleTime, u)
		assert.Equal(t, maxConnIdleTime, cfg.MaxConnIdleTime, u)
		assert.Equal(t, int32(0), cfg.MinConns, "%s: a minimum would reopen connections at idle", u)
		assert.Equal(t, int32(0), cfg.MinIdleConns, "%s: a minimum would reopen connections at idle", u)
		assert.Nil(t, cfg.ShouldPing, "%s: pgxpool's own ping on acquire, of a connection idle over 1 s", u)
		p.Close()
	}
}

// A connection may take 8 s to open when the connection string sets no
// connect_timeout, long enough for the database platform to wake a
// suspended compute, which production has seen take over 5 s, and as long
// as auth's lookup of a Gray user, which opens the first connection after a
// quiet spell. A connect_timeout in the connection string is kept: the
// tests use it.
func TestOpenGivesAConnectionTimeForTheDatabaseToWake(t *testing.T) {
	const url = "postgres://gray_app:pw@127.0.0.1:1/gray?sslmode=disable"
	p, err := Open(context.Background(), url)
	require.NoError(t, err)
	defer p.Close()
	assert.Equal(t, 8*time.Second, p.pool.Config().ConnConfig.ConnectTimeout)
	assert.Equal(t, connectTimeout, p.pool.Config().ConnConfig.ConnectTimeout)

	p2, err := Open(context.Background(), url+"&connect_timeout=2")
	require.NoError(t, err)
	defer p2.Close()
	assert.Equal(t, 2*time.Second, p2.pool.Config().ConnConfig.ConnectTimeout)
}

// A cancelled or expired context makes the pool ask Postgres to cancel the
// statement, instead of only giving up on the socket and leaving the backend
// to run the statement to its end; and the socket is given up too, a little
// later, in case the cancel request is lost.
func TestOpenCancelsStatementsWhenTheContextEnds(t *testing.T) {
	p, err := Open(context.Background(), "postgres://gray_app:pw@127.0.0.1:1/gray?sslmode=disable")
	require.NoError(t, err)
	defer p.Close()
	build := p.pool.Config().ConnConfig.BuildContextWatcherHandler
	require.NotNil(t, build)
	h, ok := build(&pgconn.PgConn{}).(*pgconn.CancelRequestContextWatcherHandler)
	require.True(t, ok, "the handler is %T", build(&pgconn.PgConn{}))
	assert.Zero(t, h.CancelRequestDelay, "the cancel request is sent at once")
	assert.Equal(t, cancelDeadlineDelay, h.DeadlineDelay)
	assert.Greater(t, h.DeadlineDelay, time.Second)
}

// TestFirstStatement pins the statement that starts every transaction, and
// that begin sends it first, before fn runs: it sets the current user,
// the current account and whether it is an owner's, resets the role, bounds every statement and every lock wait, and turns
// JIT and sequential scans off, each for the transaction only
// (set_config's third argument true; never a session setting, which would
// outlive the transaction on a pooled connection).
func TestFirstStatement(t *testing.T) {
	assert.Equal(t, "SELECT set_config('app.current_user_id', $1, true), "+
		"set_config('app.current_account', $2, true), set_config('app.account_owner', $3, true), "+
		"set_config('role', 'none', true), "+
		"set_config('statement_timeout', '9s', true), set_config('lock_timeout', '5s', true), "+
		"set_config('jit', 'off', true), set_config('enable_seqscan', 'off', true)", firstStatement)

	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "db.go", nil, 0)
	require.NoError(t, err)
	var begin *ast.FuncDecl
	for _, d := range f.Decls {
		if fd, ok := d.(*ast.FuncDecl); ok && fd.Name.Name == "begin" {
			begin = fd
		}
	}
	require.NotNil(t, begin)
	// The calls on tx, in source order, outside the deferred rollback.
	var calls []string
	ast.Inspect(begin.Body, func(n ast.Node) bool {
		if _, ok := n.(*ast.DeferStmt); ok {
			return false
		}
		ce, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := ce.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if x, ok := sel.X.(*ast.Ident); ok && x.Name == "tx" {
			var args []string
			for _, a := range ce.Args {
				switch a := a.(type) {
				case *ast.Ident:
					args = append(args, a.Name)
				case *ast.SelectorExpr:
					if x, ok := a.X.(*ast.Ident); ok {
						args = append(args, x.Name+"."+a.Sel.Name)
					}
				}
			}
			calls = append(calls, sel.Sel.Name+"("+strings.Join(args, ", ")+")")
		}
		return true
	})
	require.NotEmpty(t, calls)
	assert.Equal(t, "Exec(ctx, firstStatement, as.user, as.account, as.owner)", calls[0], "begin's first statement")
}

// The type system keeps every query inside WithUser, WithNobody,
// WithAccount or WithOwner outside this package: Pool's only field is
// unexported, and its only methods are these, of which Stats and
// Transactions return only counts. Adding a method or an
// exported field fails here.
func TestPoolExposesNoWayToQuery(t *testing.T) {
	typ := reflect.TypeFor[*Pool]()
	var methods []string
	for i := range typ.NumMethod() {
		methods = append(methods, typ.Method(i).Name)
	}
	assert.Equal(t, []string{"Close", "Ping", "Stats", "Transactions", "WithAccount", "WithNobody", "WithOwner", "WithUser"},
		methods)

	st := typ.Elem()
	for i := range st.NumField() {
		assert.False(t, st.Field(i).IsExported(), "Pool.%s is exported", st.Field(i).Name)
	}
}

// Inside this package, the only use of the pgx pool that can start work on
// it, other than Ping and Close, is the BeginTx in begin, which WithUser,
// WithNobody, WithAccount and WithOwner share; Stats only reads its counts. Every x.pool in the
// package's code must be the receiver of one of those four calls, in that
// function, so the field cannot be aliased or passed on either.
func TestOnlyBeginTouchesThePool(t *testing.T) {
	fset := token.NewFileSet()
	files, err := filepath.Glob("*.go")
	require.NoError(t, err)

	allowed := map[string]string{"BeginTx": "begin", "Ping": "Ping", "Close": "Close", "Stat": "Stats"}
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

// Outside package db, no non-test code in the module may reach the
// database except through WithUser, WithNobody, WithAccount and WithOwner.
// This is a syntactic scan of every non-test .go file under api/, except
// internal/db and internal/testdb (test support). It fails on:
//
//   - importing github.com/jackc/pgx/v5/pgxpool, database/sql or
//     github.com/jackc/pgx/v5/stdlib (internal/migrate may import the last
//     two: it is the owner-only migrate command, which golang-migrate drives
//     through database/sql, and never runs as gray_app);
//   - pgx.Connect, pgx.ConnectConfig, pgx.ConnectWithOptions, pgconn.Connect,
//     pgconn.ConnectConfig, pgconn.ConnectWithOptions: a connection of its
//     own;
//   - any call x.Conn() with no arguments, which on a pgx.Tx gives the
//     connection itself, to be kept past the callback;
//   - any call x.Prepare(...), a named prepared statement, which a
//     transaction-mode pooler cannot keep;
//   - any mention of pgx.QueryExecMode..., which, passed as a query's first
//     argument, would override the exec mode Open sets.
//
// It reads names, not types, so it does not catch the same things reached
// another way: a method value (f := tx.Conn) or an interface that renames
// them, reflection, an import under a dot or a name shadowed by a local
// variable, or another driver. It can also flag an unrelated method that
// happens to be called Conn or Prepare; rename that one.
func TestNoOtherPackageReachesTheDatabase(t *testing.T) {
	root := filepath.Join("..", "..")
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if rel == "internal/db" || rel == "internal/testdb" || d.Name() == "testdata" ||
				(rel != "." && strings.HasPrefix(d.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Errorf("%s: %v", rel, err)
			return nil
		}
		for _, problem := range databaseReaches(f, strings.HasPrefix(rel, "internal/migrate/")) {
			t.Errorf("%s: %s; only internal/db may reach the database", fset.Position(problem.pos), problem.what)
		}
		return nil
	})
	require.NoError(t, err)
}

type reach struct {
	pos  token.Pos
	what string
}

// databaseReaches lists what TestNoOtherPackageReachesTheDatabase refuses in
// f. sqlAllowed lets database/sql and pgx's stdlib through.
func databaseReaches(f *ast.File, sqlAllowed bool) []reach {
	var found []reach
	// The local names of the pgx and pgconn imports.
	locals := map[string]string{}
	for _, imp := range f.Imports {
		path, _ := strconv.Unquote(imp.Path.Value)
		switch path {
		case "github.com/jackc/pgx/v5/pgxpool":
			found = append(found, reach{imp.Pos(), "imports pgxpool"})
		case "database/sql", "github.com/jackc/pgx/v5/stdlib":
			if !sqlAllowed {
				found = append(found, reach{imp.Pos(), "imports " + path})
			}
		case "github.com/jackc/pgx/v5", "github.com/jackc/pgx/v5/pgconn":
			local := filepath.Base(path)
			if path == "github.com/jackc/pgx/v5" {
				local = "pgx"
			}
			if imp.Name != nil {
				local = imp.Name.Name
			}
			locals[local] = filepath.Base(strings.TrimSuffix(path, "/v5"))
		}
	}
	ast.Inspect(f, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.SelectorExpr:
			pkg, ok := n.X.(*ast.Ident)
			if !ok {
				return true
			}
			switch locals[pkg.Name] {
			case "pgx":
				if connects(n.Sel.Name) || strings.HasPrefix(n.Sel.Name, "QueryExecMode") {
					found = append(found, reach{n.Pos(), "uses pgx." + n.Sel.Name})
				}
			case "pgconn":
				if connects(n.Sel.Name) {
					found = append(found, reach{n.Pos(), "uses pgconn." + n.Sel.Name})
				}
			}
		case *ast.CallExpr:
			sel, ok := n.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if (sel.Sel.Name == "Conn" && len(n.Args) == 0) || sel.Sel.Name == "Prepare" {
				found = append(found, reach{n.Pos(), "calls ." + sel.Sel.Name + "()"})
			}
		}
		return true
	})
	return found
}

// connects reports whether name is one of pgx's or pgconn's functions that
// open a connection.
func connects(name string) bool {
	switch name {
	case "Connect", "ConnectConfig", "ConnectWithOptions":
		return true
	}
	return false
}

// The scan finds what it says it finds.
func TestDatabaseReaches(t *testing.T) {
	const src = `package p

import (
	"database/sql"
	pg "github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib"
)

func f(tx pg.Tx) {
	_, _ = pg.Connect(nil, "")
	_, _ = pg.ConnectConfig(nil, nil)
	_, _ = pgconn.Connect(nil, "")
	_, _ = pg.ConnectWithOptions(nil, "", pg.ParseConfigOptions{})
	_, _ = pgconn.ConnectWithOptions(nil, "", pgconn.ParseConfigOptions{})
	_ = tx.Conn()
	_, _ = tx.Prepare(nil, "s", "SELECT 1")
	_, _ = tx.Exec(nil, "SELECT 1", pg.QueryExecModeSimpleProtocol)
	var _ *pgxpool.Pool
	var _ *sql.DB
	_ = tx.Conn // a method value: not caught
}
`
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "p.go", src, parser.SkipObjectResolution)
	require.NoError(t, err)
	var got []string
	for _, r := range databaseReaches(f, false) {
		got = append(got, r.what)
	}
	assert.ElementsMatch(t, []string{
		"imports database/sql", "imports pgxpool", "imports github.com/jackc/pgx/v5/stdlib",
		"uses pgx.Connect", "uses pgx.ConnectConfig", "uses pgconn.Connect",
		"uses pgx.ConnectWithOptions", "uses pgconn.ConnectWithOptions",
		"calls .Conn()", "calls .Prepare()", "uses pgx.QueryExecModeSimpleProtocol",
	}, got)

	got = nil
	for _, r := range databaseReaches(f, true) {
		got = append(got, r.what)
	}
	assert.NotContains(t, got, "imports database/sql")
	assert.NotContains(t, got, "imports github.com/jackc/pgx/v5/stdlib")
}
