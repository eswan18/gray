//go:build !race

package store

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/db"
	"github.com/eswan18/gray/api/internal/testdb"
)

// Not under the race detector (the build line above): it checks the plans
// Postgres chooses and the rows they read, not Go's concurrency, and under
// -race it added minutes to CI's store package for nothing the detector
// could find. The plain run holds it (api/CLAUDE.md, "Commands").

// The list's plans: TestListMatchesTheOldList, in list_db_test.go, holds what
// it answers, under the race detector too.

// The list reads gray.tasks only through the caller's projects, in the
// shape that tempts its short-id window to scan the whole table
// (membership design, 5.2 and 12.3): a caller with one project and 24
// tasks, 4 of them deleted, beside one user with 14,000 tasks in a single
// project, each statistics state in its own database. For a page of 200
// and a page of 1, ListTasks reads no more of gray.tasks and its indexes
// than 12 times the caller's 24 rows (6 reads a row, as
// TestShortIDsReadOnlyTheCallersTasks bounds them, counted twice when read
// through an index), and the statement's plan has no sequential scan of
// gray.tasks. The control turns sequential scans back on after the
// transaction's first statement: with statistics the list then scans the
// table and reads the other user's rows, so this test fails without the
// setting (membership design, 7.1). Without statistics it is logged, not
// asserted. A caller
// with two projects did not tempt the scan, even beside 29,000 tasks.
func TestListReadsOnlyTheCallersTasks(t *testing.T) {
	t.Parallel()
	const callers, others = 24, 14_000
	for _, analyzed := range []bool{false, true} {
		t.Run(map[bool]string{false: "unanalyzed", true: "analyzed"}[analyzed], func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			tdb := testdb.Fresh(t)
			tdb.Unanalyzed(t)
			pool, err := db.Open(ctx, tdb.AppURL)
			require.NoError(t, err)
			t.Cleanup(pool.Close)
			caller, other := tdb.NewUser(t, "UTC"), tdb.NewUser(t, "UTC")
			_, err = tdb.Owner.Exec(ctx, `INSERT INTO gray.tasks (project_id, title, overdue_mode, created_by)
				SELECT $1, 'a' || g, 'stay', $2 FROM generate_series(1, $3::integer) g`,
				tdb.PersonalProject(t, caller), caller, callers)
			require.NoError(t, err)
			_, err = tdb.Owner.Exec(ctx, `UPDATE gray.tasks SET deleted_at = now()
				WHERE id IN (SELECT id FROM gray.tasks WHERE created_by = $1 ORDER BY id LIMIT 4)`, caller)
			require.NoError(t, err)
			_, err = tdb.Owner.Exec(ctx, `INSERT INTO gray.tasks (project_id, title, overdue_mode, created_by)
				SELECT $1, 'b' || g, 'stay', $2 FROM generate_series(1, $3::integer) g`,
				tdb.PersonalProject(t, other), other, others)
			require.NoError(t, err)
			if analyzed {
				tdb.Analyze(t)
			} else {
				tdb.RequireNoStatistics(t)
			}
			var live []uuid.UUID
			require.NoError(t, tdb.AsUser(t, caller, func(tx pgx.Tx) error {
				rows, err := tx.Query(ctx, `SELECT id FROM gray.tasks_computed`)
				if err != nil {
					return err
				}
				live, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
				return err
			}))
			require.Len(t, live, callers-4)

			// list lists a page of limit as caller, with sequential scans
			// back on when control, and returns the rows of gray.tasks it
			// read and the sequential scans of gray.tasks in its plan.
			list := func(limit int, control bool) (read int64, seqScans int) {
				require.NoError(t, pool.WithUser(ctx, caller, func(tx pgx.Tx) error {
					if control {
						_, err := tx.Exec(ctx, `SET LOCAL enable_seqscan = on`)
						require.NoError(t, err)
					}
					before := rowsRead(t, ctx, tx)["gray.tasks"]
					got, err := ListTasks(ctx, tx, live, nil, Page{Limit: limit})
					require.NoError(t, err)
					read = rowsRead(t, ctx, tx)["gray.tasks"] - before
					require.Len(t, got, min(limit, len(live)))
					seqScans = seqScansOfTasks(explainPlan(t, ctx, tx, listTasksSQL, live, (*uuid.UUID)(nil), "", false, limit, 0))
					return nil
				}))
				return read, seqScans
			}
			for _, limit := range []int{200, 1} {
				read, seqScans := list(limit, false)
				t.Logf("a page of %d: %d rows of gray.tasks read, %d sequential scans of it", limit, read, seqScans)
				assert.LessOrEqual(t, read, int64(12*callers), "a page of %d read more of gray.tasks than the caller has", limit)
				assert.Zero(t, seqScans, "a page of %d: a sequential scan of gray.tasks", limit)
			}
			read, seqScans := list(200, true)
			t.Logf("control, sequential scans on, a page of 200: %d rows of gray.tasks read, %d sequential scans of it", read, seqScans)
			if analyzed {
				assert.Positive(t, seqScans, "the list does not scan gray.tasks without the setting: the shape tempts no scan")
				assert.Greater(t, read, int64(others), "the list does not read the other user's tasks without the setting")
			}
		})
	}
}

// The list builds a task's labels and label ids for the rows of its page
// alone, not for every task the filter matched (membership design, D7): a
// caller with 600 tasks of 5 labels each, the filter true and a page of 10
// run each label subplan at most 10 times, with and without statistics.
func TestListBuildsLabelsForThePageOnly(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	tdb := testdb.Fresh(t)
	tdb.Unanalyzed(t)
	pool, err := db.Open(ctx, tdb.AppURL)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	user := tdb.NewUser(t, "UTC")
	project := tdb.PersonalProject(t, user)
	_, err = tdb.Owner.Exec(ctx, `INSERT INTO gray.labels (project_id, name)
		SELECT $1, 'l' || g FROM generate_series(1, 5) g`, project)
	require.NoError(t, err)
	_, err = tdb.Owner.Exec(ctx, `INSERT INTO gray.tasks (project_id, title, overdue_mode, created_by)
		SELECT $1, 't' || g, 'stay', $2 FROM generate_series(1, 600) g`, project, user)
	require.NoError(t, err)
	_, err = tdb.Owner.Exec(ctx, `INSERT INTO gray.task_labels (task_id, label_id, project_id)
		SELECT t.id, l.id, $1 FROM gray.tasks t, gray.labels l WHERE t.project_id = $1 AND l.project_id = $1`, project)
	require.NoError(t, err)
	var ids []uuid.UUID
	require.NoError(t, tdb.AsUser(t, user, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id FROM gray.tasks_computed`)
		if err != nil {
			return err
		}
		ids, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		return err
	}))
	require.Len(t, ids, 600)

	for _, state := range []string{"unanalyzed", "analyzed"} {
		if state == "analyzed" {
			tdb.Analyze(t)
		}
		require.NoError(t, pool.WithUser(ctx, user, func(tx pgx.Tx) error {
			root := explainPlan(t, ctx, tx, listTasksSQL, ids, (*uuid.UUID)(nil), "", false, 10, 0)
			subplans := 0
			walkPlan(root, false, func(n map[string]any, _ bool) {
				if n["Parent Relationship"] != "SubPlan" || !readsTable(n, "task_labels") {
					return
				}
				subplans++
				loops, _ := n["Actual Loops"].(float64)
				assert.LessOrEqual(t, loops, 10.0, "%s: %v ran %v times", state, n["Subplan Name"], loops)
			})
			assert.GreaterOrEqual(t, subplans, 2, "%s: the labels and label ids subplans", state)
			return nil
		}))
	}
}
