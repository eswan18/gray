package ops_test

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/store"
	"github.com/eswan18/gray/api/internal/webwire"
	"github.com/eswan18/gray/api/wire"
)

// homeZones spread over every offset from -11 to +14, so that at any
// instant one is far from midnight and one is on another date.
var homeZones = []string{"Pacific/Kiritimati", "Pacific/Auckland", "Asia/Tokyo", "Asia/Kolkata",
	"Europe/Moscow", "Europe/Berlin", "UTC", "America/Sao_Paulo", "America/New_York",
	"America/Denver", "America/Los_Angeles", "Pacific/Honolulu", "Pacific/Pago_Pago"}

func localIn(t *testing.T, now time.Time, zone string) time.Time {
	t.Helper()
	loc, err := time.LoadLocation(zone)
	require.NoError(t, err)
	return now.In(loc)
}

// zoneAwayFromMidnight is the first of homeZones whose local time at now is
// between 03:00 and 21:00, so that a due time two hours either side of now
// is still today, and today lasts out the test.
func zoneAwayFromMidnight(t *testing.T, now time.Time) string {
	t.Helper()
	for _, z := range homeZones {
		if h := localIn(t, now, z).Hour(); h >= 3 && h < 21 {
			return z
		}
	}
	require.FailNow(t, "no zone is between 03:00 and 21:00", "at %v", now)
	return ""
}

// zoneOnAnotherDate is the first of homeZones whose local date at now
// differs from from's and whose local time is at least 20 minutes from
// midnight, so that its date lasts out the test too.
func zoneOnAnotherDate(t *testing.T, now time.Time, from string) string {
	t.Helper()
	y, m, d := localIn(t, now, from).Date()
	for _, z := range homeZones {
		l := localIn(t, now, z)
		ly, lm, ld := l.Date()
		minutes := l.Hour()*60 + l.Minute()
		if (ly != y || lm != m || ld != d) && minutes >= 20 && minutes <= 24*60-20 {
			return z
		}
	}
	require.FailNow(t, "no zone is on another date", "at %v, from %s", now, from)
	return ""
}

// homeSeed is one task seedHome makes, and the section it must be in
// before the change of time zone. Dates are days from today (D), times
// hours from the local time when it is seeded (L).
type homeSeed struct {
	name       string
	due        *int
	hours      *int // the due time, L plus hours
	readyIn    *int // a one-off's ready date
	rrule      string
	lead       *int
	overdue    string
	priority   int
	completed  bool
	section    string // the section's key, "" for none; rolled is checked apart
	inDoomed   bool   // in a project that is then deleted
	thenDelete bool
}

func days(n int) *int { return &n }

// homeSeeds are design 5's cases: a task in each section, and beside each
// rule the tasks it must leave out. A task not ready with no due date or one
// more than seven days away is in no section, by the rules' design.
var homeSeeds = []homeSeed{
	{name: "overdue", due: days(-2), section: "overdue"},
	{name: "today", due: days(0), section: "today"},
	{name: "today-timed-past", due: days(0), hours: days(-2), section: "overdue"},
	{name: "today-timed-later", due: days(0), hours: days(2), section: "today"},
	{name: "bumped", due: days(-3), overdue: "bump_today", section: "today"},
	{name: "bumped-timed-past", due: days(-3), hours: days(-2), overdue: "bump_today", section: "overdue"},
	{name: "expired", due: days(-1), overdue: "expire"},
	{name: "expiring-later", due: days(1), overdue: "expire", section: "coming_up"},
	{name: "tomorrow", due: days(1), section: "coming_up"},
	{name: "week", due: days(7), section: "coming_up"},
	{name: "ready-week-plus", due: days(8), section: "ready"},
	{name: "not-ready-week-plus", due: days(8), readyIn: days(5)},
	{name: "ready-undated", section: "ready"},
	{name: "not-ready-undated", readyIn: days(1)},
	{name: "ready-soon", due: days(3), section: "coming_up"},
	{name: "not-ready-soon", due: days(3), readyIn: days(2), section: "coming_up"},
	{name: "completed", due: days(0), completed: true},
	{name: "repeating", due: days(0), rrule: "FREQ=DAILY", priority: 1, section: "today"},
	{name: "repeating-lead", due: days(10), rrule: "FREQ=WEEKLY", lead: days(3)},
	{name: "repeating-lead-ready", due: days(9), rrule: "FREQ=MONTHLY", lead: days(10), section: "ready"},
	{name: "rolled", due: days(-3), rrule: "FREQ=DAILY", overdue: "bump_next"},
	{name: "deleted", due: days(0), thenDelete: true},
	{name: "in-deleted-project", due: days(0), inDoomed: true},
}

// seedHome makes, as user, through the operations, one task per row of
// homeSeeds, titled by the row's name, with dates from user's today and
// times from now's local time in zone, user's zone; then deletes
// "deleted", and the project "doomed" that holds "in-deleted-project". It
// returns the tasks' ids by name.
func (e *env) seedHome(user uuid.UUID, zone string, now time.Time) map[string]uuid.UUID {
	e.t.Helper()
	today := e.today(user)
	local := localIn(e.t, now, zone)
	doomed, err := e.ops.CreateProject(e.ctx, user, wire.ProjectCreate{Name: "doomed"})
	require.NoError(e.t, err)
	ids := map[string]uuid.UUID{}
	for _, s := range homeSeeds {
		in := wire.TaskCreate{Title: s.name}
		if s.due != nil {
			in.DueDate = datep(addDays(e.t, today, *s.due))
		}
		if s.hours != nil {
			at := local.Add(time.Duration(*s.hours) * time.Hour)
			require.Equal(e.t, local.Day(), at.Day(), "%s: the time is on another day", s.name)
			tod, err := wire.NewTimeOfDay(at.Hour(), at.Minute())
			require.NoError(e.t, err)
			in.DueTime = &tod
		}
		if s.readyIn != nil {
			in.ReadyDate = datep(addDays(e.t, today, *s.readyIn))
		}
		if s.rrule != "" {
			in.RRule, in.RepeatMode = strp(s.rrule), strp("schedule")
		}
		in.ReadyLeadDays = s.lead
		if s.overdue != "" {
			in.OverdueMode = strp(s.overdue)
		}
		if s.priority != 0 {
			in.Priority = intp(s.priority)
		}
		if s.completed {
			done := now.Add(-time.Minute).UTC()
			in.CompletedAt = &done
		}
		if s.inDoomed {
			in.ProjectID = &doomed.ID
		}
		ids[s.name] = e.mustCreate(user, in).ID
		if s.thenDelete {
			require.NoError(e.t, e.ops.DeleteTask(e.ctx, user, ids[s.name].String()))
		}
	}
	require.NoError(e.t, e.ops.DeleteProject(e.ctx, user, doomed.ID))
	return ids
}

// homeOrder is a section's order: shown due date, undated last; due time,
// untimed last; priority; creation; id, byte by byte, as Postgres compares
// a uuid. It is this test's own copy, changed on purpose when the order
// is: the tie-break before the id was the title, and is creation, as in a
// task list's default order, so that a task renamed keeps its place and
// tasks come in the order they were added, as gray ls lists them. A date
// "YYYY-MM-DD" and a time "HH:MM" sort as their text.
func homeOrder(a, b wire.Task) int {
	return cmp.Or(
		nullsLast(a.DisplayDueDate, b.DisplayDueDate),
		nullsLast(a.DueTime, b.DueTime),
		cmp.Compare(a.Priority, b.Priority),
		a.CreatedAt.Compare(b.CreatedAt),
		slices.Compare(a.ID[:], b.ID[:]),
	)
}

// nullsLast compares x and y by their text, nil after any value.
func nullsLast[T fmt.Stringer](x, y *T) int {
	switch {
	case x == nil && y == nil:
		return 0
	case x == nil:
		return 1
	case y == nil:
		return -1
	}
	return cmp.Compare((*x).String(), (*y).String())
}

// sectionKeys is store.HomeSections' keys, in order.
func sectionKeys() []string {
	var keys []string
	for _, s := range store.HomeSections {
		keys = append(keys, s.Key)
	}
	return keys
}

// checkHome reads user's home and runs each section's SQL, the text the
// screen shows and not a copy of it, as a task list's where through the
// real filter path (ListTasks: the filter's parser and allowlist, then the
// filter run as gray_filter over api.tasks, in the caller's zone), and
// holds the two to each other: each section holds exactly the tasks its SQL
// selects, counts them all, and lists the first Limit of them in its order,
// each task exactly as the list gives it, short id and labels included.
// No task is in two sections; every open task api.tasks shows that is due
// within seven days or is ready is in one, and no other; Coming up's days
// count its tasks by date; no task of others' is shown. If the user's date
// turned over during the check, it runs once more. It returns the home and
// each of the user's open tasks' section key, "" for none.
func (e *env) checkHome(user uuid.UUID, others []uuid.UUID) (webwire.Home, map[uuid.UUID]string) {
	t := e.t
	t.Helper()
	for attempt := 1; ; attempt++ {
		before := e.today(user)
		home, err := e.ops.Home(e.ctx, user)
		require.NoError(t, err)
		selected := make([][]wire.Task, len(home.Sections))
		for i, s := range home.Sections {
			where := s.SQL
			list, err := e.ops.ListTasks(e.ctx, user,
				wire.TaskListParams{Where: &where, ListParams: wire.ListParams{Limit: 1000}})
			require.NoError(t, err, "%s: %s", s.Key, s.SQL)
			selected[i] = list
		}
		open := e.list(user, wire.TaskListParams{Where: strp("completed_at IS NULL"), ListParams: wire.ListParams{Limit: 1000}})
		after := e.today(user)
		if (before != after || home.Today != before) && attempt == 1 {
			t.Logf("the user's date turned over during the check: once more")
			continue
		}
		require.Equal(t, before, home.Today, "Today is the user's date")
		require.Equal(t, before, after, "the user's date turned over twice")

		require.Equal(t, sectionKeys(), keysOf(home), "the sections, in order")
		listed := map[uuid.UUID]wire.Task{}
		for _, list := range append(slices.Clone(selected), open) {
			for _, task := range list {
				listed[task.ID] = task
			}
		}
		placed := map[uuid.UUID]string{}
		for i, s := range home.Sections {
			want := slices.SortedFunc(slices.Values(selected[i]), homeOrder)
			assert.Equal(t, len(want), s.Count, "%s: Count is not how many tasks %q selects", s.Key, s.SQL)
			assert.Equal(t, 50, s.Limit, s.Key)
			assert.Equal(t, taskIDs(want[:min(len(want), s.Limit)]), taskIDs(s.Tasks),
				"%s: Home's tasks are not the first %d, in order, of what %q selects", s.Key, s.Limit, s.SQL)
			for _, task := range s.Tasks {
				assert.Equal(t, listed[task.ID], task, "%s: %s is not as the list gives it", s.Key, task.Title)
			}
			for _, task := range selected[i] {
				require.NotContains(t, placed, task.ID, "%s is in both %s and %s", task.Title, placed[task.ID], s.Key)
				placed[task.ID] = s.Key
			}
			var days []webwire.HomeDay
			if s.GroupByDay {
				for _, task := range want {
					require.NotNil(t, task.DisplayDueDate, "%s: %s has no date", s.Key, task.Title)
					if n := len(days); n > 0 && days[n-1].Date == *task.DisplayDueDate {
						days[n-1].Count++
					} else {
						days = append(days, webwire.HomeDay{Date: *task.DisplayDueDate, Count: 1})
					}
				}
			}
			assert.Equal(t, append([]webwire.HomeDay{}, days...), s.Days, "%s: Days", s.Key)
		}
		week := addDays(t, home.Today, 7)
		sections := map[uuid.UUID]string{}
		for _, task := range open {
			due := task.DisplayDueDate
			shown := task.IsReady || (due != nil && !due.Time().After(week.Time()))
			_, in := placed[task.ID]
			assert.Equal(t, shown, in, "%s (ready %v, due %v): in a section is due within seven days or ready",
				task.Title, task.IsReady, due)
			sections[task.ID] = placed[task.ID]
		}
		for id, key := range placed {
			assert.Contains(t, sections, id, "%s holds a task that is not open", key)
		}
		for _, id := range others {
			assert.NotContains(t, placed, id, "another user's task is on this user's home")
		}
		return home, sections
	}
}

func keysOf(h webwire.Home) []string {
	var keys []string
	for _, s := range h.Sections {
		keys = append(keys, s.Key)
	}
	return keys
}

func values(m map[string]uuid.UUID) []uuid.UUID {
	var out []uuid.UUID
	for _, id := range m {
		out = append(out, id)
	}
	return out
}

func titles(list []wire.Task) []string {
	out := []string{}
	for _, task := range list {
		out = append(out, task.Title)
	}
	return out
}

// sectionOf is the key of the section that holds the task named name, ""
// for none.
func sectionOf(sections map[uuid.UUID]string, ids map[string]uuid.UUID, name string) string {
	return sections[ids[name]]
}

// Each section's SQL, run as a task list's where through the real filter
// path, selects exactly the tasks Home put in that section (the owner's
// decision, web design 15.1): for two users with the same kinds of task,
// before and after a change of time zone that moves one's date. checkHome
// holds each home to its SQL; this test seeds design 5's cases and checks
// where each one lands.
func TestHomeSectionsAreTheirSQL(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	now := time.Now()
	zone := zoneAwayFromMidnight(t, now)
	for _, u := range []uuid.UUID{e.a, e.b} {
		_, err := e.ops.UpdateMe(e.ctx, u, wire.UserPatch{Timezone: wire.Some(zone)})
		require.NoError(t, err)
	}
	a := e.seedHome(e.a, zone, now)
	b := e.seedHome(e.b, zone, now)

	homeA, inA := e.checkHome(e.a, values(b))
	homeB, inB := e.checkHome(e.b, values(a))
	for _, u := range []struct {
		name     string
		ids      map[string]uuid.UUID
		sections map[uuid.UUID]string
	}{{"A", a, inA}, {"B", b, inB}} {
		for _, s := range homeSeeds {
			got := sectionOf(u.sections, u.ids, s.name)
			if s.name == "rolled" {
				// Roll-forward moved it to its next date, today.
				assert.Contains(t, []string{"today", "coming_up"}, got, "%s: rolled", u.name)
				continue
			}
			assert.Equal(t, s.section, got, "%s: %s", u.name, s.name)
		}
	}
	// Time first, untimed after; then priority 1; then creation, each seed
	// made in its own request in homeSeeds' order: today, bumped and rolled,
	// all priority 4 and untimed, as they were made, not by title (bumped,
	// rolled, today).
	assert.Equal(t, []string{"today-timed-later", "repeating", "today", "bumped", "rolled"}, titles(homeA.Sections[1].Tasks))

	// A moves to a zone on another date.
	moved := zoneOnAnotherDate(t, time.Now(), zone)
	_, err := e.ops.UpdateMe(e.ctx, e.a, wire.UserPatch{Timezone: wire.Some(moved)})
	require.NoError(t, err)
	homeA2, inA2 := e.checkHome(e.a, values(b))
	t.Logf("A moved from %s, on %v, to %s, on %v", zone, homeA.Today, moved, homeA2.Today)
	require.NotEqual(t, homeA.Today, homeA2.Today, "the change of zone moved A's date")
	changed := 0
	for _, id := range a {
		if inA[id] != inA2[id] {
			changed++
		}
	}
	assert.Positive(t, changed, "no task changed section with the date")
	if homeA2.Today.Time().After(homeA.Today.Time()) {
		assert.Equal(t, "overdue", sectionOf(inA2, a, "today"), "a day later, what was due today is overdue")
		assert.Equal(t, "coming_up", sectionOf(inA2, a, "ready-week-plus"), "a day later, eight days off is seven")
	} else {
		assert.Equal(t, "coming_up", sectionOf(inA2, a, "today"), "a day earlier, what was due today is tomorrow")
		assert.Equal(t, "today", sectionOf(inA2, a, "expired"), "a day earlier, what expired yesterday is due today")
	}

	// B's home is as it was.
	homeB2, inB2 := e.checkHome(e.b, values(a))
	assert.Equal(t, homeB.Today, homeB2.Today)
	assert.Equal(t, inB, inB2, "A's change of zone moved B's tasks")

	// A moves back, across the same day boundary the other way: every task
	// is where it was but rolled, which a later date may have rolled on.
	_, err = e.ops.UpdateMe(e.ctx, e.a, wire.UserPatch{Timezone: wire.Some(zone)})
	require.NoError(t, err)
	homeA3, inA3 := e.checkHome(e.a, values(b))
	assert.Equal(t, homeA.Today, homeA3.Today)
	for name, id := range a {
		if name != "rolled" {
			assert.Equal(t, inA[id], inA3[id], "back in %s: %s", zone, name)
		}
	}
}

// A section counts all its tasks and lists the first 50, in its order; Coming
// up's days count every one of its tasks, not only the 50 it lists. Tasks
// alike but for when they were made come in the order they were made, and
// a task renamed keeps its place; tasks made at the same instant, in one
// statement, come by id (checkHome holds every section to homeOrder).
func TestHomeSectionsHoldFiftyAndCountAll(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	zone := zoneAwayFromMidnight(t, time.Now())
	_, err := e.ops.UpdateMe(e.ctx, e.a, wire.UserPatch{Timezone: wire.Some(zone)})
	require.NoError(t, err)
	today := e.today(e.a)
	project := e.personal(e.a)
	// One transaction a task, so that each has a creation time of its own
	// (created_at is the transaction's now()), made from t54 down to t00:
	// Ready lists the 50 made first, t54 to t05, where by title it would
	// list t00 to t49.
	for g := 54; g >= 0; g-- {
		e.asUser(e.a, func(tx pgx.Tx) error {
			_, err := tx.Exec(e.ctx, `INSERT INTO gray.tasks (project_id, title, overdue_mode, created_by)
				VALUES ($1, $2, 'stay', gray.current_user_id())`, project, fmt.Sprintf("t%02d", g))
			return err
		})
	}
	home, _ := e.checkHome(e.a, nil)
	ready := home.Sections[2]
	require.Equal(t, "ready", ready.Key)
	assert.Equal(t, 55, ready.Count)
	assert.Equal(t, 50, ready.Limit)
	var want []string
	for i := 54; i > 4; i-- {
		want = append(want, fmt.Sprintf("t%02d", i))
	}
	assert.Equal(t, want, titles(ready.Tasks))

	// Renamed, the first made stays first, and the last made shown stays
	// last.
	first, last := ready.Tasks[0], ready.Tasks[len(ready.Tasks)-1]
	_, err = e.ops.UpdateTask(e.ctx, e.a, first.ID.String(), wire.TaskPatch{Title: wire.Some("zz renamed")})
	require.NoError(t, err)
	_, err = e.ops.UpdateTask(e.ctx, e.a, last.ID.String(), wire.TaskPatch{Title: wire.Some("a renamed")})
	require.NoError(t, err)
	home, _ = e.checkHome(e.a, nil)
	ready = home.Sections[2]
	require.Len(t, ready.Tasks, 50)
	assert.Equal(t, first.ID, ready.Tasks[0].ID, "the first made, renamed, is still first")
	assert.Equal(t, last.ID, ready.Tasks[49].ID, "the 50th made, renamed, is still 50th")

	e.asUser(e.a, func(tx pgx.Tx) error {
		_, err := tx.Exec(e.ctx, `INSERT INTO gray.tasks (project_id, title, due_date, overdue_mode, created_by)
			SELECT $1, 'd' || lpad(g::text, 2, '0'), $2::date + CASE WHEN g < 60 THEN 2 ELSE 5 END,
			       'stay', gray.current_user_id()
			FROM generate_series(0, 62) g`, project, today.String())
		return err
	})
	home, _ = e.checkHome(e.a, nil)
	comingUp := home.Sections[3]
	require.Equal(t, "coming_up", comingUp.Key)
	assert.Equal(t, 63, comingUp.Count)
	require.Len(t, comingUp.Tasks, 50)
	for _, task := range comingUp.Tasks {
		assert.Equal(t, addDays(t, today, 2), *task.DisplayDueDate, task.Title)
	}
	assert.Equal(t, []webwire.HomeDay{{Date: addDays(t, today, 2), Count: 60}, {Date: addDays(t, today, 5), Count: 3}},
		comingUp.Days)
	for _, s := range home.Sections {
		if s.Key != "coming_up" {
			assert.Equal(t, []webwire.HomeDay{}, s.Days, s.Key)
		}
	}
}

// A new user's home: the four sections, in order, as store.HomeSections
// gives them, each empty, with no null array.
func TestHomeShape(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	home, err := e.ops.Home(e.ctx, e.a)
	require.NoError(t, err)
	me, err := e.ops.Me(e.ctx, e.a)
	require.NoError(t, err)
	assert.Equal(t, me.Today, home.Today)
	require.Len(t, home.Sections, 4)
	assert.Equal(t, []string{"overdue", "today", "ready", "coming_up"}, keysOf(home))
	for i, s := range home.Sections {
		def := store.HomeSections[i]
		assert.Equal(t, def.Name, s.Name)
		assert.Equal(t, def.SQL, s.SQL)
		assert.Equal(t, s.Key == "overdue", s.HideWhenEmpty, s.Key)
		assert.Equal(t, s.Key == "coming_up", s.GroupByDay, s.Key)
		assert.Zero(t, s.Count, s.Key)
		assert.Equal(t, 50, s.Limit, s.Key)
		assert.Equal(t, []wire.Task{}, s.Tasks, s.Key)
		assert.Equal(t, []webwire.HomeDay{}, s.Days, s.Key)
	}
	assert.Equal(t, []string{"Overdue", "Today", "Ready", "Coming up"},
		[]string{home.Sections[0].Name, home.Sections[1].Name, home.Sections[2].Name, home.Sections[3].Name})
	// The SQL is shown as it is: one line, no SQL comment, nothing a filter
	// would refuse (checkHome runs it).
	for _, s := range home.Sections {
		assert.NotContains(t, s.SQL, "\n", s.Key)
		assert.NotContains(t, s.SQL, "--", s.Key)
		assert.Equal(t, strings.TrimSpace(s.SQL), s.SQL, s.Key)
	}
}

// Home rolls the caller's overdue bump_next tasks forward first, as a list
// does, so that a task overdue since three days ago shows on its next date,
// in the section that date gives.
func TestHomeRollsForwardFirst(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	today := e.today(e.a)
	task := e.seedBumpNext(e.a, "daily", addDays(t, today, -3), "FREQ=DAILY")
	home, err := e.ops.Home(e.ctx, e.a)
	require.NoError(t, err)
	assert.Equal(t, today.String(), e.dueDate(task.ID), "rolled to today")
	require.Len(t, home.Sections[1].Tasks, 1)
	assert.Equal(t, task.ID, home.Sections[1].Tasks[0].ID, "in Today")
	assert.Zero(t, home.Sections[0].Count, "nothing is overdue")
}
