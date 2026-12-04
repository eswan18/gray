package store

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"
)

// planRoot is the root of the one plan in EXPLAIN (..., FORMAT JSON)'s
// output.
func planRoot(t *testing.T, raw string) map[string]any {
	t.Helper()
	var out []map[string]any
	require.NoError(t, json.Unmarshal([]byte(raw), &out))
	require.Len(t, out, 1)
	root, ok := out[0]["Plan"].(map[string]any)
	require.True(t, ok, "no plan in %s", raw)
	return root
}

// explainPlan runs EXPLAIN (ANALYZE, VERBOSE, FORMAT JSON) of sql with args
// in tx and returns the plan's root.
func explainPlan(t *testing.T, ctx context.Context, tx pgx.Tx, sql string, args ...any) map[string]any {
	t.Helper()
	var raw string
	require.NoError(t, tx.QueryRow(ctx, "EXPLAIN (ANALYZE, VERBOSE, FORMAT JSON) "+sql, args...).Scan(&raw))
	return planRoot(t, raw)
}

// isFence reports whether n is the fence: the sub-query scan in api.tasks
// aliased fence (migration 0011).
func isFence(n map[string]any) bool {
	return n["Node Type"] == "Subquery Scan" && n["Alias"] == "fence"
}

// walkPlan calls fn on every node of a plan, InitPlans and SubPlans
// included, with whether the node lies beneath the fence.
func walkPlan(n map[string]any, belowFence bool, fn func(n map[string]any, belowFence bool)) {
	fn(n, belowFence)
	children, _ := n["Plans"].([]any)
	for _, c := range children {
		if m, ok := c.(map[string]any); ok {
			walkPlan(m, belowFence || isFence(n), fn)
		}
	}
}

// nodeText is every string a plan node shows but its children's: its
// conditions, filters and output.
func nodeText(n map[string]any) string {
	var parts []string
	for k, v := range n {
		if k == "Plans" {
			continue
		}
		switch v := v.(type) {
		case string:
			parts = append(parts, v)
		case []any:
			for _, e := range v {
				if s, ok := e.(string); ok {
					parts = append(parts, s)
				}
			}
		}
	}
	return strings.Join(parts, "\n")
}

// seqScansOfTasks counts the plan's sequential scans of gray.tasks.
func seqScansOfTasks(root map[string]any) int { return seqScansOf(root, "tasks") }

// seqScansOf counts the plan's sequential scans of relation, a table of
// gray named without its schema.
func seqScansOf(root map[string]any, relation string) int {
	n := 0
	walkPlan(root, false, func(node map[string]any, _ bool) {
		if node["Node Type"] == "Seq Scan" && node["Relation Name"] == relation {
			n++
		}
	})
	return n
}

// readsTable reports whether the plan under n reads relation.
func readsTable(n map[string]any, relation string) bool {
	found := false
	walkPlan(n, false, func(node map[string]any, _ bool) {
		if node["Relation Name"] == relation {
			found = true
		}
	})
	return found
}

// rowsReadSQL is how many rows the transaction has read so far from a
// table and its indexes: those its sequential scans returned, the index
// entries its index scans returned, and the rows its index and bitmap
// scans fetched. Postgres keeps these counters for the transaction, and
// they survive a rollback to a savepoint, so they count a filter's reads.
const rowsReadSQL = `SELECT coalesce(sum(pg_stat_get_xact_tuples_returned(r) + pg_stat_get_xact_tuples_fetched(r)), 0)::bigint
FROM (SELECT $1::text::regclass::oid AS r
      UNION ALL SELECT indexrelid FROM pg_index WHERE indrelid = $1::text::regclass) x`

// readTables are the tables whose rows read the tests count, as rowsRead
// names them.
var readTables = []string{"gray.tasks", "gray.task_labels", "gray.labels", "gray.projects", "gray.comments",
	"gray.task_events"}

// rowsRead is rowsReadSQL for each table of readTables.
func rowsRead(t *testing.T, ctx context.Context, tx pgx.Tx) map[string]int64 {
	t.Helper()
	out := map[string]int64{}
	for _, table := range readTables {
		var n int64
		require.NoError(t, tx.QueryRow(ctx, rowsReadSQL, table).Scan(&n))
		out[table] = n
	}
	return out
}
