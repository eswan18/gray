package store

import (
	"cmp"
	"context"
	"fmt"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/db"
	"github.com/eswan18/gray/api/internal/testdb"
	"github.com/eswan18/gray/api/wire"
)

// listTasksBeforeSQL is listTasksSQL as it was before the page was chosen
// first and the short ids came from a window (membership design, D7 and
// D8): the reference TestListMatchesTheOldList holds the list to. It never
// named a membership function, so it still runs.
//
// Its order is its own copy, listOrderReference, not taskListOrder, so that
// a change to the list's order fails TestListMatchesTheOldList until the
// reference is changed with it, on purpose and in this file.
const listTasksBeforeSQL = `WITH ` + myProjects + `
SELECT ` + taskColumns + `
FROM (
    SELECT t.* FROM gray.tasks_computed t
    WHERE t.id = ANY($1::uuid[]) AND ($2::uuid IS NULL OR t.project_id = $2::uuid)
    ORDER BY ` + listOrderReference + `
    LIMIT $5 OFFSET $6
) t CROSS JOIN ` + shortID + `
ORDER BY ` + listOrderReference

// listOrderReference is the order the reference holds the list to. The
// reference exists to catch a change nobody meant, and this one was meant:
// it changed once since the reference was written, when the default order
// and the due_date key learned the due time (the three due_time terms
// after the date's). A day's tasks had come by priority and creation,
// whatever their times; now they come in time order, the untimed ones
// after the timed in either direction, as undated tasks come after dated
// ones. The rest is the order as it was.
const listOrderReference = `
    CASE WHEN $3::text IN ('', 'due_date') THEN t.display_due_date IS NULL END,
    CASE WHEN $3::text IN ('', 'due_date') AND NOT $4::boolean THEN t.display_due_date END ASC,
    CASE WHEN $3::text IN ('', 'due_date') AND $4::boolean THEN t.display_due_date END DESC,
    CASE WHEN $3::text IN ('', 'due_date') THEN t.due_time IS NULL END,
    CASE WHEN $3::text IN ('', 'due_date') AND NOT $4::boolean THEN t.due_time END ASC,
    CASE WHEN $3::text IN ('', 'due_date') AND $4::boolean THEN t.due_time END DESC,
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

// listUser is a user TestListMatchesTheOldList lists the tasks of.
type listUser struct {
	id       uuid.UUID
	projects []uuid.UUID // personal, second
	live     []uuid.UUID // the user's tasks in gray.tasks_computed
	deleted  []uuid.UUID // the user's deleted tasks
}

// The list returns what the list before it returned: every column of every
// row, in order, for every sort key in both directions, pages of 1, 5, 7
// and 200 at offsets from 0 to past the end, with and without a project,
// given every live task or a part of them with ids the list must leave
// out, over random sets of tasks with labels, deleted tasks, links and
// labels, a deleted project, and ties on every sort key, before and after
// the tables are analyzed. Every user's tasks stay in the table as other
// users' tasks.
func TestListMatchesTheOldList(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	tdb := testdb.Fresh(t)
	tdb.Unanalyzed(t)
	pool, err := db.Open(ctx, tdb.AppURL)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	seed := uint64(time.Now().UnixNano())
	t.Logf("seed %d", seed)
	rng := rand.New(rand.NewPCG(seed, 11))
	ids := &idMaker{rng: rng, used: map[string]bool{}}
	var users []listUser
	for range 6 {
		users = append(users, seedListUser(t, ctx, tdb, rng, ids))
	}
	for _, state := range []string{"unanalyzed", "analyzed"} {
		if state == "analyzed" {
			tdb.Analyze(t)
		}
		var seen listSeen
		for i, u := range users {
			other := users[(i+1)%len(users)]
			compareLists(t, ctx, pool, rng, u, other, fmt.Sprintf("%s, user %d, seed %d", state, i, seed), &seen)
		}
		// Rows that only a right window and right labels get right.
		t.Logf("%s: %d rows compared, %d with a short id longer than 4 digits, %d with labels",
			state, seen.rows, seen.longShortIDs, seen.labelled)
		assert.Positive(t, seen.longShortIDs, "%s: no short id longer than 4 digits was compared", state)
		assert.Positive(t, seen.labelled, "%s: no task with labels was compared", state)
	}
}

// listSeen counts the rows compareLists compared.
type listSeen struct{ rows, longShortIDs, labelled int }

// seedListUser makes a user with a personal and a second project, labels Z,
// w, x and y in each, and 10 to 60 tasks over them, as the owner, with ids
// from ids, which share prefixes of every length with ids made before, the
// other users' too, so that short ids of every length occur; with titles,
// priorities, due dates and times, modes and completions drawn from small
// sets (a time is one of three, so that a date's tasks have times to be
// ordered by), and several tasks made in each transaction, so that every
// sort key has ties. Each task is linked to some of its project's labels.
// Then it deletes about a fifth of the links, relinking some of their
// labels, as a user who takes a label off and puts it back does; about a
// fifth of the tasks; one label in two users, with its links, as the server
// deletes one; and the second project one time in four.
func seedListUser(t *testing.T, ctx context.Context, tdb *testdb.DB, rng *rand.Rand, ids *idMaker) listUser {
	t.Helper()
	u := listUser{id: tdb.NewUser(t, "UTC")}
	u.projects = []uuid.UUID{tdb.PersonalProject(t, u.id)}
	require.NoError(t, tdb.AsUser(t, u.id, func(tx pgx.Tx) error {
		var p uuid.UUID
		err := tx.QueryRow(ctx, `SELECT gray.create_project('second')`).Scan(&p)
		u.projects = append(u.projects, p)
		return err
	}))
	labels := map[uuid.UUID][]uuid.UUID{}
	for _, p := range u.projects {
		rows, err := tdb.Owner.Query(ctx, `INSERT INTO gray.labels (project_id, name)
			SELECT $1, n FROM unnest(ARRAY['Z', 'w', 'x', 'y']) n RETURNING id`, p)
		require.NoError(t, err)
		labels[p], err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		require.NoError(t, err)
	}

	titles := []string{"alpha", "beta", "Gamma", "delta"}
	modes := []string{"stay", "bump_today", "expire"}
	times := []string{"07:00", "09:00", "20:00"}
	var tasks []uuid.UUID
	for remaining := 10 + rng.IntN(51); remaining > 0; {
		// One transaction, one now(): its tasks share created_at.
		batch := min(remaining, 1+rng.IntN(6))
		remaining -= batch
		tx, err := tdb.Owner.Begin(ctx)
		require.NoError(t, err)
		for range batch {
			var due *int
			var at *string
			if rng.IntN(3) > 0 {
				d := rng.IntN(21) - 10
				due = &d
				if rng.IntN(3) == 0 {
					at = &times[rng.IntN(len(times))]
				}
			}
			project := u.projects[rng.IntN(2)]
			id := ids.next()
			_, err := tx.Exec(ctx, `
				INSERT INTO gray.tasks (id, project_id, title, priority, due_date, due_time, overdue_mode,
				    completed_at, created_by)
				VALUES ($10, $1, $2, $3, current_date + $4::integer, $5::time, $6,
				    CASE WHEN $7::boolean THEN now() - make_interval(hours => $8::integer) END, $9)`,
				project, titles[rng.IntN(len(titles))], 1+rng.IntN(4), due, at,
				modes[rng.IntN(len(modes))], rng.IntN(3) == 0, rng.IntN(4), u.id, id)
			require.NoError(t, err)
			for _, l := range labels[project] {
				if rng.IntN(2) == 0 {
					_, err := tx.Exec(ctx, `INSERT INTO gray.task_labels (task_id, label_id, project_id)
						VALUES ($1, $2, $3)`, id, l, project)
					require.NoError(t, err)
				}
			}
			tasks = append(tasks, id)
		}
		require.NoError(t, tx.Commit(ctx))
	}

	// Links taken off, and some put back as new links.
	rows, err := tdb.Owner.Query(ctx, `SELECT id, task_id, label_id, project_id FROM gray.task_labels
		WHERE task_id = ANY($1)`, tasks)
	require.NoError(t, err)
	type link struct{ id, task, label, project uuid.UUID }
	links, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (link, error) {
		var l link
		return l, row.Scan(&l.id, &l.task, &l.label, &l.project)
	})
	require.NoError(t, err)
	for _, l := range links {
		if rng.IntN(5) > 0 {
			continue
		}
		_, err := tdb.Owner.Exec(ctx, `UPDATE gray.task_labels SET deleted_at = now() WHERE id = $1`, l.id)
		require.NoError(t, err)
		if rng.IntN(2) == 0 {
			_, err := tdb.Owner.Exec(ctx, `INSERT INTO gray.task_labels (task_id, label_id, project_id)
				VALUES ($1, $2, $3)`, l.task, l.label, l.project)
			require.NoError(t, err)
		}
	}
	if rng.IntN(2) == 0 {
		l := labels[u.projects[rng.IntN(2)]][rng.IntN(4)]
		_, err := tdb.Owner.Exec(ctx, `UPDATE gray.task_labels SET deleted_at = now()
			WHERE label_id = $1 AND deleted_at IS NULL`, l)
		require.NoError(t, err)
		_, err = tdb.Owner.Exec(ctx, `UPDATE gray.labels SET deleted_at = now() WHERE id = $1`, l)
		require.NoError(t, err)
	}

	var touched []uuid.UUID
	for _, id := range tasks {
		if rng.IntN(4) == 0 {
			touched = append(touched, id)
		}
		if rng.IntN(5) == 0 {
			u.deleted = append(u.deleted, id)
		}
	}
	_, err = tdb.Owner.Exec(ctx, `UPDATE gray.tasks SET title = title WHERE id = ANY($1)`, touched)
	require.NoError(t, err)
	_, err = tdb.Owner.Exec(ctx, `UPDATE gray.tasks SET deleted_at = now() WHERE id = ANY($1)`, u.deleted)
	require.NoError(t, err)
	if rng.IntN(4) == 0 {
		_, err = tdb.Owner.Exec(ctx, `UPDATE gray.projects SET deleted_at = now() WHERE id = $1`, u.projects[1])
		require.NoError(t, err)
	}
	require.NoError(t, tdb.AsUser(t, u.id, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id FROM gray.tasks_computed`)
		if err != nil {
			return err
		}
		u.live, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		return err
	}))
	return u
}

// compareLists runs the list and the list before it over u's tasks for
// every sort, direction, page and project, in one transaction, so that both
// see one now(), and requires their rows to be equal. The ids are u's live
// tasks, and then about half of them with u's deleted tasks and other's
// live ones, which the list leaves out, as a filter's ids are a part of the
// caller's tasks while every short id is still found among all of them.
func compareLists(t *testing.T, ctx context.Context, pool *db.Pool, rng *rand.Rand, u, other listUser, name string,
	seen *listSeen) {
	t.Helper()
	var part []uuid.UUID
	for _, id := range u.live {
		if rng.IntN(2) == 0 {
			part = append(part, id)
		}
	}
	part = append(append(part, u.deleted...), other.live...)
	rng.Shuffle(len(part), func(i, j int) { part[i], part[j] = part[j], part[i] })
	idSets := map[string][]uuid.UUID{"every live task": u.live, "a part": part}
	pages := []Page{{Limit: 1}, {Limit: 5, Offset: 40}, {Limit: 7, Offset: 3}, {Limit: 200}}
	projects := []*uuid.UUID{nil, &u.projects[1]}
	require.NoError(t, pool.WithUser(ctx, u.id, func(tx pgx.Tx) error {
		for setName, ids := range idSets {
			for _, sort := range append([]string{""}, taskSortKeys...) {
				for _, desc := range []bool{false, true} {
					for _, pg := range pages {
						for _, project := range projects {
							pg.Sort, pg.Desc = sort, desc
							rows, err := tx.Query(ctx, listTasksBeforeSQL, ids, project, pg.Sort, pg.Desc, pg.Limit, pg.Offset)
							require.NoError(t, err)
							want, err := collect(rows, scanTask)
							require.NoError(t, err)
							got, err := ListTasks(ctx, tx, ids, project, pg)
							require.NoError(t, err)
							require.Equal(t, want, got, "%s, %s: sort %q, desc %v, limit %d, offset %d, project %v",
								name, setName, sort, desc, pg.Limit, pg.Offset, project != nil)
							for _, task := range got {
								seen.rows++
								if len(task.ShortID) > 4 {
									seen.longShortIDs++
								}
								if len(task.Labels) > 0 {
									seen.labelled++
								}
							}
						}
					}
				}
			}
		}
		return nil
	}))
}

// dayTask is a task TestListOrdersADayByItsDueTimes seeds, named by its
// title.
type dayTask struct {
	title    string
	id       byte   // the id's last byte; the first is the user's
	age      int    // minutes before the test began that it was created
	due      *int   // days from today; nil when undated
	at       string // its due time, "" when untimed
	priority int
	mode     string // its overdue mode, "" for stay
}

// day is a pointer to n, a due date's days from today.
func day(n int) *int { return &n }

// A task list's default order is the displayed due date, undated tasks last;
// then the due time, the untimed tasks of a date after its timed ones; then
// priority, creation and id. It had ignored the time: the owner's list of a
// day came by priority and creation alone. A bumped task is ordered as it is
// shown: on today, at its own due time. The key due_date orders by the date
// and the time alone, then by id. Descending reverses the dates and the times
// and every later term, and keeps undated and untimed tasks last, as it
// keeps undated ones last. Pages of every size give the whole list, ties
// split across pages included; and each of two users, whose tasks share the
// dates and times and are among the ids each list is given, lists their own
// alone.
func TestListOrdersADayByItsDueTimes(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	tdb := testdb.Fresh(t)
	pool, err := db.Open(ctx, tdb.AppURL)
	require.NoError(t, err)
	t.Cleanup(pool.Close)

	// The users' zone keeps the test hours away from their midnight: a day
	// that turned between the seeding and a list would move the bumped tasks.
	zone := "UTC"
	if h := time.Now().UTC().Hour(); h < 2 || h >= 22 {
		zone = "Asia/Tokyo"
	}
	a, b := tdb.NewUser(t, zone), tdb.NewUser(t, zone)
	var today wire.Date
	require.NoError(t, pool.WithUser(ctx, a, func(tx pgx.Tx) error {
		me, err := GetMe(ctx, tx)
		today = me.Today
		return err
	}))
	began := time.Now()

	// Two pairs of tasks tie on date, time and priority, and the id order of
	// every group of ties is the reverse of its creation order, so that each
	// term is needed.
	aTasks := []dayTask{
		{title: "yesterday 23:00, not bumped", id: 0x01, age: 100, due: day(-1), at: "23:00", priority: 4},
		{title: "untimed p2", id: 0x55, age: 99, due: day(0), priority: 2},
		{title: "bumped to 08:00", id: 0x11, age: 95, due: day(-3), at: "08:00", priority: 4, mode: "bump_today"},
		{title: "07:00", id: 0x12, age: 90, due: day(0), at: "07:00", priority: 4},
		{title: "20:00 p3", id: 0x41, age: 85, due: day(0), at: "20:00", priority: 3},
		{title: "09:00 first", id: 0x24, age: 80, due: day(0), at: "09:00", priority: 4},
		{title: "untimed first", id: 0x54, age: 75, due: day(0), priority: 4},
		{title: "09:00 second", id: 0x23, age: 70, due: day(0), at: "09:00", priority: 4},
		{title: "09:00 twin, lower id", id: 0x21, age: 60, due: day(0), at: "09:00", priority: 4},
		{title: "09:00 twin, higher id", id: 0x22, age: 60, due: day(0), at: "09:00", priority: 4},
		{title: "10:00", id: 0x31, age: 50, due: day(0), at: "10:00", priority: 4},
		{title: "bumped untimed", id: 0x53, age: 45, due: day(-2), priority: 4, mode: "bump_today"},
		{title: "bumped to 23:00", id: 0x42, age: 40, due: day(-1), at: "23:00", priority: 4, mode: "bump_today"},
		{title: "tomorrow untimed p1", id: 0x61, age: 35, due: day(1), priority: 1},
		{title: "tomorrow 06:00", id: 0x62, age: 30, due: day(1), at: "06:00", priority: 4},
		{title: "undated p4", id: 0x71, age: 25, priority: 4},
		{title: "undated p1", id: 0x72, age: 20, priority: 1},
		{title: "09:00 p3", id: 0x25, age: 10, due: day(0), at: "09:00", priority: 3},
		{title: "untimed last", id: 0x52, age: 5, due: day(0), priority: 4},
	}
	bTasks := []dayTask{
		{title: "B untimed p1", id: 0x01, age: 50, due: day(0), priority: 1},
		{title: "B 08:30", id: 0x02, age: 40, due: day(0), at: "08:30", priority: 4},
		{title: "B undated", id: 0x03, age: 30, priority: 1},
		{title: "B tomorrow 05:00", id: 0x04, age: 20, due: day(1), at: "05:00", priority: 4},
	}
	var ids []uuid.UUID
	for _, u := range []struct {
		user  uuid.UUID
		lead  byte
		tasks []dayTask
	}{{a, 0xaa, aTasks}, {b, 0xbb, bTasks}} {
		project := tdb.PersonalProject(t, u.user)
		for _, task := range u.tasks {
			id := uuid.UUID{u.lead}
			id[15] = task.id
			var at *string
			if task.at != "" {
				at = &task.at
			}
			mode := cmp.Or(task.mode, "stay")
			_, err := tdb.Owner.Exec(ctx, `
				INSERT INTO gray.tasks (id, project_id, title, priority, due_date, due_time, overdue_mode,
				    created_at, created_by)
				VALUES ($1, $2, $3, $4, $5::date + $6::integer, $7::time, $8,
				    $9::timestamptz - make_interval(mins => $10::integer), $11)`,
				id, project, task.title, task.priority, today.Time(), task.due, at, mode, began, task.age, u.user)
			require.NoError(t, err, task.title)
			ids = append(ids, id)
		}
	}

	// list lists as user the tasks among ids, a and b's alike, by page, and
	// returns their titles.
	list := func(user uuid.UUID, page Page) []string {
		t.Helper()
		titles := []string{}
		require.NoError(t, pool.WithUser(ctx, user, func(tx pgx.Tx) error {
			got, err := ListTasks(ctx, tx, ids, nil, page)
			for _, task := range got {
				titles = append(titles, task.Title)
			}
			return err
		}))
		return titles
	}
	cases := []struct {
		name string
		page Page
		want []string
	}{
		{"the default order", Page{}, []string{
			"yesterday 23:00, not bumped",
			"07:00",
			"bumped to 08:00",
			"09:00 p3",
			"09:00 first",
			"09:00 second",
			"09:00 twin, lower id",
			"09:00 twin, higher id",
			"10:00",
			"20:00 p3",
			"bumped to 23:00",
			"untimed p2",
			"untimed first",
			"bumped untimed",
			"untimed last",
			"tomorrow 06:00",
			"tomorrow untimed p1",
			"undated p1",
			"undated p4",
		}},
		{"the default order, descending", Page{Desc: true}, []string{
			"tomorrow 06:00",
			"tomorrow untimed p1",
			"bumped to 23:00",
			"20:00 p3",
			"10:00",
			"09:00 twin, higher id",
			"09:00 twin, lower id",
			"09:00 second",
			"09:00 first",
			"09:00 p3",
			"bumped to 08:00",
			"07:00",
			"untimed last",
			"bumped untimed",
			"untimed first",
			"untimed p2",
			"yesterday 23:00, not bumped",
			"undated p4",
			"undated p1",
		}},
		{"due_date", Page{Sort: "due_date"}, []string{
			"yesterday 23:00, not bumped",
			"07:00",
			"bumped to 08:00",
			"09:00 twin, lower id",
			"09:00 twin, higher id",
			"09:00 second",
			"09:00 first",
			"09:00 p3",
			"10:00",
			"20:00 p3",
			"bumped to 23:00",
			"untimed last",
			"bumped untimed",
			"untimed first",
			"untimed p2",
			"tomorrow 06:00",
			"tomorrow untimed p1",
			"undated p4",
			"undated p1",
		}},
		{"due_date, descending", Page{Sort: "due_date", Desc: true}, []string{
			"tomorrow 06:00",
			"tomorrow untimed p1",
			"bumped to 23:00",
			"20:00 p3",
			"10:00",
			"09:00 p3",
			"09:00 first",
			"09:00 second",
			"09:00 twin, higher id",
			"09:00 twin, lower id",
			"bumped to 08:00",
			"07:00",
			"untimed p2",
			"untimed first",
			"bumped untimed",
			"untimed last",
			"yesterday 23:00, not bumped",
			"undated p1",
			"undated p4",
		}},
	}
	for _, c := range cases {
		page := c.page
		page.Limit = 200
		assert.Equal(t, c.want, list(a, page), "%s: a's list", c.name)
		for _, limit := range []int{1, 2, 3, 7} {
			var paged []string
			for page.Limit, page.Offset = limit, 0; page.Offset < len(c.want)+limit; page.Offset += limit {
				paged = append(paged, list(a, page)...)
			}
			assert.Equal(t, c.want, paged, "%s: a's list, in pages of %d", c.name, limit)
		}
	}
	assert.Equal(t, []string{"B 08:30", "B untimed p1", "B tomorrow 05:00", "B undated"}, list(b, Page{Limit: 200}),
		"b's list")
}
