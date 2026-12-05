//go:build !race

package store

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/db"
	"github.com/eswan18/gray/api/internal/testdb"
)

// Not under the race detector (the build line above): it checks the plans
// Postgres chooses and the rows they read, not Go's concurrency
// (api/CLAUDE.md, "Commands").

// The home screen reads gray.tasks only through the caller's projects, in
// the shape that tempts the list's short-id window to scan the whole table
// (TestListReadsOnlyTheCallersTasks's, membership design 5.2): a caller with
// one project and 24 tasks, 4 of them deleted, beside one user with 14,000
// tasks in a single project, each statistics state in its own database.
// homeSQL reads all of the caller's open tasks and then the window over
// all of the caller's tasks, so it reads no more of gray.tasks and its
// indexes than 12 times the caller's 24 rows, and its plan has no
// sequential scan of gray.tasks. The control turns sequential scans back on
// after the transaction's first statement: with statistics the statement
// then scans the table and reads the other user's rows, so this test fails
// without the setting. Without statistics it is logged, not asserted.
func TestHomeReadsOnlyTheCallersTasks(t *testing.T) {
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

			// home reads the home screen as caller, with sequential scans
			// back on when control, and returns the rows of gray.tasks it
			// read and the sequential scans of gray.tasks in its plan.
			home := func(control bool) (read int64, seqScans int) {
				require.NoError(t, pool.WithUser(ctx, caller, func(tx pgx.Tx) error {
					if control {
						_, err := tx.Exec(ctx, `SET LOCAL enable_seqscan = on`)
						require.NoError(t, err)
					}
					before := rowsRead(t, ctx, tx)["gray.tasks"]
					rows, _, err := HomeTasks(ctx, tx, 50)
					require.NoError(t, err)
					read = rowsRead(t, ctx, tx)["gray.tasks"] - before
					require.Len(t, rows, callers-4, "every live task, undated and ready, is in Ready")
					seqScans = seqScansOfTasks(explainPlan(t, ctx, tx, homeSQL, 50))
					return nil
				}))
				return read, seqScans
			}
			read, seqScans := home(false)
			t.Logf("the home: %d rows of gray.tasks read, %d sequential scans of it", read, seqScans)
			assert.LessOrEqual(t, read, int64(12*callers), "the home read more of gray.tasks than the caller has")
			assert.Zero(t, seqScans, "the home: a sequential scan of gray.tasks")
			read, seqScans = home(true)
			t.Logf("control, sequential scans on: %d rows of gray.tasks read, %d sequential scans of it", read, seqScans)
			if analyzed {
				assert.Positive(t, seqScans, "the home does not scan gray.tasks without the setting: the shape tempts no scan")
				assert.Greater(t, read, int64(others), "the home does not read the other user's tasks without the setting")
			}
		})
	}
}

// The home builds a task's labels and label ids for the tasks it lists
// alone, at most 50 a section, not for every open task it places (as the
// list does for its page, membership design D7): a caller with 600 undated
// tasks of 5 labels each, all in Ready, runs each label subplan at most 50
// times, with and without statistics.
func TestHomeBuildsLabelsForThePageOnly(t *testing.T) {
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

	for _, state := range []string{"unanalyzed", "analyzed"} {
		if state == "analyzed" {
			tdb.Analyze(t)
		}
		require.NoError(t, pool.WithUser(ctx, user, func(tx pgx.Tx) error {
			rows, _, err := HomeTasks(ctx, tx, 50)
			require.NoError(t, err)
			require.Len(t, rows, 50, "%s: Ready lists 50", state)
			assert.Equal(t, 600, rows[0].SectionCount, "%s: and counts all 600", state)
			assert.Len(t, rows[0].Task.Labels, 5, state)

			root := explainPlan(t, ctx, tx, homeSQL, 50)
			subplans := 0
			walkPlan(root, false, func(n map[string]any, _ bool) {
				if n["Parent Relationship"] != "SubPlan" || !readsTable(n, "task_labels") {
					return
				}
				subplans++
				loops, _ := n["Actual Loops"].(float64)
				assert.LessOrEqual(t, loops, 50.0, "%s: %v ran %v times", state, n["Subplan Name"], loops)
			})
			assert.GreaterOrEqual(t, subplans, 2, "%s: the labels and label ids subplans", state)
			return nil
		}))
	}
}
