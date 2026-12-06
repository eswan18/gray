package webtest

import (
	"context"
	"fmt"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/wire"
)

// The rail (phase 2 design 5.3 to 5.5): the desktop's way to every screen.
// Collapsed it is 56 px of icons and letters; a mouse resting on it, or
// the keyboard's focus, opens it 240 px wide over the page, moving
// nothing beneath; Keep open pins it in the page's flow, pushing the
// column, and the device remembers it.

// railNav is the rail: the navigation landmark "Go to".
var railNav = Role("navigation", "Go to")

// RailLink is the rail's link named name: a view's, a project's or a saved
// filter's whole name.
func RailLink(name string) El { return Link(name).Within(railNav) }

// keepOpen is the rail's toggle at its foot.
var keepOpen = Button("Keep open").Within(railNav)

// railWidths, in CSS pixels: collapsed, and open (over the page or pinned).
const (
	railCollapsed = 56
	railOpen      = 240
)

// waitRailWidth waits until the rail is drawn width px wide: open or not,
// as a person sees it (the names show only in the open width).
func (tab *Tab) waitRailWidth(width float64) {
	tab.t.Helper()
	tab.waitUntil(fmt.Sprintf("the rail to be %.0f px wide", width), func(ctx context.Context) (bool, error) {
		f, err := tab.only(ctx, railNav)
		if err != nil || f == nil {
			return false, err
		}
		var b Box
		if err := tab.callOn(ctx, f.backend, `function () {
			const r = this.getBoundingClientRect();
			return { X: r.x, Y: r.y, Width: r.width, Height: r.height };
		}`, &b); err != nil {
			return false, err
		}
		return b.Width == width, nil
	})
	tab.WaitStill()
}

// screensWorld is what seedScreens makes for u, relative to u's today:
//
//	Personal      Renew the passport (2 days late, P1), Call the bank (today),
//	              Read a book (undated), Dentist (in 3 days)
//	Work          Send the invoice (yesterday, #finance), Review the numbers
//	              (today), Draft the plan (undated, #finance #meetings), Book
//	              the offsite (in 5 days), Expense report (ready in 20 days:
//	              Later)
//	Side project  Plan the launch (in 6 days)
//	filter        This week: due_date BETWEEN CURRENT_DATE AND
//	              CURRENT_DATE + 7 AND completed_at IS NULL
//
// So Today counts 4, 2 of them overdue; Upcoming 3; Work 5 open, in all
// five of its sections; Personal 4; Side project 1; This week 5.
type screensWorld struct {
	today    wire.Date
	personal uuid.UUID
	work     wire.Project
	side     wire.Project
	week     wire.SavedFilter
}

// seedScreens makes screensWorld's projects, labels, tasks and filter for
// u, through Ops.
func seedScreens(t *testing.T, h *Harness, u *User) screensWorld {
	t.Helper()
	me := h.Me(u)
	w := screensWorld{today: me.Today, personal: me.PersonalProjectID}
	w.work = h.CreateProject(u, "Work")
	w.side = h.CreateProject(u, "Side project")
	finance := h.CreateLabel(u, w.work.ID, "finance")
	meetings := h.CreateLabel(u, w.work.ID, "meetings")
	h.CreateLabel(u, w.work.ID, "waiting")
	at := func(n int) *wire.Date { d := addDays(t, w.today, n); return &d }
	add := func(title string, project uuid.UUID, due *wire.Date, labels ...uuid.UUID) {
		h.CreateTask(u, wire.TaskCreate{Title: title, ProjectID: &project, DueDate: due, LabelIDs: labels})
	}
	add("Renew the passport", w.personal, at(-2))
	add("Call the bank", w.personal, at(0))
	add("Read a book", w.personal, nil)
	add("Dentist", w.personal, at(3))
	add("Send the invoice", w.work.ID, at(-1), finance.ID)
	add("Review the numbers", w.work.ID, at(0))
	add("Draft the plan", w.work.ID, nil, finance.ID, meetings.ID)
	add("Book the offsite", w.work.ID, at(5))
	h.CreateTask(u, wire.TaskCreate{Title: "Expense report", ProjectID: &w.work.ID, ReadyDate: at(20)})
	add("Plan the launch", w.side.ID, at(6))
	f, err := h.Ops.CreateFilter(context.Background(), u.ID, wire.FilterCreate{Name: "This week",
		Where: "due_date BETWEEN CURRENT_DATE AND CURRENT_DATE + 7 AND completed_at IS NULL"})
	require.NoError(t, err)
	w.week = f
	return w
}

// TestTheRailOpensOnHoverAndMovesNothing: collapsed, the rail is 56 px of
// icons and letters, each a link named by its whole name; a mouse resting
// on it opens it 240 px wide over the page, showing the names and the
// counts, and nothing beneath it moves (the column's box measured before
// and while it is open); the pointer leaving closes it.
func TestTheRailOpensOnHoverAndMovesNothing(t *testing.T) {
	h := New(t)
	u := h.SignIn("hover")
	seedScreens(t, h, u)
	h.Go("/")
	h.WaitVisible(Section("Coming up"))
	h.waitRailWidth(railCollapsed)
	for _, name := range []string{"Overview", "Today", "Upcoming", "Personal", "Work", "Side project", "This week"} {
		b := h.Box(RailLink(name))
		assert.LessOrEqual(t, b.Width, 40.0, "collapsed, %q is its icon or letter alone", name)
	}
	column := h.Box(Field("Add a task"))

	h.Hover(RailLink("Today"))
	h.waitRailWidth(railOpen)
	assert.Greater(t, h.Box(RailLink("Side project")).Width, 200.0, "open, each line holds its name")
	assert.Contains(t, h.Text(RailLink("Today")), "4", "open, Today shows its count")
	assert.Equal(t, column, h.Box(Field("Add a task")), "the rail opens over the page: the column did not move")
	assert.Equal(t, "false", h.State(keepOpen)["pressed"])

	h.Hover(Field("Add a task"))
	h.waitRailWidth(railCollapsed)
	assert.Equal(t, column, h.Box(Field("Add a task")))
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestKeepOpenPinsTheRailAndIsRemembered: Keep open (pressed) pins the
// rail open in the page's flow, whatever the pointer does: the column
// moves right to make room. A reload keeps it pinned, from the device's
// storage; [ unpins it, and a reload keeps it unpinned.
func TestKeepOpenPinsTheRailAndIsRemembered(t *testing.T) {
	h := New(t)
	u := h.SignIn("pinner")
	seedScreens(t, h, u)
	h.Go("/")
	h.WaitVisible(Section("Coming up"))
	h.waitRailWidth(railCollapsed)
	collapsed := h.Box(Field("Add a task"))

	h.Click(keepOpen)
	h.WaitState(keepOpen, "pressed", "true")
	h.Hover(Field("Add a task"))
	h.waitRailWidth(railOpen)
	pinned := h.Box(Field("Add a task"))
	// The column is centred in the room beside the rail: at 1,280 px it
	// moves half the rail's added 184 px.
	assert.InDelta(t, collapsed.X+(railOpen-railCollapsed)/2, pinned.X, 0.5, "pinned, the rail pushes the column")
	assert.Equal(t, collapsed.Width, pinned.Width, "the column keeps its width where it fits")

	h.Reload()
	h.WaitVisible(Section("Coming up"))
	h.WaitState(keepOpen, "pressed", "true")
	h.waitRailWidth(railOpen)
	assert.Equal(t, pinned, h.Box(Field("Add a task")), "pinned after a reload")

	h.Focus(Heading("Overview"))
	h.Press("[")
	h.WaitState(keepOpen, "pressed", "false")
	h.waitRailWidth(railCollapsed)
	assert.Equal(t, collapsed, h.Box(Field("Add a task")))
	h.Reload()
	h.WaitVisible(Section("Coming up"))
	h.waitRailWidth(railCollapsed)
	assert.Equal(t, "false", h.State(keepOpen)["pressed"], "unpinned after a reload")
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestTheRailByKeyboard: Tab from the header's account button reaches the
// rail's first link, and the keyboard's focus opens the rail at once,
// over the page; ↓, End and Home move between its links and Keep open;
// every link (Manage's at the foot too) and Keep open is a tab stop,
// before main; Escape puts focus on
// main and closes the rail. Enter on a link goes to its screen, focus on
// its level-one heading.
func TestTheRailByKeyboard(t *testing.T) {
	h := New(t)
	u := h.SignIn("railkeys")
	seedScreens(t, h, u)
	h.Go("/")
	h.WaitVisible(Section("Coming up"))
	column := h.Box(Field("Add a task"))

	h.Focus(Button("Account"))
	h.Press("Tab")
	h.WaitFocus(RailLink("Overview"))
	h.waitRailWidth(railOpen)
	assert.Equal(t, column, h.Box(Field("Add a task")), "focus opens it over the page")
	h.Press("ArrowDown")
	h.WaitFocus(RailLink("Today"))
	h.Press("End")
	h.WaitFocus(keepOpen)
	h.Press("Home")
	h.WaitFocus(RailLink("Overview"))
	// Every line is a tab stop, in the rail's order, then Manage and Keep
	// open at the foot, then main.
	for _, name := range []string{"Today", "Upcoming", "Personal", "Work", "Side project", "This week", "Manage"} {
		h.Press("Tab")
		h.WaitFocus(RailLink(name))
	}
	h.Press("Tab")
	h.WaitFocus(keepOpen)
	h.Press("Tab")
	h.WaitFocus(Field("Add a task"))
	h.waitRailWidth(railCollapsed)

	h.Press("Tab", chromedp.ModifierShift)
	h.WaitFocus(keepOpen)
	h.waitRailWidth(railOpen)
	h.Press("Escape")
	h.WaitFocus(Role("main", "Tasks"))
	h.waitRailWidth(railCollapsed)

	h.Focus(Button("Account"))
	h.Press("Tab")
	h.WaitFocus(RailLink("Overview"))
	h.Press("ArrowDown")
	h.Press("ArrowDown")
	h.WaitFocus(RailLink("Upcoming"))
	h.Press("Enter")
	h.WaitURL("/upcoming")
	h.WaitFocus(ScreenHeading("Upcoming"))
	h.waitRailWidth(railCollapsed)
	assert.Equal(t, "page", h.Attr(RailLink("Upcoming"), "aria-current"))
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestTheRailMarksTheScreenOnShow: on every list screen the rail's line
// for it, and no other, is aria-current="page"; behind a task opened from
// a project's screen or a filter's, still that screen's; on a not-found
// screen, none. Pinned, its counts are known on every screen: Today's,
// Upcoming's and each project's described in words, and the same words
// said beside the screen's own heading.
func TestTheRailMarksTheScreenOnShow(t *testing.T) {
	h := New(t)
	u := h.SignIn("current")
	w := seedScreens(t, h, u)
	lines := []string{"Overview", "Today", "Upcoming", "Personal", "Work", "Side project", "This week"}
	current := func(want string) {
		t.Helper()
		for _, name := range lines {
			got := h.Attr(RailLink(name), "aria-current")
			if name == want {
				assert.Equal(t, "page", got, "%q is the screen on show at %s", name, h.Location())
			} else {
				assert.Empty(t, got, "%q is not the screen on show at %s", name, h.Location())
			}
		}
	}
	h.Go("/")
	h.WaitVisible(Section("Coming up"))
	h.Click(keepOpen)
	h.WaitState(keepOpen, "pressed", "true")
	for _, s := range []struct{ path, heading, line string }{
		{"/", "Overview", "Overview"},
		{"/today", "Today", "Today"},
		{"/upcoming", "Upcoming", "Upcoming"},
		{"/projects/" + w.work.ID.String(), "Work", "Work"},
		{"/projects/" + w.side.ID.String(), "Side project", "Side project"},
		{"/filters/" + w.week.ID.String(), "This week", "This week"},
	} {
		h.Go(s.path)
		h.WaitVisible(ScreenHeading(s.heading))
		h.WaitVisible(RailLink("This week"))
		current(s.line)
	}

	// Behind a task, the list it was opened from.
	for _, from := range []struct{ path, line string }{
		{"/projects/" + w.work.ID.String(), "Work"},
		{"/filters/" + w.week.ID.String(), "This week"},
	} {
		h.Go(from.path)
		h.WaitVisible(Row("Review the numbers"))
		h.Click(Link("Review the numbers"))
		h.WaitVisible(Panel("Review the numbers"))
		current(from.line)
		h.Click(Button("Close").Within(Panel("Review the numbers")))
		h.WaitGone(Panel("Review the numbers"))
	}
	h.Go("/projects/" + uuid.NewString())
	h.WaitVisible(ScreenHeading("Project not found"))
	current("")

	// The counts: the rail's words, and the same said beside the screen's heading.
	h.Go("/projects/" + w.work.ID.String())
	h.WaitVisible(Section("Later"))
	h.waitUntil("the rail's counts", func(ctx context.Context) (bool, error) {
		f, err := h.only(ctx, RailLink("Work"))
		return f != nil && f.description != "", err
	})
	for name, words := range map[string]string{"Today": "4 tasks, 2 overdue", "Upcoming": "3 tasks",
		"Personal": "4 open tasks", "Work": "5 open tasks", "Side project": "1 open task"} {
		assert.Equal(t, words, h.Description(RailLink(name)), "the rail describes %q by its count", name)
	}
	assert.Empty(t, h.Description(RailLink("Overview")), "the Overview has no count")
	assert.Empty(t, h.Description(RailLink("This week")), "a saved filter has no count")
	h.WaitText("5 open tasks")
	assert.Contains(t, h.Text(RailLink("Work")), "5")
	h.Go("/today")
	h.WaitVisible(Section("Overdue"))
	h.WaitText("4 tasks, 2 overdue")
	h.Go("/upcoming")
	h.WaitVisible(ScreenHeading("Upcoming"))
	h.WaitText("3 tasks")
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestTheRailOnATouchScreen: on a touch screen of a desktop's size (a
// tablet, a touch laptop's screen), a finger never opens the rail: a tap
// on a letter goes to its project, the rail staying collapsed; a tap on
// Keep open shows the names.
func TestTheRailOnATouchScreen(t *testing.T) {
	h := New(t)
	u := h.SignIn("toucher")
	w := seedScreens(t, h, u)
	h.TouchScreen()
	h.Go("/")
	h.WaitVisible(Section("Coming up"))
	h.waitRailWidth(railCollapsed)
	h.Click(RailLink("Work"))
	h.WaitURL("/projects/" + w.work.ID.String())
	h.WaitFocus(ScreenHeading("Work"))
	h.WaitVisible(Section("Later"))
	h.waitRailWidth(railCollapsed)
	h.Click(RailLink("Today"))
	h.WaitURL("/today")
	h.WaitVisible(Section("Overdue"))
	h.waitRailWidth(railCollapsed)

	h.Click(keepOpen)
	h.WaitState(keepOpen, "pressed", "true")
	h.waitRailWidth(railOpen)
	assert.Greater(t, h.Box(RailLink("Side project")).Width, 200.0, "Keep open shows the names")
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestThePanelsPlaceFollowsThePin: at 1,200 px a task's panel lies beside
// the column while the rail is collapsed (the rows still in reach), and
// over the page while it is pinned (main inert: its rows out of reach);
// the pin never closes for a task.
func TestThePanelsPlaceFollowsThePin(t *testing.T) {
	h := New(t)
	u := h.SignIn("placer")
	seedScreens(t, h, u)
	h.Viewport(1200, 900)
	h.Go("/")
	h.OpenBeyond()
	h.Click(Link("Read a book"))
	h.WaitVisible(Panel("Read a book"))
	h.WaitVisible(Row("Call the bank"))
	panel, column := h.Box(Panel("Read a book")), h.Box(Section("Coming up"))
	assert.GreaterOrEqual(t, panel.X, column.X+column.Width, "collapsed: the panel lies beside the column")

	h.Click(keepOpen)
	h.WaitState(keepOpen, "pressed", "true")
	h.WaitGone(Row("Call the bank"))
	assert.Zero(t, h.Count(Section("Coming up")), "pinned: the page beneath the panel is inert")
	h.WaitVisible(Panel("Read a book"))
	h.waitRailWidth(railOpen)

	h.Click(keepOpen)
	h.WaitState(keepOpen, "pressed", "false")
	h.WaitVisible(Row("Call the bank"))
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}
