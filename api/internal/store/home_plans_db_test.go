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
// Postgres chooses and the rows they read, not Go's concurrency
// (api/CLAUDE.md, "Commands").

// The home screen, a project's home screen and the open counts read
// gray.tasks only through the caller's projects, in the shape that tempts
// the list's short-id window to scan the whole table
// (TestListReadsOnlyTheCallersTasks's, membership design 5.2): a caller
// with one project and 24 tasks, 4 of them deleted, beside one user with
// 14,000 tasks in a single project, each statistics state in its own
// database. homeSQL reads all of the caller's open tasks and then the
// window over all of the caller's tasks; projectHomeSQL the project's open
// tasks and the same window; openCountsSQL the caller's open tasks. So each
// reads no more of gray.tasks and its indexes than 12 times the caller's 24
// rows, and its plan has no sequential scan of gray.tasks. The control
// turns sequential scans back on after the transaction's first statement:
// with statistics, each statement whose control tempted says so then scans
// the table and reads the other user's rows, so this test fails without the
// setting. Without statistics it is logged, not asserted.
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
			personal := tdb.PersonalProject(t, caller)
			_, err = tdb.Owner.Exec(ctx, `INSERT INTO gray.tasks (project_id, title, overdue_mode, created_by)
				SELECT $1, 'a' || g, 'stay', $2 FROM generate_series(1, $3::integer) g`,
				personal, caller, callers)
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

			// Every live task is undated and ready, so in Ready, on the
			// Overview's home and the project's alike, and open.
			statements := []struct {
				name string
				run  func(ctx context.Context, tx pgx.Tx)
				sql  string
				args []any
				// tempted: with statistics and sequential scans on, the
				// statement scans gray.tasks here, found by trying.
				tempted bool
			}{
				{"the home", func(ctx context.Context, tx pgx.Tx) {
					rows, _, err := HomeTasks(ctx, tx, 50, nil)
					require.NoError(t, err)
					require.Len(t, rows, callers-4, "the home: every live task is in Ready")
				}, homeSQL, []any{50}, true},
				{"the project's home", func(ctx context.Context, tx pgx.Tx) {
					rows, _, err := HomeTasks(ctx, tx, 50, &personal)
					require.NoError(t, err)
					require.Len(t, rows, callers-4, "the project's home: every live task is in Ready")
				}, projectHomeSQL, []any{50, personal}, true},
				{"the open counts", func(ctx context.Context, tx pgx.Tx) {
					counts, err := OpenCounts(ctx, tx)
					require.NoError(t, err)
					require.Equal(t, []ProjectOpenCount{{ProjectID: personal, Count: callers - 4}}, counts)
				}, openCountsSQL, nil, true},
			}
			for _, st := range statements {
				// read runs the statement as caller, with sequential scans
				// back on when control, and returns the rows of gray.tasks it
				// read and the sequential scans of gray.tasks in its plan.
				read := func(control bool) (read int64, seqScans int) {
					require.NoError(t, pool.WithUser(ctx, caller, func(tx pgx.Tx) error {
						if control {
							_, err := tx.Exec(ctx, `SET LOCAL enable_seqscan = on`)
							require.NoError(t, err)
						}
						before := rowsRead(t, ctx, tx)["gray.tasks"]
						st.run(ctx, tx)
						read = rowsRead(t, ctx, tx)["gray.tasks"] - before
						seqScans = seqScansOfTasks(explainPlan(t, ctx, tx, st.sql, st.args...))
						return nil
					}))
					return read, seqScans
				}
				n, seqScans := read(false)
				t.Logf("%s: %d rows of gray.tasks read, %d sequential scans of it", st.name, n, seqScans)
				assert.LessOrEqual(t, n, int64(12*callers), "%s read more of gray.tasks than the caller has", st.name)
				assert.Zero(t, seqScans, "%s: a sequential scan of gray.tasks", st.name)
				n, seqScans = read(true)
				t.Logf("%s, control, sequential scans on: %d rows of gray.tasks read, %d sequential scans of it",
					st.name, n, seqScans)
				if analyzed && st.tempted {
					assert.Positive(t, seqScans, "%s does not scan gray.tasks without the setting: the shape tempts no scan",
						st.name)
					assert.Greater(t, n, int64(others), "%s does not read the other user's tasks without the setting", st.name)
				}
			}
		})
	}
}

// The check for a task (everHadTaskSQL) reads gray.tasks only through the
// caller's projects, at most an index entry and a row of each, whatever
// other users hold: for a new account, which has no task and is what the
// web app asks it for; for an account whose one task is deleted; and for one
// with 24 tasks, 4 of them deleted, over two projects. Beside them one user
// has 14,000 tasks in a single project, seeded before any of theirs, so
// that a scan of the table meets every one of those before a caller's.
// Each statistics state is its own database. Its plan has no sequential
// scan of gray.tasks, and every scan of a table of gray is bounded by an
// equality on its index's leading column. The control turns sequential
// scans back on: with statistics, the check scans gray.tasks then and reads
// the other user's tasks, for each caller, so this test fails without the
// setting; without statistics it is logged, not asserted.
func TestEverHadTaskReadsOnlyTheCallersTasks(t *testing.T) {
	t.Parallel()
	const others = 14_000
	for _, analyzed := range []bool{false, true} {
		t.Run(map[bool]string{false: "unanalyzed", true: "analyzed"}[analyzed], func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			tdb := testdb.Fresh(t)
			tdb.Unanalyzed(t)
			pool, err := db.Open(ctx, tdb.AppURL)
			require.NoError(t, err)
			t.Cleanup(pool.Close)
			other := tdb.NewUser(t, "UTC")
			_, err = tdb.Owner.Exec(ctx, `INSERT INTO gray.tasks (project_id, title, overdue_mode, created_by)
				SELECT $1, 'b' || g, 'stay', $2 FROM generate_series(1, $3::integer) g`,
				tdb.PersonalProject(t, other), other, others)
			require.NoError(t, err)

			fresh, deleted, busy := tdb.NewUser(t, "UTC"), tdb.NewUser(t, "UTC"), tdb.NewUser(t, "UTC")
			_, err = tdb.Owner.Exec(ctx, `INSERT INTO gray.tasks (project_id, title, overdue_mode, created_by)
				VALUES ($1, 'gone', 'stay', $2)`, tdb.PersonalProject(t, deleted), deleted)
			require.NoError(t, err)
			var second uuid.UUID
			require.NoError(t, tdb.AsUser(t, busy, func(tx pgx.Tx) error {
				return tx.QueryRow(ctx, `SELECT gray.create_project('second')`).Scan(&second)
			}))
			_, err = tdb.Owner.Exec(ctx, `INSERT INTO gray.tasks (project_id, title, overdue_mode, created_by)
				SELECT CASE WHEN g % 2 = 0 THEN $1::uuid ELSE $2::uuid END, 'a' || g, 'stay', $3
				FROM generate_series(1, 24) g`, tdb.PersonalProject(t, busy), second, busy)
			require.NoError(t, err)
			_, err = tdb.Owner.Exec(ctx, `UPDATE gray.tasks SET deleted_at = now()
				WHERE created_by = $1
				   OR id IN (SELECT id FROM gray.tasks WHERE created_by = $2 ORDER BY id LIMIT 4)`, deleted, busy)
			require.NoError(t, err)
			if analyzed {
				tdb.Analyze(t)
			} else {
				tdb.RequireNoStatistics(t)
			}
			lead := tdb.LeadingColumns(t)

			for _, c := range []struct {
				name     string
				caller   uuid.UUID
				projects int
				want     bool
			}{
				{"a new account", fresh, 1, false},
				{"an account whose one task is deleted", deleted, 1, true},
				{"an account with 24 tasks over two projects", busy, 2, true},
			} {
				// read runs the check as the caller, with sequential scans
				// back on when control, and returns the rows of gray.tasks it
				// read and its plan.
				read := func(control bool) (read int64, root map[string]any) {
					require.NoError(t, pool.WithUser(ctx, c.caller, func(tx pgx.Tx) error {
						if control {
							_, err := tx.Exec(ctx, `SET LOCAL enable_seqscan = on`)
							require.NoError(t, err)
						}
						before := rowsRead(t, ctx, tx)["gray.tasks"]
						ever, err := EverHadTask(ctx, tx)
						require.NoError(t, err)
						assert.Equal(t, c.want, ever, c.name)
						read = rowsRead(t, ctx, tx)["gray.tasks"] - before
						root = explainPlan(t, ctx, tx, everHadTaskSQL)
						return nil
					}))
					return read, root
				}
				n, root := read(false)
				t.Logf("%s: %d rows of gray.tasks read: %s", c.name, n, planSummary(root))
				// An index entry and the row it names, for each project.
				assert.LessOrEqual(t, n, int64(2*c.projects), "%s read more of gray.tasks than a row a project", c.name)
				assert.Zero(t, seqScansOfTasks(root), "%s: a sequential scan of gray.tasks", c.name)
				assert.Empty(t, testdb.LeadingWalks(root, lead), "%s: a scan not bounded by its index's leading column", c.name)
				n, root = read(true)
				t.Logf("%s, control, sequential scans on: %d rows of gray.tasks read: %s", c.name, n, planSummary(root))
				if analyzed {
					assert.Positive(t, seqScansOfTasks(root), "%s does not scan gray.tasks without the setting: "+
						"the shape tempts no scan", c.name)
					assert.Greater(t, n, int64(others), "%s does not read the other user's tasks without the setting", c.name)
				}
			}
		})
	}
}

// The home and a project's home build a task's labels and label ids for
// the tasks they list alone, at most 50 a section, not for every open task
// they place (as the list does for its page, membership design D7): a
// caller with 600 undated tasks of 5 labels each, all in Ready, runs each
// label subplan at most 50 times, with and without statistics.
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
		for _, h := range []struct {
			name    string
			project *uuid.UUID
			sql     string
			args    []any
		}{
			{"the home", nil, homeSQL, []any{50}},
			{"the project's home", &project, projectHomeSQL, []any{50, project}},
		} {
			name := state + ", " + h.name
			require.NoError(t, pool.WithUser(ctx, user, func(tx pgx.Tx) error {
				rows, _, err := HomeTasks(ctx, tx, 50, h.project)
				require.NoError(t, err)
				require.Len(t, rows, 50, "%s: Ready lists 50", name)
				assert.Equal(t, 600, rows[0].SectionCount, "%s: and counts all 600", name)
				assert.Equal(t, 2, rows[0].Section, "%s: in Ready", name)
				assert.Len(t, rows[0].Task.Labels, 5, name)

				root := explainPlan(t, ctx, tx, h.sql, h.args...)
				subplans := 0
				walkPlan(root, false, func(n map[string]any, _ bool) {
					if n["Parent Relationship"] != "SubPlan" || !readsTable(n, "task_labels") {
						return
					}
					subplans++
					loops, _ := n["Actual Loops"].(float64)
					assert.LessOrEqual(t, loops, 50.0, "%s: %v ran %v times", name, n["Subplan Name"], loops)
				})
				assert.GreaterOrEqual(t, subplans, 2, "%s: the labels and label ids subplans", name)
				return nil
			}))
		}
	}
}
