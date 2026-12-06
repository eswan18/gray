//go:build !race

package store

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/db"
	"github.com/eswan18/gray/api/internal/filter"
	"github.com/eswan18/gray/api/internal/testdb"
	"github.com/eswan18/gray/api/wire"
)

// Not under the race detector (the build line above): it checks the plans
// Postgres chooses and the rows they read, not Go's concurrency, and under
// -race it added minutes to CI's store package for nothing the detector
// could find. The plain run holds it (api/CLAUDE.md, "Commands").

// The plan tests' databases (membership design, section 7.1): one per
// shape and statistics state, every table under 30,000 rows so that ANALYZE
// reads every row and its statistics are the same on every run, and
// autovacuum off, so that the unanalyzed state stays so.

// fenceMarker is a constant every filter here carries, so that a plan
// shows where the filter's own expressions are evaluated.
const fenceMarker = "fence-marker-0011"

// shapeSpec is the size of one plan-test database: the caller's projects,
// and the other user's projects, tasks, labels and links.
type shapeSpec struct {
	callerProjects int // 1, the personal project, or 2, with a second
	otherProjects  int
	otherTasks     int
	otherLabels    int
	otherLinks     int // on the other user's first otherLinks tasks
}

// callerTask is one of the caller's 24 tasks as buildShape seeds it, from
// which the tests work out what each request should answer.
type callerTask struct {
	n         int // 1 to 24, the order the shape inserted them in
	id        uuid.UUID
	project   uuid.UUID
	priority  int
	due       *int // days from today
	completed bool
	recurring bool // FREQ=DAILY, bump_next
	labelX    bool // a live link to a label named x
	deleted   bool
}

func (c callerTask) overdue() bool { return c.due != nil && *c.due < 0 && !c.completed }

// shape is one plan-test database.
type shape struct {
	tdb    *testdb.DB
	pool   *db.Pool
	caller uuid.UUID
	tasks  []callerTask // n order
	live   []uuid.UUID  // the caller's tasks in gray.tasks_computed
	// callerRows are the caller's rows of each table, deleted ones
	// included, and rows every user's.
	callerRows, rows map[string]int
}

// buildShape builds one shape. The caller has 24 tasks, the last 4
// deleted, titled a01 to a24 and described "desc 01" to "desc 24", with
// priorities, due dates, two completions in ten and two recurring
// bump_next tasks overdue. With one project they are all in the personal
// project, whose labels are x and y; with two, the even ones are in a
// second project, whose labels are x, w and u. Each task links to its
// project's y or w, and to its x unless n is a multiple of 3, the links of
// tasks 1 and 2 to x deleted, and has a comment and a completed event.
// The caller has two saved filters. Beside them, another user has the
// spec's tasks over the spec's projects, the first 100 of them overdue
// bump_next, so that roll-forward's conditions match rows that are not the
// caller's, and labels over the same projects, with a link, a comment and
// an event on each of the first otherLinks tasks, the link to its project's
// first label, and otherLinks saved filters.
func buildShape(t *testing.T, spec shapeSpec, analyzed bool) *shape {
	t.Helper()
	ctx := context.Background()
	tdb := testdb.Fresh(t)
	tdb.Unanalyzed(t)
	pool, err := db.Open(ctx, tdb.AppURL)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	owner := tdb.Owner
	s := &shape{tdb: tdb, pool: pool, caller: tdb.NewUser(t, "UTC")}

	personal := tdb.PersonalProject(t, s.caller)
	names := map[uuid.UUID][]string{personal: {"x", "y"}}
	second := personal
	if spec.callerProjects == 2 {
		require.NoError(t, tdb.AsUser(t, s.caller, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, `SELECT gray.create_project('second')`).Scan(&second)
		}))
		names[second] = []string{"x", "w", "u"}
	}
	label := map[uuid.UUID]map[string]uuid.UUID{}
	labels := 0
	for project, ns := range names {
		label[project] = map[string]uuid.UUID{}
		for _, name := range ns {
			var id uuid.UUID
			require.NoError(t, owner.QueryRow(ctx,
				`INSERT INTO gray.labels (project_id, name) VALUES ($1, $2) RETURNING id`, project, name).Scan(&id))
			label[project][name] = id
			labels++
		}
	}

	links := 0
	for n := 1; n <= 24; n++ {
		c := callerTask{n: n, project: personal, priority: 1 + n%4, completed: n%5 == 0,
			recurring: n == 18 || n == 19, labelX: n%3 != 0 && n > 2, deleted: n > 20}
		other := "y"
		if n%2 == 0 && spec.callerProjects == 2 {
			c.project, other = second, "w"
		}
		switch {
		case c.recurring:
			d := -2
			c.due = &d
		case n%3 == 0:
			d := -1
			c.due = &d
		case n%3 == 1:
			d := 5
			c.due = &d
		}
		var rrule, repeat *string
		mode := "stay"
		if c.recurring {
			r, m := "FREQ=DAILY", "schedule"
			rrule, repeat, mode = &r, &m, "bump_next"
		}
		require.NoError(t, owner.QueryRow(ctx, `
			INSERT INTO gray.tasks (project_id, title, description, priority, due_date, rrule, repeat_mode,
			    overdue_mode, completed_at, created_by)
			VALUES ($1, $2, $3, $4, current_date + $5::integer, $6, $7, $8,
			    CASE WHEN $9::boolean THEN now() END, $10)
			RETURNING id`, c.project, fmt.Sprintf("a%02d", n), fmt.Sprintf("desc %02d", n), c.priority,
			c.due, rrule, repeat, mode, c.completed, s.caller).Scan(&c.id))
		linked := []string{other}
		if n%3 != 0 {
			linked = append(linked, "x")
		}
		for _, l := range linked {
			_, err := owner.Exec(ctx, `INSERT INTO gray.task_labels (task_id, label_id, project_id) VALUES ($1, $2, $3)`,
				c.id, label[c.project][l], c.project)
			require.NoError(t, err)
			links++
		}
		if n <= 2 {
			_, err := owner.Exec(ctx, `UPDATE gray.task_labels SET deleted_at = now() WHERE task_id = $1 AND label_id = $2`,
				c.id, label[c.project]["x"])
			require.NoError(t, err)
		}
		s.tasks = append(s.tasks, c)
	}
	var deleted []uuid.UUID
	for _, c := range s.tasks {
		if c.deleted {
			deleted = append(deleted, c.id)
		}
	}
	_, err = owner.Exec(ctx, `UPDATE gray.tasks SET deleted_at = now() WHERE id = ANY($1)`, deleted)
	require.NoError(t, err)
	for _, table := range []string{
		`INSERT INTO gray.comments (task_id, project_id, author_id, body)
		 SELECT id, project_id, $1, 'a comment' FROM gray.tasks WHERE created_by = $1`,
		`INSERT INTO gray.task_events (task_id, project_id, kind, actor_id)
		 SELECT id, project_id, 'completed', $1 FROM gray.tasks WHERE created_by = $1`,
	} {
		_, err = owner.Exec(ctx, table, s.caller)
		require.NoError(t, err)
	}
	_, err = owner.Exec(ctx, `INSERT INTO gray.filters (user_id, name, where_clause)
		VALUES ($1, 'mine', 'priority = 1'), ($1, 'mine too', 'is_overdue')`, s.caller)
	require.NoError(t, err)
	s.callerRows = map[string]int{"gray.tasks": len(s.tasks), "gray.task_labels": links, "gray.labels": labels,
		"gray.projects": len(names), "gray.comments": len(s.tasks), "gray.task_events": len(s.tasks)}

	other := tdb.NewUser(t, "UTC")
	projects := []uuid.UUID{tdb.PersonalProject(t, other)}
	if spec.otherProjects > 1 {
		rows, err := owner.Query(ctx, `
			WITH p AS (
			    INSERT INTO gray.projects (name, created_by) SELECT 'o' || g, $1 FROM generate_series(1, $2::integer) g
			    RETURNING id),
			m AS (INSERT INTO gray.project_members (project_id, user_id, role) SELECT id, $1, 'owner' FROM p)
			SELECT id FROM p`, other, spec.otherProjects-1)
		require.NoError(t, err)
		more, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		require.NoError(t, err)
		projects = append(projects, more...)
	}
	_, err = owner.Exec(ctx, `INSERT INTO gray.labels (project_id, name)
		SELECT ($1::uuid[])[1 + g % cardinality($1::uuid[])], 'o' || g FROM generate_series(1, $2::integer) g`,
		projects, spec.otherLabels)
	require.NoError(t, err)
	_, err = owner.Exec(ctx, `INSERT INTO gray.tasks (project_id, title, description, priority, due_date, rrule,
	        repeat_mode, overdue_mode, created_by)
		SELECT ($1::uuid[])[1 + g % cardinality($1::uuid[])], 'b' || g, 'desc ' || g, 1 + g % 4,
		       current_date + CASE WHEN g <= 100 THEN -2 ELSE g % 60 - 30 END,
		       CASE WHEN g <= 100 THEN 'FREQ=DAILY' END, CASE WHEN g <= 100 THEN 'schedule' END,
		       CASE WHEN g <= 100 THEN 'bump_next' ELSE 'stay' END, $2
		FROM generate_series(1, $3::integer) g`, projects, other, spec.otherTasks)
	require.NoError(t, err)
	_, err = owner.Exec(ctx, `
		WITH first AS (
		    SELECT DISTINCT ON (project_id) project_id, id FROM gray.labels
		    WHERE project_id = ANY($1::uuid[]) ORDER BY project_id, name)
		INSERT INTO gray.task_labels (task_id, label_id, project_id)
		SELECT t.id, f.id, t.project_id FROM gray.tasks t JOIN first f USING (project_id)
		WHERE t.created_by = $2 AND substr(t.title, 2)::integer <= $3::integer`, projects, other, spec.otherLinks)
	require.NoError(t, err)
	for _, table := range []string{
		`INSERT INTO gray.comments (task_id, project_id, author_id, body)
		 SELECT id, project_id, $1, 'theirs' FROM gray.tasks WHERE created_by = $1 AND substr(title, 2)::integer <= $2`,
		`INSERT INTO gray.task_events (task_id, project_id, kind, actor_id)
		 SELECT id, project_id, 'completed', $1 FROM gray.tasks WHERE created_by = $1 AND substr(title, 2)::integer <= $2`,
	} {
		_, err = owner.Exec(ctx, table, other, spec.otherLinks)
		require.NoError(t, err)
	}
	_, err = owner.Exec(ctx, `INSERT INTO gray.filters (user_id, name, where_clause)
		SELECT $1, 'theirs ' || g, 'true' FROM generate_series(1, $2::integer) g`, other, spec.otherLinks)
	require.NoError(t, err)

	s.rows = map[string]int{}
	for _, table := range readTables {
		var n int
		require.NoError(t, owner.QueryRow(ctx, `SELECT count(*) FROM `+table).Scan(&n))
		require.Less(t, n, 30_000, "%s: ANALYZE would sample it", table)
		s.rows[table] = n
	}
	if analyzed {
		tdb.Analyze(t)
	} else {
		tdb.RequireNoStatistics(t)
	}
	require.NoError(t, tdb.AsUser(t, s.caller, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id FROM gray.tasks_computed`)
		if err != nil {
			return err
		}
		s.live, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		return err
	}))
	require.Len(t, s.live, 20)
	return s
}

// liveWhere is the ids of the caller's live tasks that match.
func (s *shape) liveWhere(match func(callerTask) bool) []uuid.UUID {
	var out []uuid.UUID
	for _, c := range s.tasks {
		if !c.deleted && match(c) {
			out = append(out, c.id)
		}
	}
	return out
}

// firstInDefaultOrder is the live task the default order puts first:
// undated tasks last, then by due date, priority and creation, which is n
// order. The default order's due time, between the date and the priority,
// orders nothing here: no task of the shape has one.
func (s *shape) firstInDefaultOrder() uuid.UUID {
	live := slices.DeleteFunc(slices.Clone(s.tasks), func(c callerTask) bool { return c.deleted })
	slices.SortFunc(live, func(a, b callerTask) int {
		switch {
		case (a.due == nil) != (b.due == nil):
			if a.due == nil {
				return 1
			}
			return -1
		case a.due != nil && *a.due != *b.due:
			return cmp.Compare(*a.due, *b.due)
		case a.priority != b.priority:
			return cmp.Compare(a.priority, b.priority)
		}
		return cmp.Compare(a.n, b.n)
	})
	return live[0].id
}

// bounds are the most rows-read counts a request of the caller's may reach
// in each table: 6 reads of each of the caller's rows, deleted ones
// included, as TestShortIDsReadOnlyTheCallersTasks bounds its rows, and 12
// in counter units, since the counters count a row read through an index
// twice, as an index entry and as the row fetched. A labels subplan may
// read each of the caller's labels once for each task it builds labels
// for, and a task's project is read again for each task, so gray.labels'
// and gray.projects' bounds are per task.
func (s *shape) bounds() map[string]int64 {
	out := map[string]int64{}
	for _, table := range readTables {
		out[table] = int64(12 * s.callerRows[table])
	}
	for _, table := range []string{"gray.labels", "gray.projects"} {
		out[table] *= int64(s.callerRows["gray.tasks"])
	}
	return out
}

// markerPlaces reads where marker appears in a filter's plan: how many
// nodes are the fence, in how many nodes beneath a fence the marker
// appears, and in how many in all.
func markerPlaces(root map[string]any, marker string) (fences, below, anywhere int) {
	walkPlan(root, false, func(n map[string]any, belowFence bool) {
		if isFence(n) {
			fences++
		}
		if strings.Contains(nodeText(n), marker) {
			anywhere++
			if belowFence {
				below++
			}
		}
	})
	return fences, below, anywhere
}

// aRecordsTask and aRecordsEvents are the names of a track record's two
// statements, rollForwardRead roll-forward's request's, titleSearch the
// title search's, theHome the home screen's, aProjectsHome a project's home
// screen's, theOpenCounts the open counts' and theCheckForATask the home's
// check for a task.
const (
	aRecordsTask     = "a track record's task"
	aRecordsEvents   = "a track record's events"
	rollForwardRead  = "roll-forward's read"
	titleSearch      = "a title search"
	theHome          = "the home screen"
	aProjectsHome    = "the project's home screen"
	theOpenCounts    = "the open counts"
	theCheckForATask = "the check for a task"
)

// shapeRequest is one of the server's statements on gray.tasks, as a
// request makes it.
type shapeRequest struct {
	name string
	// run makes it through the store's own function and returns the ids of
	// the tasks it answers.
	run func(ctx context.Context, tx pgx.Tx) ([]uuid.UUID, error)
	// explain returns its plan, EXPLAIN (ANALYZE, VERBOSE, FORMAT JSON),
	// which runs the statement, after settings: in the transaction, or for
	// a filter in its savepoint after setUpFilter.
	explain func(ctx context.Context, tx pgx.Tx, settings ...string) map[string]any
	want    []uuid.UUID
	filter  bool // a filter, whose expressions must stay above the fence
}

// projectsOf is the project of each of tasks that match, once a task.
func projectsOf(tasks []callerTask, match func(callerTask) bool) []uuid.UUID {
	var out []uuid.UUID
	for _, c := range tasks {
		if match(c) {
			out = append(out, c.project)
		}
	}
	return out
}

func taskIDs(list []wire.Task, err error) ([]uuid.UUID, error) {
	var ids []uuid.UUID
	for _, task := range list {
		ids = append(ids, task.ID)
	}
	return ids, err
}

// shapeRequests are the list (a page of 200 and of 1), a get, a resolve,
// roll-forward's read, a title search, the home screen, a project's home
// screen, the open counts, the check for a task, and the filters of design
// 7.2(a), each carrying fenceMarker.
func shapeRequests(t *testing.T, s *shape) []shapeRequest {
	t.Helper()
	ctx := context.Background()
	var today wire.Date
	require.NoError(t, s.pool.WithUser(ctx, s.caller, func(tx pgx.Tx) error {
		me, err := GetMe(ctx, tx)
		today = me.Today
		return err
	}))
	target := s.tasks[10].id
	// recurring is the caller's first repeating task, whose track record
	// "a track record's task" and "a track record's events" read.
	recurring := s.tasks[17].id
	require.True(t, s.tasks[17].recurring)
	lo, hi, err := prefixRange(hexOf(target)[:8])
	require.NoError(t, err)
	// first is the caller's first project, the personal one, whose home
	// "the project's home screen" reads.
	first := s.tasks[0].project
	explain := func(sql string, args ...any) func(context.Context, pgx.Tx, ...string) map[string]any {
		return func(ctx context.Context, tx pgx.Tx, settings ...string) map[string]any {
			for _, setting := range settings {
				_, err := tx.Exec(ctx, setting)
				require.NoError(t, err, setting)
			}
			return explainPlan(t, ctx, tx, sql, args...)
		}
	}
	list := func(limit int) shapeRequest {
		return shapeRequest{
			name: fmt.Sprintf("the list, a page of %d", limit),
			run: func(ctx context.Context, tx pgx.Tx) ([]uuid.UUID, error) {
				return taskIDs(ListTasks(ctx, tx, s.live, nil, Page{Limit: limit}))
			},
			explain: explain(listTasksSQL, s.live, (*uuid.UUID)(nil), "", false, limit, 0),
		}
	}
	page200, page1 := list(200), list(1)
	page200.want, page1.want = s.live, []uuid.UUID{s.firstInDefaultOrder()}
	requests := []shapeRequest{page200, page1,
		{
			name: "a get",
			run: func(ctx context.Context, tx pgx.Tx) ([]uuid.UUID, error) {
				task, err := GetTask(ctx, tx, target)
				return []uuid.UUID{task.ID}, err
			},
			explain: explain(getTaskSQL, target),
			want:    []uuid.UUID{target},
		},
		{
			name: "a resolve",
			run: func(ctx context.Context, tx pgx.Tx) ([]uuid.UUID, error) {
				id, err := ResolveTask(ctx, tx, hexOf(target)[:8])
				return []uuid.UUID{id}, err
			},
			explain: explain(resolveTaskSQL, lo, hi),
			want:    []uuid.UUID{target},
		},
		{
			name: aRecordsTask,
			run: func(ctx context.Context, tx pgx.Tx) ([]uuid.UUID, error) {
				rt, err := GetRecordTask(ctx, tx, recurring)
				if err != nil || rt.RRule == nil {
					return nil, err
				}
				return []uuid.UUID{recurring}, nil
			},
			explain: explain(recordTaskSQL, recurring),
			want:    []uuid.UUID{recurring},
		},
		{
			// The task's one event, a completion, once.
			name: aRecordsEvents,
			run: func(ctx context.Context, tx pgx.Tx) ([]uuid.UUID, error) {
				events, err := ListRecordEvents(ctx, tx, recurring, time.Time{})
				var ids []uuid.UUID
				for range events {
					ids = append(ids, recurring)
				}
				return ids, err
			},
			explain: explain(recordEventsSQL, recurring, time.Time{}),
			want:    []uuid.UUID{recurring},
		},
		{
			name: rollForwardRead,
			run: func(ctx context.Context, tx pgx.Tx) ([]uuid.UUID, error) {
				tasks, err := OverdueToRoll(ctx, tx, today, nil, 200)
				var ids []uuid.UUID
				for _, o := range tasks {
					ids = append(ids, o.ID)
				}
				return ids, err
			},
			explain: explain(overdueToRollSQL, today, (*wire.Date)(nil), 200, uuid.Nil),
			want:    s.liveWhere(func(c callerTask) bool { return c.recurring && c.overdue() }),
		},
		{
			// The caller's titles are a01 to a24, so "A1", matched ignoring
			// case, is a10 to a19; the other user's are b1 to bN.
			name: titleSearch,
			run: func(ctx context.Context, tx pgx.Tx) ([]uuid.UUID, error) {
				return TaskIDsWithTitle(ctx, tx, "A1")
			},
			explain: explain(taskIDsWithTitleSQL, likeContains("A1"), MaxFilterMatches+1),
			want:    s.liveWhere(func(c callerTask) bool { return c.n >= 10 && c.n <= 19 }),
		},
		{
			// Every open task of the shape is in a section: the overdue ones
			// (due yesterday, and the two recurring ones two days ago, not
			// rolled here) in Overdue, those due in five days in Coming up,
			// and the undated ones, all ready, in Ready; none is more than
			// 50 to a section.
			name: theHome,
			run: func(ctx context.Context, tx pgx.Tx) ([]uuid.UUID, error) {
				rows, _, err := HomeTasks(ctx, tx, 50, nil)
				var ids []uuid.UUID
				for _, r := range rows {
					ids = append(ids, r.Task.ID)
				}
				return ids, err
			},
			explain: explain(homeSQL, 50),
			want:    s.liveWhere(func(c callerTask) bool { return !c.completed }),
		},
		{
			// The caller's first project's home: every open task of it is in
			// a section, as on the Overview's, and Later holds none here,
			// since every undated task of the shape is ready.
			name: aProjectsHome,
			run: func(ctx context.Context, tx pgx.Tx) ([]uuid.UUID, error) {
				rows, _, err := HomeTasks(ctx, tx, 50, &first)
				var ids []uuid.UUID
				for _, r := range rows {
					ids = append(ids, r.Task.ID)
				}
				return ids, err
			},
			explain: explain(projectHomeSQL, 50, first),
			want:    s.liveWhere(func(c callerTask) bool { return !c.completed && c.project == first }),
		},
		{
			// The open counts answer no task: run gives each project's id once
			// for each task it counts, and want each open task's project, so
			// that the two are equal exactly when every count is.
			name: theOpenCounts,
			run: func(ctx context.Context, tx pgx.Tx) ([]uuid.UUID, error) {
				counts, err := OpenCounts(ctx, tx)
				var ids []uuid.UUID
				for _, c := range counts {
					for range c.Count {
						ids = append(ids, c.ProjectID)
					}
				}
				return ids, err
			},
			explain: explain(openCountsSQL),
			want:    projectsOf(s.tasks, func(c callerTask) bool { return !c.deleted && !c.completed }),
		},
		{
			// The check answers no task: run gives the nil id once when it
			// says the caller has had a task, which every shape's caller has.
			name: theCheckForATask,
			run: func(ctx context.Context, tx pgx.Tx) ([]uuid.UUID, error) {
				ever, err := EverHadTask(ctx, tx)
				if !ever {
					return nil, err
				}
				return []uuid.UUID{uuid.Nil}, err
			},
			explain: explain(everHadTaskSQL),
			want:    []uuid.UUID{uuid.Nil},
		},
	}
	everyColumn := `id IS NOT NULL AND title IS NOT NULL AND description IS NOT NULL AND project IS NOT NULL
		AND labels IS NOT NULL AND priority IS NOT NULL AND (due_date IS NULL OR due_date IS NOT NULL)
		AND (due_time IS NULL OR due_time IS NOT NULL) AND is_overdue IS NOT NULL AND is_ready IS NOT NULL
		AND is_recurring IS NOT NULL AND (completed_at IS NULL OR completed_at IS NOT NULL)
		AND created_at IS NOT NULL AND updated_at IS NOT NULL`
	for _, f := range []struct {
		name, where string
		match       func(callerTask) bool
	}{
		{"the default filter", filter.DefaultTaskFilter, func(c callerTask) bool { return !c.completed }},
		{"true", `true`, func(callerTask) bool { return true }},
		{"a label", `'x' = ANY(labels)`, func(c callerTask) bool { return c.labelX }},
		{"a title", `title >= 'a'`, func(callerTask) bool { return true }},
		{"a priority", `priority = 1`, func(c callerTask) bool { return c.priority == 1 }},
		{"overdue", `is_overdue`, func(c callerTask) bool { return c.overdue() }},
		{"an ordering on the description", `description < 'desc 10'`, func(c callerTask) bool { return c.n < 10 }},
		{"every column", everyColumn, func(callerTask) bool { return true }},
	} {
		expr := parseFilter(t, `(`+f.where+`) AND title <> '`+fenceMarker+`'`)
		requests = append(requests, shapeRequest{
			name: "the filter " + f.name,
			run: func(ctx context.Context, tx pgx.Tx) ([]uuid.UUID, error) {
				return TaskIDsMatchingWithin(ctx, tx, expr, "UTC", planTestTimeout)
			},
			explain: func(ctx context.Context, tx pgx.Tx, settings ...string) map[string]any {
				return planRoot(t, explainFilterWith(t, ctx, tx, "ANALYZE, VERBOSE, FORMAT JSON", expr, settings...))
			},
			want:   s.liveWhere(f.match),
			filter: true,
		})
	}
	return requests
}

// requestShape is a shape TestRequestsReadOnlyTheCallersRows builds, and
// what its control expects there.
type requestShape struct {
	name string
	spec shapeSpec
	// tempted is the tables each request reads by a sequential scan once
	// it has statistics and sequential scans are back on, which the control
	// asserts; nil for a shape with no control.
	tempted func(r shapeRequest) []string
}

// requestShapes are the shapes, each found by trying, with the setting on
// and statistics, which requests scan there.
var requestShapes = []requestShape{
	{
		// A two-project caller beside one user's 14,000 tasks in a single
		// project, the shape in which roll-forward's read and the filter
		// scanned (design 5.4 and 6.1): Postgres estimates the policy's = ANY
		// as ten elements of one in ndistinct each, which in a table of
		// three projects is the whole table. Roll-forward's read, the title
		// search, the home screen, the open counts and every filter scan it.
		// The list, a project's home screen, a get and a resolve do not, for
		// this caller, with the setting or without: the list and a project's
		// home, whose short ids are the list's window, do for a one-project
		// caller, the shape of TestListReadsOnlyTheCallersTasks (and of
		// TestHomeReadsOnlyTheCallersTasks, where the home, a project's home
		// and the open counts do too), and a get and a resolve only in a
		// small table (below).
		name: "few projects",
		spec: shapeSpec{callerProjects: 2, otherProjects: 1, otherTasks: 14_000, otherLabels: 5_000, otherLinks: 5_000},
		tempted: func(r shapeRequest) []string {
			switch {
			case r.filter, r.name == rollForwardRead, r.name == titleSearch, r.name == theHome, r.name == theOpenCounts:
				return []string{"gray.tasks"}
			}
			return nil
		},
	},
	{
		// The same tasks over 200 projects, the shape whose plans started
		// from every project before migration 0011. What it holds is the
		// policies' index condition, not the setting: nothing here scans
		// with sequential scans on either, in either state, so it has no
		// control.
		name: "many projects",
		spec: shapeSpec{callerProjects: 2, otherProjects: 200, otherTasks: 14_000, otherLabels: 5_000, otherLinks: 5_000},
	},
	{
		// Two users with little, as in a new database: a table of a few
		// pages, which Postgres would sooner read whole than descend an
		// index into. Every request scans gray.tasks, a get and a resolve
		// too, which scanned in no larger shape tried: beside one other
		// project, a get up to 125 of the other user's tasks and a resolve
		// up to 100, neither at 150, 300, 600 or 14,000. The table is
		// smaller than bounds, so here the plan, not the count, is what
		// fails without the setting. The check for a task scans it too, but
		// stops at the caller's first task, which this shape seeds before
		// the other user's, and so reads none of theirs here: its control is
		// TestEverHadTaskReadsOnlyTheCallersTasks's, which seeds the other
		// user's first and holds a caller with no task. A track record's
		// events read gray.task_events alone, and scan it whole, the other
		// user's events with it.
		//
		// The other user has 20 labels, and a link, a comment and an event
		// on each of 50 tasks. Before migration 0011's step 7, a label
		// subplan joined a task's links to gray.labels by a merge join
		// along labels_pkey in some of these databases, with the policy a
		// filter, and read the other user's labels whatever the setting;
		// TestEveryStatementReadsOnlyTheCallersRows holds that closed over
		// many such databases.
		name: "a small table",
		spec: shapeSpec{callerProjects: 2, otherProjects: 1, otherTasks: 50, otherLabels: 20, otherLinks: 50},
		tempted: func(r shapeRequest) []string {
			switch r.name {
			case theCheckForATask:
				return nil
			case aRecordsEvents:
				return []string{"gray.task_events"}
			}
			return []string{"gray.tasks"}
		},
	},
}

// No request reads another user's rows, in any shape or statistics state
// (membership design, 7.2(a), (b) and (c)). Each shape and state is its own
// database, shared by the subtests, which only read. The control runs where
// the shape tempts a scan, with statistics: the design's scans (5.2, 5.4)
// were seen with them, and without them nothing in these shapes scanned, with the setting or
// without. The list's own control is TestListReadsOnlyTheCallersTasks's.
func TestRequestsReadOnlyTheCallersRows(t *testing.T) {
	t.Parallel()
	for _, rs := range requestShapes {
		for _, analyzed := range []bool{false, true} {
			t.Run(rs.name+", "+map[bool]string{false: "unanalyzed", true: "analyzed"}[analyzed], func(t *testing.T) {
				t.Parallel()
				s := buildShape(t, rs.spec, analyzed)
				t.Run("reads only the caller's rows", func(t *testing.T) { readsOnlyTheCallersRows(t, s) })
				t.Run("the fence holds under a scan", func(t *testing.T) { fenceHoldsUnderAScan(t, s) })
				t.Run("the policy function runs once a statement", func(t *testing.T) { policyFunctionRunsOnce(t, s) })
				if analyzed && rs.tempted != nil {
					t.Run("the control scans", func(t *testing.T) { controlScans(t, s, rs.tempted) })
				}
				// Last: it turns auto_explain on for the connections opened
				// after it.
				t.Run("the membership function reads by user", func(t *testing.T) { membershipsReadByUser(t, s) })
			})
		}
	}
}

// Each request, through the store's own function, reads no more of each
// table of readTables than bounds allows; its plan has no sequential scan of
// any of them, and every scan of a table of gray is bounded by an equality
// on its index's leading column (testdb.LeadingWalks); a filter's own expressions
// sit on the fence or above it; and it answers exactly the caller's
// expected tasks. Each filter runs twice: as the server runs it, and in a
// transaction that turned sequential scans back on, so that the filter's
// own setting in its savepoint is all that holds it.
func readsOnlyTheCallersRows(t *testing.T, s *shape) {
	ctx := context.Background()
	bounds := s.bounds()
	lead := s.tdb.LeadingColumns(t)
	for _, r := range shapeRequests(t, s) {
		modes := []string{""}
		if r.filter {
			modes = append(modes, ", the filter's own setting alone")
		}
		for _, mode := range modes {
			name := r.name + mode
			require.NoError(t, s.pool.WithUser(ctx, s.caller, func(tx pgx.Tx) error {
				if mode != "" {
					_, err := tx.Exec(ctx, `SET LOCAL enable_seqscan = on`)
					require.NoError(t, err)
				}
				before := rowsRead(t, ctx, tx)
				got, err := r.run(ctx, tx)
				require.NoError(t, err, name)
				after := rowsRead(t, ctx, tx)
				var counts []string
				for _, table := range readTables {
					read := after[table] - before[table]
					counts = append(counts, fmt.Sprintf("%d of %s", read, table))
					assert.LessOrEqual(t, read, bounds[table], "%s read more of %s than the caller has", name, table)
				}
				t.Logf("%s: %s", name, strings.Join(counts, ", "))
				assert.ElementsMatch(t, r.want, got, name)

				root := r.explain(ctx, tx)
				for _, table := range readTables {
					assert.Zero(t, seqScansOf(root, strings.TrimPrefix(table, "gray.")), "%s: a sequential scan of %s", name, table)
				}
				assert.Empty(t, testdb.LeadingWalks(root, lead), "%s: a scan not bounded by its index's leading column", name)
				if r.filter {
					fences, below, anywhere := markerPlaces(root, fenceMarker)
					assert.Equal(t, 1, fences, "%s: the fence", name)
					assert.Zero(t, below, "%s: the filter is evaluated beneath the fence", name)
					assert.Positive(t, anywhere, "%s: the marker is nowhere in the plan", name)
				}
				return nil
			}))
		}
	}
}

// Under a plan forced to scan gray.tasks whole, in the filter's own
// savepoint, the filter's expressions still run only on the fence or above
// it: the fence, not the choice of scan, keeps them off other users' rows
// (7.2(b)).
func fenceHoldsUnderAScan(t *testing.T, s *shape) {
	ctx := context.Background()
	expr := parseFilter(t, `title >= 'a' AND title <> '`+fenceMarker+`'`)
	require.NoError(t, s.pool.WithUser(ctx, s.caller, func(tx pgx.Tx) error {
		root := planRoot(t, explainFilterWith(t, ctx, tx, "ANALYZE, VERBOSE, FORMAT JSON", expr,
			`SET LOCAL enable_indexscan = off`, `SET LOCAL enable_indexonlyscan = off`,
			`SET LOCAL enable_bitmapscan = off`, `SET LOCAL enable_seqscan = on`))
		assert.Positive(t, seqScansOfTasks(root), "the scan was not forced")
		fences, below, anywhere := markerPlaces(root, fenceMarker)
		assert.Equal(t, 1, fences)
		assert.Zero(t, below, "the filter is evaluated beneath the fence")
		assert.Positive(t, anywhere)
		return nil
	}))
}

// gray.member_project_ids() runs once a statement, as an InitPlan, and no
// condition evaluated row by row calls it: for a list of 1,000, a filter,
// a get, a resolve (7.2(c)), the home screen, a project's home screen, the
// open counts, the check for a task and a track record's two statements.
// Every node that shows a
// call is the root of an InitPlan run at most once.
func policyFunctionRunsOnce(t *testing.T, s *shape) {
	ctx := context.Background()
	target, recurring := s.tasks[10].id, s.tasks[17].id
	lo, hi, err := prefixRange(hexOf(target)[:8])
	require.NoError(t, err)
	require.NoError(t, s.pool.WithUser(ctx, s.caller, func(tx pgx.Tx) error {
		plans := map[string]map[string]any{
			"the list":             explainPlan(t, ctx, tx, listTasksSQL, s.live, (*uuid.UUID)(nil), "", false, 1000, 0),
			"a get":                explainPlan(t, ctx, tx, getTaskSQL, target),
			"a resolve":            explainPlan(t, ctx, tx, resolveTaskSQL, lo, hi),
			"a filter":             planRoot(t, explainFilter(t, ctx, tx, "ANALYZE, VERBOSE, FORMAT JSON", parseFilter(t, "true"))),
			"the home":             explainPlan(t, ctx, tx, homeSQL, 50),
			"the project's home":   explainPlan(t, ctx, tx, projectHomeSQL, 50, s.tasks[0].project),
			"the open counts":      explainPlan(t, ctx, tx, openCountsSQL),
			"the check for a task": explainPlan(t, ctx, tx, everHadTaskSQL),
			aRecordsTask:           explainPlan(t, ctx, tx, recordTaskSQL, recurring),
			aRecordsEvents:         explainPlan(t, ctx, tx, recordEventsSQL, recurring, time.Time{}),
		}
		for name, root := range plans {
			calls, ran := 0, 0
			walkPlan(root, false, func(n map[string]any, _ bool) {
				if !strings.Contains(nodeText(n), "member_project_ids(") {
					return
				}
				calls++
				assert.Equal(t, "InitPlan", n["Parent Relationship"], "%s: a %v calls gray.member_project_ids()", name, n["Node Type"])
				loops, _ := n["Actual Loops"].(float64)
				assert.LessOrEqual(t, loops, 1.0, "%s: %v ran %v times", name, n["Subplan Name"], loops)
				if loops == 1 {
					ran++
				}
			})
			assert.Positive(t, calls, "%s: nothing calls gray.member_project_ids()", name)
			assert.Positive(t, ran, "%s: no InitPlan of gray.member_project_ids() ran", name)
		}
		return nil
	}))
}

// gray.member_project_ids()'s body, which every policy runs once a
// statement, reads the caller's memberships through
// project_members_user_id_idx by user_id, beside the shape's other user, and
// so reads no other user's index entries (readsMembershipsByUser): for a
// get, a list, a filter, the home screen, a project's home screen, the open
// counts and the check for a task, as Postgres reports the
// body's plan when it runs (testdb.ExplainNested), which EXPLAIN shows as
// an InitPlan's one node.
func membershipsReadByUser(t *testing.T, s *shape) {
	ctx := context.Background()
	s.tdb.ExplainNested(t)
	body := memberProjectIDsBody(t, s)
	rec := &testdb.Recorder{}
	pool := s.tdb.RecordingPool(t, rec)
	expr := parseFilter(t, `true`)
	for name, run := range map[string]func(tx pgx.Tx) error{
		"a get":    func(tx pgx.Tx) error { _, err := GetTask(ctx, tx, s.tasks[10].id); return err },
		"the list": func(tx pgx.Tx) error { _, err := ListTasks(ctx, tx, s.live, nil, Page{Limit: 200}); return err },
		"the home": func(tx pgx.Tx) error { _, _, err := HomeTasks(ctx, tx, 50, nil); return err },
		"the project's home": func(tx pgx.Tx) error {
			_, _, err := HomeTasks(ctx, tx, 50, &s.tasks[0].project)
			return err
		},
		"the open counts":      func(tx pgx.Tx) error { _, err := OpenCounts(ctx, tx); return err },
		"the check for a task": func(tx pgx.Tx) error { _, err := EverHadTask(ctx, tx); return err },
		"a filter": func(tx pgx.Tx) error {
			_, err := TaskIDsMatchingWithin(ctx, tx, expr, "UTC", planTestTimeout)
			return err
		},
	} {
		rec.Start()
		require.NoError(t, pool.WithUser(ctx, s.caller, run), name)
		_, reported := rec.Stop(t)
		bodies := 0
		for _, p := range reported {
			if p.Query != body {
				continue
			}
			bodies++
			t.Logf("%s: gray.member_project_ids()'s body: %s", name, planSummary(p.Root))
			assert.True(t, readsMembershipsByUser(p.Root), "%s: gray.member_project_ids() read gray.project_members "+
				"other than through project_members_user_id_idx by user_id: %s", name, planSummary(p.Root))
		}
		assert.Positive(t, bodies, "%s: no plan of gray.member_project_ids()'s body was reported", name)
	}
}

// The control: with sequential scans back on after the transaction's first
// statement, and for a filter after setUpFilter too, each request scans
// every table tempted names for it and reads at least as many of that
// table's rows as the other user has, so without the setting the checks
// above would fail for it, and the shape tests what it claims. Each run
// counts as readsOnlyTheCallersRows does; a filter's is its EXPLAIN
// (ANALYZE), which runs it. If a tempted request no longer scans, a change
// in Postgres or the schema has made the shape tempt no scan: find one that
// does, keeping every table under 30,000 rows, rather than drop it.
func controlScans(t *testing.T, s *shape, tempted func(shapeRequest) []string) {
	ctx := context.Background()
	const on = `SET LOCAL enable_seqscan = on`
	for _, r := range shapeRequests(t, s) {
		require.NoError(t, s.pool.WithUser(ctx, s.caller, func(tx pgx.Tx) error {
			var root map[string]any
			before := rowsRead(t, ctx, tx)
			if r.filter {
				root = r.explain(ctx, tx, on)
			} else {
				_, err := tx.Exec(ctx, on)
				require.NoError(t, err)
				_, err = r.run(ctx, tx)
				require.NoError(t, err, r.name)
			}
			after := rowsRead(t, ctx, tx)
			if !r.filter {
				root = r.explain(ctx, tx)
			}
			var counts []string
			for _, table := range readTables {
				counts = append(counts, fmt.Sprintf("%d of %s (%d sequential scans)", after[table]-before[table], table,
					seqScansOf(root, strings.TrimPrefix(table, "gray."))))
			}
			t.Logf("%s, sequential scans on: %s", r.name, strings.Join(counts, ", "))
			for _, table := range tempted(r) {
				others := int64(s.rows[table] - s.callerRows[table])
				assert.Positive(t, seqScansOf(root, strings.TrimPrefix(table, "gray.")),
					"%s does not scan %s without the setting: the shape tempts no scan", r.name, table)
				assert.GreaterOrEqual(t, after[table]-before[table], others,
					"%s does not read the other user's rows of %s without the setting", r.name, table)
			}
			return nil
		}))
	}
}
