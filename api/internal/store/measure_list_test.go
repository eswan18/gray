//go:build measure

package store

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/db"
	"github.com/eswan18/gray/api/internal/testdb"
)

// D8's condition (membership design, D8 and 12.3), measured once by hand:
// a page of 1 for a 10,000-task, 20-project account, at one CPU, in both
// statistics states, with the window (listTasksSQL) and with shortID's
// probes for the page's rows (listTasksProbesSQL). If the window costs more
// than 20 ms beyond the probes, small pages fall back to the probes. Run:
//
//	cd api && GOMAXPROCS=1 GRAY_REQUIRE_DOCKER=1 go test -tags measure -count=1 -timeout 30m \
//	    -run '^TestMeasureListShortIDs$' -v ./internal/store/

// listTasksProbesSQL is listTasksSQL with shortID's probes for each row of
// the page in place of the window.
const listTasksProbesSQL = `WITH ` + myProjects + `,
` + listPage + `
SELECT ` + taskColumns + `
FROM page p CROSS JOIN LATERAL (
    SELECT c.* FROM gray.tasks_computed c WHERE c.id = p.id LIMIT 1
) t CROSS JOIN ` + shortID + `
ORDER BY ` + taskListOrder

func TestMeasureListShortIDs(t *testing.T) {
	for _, analyzed := range []bool{false, true} {
		name := "unanalyzed"
		if analyzed {
			name = "analyzed"
		}
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			tdb := testdb.Fresh(t)
			tdb.LimitCPU(t, "1")
			tdb.Unanalyzed(t)
			pool, err := db.Open(ctx, tdb.AppURL)
			require.NoError(t, err)
			t.Cleanup(pool.Close)
			user := tdb.NewUser(t, "UTC")
			projects := []uuid.UUID{tdb.PersonalProject(t, user)}
			require.NoError(t, tdb.AsUser(t, user, func(tx pgx.Tx) error {
				rows, err := tx.Query(ctx, `SELECT gray.create_project('p' || g) FROM generate_series(1, 19) g`)
				if err != nil {
					return err
				}
				more, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
				projects = append(projects, more...)
				return err
			}))
			_, err = tdb.Owner.Exec(ctx, `INSERT INTO gray.tasks (project_id, title, priority, due_date, overdue_mode, created_by)
				SELECT ($1::uuid[])[1 + g % 20], 't' || g, 1 + g % 4, current_date + g % 40 - 20, 'stay', $2
				FROM generate_series(1, 10000) g`, projects, user)
			require.NoError(t, err)
			if analyzed {
				tdb.Analyze(t)
			}
			var ids []uuid.UUID
			require.NoError(t, tdb.AsUser(t, user, func(tx pgx.Tx) error {
				rows, err := tx.Query(ctx, `SELECT id FROM gray.tasks_computed`)
				if err != nil {
					return err
				}
				ids, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
				return err
			}))

			times := map[string][]float64{}
			sqls := map[string]string{"window": listTasksSQL, "probes": listTasksProbesSQL}
			for i := range 15 {
				order := []string{"window", "probes"}
				if i%2 == 1 {
					order = []string{"probes", "window"}
				}
				for _, which := range order {
					require.NoError(t, pool.WithUser(ctx, user, func(tx pgx.Tx) error {
						var raw string
						if err := tx.QueryRow(ctx, "EXPLAIN (ANALYZE, FORMAT JSON) "+sqls[which],
							ids, (*uuid.UUID)(nil), "", false, 1, 0).Scan(&raw); err != nil {
							return err
						}
						var out []map[string]any
						if err := json.Unmarshal([]byte(raw), &out); err != nil {
							return err
						}
						planning, _ := out[0]["Planning Time"].(float64)
						execution, _ := out[0]["Execution Time"].(float64)
						times[which] = append(times[which], planning+execution)
						return nil
					}))
				}
			}
			med := func(v []float64) float64 {
				s := slices.Clone(v)
				slices.Sort(s)
				return s[len(s)/2]
			}
			spread := func(v []float64) (p25, p75, lo, hi float64) {
				s := slices.Clone(v)
				slices.Sort(s)
				return s[len(s)/4], s[3*len(s)/4], s[0], s[len(s)-1]
			}
			window, probes := med(times["window"]), med(times["probes"])
			t.Logf("a page of 1, 10,000 tasks in 20 projects, %s: window %.1f ms, probes %.1f ms", name, window, probes)
			for _, which := range []string{"window", "probes"} {
				p25, p75, lo, hi := spread(times[which])
				t.Logf("%s, %s: p25-p75 %.2f-%.2f ms (min-max %.2f-%.2f)", name, which, p25, p75, lo, hi)
			}
			assert.LessOrEqual(t, window, probes+20, "the window costs more than 20 ms beyond the probes: add the fallback")
		})
	}
}
