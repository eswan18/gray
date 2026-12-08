package webtest

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/wire"
)

// TestEveryScreenIsAccessible: axe-core, with all the rules it runs by
// default (WCAG 2.x A and AA and its best practices), finds nothing on any
// screen in either theme: the sign-in screen; the not-invited page; the
// home with a task in every section and a day of Coming up open; the task
// panel; the delete dialog; the search with results; a clause's error; the
// account menu; the time zone dialog; and the list of shortcuts.
func TestEveryScreenIsAccessible(t *testing.T) {
	h := New(t)
	h.Go("/")
	h.WaitVisible(Button("Sign in"))
	h.Axe("the sign-in screen")
	h.Go("/?error=not_invited")
	h.WaitVisible(Heading("This account isn't invited"))
	h.Axe("the not-invited page")

	u := h.SignIn("a11y")
	today := h.Me(u).Today
	yesterday, soon := addDays(t, today, -1), addDays(t, today, 2)
	h.CreateTask(u, wire.TaskCreate{Title: "Late", DueDate: &yesterday, Priority: ptr(1)})
	h.CreateTask(u, wire.TaskCreate{Title: "Now", DueDate: &today})
	ready := h.CreateTask(u, wire.TaskCreate{Title: "Whenever", Description: ptr("See https://example.com/x")})
	h.CreateTask(u, wire.TaskCreate{Title: "Soon", DueDate: &soon, RRule: ptr("FREQ=WEEKLY"), RepeatMode: ptr("schedule")})
	h.Go("/")
	for _, s := range []string{"Overdue", "Today", "Coming up"} {
		h.WaitVisible(Section(s))
	}
	h.Click(RoleMatching("button", `^`+regexp.QuoteMeta(dayLabel(soon))+`\b`).Within(Section("Coming up")))
	h.WaitVisible(Row("Soon"))
	h.OpenBeyond()
	h.WaitVisible(Row("Whenever").Within(Section("Coming up")))
	h.Axe("the home, a day and Beyond open")
	// A section's query, opened whole.
	h.Click(RoleMatching("button", `^Show the query for Today: `))
	h.WaitVisible(Dialog("Today"))
	h.Axe("a section's query")
	h.Press("Escape")
	h.WaitGone(Dialog("Today"))
	h.WaitFocus(RoleMatching("button", `^Show the query for Today: `))

	h.Go("/task/" + ready.ID.String())
	h.WaitVisible(Panel("Whenever"))
	h.Axe("the task panel")
	h.Click(Button("Delete"))
	h.WaitVisible(Dialog("Delete this task?"))
	h.Axe("the delete dialog")
	h.Click(Button("Cancel"))

	h.Go("/search?q=e")
	h.WaitVisible(Row("Whenever"))
	h.Axe("the search, with results")
	h.Go("/search?where=priority%20%3D")
	h.WaitVisible(Role("alert", ""))
	h.Axe("a clause's error")

	h.Go("/")
	h.Click(Button("Account"))
	h.WaitVisible(Role("menu", ""))
	h.Axe("the account menu")
	h.Click(RoleMatching("menuitem", `^Time zone: `))
	h.WaitVisible(Role("dialog", ""))
	h.Axe("the time zone dialog")
	h.Press("Escape")
	h.WaitGone(Role("dialog", ""))
	h.Press("?")
	h.WaitVisible(Dialog("Keyboard shortcuts"))
	h.Axe("the shortcuts dialog")
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestThePhase2ScreensAreAccessible: axe-core finds nothing, in either
// theme, on these screens and the ways to them: the rail open
// over the Overview and pinned; Today; Upcoming; a project's screen and
// its query's popover; a saved filter's screen, and one whose saved text
// the server refuses; the search narrowed to a project; the screens of a
// project and a filter not found; and, on a phone, the header and the
// "Go to" sheet, whole and narrowed to nothing.
func TestThePhase2ScreensAreAccessible(t *testing.T) {
	h := New(t)
	u := h.SignIn("a11y2")
	w := seedScreens(t, h, u)
	broken, err := h.Ops.CreateFilter(context.Background(), u.ID, wire.FilterCreate{Name: "Broken",
		Where: "priority = 1"})
	require.NoError(t, err)
	_, err = h.DB.Owner.Exec(context.Background(),
		`UPDATE gray.filters SET where_clause = 'priority = AND' WHERE id = $1 AND user_id = $2`, broken.ID, u.ID)
	require.NoError(t, err)

	h.Go("/")
	h.WaitVisible(Section("Coming up"))
	h.Hover(RailLink("Today"))
	h.waitRailWidth(railOpen)
	h.WaitVisible(RailLink("This week"))
	h.Axe("the rail open over the Overview")
	h.Click(keepOpen)
	h.WaitState(keepOpen, "pressed", "true")
	h.Hover(Field("Add a task"))
	h.Axe("the rail pinned")
	h.Click(keepOpen)
	h.WaitState(keepOpen, "pressed", "false")

	h.Go("/today")
	h.WaitVisible(Section("Overdue"))
	h.Axe("Today")
	h.Go("/upcoming")
	h.WaitVisible(Row("Dentist"))
	h.Axe("Upcoming")
	h.Go("/projects/" + w.work.ID.String())
	h.WaitVisible(Section("Later"))
	h.Axe("a project's screen")
	h.OpenBeyond()
	h.WaitVisible(Row("Draft the plan"))
	h.Axe("a project's screen, Beyond open")
	h.Click(RoleMatching("button", `^Show the query for Later: `))
	h.WaitVisible(Dialog("Later"))
	h.Axe("a project's section's query")
	h.Press("Escape")
	h.WaitGone(Dialog("Later"))
	h.Go("/filters/" + w.week.ID.String())
	h.WaitVisible(Row("Dentist"))
	h.Axe("a saved filter's screen")
	h.Go("/filters/" + broken.ID.String())
	h.WaitText("This filter doesn't run:")
	h.WaitText("^")
	h.Axe("a saved filter the server refuses")
	h.Go("/search?q=e&project=" + w.work.ID.String())
	h.WaitText("In Work")
	h.WaitVisible(Row("Review the numbers"))
	h.Axe("the search narrowed to a project")
	h.Go("/projects/" + uuid.NewString())
	h.WaitVisible(ScreenHeading("Project not found"))
	h.Axe("a project not found")
	h.Go("/filters/" + uuid.NewString())
	h.WaitVisible(ScreenHeading("Saved filter not found"))
	h.Axe("a saved filter not found")

	h.Phone()
	h.Go("/projects/" + w.work.ID.String())
	h.WaitVisible(Section("Later"))
	h.Axe("a project's screen on a phone")
	h.Click(Button("Go to: Work"))
	h.WaitVisible(Dialog("Go to"))
	h.WaitVisible(Link("This week").Within(Dialog("Go to")))
	h.Axe("the phone's Go to")
	h.Type(Field("Find a view, project or filter"), "zz")
	h.WaitText("Nothing matches “zz”.")
	h.Axe("the phone's Go to, nothing matching")
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestManagingIsAccessible: axe-core finds nothing, in either theme, on
// Manage with a project's menu open, a rename open, and each question; a
// project's ⋮ on its own screen and its rename; a saved filter's editor
// with a refused clause; the search's "Save as filter…" form; and, on a
// phone, Manage and a project's actions sheet.
func TestManagingIsAccessible(t *testing.T) {
	h := New(t)
	u := h.SignIn("a11ymanage")
	work := h.CreateProject(u, "Work")
	h.CreateLabel(u, work.ID, "finance")
	h.CreateTask(u, wire.TaskCreate{Title: "Draft the plan", ProjectID: &work.ID})
	f, err := h.Ops.CreateFilter(context.Background(), u.ID, wire.FilterCreate{Name: "Urgent", Where: "priority = 1"})
	require.NoError(t, err)

	h.Go("/manage")
	h.WaitVisible(Link("Urgent").Within(Section("Saved filters")))
	h.WaitVisible(Button("finance").Within(Role("group", "Work")))
	h.Axe("Manage")
	h.Click(Button("Actions for the project “Work”"))
	h.WaitVisible(Menu("Actions for the project “Work”"))
	h.Axe("Manage, a project's menu")
	h.Click(MenuItem("Rename…"))
	h.WaitVisible(Field("Project name"))
	h.Axe("Manage, a project's rename")
	h.Press("Escape")
	h.WaitGone(Field("Project name"))
	for _, q := range []struct{ menu, item, question string }{
		{"Actions for the project “Work”", "Delete project…", "Delete the project “Work”?"},
		{"Actions for the label “finance”", "Delete label…", "Delete the label “finance” in Work?"},
		{"Actions for the filter “Urgent”", "Delete filter…", "Delete the filter “Urgent”?"},
	} {
		if strings.Contains(q.menu, "label") {
			h.Click(Button("finance").Within(Role("group", "Work")))
		} else {
			h.Click(Button(q.menu))
		}
		h.Click(MenuItem(q.item))
		h.WaitVisible(Dialog(q.question))
		h.Axe("Manage, " + q.question)
		h.Click(Button("Cancel").Within(Dialog(q.question)))
		h.WaitGone(Dialog(q.question))
	}
	h.Click(Button("New filter"))
	h.Type(Field("Name of the new filter"), "Broken")
	h.Type(Field("WHERE clause"), "priority =")
	h.WaitVisible(Role("alert", ""))
	h.waitUntil("the caret under the mistake", func(ctx context.Context) (bool, error) { return h.pageHas(ctx, "^") })
	h.Axe("Manage, a new filter's refused clause")
	h.Press("Escape")

	h.Go("/projects/" + work.ID.String())
	h.WaitVisible(Beyond)
	h.Click(Button("Actions for the project “Work”"))
	h.WaitVisible(Menu("Actions for the project “Work”"))
	h.Axe("a project's ⋮ on its screen")
	h.Click(MenuItem("Rename…"))
	h.WaitVisible(Field("Project name"))
	h.Axe("a project's rename on its screen")
	h.Press("Escape")

	h.Go("/filters/" + f.ID.String())
	h.WaitVisible(Button("Edit filter"))
	h.Click(Button("Edit filter"))
	h.SetInputValue(Field("WHERE clause"), "priority =")
	h.WaitVisible(Role("alert", ""))
	h.waitUntil("the caret under the mistake", func(ctx context.Context) (bool, error) { return h.pageHas(ctx, "^") })
	h.Axe("a saved filter's editor with a refused clause")
	h.Click(Button("Cancel"))

	h.Go("/search?where=priority%20%3D%201")
	h.WaitVisible(Button("Save as filter…"))
	h.Click(Button("Save as filter…"))
	h.WaitVisible(Field("Name of the filter"))
	h.Axe("the search's Save as filter… form")

	h.Phone()
	h.Go("/manage")
	h.WaitVisible(Link("Urgent").Within(Section("Saved filters")))
	h.Axe("Manage on a phone")
	h.Click(Button("Actions for the project “Work”"))
	h.WaitVisible(Dialog("Actions for the project “Work”"))
	h.Axe("a project's actions sheet on a phone")
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}
