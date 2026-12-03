package store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/db"
	"github.com/eswan18/gray/api/internal/filter"
	"github.com/eswan18/gray/api/internal/filter/filtertest"
	"github.com/eswan18/gray/api/internal/testdb"
)

// These tests measure, against a migrated database, what the filter
// package's static bounds cannot see: JIT compilation, the plan of the
// view's computed columns, and the cost model's nestings on a task at the
// server's limits. Each runs filters through setUpFilter, the server's own
// statements, so that they get the plan a filter gets.

// worstTask is a database whose one user has one task at the server's
// limits, in the characters that cost most: a 500-character title and a
// 20,000-character description of ΐ, which upper case maps to three
// characters, and 50 labels of 100 characters. The tables have no
// statistics, as on a new database, which gives the labels' subquery its
// slowest plan.
func worstTask(t *testing.T) (*testdb.DB, *db.Pool, uuid.UUID) {
	t.Helper()
	tdb := testdb.Fresh(t)
	ctx := context.Background()
	pool, err := db.Open(ctx, tdb.AppURL)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	user := tdb.NewUser(t, "UTC")
	project := tdb.PersonalProject(t, user)
	var task uuid.UUID
	require.NoError(t, tdb.Owner.QueryRow(ctx, `
		INSERT INTO gray.tasks (project_id, title, description, overdue_mode, created_by, priority, due_date, due_time)
		VALUES ($1, repeat('ΐ', 500), repeat('ΐ', 20000), 'stay', $2, 1, CURRENT_DATE, '09:00')
		RETURNING id`, project, user).Scan(&task))
	_, err = tdb.Owner.Exec(ctx, `
		WITH l AS (
			INSERT INTO gray.labels (project_id, name)
			SELECT $1, repeat('ΐ', 97) || lpad(j::text, 3, '0') FROM generate_series(1, 50) j
			RETURNING id)
		INSERT INTO gray.task_labels (task_id, label_id, project_id) SELECT $2, id, $1 FROM l`, project, task)
	require.NoError(t, err)
	return tdb, pool, user
}

// forceJIT makes the transaction compile every plan with JIT, at every
// level of optimisation, so that only the filter's own setting keeps it
// off.
func forceJIT(t *testing.T, ctx context.Context, tx pgx.Tx) {
	t.Helper()
	for _, s := range []string{`SET LOCAL jit = on`, `SET LOCAL jit_above_cost = 0`,
		`SET LOCAL jit_inline_above_cost = 0`, `SET LOCAL jit_optimize_above_cost = 0`} {
		_, err := tx.Exec(ctx, s)
		require.NoError(t, err, s)
	}
}

// explained is a filter's EXPLAIN (ANALYZE, MEMORY, FORMAT JSON).
type explained struct {
	PlanningMS, ExecutionMS float64
	PlanningMemoryKB        float64
	JIT                     bool
}

// explainFilter explains expr as the server runs it: in a savepoint,
// after setUpFilter, with the server's own text around it. It returns the
// EXPLAIN output, read by explainJSON, planRoot or as text.
func explainFilter(t *testing.T, ctx context.Context, tx pgx.Tx, options string, expr filter.Expr) string {
	t.Helper()
	return explainFilterWith(t, ctx, tx, options, expr)
}

// explainFilterWith is explainFilter with settings run after setUpFilter,
// in the filter's savepoint, as the filter's role.
func explainFilterWith(t *testing.T, ctx context.Context, tx pgx.Tx, options string, expr filter.Expr, settings ...string) string {
	t.Helper()
	sp, err := tx.Begin(ctx)
	require.NoError(t, err)
	defer func() { require.NoError(t, sp.Rollback(ctx)) }()
	require.NoError(t, setUpFilter(ctx, sp, "UTC", filterStatementTimeout))
	for _, s := range settings {
		_, err := sp.Exec(ctx, s)
		require.NoError(t, err, s)
	}
	rows, err := sp.Query(ctx, "EXPLAIN ("+options+") "+filterSelectSQL+expr.SQL()+filterEndSQL)
	require.NoError(t, err)
	var lines []string
	for rows.Next() {
		var line string
		require.NoError(t, rows.Scan(&line))
		lines = append(lines, line)
	}
	require.NoError(t, rows.Err())
	return strings.Join(lines, "\n")
}

func explainJSON(t *testing.T, ctx context.Context, tx pgx.Tx, expr filter.Expr) explained {
	t.Helper()
	var out []map[string]any
	require.NoError(t, json.Unmarshal([]byte(explainFilter(t, ctx, tx, "ANALYZE, MEMORY, FORMAT JSON", expr)), &out))
	require.Len(t, out, 1)
	e := explained{}
	e.PlanningMS, _ = out[0]["Planning Time"].(float64)
	e.ExecutionMS, _ = out[0]["Execution Time"].(float64)
	if p, ok := out[0]["Planning"].(map[string]any); ok {
		e.PlanningMemoryKB, _ = p["Memory Allocated"].(float64)
	}
	_, e.JIT = out[0]["JIT"]
	return e
}

func parseFilter(t *testing.T, where string) filter.Expr {
	t.Helper()
	expr, err := filter.Parse(where)
	require.NoError(t, err, where)
	return expr
}

// warmUp runs a filter once, so that the first timed run does not pay for
// loading the catalog and the collation.
func warmUp(t *testing.T, ctx context.Context, tx pgx.Tx) {
	t.Helper()
	_, err := TaskIDsMatching(ctx, tx, parseFilter(t, `upper(title) < 'a' OR 'a' = ANY(labels) OR is_overdue`), "UTC")
	require.NoError(t, err)
}

// runTimed runs expr with TaskIDsMatching and returns how long it took.
func runTimed(t *testing.T, ctx context.Context, tx pgx.Tx, expr filter.Expr) time.Duration {
	t.Helper()
	start := time.Now()
	_, err := TaskIDsMatching(ctx, tx, expr, "UTC")
	elapsed := time.Since(start)
	var run *FilterRunError
	if err != nil && !errors.As(err, &run) {
		require.NoError(t, err)
	}
	return elapsed
}

// withinTheTimeout bounds how long one of these tests' filters may take on
// the worst task, through TaskIDsMatching or as EXPLAIN's planning and
// execution: the filter's own statement timeout. What these tests rest on
// is the plan, which is the same on any machine: no JIT section, and as
// many = ANY and copies of each leaf as the cost model assumes. The time is
// a backstop, and the wall clock measures the machine as much as the
// filter: the review's 160-way filter, 0.13 s on an idle laptop, took 0.6
// s on a busy CI runner and 1 s with four test binaries sharing one core,
// where a bound of 500 ms failed. The failure the backstop is for, JIT
// compiling that filter, took 10.6 to 18.5 s, so 2 s still catches it five
// times over. A looser bound would add nothing: a filter that outlasts its
// statement timeout is ErrFilterTimeout, which runTimed and explainFilter
// fail on.
const withinTheTimeout = filterStatementTimeout

// A filter that runs out of time is ErrFilterTimeout whichever bound ends
// it: the server's own deadline as well as its statement timeout. The
// owner holds a lock on a table api.tasks reads, so the filter waits; with
// the server's deadline at 1 s and the statement timeout at a minute, only
// the deadline can end it. (A deadline of 200 ms, as this once had, can
// pass during the statements that set the filter up on a busy machine, and
// end the run with another error.) The transaction is usable afterwards,
// as gray_app with its own statement timeout, and then the production
// timeouts end the same filter, with the same answer, no sooner than the
// 2-second statement timeout.
func TestAFilterOutOfTimeIsAlwaysTheFiltersTimeout(t *testing.T) {
	t.Parallel()
	tdb := testdb.Fresh(t)
	ctx := context.Background()
	pool, err := db.Open(ctx, tdb.AppURL)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	user := tdb.NewUser(t, "UTC")

	lock, err := tdb.Owner.Begin(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = lock.Rollback(ctx) })
	_, err = lock.Exec(ctx, `LOCK TABLE gray.labels IN ACCESS EXCLUSIVE MODE`)
	require.NoError(t, err)

	expr := parseFilter(t, "true")
	afterwards := func(tx pgx.Tx) {
		t.Helper()
		var role, timeout string
		require.NoError(t, tx.QueryRow(ctx,
			`SELECT current_user, current_setting('statement_timeout')`).Scan(&role, &timeout))
		assert.Equal(t, "gray_app", role)
		assert.Equal(t, "9s", timeout)
	}
	err = pool.WithUser(ctx, user, func(tx pgx.Tx) error {
		start := time.Now()
		_, err := taskIDsMatching(ctx, tx, expr, "UTC", time.Minute, time.Second)
		assert.ErrorIs(t, err, ErrFilterTimeout)
		assert.NotErrorIs(t, err, ErrFilterFailed)
		assert.Less(t, time.Since(start), 30*time.Second, "the server's deadline ended it, not the statement timeout")
		afterwards(tx)

		start = time.Now()
		_, err = TaskIDsMatching(ctx, tx, expr, "UTC")
		assert.ErrorIs(t, err, ErrFilterTimeout)
		assert.GreaterOrEqual(t, time.Since(start), 2*time.Second, "no sooner than the statement timeout")
		afterwards(tx)
		return nil
	})
	require.NoError(t, err)
}

// setUpFilter sets the statement timeout it is given, as Postgres reads it
// back, and refuses one under a millisecond, which Postgres would take for
// no timeout at all, before it runs anything.
func TestSetUpFilterSetsTheStatementTimeout(t *testing.T) {
	t.Parallel()
	tdb := testdb.Fresh(t)
	ctx := context.Background()
	pool, err := db.Open(ctx, tdb.AppURL)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	user := tdb.NewUser(t, "UTC")
	err = pool.WithUser(ctx, user, func(tx pgx.Tx) error {
		for timeout, want := range map[time.Duration]string{
			filterStatementTimeout:  "2s",
			1500 * time.Millisecond: "1500ms",
			time.Minute:             "1min",
		} {
			sp, err := tx.Begin(ctx)
			require.NoError(t, err)
			require.NoError(t, setUpFilter(ctx, sp, "UTC", timeout))
			var got string
			require.NoError(t, sp.QueryRow(ctx, `SELECT current_setting('statement_timeout')`).Scan(&got))
			assert.Equal(t, want, got)
			require.NoError(t, sp.Rollback(ctx))
		}
		sp, err := tx.Begin(ctx)
		require.NoError(t, err)
		for _, timeout := range []time.Duration{0, time.Millisecond - 1, -time.Second} {
			assert.Error(t, setUpFilter(ctx, sp, "UTC", timeout), "%v", timeout)
		}
		var role, got string
		require.NoError(t, sp.QueryRow(ctx, `SELECT current_user, current_setting('statement_timeout')`).Scan(&role, &got))
		assert.Equal(t, "gray_app", role, "nothing ran")
		assert.Equal(t, "9s", got, "nothing ran")
		return sp.Rollback(ctx)
	})
	require.NoError(t, err)
}

// setUpFilter turns sequential scans off for the filter, whatever the
// transaction says, and rolling back the savepoint turns them back to the
// transaction's own.
func TestSetUpFilterTurnsSequentialScansOff(t *testing.T) {
	t.Parallel()
	tdb := testdb.Fresh(t)
	ctx := context.Background()
	pool, err := db.Open(ctx, tdb.AppURL)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	user := tdb.NewUser(t, "UTC")
	require.NoError(t, pool.WithUser(ctx, user, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `SET LOCAL enable_seqscan = on`)
		require.NoError(t, err)
		sp, err := tx.Begin(ctx)
		require.NoError(t, err)
		require.NoError(t, setUpFilter(ctx, sp, "UTC", filterStatementTimeout))
		var got string
		require.NoError(t, sp.QueryRow(ctx, `SELECT current_setting('enable_seqscan')`).Scan(&got))
		assert.Equal(t, "off", got)
		require.NoError(t, sp.Rollback(ctx))
		require.NoError(t, tx.QueryRow(ctx, `SELECT current_setting('enable_seqscan')`).Scan(&got))
		assert.Equal(t, "on", got)
		return nil
	}))
}

// The review's filter that took 10.6 to 18.5 s to compile with JIT runs
// without JIT, its plan has no JIT section, and it finishes within its
// statement timeout (withinTheTimeout), even in a transaction that would
// compile everything; and JIT is back on afterwards. A control shows JIT
// would have run.
func TestFilterNeverCompilesWithJIT(t *testing.T) {
	t.Parallel()
	_, pool, user := worstTask(t)
	ctx := context.Background()
	expr := parseFilter(t, filtertest.JITAttack(160))
	err := pool.WithUser(ctx, user, func(tx pgx.Tx) error {
		forceJIT(t, ctx, tx)
		var available bool
		require.NoError(t, tx.QueryRow(ctx, `SELECT pg_jit_available()`).Scan(&available))
		require.True(t, available, "the test image has JIT; without it this test shows nothing")

		// The control: the same transaction compiles a trivial query.
		var plan string
		require.NoError(t, tx.QueryRow(ctx, `EXPLAIN (ANALYZE, FORMAT JSON) SELECT now() > now() - interval '1 day'`).Scan(&plan))
		assert.Contains(t, plan, `"JIT"`)

		warmUp(t, ctx, tx)
		got := explainJSON(t, ctx, tx, expr)
		assert.False(t, got.JIT, "the filter was compiled with JIT")
		assert.Less(t, got.PlanningMS+got.ExecutionMS, float64(withinTheTimeout.Milliseconds()))
		t.Logf("160-way filter, JIT off: planning %.1f ms, execution %.1f ms on the worst task, planner memory %.0f kB",
			got.PlanningMS, got.ExecutionMS, got.PlanningMemoryKB)

		elapsed := runTimed(t, ctx, tx, expr)
		assert.Less(t, elapsed, withinTheTimeout)
		t.Logf("160-way filter, JIT off: %v through TaskIDsMatching", elapsed.Round(time.Millisecond))
		var jit string
		require.NoError(t, tx.QueryRow(ctx, `SHOW jit`).Scan(&jit))
		assert.Equal(t, "on", jit)
		return nil
	})
	require.NoError(t, err)
}

// filter.Columns and filter.ColumnType are the columns of api.tasks and
// their types, in order; and each column's weight in filter bounds what its
// first reference adds to the plan of the migrated view, within a tenth
// and never less, as debug_print_plan prints it, while a second reference
// adds no more than the model counts for it anyway. When the view changes,
// this fails until the filter package's data follows.
func TestColumnsMatchTheView(t *testing.T) {
	t.Parallel()
	tdb := testdb.Fresh(t)
	ctx := context.Background()
	rows, err := tdb.Owner.Query(ctx, `
		SELECT a.attname, t.typname FROM pg_catalog.pg_attribute a
		JOIN pg_catalog.pg_type t ON t.oid = a.atttypid
		WHERE a.attrelid = 'api.tasks'::regclass AND a.attnum > 0 AND NOT a.attisdropped
		ORDER BY a.attnum`)
	require.NoError(t, err)
	var names []string
	types := map[string]string{}
	for rows.Next() {
		var name, udt string
		require.NoError(t, rows.Scan(&name, &udt))
		names = append(names, name)
		if strings.HasPrefix(udt, "_") {
			udt = udt[1:] + "[]"
		}
		types[name] = udt
	}
	require.NoError(t, rows.Err())
	require.Equal(t, names, filter.Columns, "filter.Columns must be the columns of api.tasks, in order")
	for _, name := range names {
		assert.Equal(t, types[name], filter.ColumnType(name), "the type of %s", name)
	}

	// The plan's nodes, as debug_print_plan prints them, one { a node.
	plans := newPlanReader(t, tdb, tdb.NewUser(t, "UTC"))
	nodes := func(where string) int {
		t.Helper()
		plan, err := plans.read(parseFilter(t, where))
		require.NoError(t, err, where)
		return strings.Count(plan, "{")
	}
	// Behind the fence in api.tasks (migration 0011), the fenced sub-query
	// computes a column the filter names once a row, and every reference
	// above the fence is a plain column reference. A column's weight bounds
	// what its first reference adds to the plan, measured against a filter
	// that names id, which the filter's own SELECT names anyway: the
	// column's expression in the sub-query and its place in the scans
	// above. The filter's NullTest and the column's name are left out, as
	// the cost model counts each on its own. A column the plan carries
	// already, such as id, adds nothing and is held to 1.
	base := nodes(`id IS NULL`)
	for _, c := range filter.Columns {
		measured := max(nodes(c+` IS NULL`)-base, 1)
		weight := filter.ColumnWeight(c)
		assert.GreaterOrEqual(t, weight, measured, "the weight of %s", c)
		assert.LessOrEqual(t, weight, measured+measured/10+1, "the weight of %s", c)
		t.Logf("%s: %d nodes its first reference, weight %d", c, measured, weight)
		// A second reference adds its NullTest and one column reference,
		// never the expression again: charged to every reference, the
		// weight overcounts all but the first.
		second := nodes(c+` IS NULL AND `+c+` IS NOT NULL`) - nodes(c+` IS NULL`)
		assert.LessOrEqual(t, second, 2, "a second reference to %s", c)
	}
}

// planReader reads the query tree and the plan a filter gets, as
// debug_print_rewritten and debug_print_plan print them, through
// setUpFilter, on a connection of its own as gray_app for user.
type planReader struct {
	t       *testing.T
	ctx     context.Context
	conn    *pgx.Conn
	user    uuid.UUID
	queries []string
	plans   []string
}

func newPlanReader(t *testing.T, tdb *testdb.DB, user uuid.UUID) *planReader {
	t.Helper()
	r := &planReader{t: t, ctx: context.Background(), user: user}
	cfg, err := pgx.ParseConfig(tdb.AppURL)
	require.NoError(t, err)
	cfg.OnNotice = func(_ *pgconn.PgConn, n *pgconn.Notice) {
		switch n.Message {
		case "plan:":
			r.plans = append(r.plans, n.Detail)
		case "rewritten parse tree:":
			r.queries = append(r.queries, n.Detail)
		}
	}
	r.conn, err = pgx.ConnectConfig(r.ctx, cfg)
	require.NoError(t, err)
	t.Cleanup(func() { _ = r.conn.Close(context.Background()) })
	return r
}

// read returns expr's plan, not indented, or the error planning it gave.
func (r *planReader) read(expr filter.Expr) (string, error) {
	_, plan, err := r.readBoth(expr)
	return plan, err
}

// readBoth returns expr's rewritten query tree, before the planner folds
// constants, and its plan.
func (r *planReader) readBoth(expr filter.Expr) (query, plan string, err error) {
	r.t.Helper()
	tx, err := r.conn.Begin(r.ctx)
	require.NoError(r.t, err)
	defer func() { _ = tx.Rollback(r.ctx) }()
	_, err = tx.Exec(r.ctx, `SELECT set_config('app.current_user_id', $1, true)`, r.user.String())
	require.NoError(r.t, err)
	require.NoError(r.t, setUpFilter(r.ctx, tx, "UTC", filterStatementTimeout))
	for _, s := range []string{`SET LOCAL client_min_messages = log`, `SET LOCAL debug_pretty_print = off`,
		`SET LOCAL debug_print_rewritten = on`, `SET LOCAL debug_print_plan = on`} {
		_, err := tx.Exec(r.ctx, s)
		require.NoError(r.t, err, s)
	}
	r.queries, r.plans = nil, nil
	if _, err = tx.Exec(r.ctx, "EXPLAIN "+filterSelectSQL+expr.SQL()+filterEndSQL); err != nil {
		return "", "", err
	}
	// Postgres may plan other statements first, such as the body of a
	// SQL function it folds to a constant; the filter's is the last. The
	// EXPLAIN is rewritten as itself, with the filter's query inside it.
	require.NotEmpty(r.t, r.plans)
	require.NotEmpty(r.t, r.queries)
	return strings.Join(r.queries, "\n"), r.plans[len(r.plans)-1], nil
}

// The deepest nestings the cost model accepts of IN, BETWEEN and a simple
// CASE, each around the costliest leaf it accepts in them, are planned as
// the model assumes: each IN as one = ANY, evaluating its left side once,
// BETWEEN's left side twice, and CASE's test once. That is what the model's
// bound rests on, and a plan that copied a leaf for each item would fail
// here on the count of copies long before it was slow. Each also runs on
// the worst task within its statement timeout (withinTheTimeout).
func TestFilterModelOnTheWorstTask(t *testing.T) {
	t.Parallel()
	_, pool, user := worstTask(t)
	ctx := context.Background()

	in := func(leaf string, k int) string {
		x := leaf + ` IN ('a', 'b')`
		for range k - 1 {
			x = `(` + x + `) IN (true, false)`
		}
		return x
	}
	families := []struct {
		name  string
		build func(leaf string, k int) string
		// anys and leaves are how many = ANY and copies of the leaf the
		// plan has, for k levels.
		anys, leaves func(k int) int
	}{
		{"IN", in, func(k int) int { return k }, func(int) int { return 1 }},
		{"BETWEEN", func(leaf string, k int) string { return `(` + in(leaf, k) + `) BETWEEN false AND true` },
			func(k int) int { return 2 * k }, func(int) int { return 2 }},
		{"CASE", func(leaf string, k int) string {
			x := `CASE ` + leaf + ` WHEN 'a' THEN 'x' WHEN 'b' THEN 'y' ELSE 'z' END`
			for range k - 1 {
				x = `CASE ` + x + ` WHEN 'x' THEN 'x' WHEN 'y' THEN 'y' ELSE 'z' END`
			}
			return x + ` = 'x'`
		}, func(int) int { return 0 }, func(int) int { return 1 }},
	}
	// The leaves, costliest first; each is a function, so that the plan
	// shows its copies.
	leaves := []string{`upper(description)`, `lower(description)`, `upper(title)`, `lower(title)`}

	err := pool.WithUser(ctx, user, func(tx pgx.Tx) error {
		forceJIT(t, ctx, tx)
		warmUp(t, ctx, tx)
		for _, f := range families {
			where, leaf, levels := "", "", 0
			for _, l := range leaves {
				for k := 1; k <= 100; k++ {
					if _, err := filter.Parse(f.build(l, k)); err != nil {
						break
					}
					where, leaf, levels = f.build(l, k), l, k
				}
				if where != "" {
					break
				}
			}
			require.NotEmpty(t, where, "%s: no leaf is accepted", f.name)
			expr := parseFilter(t, where)

			elapsed := runTimed(t, ctx, tx, expr)
			assert.Less(t, elapsed, withinTheTimeout, "%s around %s, %d levels", f.name, leaf, levels)
			got := explainJSON(t, ctx, tx, expr)
			assert.False(t, got.JIT)

			plan := explainFilter(t, ctx, tx, "VERBOSE", expr)
			fn := leaf[:strings.Index(leaf, "(")+1]
			// Each policy's membership test, project_id = ANY ((InitPlan
			// n).col1) since migration 0011, is the policy's, not the
			// filter's.
			policyAnys := strings.Count(plan, "= ANY ((InitPlan ")
			assert.Positive(t, policyAnys, "%s: the policies' = ANY in\n%s", f.name, plan)
			assert.Equal(t, f.anys(levels), strings.Count(plan, "= ANY")-policyAnys, "%s: the = ANY in\n%s", f.name, plan)
			assert.Equal(t, f.leaves(levels), strings.Count(plan, fn), "%s: the copies of %s in\n%s", f.name, leaf, plan)
			t.Logf("%s around %s, %d levels: %v through TaskIDsMatching; planning %.1f ms, execution %.1f ms",
				f.name, leaf, levels, elapsed.Round(time.Millisecond), got.PlanningMS, got.ExecutionMS)
		}
		return nil
	})
	require.NoError(t, err)
}

// The three attacks of the earlier reviews: Parse refuses each, or its plan
// on the worst task has no JIT section and it runs within its statement
// timeout (withinTheTimeout).
func TestReviewAttacksAreRefusedOrFast(t *testing.T) {
	t.Parallel()
	_, pool, user := worstTask(t)
	ctx := context.Background()
	attacks := map[string]string{
		"nested array IN":                   filtertest.NestedArrayIn(`priority = 1`, 12, 4),
		"nested array IN, LIKE at the leaf": filtertest.NestedArrayIn(`description LIKE '%b'`, 6, 8),
		"time IN intervals, case chain":     filtertest.ReviewAttack("LIKE", "IN", "'1h'::interval"),
		"NOT IN intervals, ILIKE":           filtertest.ReviewAttack("ILIKE", "NOT IN", "'1h'::interval"),
		"time IN times, case chain":         filtertest.ReviewAttack("LIKE", "IN", "'09:00'"),
		"JIT":                               filtertest.JITAttack(160),
		// The densest plan that fits in 2,000 bytes: is_overdue named 164
		// times under a BETWEEN, 20,015 weighted nodes in the model.
		"JIT, without labels": `GREATEST(` + strings.TrimSuffix(strings.Repeat(`is_overdue, `, 164), `, `) +
			`) BETWEEN false AND true`,
	}
	err := pool.WithUser(ctx, user, func(tx pgx.Tx) error {
		forceJIT(t, ctx, tx)
		warmUp(t, ctx, tx)
		for name, where := range attacks {
			expr, err := filter.Parse(where)
			if err != nil {
				var fe *filter.Error
				require.ErrorAs(t, err, &fe, name)
				t.Logf("%s: refused: %s", name, fe.Message)
				continue
			}
			elapsed := runTimed(t, ctx, tx, expr)
			assert.Less(t, elapsed, withinTheTimeout, name)
			got := explainJSON(t, ctx, tx, expr)
			assert.False(t, got.JIT, name)
			t.Logf("%s: accepted; %v through TaskIDsMatching; planning %.1f ms, execution %.1f ms",
				name, elapsed.Round(time.Millisecond), got.PlanningMS, got.ExecutionMS)
		}
		return nil
	})
	require.NoError(t, err)
}
