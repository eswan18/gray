//go:build measure

package ops_test

import (
	"context"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/db"
	"github.com/eswan18/gray/api/internal/ops"
	"github.com/eswan18/gray/api/internal/rules"
	"github.com/eswan18/gray/api/internal/testdb"
)

// A repeating task's track record (GET /api/v1/tasks/{ref}/record),
// measured by hand, never in CI, on the track record design's section 6.3
// seed: another user's daily task with 20,000 events, seeded first; the
// caller's daily task with about 2,000 events over five and a half years
// (completed each day, skipped every tenth, nothing every 23rd, a
// completion undone and redone every 37th); and 30 other tasks of the
// caller's with 20 events each. Each statistics state is its own database,
// its container held to GRAY_MEASURE_CPUS CPUs (default 1), on a pool
// opened by db.Open, as the server's: TaskRecord and, for scale, GetTask of
// the same task, each the median of measureRecordRuns. Beside them, the Go
// side alone (rules.Record): 2,000 daily completions each a day late,
// after today, over 4,000 days, and 2,000 weekly-on-Monday completions
// each eight days late. Run:
//
//	cd api && GRAY_MEASURE_CPUS=1 GOMAXPROCS=1 GRAY_REQUIRE_DOCKER=1 go test -tags measure -count=1 \
//	    -timeout 30m -run '^TestMeasureTrackRecord$' -v ./internal/ops/
func TestMeasureTrackRecord(t *testing.T) {
	cpus := os.Getenv("GRAY_MEASURE_CPUS")
	if cpus == "" {
		cpus = "1"
	}
	for _, analyzed := range []bool{false, true} {
		t.Run(map[bool]string{false: "unanalyzed", true: "analyzed"}[analyzed], func(t *testing.T) {
			measureTrackRecord(t, cpus, analyzed)
		})
	}
	t.Run("rules.Record alone", measureRecordInGo)
}

// measureRecordRuns is how many times each operation runs.
const measureRecordRuns = 41

func measureTrackRecord(t *testing.T, cpus string, analyzed bool) {
	ctx := context.Background()
	tdb := testdb.Fresh(t)
	tdb.LimitCPU(t, cpus)
	tdb.Unanalyzed(t)
	other := tdb.NewUser(t, "UTC")
	caller := tdb.NewUser(t, "UTC")
	seed := func(user uuid.UUID, days, every int) uuid.UUID {
		var id uuid.UUID
		require.NoError(t, tdb.Owner.QueryRow(ctx, `
			INSERT INTO gray.tasks (project_id, title, due_date, rrule, repeat_mode, overdue_mode, created_by, created_at)
			SELECT personal_project_id, 'daily', current_date, 'FREQ=DAILY', 'schedule', 'stay', id,
			       now() - make_interval(days => $2 + 1)
			FROM gray.users WHERE id = $1 RETURNING id`, user, days).Scan(&id))
		_, err := tdb.Owner.Exec(ctx, `
			INSERT INTO gray.task_events (task_id, project_id, kind, occurrence_date, actor_id, occurred_at, rolled_forward)
			SELECT t.id, t.project_id, e.kind, current_date - g, $2, (current_date - g) + time '12:00' + e.n * interval '1 minute', false
			FROM gray.tasks t, generate_series(1, $3::integer) g
			CROSS JOIN LATERAL (VALUES
			    (0, CASE WHEN g % 10 = 0 THEN 'skipped' ELSE 'completed' END),
			    (1, CASE WHEN g % 37 = 0 THEN 'reopened' END),
			    (2, CASE WHEN g % 37 = 0 THEN 'completed' END)) AS e(n, kind)
			WHERE t.id = $1 AND e.kind IS NOT NULL AND g % $4 <> 0`, id, user, days, every)
		require.NoError(t, err)
		return id
	}
	seed(other, 20_000, 1_000_000)
	task := seed(caller, 1_950, 23)
	for range 30 {
		seed(caller, 20, 1_000_000)
	}
	if analyzed {
		_, err := tdb.Owner.Exec(ctx, `VACUUM (ANALYZE) gray.users, gray.projects, gray.project_members, gray.tasks,
			gray.task_events`)
		require.NoError(t, err)
	} else {
		tdb.RequireNoStatistics(t)
	}
	var events, all int
	require.NoError(t, tdb.Owner.QueryRow(ctx, `SELECT count(*) FILTER (WHERE task_id = $1), count(*) FROM gray.task_events`,
		task).Scan(&events, &all))
	t.Logf("the caller's task's events: %d, every event: %d", events, all)

	pool, err := db.Open(ctx, tdb.AppURL)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	o := ops.New(pool)
	r, err := o.TaskRecord(ctx, caller, task.String())
	require.NoError(t, err)
	t.Logf("the record: last 30 days %+v, last 365 days %+v", r.Last30, r.Last365)

	median := func(name string, run func() error) {
		var times []time.Duration
		for range measureRecordRuns {
			start := time.Now()
			require.NoError(t, run(), name)
			times = append(times, time.Since(start))
		}
		slices.Sort(times)
		t.Logf("%s: median %v of %d (fastest %v, slowest %v), at %s CPU", name, times[len(times)/2], len(times),
			times[0], times[len(times)-1], cpus)
	}
	median("TaskRecord", func() error { _, err := o.TaskRecord(ctx, caller, task.String()); return err })
	median("GetTask", func() error { _, err := o.GetTask(ctx, caller, task.String()); return err })
}

// measureRecordInGo times rules.Record on the two histories of design 6.3
// whose every completion passes over dates, so that every one is a span
// of the walk.
func measureRecordInGo(t *testing.T) {
	today := rules.Date(2026, 12, 6)
	history := func(rule string, first time.Time, step, late int) (rules.RecordTask, []rules.RecordEvent) {
		var events []rules.RecordEvent
		on := first
		for range 2000 {
			events = append(events, rules.RecordEvent{Kind: rules.EventCompleted, On: on, Day: on.AddDate(0, 0, late),
				Current: true})
			on = on.AddDate(0, 0, step)
		}
		return rules.RecordTask{Rule: rule, Mode: rules.RepeatAfterToday, OverdueMode: rules.OverdueStay, Due: on,
			Since: first, Today: today}, events
	}
	for _, c := range []struct {
		name             string
		rule             string
		first            time.Time
		step, late, runs int
	}{
		{"2,000 daily completions each a day late", "FREQ=DAILY", today.AddDate(0, 0, -4000), 2, 1, 41},
		{"2,000 weekly-on-Monday completions each eight days late", "FREQ=WEEKLY;BYDAY=MO", rules.Date(1988, 2, 1), 14, 8, 41},
	} {
		task, events := history(c.rule, c.first, c.step, c.late)
		var times []time.Duration
		for range c.runs {
			start := time.Now()
			_, err := rules.Record(task, events)
			require.NoError(t, err)
			times = append(times, time.Since(start))
		}
		slices.Sort(times)
		t.Logf("%s: median %v of %d", c.name, times[len(times)/2], len(times))
	}
}
