package webtest

import (
	"regexp"
	"testing"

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
	for _, s := range []string{"Overdue", "Today", "Ready", "Coming up"} {
		h.WaitVisible(Section(s))
	}
	h.Click(RoleMatching("button", `^`+regexp.QuoteMeta(dayLabel(soon))+`\b`).Within(Section("Coming up")))
	h.WaitVisible(Row("Soon"))
	h.Axe("the home")
	// A section's rule, opened whole.
	h.Click(RoleMatching("button", `^Show the SQL for Today: `))
	h.WaitVisible(Dialog("Today"))
	h.Axe("a section's SQL")
	h.Press("Escape")
	h.WaitGone(Dialog("Today"))
	h.WaitFocus(RoleMatching("button", `^Show the SQL for Today: `))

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
