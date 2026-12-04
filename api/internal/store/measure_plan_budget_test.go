//go:build measure

package store

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/db"
	"github.com/eswan18/gray/api/internal/filter"
	"github.com/eswan18/gray/api/internal/filter/filtertest"
	"github.com/eswan18/gray/api/internal/testdb"
)

// This file is a measurement made by hand, never in CI. It answers what the
// review of the plan model asked: of the filters main refused on its plan
// budget alone and this model accepts, how large are the plans Postgres
// really makes, and how long do they take to plan and run, as the server
// runs them (as gray_filter, JIT off, through setUpFilter), on a seeded
// database in both statistics states. Run it with
//
//	cd api && GOMAXPROCS=1 GRAY_REQUIRE_DOCKER=1 MEASURE_FILTERS=<file> go test -tags measure -count=1 \
//	    -run '^TestMeasureNewlyAcceptedFilters$' -v ./internal/store/
//
// MEASURE_FILTERS names a file of filters, one JSON string a line; without
// it, the shapes filtertest.Accepted took back from Rejected are measured.
// The database is held to one CPU.

func TestMeasureNewlyAcceptedFilters(t *testing.T) {
	var filters []string
	if path := os.Getenv("MEASURE_FILTERS"); path != "" {
		f, err := os.Open(path)
		require.NoError(t, err)
		defer f.Close()
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		for sc.Scan() {
			var s string
			require.NoError(t, json.Unmarshal(sc.Bytes(), &s))
			filters = append(filters, s)
		}
		require.NoError(t, sc.Err())
	} else {
		filters = filtertest.Accepted[len(filtertest.Accepted)-7:]
	}
	for _, analyzed := range []bool{false, true} {
		name := map[bool]string{false: "unanalyzed", true: "analyzed"}[analyzed]
		t.Run(name, func(t *testing.T) { measureNewlyAccepted(t, analyzed, filters) })
	}
}

// measureNewlyAccepted seeds a caller with 5,000 tasks in two projects,
// with 20 labels a project and 5 links a task, beside another user's 5,000,
// and measures each filter as the caller.
func measureNewlyAccepted(t *testing.T, analyzed bool, filters []string) {
	ctx := context.Background()
	tdb := testdb.Fresh(t)
	tdb.LimitCPU(t, "1")
	tdb.Unanalyzed(t)
	exec := func(sql string, args ...any) {
		t.Helper()
		_, err := tdb.Owner.Exec(ctx, sql, args...)
		require.NoError(t, err, sql)
	}
	var caller uuid.UUID
	for i := range 2 {
		user := tdb.NewUser(t, "UTC")
		if i == 0 {
			caller = user
		}
		projects := []uuid.UUID{tdb.PersonalProject(t, user)}
		require.NoError(t, tdb.AsUser(t, user, func(tx pgx.Tx) error {
			var p uuid.UUID
			err := tx.QueryRow(ctx, `SELECT gray.create_project('second')`).Scan(&p)
			projects = append(projects, p)
			return err
		}))
		exec(`INSERT INTO gray.labels (project_id, name) SELECT p, 'l' || g FROM unnest($1::uuid[]) p, generate_series(1, 20) g`,
			projects)
		exec(`INSERT INTO gray.tasks (project_id, title, description, priority, due_date, rrule, repeat_mode,
		        overdue_mode, completed_at, created_by)
			SELECT ($1::uuid[])[1 + g % 2], 't' || g, 'desc ' || g, 1 + g % 4,
			       CASE WHEN g % 5 <> 0 OR g % 11 = 0 THEN current_date + g % 30 - 15 END,
			       CASE WHEN g % 11 = 0 THEN 'FREQ=DAILY' END, CASE WHEN g % 11 = 0 THEN 'schedule' END,
			       (ARRAY['stay', 'bump_today', 'expire'])[1 + g % 3], CASE WHEN g % 6 = 0 THEN now() END, $2
			FROM generate_series(1, 5000) g`, projects, user)
		exec(`INSERT INTO gray.task_labels (task_id, label_id, project_id)
			SELECT t.id, l.id, t.project_id FROM gray.tasks t JOIN gray.labels l ON l.project_id = t.project_id
			WHERE t.created_by = $1 AND abs(hashtext(t.id::text || l.id::text)) % 4 = 0`, user)
	}
	if analyzed {
		tdb.Analyze(t)
	} else {
		tdb.RequireNoStatistics(t)
	}
	pool, err := db.Open(ctx, tdb.AppURL)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	plans := newPlanReader(t, tdb, caller)
	scaffold, err := plans.read(parseFilter(t, `true`))
	require.NoError(t, err)
	for _, where := range filters {
		expr, err := filter.Parse(where)
		if err != nil {
			t.Logf("refused: %v: %.80s", err, where)
			continue
		}
		model, err := filter.PlanNodes(where)
		require.NoError(t, err)
		plan, err := plans.read(expr)
		if err != nil {
			t.Logf("model %d; does not plan (%v): %.100s", model, err, where)
			continue
		}
		nodes := strings.Count(plan, "{") - strings.Count(scaffold, "{")
		require.NoError(t, pool.WithUser(ctx, caller, func(tx pgx.Tx) error {
			warmUp(t, ctx, tx)
			got := explainJSON(t, ctx, tx, expr)
			start := time.Now()
			ids, err := TaskIDsMatching(ctx, tx, expr, "UTC")
			elapsed := time.Since(start)
			t.Logf("model %d, plan %d nodes beyond the plan of true; planning %.1f ms, execution %.1f ms, JIT %v; "+
				"through TaskIDsMatching %v, %d ids, err %v; %d bytes: %.100s",
				model, nodes, got.PlanningMS, got.ExecutionMS, got.JIT, elapsed.Round(100*time.Microsecond), len(ids), err,
				len(where), where)
			return nil
		}))
	}
}
