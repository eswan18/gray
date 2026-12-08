package store

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/eswan18/gray/api/wire"
)

// HomeSection is one of the home screen's sections: its key
// and name, and its rule as a filter over api.tasks, exactly as the screen
// shows it.
type HomeSection struct {
	Key, Name, SQL string
	// HideWhenEmpty: the screen leaves the section out when it holds none.
	HideWhenEmpty bool
	// GroupByDay: the screen groups the section by due date.
	GroupByDay bool
	// ProjectOnly: the section is a project's home's alone; the Overview's
	// home has every other.
	ProjectOnly bool
}

// Each section's rule, twice, side by side: as the screen shows it, over
// api.tasks, and as the home's CASE branch, over gray.tasks_computed, where
// api.tasks' due_date is display_due_date and CURRENT_DATE, in a filter's
// time zone, is the view's today. internal/ops' TestHomeSectionsAreTheirSQL
// holds each pair together, through the real filter path.
const (
	overdueRule = `due_date < CURRENT_DATE AND completed_at IS NULL`
	overdueCase = `t.display_due_date < t.today AND t.completed_at IS NULL`

	todayRule = `due_date = CURRENT_DATE AND completed_at IS NULL`
	todayCase = `t.display_due_date = t.today AND t.completed_at IS NULL`

	comingUpRule = `due_date BETWEEN CURRENT_DATE + 1 AND CURRENT_DATE + 7 AND completed_at IS NULL`
	comingUpCase = `t.display_due_date BETWEEN t.today + 1 AND t.today + 7 AND t.completed_at IS NULL`

	beyondRule = `is_ready AND completed_at IS NULL AND (due_date IS NULL OR due_date > CURRENT_DATE + 7)`
	beyondCase = `t.is_ready AND t.completed_at IS NULL
                    AND (t.display_due_date IS NULL OR t.display_due_date > t.today + 7)`

	laterRule = `NOT is_ready AND completed_at IS NULL AND (due_date IS NULL OR due_date > CURRENT_DATE + 7)`
	laterCase = `NOT t.is_ready AND t.completed_at IS NULL
                    AND (t.display_due_date IS NULL OR t.display_due_date > t.today + 7)`
)

// HomeSections are the home screen's sections, in the order the screen
// shows them; the home's statements number section i as i+1. The
// Overview's home (homeSQL) has the first four; a project's home
// (projectHomeSQL) has all five, Later, the one ProjectOnly section, last,
// so that a section's number is its index in either. Each SQL is the
// section's whole rule over api.tasks, its exclusions included, so that a
// task list whose where is that SQL selects exactly the section's tasks
// (the owner's decision); on a project's home, a task list
// with that where and the project's project_id. api.tasks' own condition,
// NOT is_expired, is the statements' WHERE.
//
// The rules are disjoint, so a task is in one section at most and the
// CASE's order changes nothing. By the shown due date alone, a task is
// shown on a day before today (Overdue), on today (Today), on one of the
// next seven days (Coming up), or after them or on none; Beyond and Later
// split that last case by is_ready, which is never null: a one-off's is
// whether its ready date has come, and a repeating task's whether its due
// date less its lead days has, a repeating task always having a due date
// (tasks_repeating_needs_due_date). So Overdue, Today, Coming up and Beyond
// hold every open task api.tasks shows that is due within seven days or is
// ready, and with Later every open task it shows: within a project, the
// five sections' counts sum to the project's open count (OpenCounts).
//
// No rule reads is_overdue. A task due today is in Today whether or not its
// time has passed, and Overdue holds only earlier days (the owner's
// decision): a task due at 09:00 is still today's at 10:00,
// its row marked overdue by is_overdue, which keeps its meaning for a
// filter. A bump_today task is shown on today until it is done, so it is in
// Today, late or not, never in Overdue. An open task shown on an earlier
// day is always overdue, so Overdue holds only overdue tasks, and every
// task a filter on is_overdue finds is in Overdue or Today.
//
// Beyond holds what is ready and not due in the next seven days, undated
// tasks among them: the time after Coming up's days, so it follows them,
// and the web app draws it as Coming up's last group. Its key, "ready",
// says what its tasks are: clients read a section by its key, which never
// changes, and a person by its name.
var HomeSections = [...]HomeSection{
	{Key: "overdue", Name: "Overdue", SQL: overdueRule, HideWhenEmpty: true},
	{Key: "today", Name: "Today", SQL: todayRule},
	{Key: "coming_up", Name: "Coming up", SQL: comingUpRule, GroupByDay: true},
	{Key: "ready", Name: "Beyond", SQL: beyondRule},
	{Key: "later", Name: "Later", SQL: laterRule, HideWhenEmpty: true, ProjectOnly: true},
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

// homeSQL reads the Overview's home screen: each section's first $1 tasks,
// in the section's order, each with its section's number (1 to 4,
// HomeSections' order) and size, and Coming up's days, each with its count
// over the whole section, carried on every row as two arrays.
// projectHomeSQL reads a project's, $2: the same, with Later, numbered 5.
// The two are made of the same pieces and differ only in placed: a
// project's keeps that project's tasks alone and has Later's branch.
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
// at most four (on a project's home, five) times $1 tasks and the short
// ids are the list's: the window over all of the caller's tasks, so that a
// task's short id is the same on a project's home as anywhere. Every WITH
// item is MATERIALIZED, so that no estimate can move a later step inside
// an earlier one's scan. The WHERE's completed_at IS NULL drops nothing a
// rule would keep, since every rule requires it. The CASE uses the view's
// today, never CURRENT_DATE: the request's own transaction runs in the
// session's time zone, not the caller's.
const (
	homeSQL = `WITH ` + myProjects + `,
placed AS MATERIALIZED (
    SELECT t.id, t.display_due_date, t.due_time, t.priority, t.created_at,
           CASE
               ` + homeCaseBranches + `
           END AS section
    FROM gray.tasks_computed t
    WHERE NOT t.is_expired AND t.completed_at IS NULL
),
` + homeTail

	projectHomeSQL = `WITH ` + myProjects + `,
placed AS MATERIALIZED (
    SELECT t.id, t.display_due_date, t.due_time, t.priority, t.created_at,
           CASE
               ` + homeCaseBranches + `
               WHEN ` + laterCase + ` THEN 5
           END AS section
    FROM gray.tasks_computed t
    WHERE NOT t.is_expired AND t.completed_at IS NULL AND t.project_id = $2::uuid
),
` + homeTail

	// homeCaseBranches are the Overview's four sections' branches.
	homeCaseBranches = `WHEN ` + overdueCase + ` THEN 1
               WHEN ` + todayCase + ` THEN 2
               WHEN ` + comingUpCase + ` THEN 3
               WHEN ` + beyondCase + ` THEN 4`

	// homeTail is what follows placed in both statements.
	homeTail = `ranked AS MATERIALIZED (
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
    SELECT r.display_due_date AS day, count(*) AS n FROM ranked r WHERE r.section = 3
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
)

// openCountsSQL is how many open tasks each of the caller's live projects
// holds, open as api.tasks and the home's sections mean it: not completed,
// not expired, live, of a live project. A project with none has no row. It
// names no label column, so the view builds no labels for it, and reads
// gray.tasks as homeSQL's placed does: the caller's tasks, through the
// policy's array of the caller's projects.
const openCountsSQL = `SELECT t.project_id, count(*)
FROM gray.tasks_computed t
WHERE NOT t.is_expired AND t.completed_at IS NULL
GROUP BY t.project_id
ORDER BY t.project_id`

// everHadTaskSQL is whether any task is in a project the caller is a
// member of: open, completed, expired or deleted alike, the project live or
// deleted (deleting a project retires none of its memberships). It reads
// gray.tasks, not gray.tasks_computed, which leaves deleted tasks out, one
// of the caller's projects at a time, by an equality on project_id that
// only the indexes led by project_id can serve, and stops at the first task
// it finds: its cost is the caller's number of projects at most, whatever
// other users hold. Sequential scans being off keeps it so: with them on
// and statistics, Postgres reads gray.tasks from its start for the caller's
// first task, and for an account with none, the one the web app asks
// about, reads every other user's (TestEverHadTaskReadsOnlyTheCallersTasks's
// control).
const everHadTaskSQL = `WITH ` + myProjects + `
SELECT EXISTS (
    SELECT FROM my_projects m CROSS JOIN LATERAL (
        SELECT x.id FROM gray.tasks x WHERE x.project_id = m.project_id LIMIT 1
    ) x
)`

// EverHadTask reports whether the caller has ever had a task
// (everHadTaskSQL).
func EverHadTask(ctx context.Context, tx pgx.Tx) (bool, error) {
	var ever bool
	if err := tx.QueryRow(ctx, everHadTaskSQL).Scan(&ever); err != nil {
		return false, wrap("check for a task", err)
	}
	return ever, nil
}

// prefixed is a row whose first columns are scanned into head and the rest
// as Scan's caller asks, so that scanTask can read a task that follows
// other columns.
type prefixed struct {
	pgx.Row
	head []any
}

func (p prefixed) Scan(dest ...any) error { return p.Row.Scan(append(p.head, dest...)...) }

// HomeTasks reads the home screen with at most limit tasks a section, in
// each section's order, sections in HomeSections' order; and each day of
// Coming up once, with its count over the whole section, in order of date.
// With a nil project it reads the Overview's (homeSQL), else that project's
// (projectHomeSQL), which a project the caller cannot see leaves empty: the
// caller checks the project first.
func HomeTasks(ctx context.Context, tx pgx.Tx, limit int, project *uuid.UUID) ([]HomeRow, []HomeDay, error) {
	var rows pgx.Rows
	var err error
	if project == nil {
		rows, err = tx.Query(ctx, homeSQL, limit)
	} else {
		rows, err = tx.Query(ctx, projectHomeSQL, limit, *project)
	}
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

// ProjectOpenCount is how many open tasks a project holds.
type ProjectOpenCount struct {
	ProjectID uuid.UUID
	Count     int
}

// OpenCounts reads each of the caller's live projects that holds an open
// task, with how many it holds, in order of project id (openCountsSQL).
func OpenCounts(ctx context.Context, tx pgx.Tx) ([]ProjectOpenCount, error) {
	rows, err := tx.Query(ctx, openCountsSQL)
	if err != nil {
		return nil, wrap("count the open tasks", err)
	}
	counts, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (ProjectOpenCount, error) {
		var c ProjectOpenCount
		var n int64
		err := row.Scan(&c.ProjectID, &n)
		c.Count = int(n)
		return c, err
	})
	if err != nil {
		return nil, wrap("count the open tasks", err)
	}
	return counts, nil
}
