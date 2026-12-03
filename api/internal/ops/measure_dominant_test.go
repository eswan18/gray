//go:build measure

package ops_test

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/db"
	"github.com/eswan18/gray/api/internal/filter"
	"github.com/eswan18/gray/api/internal/ops"
	"github.com/eswan18/gray/api/internal/store"
	"github.com/eswan18/gray/api/internal/testdb"
	"github.com/eswan18/gray/api/wire"
)

// This file is a second measurement made by hand for decision D6 (design
// section 12.2), never in CI. TestMeasureSequentialScansOff (section 12.1)
// compared identical plans of gray.tasks: in its fixture Postgres never
// chose a sequential scan of the table under either setting. The risk of
// the setting is the opposite shape to the one it was made for: a caller
// who owns nearly all of gray.tasks, as the one user in production does,
// for whom a sequential scan is the right plan and forbidding it may cost.
//
// So here one user owns about 95% of the table, at 2,000, 20,000 and
// 60,000 tasks in three projects, beside five small users. Each size and
// statistics state is its own database. Every operation runs 15 times on a
// pool whose sessions start with enable_seqscan off and 15 times on one with
// the default, alternating, at one CPU; and one recorded call's statements
// are replayed with EXPLAIN (ANALYZE) under each setting, for the plans and
// the rows read from gray.tasks. Both pools run with JIT off, as every
// request transaction will once Task 3 is in (D9), so that a plan's crossing
// jit_above_cost under one setting and not the other is not taken for the
// scan's cost.
//
// The code is this tree's: Tasks 3 to 5 are not built. The list is measured
// through ops (the roll, the default filter and today's list statement) and
// as statements on their own: today's (store.ListTasks) and the design's
// appendix B, run directly. The filters run as store.TaskIDsMatching runs
// them, first against today's api.tasks and then behind the fence, which
// the measurement adds to its database with appendix A's step 6 as Task 4
// will. Then the writes of section 12.1, with the targets they use up.
// Last, as an option the design does not include, a partial index of
// roll-forward's candidates, with the two rolls and the get measured again.
//
// Run one size at a time, each in its own test binary and so its own
// container, with no other test binary running:
//
//	cd api && GRAY_MEASURE_SIZES=2000 GOMAXPROCS=1 GRAY_REQUIRE_DOCKER=1 go test -tags measure -count=1 \
//	    -timeout 60m -run '^TestMeasureDominantCaller$' -v ./internal/ops/

// dominantOthers is how many small users share the database with the
// dominant one, and dominantShare the dominant one's share of gray.tasks.
const (
	dominantOthers = 5
	dominantShare  = 0.95
)

func TestMeasureDominantCaller(t *testing.T) {
	sizes := []int{2000, 20000, 60000}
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
			state := "unanalyzed"
			if analyzed {
				state = "analyzed"
			}
			t.Run(fmt.Sprintf("%d/%s", size, state), func(t *testing.T) { measureDominant(t, size, analyzed) })
		}
	}
}

// dominantFixture is the dominant caller's data.
type dominantFixture struct {
	caller    uuid.UUID
	callerIdp string
	projects  []uuid.UUID // the caller's three, the personal one first
	rolls     []uuid.UUID // 200 overdue bump_next tasks in projects[0]
	sample    uuid.UUID   // a live, open task of the caller's
	tasks     int         // the caller's tasks, deleted ones included
	others    int         // the other users' tasks
}

// domResult is one operation's measurement.
type domResult struct {
	name              string
	on, off           time.Duration
	onTimes, offTimes []time.Duration
	errs              map[string]string
	plans             operationPlans
}

func measureDominant(t *testing.T, size int, analyzed bool) {
	ctx := context.Background()
	tdb := testdb.Fresh(t)
	tdb.LimitCPU(t, "1")
	tdb.Unanalyzed(t)
	d := seedDominant(t, tdb, size)
	settle := func() {
		t.Helper()
		if analyzed {
			// VACUUM as well as ANALYZE, so that autovacuum, which the
			// inserts would wake, has nothing left to do while the
			// measurement runs; it also sets the visibility map, as in a
			// database autovacuum keeps.
			_, err := tdb.Owner.Exec(ctx, `VACUUM (ANALYZE) gray.users, gray.projects, gray.project_members,
				gray.tasks, gray.task_events, gray.labels, gray.task_labels, gray.comments, gray.filters`)
			require.NoError(t, err)
		} else {
			tdb.RequireNoStatistics(t)
		}
	}
	settle()
	t.Logf("host at start: %s", hostLoad())
	var jit bool
	require.NoError(t, tdb.Owner.QueryRow(ctx, `SELECT pg_jit_available()`).Scan(&jit))
	var share float64
	require.NoError(t, tdb.Owner.QueryRow(ctx,
		`SELECT avg((created_by = $1)::int) FROM gray.tasks`, d.caller).Scan(&share))
	t.Logf("the caller's tasks: %d (deleted included), the others': %d, the caller's share of gray.tasks: %.3f; pg_jit_available: %v",
		d.tasks, d.others, share, jit)

	pools := map[string]*db.Pool{}
	opsOf := map[string]*ops.Ops{}
	for _, setting := range []string{"on", "off"} {
		p, err := db.Open(ctx, withSettings(t, tdb.AppURL, setting))
		require.NoError(t, err)
		t.Cleanup(p.Close)
		requireSeqScan(t, ctx, p, setting)
		o := ops.New(p)
		ops.UnlimitedRollTime(o)
		pools[setting], opsOf[setting] = p, o
	}
	rec := &recorder{}
	recPool := recordingPoolJITOff(t, tdb, rec)
	recOps := ops.New(recPool)
	ops.UnlimitedRollTime(recOps)

	reads, fenced := dominantReads(t, ctx, tdb, pools["on"], d)
	var results []domResult
	for _, m := range reads {
		results = append(results, measureOne(t, ctx, m, pools, opsOf, rec, recPool, recOps))
	}
	_, err := tdb.Owner.Exec(ctx, appendixAFenceSQL)
	require.NoError(t, err, "the fence")
	for _, m := range fenced {
		results = append(results, measureOne(t, ctx, m, pools, opsOf, rec, recPool, recOps))
	}

	f := seedDominantWrites(t, tdb, d)
	settle()
	for _, m := range measurements(tdb, f) {
		if strings.HasPrefix(m.name, "roll forward") {
			continue // measured above, on the caller's three projects
		}
		results = append(results, measureOne(t, ctx, m, pools, opsOf, rec, recPool, recOps))
	}

	// An option, not the design: a partial index of roll-forward's
	// candidates, which its read could reach in place of every one of the
	// caller's tasks. Measured last, on the same database, with the reads
	// that roll forward.
	_, err = tdb.Owner.Exec(ctx, `CREATE INDEX measure_roll_candidates ON gray.tasks (project_id, due_date)
		WHERE deleted_at IS NULL AND completed_at IS NULL AND overdue_mode = 'bump_next' AND rrule IS NOT NULL`)
	require.NoError(t, err)
	settle()
	for _, m := range reads {
		if strings.HasPrefix(m.name, "roll forward") || strings.HasPrefix(m.name, "get a task") {
			m.name += ", with a partial index of roll-forward's candidates (an option)"
			results = append(results, measureOne(t, ctx, m, pools, opsOf, rec, recPool, recOps))
		}
	}
	t.Logf("host at end: %s", hostLoad())
	logDominant(t, results)
}

// measureOne measures m: one recorded call with the setting off, its
// statements replayed under each setting, then measureRuns calls with each
// setting, alternating. An error in a timed call is counted, not fatal.
func measureOne(t *testing.T, ctx context.Context, m measured, pools map[string]*db.Pool, opsOf map[string]*ops.Ops,
	rec *recorder, recPool *db.Pool, recOps *ops.Ops) domResult {
	t.Helper()
	if m.before != nil {
		m.before(t)
	}
	rec.start()
	err := m.run(ctx, recOps, recPool, measureTargets-1)
	sent := rec.stop()
	assert.NoError(t, err, "%s, the recorded call", m.name)
	if m.before != nil {
		m.before(t)
	}
	r := domResult{name: m.name, errs: map[string]string{}, plans: comparePlans(t, ctx, pools, sent)}
	times := map[string][]time.Duration{}
	for i := range measureRuns {
		order := []string{"on", "off"}
		if i%2 == 1 {
			order = []string{"off", "on"}
		}
		for slot, setting := range order {
			if m.before != nil {
				m.before(t)
			}
			start := time.Now()
			err := m.run(ctx, opsOf[setting], pools[setting], 2*i+slot)
			times[setting] = append(times[setting], time.Since(start))
			if err != nil && r.errs[setting] == "" {
				r.errs[setting] = err.Error()
			}
		}
	}
	r.onTimes, r.offTimes = times["on"], times["off"]
	r.on, r.off = median(times["on"]), median(times["off"])
	return r
}

// dominantReads are the reads measured before the fence, and the filters
// measured again behind it.
func dominantReads(t *testing.T, ctx context.Context, tdb *testdb.DB, p *db.Pool, d *dominantFixture) (reads, fenced []measured) {
	t.Helper()
	parse := func(where string) filter.Expr {
		t.Helper()
		e, err := filter.Parse(where)
		require.NoError(t, err, where)
		return e
	}
	// The ids the list statements are given: the default filter's, and
	// every task the caller sees through api.tasks, as many as a filter may
	// match.
	var defaultIDs, allIDs, pageIDs []uuid.UUID
	var visible int
	require.NoError(t, p.WithUser(ctx, d.caller, func(tx pgx.Tx) error {
		var err error
		if defaultIDs, err = store.TaskIDsMatching(ctx, tx, parse(filter.DefaultTaskFilter), "UTC"); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT id FROM api.tasks ORDER BY id LIMIT $1`, store.MaxFilterMatches)
		if err != nil {
			return err
		}
		if allIDs, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID]); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM api.tasks`).Scan(&visible); err != nil {
			return err
		}
		page, err := store.ListTasks(ctx, tx, defaultIDs, nil, store.Page{Limit: 200})
		if err != nil {
			return err
		}
		for _, task := range page {
			pageIDs = append(pageIDs, task.ID)
		}
		// Appendix B gives today's page, short ids included.
		rows, err = tx.Query(ctx, appendixBListSQL, defaultIDs, (*uuid.UUID)(nil), "", false, 200, 0)
		if err != nil {
			return err
		}
		type idShort struct {
			id    uuid.UUID
			short string
		}
		var b []idShort
		for rows.Next() {
			v, err := rows.Values()
			if err != nil {
				return err
			}
			var id uuid.UUID
			switch x := v[0].(type) {
			case [16]byte:
				id = x
			case string:
				id = uuid.MustParse(x)
			}
			b = append(b, idShort{id, fmt.Sprint(v[1])})
		}
		if err := rows.Err(); err != nil {
			return err
		}
		require.Len(t, b, len(page), "appendix B's page")
		for i := range b {
			require.Equal(t, page[i].ID, b[i].id, "appendix B's page, row %d", i)
			require.Equal(t, page[i].ShortID, b[i].short, "appendix B's short id, row %d", i)
		}
		return nil
	}))
	t.Logf("default filter: %d ids; api.tasks: %d rows visible, %d given to the list after true", len(defaultIDs), visible, len(allIDs))

	resetRolls := func(t *testing.T) {
		t.Helper()
		_, err := tdb.Owner.Exec(context.Background(),
			`UPDATE gray.tasks SET due_date = current_date - 3 WHERE id = ANY($1)`, d.rolls)
		require.NoError(t, err)
	}
	inTx := func(fn func(ctx context.Context, tx pgx.Tx) error) func(context.Context, *ops.Ops, *db.Pool, int) error {
		return func(ctx context.Context, _ *ops.Ops, p *db.Pool, _ int) error {
			return p.WithUser(ctx, d.caller, func(tx pgx.Tx) error { return fn(ctx, tx) })
		}
	}
	readAll := func(sql string, args ...any) func(context.Context, *ops.Ops, *db.Pool, int) error {
		return inTx(func(ctx context.Context, tx pgx.Tx) error {
			rows, err := tx.Query(ctx, sql, args...)
			if err != nil {
				return err
			}
			for rows.Next() {
				if _, err := rows.Values(); err != nil {
					rows.Close()
					return err
				}
			}
			return rows.Err()
		})
	}
	todaysList := func(ids []uuid.UUID, limit int) func(context.Context, *ops.Ops, *db.Pool, int) error {
		return inTx(func(ctx context.Context, tx pgx.Tx) error {
			_, err := store.ListTasks(ctx, tx, ids, nil, store.Page{Limit: limit})
			return err
		})
	}
	filterRun := func(where string) func(context.Context, *ops.Ops, *db.Pool, int) error {
		expr := parse(where)
		return inTx(func(ctx context.Context, tx pgx.Tx) error {
			_, err := store.TaskIDsMatching(ctx, tx, expr, "UTC")
			if errors.Is(err, store.ErrTooManyMatches) {
				return nil // the 50,001-id fetch
			}
			return err
		})
	}
	listOps := func(limit int) func(context.Context, *ops.Ops, *db.Pool, int) error {
		return func(ctx context.Context, o *ops.Ops, _ *db.Pool, _ int) error {
			_, err := o.ListTasks(ctx, d.caller, wire.TaskListParams{ListParams: wire.ListParams{Limit: limit}})
			return err
		}
	}
	trueName := "filter `true`"
	if visible > store.MaxFilterMatches {
		trueName = "filter `true` (the 50,001-id fetch: too many)"
	}
	filters := []struct{ name, where string }{
		{trueName, `true`},
		{"filter `priority <= 2` (about half)", `priority <= 2`},
		{"filter `id = '<a task>'` (one)", fmt.Sprintf(`id = '%s'`, d.sample)},
		{"filter `'l03' = ANY(labels)`", `'l03' = ANY(labels)`},
	}

	reads = []measured{
		{name: "roll forward, 200 to move", before: resetRolls, run: func(ctx context.Context, o *ops.Ops, _ *db.Pool, _ int) error {
			_, err := o.RollOverdue(ctx, d.caller)
			return err
		}},
		{name: "roll forward, none to move", run: func(ctx context.Context, o *ops.Ops, _ *db.Pool, _ int) error {
			_, err := o.RollOverdue(ctx, d.caller)
			return err
		}},
		{name: "list through ops, default filter, page 200", run: listOps(200)},
		{name: "list through ops, default filter, page 1,000", run: listOps(1000)},
		{name: "get a task through ops", run: func(ctx context.Context, o *ops.Ops, _ *db.Pool, _ int) error {
			_, err := o.GetTask(ctx, d.caller, d.sample.String())
			return err
		}},
		{name: fmt.Sprintf("list statement today, default filter's %d ids, page 200", len(defaultIDs)), run: todaysList(defaultIDs, 200)},
		{name: "list statement today, default filter's ids, page 1,000", run: todaysList(defaultIDs, 1000)},
		{name: "list statement, appendix B, default filter's ids, page 200",
			run: readAll(appendixBListSQL, defaultIDs, (*uuid.UUID)(nil), "", false, 200, 0)},
		{name: "list statement, appendix B, default filter's ids, page 1,000",
			run: readAll(appendixBListSQL, defaultIDs, (*uuid.UUID)(nil), "", false, 1000, 0)},
		{name: "short-id window (appendix B's), a page of 200", run: readAll(appendixBWindowSQL, pageIDs)},
		{name: fmt.Sprintf("list statement today after `true`, %d ids, page 200", len(allIDs)), run: todaysList(allIDs, 200)},
		{name: "list statement, appendix B, after `true`, page 200",
			run: readAll(appendixBListSQL, allIDs, (*uuid.UUID)(nil), "", false, 200, 0)},
	}
	for _, f := range filters {
		reads = append(reads, measured{name: f.name, run: filterRun(f.where)})
		fenced = append(fenced, measured{name: f.name + ", behind the fence", run: filterRun(f.where)})
	}
	return reads, fenced
}

// seedDominant seeds, as the owner: the caller, size tasks over three
// projects (half, a third and a sixth), with 15 labels in each project, and
// five users with size/19 tasks between them, each in a personal project
// with five labels. Every user's tasks are a mix: 60% completed, 8% overdue,
// 10% repeating, 12% due later, 7% undated, 3% not ready yet, with
// priorities 1 to 4 in turn; a third carry one or two labels, and 3% are
// deleted. 200 more of the caller's are overdue bump_next tasks for
// roll-forward.
func seedDominant(t *testing.T, tdb *testdb.DB, size int) *dominantFixture {
	t.Helper()
	ctx := context.Background()
	owner := tdb.Owner
	exec := func(sql string, args ...any) {
		t.Helper()
		_, err := owner.Exec(ctx, sql, args...)
		require.NoError(t, err, sql)
	}
	ids := func(sql string, args ...any) []uuid.UUID {
		t.Helper()
		rows, err := owner.Query(ctx, sql, args...)
		require.NoError(t, err, sql)
		out, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		require.NoError(t, err, sql)
		return out
	}
	tasks := func(user uuid.UUID, projects []uuid.UUID, n int) {
		t.Helper()
		// b is a bucket, 0 to 99, independent of g's turns.
		exec(`INSERT INTO gray.tasks (project_id, title, description, priority, due_date, ready_date, rrule,
			    repeat_mode, overdue_mode, completed_at, created_by, created_at)
			SELECT ($1::uuid[])[1 + (CASE WHEN g % 6 < 3 THEN 0 WHEN g % 6 < 5 THEN 1 ELSE 2 END) % array_length($1::uuid[], 1)],
			       'task ' || g || ' ' || left(md5(g::text), 6 + g % 20),
			       CASE WHEN g % 2 = 0 THEN 'Notes on task ' || g || ': ' || repeat(md5(g::text) || ' ', 1 + g % 6) END,
			       1 + g % 4,
			       CASE WHEN b < 60 AND g % 2 = 0 THEN current_date - 1 - g % 700
			            WHEN b BETWEEN 60 AND 67 THEN current_date - 1 - g % 60
			            WHEN b BETWEEN 68 AND 77 THEN current_date + g % 7
			            WHEN b BETWEEN 78 AND 89 THEN current_date + 1 + g % 90 END,
			       CASE WHEN b >= 97 THEN current_date + 5 + g % 30 END,
			       CASE WHEN b BETWEEN 68 AND 77 THEN CASE WHEN g % 2 = 0 THEN 'FREQ=WEEKLY' ELSE 'FREQ=DAILY' END END,
			       CASE WHEN b BETWEEN 68 AND 77 THEN 'schedule' END,
			       'stay',
			       CASE WHEN b < 60 THEN least(now() - make_interval(days => g % 730) + make_interval(days => g % 30), now()) END,
			       $2,
			       now() - make_interval(days => g % 730, secs => g % 86400)
			FROM (SELECT g, (hashtext('b' || g) & 2147483647) % 100 AS b FROM generate_series(1, $3::integer) g) s`,
			projects, user, n)
	}
	labels := func(projects []uuid.UUID, n int) {
		t.Helper()
		exec(`INSERT INTO gray.labels (project_id, name)
			SELECT p, 'l' || lpad(g::text, 2, '0') FROM unnest($1::uuid[]) p, generate_series(1, $2::integer) g`, projects, n)
	}
	link := func(user uuid.UUID, n int) {
		t.Helper()
		exec(`INSERT INTO gray.task_labels (task_id, label_id, project_id)
			SELECT t.id, l.id, t.project_id
			FROM (SELECT id, project_id, (hashtext('l' || id::text) & 2147483647) AS h
			      FROM gray.tasks WHERE created_by = $1) t
			JOIN (SELECT id, project_id, row_number() OVER (PARTITION BY project_id ORDER BY name) - 1 AS k
			      FROM gray.labels) l
			  ON l.project_id = t.project_id AND t.h % 3 = 0 AND l.k IN ((t.h / 3) % $2::integer, (t.h / 45) % $2::integer)`,
			user, n)
	}
	createProjects := func(user uuid.UUID, prefix string, n int) []uuid.UUID {
		t.Helper()
		var out []uuid.UUID
		require.NoError(t, tdb.AsUser(t, user, func(tx pgx.Tx) error {
			rows, err := tx.Query(ctx, `SELECT gray.create_project($1::text || g) FROM generate_series(1, $2::integer) g`, prefix, n)
			if err != nil {
				return err
			}
			out, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
			return err
		}))
		return out
	}

	d := &dominantFixture{caller: tdb.NewUser(t, "UTC"), tasks: size}
	require.NoError(t, owner.QueryRow(ctx, `SELECT idp_user_id FROM gray.users WHERE id = $1`, d.caller).Scan(&d.callerIdp))
	d.projects = append([]uuid.UUID{tdb.PersonalProject(t, d.caller)}, createProjects(d.caller, "project ", 2)...)
	labels(d.projects, 15)
	tasks(d.caller, d.projects, size-200)
	exec(`INSERT INTO gray.tasks (project_id, title, due_date, rrule, repeat_mode, overdue_mode, created_by)
		SELECT $1, 'roll-' || g, current_date - 3, 'FREQ=DAILY', 'schedule', 'bump_next', $2
		FROM generate_series(1, 200) g`, d.projects[0], d.caller)
	d.rolls = ids(`SELECT id FROM gray.tasks WHERE created_by = $1 AND title LIKE 'roll-%'`, d.caller)
	link(d.caller, 15)

	each := int(float64(size)*(1-dominantShare)/dominantShare) / dominantOthers
	for range dominantOthers {
		u := tdb.NewUser(t, "UTC")
		p := []uuid.UUID{tdb.PersonalProject(t, u)}
		labels(p, 5)
		tasks(u, p, each)
		link(u, 5)
		d.others += each
	}
	// Deleted rows are inserted live and then soft-deleted, as everywhere.
	exec(`UPDATE gray.tasks SET deleted_at = now()
		WHERE title LIKE 'task %' AND (hashtext('d' || id::text) & 2147483647) % 100 < 3`)
	require.NoError(t, owner.QueryRow(ctx, `SELECT id FROM gray.tasks
		WHERE created_by = $1 AND title LIKE 'task %' AND completed_at IS NULL AND deleted_at IS NULL
		  AND due_date IS NULL AND ready_date IS NULL
		ORDER BY id LIMIT 1`, d.caller).Scan(&d.sample))
	return d
}

// seedDominantWrites gives the writes of section 12.1 what they use up, in
// the caller's first project: measureTargets tasks of each kind, the
// plain, movelabels and setlabels ones with two labels, the plain and
// movelabels ones with a comment and the movelabels ones with an event;
// labels to delete, each on 20 of the caller's tasks; and projects to
// delete, with 10 tasks each.
func seedDominantWrites(t *testing.T, tdb *testdb.DB, d *dominantFixture) *measureFixture {
	t.Helper()
	ctx := context.Background()
	owner := tdb.Owner
	exec := func(sql string, args ...any) {
		t.Helper()
		_, err := owner.Exec(ctx, sql, args...)
		require.NoError(t, err, sql)
	}
	ids := func(sql string, args ...any) []uuid.UUID {
		t.Helper()
		rows, err := owner.Query(ctx, sql, args...)
		require.NoError(t, err, sql)
		out, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		require.NoError(t, err, sql)
		return out
	}
	p0 := d.projects[0]
	f := &measureFixture{caller: d.caller, callerIdp: d.callerIdp, projects: d.projects,
		targets: map[string][]uuid.UUID{}, rolls: d.rolls}
	f.labels = ids(`SELECT id FROM gray.labels WHERE project_id = $1 AND name LIKE 'l%' ORDER BY name`, p0)
	for _, kind := range []string{"plain", "complete", "delete", "move", "movelabels", "setlabels"} {
		exec(`INSERT INTO gray.tasks (project_id, title, overdue_mode, created_by)
			SELECT $1, $2 || '-' || g, 'stay', $3 FROM generate_series(1, $4::integer) g`,
			p0, kind, d.caller, measureTargets)
	}
	exec(`INSERT INTO gray.tasks (project_id, title, due_date, rrule, repeat_mode, overdue_mode, created_by)
		SELECT $1, 'skip-' || g, current_date, 'FREQ=DAILY', 'schedule', 'stay', $2
		FROM generate_series(1, $3::integer) g`, p0, d.caller, measureTargets)
	for _, kind := range []string{"plain", "complete", "delete", "move", "movelabels", "setlabels", "skip"} {
		f.targets[kind] = ids(`SELECT id FROM gray.tasks WHERE created_by = $1 AND title LIKE $2 || '-%'
			ORDER BY id LIMIT $3`, d.caller, kind, measureTargets)
	}
	exec(`INSERT INTO gray.task_labels (task_id, label_id, project_id)
		SELECT t.id, l.id, t.project_id
		FROM (SELECT id, project_id, split_part(title, '-', 2)::integer AS n FROM gray.tasks
		      WHERE created_by = $1 AND split_part(title, '-', 1) IN ('plain', 'movelabels', 'setlabels')) t
		JOIN (SELECT id, project_id, row_number() OVER (ORDER BY name) - 1 AS k
		      FROM gray.labels WHERE project_id = $2 AND name LIKE 'l%') l
		  ON l.k IN (t.n % 15, (t.n + 7) % 15)`, d.caller, p0)
	exec(`INSERT INTO gray.comments (task_id, project_id, author_id, body)
		SELECT id, project_id, $1, 'a comment' FROM gray.tasks
		WHERE created_by = $1 AND split_part(title, '-', 1) IN ('plain', 'movelabels')`, d.caller)
	exec(`INSERT INTO gray.task_events (task_id, project_id, kind, actor_id)
		SELECT id, project_id, 'completed', $1 FROM gray.tasks
		WHERE created_by = $1 AND title LIKE 'movelabels-%'`, d.caller)
	f.gone = ids(`INSERT INTO gray.labels (project_id, name)
		SELECT $1, 'gone-' || g FROM generate_series(1, $2::integer) g RETURNING id`, p0, measureTargets)
	exec(`INSERT INTO gray.task_labels (task_id, label_id, project_id)
		SELECT p.id, g.id, $1
		FROM (SELECT id, row_number() OVER (ORDER BY id) AS n FROM unnest($2::uuid[]) id) g
		JOIN (SELECT id, row_number() OVER (ORDER BY id) AS n FROM gray.tasks
		      WHERE project_id = $1 AND title LIKE 'task %' AND deleted_at IS NULL) p
		  ON p.n BETWEEN (g.n - 1) * 10 + 1 AND (g.n - 1) * 10 + 20`, p0, f.gone)
	var doomed []uuid.UUID
	require.NoError(t, tdb.AsUser(t, d.caller, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT gray.create_project('doomed-' || g) FROM generate_series(1, $1::integer) g`, measureTargets)
		if err != nil {
			return err
		}
		doomed, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		return err
	}))
	f.doomed = doomed
	exec(`INSERT INTO gray.tasks (project_id, title, overdue_mode, created_by)
		SELECT p, 'doomed task', 'stay', $2 FROM unnest($1::uuid[]) p, generate_series(1, 10)`, f.doomed, d.caller)
	return f
}

// withSettings is appURL with sessions that start with enable_seqscan set
// to setting and JIT off.
func withSettings(t *testing.T, appURL, setting string) string {
	t.Helper()
	u, err := url.Parse(appURL)
	require.NoError(t, err)
	q := u.Query()
	q.Set("options", "-c enable_seqscan="+setting+" -c jit=off")
	// As withSeqScan: pgx passes a "+" on to Postgres as it is.
	u.RawQuery = strings.ReplaceAll(q.Encode(), "+", "%20")
	return u.String()
}

// recordingPoolJITOff is recordingPool with JIT off too.
func recordingPoolJITOff(t *testing.T, tdb *testdb.DB, rec *recorder) *db.Pool {
	t.Helper()
	cfg, err := pgxpool.ParseConfig(tdb.AppURL)
	require.NoError(t, err)
	cfg.MaxConns = 2
	cfg.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeExec
	cfg.ConnConfig.RuntimeParams["enable_seqscan"] = "off"
	cfg.ConnConfig.RuntimeParams["jit"] = "off"
	cfg.ConnConfig.Tracer = rec
	cfg.AfterConnect = func(_ context.Context, conn *pgx.Conn) error {
		conn.TypeMap().RegisterDefaultPgType(uuid.UUID{}, "uuid")
		conn.TypeMap().RegisterDefaultPgType([]uuid.UUID{}, "_uuid")
		return nil
	}
	raw, err := pgxpool.NewWithConfig(context.Background(), cfg)
	require.NoError(t, err)
	t.Cleanup(raw.Close)
	return db.FromPgxPool(raw)
}

// hostLoad is the host's load averages and how many containers run.
func hostLoad() string {
	load, _ := exec.Command("sysctl", "-n", "vm.loadavg").Output()
	ctrs, _ := exec.Command("docker", "ps", "-q").Output()
	return fmt.Sprintf("load %s, %d containers", strings.TrimSpace(string(load)), len(strings.Fields(string(ctrs))))
}

// tasksScans names the scans of gray.tasks and its indexes in plans, with
// how many times each appears.
func tasksScans(plans []statementPlan) string {
	n := map[string]int{}
	for _, sp := range plans {
		for _, s := range sp.scans {
			if strings.HasSuffix(s, " on tasks") || strings.Contains(s, " on tasks using ") || strings.Contains(s, " using tasks_") {
				s = strings.Replace(strings.Replace(s, " on tasks", "", 1), " using ", " ", 1)
				n[s]++
			}
		}
	}
	keys := make([]string, 0, len(n))
	for k := range n {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for i, k := range keys {
		keys[i] = fmt.Sprintf("%s ×%d", k, n[k])
	}
	if len(keys) == 0 {
		return "none"
	}
	return strings.Join(keys, ", ")
}

func logDominant(t *testing.T, results []domResult) {
	t.Helper()
	table := []string{
		"| Operation | On (ms) | Off (ms) | Off/on | Off − on (ms) | On p25–p75 (min–max) | Off p25–p75 (min–max) | gray.tasks rows read, on / off | Plans changed | Verdict |",
		"|---|---|---|---|---|---|---|---|---|---|",
	}
	var scans, details []string
	for _, r := range results {
		verdict := "same within 25% + 1 ms"
		switch {
		case r.off > r.on*5/4+time.Millisecond:
			verdict = "SLOWER off"
		case r.on > r.off*5/4+time.Millisecond:
			verdict = "faster off"
		}
		if slices.Max(r.onTimes) > time.Second || slices.Max(r.offTimes) > time.Second {
			verdict += "; over 1 s"
		}
		for _, s := range []string{"on", "off"} {
			if r.errs[s] != "" {
				verdict += fmt.Sprintf("; error with it %s: %s", s, summary(r.errs[s]))
			}
		}
		table = append(table, fmt.Sprintf("| %s | %.2f | %.2f | %.2f | %+.2f | %s | %s | %s / %s | %d of %d | %s |",
			r.name, ms(r.on), ms(r.off), float64(r.off)/float64(r.on), ms(r.off)-ms(r.on),
			spread(r.onTimes), spread(r.offTimes), r.plans.tasksRead["on"], r.plans.tasksRead["off"],
			r.plans.changed, len(r.plans.sent), verdict))
		scans = append(scans, fmt.Sprintf("- %s: on %s; off %s", r.name, tasksScans(r.plans.plans["on"]), tasksScans(r.plans.plans["off"])))
		details = append(details, r.plans.describe(r.name)...)
	}
	t.Logf("\n%s", strings.Join(table, "\n"))
	t.Logf("\nScans of gray.tasks, by setting:\n%s", strings.Join(scans, "\n"))
	t.Logf("\nEvery scan, and each statement whose plan changed:\n%s", strings.Join(details, "\n"))
}

// The list as appendix B of the design gives it, run directly: today's
// myProjects, taskColumns and taskListOrder (internal/store/tasks.go) are
// copied here, as Task 5 will use them.
const (
	domMyProjects = `my_projects AS MATERIALIZED (
    SELECT pm.project_id FROM gray.project_members pm
    WHERE pm.user_id = gray.current_user_id() AND pm.deleted_at IS NULL
)`
	domTaskColumns = `t.id, s.short_id, t.project_id, t.project_name, t.title, t.description, t.priority,
    t.due_date, t.display_due_date, t.due_time, t.ready_date, t.ready_lead_days, t.rrule, t.repeat_mode,
    t.overdue_mode, t.completed_at, t.labels, t.label_ids, t.is_overdue, t.is_ready, t.is_recurring,
    t.is_expired, t.parent_task_id, t.assignee_id, t.position, t.created_by, t.created_at, t.updated_at`
	domTaskListOrder = `
    CASE WHEN $3::text IN ('', 'due_date') THEN t.display_due_date IS NULL END,
    CASE WHEN $3::text IN ('', 'due_date') AND NOT $4::boolean THEN t.display_due_date END ASC,
    CASE WHEN $3::text IN ('', 'due_date') AND $4::boolean THEN t.display_due_date END DESC,
    CASE WHEN $3::text IN ('', 'priority') AND NOT $4::boolean THEN t.priority END ASC,
    CASE WHEN $3::text IN ('', 'priority') AND $4::boolean THEN t.priority END DESC,
    CASE WHEN $3::text IN ('', 'created_at') AND NOT $4::boolean THEN t.created_at END ASC,
    CASE WHEN $3::text IN ('', 'created_at') AND $4::boolean THEN t.created_at END DESC,
    CASE WHEN $3::text = 'updated_at' AND NOT $4::boolean THEN t.updated_at END ASC,
    CASE WHEN $3::text = 'updated_at' AND $4::boolean THEN t.updated_at END DESC,
    CASE WHEN $3::text = 'title' AND NOT $4::boolean THEN t.title END ASC,
    CASE WHEN $3::text = 'title' AND $4::boolean THEN t.title END DESC,
    CASE WHEN $3::text = 'completed_at' THEN t.completed_at IS NULL END,
    CASE WHEN $3::text = 'completed_at' AND NOT $4::boolean THEN t.completed_at END ASC,
    CASE WHEN $3::text = 'completed_at' AND $4::boolean THEN t.completed_at END DESC,
    CASE WHEN NOT $4::boolean THEN t.id END ASC,
    CASE WHEN $4::boolean THEN t.id END DESC`
	// domWindow is appendix B's window over the caller's tasks, read one
	// project at a time, kept to the ids in pageIDs.
	domWindow = `SELECT n.id, left(n.hex, greatest(4,
               (strpos((('x' || n.hex)::bit(128) # ('x' || n.prev)::bit(128))::text, '1') - 1) / 4 + 1,
               (strpos((('x' || n.hex)::bit(128) # ('x' || n.next)::bit(128))::text, '1') - 1) / 4 + 1
           )) AS short_id
    FROM (
        SELECT w.id, replace(w.id::text, '-', '') AS hex,
               replace(w.prev::text, '-', '') AS prev, replace(w.next::text, '-', '') AS next
        FROM (
            SELECT x.id, lag(x.id) OVER o AS prev, lead(x.id) OVER o AS next
            FROM my_projects m CROSS JOIN LATERAL (
                SELECT x.id FROM gray.tasks x WHERE x.project_id = m.project_id OFFSET 0
            ) x
            WINDOW o AS (ORDER BY x.id)
        ) w
        WHERE w.id = ANY (pageIDs)
    ) n`

	// appendixAFenceSQL is appendix A's step 6, with the fenced sub-query
	// aliased fence as Task 4 will write it.
	appendixAFenceSQL = `GRANT CREATE ON SCHEMA api TO gray_views;
SET ROLE gray_views;
CREATE OR REPLACE VIEW api.tasks WITH (security_barrier = true) AS
SELECT
    id,
    title,
    description,
    project_name AS project,
    labels,
    priority,
    display_due_date AS due_date,
    due_time,
    is_overdue,
    is_ready,
    is_recurring,
    completed_at,
    created_at,
    updated_at
FROM (
    SELECT c.id, c.title, c.description, c.project_name, c.labels, c.priority,
           c.display_due_date, c.due_time, c.is_overdue, c.is_ready, c.is_recurring,
           c.completed_at, c.created_at, c.updated_at, c.is_expired
    FROM gray.tasks_computed c
    OFFSET 0
) AS fence
WHERE NOT is_expired;
RESET ROLE;
REVOKE CREATE ON SCHEMA api FROM gray_views;`
)

// The window's filter on the page's ids, as appendix B writes it and as
// the window alone takes them.
var (
	domWindowPage = strings.Replace(domWindow, "pageIDs", "ARRAY(SELECT id FROM page)", 1)
	domWindowArg  = strings.Replace(domWindow, "pageIDs", "$1::uuid[]", 1)

	appendixBListSQL = `WITH ` + domMyProjects + `,
page AS MATERIALIZED (
    SELECT t.id, t.display_due_date, t.priority, t.created_at, t.updated_at, t.title, t.completed_at
    FROM gray.tasks_computed t
    WHERE t.id = ANY($1::uuid[]) AND ($2::uuid IS NULL OR t.project_id = $2::uuid)
    ORDER BY ` + domTaskListOrder + `
    LIMIT $5 OFFSET $6
),
sid AS MATERIALIZED (
    ` + domWindowPage + `
)
SELECT ` + domTaskColumns + `
FROM page p CROSS JOIN LATERAL (
    SELECT c.* FROM gray.tasks_computed c WHERE c.id = p.id LIMIT 1
) t LEFT JOIN LATERAL (
    SELECT sid.short_id FROM sid WHERE sid.id = t.id
) s ON true
ORDER BY ` + domTaskListOrder

	// appendixBWindowSQL is the window alone, for the ids in $1.
	appendixBWindowSQL = `WITH ` + domMyProjects + `
SELECT id, short_id FROM (
    ` + domWindowArg + `
) sid`
)
