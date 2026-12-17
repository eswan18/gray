package webtest

import (
	"context"
	"fmt"
	"net/url"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/wire"
)

// The list screens: Today, Upcoming, a project's,
// a saved filter's, the search narrowed to a project, the screens of a
// project or filter not found, a task over the list it came from, quick
// add's default on each, the g keys, and the phone's "Go to".

// TestTodayAndUpcoming: Today is the Overview's Overdue and Today
// sections under the heading "Today", and nothing else of it; Upcoming is
// Coming up open, each day a section headed by the day and its count, its
// rows saying no date.
func TestTodayAndUpcoming(t *testing.T) {
	h := New(t)
	u := h.SignIn("days")
	w := seedScreens(t, h, u)
	h.Go("/today")
	h.WaitVisible(ScreenHeading("Today"))
	h.WaitVisible(Row("Renew the passport").Within(Section("Overdue")))
	h.WaitVisible(Row("Send the invoice").Within(Section("Overdue")))
	h.WaitVisible(Row("Call the bank").Within(Section("Today")))
	h.WaitVisible(Row("Review the numbers").Within(Section("Today")))
	for _, gone := range []string{"Beyond", "Coming up", "Later"} {
		assert.Zero(t, h.Count(Section(gone)), "Today shows no %s", gone)
	}
	h.WaitText("4 tasks, 2 overdue")
	h.WaitURL("/today")
	var title string
	h.Eval(`document.title`, &title)
	assert.Equal(t, "Today · Gray", title)

	h.Go("/upcoming")
	h.WaitVisible(ScreenHeading("Upcoming"))
	for _, day := range []struct {
		in    int
		title string
	}{{3, "Dentist"}, {5, "Book the offsite"}, {6, "Plan the launch"}} {
		d := addDays(t, w.today, day.in)
		region := Region(dayLabel(d) + " · 1 task")
		h.WaitVisible(Row(day.title).Within(region))
		assert.Zero(t, h.Count(DueCell(day.title)), "a row in its day says no date")
	}
	h.WaitVisible(RoleMatching("button", `^Show the query for Upcoming: due_date BETWEEN CURRENT_DATE \+ 1`))
	h.WaitText("3 tasks")
	assert.Zero(t, h.Count(Row("Call the bank")), "Upcoming shows nothing due today")
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestAProjectsScreen: a project's screen holds its open tasks alone, in
// the Overview's sections (Overdue, Today, Coming up ending in Beyond) and
// Later, under its name and its open count, which the rail's agrees with;
// its labels; a query's popover saying the section is the project's
// alone; and Beyond past its 50 rows ends in "Show all", the search
// narrowed to the project, shown as a chip whose button takes the scope
// away.
func TestAProjectsScreen(t *testing.T) {
	h := New(t)
	u := h.SignIn("projector")
	w := seedScreens(t, h, u)
	h.Go("/projects/" + w.work.ID.String())
	h.WaitVisible(ScreenHeading("Work"))
	for section, title := range map[string]string{"Overdue": "Send the invoice", "Today": "Review the numbers",
		"Later": "Expense report"} {
		h.WaitVisible(Row(title).Within(Section(section)))
	}
	h.WaitVisible(RoleMatching("button", `^`+dayLabel(addDays(t, w.today, 5))+`\b`).Within(Section("Coming up")))
	// Undated and ready, Draft the plan is in Beyond, closed until opened.
	h.WaitVisible(Button("Beyond, 1 task").Within(Section("Coming up")))
	assert.Zero(t, h.Count(Section("Beyond")), "Beyond is no section of its own")
	assert.Zero(t, h.Count(Row("Draft the plan")), "a closed Beyond shows no row")
	h.OpenBeyond()
	h.WaitVisible(Row("Draft the plan").Within(Section("Coming up")))
	for _, other := range []string{"Renew the passport", "Call the bank", "Read a book", "Plan the launch"} {
		assert.Zero(t, h.Count(Row(other)), "%q is another project's", other)
	}
	h.WaitText("5 open tasks")
	assert.Contains(t, h.Text(Role("list", "Labels of Work")), "finance")
	assert.Contains(t, h.Text(Row("Draft the plan")), "#finance +1", "a row shows its labels, not its project")

	// "New label…": a name the project has, in any case, is said, not
	// made, and no "Use" is offered (no task here to put it on).
	h.Click(Button("New label…"))
	h.Type(Field("Name of the new label"), "FINANCE")
	h.Press("Enter")
	h.WaitText("already has a label named")
	assert.Zero(t, h.Count(RoleMatching("button", `^Use `)), "nothing to put a label on here")
	h.Press("Escape")
	h.WaitGone(Field("Name of the new label"))
	assert.Zero(t, h.deletesOrCreates("/api/v1/projects/"+w.work.ID.String()+"/labels"), "nothing was made")

	h.Click(Button("Show the query for Beyond: " + sectionRules["Beyond"]).Within(Section("Coming up")))
	h.WaitVisible(Dialog("Beyond"))
	assert.Contains(t, h.Text(Dialog("Beyond")), "Only the tasks of the project “Work”.")
	h.Press("Escape")
	h.WaitGone(Dialog("Beyond"))

	// The rail agrees, open.
	h.Hover(RailLink("Work"))
	h.waitRailWidth(railOpen)
	h.waitUntil("the rail's count of Work", func(ctx context.Context) (bool, error) {
		f, err := h.only(ctx, RailLink("Work"))
		return f != nil && f.description == "5 open tasks", err
	})
	h.Hover(Field("Add a task"))

	// Past 50: Show all, the search narrowed to the project by its id.
	for i := range 50 {
		h.CreateTask(u, wire.TaskCreate{Title: fmt.Sprintf("Filler %02d", i), ProjectID: &w.work.ID})
	}
	h.Reload()
	h.WaitVisible(Button("Beyond, 51 tasks").Within(Section("Coming up")))
	h.OpenBeyond()
	h.Click(Link("Show all 51").Within(Section("Coming up")))
	h.WaitAt("/search", map[string]string{"project": w.work.ID.String(), "where": sectionRules["Beyond"]})
	h.WaitText("In Work")
	h.WaitText("51 tasks")
	h.WaitVisible(Row("Draft the plan"))
	assert.Zero(t, h.Count(Row("Read a book")), "the search narrowed to Work lists no other project's task")
	h.Click(Button("Search all projects"))
	h.WaitText("52 tasks")
	h.WaitNoText("In Work")
	h.WaitVisible(Row("Read a book"))
	q, err := url.ParseQuery(h.Location()[len("/search?"):])
	require.NoError(t, err)
	assert.Empty(t, q.Get("project"), "the scope is gone from the address")
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestAProjectsBeyond: a project's Beyond is the Overview's: Coming up's
// last group, after its days, a toggle saying its count, closed when the
// screen is shown, opened by a click or a key; a task opened from it lies
// over the screen and, closed, gives focus back to its row, Beyond still
// open; and it stays open as the project's home is read again, the new
// task in it. Axe passes, closed and open, in both themes; on a phone too.
func TestAProjectsBeyond(t *testing.T) {
	h := New(t)
	u := h.SignIn("projectbeyond")
	w := seedScreens(t, h, u)
	path := "/projects/" + w.work.ID.String()
	toggle := func(n int) El {
		if n == 1 {
			return Button("Beyond, 1 task").Within(Section("Coming up"))
		}
		return Button(fmt.Sprintf("Beyond, %d tasks", n)).Within(Section("Coming up"))
	}
	added := 0
	for _, layout := range []string{"desktop", "phone"} {
		if layout == "phone" {
			h.Phone()
		}
		h.Go(path)
		h.WaitVisible(ScreenHeading("Work"))
		h.WaitVisible(toggle(1 + added))
		assert.Equal(t, "false", h.State(Beyond)["expanded"], "%s: closed when the screen is shown", layout)
		assert.Zero(t, h.Count(Row("Draft the plan")), "%s: a closed Beyond shows no row", layout)
		h.WaitVisible(Section("Later"))
		h.Axe("a project's Beyond, closed, " + layout)

		if layout == "desktop" {
			h.Focus(Beyond)
			h.Press("Enter")
			h.WaitState(Beyond, "expanded", "true")
		} else {
			h.OpenBeyond()
		}
		h.WaitVisible(Row("Draft the plan").Within(Section("Coming up")))
		assert.Contains(t, h.Text(Row("Draft the plan")), "#finance +1", "%s: its rows show their labels", layout)
		h.Axe("a project's Beyond, open, " + layout)

		h.Click(Link("Draft the plan"))
		if layout == "desktop" {
			h.WaitVisible(Panel("Draft the plan"))
			h.Click(Button("Close").Within(Panel("Draft the plan")))
			h.WaitGone(Panel("Draft the plan"))
			h.WaitURL(path)
			h.WaitFocus(Link("Draft the plan"))
		} else {
			sheet := Dialog("Draft the plan")
			h.WaitVisible(sheet)
			h.Click(Button("Close").Within(sheet))
			h.WaitGone(sheet)
			h.WaitURL(path)
		}
		h.WaitVisible(Row("Draft the plan"))
		assert.Equal(t, "true", h.State(Beyond)["expanded"], "%s: Beyond stays open under the task", layout)

		// Read again (the window's focus), with a task more in it.
		added++
		title := fmt.Sprintf("Book a room %d", added)
		h.CreateTask(u, wire.TaskCreate{Title: title, ProjectID: &w.work.ID})
		h.Eval(`window.dispatchEvent(new Event("focus"))`, nil)
		h.WaitVisible(Row(title).Within(Section("Coming up")))
		h.WaitVisible(toggle(1 + added))
		assert.Equal(t, "true", h.State(Beyond)["expanded"], "%s: Beyond stays open as the home is read again", layout)
	}
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestASavedFiltersScreen: a saved filter's screen runs its saved text by
// its id, under its name, its count and its clause; when the server no
// longer accepts the saved text, it says so, with a caret at the mistake.
func TestASavedFiltersScreen(t *testing.T) {
	h := New(t)
	u := h.SignIn("filterer")
	w := seedScreens(t, h, u)
	h.Go("/filters/" + w.week.ID.String())
	h.WaitVisible(ScreenHeading("This week"))
	for _, title := range []string{"Call the bank", "Review the numbers", "Dentist", "Book the offsite", "Plan the launch"} {
		h.WaitVisible(Row(title).Within(Role("list", "Tasks")))
	}
	assert.Zero(t, h.Count(Row("Read a book")))
	h.WaitText("5 tasks")
	h.WaitVisible(Button("Show the query for This week: " + w.week.Where))

	// A saved text the parser now refuses.
	_, err := h.DB.Owner.Exec(context.Background(),
		`UPDATE gray.filters SET where_clause = 'priority = AND' WHERE id = $1 AND user_id = $2`, w.week.ID, u.ID)
	require.NoError(t, err)
	h.Reload()
	h.WaitVisible(ScreenHeading("This week"))
	h.WaitVisible(Role("alert", ""))
	h.WaitText("This filter doesn't run:")
	h.waitUntil("the caret under the mistake", func(ctx context.Context) (bool, error) {
		return h.pageHas(ctx, "^")
	})
	assert.Contains(t, h.Text(Role("alert", "")), "priority = AND")
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestTheNotFoundScreens: an address naming no project, or no saved
// filter, the person can see says so in the screen's place, and its link
// goes to the Overview, focus on its heading.
func TestTheNotFoundScreens(t *testing.T) {
	h := New(t)
	u := h.SignIn("lost")
	other := h.NewTab()
	ou := other.SignIn("someone-else")
	theirs := h.CreateProject(ou, "Theirs")
	seedScreens(t, h, u)
	for _, s := range []struct{ path, heading, line string }{
		{"/projects/" + uuid.NewString(), "Project not found", "This project was deleted, or you're no longer in it."},
		{"/projects/" + theirs.ID.String(), "Project not found", "This project was deleted, or you're no longer in it."},
		{"/filters/" + uuid.NewString(), "Saved filter not found", "This saved filter was deleted."},
	} {
		h.Go(s.path)
		h.WaitVisible(ScreenHeading(s.heading))
		h.WaitText(s.line)
		var title string
		h.Eval(`document.title`, &title)
		assert.Equal(t, s.heading+" · Gray", title)
		h.Click(Link("Go to the Overview"))
		h.WaitURL("/")
		h.WaitFocus(Heading("Overview"))
	}
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// deletesOrCreates is how many POST or DELETE requests the server got at path.
func (h *Harness) deletesOrCreates(path string) int {
	n := 0
	for _, s := range h.Served() {
		if (s.Method == "POST" || s.Method == "DELETE") && s.Path == path {
			n++
		}
	}
	return n
}

// listScreen is a list a task is opened from, the address it is at, and
// the row opened there, in Beyond, which is opened first, when beyond.
type listScreen struct {
	name, path, title string
	shown             El // what shows the list is the one beside the task
	beyond            bool
}

func listScreens(w screensWorld) []listScreen {
	return []listScreen{
		{"the Overview", "/", "Read a book", Section("Coming up"), true},
		{"Today", "/today", "Call the bank", ScreenHeading("Today"), false},
		{"Upcoming", "/upcoming", "Dentist", ScreenHeading("Upcoming"), false},
		{"a project's", "/projects/" + w.work.ID.String(), "Draft the plan", ScreenHeading("Work"), true},
		{"a saved filter's", "/filters/" + w.week.ID.String(), "Review the numbers", ScreenHeading("This week"), false},
		{"the search", "/search?q=book", "Read a book", ScreenHeading("Search"), false},
	}
}

// closeCase is a list a task is opened from and a way to close it.
type closeCase struct {
	l  listScreen
	by string
}

// closeCases are the ways the close tests take: Close from every list,
// and each of the others from the search's alone. Every way to close a
// task is one close, whatever the list (task-route.tsx's useTaskClose,
// which the panel's Close and Escape, the sheet's Close and drag, and the
// keyboard's Escape all call), and Back is the browser's history, the step
// that close takes from inside the app (navigate(-1)). What differs by list
// is only what the list restores once the task has gone, which Close shows
// on each; the search, its words in the address and its rows virtualised,
// has the most to restore.
func closeCases(w screensWorld, others ...string) []closeCase {
	var out []closeCase
	lists := listScreens(w)
	for _, l := range lists {
		out = append(out, closeCase{l, "Close"})
	}
	search := lists[len(lists)-1]
	for _, by := range others {
		out = append(out, closeCase{search, by})
	}
	return out
}

// TestATaskClosesBackToItsList: a task opened from any list (the
// Overview, Today, Upcoming, a project's, a saved filter's, the search)
// opens beside that list, and closing it, by Close, Escape or Back, goes
// back to that list's address; Close and Escape put focus on the task's
// row.
func TestATaskClosesBackToItsList(t *testing.T) {
	h := New(t)
	u := h.SignIn("returner")
	w := seedScreens(t, h, u)
	for _, c := range closeCases(w, "Escape", "Back") {
		l := c.l
		h.Go(l.path)
		if l.beyond {
			// Undated, it is in Beyond, closed until opened.
			h.OpenBeyond()
		}
		h.WaitVisible(Row(l.title))
		h.Click(Link(l.title))
		h.WaitVisible(Panel(l.title))
		h.WaitVisible(l.shown)
		switch c.by {
		case "Close":
			h.Click(Button("Close").Within(Panel(l.title)))
		case "Escape":
			h.Press("Escape")
		case "Back":
			h.Back()
		}
		h.WaitGone(Panel(l.title))
		h.WaitURL(l.path)
		h.WaitVisible(l.shown)
		if c.by != "Back" {
			h.WaitFocus(Link(l.title))
		}
		if l.beyond {
			assert.Equal(t, "true", h.State(Beyond)["expanded"], "%s: Beyond stays open under the task", l.name)
		}
	}
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestATaskClosesBackToItsListOnAPhone: on a phone, a task opened from any
// list is a sheet over that list, and closing it by Close, a drag or Back
// goes back to that list's address, its row there.
func TestATaskClosesBackToItsListOnAPhone(t *testing.T) {
	h := New(t)
	u := h.SignIn("phonereturner")
	w := seedScreens(t, h, u)
	h.Phone()
	for _, c := range closeCases(w, "drag", "Back") {
		l := c.l
		h.Go(l.path)
		if l.beyond {
			// Undated, it is in Beyond, closed until opened.
			h.OpenBeyond()
		}
		h.WaitVisible(Row(l.title))
		h.Click(Link(l.title))
		sheet := Dialog(l.title)
		h.WaitVisible(sheet)
		switch c.by {
		case "Close":
			h.Click(Button("Close").Within(sheet))
		case "drag":
			h.DragSheet(sheet, 400)
		case "Back":
			h.Back()
		}
		h.WaitGone(sheet)
		h.WaitURL(l.path)
		h.WaitVisible(Row(l.title))
	}
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestQuickAddFollowsTheScreen: quick add adds to the personal project,
// undated, on the Overview, Upcoming and a saved filter's screen; to
// today on Today; to the project on a project's screen, unless a typed
// /Personal chooses another; on a phone too.
func TestQuickAddFollowsTheScreen(t *testing.T) {
	h := New(t)
	u := h.SignIn("adder2")
	w := seedScreens(t, h, u)
	today := w.today
	cases := []struct {
		path, typed, title string
		project            uuid.UUID
		due                *wire.Date
	}{
		{"/", "On the Overview", "On the Overview", w.personal, nil},
		{"/today", "On Today", "On Today", w.personal, &today},
		{"/upcoming", "On Upcoming", "On Upcoming", w.personal, nil},
		{"/projects/" + w.work.ID.String(), "On Work", "On Work", w.work.ID, nil},
		{"/projects/" + w.work.ID.String(), "Elsewhere /Per", "Elsewhere", w.personal, nil},
		{"/filters/" + w.week.ID.String(), "On the filter", "On the filter", w.personal, nil},
	}
	check := func(c struct {
		path, typed, title string
		project            uuid.UUID
		due                *wire.Date
	}) {
		t.Helper()
		got := h.Task(u, h.taskID(u, c.title))
		assert.Equal(t, c.project, got.ProjectID, "added at %s", c.path)
		if c.due == nil {
			assert.Nil(t, got.DueDate, "added at %s", c.path)
		} else if assert.NotNil(t, got.DueDate, "added at %s", c.path) {
			assert.Equal(t, *c.due, *got.DueDate, "added at %s", c.path)
		}
	}
	for _, c := range cases {
		h.Go(c.path)
		h.WaitVisible(Field("Add a task"))
		h.WaitVisible(RailLink("Side project"))
		h.Type(Field("Add a task"), c.typed)
		if c.typed != c.title {
			// Return accepts the suggestion first. Only the next Return adds the task.
			h.WaitVisible(Role("option", "Personal"))
			h.Press("Enter")
			h.WaitGone(Role("listbox", "Projects"))
			assert.Equal(t, "Elsewhere /Personal ", h.Value(Field("Add a task")))
		}
		h.Press("Enter")
		h.WaitText("Added “" + c.title + "”")
		check(c)
	}

	// A phone's add button: the screen's project, and Today's date.
	h.Phone()
	for _, c := range []struct {
		path, typed, title string
		project            uuid.UUID
		due                *wire.Date
	}{
		{"/projects/" + w.work.ID.String(), "On Work by phone", "On Work by phone", w.work.ID, nil},
		{"/today", "On Today by phone", "On Today by phone", w.personal, &today},
	} {
		h.Go(c.path)
		h.WaitVisible(Section("Today"))
		h.Click(Button("Add a task"))
		sheet := Dialog("Add a task")
		h.WaitVisible(sheet)
		h.Type(Field("Add a task").Within(sheet), c.typed)
		h.Click(Button("Add").Within(sheet))
		h.WaitGone(sheet)
		h.WaitText("Added “" + c.title + "”")
		check(c)
	}
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestTheGKeys: g then o, t or u goes to the Overview, Today or Upcoming,
// focus on its heading; g then p puts focus on the current project in the
// rail, else the first, opening it, and ↓ and Enter go to the next; g
// then f on the saved filters; Escape in the rail puts focus back where it
// was; g then a key that names nothing does what the key does alone; [
// keeps the rail open, or stops.
func TestTheGKeys(t *testing.T) {
	h := New(t)
	u := h.SignIn("gkeys")
	w := seedScreens(t, h, u)
	h.Go("/")
	h.WaitVisible(Section("Coming up"))
	h.WaitVisible(RailLink("This week"))
	h.Focus(Heading("Overview"))

	h.Press("g")
	h.Press("t")
	h.WaitURL("/today")
	h.WaitFocus(ScreenHeading("Today"))
	h.Press("g")
	h.Press("u")
	h.WaitURL("/upcoming")
	h.WaitFocus(ScreenHeading("Upcoming"))

	h.Press("g")
	h.Press("p")
	h.WaitFocus(RailLink("Personal"))
	h.waitRailWidth(railOpen)
	h.Press("ArrowDown")
	h.WaitFocus(RailLink("Work"))
	h.Press("Enter")
	h.WaitURL("/projects/" + w.work.ID.String())
	h.WaitFocus(ScreenHeading("Work"))
	h.waitRailWidth(railCollapsed)

	// On a project's screen, its own line; Escape back to the heading.
	h.Press("g")
	h.Press("p")
	h.WaitFocus(RailLink("Work"))
	h.Press("Escape")
	h.WaitFocus(ScreenHeading("Work"))
	h.waitRailWidth(railCollapsed)

	h.Press("g")
	h.Press("f")
	h.WaitFocus(RailLink("This week"))
	h.Press("Enter")
	h.WaitURL("/filters/" + w.week.ID.String())
	h.WaitFocus(ScreenHeading("This week"))
	h.WaitVisible(Row("Dentist"))

	h.Press("g")
	h.Press("t")
	h.WaitURL("/today")
	h.WaitFocus(ScreenHeading("Today"))
	h.Press("g")
	h.Press("o")
	h.WaitURL("/")
	h.WaitFocus(Heading("Overview"))

	// g, then a key that names nothing: the key alone (j selects a row).
	h.Press("g")
	h.Press("j")
	h.WaitFocus(Link("Renew the passport"))
	assert.Equal(t, "/", h.Location())

	h.Press("[")
	h.WaitState(keepOpen, "pressed", "true")
	h.waitRailWidth(railOpen)
	h.Press("[")
	h.WaitState(keepOpen, "pressed", "false")
	h.waitRailWidth(railCollapsed)
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestThePhonesGoTo: on a phone the header names the screen, a button
// "Go to: <name>" that opens the sheet "Go to", focus on its title, its
// lines described by their counts; typing narrows them; a line tapped goes
// to its screen, focus on its heading, and the header names it; nothing
// matching says so; Close and a drag close it, focus back on the button;
// Enter in the field goes to the first line.
func TestThePhonesGoTo(t *testing.T) {
	h := New(t)
	u := h.SignIn("goer")
	w := seedScreens(t, h, u)
	h.Phone()
	h.Go("/")
	h.WaitVisible(Section("Coming up"))
	sheet := Dialog("Go to")
	find := Field("Find a view, project or filter").Within(sheet)

	h.Click(Button("Go to: Overview"))
	h.WaitVisible(sheet)
	h.WaitFocus(Heading("Go to").Within(sheet))
	h.WaitVisible(Link("This week").Within(sheet))
	assert.Equal(t, "page", h.Attr(Link("Overview").Within(sheet), "aria-current"))
	h.waitUntil("the sheet's counts", func(ctx context.Context) (bool, error) {
		f, err := h.only(ctx, Link("Work").Within(sheet))
		return f != nil && f.description == "5 open tasks", err
	})
	assert.Equal(t, "4 tasks, 2 overdue", h.Description(Link("Today").Within(sheet)))

	h.Type(find, "wo")
	h.WaitGone(Link("Today").Within(sheet))
	h.WaitVisible(Link("Work").Within(sheet))
	assert.Zero(t, h.Count(Link("Personal").Within(sheet)))
	h.Click(Link("Work").Within(sheet))
	h.WaitGone(sheet)
	h.WaitURL("/projects/" + w.work.ID.String())
	h.WaitFocus(ScreenHeading("Work"))
	h.WaitVisible(Button("Go to: Work"))

	h.Click(Button("Go to: Work"))
	h.WaitVisible(sheet)
	assert.Equal(t, "page", h.Attr(Link("Work").Within(sheet), "aria-current"))
	h.Type(find, "zz")
	h.WaitText("Nothing matches “zz”.")
	h.Click(Button("Close").Within(sheet))
	h.WaitGone(sheet)
	h.WaitFocus(Button("Go to: Work"))

	h.Click(Button("Go to: Work"))
	h.WaitVisible(sheet)
	h.DragSheet(sheet, 400)
	h.WaitGone(sheet)
	h.WaitFocus(Button("Go to: Work"))
	assert.Equal(t, "/projects/"+w.work.ID.String(), h.Location(), "a drag goes nowhere")

	h.Click(Button("Go to: Work"))
	h.WaitVisible(sheet)
	h.Type(find, "tod")
	h.Press("Enter")
	h.WaitGone(sheet)
	h.WaitURL("/today")
	h.WaitFocus(ScreenHeading("Today"))
	h.WaitVisible(Button("Go to: Today"))
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}
