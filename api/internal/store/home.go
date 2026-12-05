package store

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/eswan18/gray/api/wire"
)

// HomeSection is one of the home screen's sections (web design 5): its key
// and name, and its rule as a filter over api.tasks, exactly as the screen
// shows it.
type HomeSection struct {
	Key, Name, SQL string
	// HideWhenEmpty: the screen leaves the section out when it holds none.
	HideWhenEmpty bool
	// GroupByDay: the screen groups the section by due date.
	GroupByDay bool
}

// HomeSections are the home screen's sections, in the order the screen
// shows them; homeSQL numbers section i as i+1. Each SQL is the section's
// whole rule over api.tasks, its exclusions included, so that a task list
// whose where is that SQL selects exactly the section's tasks (the owner's
// decision, web design 5). homeSQL's CASE is the same four rules over
// gray.tasks_computed, where api.tasks' due_date is display_due_date,
// CURRENT_DATE, in a filter's time zone, is the view's today, and api.tasks'
// own condition, NOT is_expired, is the WHERE's; internal/ops'
// TestHomeSectionsAreTheirSQL holds the two together.
//
// The rules are disjoint by the shown due date alone, so a task is in one
// section at most and the CASE's order changes nothing: Overdue's tasks
// are shown on a day before today, Today's on it, Coming up's on one of the
// next seven days and Ready's after them or on none. Together they hold
// every open task api.tasks shows that is due within seven days or is
// ready: what none holds is a task that is not ready and has no due date
// or one more than seven days away.
//
// No rule reads is_overdue. A task due today is in Today whether or not its
// time has passed, and Overdue holds only earlier days (the owner's
// decision, web design 5): a task due at 09:00 is still today's at 10:00,
// its row marked overdue by is_overdue, which keeps its meaning for a
// filter. A bump_today task is shown on today until it is done, so it is in
// Today, late or not, never in Overdue. An open task shown on an earlier
// day is always overdue, so Overdue holds only overdue tasks, and every
// task a filter on is_overdue finds is in Overdue or Today.
var HomeSections = [...]HomeSection{
	{Key: "overdue", Name: "Overdue", SQL: "due_date < CURRENT_DATE AND completed_at IS NULL", HideWhenEmpty: true},
	{Key: "today", Name: "Today", SQL: "due_date = CURRENT_DATE AND completed_at IS NULL"},
	{Key: "ready", Name: "Ready",
		SQL: "is_ready AND completed_at IS NULL AND (due_date IS NULL OR due_date > CURRENT_DATE + 7)"},
	{Key: "coming_up", Name: "Coming up",
		SQL: "due_date BETWEEN CURRENT_DATE + 1 AND CURRENT_DATE + 7 AND completed_at IS NULL", GroupByDay: true},
}

// HomeRow is one task of the home screen, with its section (an index of
// HomeSections) and how many tasks that section holds in all.
type HomeRow struct {
	Section, SectionCount int
	Task                  wire.Task
}

// HomeDay is a day of Coming up and how many of its tasks fall on it.
type HomeDay struct {
	Date  wire.Date
	Count int
}

// homeSQL reads the home screen: each section's first $1 tasks, in the
// section's order, each with its section's number (1 to 4, HomeSections'
// order) and size, and Coming up's days, each with its count over the
// whole section, carried on every row as two arrays.
//
// placed reads gray.tasks_computed once, without the columns that build
// labels, and gives each open task api.tasks shows the number of the
// section whose rule it meets, or NULL. ranked numbers each section's tasks
// in its order, by shown due date (undated last), time (untimed last),
// priority, creation and id, and counts them: the order in which tasks
// become overdue, so that in Today what is late comes first. Its last
// terms, creation and then the id, which makes the order total, are a task
// list's default order's (taskListOrder; gray ls), so that a task renamed
// keeps its place and tasks otherwise alike come in the order they were
// added. page keeps the first $1 of each, and days counts Coming up's by
// date. The tasks of the page alone are then read whole, by id, with their
// short ids, as listTasksSQL reads its page, so that labels are built for
// at most four times $1 tasks and the short ids are the list's. Every WITH
// item is MATERIALIZED, so that no estimate can move a later step inside
// an earlier one's scan. The WHERE's completed_at IS NULL drops nothing a
// rule would keep, since every rule requires it. The CASE uses the view's
// today, never CURRENT_DATE: the request's own transaction runs in the
// session's time zone, not the caller's.
const homeSQL = `WITH ` + myProjects + `,
placed AS MATERIALIZED (
    SELECT t.id, t.display_due_date, t.due_time, t.priority, t.created_at,
           CASE
               WHEN t.display_due_date < t.today AND t.completed_at IS NULL THEN 1
               WHEN t.display_due_date = t.today AND t.completed_at IS NULL THEN 2
               WHEN t.is_ready AND t.completed_at IS NULL
                    AND (t.display_due_date IS NULL OR t.display_due_date > t.today + 7) THEN 3
               WHEN t.display_due_date BETWEEN t.today + 1 AND t.today + 7 AND t.completed_at IS NULL THEN 4
           END AS section
    FROM gray.tasks_computed t
    WHERE NOT t.is_expired AND t.completed_at IS NULL
),
ranked AS MATERIALIZED (
    SELECT p.id, p.section, p.display_due_date,
           row_number() OVER (PARTITION BY p.section
               ORDER BY p.display_due_date ASC NULLS LAST, p.due_time ASC NULLS LAST,
                        p.priority, p.created_at, p.id) AS place,
           count(*) OVER (PARTITION BY p.section) AS section_count
    FROM placed p
    WHERE p.section IS NOT NULL
),
page AS MATERIALIZED (
    SELECT r.id, r.section, r.place, r.section_count FROM ranked r WHERE r.place <= $1
),
days AS MATERIALIZED (
    SELECT r.display_due_date AS day, count(*) AS n FROM ranked r WHERE r.section = 4
    GROUP BY r.display_due_date
),
` + pageShortIDs + `
SELECT p.section, p.section_count,
       ARRAY(SELECT to_char(d.day, 'YYYY-MM-DD') FROM days d ORDER BY d.day) AS day_dates,
       ARRAY(SELECT d.n FROM days d ORDER BY d.day) AS day_counts,
       ` + taskColumns + `
FROM page p CROSS JOIN LATERAL (
    SELECT c.* FROM gray.tasks_computed c WHERE c.id = p.id LIMIT 1
) t LEFT JOIN LATERAL (
    SELECT sid.short_id FROM sid WHERE sid.id = t.id
) s ON true
ORDER BY p.section, p.place`

// prefixed is a row whose first columns are scanned into head and the rest
// as Scan's caller asks, so that scanTask can read a task that follows
// other columns.
type prefixed struct {
	pgx.Row
	head []any
}

func (p prefixed) Scan(dest ...any) error { return p.Row.Scan(append(p.head, dest...)...) }

// HomeTasks reads the home screen (homeSQL) with at most limit tasks a
// section, in each section's order, sections in HomeSections' order; and
// each day of Coming up once, with its count over the whole section, in
// order of date.
func HomeTasks(ctx context.Context, tx pgx.Tx, limit int) ([]HomeRow, []HomeDay, error) {
	rows, err := tx.Query(ctx, homeSQL, limit)
	if err != nil {
		return nil, nil, wrap("read the home screen", err)
	}
	defer rows.Close()
	var out []HomeRow
	days := []HomeDay{}
	for first := true; rows.Next(); first = false {
		var section, count int64
		var dates []string
		var counts []int64
		var r HomeRow
		if err := scanTask(prefixed{rows, []any{&section, &count, &dates, &counts}}, &r.Task); err != nil {
			return nil, nil, wrap("read the home screen", err)
		}
		r.Section, r.SectionCount = int(section)-1, int(count)
		out = append(out, r)
		if !first {
			continue
		}
		for i, s := range dates {
			d, err := wire.ParseDate(s)
			if err != nil {
				return nil, nil, wrap("read the home screen's days", err)
			}
			days = append(days, HomeDay{Date: d, Count: int(counts[i])})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, nil, wrap("read the home screen", err)
	}
	return out, days, nil
}
