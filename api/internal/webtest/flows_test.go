package webtest

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/chromedp"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/auth/idptest"
	"github.com/eswan18/gray/api/wire"
)

// The screen flows of the plan's Task 18 (docs/superpowers/plans/
// 2026-12-03-web.md), written out as far as the plan and the design fix
// them, against the screens as built. They find every element by role and
// accessible name: the names the design and the plan give (the quick
// add's "Add a task", a row's `Complete “<title>”`), and, where those leave
// a name open, the ones this suite proposed, marked "proposed" below,
// which the screens use.

// The four sections' rules as the home shows them (web design 5; Task 2's
// store.HomeSections).
var sectionRules = map[string]string{
	"Overdue":   "is_overdue AND completed_at IS NULL",
	"Today":     "due_date = CURRENT_DATE AND NOT is_overdue AND completed_at IS NULL",
	"Ready":     "is_ready AND completed_at IS NULL AND (due_date IS NULL OR due_date > CURRENT_DATE + 7)",
	"Coming up": "due_date BETWEEN CURRENT_DATE + 1 AND CURRENT_DATE + 7 AND completed_at IS NULL",
}

// Section is the home's section named name: a region named by its heading,
// ignoring case (the headings are styled in capitals).
func Section(name string) El {
	return El{roles: []string{"region"}, re: regexp.MustCompile(`(?i)^` + regexp.QuoteMeta(name) + `$`),
		desc: fmt.Sprintf("the section %q", name)}
}

// ValueButton is a panel field's value, a button named "<label>: <value>,
// change" (Task 11's field-row), whatever its value.
func ValueButton(label string) El {
	return RoleMatching("button", `^`+regexp.QuoteMeta(label)+`: .*, change$`)
}

// addDays is d moved n days.
func addDays(t *testing.T, d wire.Date, n int) wire.Date {
	t.Helper()
	return date(t, d.Time().AddDate(0, 0, n).Format(time.DateOnly))
}

// dayLabel is how the app writes a date of this year: "Fri 27 Nov" (Task
// 8's formatDate and formatDay, en-GB).
func dayLabel(d wire.Date) string { return d.Time().Format("Mon 2 Jan") }

// thirtyFirstAfter is the first 31st of a month after d.
func thirtyFirstAfter(t *testing.T, d wire.Date) wire.Date {
	t.Helper()
	for day := d.Time().AddDate(0, 0, 1); ; day = day.AddDate(0, 0, 1) {
		if day.Day() == 31 {
			return date(t, day.Format(time.DateOnly))
		}
	}
}

// taskID is the id of u's one live task titled title.
func (h *Harness) taskID(u *User, title string) uuid.UUID {
	h.T.Helper()
	var id uuid.UUID
	err := h.DB.Owner.QueryRow(context.Background(), `SELECT t.id FROM gray.tasks t
		JOIN gray.project_members pm ON pm.project_id = t.project_id
		WHERE pm.user_id = $1 AND t.title = $2 AND t.deleted_at IS NULL`, u.ID, title).Scan(&id)
	if err != nil {
		h.T.Fatalf("webtest: %s's task %q: %v", u.Username, title, err)
	}
	return id
}

// deleted reports whether u's task id has been deleted.
func (h *Harness) deleted(u *User, id uuid.UUID) bool {
	h.T.Helper()
	var gone bool
	err := h.DB.Owner.QueryRow(context.Background(), `SELECT t.deleted_at IS NOT NULL FROM gray.tasks t
		JOIN gray.project_members pm ON pm.project_id = t.project_id
		WHERE pm.user_id = $1 AND t.id = $2`, u.ID, id).Scan(&gone)
	if err != nil {
		h.T.Fatalf("webtest: %s's task %s: %v", u.Username, id, err)
	}
	return gone
}

// comments are the bodies of the live comments on u's task id, oldest
// first.
func (h *Harness) comments(u *User, id uuid.UUID) []string {
	h.T.Helper()
	h.Task(u, id) // it is u's
	rows, err := h.DB.Owner.Query(context.Background(),
		`SELECT body FROM gray.comments WHERE task_id = $1 AND deleted_at IS NULL ORDER BY created_at, id`, id)
	if err != nil {
		h.T.Fatalf("webtest: the comments on %s: %v", id, err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var b string
		if err := rows.Scan(&b); err != nil {
			h.T.Fatalf("webtest: %v", err)
		}
		out = append(out, b)
	}
	return out
}

// TestSignInAddAndSee: the sign-in screen; its button signs in through the
// server and identity and comes back to the home, which for a new account
// is the quick add and one line of help; a task added there appears under
// Ready, its title a link to its full id; the rules are shown under each
// heading.
func TestSignInAddAndSee(t *testing.T) {
	h := New(t)
	h.Go("/")
	h.WaitText("Sign in to see your tasks.")
	u := h.SignInThroughTheApp("adder")
	h.WaitURL("/")
	h.WaitVisible(Heading("Home")) // visually hidden, for screen readers
	h.WaitText("Nothing yet. Add a task above: tasks with a date appear under Today and Coming up, the rest under Ready.")
	assert.Zero(t, h.Count(Section("Ready")), "a new account sees the help line in place of the sections")

	h.Type(Field("Add a task"), "Buy milk")
	h.Press("Enter")
	h.WaitText("Added “Buy milk”")
	h.WaitVisible(Row("Buy milk").Within(Section("Ready")))
	assert.Empty(t, h.Value(Field("Add a task")), "the field clears once the task is added")

	id := h.taskID(u, "Buy milk")
	task := h.Task(u, id)
	assert.Equal(t, h.Me(u).PersonalProjectID, task.ProjectID, "quick add's project is the personal one (web design 5)")
	assert.Nil(t, task.DueDate)
	assert.Equal(t, "/task/"+id.String(), h.Attr(Link("Buy milk"), "href"), "the title links to the task's full id")

	for _, name := range []string{"Today", "Ready", "Coming up"} {
		h.WaitVisible(Section(name))
		assert.Contains(t, h.Text(Section(name)), sectionRules[name], "the %s section shows its rule", name)
	}
	assert.Zero(t, h.Count(Section("Overdue")), "an empty Overdue is not shown")
	h.WaitText("Nothing due today.")
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestCompleteAndUndo: ticking a row checks it at once; Undo reopens it and
// the database agrees; ticked again and left, the row goes when the undo
// window closes and the task is completed; a daily task ticked moves to its
// next date and stays.
func TestCompleteAndUndo(t *testing.T) {
	h := New(t)
	u := h.SignIn("completer")
	today := h.Me(u).Today
	water := h.CreateTask(u, wire.TaskCreate{Title: "Water plants", DueDate: &today})
	h.Go("/")
	h.WaitVisible(Row("Water plants").Within(Section("Today")))

	box := Checkbox("Complete “Water plants”")
	assert.Equal(t, "false", h.State(box)["checked"])
	h.Click(box)
	h.WaitState(box, "checked", "true")
	h.WaitText("Completed “Water plants”")
	h.Click(Button("Undo"))
	h.WaitText("Reopened “Water plants”")
	h.WaitState(box, "checked", "false")
	assert.Nil(t, h.Task(u, water.ID).CompletedAt, "undo reopened it")

	h.Click(box)
	h.WaitText("Completed “Water plants”")
	h.WaitGone(Row("Water plants")) // when the window closes, the home is refetched
	assert.NotNil(t, h.Task(u, water.ID).CompletedAt)

	rent := h.CreateTask(u, wire.TaskCreate{Title: "Pay rent", DueDate: &today, RRule: ptr("FREQ=DAILY"),
		RepeatMode: ptr("schedule")})
	h.Go("/")
	h.Click(Checkbox("Complete “Pay rent”"))
	next := addDays(t, today, 1)
	h.WaitText(dayLabel(next))
	assert.Contains(t, h.Text(Row("Pay rent")), dayLabel(next), "the row shows its next date")
	after := h.Task(u, rent.ID)
	require.NotNil(t, after.DueDate)
	assert.Equal(t, next, *after.DueDate)
	assert.Nil(t, after.CompletedAt, "a repeating task stays open")
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestEditEveryField: in the panel of a task in Home, each field is edited
// as a person would, and after each the page is reloaded and shows the
// value kept, and the database agrees: the title, a description with a
// link, the due date and time, the ready date, the priority, a label, a
// monthly repeat on the 31st (which warns), and a move to Work, which says
// first that the label goes.
func TestEditEveryField(t *testing.T) {
	h := New(t)
	u := h.SignIn("editor")
	me := h.Me(u)
	home := h.CreateProject(u, "Home")
	work := h.CreateProject(u, "Work")
	h.CreateLabel(u, home.ID, "health")
	h.CreateLabel(u, home.ID, "phone")
	task := h.CreateTask(u, wire.TaskCreate{Title: "Fix the gate", ProjectID: &home.ID})
	h.Go("/task/" + task.ID.String())
	h.WaitVisible(Panel("Fix the gate"))
	h.WaitFocus(Heading("Fix the gate"))

	// kept waits until the server holds the edit (the screen shows it
	// before the server answers, and a reload would cancel a request still
	// on its way), then reloads the page, sees the panel again, and returns
	// the task as the server has it.
	kept := func(title string, holds func(wire.Task) bool) wire.Task {
		t.Helper()
		h.waitUntil("the server to hold the edit", func(context.Context) (bool, error) {
			return holds(h.Task(u, task.ID)), nil
		})
		h.Reload()
		h.WaitVisible(Panel(title))
		return h.Task(u, task.ID)
	}

	// The title (proposed: the heading's edit button "Title: <title>,
	// change", and the input labelled "Title").
	h.Click(ValueButton("Title"))
	h.SetInputValue(Field("Title"), "Fix the side gate")
	h.Press("Enter")
	h.WaitVisible(Panel("Fix the side gate"))
	assert.Equal(t, "Fix the side gate", kept("Fix the side gate", func(x wire.Task) bool { return x.Title == "Fix the side gate" }).Title)
	panel := Panel("Fix the side gate")

	// The description, with a link that opens in a new tab.
	h.Click(Button("Add a description"))
	h.Type(Field("Description"), "See https://example.com/gate for the part.")
	h.Press("Enter", chromedp.ModifierCtrl)
	link := Link("https://example.com/gate").Within(panel)
	h.WaitVisible(link)
	assert.Equal(t, "_blank", h.Attr(link, "target"))
	assert.Equal(t, "noopener noreferrer nofollow", h.Attr(link, "rel"))
	got := kept("Fix the side gate", func(x wire.Task) bool { return x.Description != nil })
	require.NotNil(t, got.Description)
	assert.Equal(t, "See https://example.com/gate for the part.", *got.Description)
	h.WaitVisible(link)

	// The due date and time (proposed: the inputs "Due date" and "Due
	// time"; Enter saves, as in every field).
	due := thirtyFirstAfter(t, me.Today)
	h.Click(ValueButton("Due"))
	h.SetInputValue(Field("Due date"), due.String())
	h.SetInputValue(Field("Due time"), "14:30")
	h.Press("Enter")
	h.WaitVisible(RoleMatching("button", `^Due: .*\b31\b.*, change$`))
	got = kept("Fix the side gate", func(x wire.Task) bool { return x.DueDate != nil && x.DueTime != nil })
	require.NotNil(t, got.DueDate)
	require.NotNil(t, got.DueTime)
	assert.Equal(t, due, *got.DueDate)
	assert.Equal(t, "14:30", got.DueTime.String())

	// The ready date of a one-off (proposed: the input "Ready date").
	ready := addDays(t, due, -3)
	h.Click(ValueButton("Ready"))
	h.SetInputValue(Field("Ready date"), ready.String())
	h.Press("Enter")
	got = kept("Fix the side gate", func(x wire.Task) bool { return x.ReadyDate != nil })
	require.NotNil(t, got.ReadyDate)
	assert.Equal(t, ready, *got.ReadyDate)

	// The priority.
	h.Click(ValueButton("Priority"))
	h.Choose(Field("Priority"), "P2")
	h.WaitVisible(RoleMatching("button", `^Priority: P2, change$`))
	assert.Equal(t, 2, kept("Fix the side gate", func(x wire.Task) bool { return x.Priority == 2 }).Priority)

	// A label, from the project's own.
	h.Click(Button("Change labels"))
	h.Click(Checkbox("health"))
	h.Press("Escape")
	assert.Equal(t, []string{"health"}, kept("Fix the side gate", func(x wire.Task) bool { return len(x.Labels) > 0 }).Labels)
	assert.Contains(t, h.Text(panel), "health")

	// Monthly, on the 31st: the warning, then saved; a one-off's ready date
	// goes when it starts to repeat.
	h.Click(ValueButton("Repeats"))
	h.Choose(Field("Repeats"), "Every month")
	// The CLI's warning, in the web app's words (repeat-cases.gen.json holds
	// the two to the same cases), which names the first month it skips.
	h.WaitText("This task repeats on the 31st, so it skips the months that have no 31st (the first is ")
	h.WaitText("). Choose “Last day of the month” to repeat on every month's last day instead.")
	h.Click(Button("Save"))
	got = kept("Fix the side gate", func(x wire.Task) bool { return x.RRule != nil })
	require.NotNil(t, got.RRule)
	assert.Equal(t, "FREQ=MONTHLY", *got.RRule)
	require.NotNil(t, got.RepeatMode)
	assert.Equal(t, me.NewTaskRepeatMode, *got.RepeatMode)
	assert.Nil(t, got.ReadyDate)

	// A move to Work: the dialog names the label it removes.
	h.Click(ValueButton("Project"))
	h.Choose(Field("Project"), "Work")
	dialog := Dialog("Move to Work?")
	h.WaitVisible(dialog)
	h.WaitText("Its labels (health) will be removed, since labels belong to a project.")
	h.WaitFocus(Button("Cancel").Within(dialog))
	h.Click(Button("Move").Within(dialog))
	h.WaitText("Moved to Work")
	h.WaitText("Removed labels: health")
	got = kept("Fix the side gate", func(x wire.Task) bool { return x.ProjectID == work.ID })
	assert.Equal(t, work.ID, got.ProjectID)
	assert.Empty(t, got.Labels)
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestSkipReopenAndDelete: "Skip this one" moves a daily task to its next
// date and says so; Reopen reopens a completed one-off; Delete asks first,
// with Cancel focused, keeps the task on Cancel, and deletes it on Delete,
// going home and saying so.
func TestSkipReopenAndDelete(t *testing.T) {
	h := New(t)
	u := h.SignIn("skipper")
	today := h.Me(u).Today
	daily := h.CreateTask(u, wire.TaskCreate{Title: "Stretch", DueDate: &today, RRule: ptr("FREQ=DAILY"),
		RepeatMode: ptr("schedule")})
	h.Go("/task/" + daily.ID.String())
	h.WaitVisible(Panel("Stretch"))
	h.Click(Button("Skip this one"))
	next := addDays(t, today, 1)
	h.WaitText("Skipped to " + dayLabel(next))
	got := h.Task(u, daily.ID)
	require.NotNil(t, got.DueDate)
	assert.Equal(t, next, *got.DueDate)
	assert.Nil(t, got.CompletedAt)

	done := h.CreateTask(u, wire.TaskCreate{Title: "Return the book", CompletedAt: ptr(time.Now().UTC().Truncate(time.Second))})
	h.Go("/task/" + done.ID.String())
	h.WaitVisible(Panel("Return the book"))
	assert.Zero(t, h.Count(Button("Skip this one")), "a one-off has no Skip")
	h.Click(Button("Reopen"))
	h.WaitGone(Button("Reopen"))
	assert.Nil(t, h.Task(u, done.ID).CompletedAt)

	h.Click(Button("Delete"))
	dialog := Dialog("Delete this task?")
	h.WaitVisible(dialog)
	h.WaitText("“Return the book” will be deleted.")
	h.WaitFocus(Button("Cancel").Within(dialog))
	h.Click(Button("Cancel").Within(dialog))
	h.WaitGone(dialog)
	assert.False(t, h.deleted(u, done.ID), "Cancel keeps it")

	h.Click(Button("Delete"))
	h.WaitVisible(dialog)
	h.Click(Button("Delete").Within(dialog))
	h.WaitURL("/")
	h.WaitText("Deleted “Return the book”")
	assert.True(t, h.deleted(u, done.ID))
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestComments: two comments added, the second over two lines (Shift+Enter
// starts a line, Enter sends); both shown under "You · <time>" with the
// break kept; a body that looks like HTML is shown as written.
func TestComments(t *testing.T) {
	h := New(t)
	u := h.SignIn("commenter")
	task := h.CreateTask(u, wire.TaskCreate{Title: "Plan the trip"})
	h.Go("/task/" + task.ID.String())
	panel := Panel("Plan the trip")
	h.WaitVisible(panel)
	h.WaitVisible(Heading("Comments").Within(panel))
	h.WaitText("No comments yet.")

	field := Field("Add a comment")
	h.Type(field, "first")
	h.Press("Enter")
	h.WaitText("first")
	h.Type(field, "second")
	h.Press("Enter", chromedp.ModifierShift)
	h.Type(field, "line")
	h.Press("Enter")
	h.WaitText("second\nline")
	h.Type(field, "<b>x</b>")
	h.Press("Enter")
	h.WaitText("<b>x</b>")
	assert.Empty(t, h.Value(field), "the field clears once a comment is added")

	assert.Regexp(t, `You · [A-Z][a-z]{2} \d{1,2} [A-Z][a-z]{2}, \d{2}:\d{2}`, h.Text(panel))
	var bold int
	h.Eval(`document.querySelectorAll("aside b").length`, &bold)
	assert.Zero(t, bold, "a comment's text became HTML")
	assert.Equal(t, []string{"first", "second\nline", "<b>x</b>"}, h.comments(u, task.ID))
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestSearchBothWays: a title search for "%" finds the one title holding
// it (the server escapes it); a clause the server refuses shows its
// message with a caret; a clause it accepts lists; and a section's "Show
// all" opens the search with that section's rule and lists every task it
// holds.
func TestSearchBothWays(t *testing.T) {
	h := New(t)
	u := h.SignIn("searcher")
	h.CreateTask(u, wire.TaskCreate{Title: "100% done"})
	h.CreateTask(u, wire.TaskCreate{Title: "abc"})

	h.Go("/search")
	h.WaitVisible(Heading("Search"))
	h.Type(Field("Search titles"), "%")
	h.WaitVisible(Row("100% done"))
	h.WaitGone(Row("abc"))
	h.WaitAt("/search", map[string]string{"q": "%"})

	h.SetInputValue(Field("Search titles"), "")
	h.Type(Field("Search titles"), "WHERE priority = 1 AND")
	h.WaitVisible(Field("WHERE clause"))
	h.Click(Button("Run"))
	h.WaitVisible(Role("alert", ""))
	assert.Contains(t, h.Text(Role("alert", "")), "^", "the error points at the mistake")

	h.SetInputValue(Field("WHERE clause"), "is_ready")
	h.Click(Button("Run"))
	h.WaitVisible(Row("100% done"))
	h.WaitVisible(Row("abc"))
	h.WaitAt("/search", map[string]string{"where": "is_ready"})

	for i := range 51 {
		h.CreateTask(u, wire.TaskCreate{Title: fmt.Sprintf("Ready %02d", i)})
	}
	h.Go("/")
	h.Click(Link("Show all 53").Within(Section("Ready")))
	h.WaitAt("/search", map[string]string{"where": sectionRules["Ready"]})
	assert.Equal(t, sectionRules["Ready"], h.Value(Field("WHERE clause")))
	h.WaitText("53 tasks")
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestExpiredSessionKeepsTheDraft: with the session gone, adding a task
// shows the sign-in screen; signing in again comes back to the home with
// what was typed still in the field, and nothing was added.
func TestExpiredSessionKeepsTheDraft(t *testing.T) {
	h := New(t)
	u := h.SignIn("drafter")
	h.Go("/")
	h.WaitVisible(Field("Add a task"))
	h.ClearCookies()
	h.Type(Field("Add a task"), "Draft text")
	h.Press("Enter")
	h.WaitText("Sign in to see your tasks.")
	h.ClickToSignIn(Button("Sign in"), u.Sub, u.Username)
	h.WaitVisible(Field("Add a task"))
	assert.Equal(t, "Draft text", h.Value(Field("Add a task")), "the draft survived the sign-in")
	var n int
	require.NoError(t, h.DB.Owner.QueryRow(context.Background(),
		`SELECT count(*) FROM gray.tasks WHERE created_by = $1 AND title = 'Draft text'`, u.ID).Scan(&n))
	assert.Zero(t, n, "nothing was added while signed out")
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestSignInRefused: someone not on the allowlist signs in and comes back
// to /?error=not_invited, which says so, offers another account, and the
// server made them no account.
func TestSignInRefused(t *testing.T) {
	h := New(t, AllowOnly(idptest.NewSub()))
	h.Go("/")
	stranger := idptest.NewSub()
	h.ClickToSignIn(Button("Sign in"), stranger, "stranger")
	// The server sends the browser back to /?error=not_invited; the app
	// shows the refusal and then takes the error out of the address (Task
	// 15), so the address is checked in the documents the tab loaded.
	h.WaitVisible(Heading("This account isn't invited"))
	h.WaitURL("/")
	var refusedAt []string
	for _, d := range h.Documents() {
		if strings.HasSuffix(d.URL, "/?error=not_invited") {
			refusedAt = append(refusedAt, d.URL)
		}
	}
	assert.Equal(t, []string{h.URL + "/?error=not_invited"}, refusedAt, "sign-in came back to /?error=not_invited")
	h.WaitText("Gray is invite-only, and the account you signed in with isn't on the list.")
	h.WaitVisible(Button("Sign in with another account"))
	var n int
	require.NoError(t, h.DB.Owner.QueryRow(context.Background(),
		`SELECT count(*) FROM gray.users WHERE idp_user_id = $1`, stranger).Scan(&n))
	assert.Zero(t, n)
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestTheScreensTalkOnlyToTheirServer: through a sign-in from the app, the
// home, a panel and a search, every request went to the server's own
// origin (the sign-in's navigations aside), none carried Authorization,
// every write carried Content-Type: application/json (the cross-site rule)
// and came from the same origin, at most three API requests were ever in
// flight (the client's cap), and the page holds no readable cookie.
func TestTheScreensTalkOnlyToTheirServer(t *testing.T) {
	h := New(t)
	h.Go("/")
	u := h.SignInThroughTheApp("origins")
	task := h.CreateTask(u, wire.TaskCreate{Title: "Look around"})
	// Each page opened anew is a client with a cap of its own: the page
	// before it is let finish first, so that the most in flight is one
	// page's.
	h.WaitAPIIdle()
	h.Go("/")
	h.WaitVisible(Row("Look around"))
	h.Click(Link("Look around"))
	h.WaitVisible(Panel("Look around"))
	// The panel's checkbox: the row beside it has one of the same name.
	h.Click(Checkbox("Complete “Look around”").Within(Panel("Look around")))
	h.WaitText("Completed “Look around”")
	// The toast shows at the press; leaving the page before the server has
	// answered would take the completion away with it.
	h.waitUntil("the server to hold the completion", func(context.Context) (bool, error) {
		return h.Task(u, task.ID).CompletedAt != nil, nil
	})
	h.WaitAPIIdle()
	h.Go("/search?q=look")
	h.WaitVisible(Row("Look around"))

	idp := origin(h.IDP.URL())
	for _, r := range h.Requests() {
		if o := origin(r.URL); o != h.URL && !(r.SigningIn && o == idp && r.Type == network.ResourceTypeDocument) {
			t.Errorf("the page requested %s (%s %s), which is not its own server", r.URL, r.Method, r.Type)
		}
	}
	for _, s := range h.Served() {
		assert.False(t, s.Authorization, "%s %s carried an Authorization header", s.Method, s.Path)
		if strings.HasPrefix(s.Path, "/api/") && s.Method != "GET" {
			assert.Equal(t, "application/json", s.ContentType, "%s %s", s.Method, s.Path)
			assert.Equal(t, "same-origin", s.SecFetchSite, "%s %s", s.Method, s.Path)
		}
	}
	assert.LessOrEqual(t, h.MaxAPIInFlight(), 3, "the app keeps at most three requests in flight")
	assert.NotNil(t, h.Task(u, task.ID).CompletedAt)
	var cookie string
	h.Eval(`document.cookie`, &cookie)
	assert.Empty(t, cookie)
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}
