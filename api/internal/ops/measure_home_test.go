//go:build measure

package ops_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/db"
	"github.com/eswan18/gray/api/internal/ops"
	"github.com/eswan18/gray/api/internal/store"
	"github.com/eswan18/gray/api/internal/testdb"
	"github.com/eswan18/gray/api/wire"
)

// The web app's home screen (GET /api/internal/home, web plan Task 2),
// measured by hand, never in CI, on TestMeasureDominantCaller's shape
// (seedDominant): one user with 95% of gray.tasks beside five small ones,
// at 5,000 and 60,000 tasks, each size and statistics state its own
// database, at one CPU. Every operation runs on a pool opened by db.Open,
// as the server's, so every transaction runs firstStatement's settings,
// sequential scans off among them: Home through ops with nothing to roll
// and with 200 tasks to roll, the default list of 200 through ops for
// comparison, and the home statement alone (store.HomeTasks), the last
// also with sequential scans turned back on after the first statement, to
// show what the setting costs it. Beside them (web phase 2 design 10.6):
// the open counts alone (store.OpenCounts), the home statement and the
// counts together, in one transaction as Home reads them, and a project's
// home, the caller's largest project's (half of their tasks and the 200 to
// roll), through ops and its statement alone. Each runs measureRuns times,
// the statement's two settings alternating; each statement is explained
// once with sequential scans off, the home statement under each setting,
// for its scans of gray.tasks and the rows of gray.tasks it read. (TestMeasureDominantCaller and TestMeasureSequentialScansOff
// compare pools whose sessions set the setting, which this tree's
// firstStatement now overrides; requireSeqScan refuses them here.) Run one
// size at a time, each in its own test binary and container:
//
//	cd api && GRAY_MEASURE_SIZES=5000 GOMAXPROCS=1 GRAY_REQUIRE_DOCKER=1 go test -tags measure -count=1 \
//	    -timeout 30m -run '^TestMeasureHome$' -v ./internal/ops/
func TestMeasureHome(t *testing.T) {
	sizes := []int{5000, 60000}
	if s := os.Getenv("GRAY_MEASURE_SIZES"); s != "" {
		sizes = nil
		for _, f := range strings.Split(s, ",") {
			n, err := strconv.Atoi(strings.TrimSpace(f))
			require.NoError(t, err, "GRAY_MEASURE_SIZES")
			sizes = append(sizes, n)
		}
	}
	for _, size := range sizes {
		for _, analyzed := range []bool{false, true} {
			state := map[bool]string{false: "unanalyzed", true: "analyzed"}[analyzed]
			t.Run(fmt.Sprintf("%d/%s", size, state), func(t *testing.T) { measureHome(t, size, analyzed) })
		}
	}
}

func measureHome(t *testing.T, size int, analyzed bool) {
	ctx := context.Background()
	tdb := testdb.Fresh(t)
	tdb.LimitCPU(t, "1")
	tdb.Unanalyzed(t)
	d := seedDominant(t, tdb, size)
	if analyzed {
		// As measureDominant: VACUUM too, so that autovacuum has nothing
		// left to do while the measurement runs.
		_, err := tdb.Owner.Exec(ctx, `VACUUM (ANALYZE) gray.users, gray.projects, gray.project_members,
			gray.tasks, gray.task_events, gray.labels, gray.task_labels, gray.comments, gray.filters`)
		require.NoError(t, err)
	} else {
		tdb.RequireNoStatistics(t)
	}
	t.Logf("host at start: %s", hostLoad())
	pool, err := db.Open(ctx, tdb.AppURL)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	o := ops.New(pool)
	ops.UnlimitedRollTime(o)

	// The 200 overdue bump_next tasks roll now, so that the measurements
	// with nothing to roll have nothing; resetRolls makes them overdue again.
	_, err = o.RollOverdue(ctx, d.caller)
	require.NoError(t, err)
	resetRolls := func() {
		_, err := tdb.Owner.Exec(ctx, `UPDATE gray.tasks SET due_date = current_date - 3 WHERE id = ANY($1)`, d.rolls)
		require.NoError(t, err)
	}
	home, err := o.Home(ctx, d.caller)
	require.NoError(t, err)
	var counts []string
	for _, s := range home.Sections {
		counts = append(counts, fmt.Sprintf("%s %d", s.Key, s.Count))
	}
	var open int
	require.NoError(t, pool.WithUser(ctx, d.caller, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT count(*) FROM gray.tasks_computed WHERE completed_at IS NULL AND NOT is_expired`).Scan(&open)
	}))
	t.Logf("the caller's tasks: %d (deleted included), the others': %d; the caller's open tasks: %d; the home: %s",
		d.tasks, d.others, open, strings.Join(counts, ", "))

	// statement runs the home statement alone, with sequential scans back
	// on after the first statement when on.
	statement := func(on bool) error {
		return pool.WithUser(ctx, d.caller, func(tx pgx.Tx) error {
			if on {
				if _, err := tx.Exec(ctx, `SET LOCAL enable_seqscan = on`); err != nil {
					return err
				}
			}
			_, _, err := store.HomeTasks(ctx, tx, 50, nil)
			return err
		})
	}
	// statements are the new statements alone, each in a transaction of
	// its own, as a request's second transaction runs them.
	largest := d.projects[0]
	statements := map[string]func(tx pgx.Tx) error{
		"open counts statement alone": func(tx pgx.Tx) error { _, err := store.OpenCounts(ctx, tx); return err },
		"home statement and open counts, one transaction": func(tx pgx.Tx) error {
			if _, _, err := store.HomeTasks(ctx, tx, 50, nil); err != nil {
				return err
			}
			_, err := store.OpenCounts(ctx, tx)
			return err
		},
		"the largest project's home statement alone": func(tx pgx.Tx) error {
			_, _, err := store.HomeTasks(ctx, tx, 50, &largest)
			return err
		},
	}
	timed := func(fn func() error) time.Duration {
		start := time.Now()
		require.NoError(t, fn())
		return time.Since(start)
	}
	times := map[string][]time.Duration{}
	for i := range measureRuns {
		times["home through ops, nothing to roll"] = append(times["home through ops, nothing to roll"],
			timed(func() error { _, err := o.Home(ctx, d.caller); return err }))
		resetRolls()
		times["home through ops, 200 to roll"] = append(times["home through ops, 200 to roll"],
			timed(func() error { _, err := o.Home(ctx, d.caller); return err }))
		times["list through ops, default filter, page 200"] = append(times["list through ops, default filter, page 200"],
			timed(func() error {
				_, err := o.ListTasks(ctx, d.caller, wire.TaskListParams{ListParams: wire.ListParams{Limit: 200}})
				return err
			}))
		times["the largest project's home through ops, nothing to roll"] = append(
			times["the largest project's home through ops, nothing to roll"],
			timed(func() error { _, err := o.ProjectHome(ctx, d.caller, largest); return err }))
		for name, read := range statements {
			times[name] = append(times[name], timed(func() error { return pool.WithUser(ctx, d.caller, read) }))
		}
		order := []bool{false, true}
		if i%2 == 1 {
			order = []bool{true, false}
		}
		for _, on := range order {
			name := map[bool]string{false: "home statement alone, sequential scans off (the server's)",
				true: "home statement alone, sequential scans on"}[on]
			times[name] = append(times[name], timed(func() error { return statement(on) }))
		}
	}
	lines := []string{"| Operation | Median (ms) | p25–p75 (min–max) |", "|---|---|---|"}
	for _, name := range []string{"home through ops, nothing to roll", "home through ops, 200 to roll",
		"home statement alone, sequential scans off (the server's)", "home statement alone, sequential scans on",
		"open counts statement alone", "home statement and open counts, one transaction",
		"the largest project's home through ops, nothing to roll", "the largest project's home statement alone",
		"list through ops, default filter, page 200"} {
		lines = append(lines, fmt.Sprintf("| %s | %.2f | %s |", name, ms(median(times[name])), spread(times[name])))
	}
	t.Logf("%d tasks, %s:\n%s", size, map[bool]string{false: "unanalyzed", true: "analyzed"}[analyzed], strings.Join(lines, "\n"))

	// The statement's plan under each setting: its scans of gray.tasks,
	// the rows of gray.tasks it read, and Postgres's own times. Its text is
	// read from what store.HomeTasks sends.
	rec := &recorder{}
	recPool := recordingPoolJITOff(t, tdb, rec)
	rec.start()
	require.NoError(t, recPool.WithUser(ctx, d.caller, func(tx pgx.Tx) error {
		_, _, err := store.HomeTasks(ctx, tx, 50, nil)
		return err
	}))
	var homeSQL string
	for _, s := range rec.stop() {
		if strings.Contains(s.sql, "placed AS MATERIALIZED") {
			homeSQL = s.sql
		}
	}
	require.NotEmpty(t, homeSQL, "the home statement was not recorded")
	explainOthers(t, pool, recPool, rec, d.caller, largest)
	for _, on := range []bool{false, true} {
		require.NoError(t, pool.WithUser(ctx, d.caller, func(tx pgx.Tx) error {
			if on {
				if _, err := tx.Exec(ctx, `SET LOCAL enable_seqscan = on`); err != nil {
					return err
				}
			}
			var before, after int64
			read := `SELECT coalesce(sum(pg_stat_get_xact_tuples_returned(r) + pg_stat_get_xact_tuples_fetched(r)), 0)::bigint
				FROM (SELECT 'gray.tasks'::regclass AS r UNION ALL
				      SELECT indexrelid FROM pg_index WHERE indrelid = 'gray.tasks'::regclass) x`
			if err := tx.QueryRow(ctx, read).Scan(&before); err != nil {
				return err
			}
			var raw string
			if err := tx.QueryRow(ctx, "EXPLAIN (ANALYZE, FORMAT JSON) "+homeSQL, 50).Scan(&raw); err != nil {
				return err
			}
			if err := tx.QueryRow(ctx, read).Scan(&after); err != nil {
				return err
			}
			var out []map[string]any
			if err := json.Unmarshal([]byte(raw), &out); err != nil {
				return err
			}
			scans := map[string]int{}
			var walk func(n map[string]any)
			walk = func(n map[string]any) {
				if n["Relation Name"] == "tasks" {
					name := fmt.Sprint(n["Node Type"])
					if ix, ok := n["Index Name"].(string); ok {
						name += " using " + ix
					}
					scans[name]++
				}
				children, _ := n["Plans"].([]any)
				for _, c := range children {
					if m, ok := c.(map[string]any); ok {
						walk(m)
					}
				}
			}
			walk(out[0]["Plan"].(map[string]any))
			t.Logf("the statement, sequential scans %s: planning %.2f ms, execution %.2f ms; %d rows of gray.tasks and its indexes read; scans of gray.tasks: %v",
				map[bool]string{false: "off", true: "on"}[on], out[0]["Planning Time"], out[0]["Execution Time"], after-before, scans)
			if on {
				return nil
			}
			// Where the time goes, as the server runs it.
			rows, err := tx.Query(ctx, "EXPLAIN (ANALYZE, FORMAT TEXT) "+homeSQL, 50)
			if err != nil {
				return err
			}
			text, err := pgx.CollectRows(rows, pgx.RowTo[string])
			if err != nil {
				return err
			}
			t.Logf("the statement's plan, sequential scans off:\n%s", strings.Join(text, "\n"))
			return nil
		}))
	}
	t.Logf("host at end: %s", hostLoad())
}

// explainOthers explains, with sequential scans off as the server runs
// them, the open counts and the largest project's home statement, each
// recorded from what the store sends: Postgres's own times, the rows of
// gray.tasks and its indexes each read, its scans of gray.tasks, and the
// plan.
func explainOthers(t *testing.T, pool, recPool *db.Pool, rec *recorder, caller, largest uuid.UUID) {
	t.Helper()
	ctx := context.Background()
	rec.start()
	require.NoError(t, recPool.WithUser(ctx, caller, func(tx pgx.Tx) error {
		if _, err := store.OpenCounts(ctx, tx); err != nil {
			return err
		}
		_, _, err := store.HomeTasks(ctx, tx, 50, &largest)
		return err
	}))
	var countsSQL, projectSQL string
	for _, s := range rec.stop() {
		switch {
		case strings.Contains(s.sql, "GROUP BY t.project_id"):
			countsSQL = s.sql
		case strings.Contains(s.sql, "placed AS MATERIALIZED"):
			projectSQL = s.sql
		}
	}
	require.NotEmpty(t, countsSQL, "the open counts were not recorded")
	require.NotEmpty(t, projectSQL, "the project's home statement was not recorded")
	for _, st := range []struct {
		name, sql string
		args      []any
	}{
		{"the open counts", countsSQL, nil},
		{"the largest project's home statement", projectSQL, []any{50, largest}},
	} {
		require.NoError(t, pool.WithUser(ctx, caller, func(tx pgx.Tx) error {
			var before, after int64
			read := `SELECT coalesce(sum(pg_stat_get_xact_tuples_returned(r) + pg_stat_get_xact_tuples_fetched(r)), 0)::bigint
				FROM (SELECT 'gray.tasks'::regclass AS r UNION ALL
				      SELECT indexrelid FROM pg_index WHERE indrelid = 'gray.tasks'::regclass) x`
			if err := tx.QueryRow(ctx, read).Scan(&before); err != nil {
				return err
			}
			var raw string
			if err := tx.QueryRow(ctx, "EXPLAIN (ANALYZE, FORMAT JSON) "+st.sql, st.args...).Scan(&raw); err != nil {
				return err
			}
			if err := tx.QueryRow(ctx, read).Scan(&after); err != nil {
				return err
			}
			var out []map[string]any
			if err := json.Unmarshal([]byte(raw), &out); err != nil {
				return err
			}
			scans := map[string]int{}
			var walk func(n map[string]any)
			walk = func(n map[string]any) {
				if n["Relation Name"] == "tasks" {
					name := fmt.Sprint(n["Node Type"])
					if ix, ok := n["Index Name"].(string); ok {
						name += " using " + ix
					}
					scans[name]++
				}
				children, _ := n["Plans"].([]any)
				for _, c := range children {
					if m, ok := c.(map[string]any); ok {
						walk(m)
					}
				}
			}
			walk(out[0]["Plan"].(map[string]any))
			t.Logf("%s, sequential scans off: planning %.2f ms, execution %.2f ms; %d rows of gray.tasks and its indexes read; scans of gray.tasks: %v",
				st.name, out[0]["Planning Time"], out[0]["Execution Time"], after-before, scans)
			rows, err := tx.Query(ctx, "EXPLAIN (ANALYZE, FORMAT TEXT) "+st.sql, st.args...)
			if err != nil {
				return err
			}
			text, err := pgx.CollectRows(rows, pgx.RowTo[string])
			if err != nil {
				return err
			}
			t.Logf("%s's plan, sequential scans off:\n%s", st.name, strings.Join(text, "\n"))
			return nil
		}))
	}
}
