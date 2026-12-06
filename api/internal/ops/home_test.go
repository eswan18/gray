package ops_test

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/ops"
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
	name      string
	due       *int
	hours     *int // the due time, L plus hours
	readyIn   *int // a one-off's ready date
	rrule     string
	lead      *int
	overdue   string
	priority  int
	completed bool
	section   string // the section's key on the Overview, "" for none; rolled is checked apart
	// later: on its project's home, where the Overview has no section for
	// it, it is in Later.
	later bool
	// project is the project it is in: "" the personal one, else the name of
	// one seedHome makes. seedHome deletes "doomed"; "side" holds tasks of
	// each section, and "quiet" only tasks that are not open.
	project    string
	thenDelete bool
}

// seededProjects are the projects seedHome makes, besides the personal one.
var seededProjects = []string{"side", "quiet", "doomed"}

func days(n int) *int { return &n }

// homeSeeds are design 5's cases: a task in each section, and beside each
// rule the tasks it must leave out. A task not ready with no due date or one
// more than seven days away is in no section of the Overview, by the rules'
// design, and in Later on its project's home (web phase 2 design 10.3). A
// task due today is in Today whether or not its time has passed, and Overdue
// holds only tasks shown on an earlier day, timed or not, whatever their
// time of day (the owner's decision, web design 5); a bump_today task is
// shown on today until it is done, so it is in Today, late or not. A second
// project, side, holds a task of each section, and a third, quiet, only a
// completed and an expired task, so that it has no open count.
var homeSeeds = []homeSeed{
	{name: "overdue", due: days(-2), section: "overdue"},
	{name: "yesterday", due: days(-1), section: "overdue"},
	{name: "yesterday-timed-earlier", due: days(-1), hours: days(-2), section: "overdue"},
	{name: "yesterday-timed-later", due: days(-1), hours: days(2), section: "overdue"},
	{name: "today", due: days(0), section: "today"},
	{name: "today-timed-past", due: days(0), hours: days(-2), section: "today"},
	{name: "today-timed-later", due: days(0), hours: days(2), section: "today"},
	{name: "bumped", due: days(-3), overdue: "bump_today", section: "today"},
	{name: "bumped-timed-past", due: days(-3), hours: days(-2), overdue: "bump_today", section: "today"},
	{name: "bumped-timed-later", due: days(-3), hours: days(2), overdue: "bump_today", section: "today"},
	{name: "expired", due: days(-1), overdue: "expire"},
	{name: "expiring-later", due: days(1), overdue: "expire", section: "coming_up"},
	{name: "tomorrow", due: days(1), section: "coming_up"},
	{name: "week", due: days(7), section: "coming_up"},
	{name: "ready-week-plus", due: days(8), section: "ready"},
	{name: "not-ready-week-plus", due: days(8), readyIn: days(5), later: true},
	{name: "ready-undated", section: "ready"},
	{name: "not-ready-undated", readyIn: days(1), later: true},
	{name: "ready-soon", due: days(3), section: "coming_up"},
	{name: "not-ready-soon", due: days(3), readyIn: days(2), section: "coming_up"},
	{name: "completed", due: days(0), completed: true},
	{name: "repeating", due: days(0), rrule: "FREQ=DAILY", priority: 1, section: "today"},
	{name: "repeating-lead", due: days(10), rrule: "FREQ=WEEKLY", lead: days(3), later: true},
	{name: "repeating-lead-ready", due: days(9), rrule: "FREQ=MONTHLY", lead: days(10), section: "ready"},
	{name: "rolled", due: days(-3), rrule: "FREQ=DAILY", overdue: "bump_next"},
	{name: "deleted", due: days(0), thenDelete: true},
	{name: "in-deleted-project", due: days(0), project: "doomed"},
	{name: "side-overdue", due: days(-2), section: "overdue", project: "side"},
	{name: "side-today", due: days(0), section: "today", project: "side"},
	{name: "side-ready", section: "ready", project: "side"},
	{name: "side-coming-up", due: days(4), section: "coming_up", project: "side"},
	{name: "side-later", due: days(9), readyIn: days(3), later: true, project: "side"},
	{name: "side-completed", due: days(0), completed: true, project: "side"},
	{name: "side-expired", due: days(-1), overdue: "expire", project: "side"},
	{name: "side-deleted", readyIn: days(1), thenDelete: true, project: "side"},
	{name: "quiet-completed", completed: true, project: "quiet"},
	{name: "quiet-expired", due: days(-2), overdue: "expire", project: "quiet"},
}

// seedHome makes, as user, through the operations, the projects of
// seededProjects and one task per row of homeSeeds, titled by the row's
// name, with dates from user's today and times from now's local time in
// zone, user's zone; then deletes the rows marked thenDelete, and the
// project "doomed" that holds "in-deleted-project". It returns the tasks'
// ids by name, and the projects' by name, the personal one's under "".
func (e *env) seedHome(user uuid.UUID, zone string, now time.Time) (map[string]uuid.UUID, map[string]uuid.UUID) {
	e.t.Helper()
	today := e.today(user)
	local := localIn(e.t, now, zone)
	projects := map[string]uuid.UUID{"": e.personal(user)}
	for _, name := range seededProjects {
		p, err := e.ops.CreateProject(e.ctx, user, wire.ProjectCreate{Name: name})
		require.NoError(e.t, err)
		projects[name] = p.ID
	}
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
		project := projects[s.project]
		in.ProjectID = &project
		ids[s.name] = e.mustCreate(user, in).ID
		if s.thenDelete {
			require.NoError(e.t, errOf(e.ops.DeleteTask(e.ctx, user, ids[s.name].String())))
		}
	}
	require.NoError(e.t, errOf(e.ops.DeleteProject(e.ctx, user, projects["doomed"])))
	return ids, projects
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

// sectionKeys is store.HomeSections' keys, in order: a project's home's
// when project, the Overview's, without the ProjectOnly ones, else.
func sectionKeys(project bool) []string {
	var keys []string
	for _, s := range store.HomeSections {
		if project || !s.ProjectOnly {
			keys = append(keys, s.Key)
		}
	}
	return keys
}

// checkHome reads user's home and runs each section's SQL, the text the
// screen shows and not a copy of it, as a task list's where through the
// real filter path (ListTasks: the filter's parser and allowlist, then the
// filter run as gray_filter over api.tasks, in the caller's zone), and
// holds the two to each other (holdSections). Every open task api.tasks
// shows that is due within seven days or is ready is in a section, and no
// other; and the open counts are, for each project with an open task and
// no other, how many open tasks the list shows of it. If the user's date
// turned over during the check, it runs once more. It returns the home and
// each of the user's open tasks' section key, "" for none.
func (e *env) checkHome(user uuid.UUID, others []uuid.UUID) (webwire.Home, map[uuid.UUID]string) {
	t := e.t
	t.Helper()
	for attempt := 1; ; attempt++ {
		before := e.today(user)
		home, err := e.ops.Home(e.ctx, user)
		require.NoError(t, err)
		selected := e.selectSections(user, home.Sections, nil)
		open := e.list(user, wire.TaskListParams{Where: strp("completed_at IS NULL"), ListParams: wire.ListParams{Limit: 1000}})
		after := e.today(user)
		if (before != after || home.Today != before) && attempt == 1 {
			t.Logf("the user's date turned over during the check: once more")
			continue
		}
		require.Equal(t, before, home.Today, "Today is the user's date")
		require.Equal(t, before, after, "the user's date turned over twice")

		require.Equal(t, sectionKeys(false), keysOf(home.Sections), "the sections, in order")
		placed := e.holdSections(home.Sections, selected, open, others)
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
		assert.Equal(t, openCountsOf(open), home.OpenCounts,
			"the open counts are not each project's open tasks, in order of project id")
		return home, sections
	}
}

// openCountsOf is what the open counts must be when open is every open
// task: each project that has one, with how many, in order of project id,
// byte by byte, as Postgres compares a uuid.
func openCountsOf(open []wire.Task) []webwire.OpenCount {
	counts := map[uuid.UUID]int{}
	for _, task := range open {
		counts[task.ProjectID]++
	}
	out := []webwire.OpenCount{}
	for id, n := range counts {
		out = append(out, webwire.OpenCount{ProjectID: id, Count: n})
	}
	slices.SortFunc(out, func(a, b webwire.OpenCount) int { return slices.Compare(a.ProjectID[:], b.ProjectID[:]) })
	return out
}

// checkProjectHome reads user's home of project and holds each section to
// its SQL as checkHome does, each run as a task list's where with the
// project's project_id: what "Show all" asks for there. The five sections
// hold every open task of the project, each once, and their counts sum to
// how many there are. If the user's date turned over during the check, it
// runs once more. It returns the project's home and each of its open
// tasks' section key.
func (e *env) checkProjectHome(user, project uuid.UUID, others []uuid.UUID) (webwire.ProjectHome, map[uuid.UUID]string) {
	t := e.t
	t.Helper()
	for attempt := 1; ; attempt++ {
		before := e.today(user)
		home, err := e.ops.ProjectHome(e.ctx, user, project)
		require.NoError(t, err)
		selected := e.selectSections(user, home.Sections, &project)
		open := e.list(user, wire.TaskListParams{Where: strp("completed_at IS NULL"), ProjectID: &project,
			ListParams: wire.ListParams{Limit: 1000}})
		after := e.today(user)
		if (before != after || home.Today != before) && attempt == 1 {
			t.Logf("the user's date turned over during the check: once more")
			continue
		}
		require.Equal(t, before, home.Today, "Today is the user's date")
		require.Equal(t, before, after, "the user's date turned over twice")

		got, err := e.ops.GetProject(e.ctx, user, project)
		require.NoError(t, err)
		assert.Equal(t, got, home.Project, "the project is as GET /projects/{id} gives it")
		require.Equal(t, sectionKeys(true), keysOf(home.Sections), "the sections, in order")
		placed := e.holdSections(home.Sections, selected, open, others)
		sum := 0
		for _, s := range home.Sections {
			sum += s.Count
		}
		assert.Equal(t, len(open), sum, "the sections' counts are not the project's open tasks")
		assert.ElementsMatch(t, taskIDs(open), slices.Collect(maps.Keys(placed)), "the sections do not hold every open task")
		sections := map[uuid.UUID]string{}
		for _, task := range open {
			assert.Equal(t, project, task.ProjectID)
			sections[task.ID] = placed[task.ID]
		}
		return home, sections
	}
}

// selectSections runs each of sections' SQL as user's task list's where,
// within project when it is given.
func (e *env) selectSections(user uuid.UUID, sections []webwire.HomeSection, project *uuid.UUID) [][]wire.Task {
	e.t.Helper()
	selected := make([][]wire.Task, len(sections))
	for i, s := range sections {
		where := s.SQL
		list, err := e.ops.ListTasks(e.ctx, user,
			wire.TaskListParams{Where: &where, ProjectID: project, ListParams: wire.ListParams{Limit: 1000}})
		require.NoError(e.t, err, "%s: %s", s.Key, s.SQL)
		selected[i] = list
	}
	return selected
}

// holdSections holds each section to what its SQL selected: it holds
// exactly those tasks, counts them all, and lists the first Limit of them
// in its order, each task exactly as the list gives it, short id and labels
// included; Coming up's days count its tasks by date, and no other section
// has days. No task is in two sections, and no task of others' in any. It
// returns each placed task's section key.
func (e *env) holdSections(sections []webwire.HomeSection, selected [][]wire.Task, open []wire.Task,
	others []uuid.UUID) map[uuid.UUID]string {
	t := e.t
	t.Helper()
	listed := map[uuid.UUID]wire.Task{}
	for _, list := range append(slices.Clone(selected), open) {
		for _, task := range list {
			listed[task.ID] = task
		}
	}
	placed := map[uuid.UUID]string{}
	for i, s := range sections {
		want := slices.SortedFunc(slices.Values(selected[i]), homeOrder)
		assert.Equal(t, len(want), s.Count, "%s: Count is not how many tasks %q selects", s.Key, s.SQL)
		assert.Equal(t, 50, s.Limit, s.Key)
		assert.Equal(t, taskIDs(want[:min(len(want), s.Limit)]), taskIDs(s.Tasks),
			"%s: the tasks are not the first %d, in order, of what %q selects", s.Key, s.Limit, s.SQL)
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
	for _, id := range others {
		assert.NotContains(t, placed, id, "another user's task is in a section of this user's")
	}
	return placed
}

func keysOf(sections []webwire.HomeSection) []string {
	var keys []string
	for _, s := range sections {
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
// decision, web design 5), and, run with a project's project_id, exactly
// the tasks that project's home put there (web phase 2 design 10.3): for
// two users with the same kinds of task, before and after a change of time
// zone that moves one's date. checkHome and checkProjectHome hold each home
// to its SQL; this test seeds design 5's cases and checks where each one
// lands, on the Overview and on its project's home, and that each project's
// sections count what the Overview's open counts give it.
func TestHomeSectionsAreTheirSQL(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	now := time.Now()
	zone := zoneAwayFromMidnight(t, now)
	for _, u := range []uuid.UUID{e.a, e.b} {
		_, err := e.ops.UpdateMe(e.ctx, u, wire.UserPatch{Timezone: wire.Some(zone)})
		require.NoError(t, err)
	}
	a, aProjects := e.seedHome(e.a, zone, now)
	b, bProjects := e.seedHome(e.b, zone, now)

	homeA, inA := e.checkHome(e.a, values(b))
	homeB, inB := e.checkHome(e.b, values(a))
	projectsA := e.checkProjectHomes(e.a, aProjects, homeA, values(b))
	e.checkProjectHomes(e.b, bProjects, homeB, values(a))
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
	// On its project's home, each seed is where the Overview put it, or in
	// Later; a task that is not open, or is in a deleted project, nowhere.
	for _, s := range homeSeeds {
		got := sectionOf(projectsA, a, s.name)
		want := s.section
		if s.later {
			want = "later"
		}
		if s.name == "rolled" {
			assert.Contains(t, []string{"today", "coming_up"}, got, "A's project home: rolled")
			continue
		}
		assert.Equal(t, want, got, "A's project home: %s", s.name)
	}
	assert.NotContains(t, countedProjects(homeA), aProjects["quiet"], "a project with no open task has no open count")
	assert.NotContains(t, countedProjects(homeA), aProjects["doomed"], "a deleted project has no open count")
	assert.Contains(t, countedProjects(homeA), aProjects["side"])
	for _, id := range bProjects {
		assert.NotContains(t, countedProjects(homeA), id, "another user's project has an open count")
	}

	// Time first, untimed after, so that what is late today comes first;
	// then priority 1; then creation, each seed made in its own request in
	// homeSeeds' order: today-timed-past before bumped-timed-past, at the
	// same time, and today, bumped, rolled and side-today, all priority 4
	// and untimed, as they were made, not by title (bumped, rolled,
	// side-today, today).
	assert.Equal(t, []string{"today-timed-past", "bumped-timed-past", "today-timed-later", "bumped-timed-later",
		"repeating", "today", "bumped", "rolled", "side-today"}, titles(homeA.Sections[1].Tasks))
	// is_overdue keeps its meaning: what is late today is overdue, and
	// shown so, though it is in Today; what is due later today is not.
	overdue := map[string]bool{}
	for _, task := range homeA.Sections[1].Tasks {
		overdue[task.Title] = task.IsOverdue
	}
	assert.True(t, overdue["today-timed-past"], "a task due today at a time passed is overdue")
	assert.True(t, overdue["bumped-timed-past"], "a bumped task due today at a time passed is overdue")
	assert.False(t, overdue["today-timed-later"], "a task due later today is not overdue")
	assert.False(t, overdue["bumped-timed-later"], "a bumped task due later today is not overdue")
	for _, task := range homeA.Sections[0].Tasks {
		assert.True(t, task.IsOverdue, "%s: in Overdue, and overdue", task.Title)
		assert.Less(t, task.DisplayDueDate.String(), homeA.Today.String(), "%s: in Overdue, shown on an earlier day", task.Title)
	}

	// A moves to a zone on another date.
	moved := zoneOnAnotherDate(t, time.Now(), zone)
	_, err := e.ops.UpdateMe(e.ctx, e.a, wire.UserPatch{Timezone: wire.Some(moved)})
	require.NoError(t, err)
	homeA2, inA2 := e.checkHome(e.a, values(b))
	projectsA2 := e.checkProjectHomes(e.a, aProjects, homeA2, values(b))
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
		assert.Equal(t, "coming_up", sectionOf(projectsA2, a, "not-ready-week-plus"),
			"a day later, a task not ready and eight days off is seven days off: out of Later, in Coming up")
	} else {
		assert.Equal(t, "coming_up", sectionOf(inA2, a, "today"), "a day earlier, what was due today is tomorrow")
		assert.Equal(t, "today", sectionOf(inA2, a, "expired"), "a day earlier, what expired yesterday is due today")
		assert.Equal(t, "today", sectionOf(projectsA2, a, "side-expired"),
			"a day earlier, what expired yesterday is due today, on its project's home too")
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
	projectsA3 := e.checkProjectHomes(e.a, aProjects, homeA3, values(b))
	assert.Equal(t, homeA.Today, homeA3.Today)
	for name, id := range a {
		if name != "rolled" {
			assert.Equal(t, inA[id], inA3[id], "back in %s: %s", zone, name)
			assert.Equal(t, projectsA[id], projectsA3[id], "back in %s, on its project's home: %s", zone, name)
		}
	}
}

// checkProjectHomes holds the home of each live project of projects, user's,
// to its SQL (checkProjectHome), and its sections' counts to home's open
// count of it, 0 when home has none. It returns each open task's section
// key on its project's home.
func (e *env) checkProjectHomes(user uuid.UUID, projects map[string]uuid.UUID, home webwire.Home,
	others []uuid.UUID) map[uuid.UUID]string {
	e.t.Helper()
	counts := map[uuid.UUID]int{}
	for _, c := range home.OpenCounts {
		counts[c.ProjectID] = c.Count
	}
	out := map[uuid.UUID]string{}
	for name, project := range projects {
		if name == "doomed" {
			continue
		}
		ph, sections := e.checkProjectHome(user, project, others)
		sum := 0
		for _, s := range ph.Sections {
			sum += s.Count
		}
		assert.Equal(e.t, counts[project], sum, "project %q: its sections do not count its open count", name)
		maps.Copy(out, sections)
	}
	return out
}

// countedProjects are the projects home's open counts name.
func countedProjects(home webwire.Home) []uuid.UUID {
	var out []uuid.UUID
	for _, c := range home.OpenCounts {
		out = append(out, c.ProjectID)
	}
	return out
}

// Every kind of task the rules tell apart, generated: due eight, seven or
// one day ago, today, in one, seven or eight days, or never; untimed, or
// two hours before or after now; in each overdue mode but bump_next, which
// roll-forward moves (TestHomeRollsForwardFirst); a one-off ready, a
// one-off not ready yet, a weekly task ready two days before it is due, and
// a one-off completed. checkHome and checkProjectHome hold each section to
// its shown SQL, run through the real filter path, and no task to two
// sections; and each open task is in the section its shown due date gives,
// worked out here apart from the store's rules: an earlier day Overdue,
// today Today, whatever the time, the next seven days Coming up, and later
// or never Ready when it is ready, else none on the Overview and Later on
// its project's home. is_overdue keeps its meaning: in Today, a task is
// overdue exactly when it has a time and that time has passed.
func TestHomeSectionsOverEveryKindOfTask(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	now := time.Now()
	zone := zoneAwayFromMidnight(t, now)
	_, err := e.ops.UpdateMe(e.ctx, e.a, wire.UserPatch{Timezone: wire.Some(zone)})
	require.NoError(t, err)
	today := e.today(e.a)
	local := localIn(t, now, zone)
	timeAt := func(hours int) *wire.TimeOfDay {
		at := local.Add(time.Duration(hours) * time.Hour)
		require.Equal(t, local.Day(), at.Day(), "the time is on another day")
		tod, err := wire.NewTimeOfDay(at.Hour(), at.Minute())
		require.NoError(t, err)
		return &tod
	}

	type kind struct {
		name string
		set  func(*wire.TaskCreate)
	}
	kinds := []kind{
		{"ready", func(*wire.TaskCreate) {}},
		{"not-ready", func(in *wire.TaskCreate) { in.ReadyDate = datep(addDays(t, today, 3)) }},
		{"weekly-lead-2", func(in *wire.TaskCreate) {
			in.RRule, in.RepeatMode, in.ReadyLeadDays = strp("FREQ=WEEKLY"), strp("schedule"), intp(2)
		}},
		{"completed", func(in *wire.TaskCreate) {
			done := now.Add(-time.Minute).UTC()
			in.CompletedAt = &done
		}},
	}
	// The weekly kind needs a due date; it is left out of the undated.
	type when struct {
		name  string
		due   *int
		hours *int
	}
	var whens []when
	for _, d := range []*int{nil, days(-8), days(-7), days(-1), days(0), days(1), days(7), days(8)} {
		for _, h := range []*int{nil, days(-2), days(2)} {
			if d == nil && h != nil {
				continue
			}
			name := "undated"
			if d != nil {
				name = fmt.Sprintf("D%+d", *d)
			}
			if h != nil {
				name += fmt.Sprintf("-L%+dh", *h)
			}
			whens = append(whens, when{name, d, h})
		}
	}
	made := 0
	for _, w := range whens {
		for _, mode := range []string{"stay", "bump_today", "expire"} {
			for _, k := range kinds {
				if w.due == nil && k.name == "weekly-lead-2" {
					continue
				}
				in := wire.TaskCreate{Title: w.name + " " + mode + " " + k.name, OverdueMode: strp(mode)}
				if w.due != nil {
					in.DueDate = datep(addDays(t, today, *w.due))
				}
				if w.hours != nil {
					in.DueTime = timeAt(*w.hours)
				}
				k.set(&in)
				e.mustCreate(e.a, in)
				made++
			}
		}
	}

	home, sections := e.checkHome(e.a, nil)
	require.Equal(t, today, home.Today, "the date turned over: the test's dates are a day off")
	projectHome, inProject := e.checkProjectHome(e.a, e.personal(e.a), nil)
	require.Equal(t, today, projectHome.Today, "the date turned over: the test's dates are a day off")
	open := e.list(e.a, wire.TaskListParams{Where: strp("completed_at IS NULL"), ListParams: wire.ListParams{Limit: 1000}})
	require.NotEmpty(t, open)
	require.Less(t, len(open), made, "the completed, and what expired, are not open")
	week := addDays(t, today, 7).String()
	in := map[string]int{}
	for _, task := range open {
		want := ""
		switch d := task.DisplayDueDate; {
		case d != nil && d.String() < today.String():
			want = "overdue"
		case d != nil && *d == today:
			want = "today"
		case d != nil && d.String() <= week:
			want = "coming_up"
		case task.IsReady:
			want = "ready"
		}
		assert.Equal(t, want, sections[task.ID], "%s (shown %v, ready %v)", task.Title, task.DisplayDueDate, task.IsReady)
		if want == "" {
			want = "later"
		}
		assert.Equal(t, want, inProject[task.ID], "on its project's home: %s (shown %v, ready %v)",
			task.Title, task.DisplayDueDate, task.IsReady)
		in[inProject[task.ID]]++
		if sections[task.ID] == "today" {
			late := task.DueTime != nil && *task.DueTime == *timeAt(-2)
			assert.Equal(t, late, task.IsOverdue, "%s: in Today, overdue exactly when its time has passed", task.Title)
		}
		if task.OverdueMode == "bump_today" && task.DueDate != nil && task.DueDate.String() < today.String() {
			assert.Equal(t, "today", sections[task.ID], "%s: bumped, it is shown on today and is in Today", task.Title)
		}
	}
	for _, key := range sectionKeys(true) {
		assert.Positive(t, in[key], "no task of the grid is in %s", key)
	}
	assert.Zero(t, in[""], "an open task of the grid is in no section of its project's home")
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
// gives them, each empty, with no null array and no open count; and the
// personal project's home: the five, Later last, hidden when empty and not
// grouped by day, with the project as GET /projects/{id} gives it.
func TestHomeShape(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	home, err := e.ops.Home(e.ctx, e.a)
	require.NoError(t, err)
	me, err := e.ops.Me(e.ctx, e.a)
	require.NoError(t, err)
	assert.Equal(t, me.Today, home.Today)
	assert.Equal(t, []webwire.OpenCount{}, home.OpenCounts)
	assert.False(t, home.EverHadTask, "a new account has never had a task")
	require.Len(t, home.Sections, 4)
	assert.Equal(t, []string{"overdue", "today", "ready", "coming_up"}, keysOf(home.Sections))
	assert.Equal(t, []string{"Overdue", "Today", "Ready", "Coming up"}, namesOf(home.Sections))

	projectHome, err := e.ops.ProjectHome(e.ctx, e.a, me.PersonalProjectID)
	require.NoError(t, err)
	assert.Equal(t, me.Today, projectHome.Today)
	personal, err := e.ops.GetProject(e.ctx, e.a, me.PersonalProjectID)
	require.NoError(t, err)
	assert.Equal(t, personal, projectHome.Project)
	require.Len(t, projectHome.Sections, 5)
	assert.Equal(t, []string{"overdue", "today", "ready", "coming_up", "later"}, keysOf(projectHome.Sections))
	assert.Equal(t, []string{"Overdue", "Today", "Ready", "Coming up", "Later"}, namesOf(projectHome.Sections))
	assert.Equal(t, "NOT is_ready AND completed_at IS NULL AND (due_date IS NULL OR due_date > CURRENT_DATE + 7)",
		projectHome.Sections[4].SQL)

	for _, sections := range [][]webwire.HomeSection{home.Sections, projectHome.Sections} {
		for i, s := range sections {
			def := store.HomeSections[i]
			assert.Equal(t, def.Name, s.Name)
			assert.Equal(t, def.SQL, s.SQL)
			assert.Equal(t, s.Key == "overdue" || s.Key == "later", s.HideWhenEmpty, s.Key)
			assert.Equal(t, s.Key == "coming_up", s.GroupByDay, s.Key)
			assert.Zero(t, s.Count, s.Key)
			assert.Equal(t, 50, s.Limit, s.Key)
			assert.Equal(t, []wire.Task{}, s.Tasks, s.Key)
			assert.Equal(t, []webwire.HomeDay{}, s.Days, s.Key)
			// The SQL is shown as it is: one line, no SQL comment, nothing a
			// filter would refuse (checkHome and checkProjectHome run it).
			assert.NotContains(t, s.SQL, "\n", s.Key)
			assert.NotContains(t, s.SQL, "--", s.Key)
			assert.Equal(t, strings.TrimSpace(s.SQL), s.SQL, s.Key)
		}
	}
	// The Overview's sections are a project's but Later, in the same order.
	assert.Equal(t, projectHome.Sections[:4], home.Sections)
}

// The home says whether the account has ever had a task (ever_had_task),
// which the web app reads to welcome a new account (web design 5, "A first
// visit"). A brand-new account has its personal project and nothing else:
// no task, label or saved filter, and so has not. A task of any kind in any
// project the account is a member of says it has: open, completed, expired
// or deleted, in a live project or a deleted one, its own or one shared
// with it; another user's tasks never do. The open counts prove it when a
// project holds an open task; the store's check answers when none does,
// so both ways are here.
func TestHomeSaysWhetherTheAccountEverHadATask(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	today := e.today(e.a)
	ever := func(user uuid.UUID) bool {
		t.Helper()
		home, err := e.ops.Home(e.ctx, user)
		require.NoError(t, err)
		return home.EverHadTask
	}
	// B, another user, has a task of every kind, in a project shared with
	// nobody but the case that says so.
	b := e.personal(e.b)
	e.mustCreate(e.b, wire.TaskCreate{Title: "B's open"})
	done := e.mustCreate(e.b, wire.TaskCreate{Title: "B's done"})
	_, err := e.ops.CompleteTask(e.ctx, e.b, done.ID.String(), wire.CompleteRequest{})
	require.NoError(t, err)
	gone := e.mustCreate(e.b, wire.TaskCreate{Title: "B's deleted"})
	require.NoError(t, errOf(e.ops.DeleteTask(e.ctx, e.b, gone.ID.String())))
	require.True(t, ever(e.b))

	// A brand-new account: its personal project, and nothing more.
	fresh := e.tdb.NewUser(t, "UTC")
	projects, err := e.ops.ListProjects(e.ctx, fresh, ops.ListParams{})
	require.NoError(t, err)
	require.Len(t, projects, 1)
	assert.Equal(t, e.personal(fresh), projects[0].ID)
	labels, err := e.ops.ListLabels(e.ctx, fresh, projects[0].ID, ops.ListParams{})
	require.NoError(t, err)
	assert.Empty(t, labels)
	filters, err := e.ops.ListFilters(e.ctx, fresh, ops.ListParams{})
	require.NoError(t, err)
	assert.Empty(t, filters)
	assert.False(t, ever(fresh), "a brand-new account, beside B's tasks")

	for _, c := range []struct {
		name string
		make func(user uuid.UUID)
		want bool
	}{
		{"nothing", func(uuid.UUID) {}, false},
		{"an open task", func(u uuid.UUID) { e.mustCreate(u, wire.TaskCreate{Title: "open"}) }, true},
		{"only a completed task", func(u uuid.UUID) {
			task := e.mustCreate(u, wire.TaskCreate{Title: "done"})
			_, err := e.ops.CompleteTask(e.ctx, u, task.ID.String(), wire.CompleteRequest{})
			require.NoError(t, err)
		}, true},
		{"only a deleted task", func(u uuid.UUID) {
			task := e.mustCreate(u, wire.TaskCreate{Title: "deleted"})
			require.NoError(t, errOf(e.ops.DeleteTask(e.ctx, u, task.ID.String())))
		}, true},
		{"only an expired task", func(u uuid.UUID) {
			expire := "expire"
			e.mustCreate(u, wire.TaskCreate{Title: "expired", DueDate: datep(addDays(t, today, -2)), OverdueMode: &expire})
		}, true},
		{"only a task of a deleted project", func(u uuid.UUID) {
			project := e.newProject(u, "doomed")
			e.mustCreate(u, wire.TaskCreate{Title: "in doomed", ProjectID: &project})
			require.NoError(t, errOf(e.ops.DeleteProject(e.ctx, u, project)))
		}, true},
		{"a task in a project shared with it", func(u uuid.UUID) { e.addMember(b, u) }, true},
	} {
		user := e.tdb.NewUser(t, "UTC")
		c.make(user)
		assert.Equal(t, c.want, ever(user), c.name)
		home, err := e.ops.Home(e.ctx, user)
		require.NoError(t, err)
		if c.name != "an open task" && c.name != "a task in a project shared with it" {
			assert.Empty(t, home.OpenCounts, "%s: no project holds an open task, so the store's check answered", c.name)
		}
	}
}

func namesOf(sections []webwire.HomeSection) []string {
	var names []string
	for _, s := range sections {
		names = append(names, s.Name)
	}
	return names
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

// A project's home rolls the caller's overdue bump_next tasks forward
// first, as the Overview's does: all of them, not only the project's.
func TestProjectHomeRollsForwardFirst(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	today := e.today(e.a)
	task := e.seedBumpNext(e.a, "daily", addDays(t, today, -3), "FREQ=DAILY")
	other, err := e.ops.CreateProject(e.ctx, e.a, wire.ProjectCreate{Name: "other"})
	require.NoError(t, err)
	_, err = e.ops.ProjectHome(e.ctx, e.a, other.ID)
	require.NoError(t, err)
	assert.Equal(t, today.String(), e.dueDate(task.ID), "rolled to today by another project's home")

	again := e.seedBumpNext(e.a, "again", addDays(t, today, -2), "FREQ=DAILY")
	home, err := e.ops.ProjectHome(e.ctx, e.a, e.personal(e.a))
	require.NoError(t, err)
	assert.Equal(t, today.String(), e.dueDate(again.ID), "rolled to today")
	assert.ElementsMatch(t, []uuid.UUID{task.ID, again.ID}, taskIDs(home.Sections[1].Tasks), "both in Today")
	assert.Zero(t, home.Sections[0].Count, "nothing is overdue")
}

// A project's home is NOT_FOUND, exactly as GET /projects/{id} is, for a
// project the caller cannot see: one that never was, another user's, and a
// deleted one; row-level security decides, not Go. The caller's own tasks
// are rolled forward first all the same, since the roll comes before the
// project is read.
func TestProjectHomeOfNoProjectIsNotFound(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	today := e.today(e.a)
	doomed, err := e.ops.CreateProject(e.ctx, e.a, wire.ProjectCreate{Name: "doomed"})
	require.NoError(t, err)
	e.mustCreate(e.a, wire.TaskCreate{Title: "in doomed", ProjectID: &doomed.ID, DueDate: datep(today)})
	require.NoError(t, errOf(e.ops.DeleteProject(e.ctx, e.a, doomed.ID)))
	b := e.personal(e.b)
	e.mustCreate(e.b, wire.TaskCreate{Title: "B's", DueDate: datep(today)})

	for name, project := range map[string]uuid.UUID{
		"unknown":      uuid.New(),
		"another's":    b,
		"deleted":      doomed.ID,
		"the nil uuid": uuid.Nil,
	} {
		task := e.seedBumpNext(e.a, name, addDays(t, today, -3), "FREQ=DAILY")
		_, err := e.ops.ProjectHome(e.ctx, e.a, project)
		requireNotFound(t, err)
		assert.Equal(t, today.String(), e.dueDate(task.ID), "%s: the roll was made first", name)
		_, err = e.ops.GetProject(e.ctx, e.a, project)
		requireNotFound(t, err)
	}
	// B's own home of it is there.
	home, err := e.ops.ProjectHome(e.ctx, e.b, b)
	require.NoError(t, err)
	assert.Equal(t, 1, home.Sections[1].Count)
}
