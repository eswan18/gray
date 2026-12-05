//go:build !race

package store

import (
	"context"
	"fmt"
	"math"
	"math/rand/v2"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/filter"
	"github.com/eswan18/gray/api/internal/testdb"
)

// Not under the race detector (the build line above): it checks the plans
// Postgres chooses and the rows they read, not Go's concurrency, and under
// -race it added minutes to CI's store package for nothing the detector
// could find. The plain run holds it (api/CLAUDE.md, "Commands").

// The filter's plan-size model (internal/filter, columnWeights and
// PlanNodes) against the plans Postgres makes, in databases with data and
// without, in both statistics states: a plan's shape, and so its count of
// nodes, follows the statistics, and a column's weight must bound the
// largest.

// planFixture is a database a filter's plan is read in, and the user whose
// filters are planned there.
type planFixture struct {
	name  string
	tdb   *testdb.DB
	user  uuid.UUID
	plans *planReader
}

// planFixtureBuilds are an empty database and seeded ones in both
// statistics states: Task 6's few-projects shape (TestRequestsRead-
// OnlyTheCallersRows), and a caller whose tasks carry many labels.
func planFixtureBuilds() []planFixtureBuild {
	builds := []planFixtureBuild{{"an empty database", func(t *testing.T) (*testdb.DB, uuid.UUID) {
		tdb := testdb.Fresh(t)
		return tdb, tdb.NewUser(t, "UTC")
	}}}
	for _, analyzed := range []bool{false, true} {
		state := map[bool]string{false: "unanalyzed", true: "analyzed"}[analyzed]
		builds = append(builds,
			planFixtureBuild{"few projects, " + state, func(t *testing.T) (*testdb.DB, uuid.UUID) {
				s := buildShape(t, requestShapes[0].spec, analyzed)
				return s.tdb, s.caller
			}},
			planFixtureBuild{"many labels a task, " + state, func(t *testing.T) (*testdb.DB, uuid.UUID) {
				return manyLabelsFixture(t, analyzed)
			}},
			planFixtureBuild{"a few labels a task, beside a larger user, " + state, func(t *testing.T) (*testdb.DB, uuid.UUID) {
				return fewLabelsFixture(t, analyzed)
			}},
		)
	}
	return builds
}

// planFixtureBuild names a planFixture and builds its database.
type planFixtureBuild struct {
	name string
	make func(t *testing.T) (*testdb.DB, uuid.UUID)
}

// forEachPlanFixture runs fn on each planFixtureBuilds database, each in a
// parallel subtest of its own, and returns once all have finished.
func forEachPlanFixture(t *testing.T, fn func(t *testing.T, f *planFixture)) {
	t.Helper()
	t.Run("fixtures", func(t *testing.T) {
		for _, b := range planFixtureBuilds() {
			t.Run(b.name, func(t *testing.T) {
				t.Parallel()
				tdb, user := b.make(t)
				fn(t, &planFixture{name: b.name, tdb: tdb, user: user, plans: newPlanReader(t, tdb, user)})
			})
		}
	})
}

// manyLabelsFixture is a caller with 1,000 tasks in two projects, each task
// linked to all 20 of its project's labels, beside another user's 2,000
// tasks with 4 labels each: 28,000 links, under the 30,000 rows a table
// past which ANALYZE samples.
func manyLabelsFixture(t *testing.T, analyzed bool) (*testdb.DB, uuid.UUID) {
	t.Helper()
	ctx := context.Background()
	tdb := testdb.Fresh(t)
	tdb.Unanalyzed(t)
	exec := func(sql string, args ...any) {
		t.Helper()
		_, err := tdb.Owner.Exec(ctx, sql, args...)
		require.NoError(t, err, sql)
	}
	user := tdb.NewUser(t, "UTC")
	projects := []uuid.UUID{tdb.PersonalProject(t, user)}
	require.NoError(t, tdb.AsUser(t, user, func(tx pgx.Tx) error {
		var p uuid.UUID
		err := tx.QueryRow(ctx, `SELECT gray.create_project('second')`).Scan(&p)
		projects = append(projects, p)
		return err
	}))
	other := tdb.NewUser(t, "UTC")
	theirs := tdb.PersonalProject(t, other)
	for _, x := range []struct {
		user          uuid.UUID
		projects      []uuid.UUID
		tasks, labels int
		linksEveryNth int
		title         string
	}{{user, projects, 1000, 20, 1, "a"}, {other, []uuid.UUID{theirs}, 2000, 4, 1, "b"}} {
		exec(`INSERT INTO gray.labels (project_id, name)
			SELECT p, 'l' || g FROM unnest($1::uuid[]) p, generate_series(1, $2::integer) g`, x.projects, x.labels)
		exec(`INSERT INTO gray.tasks (project_id, title, description, priority, due_date, due_time, ready_date,
		        ready_lead_days, rrule, repeat_mode, overdue_mode, completed_at, created_by)
			SELECT ($1::uuid[])[1 + g % cardinality($1::uuid[])], $2 || g, 'desc ' || g, 1 + g % 4,
			       CASE WHEN g % 11 = 0 OR g % 5 <> 0 THEN current_date + g % 30 - 15 END,
			       CASE WHEN g % 3 = 0 AND (g % 11 = 0 OR g % 5 <> 0) THEN time '09:00' END,
			       CASE WHEN g % 7 = 0 AND g % 11 <> 0 THEN current_date + g % 5 END,
			       CASE WHEN g % 11 = 0 THEN g % 4 END,
			       CASE WHEN g % 11 = 0 THEN 'FREQ=DAILY' END, CASE WHEN g % 11 = 0 THEN 'schedule' END,
			       CASE WHEN g % 22 = 0 THEN 'bump_next' ELSE (ARRAY['stay', 'bump_today', 'expire'])[1 + g % 3] END,
			       CASE WHEN g % 6 = 0 THEN now() END, $3
			FROM generate_series(1, $4::integer) g`, x.projects, x.title, x.user, x.tasks)
		exec(`INSERT INTO gray.task_labels (task_id, label_id, project_id)
			SELECT t.id, l.id, t.project_id FROM gray.tasks t JOIN gray.labels l ON l.project_id = t.project_id
			WHERE t.created_by = $1`, x.user)
	}
	var links int
	require.NoError(t, tdb.Owner.QueryRow(ctx, `SELECT count(*) FROM gray.task_labels`).Scan(&links))
	require.Less(t, links, 30_000, "ANALYZE would sample gray.task_labels")
	if analyzed {
		tdb.Analyze(t)
	} else {
		tdb.RequireNoStatistics(t)
	}
	return tdb, user
}

// fewLabelsFixture is a caller with 200 tasks beside another user's 3,000,
// each user's in three projects, one of them deleted, with six labels a
// project, about a third of the possible links, every overdue mode, some
// repeating, expired, completed and deleted tasks: the review's second
// fixture, in which labels' first reference planned at 86 nodes without
// statistics.
func fewLabelsFixture(t *testing.T, analyzed bool) (*testdb.DB, uuid.UUID) {
	t.Helper()
	ctx := context.Background()
	tdb := testdb.Fresh(t)
	tdb.Unanalyzed(t)
	exec := func(sql string, args ...any) {
		t.Helper()
		_, err := tdb.Owner.Exec(ctx, sql, args...)
		require.NoError(t, err, sql)
	}
	var caller uuid.UUID
	for i, n := range []int{200, 3000} {
		user := tdb.NewUser(t, "UTC")
		if i == 0 {
			caller = user
		}
		projects := []uuid.UUID{tdb.PersonalProject(t, user)}
		require.NoError(t, tdb.AsUser(t, user, func(tx pgx.Tx) error {
			for _, name := range []string{"work", "gone"} {
				var p uuid.UUID
				if err := tx.QueryRow(ctx, `SELECT gray.create_project($1)`, name).Scan(&p); err != nil {
					return err
				}
				projects = append(projects, p)
			}
			return nil
		}))
		exec(`INSERT INTO gray.labels (project_id, name)
			SELECT p, x FROM unnest($1::uuid[]) p, unnest(ARRAY['urgent', 'a', 'b', 'x', 'work', 'Tax']) x`, projects)
		exec(`INSERT INTO gray.tasks (project_id, title, description, priority, due_date, due_time,
				ready_date, ready_lead_days, rrule, repeat_mode, overdue_mode, completed_at, created_by)
			SELECT CASE i % 7 WHEN 0 THEN $3::uuid WHEN 1 THEN $2::uuid WHEN 2 THEN $2::uuid ELSE $1::uuid END,
				(ARRAY['x', 'abc', 'Tax return', 'invoice', 'A', 'zz', 'b', 'M title', 'tax', 'abc def'])[1 + i % 10]
					|| CASE WHEN i % 4 = 0 THEN '' ELSE ' ' || i END,
				CASE WHEN i % 5 = 0 THEN NULL ELSE (ARRAY['invoice for tax', '', 'x', 'long description ' || i])[1 + i % 4] END,
				1 + i % 4,
				CASE WHEN i % 6 = 0 THEN NULL ELSE CURRENT_DATE + (i % 23 - 11) END,
				CASE WHEN i % 6 = 0 OR i % 23 = 11 OR i % 2 = 0 THEN NULL ELSE time '03:00' + (i % 3) * interval '7 hours' END,
				CASE WHEN i % 9 = 0 AND NOT (i % 11 = 0 AND i % 6 <> 0) THEN CURRENT_DATE + (i % 5 - 2) END,
				CASE WHEN i % 11 = 0 AND i % 6 <> 0 THEN i % 4 END,
				CASE WHEN i % 11 = 0 AND i % 6 <> 0 THEN 'FREQ=DAILY' END,
				CASE WHEN i % 11 = 0 AND i % 6 <> 0 THEN 'schedule' END,
				CASE WHEN i % 11 = 0 AND i % 6 <> 0 AND i % 2 = 0 THEN 'bump_next'
				     ELSE (ARRAY['stay', 'bump_today', 'expire'])[1 + i % 3] END,
				CASE WHEN i % 8 = 3 THEN now() - (i % 30) * interval '1 day' END,
				$4
			FROM generate_series(1, $5::integer) i`, projects[0], projects[1], projects[2], user, n)
		exec(`INSERT INTO gray.task_labels (task_id, label_id, project_id)
			SELECT t.id, l.id, t.project_id
			FROM gray.tasks t JOIN gray.labels l ON l.project_id = t.project_id
			WHERE t.created_by = $1 AND abs(hashtext(t.id::text || l.name)) % 3 = 0`, user)
		exec(`UPDATE gray.tasks SET deleted_at = now() WHERE created_by = $1 AND abs(hashtext(id::text)) % 13 = 0`, user)
		exec(`UPDATE gray.projects SET deleted_at = now() WHERE id = $1`, projects[2])
	}
	if analyzed {
		tdb.Analyze(t)
	} else {
		tdb.RequireNoStatistics(t)
	}
	return tdb, caller
}

// planNodes is a filter's plan as debug_print_plan prints it, counted one
// node a {, or the error planning it gave.
func (f *planFixture) planNodes(t *testing.T, where string) (int, error) {
	t.Helper()
	plan, err := f.plans.read(parseFilter(t, where))
	if err != nil {
		return 0, err
	}
	return strings.Count(plan, "{"), nil
}

// filter.Columns and filter.ColumnType are the columns of api.tasks and
// their types, in order. In every database of planFixtureBuilds, as
// debug_print_plan prints the plans: each column's weight in filter bounds
// what its first reference adds to the plan, and is no more than half again
// the most it added in any, so that a stale weight fails too; a second
// reference adds at most 2 nodes, and so does each copy of one (copies);
// and the model never counts fewer nodes than Postgres plans for a filter
// (modelBoundsThePlan). The references and the copies rest on the fence in
// api.tasks computing a column once a row, and the control shows the
// second-reference check failing without it. When the view changes, this
// fails until the filter package's data follows.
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

	// A column's first reference is what a filter naming it adds to one
	// naming id, which the filter's own SELECT names anyway: the column's
	// expression in the fenced sub-query and its place in the scans above.
	// The filter's NullTest and the column's name are left out, as the
	// model counts each on its own. A column the plan carries already, such
	// as id, adds nothing and is held to 1.
	var mu sync.Mutex
	most := map[string]int{}
	filters := modelProbeFilters()
	forEachPlanFixture(t, func(t *testing.T, f *planFixture) {
		t.Run("copies", func(t *testing.T) { copiesAddAtMostTwoNodes(t, f) })
		t.Run("the model bounds the plan", func(t *testing.T) { modelBoundsThePlan(t, f, filters) })
		base := f.mustPlanNodes(t, `id IS NULL`)
		var line []string
		for _, c := range filter.Columns {
			first := max(f.mustPlanNodes(t, c+` IS NULL`)-base, 1)
			assert.GreaterOrEqual(t, filter.ColumnWeight(c), first, "%s: the weight of %s", f.name, c)
			// A second reference adds its NullTest and one reference to the
			// fenced sub-query's output, never the expression again.
			second := f.mustPlanNodes(t, c+` IS NULL AND `+c+` IS NOT NULL`) - f.mustPlanNodes(t, c+` IS NULL`)
			assert.LessOrEqual(t, second, 2, "%s: a second reference to %s", f.name, c)
			line = append(line, fmt.Sprintf("%s %d", c, first))
			mu.Lock()
			most[c] = max(most[c], first)
			mu.Unlock()
		}
		t.Logf("%s, first references: %s", f.name, strings.Join(line, ", "))
	})
	mostPlain := 0
	for _, c := range filter.Columns {
		w := filter.ColumnWeight(c)
		if w == filter.PlainColumnWeight {
			mostPlain = max(mostPlain, most[c])
			continue
		}
		assert.LessOrEqual(t, w, most[c]+most[c]/2+1, "the weight of %s is stale: at most %d measured", c, most[c])
		t.Logf("%s: weight %d, at most %d measured", c, w, most[c])
	}
	assert.LessOrEqual(t, filter.PlainColumnWeight, mostPlain+mostPlain/2+1, "plainColumnWeight is stale")
	t.Logf("a column not listed: weight %d, at most %d measured", filter.PlainColumnWeight, mostPlain)

	t.Run("the control: without the fence a second reference brings the expression again", func(t *testing.T) {
		unfenced := testdb.Fresh(t)
		for _, s := range []string{
			`GRANT CREATE ON SCHEMA api TO gray_views`,
			`SET ROLE gray_views`,
			`CREATE OR REPLACE VIEW api.tasks WITH (security_barrier = true) AS
			 SELECT id, title, description, project_name AS project, labels, priority, display_due_date AS due_date,
			        due_time, is_overdue, is_ready, is_recurring, completed_at, created_at, updated_at
			 FROM (SELECT c.id, c.title, c.description, c.project_name, c.labels, c.priority, c.display_due_date,
			              c.due_time, c.is_overdue, c.is_ready, c.is_recurring, c.completed_at, c.created_at,
			              c.updated_at, c.is_expired
			       FROM gray.tasks_computed c) AS fence
			 WHERE NOT is_expired`,
			`RESET ROLE`,
			`REVOKE CREATE ON SCHEMA api FROM gray_views`,
		} {
			_, err := unfenced.Owner.Exec(ctx, s)
			require.NoError(t, err, s)
		}
		f := &planFixture{name: "unfenced", tdb: unfenced, user: unfenced.NewUser(t, "UTC")}
		f.plans = newPlanReader(t, unfenced, f.user)
		for _, c := range []string{"labels", "is_overdue", "is_ready", "due_date"} {
			second := f.mustPlanNodes(t, c+` IS NULL AND `+c+` IS NOT NULL`) - f.mustPlanNodes(t, c+` IS NULL`)
			assert.Greater(t, second, 2, "without the fence, a second reference to %s adds only %d nodes", c, second)
			t.Logf("without the fence, a second reference to %s adds %d nodes", c, second)
		}
	})
}

// mustPlanNodes is planNodes for a filter that plans.
func (f *planFixture) mustPlanNodes(t *testing.T, where string) int {
	t.Helper()
	n, err := f.planNodes(t, where)
	require.NoError(t, err, where)
	return n
}

// copiesAddAtMostTwoNodes: a copy of a column that BETWEEN or NOT BETWEEN
// makes of its left side,
// or an IN or a simple CASE might, adds at most 2 nodes to the plan, as a
// later reference does, never the column's expression: each construct is
// planned around GREATEST of one reference to a column and of two, and the
// second reference adds at most 2 nodes for each copy the plan holds of the
// GREATEST (2 for BETWEEN, 1 for an IN Postgres builds as one = ANY and for
// a simple CASE's test). The model charges each copy plainColumnWeight.
func copiesAddAtMostTwoNodes(t *testing.T, f *planFixture) {
	type column struct {
		scalar, x, y string
	}
	columns := map[string]column{
		"labels":       {`cardinality(labels)`, `1`, `2`},
		"project":      {`project`, `'a'`, `'b'`},
		"due_date":     {`due_date`, `'2026-01-01'`, `'2027-01-01'`},
		"is_overdue":   {`is_overdue`, `false`, `true`},
		"is_ready":     {`is_ready`, `false`, `true`},
		"is_recurring": {`is_recurring`, `false`, `true`},
	}
	constructs := []struct {
		name   string
		copies int
		build  func(left string, c column) string
	}{
		{"BETWEEN", 2, func(l string, c column) string { return l + ` BETWEEN ` + c.x + ` AND ` + c.y }},
		{"NOT BETWEEN", 2, func(l string, c column) string { return l + ` NOT BETWEEN ` + c.x + ` AND ` + c.y }},
		{"IN", 1, func(l string, c column) string { return l + ` IN (` + c.x + `, ` + c.y + `)` }},
		{"a simple CASE", 1, func(l string, c column) string {
			return `CASE ` + l + ` WHEN ` + c.x + ` THEN 1 WHEN ` + c.y + ` THEN 2 END = 1`
		}},
	}
	for name, c := range columns {
		for _, k := range constructs {
			one := f.mustPlanNodes(t, k.build(`GREATEST(`+c.scalar+`)`, c))
			two := f.mustPlanNodes(t, k.build(`GREATEST(`+c.scalar+`, `+c.scalar+`)`, c))
			assert.LessOrEqual(t, two-one, 2*k.copies, "%s: %s of %s", f.name, k.name, name)
			assert.Positive(t, two-one, "%s: %s of %s", f.name, k.name, name)
		}
	}
}

// modelBoundsThePlan: the plan model never counts fewer nodes than
// Postgres plans for a filter, over filters, those of modelProbeFilters
// that Parse accepts: the nodes a filter adds to the plan of `true`, as
// debug_print_plan prints them, are at most filter.PlanNodes. It logs the
// largest ratio of the two.
func modelBoundsThePlan(t *testing.T, f *planFixture, filters []string) {
	scaffold := f.mustPlanNodes(t, `true`)
	worst, worstFilter, planned, largest := 0.0, "", 0, 0
	excess, excessFilter := math.MinInt, ""
	for _, where := range filters {
		if _, err := filter.Parse(where); err != nil {
			continue
		}
		n, err := f.planNodes(t, where)
		if err != nil {
			continue // a filter may fail to plan for its own reasons, such as types
		}
		planned++
		model, err := filter.PlanNodes(where)
		require.NoError(t, err)
		real := n - scaffold
		largest = max(largest, real)
		assert.LessOrEqual(t, real, model, "%s: %s", f.name, where)
		if real-model > excess {
			excess, excessFilter = real-model, where
		}
		if ratio := float64(real) / float64(model); ratio > worst {
			worst, worstFilter = ratio, where
		}
	}
	require.Greater(t, planned, len(filters)/2, "most of the filters plan")
	t.Logf("%s: %d filters planned; the largest plan %d nodes; the worst ratio of plan to model %.3f, for %.200s; "+
		"the plan nearest the model %d short of it, for %.200s",
		f.name, planned, largest, worst, worstFilter, -excess, excessFilter)
}

// modelProbeFilters are the filters modelBoundsThePlan plans: the
// shapes the model once undercounted (a simple CASE, each WHEN of which
// plans as a comparison of a placeholder that may be coerced, and a CASE
// without ELSE, which gains a NULL default), the densest shapes Parse
// accepts, and generated ones.
func modelProbeFilters() []string {
	filters := []string{
		`CASE priority ` + strings.Repeat(`WHEN 1 THEN 1 `, 120) + `END = 1`,
		`CASE priority ` + strings.Repeat(`WHEN 1.5 THEN 1 `, 100) + `END = 1`,
		`CASE due_date ` + strings.Repeat(`WHEN CURRENT_TIMESTAMP THEN 1 `, 60) + `END = 1`,
		`CASE labels[1] ` + strings.Repeat(`WHEN 'a' THEN 1 `, 100) + `END = 1`,
		`CASE is_overdue WHEN true THEN 1 WHEN false THEN 2 END = 1`,
		`CASE WHEN priority = 1 THEN 1 END = 1 AND CASE WHEN priority = 2 THEN 1 END = 1`,
		`CASE 1 ` + strings.Repeat(`WHEN priority THEN priority `, 100) + `END = 1`,
		`COALESCE(` + strings.Repeat(`CURRENT_DATE, `, 60) + `CURRENT_TIMESTAMP) > created_at`,
		`GREATEST(` + strings.Repeat(`CURRENT_DATE, `, 60) + `CURRENT_TIMESTAMP) > created_at`,
		`age(CURRENT_DATE) > interval '1 day' AND age(CURRENT_TIMESTAMP) > interval '1 day'`,
		`age(created_at) > interval '1 day'`,
		`date_part('year', due_date) = 2026 AND extract(year FROM CURRENT_DATE) = 2026`,
		`round(priority) = 1 AND round(priority::numeric / 3, 2) > 0`,
		`GREATEST(` + strings.Repeat(`is_overdue, `, 149) + `is_overdue) IN (true, false, true, false, true)`,
		`GREATEST(` + strings.Repeat(`is_overdue, `, 149) + `is_overdue) IN ('t', 'f', 't', 'f', 't')`,
		`GREATEST(` + strings.Repeat(`is_overdue, `, 16) + `NULL) IN (` + strings.Repeat(`'t', `, 40) + `'t')`,
		`GREATEST(` + strings.Repeat(`is_overdue, `, 48) + strings.Repeat(`is_ready, `, 93) + `NULL) IN (` +
			strings.Repeat(`'t', `, 6) + `'t')`,
		`GREATEST(` + strings.Repeat(`is_overdue, `, 163) + `is_overdue) BETWEEN false AND true`,
		`(GREATEST(` + strings.Repeat(`is_overdue, `, 11) + `NULL) IN (` + strings.Repeat(`'t', `, 29) + `'t')) BETWEEN false AND true`,
		`GREATEST(GREATEST(` + strings.Repeat(`is_overdue, `, 5) + `NULL) IN (` + strings.Repeat(`'t', `, 9) + `'t'), NULL) IN (` +
			strings.Repeat(`'t', `, 12) + `'t')`,
		`'a' = ANY(labels) OR 'b' = ANY(labels) OR GREATEST(` + strings.Repeat(`is_overdue, `, 159) + `is_overdue) BETWEEN false AND true`,
		`due_time IN ('09:00', '17:00') AND due_time NOT IN (TIME '10:00')`,
		`CURRENT_DATE IN (DATE '2026-01-01', '2026-01-02') AND LOCALTIME IN (TIME '09:00', LOCALTIME)`,
		`labels @> '{a}' AND labels && '{a,b}' AND '{a}' <@ labels AND array_position(labels, 'a') > 0`,
		`NULLIF(title, '') IS DISTINCT FROM description AND title IS NOT DISTINCT FROM project`,
		`to_char(due_date, 'YYYY') = '2026' AND to_char(priority, '9') = '1'`,
		`starts_with(title, 'a') AND strpos(title, 'b') > 0 AND position('c' IN description) > 0`,
		`substring(title FROM 2 FOR 3) = 'abc' AND left(title, 2) = 'ab' AND btrim(title) = 'x'`,
		`make_date(2026, 1, 1) < due_date AND make_interval(0, 0, 0, 1) < age(created_at)`,
		`date_trunc('day', created_at) < now() AND completed_at > now() - interval '7 days'`,
		filter.DefaultTaskFilter,
	}
	g := &filterGenerator{r: rand.New(rand.NewPCG(1, 2))}
	for len(filters) < 400 {
		filters = append(filters, g.boolean(1+g.r.IntN(5)))
	}
	return filters
}

// filterGenerator makes random filters of the kinds the allowlist takes,
// many of which Parse refuses or Postgres cannot type; those are skipped.
type filterGenerator struct{ r *rand.Rand }

func (g *filterGenerator) pick(xs ...string) string { return xs[g.r.IntN(len(xs))] }

func (g *filterGenerator) list(n int, item func() string) string {
	items := make([]string, n)
	for i := range items {
		items[i] = item()
	}
	return strings.Join(items, ", ")
}

func (g *filterGenerator) integer(d int) string {
	if d <= 0 {
		return g.pick("priority", fmt.Sprint(g.r.IntN(9)), "cardinality(labels)", "length(title)",
			"array_position(labels, 'a')", "strpos(description, 'x')", "char_length(project)")
	}
	switch g.r.IntN(10) {
	case 0:
		return "(" + g.integer(d-1) + g.pick(" + ", " - ", " * ", " % ") + g.integer(d-1) + ")"
	case 1:
		return g.pick("abs(", "ceil(", "floor(", "round(") + g.integer(d-1) + ")"
	case 2:
		return "COALESCE(" + g.integer(d-1) + ", " + g.integer(d-1) + ")"
	case 3:
		return g.pick("GREATEST(", "LEAST(") + g.list(1+g.r.IntN(4), func() string { return g.integer(d - 1) }) + ")"
	case 4:
		return "CASE WHEN " + g.boolean(d-1) + " THEN " + g.integer(d-1) + " ELSE " + g.integer(d-1) + " END"
	case 5:
		s := "CASE " + g.integer(d-1)
		for range 1 + g.r.IntN(4) {
			s += " WHEN " + g.pick(fmt.Sprint(g.r.IntN(9)), "1.5", g.integer(d-1)) + " THEN " + g.integer(d-1)
		}
		if g.r.IntN(2) == 0 {
			s += " ELSE " + g.integer(d-1)
		}
		return s + " END"
	case 6:
		return "(" + g.date(d-1) + " - " + g.date(d-1) + ")"
	case 7:
		return "date_part('" + g.pick("year", "dow", "epoch") + "', " + g.date(d-1) + ")::int4"
	case 8:
		return "NULLIF(" + g.integer(d-1) + ", " + g.integer(d-1) + ")"
	default:
		return "CASE WHEN " + g.boolean(d-1) + " THEN " + g.integer(d-1) + " END"
	}
}

func (g *filterGenerator) date(d int) string {
	if d <= 0 {
		return g.pick("due_date", "CURRENT_DATE", "created_at::date", "completed_at::date", "updated_at::date",
			"make_date(2026, 1, 2)")
	}
	switch g.r.IntN(5) {
	case 0:
		return "(" + g.date(d-1) + " + " + g.integer(d-1) + ")"
	case 1:
		return "COALESCE(" + g.date(d-1) + ", " + g.date(d-1) + ")"
	case 2:
		return g.pick("GREATEST(", "LEAST(") + g.list(1+g.r.IntN(3), func() string { return g.date(d - 1) }) + ")"
	case 3:
		s := "CASE " + g.date(d-1)
		for range 1 + g.r.IntN(3) {
			s += " WHEN " + g.pick("CURRENT_DATE", "'2026-01-01'", "CURRENT_TIMESTAMP") + " THEN " + g.date(d-1)
		}
		return s + " END"
	default:
		return "CASE WHEN " + g.boolean(d-1) + " THEN " + g.date(d-1) + " ELSE " + g.date(d-1) + " END"
	}
}

func (g *filterGenerator) timestamp(d int) string {
	if d <= 0 {
		return g.pick("created_at", "updated_at", "completed_at", "now()", "CURRENT_TIMESTAMP", "LOCALTIMESTAMP",
			"CURRENT_DATE", "due_date")
	}
	switch g.r.IntN(4) {
	case 0:
		return "COALESCE(" + g.list(2+g.r.IntN(3), func() string { return g.timestamp(d - 1) }) + ")"
	case 1:
		return "GREATEST(" + g.list(2+g.r.IntN(3), func() string { return g.timestamp(d - 1) }) + ")"
	case 2:
		return "date_trunc('day', " + g.timestamp(d-1) + ")"
	default:
		return "(" + g.timestamp(d-1) + " - interval '1 day')"
	}
}

func (g *filterGenerator) text(d int) string {
	if d <= 0 {
		return g.pick("title", "project", "description", "labels[1]", "'abc'", "id::text", "to_char(due_date, 'YYYY')")
	}
	switch g.r.IntN(7) {
	case 0:
		return g.pick("lower(", "upper(", "btrim(", "ltrim(") + g.text(d-1) + ")"
	case 1:
		return "COALESCE(" + g.text(d-1) + ", " + g.text(d-1) + ")"
	case 2:
		return g.pick("substr(", "left(", "right(") + g.text(d-1) + ", 3)"
	case 3:
		return "to_char(" + g.date(d-1) + ", 'YYYY')"
	case 4:
		return "CASE WHEN " + g.boolean(d-1) + " THEN " + g.text(d-1) + " ELSE " + g.text(d-1) + " END"
	case 5:
		s := "CASE " + g.text(d-1)
		for range 1 + g.r.IntN(3) {
			s += " WHEN '" + g.pick("a", "b") + "' THEN " + g.text(d-1)
		}
		return s + " END"
	default:
		return "(" + g.text(d-1) + " || 'x')"
	}
}

func (g *filterGenerator) boolean(d int) string {
	if d <= 0 {
		return g.pick("is_overdue", "is_ready", "is_recurring", "due_date IS NULL", "true",
			"'a' = ANY(labels)", "priority = 1", "title = 'x'", "completed_at IS NULL", "due_time > '09:00'",
			"created_at < now()", "labels @> '{a}'", "starts_with(project, 'w')")
	}
	switch g.r.IntN(19) {
	case 0:
		return "(" + g.boolean(d-1) + " AND " + g.boolean(d-1) + ")"
	case 1:
		return "(" + g.boolean(d-1) + " OR " + g.boolean(d-1) + ")"
	case 2:
		return "NOT " + g.boolean(d-1)
	case 3:
		return g.integer(d-1) + g.pick(" = ", " < ", " >= ", " <> ") + g.integer(d-1)
	case 4:
		return g.date(d-1) + g.pick(" = ", " < ", " >= ") + g.date(d-1)
	case 5:
		return g.text(d-1) + g.pick(" = 'a'", " < 'b'", " LIKE 'a%'", " ILIKE '%b'")
	case 6:
		return g.integer(d-1) + g.pick(" IN (", " NOT IN (") +
			g.list(1+g.r.IntN(6), func() string { return g.pick(fmt.Sprint(g.r.IntN(9)), "1.5", "'2'") }) + ")"
	case 7:
		return g.integer(d-1) + g.pick(" BETWEEN ", " NOT BETWEEN ") + g.integer(d-1) + " AND " + g.integer(d-1)
	case 8:
		return "CASE WHEN " + g.boolean(d-1) + " THEN " + g.boolean(d-1) + " ELSE " + g.boolean(d-1) + " END"
	case 9:
		return "COALESCE(" + g.boolean(d-1) + ", " + g.boolean(d-1) + ")"
	case 10:
		return "(" + g.boolean(d-1) + ")" + g.pick(" IS TRUE", " IS NOT FALSE", " IS NULL")
	case 11:
		return g.pick("GREATEST(", "LEAST(") + g.list(2+g.r.IntN(3), func() string { return g.boolean(d - 1) }) + ")"
	case 12:
		return g.integer(d-1) + g.pick(" IS DISTINCT FROM ", " IS NOT DISTINCT FROM ") + g.integer(d-1)
	case 13:
		return g.text(d-1) + " IN (" + g.list(1+g.r.IntN(5), func() string { return g.pick("'a'", "'b'", "NULL") }) + ")"
	case 14:
		return "(" + g.boolean(d-1) + ") IN (" + g.pick("true, false", "true, NULL", "'t', 'f'") + ")"
	case 15:
		return g.timestamp(d-1) + g.pick(" < ", " >= ") + g.timestamp(d-1)
	case 16:
		return "age(" + g.timestamp(d-1) + ") > interval '1 day'"
	case 17:
		return "CASE " + g.integer(d-1) + " WHEN 1 THEN " + g.boolean(d-1) + " WHEN 2 THEN " + g.boolean(d-1) + " END"
	default:
		return "CASE " + g.boolean(d-1) + " WHEN true THEN " + g.boolean(d-1) + " END"
	}
}
