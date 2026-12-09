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

// The screen flows, against the screens as built. They find every element
// by role and accessible name (docs/web-accessible-names.md): the names
// the app fixes (the quick add's "Add a task", a row's `Complete
// “<title>”`), and the ones this suite proposed, marked "proposed" below,
// which the screens use.

// The four sections' rules as the home shows them (store.HomeSections),
// by their names: Beyond is drawn as Coming up's last group.
var sectionRules = map[string]string{
	"Overdue":   "due_date < CURRENT_DATE AND completed_at IS NULL",
	"Today":     "due_date = CURRENT_DATE AND completed_at IS NULL",
	"Coming up": "due_date BETWEEN CURRENT_DATE + 1 AND CURRENT_DATE + 7 AND completed_at IS NULL",
	"Beyond":    "is_ready AND completed_at IS NULL AND (due_date IS NULL OR due_date > CURRENT_DATE + 7)",
}

// Section is the home's section named name: a region named by its heading,
// ignoring case (the headings are styled in capitals).
func Section(name string) El {
	return El{roles: []string{"region"}, re: regexp.MustCompile(`(?i)^` + regexp.QuoteMeta(name) + `$`),
		desc: fmt.Sprintf("the section %q", name)}
}

// Beyond is the screen's Beyond (the Overview's, a project's): the last
// group of Coming up, a toggle named by its name and its count ("Beyond, 3
// tasks"), closed until opened.
var Beyond = RoleMatching("button", `^Beyond, \d+ tasks?$`).Within(Section("Coming up"))

// OpenBeyond opens the screen's Beyond, unless it is open, so that its
// rows can be found; they are then within Coming up.
func (tab *Tab) OpenBeyond() {
	tab.t.Helper()
	tab.WaitVisible(Beyond)
	if tab.State(Beyond)["expanded"] != "true" {
		tab.Click(Beyond)
		tab.WaitState(Beyond, "expanded", "true")
	}
}

// ValueButton is a panel field's value, a button named "<label>: <value>,
// change" (field-row.tsx), whatever its value.
func ValueButton(label string) El {
	return RoleMatching("button", `^`+regexp.QuoteMeta(label)+`: .*, change$`)
}

// addDays is d moved n days.
func addDays(t *testing.T, d wire.Date, n int) wire.Date {
	t.Helper()
	return date(t, d.Time().AddDate(0, 0, n).Format(time.DateOnly))
}

// Day is a day of a picker's calendar, a button named by its whole date,
// "Tuesday 15 December 2026" (lib/calendar.ts's dayName, en-GB).
func Day(d wire.Date) El { return Button(d.Time().Format("Monday 2 January 2006")) }

// ListOption is one of a picker's list's choices, by its words.
func ListOption(name string) El { return Role("option", name) }

// LabelsValue is the Labels row's value, which opens its picker: "Add a
// label" for a task with none, else "Labels: <names>, change".
func LabelsValue() El { return RoleMatching("button", `^(Add a label|Labels: .*, change)$`) }

// ChooseDay turns the open picker's calendar to d's month by its buttons,
// "Previous month" and "Next month", and chooses d.
func (tab *Tab) ChooseDay(d wire.Date) {
	tab.t.Helper()
	day := Day(d)
	for range 12 * 20 {
		if tab.Count(day) > 0 {
			tab.Click(day)
			return
		}
		grid := tab.one(RoleMatching("grid", `, [A-Z][a-z]+ [0-9]{4}$`))
		shown, err := time.Parse("January 2006", grid.name[strings.LastIndex(grid.name, ", ")+2:])
		if err != nil {
			tab.fail("webtest: the calendar %q names no month: %v", grid.name, err)
		}
		turn := Button("Next month")
		if d.Time().Before(shown) {
			turn = Button("Previous month")
		}
		tab.Click(turn)
		tab.WaitGone(Role("grid", grid.name))
	}
	tab.fail("webtest: the calendar never showed %s", d)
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
// is the quick add and the welcome (welcome_test.go); a task added there,
// undated, is counted in Beyond, closed at the end of Coming up, and opened
// shows it, its title a link to its full id; each section's query is behind
// the icon on its heading's line, Beyond's on its toggle's row, and no line
// of SQL shows.
func TestSignInAddAndSee(t *testing.T) {
	h := New(t)
	h.Go("/")
	h.WaitText("Sign in to see your tasks.")
	u := h.SignInThroughTheApp("adder")
	h.WaitURL("/")
	h.WaitVisible(Heading("Overview")) // visually hidden, for screen readers
	h.WaitVisible(Heading("Welcome to Gray Tasks!"))
	assert.Zero(t, h.Count(Section("Coming up")), "a new account sees the welcome in place of the sections")

	h.Type(Field("Add a task"), "Buy milk")
	h.Press("Enter")
	h.WaitText("Added “Buy milk”")
	// Not empty: Today's line, the week's, and Beyond's count.
	h.WaitVisible(Button("Beyond, 1 task").Within(Section("Coming up")))
	assert.Equal(t, "false", h.State(Beyond)["expanded"], "Beyond is closed until opened")
	assert.Contains(t, h.Text(Section("Coming up")), "Nothing due in the next seven days.")
	assert.Zero(t, h.Count(Row("Buy milk")), "a closed Beyond shows no row")
	h.OpenBeyond()
	h.WaitVisible(Row("Buy milk").Within(Section("Coming up")))
	assert.Empty(t, h.Value(Field("Add a task")), "the field clears once the task is added")

	id := h.taskID(u, "Buy milk")
	task := h.Task(u, id)
	assert.Equal(t, h.Me(u).PersonalProjectID, task.ProjectID, "quick add's project is the personal one")
	assert.Nil(t, task.DueDate)
	assert.Equal(t, "/task/"+id.String(), h.Attr(Link("Buy milk"), "href"), "the title links to the task's full id")

	for _, name := range []string{"Today", "Coming up"} {
		h.WaitVisible(Button("Show the query for " + name + ": " + sectionRules[name]).Within(Section(name)))
		assert.NotContains(t, h.Text(Section(name)), sectionRules[name], "the %s section shows no line of SQL", name)
	}
	assert.Zero(t, h.Count(Section("Beyond")), "Beyond is no section of its own: it is Coming up's last group")
	h.WaitVisible(Button("Show the query for Beyond: " + sectionRules["Beyond"]).Within(Section("Coming up")))
	assert.Zero(t, h.Count(Section("Overdue")), "an empty Overdue is not shown")
	h.WaitText("Nothing due today.")
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestQuickAddDetails: quick add's details show under the title once it
// holds a word, the next stop after it, both ways, their focus the
// frame's; markdown typed there, Shift+Enter between its lines, is the
// new task's description, sent by Enter, after which the title has focus
// again and the details are gone; opened, the task shows it rendered:
// its heading at the level of the panel's sections, its link, its list,
// its strong words as words and raw HTML as text, and passes axe. Its row
// on desktop shows the start of it after the title, as plain text, which
// the title's link reads as its description, without cutting the title or
// growing the row; on a phone the row shows a mark named "Has a
// description" in its place.
func TestQuickAddDetails(t *testing.T) {
	h := New(t)
	u := h.SignIn("detailer")
	h.Go("/")
	quickAdd, details := Field("Add a task"), Field("Details")
	h.WaitVisible(quickAdd)
	assert.Zero(t, h.Count(details), "the details wait for a title")
	h.Type(quickAdd, "Renew passport")
	h.WaitVisible(details)
	h.Press("Tab")
	h.WaitFocus(details)
	assert.Equal(t, "frame", h.FocusLook(), "the details' focus is drawn on quick add's frame")
	h.Press("Tab", chromedp.ModifierShift)
	h.WaitFocus(quickAdd)
	h.Press("Tab")
	h.WaitFocus(details)
	lines := []string{"# Before", "Book **photos** at https://photo.test/book", "- the form", "- <b>the fee</b>"}
	for i, line := range lines {
		if i > 0 {
			h.Press("Enter", chromedp.ModifierShift)
		}
		h.Type(details, line)
	}
	assert.Equal(t, strings.Join(lines, "\n"), h.Value(details), "Shift+Enter is a new line")
	h.Press("Enter")
	h.WaitText("Added “Renew passport”")
	h.WaitGone(details)
	h.WaitFocus(quickAdd)
	assert.Empty(t, h.Value(quickAdd), "the field clears once the task is added")

	id := h.taskID(u, "Renew passport")
	task := h.Task(u, id)
	require.NotNil(t, task.Description)
	assert.Equal(t, strings.Join(lines, "\n"), *task.Description)

	h.CreateTask(u, wire.TaskCreate{Title: "Plain task"})
	h.Go("/")
	h.OpenBeyond()
	described, plain := Row("Renew passport").Within(Section("Coming up")), Row("Plain task").Within(Section("Coming up"))
	h.WaitVisible(described)
	h.WaitVisible(plain)
	preview := "Before Book photos at https://photo.test/book the form <b>the fee</b>"
	title := Link("Renew passport").Within(described)
	h.waitUntil("the row's preview of its description", func(context.Context) (bool, error) {
		return h.Description(title) == preview, nil
	})
	assert.Contains(t, h.Text(described), preview, "the preview is on the row's line")
	assert.Empty(t, h.Description(Link("Plain task")), "a row without a description has none")
	assert.NotContains(t, h.Text(plain), "Before")
	var whole bool
	h.measure(title, `function () { return this.scrollWidth <= this.clientWidth; }`, &whole)
	assert.True(t, whole, "the title is never cut for the preview")
	// Within the rows' borders: the first row of a sheet has none on top.
	var heights []float64
	h.Eval(`[...document.querySelectorAll('main li[id^="row-"]')].filter((li) => /^(Renew passport|Plain task)$/.test(li.querySelector("a[href]")?.textContent ?? "")).map((li) => li.clientHeight)`, &heights)
	require.Len(t, heights, 2)
	assert.Equal(t, heights[0], heights[1], "the preview adds no height")
	assert.Zero(t, h.Count(Role("image", "Has a description")), "a desktop row has the preview, not the mark")
	h.WaitSettled()
	h.Axe("a row with its description's start")

	h.Go("/task/" + id.String())
	panel := Panel("Renew passport")
	h.WaitVisible(panel)
	heading := Heading("Before").Within(panel)
	heading.level = 3 // the panel's sections' level, under the title's two
	h.WaitVisible(heading)
	link := Link("https://photo.test/book").Within(panel)
	h.WaitVisible(link)
	assert.Equal(t, "_blank", h.Attr(link, "target"))
	assert.Equal(t, "noopener noreferrer nofollow", h.Attr(link, "rel"))
	text := h.Text(panel)
	assert.Contains(t, text, "Book photos at https://photo.test/book")
	assert.Contains(t, text, "<b>the fee</b>", "raw HTML is shown as its text")
	assert.NotContains(t, text, "**")
	assert.NotContains(t, text, "# Before")
	h.WaitSettled()
	h.Axe("a task's description as markdown")
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()

	h.Phone()
	h.Go("/")
	h.OpenBeyond()
	h.WaitVisible(Role("image", "Has a description").Within(described))
	assert.Zero(t, h.Count(Role("image", "Has a description").Within(plain)), "no mark without a description")
	assert.NotContains(t, h.Text(described), "Book photos", "no preview on a phone")
	h.WaitSettled()
	h.Axe("a phone's row marked as having a description")
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestCompleteAndUndo, under reduced motion as every flow but
// TestCompleteWithMotion: ticking a row checks it at once and completes it;
// Undo reopens it and the database agrees; ticked again, the row goes after
// a moment and the task is completed, and when the undo window closes and
// the home is read again it does not come back; a daily task ticked goes
// as a one-off's row does, never showing its next date under Today, and
// Undo brings it back there on the date it was ticked on, as the database
// has it again; ticked again and left, it is moved to its next date, and
// the home read when the window closes shows it no longer under Today.
func TestCompleteAndUndo(t *testing.T) {
	h := New(t)
	u := h.SignIn("completer")
	today := h.Me(u).Today
	water := h.CreateTask(u, wire.TaskCreate{Title: "Water plants", DueDate: &today})
	stamps := h.CreateTask(u, wire.TaskCreate{Title: "Buy stamps", DueDate: &today})
	h.Go("/")
	h.WaitVisible(Row("Water plants").Within(Section("Today")))

	box := Checkbox("Complete “Water plants”")
	assert.Equal(t, "false", h.State(box)["checked"])
	h.Click(box)
	h.WaitState(box, "checked", "true")
	h.WaitText("Completed “Water plants”")
	h.WaitGone(Row("Water plants"))
	h.Click(Button("Undo"))
	h.WaitText("Reopened “Water plants”")
	h.WaitVisible(Row("Water plants").Within(Section("Today")))
	h.WaitState(box, "checked", "false")
	assert.Nil(t, h.Task(u, water.ID).CompletedAt, "undo reopened it")

	homes := func() int {
		n := 0
		for _, r := range h.Requests() {
			if r.Method == "GET" && strings.Contains(r.URL, "/api/internal/home") {
				n++
			}
		}
		return n
	}
	read := homes()
	h.Click(box)
	h.WaitText("Completed “Water plants”")
	h.WaitGone(Row("Water plants"))
	h.waitUntil("the task to be completed", func(context.Context) (bool, error) {
		return h.Task(u, water.ID).CompletedAt != nil, nil
	})
	// Let go, the window closes and the home is read again: the row stays gone.
	h.WaitGone(Button("Undo"))
	h.waitUntil("the home to be read again", func(context.Context) (bool, error) {
		return homes() > read, nil
	})
	h.waitUntil("the home's read to land", func(ctx context.Context) (bool, error) {
		return chromedp.Run(ctx, chromedp.Evaluate[bool](`!document.querySelector('[aria-busy="true"]')`))
	})
	h.WaitVisible(Row("Buy stamps"))
	assert.Zero(t, h.Count(Row("Water plants")), "the row came back")
	assert.Nil(t, h.Task(u, stamps.ID).CompletedAt)

	rent := h.CreateTask(u, wire.TaskCreate{Title: "Pay rent", DueDate: &today, RRule: ptr("FREQ=DAILY"),
		RepeatMode: ptr("schedule")})
	h.Go("/")
	rentBox := Checkbox("Complete “Pay rent”")
	next := addDays(t, today, 1)
	movedTo := func(date wire.Date) func(context.Context) (bool, error) {
		return func(context.Context) (bool, error) {
			got := h.Task(u, rent.ID)
			return got.DueDate != nil && *got.DueDate == date, nil
		}
	}
	h.Click(rentBox)
	h.WaitText("Completed “Pay rent”")
	h.WaitGone(Row("Pay rent"))
	h.waitUntil("the server to move it to its next date", movedTo(next))
	assert.NotContains(t, h.Text(Section("Today")), "Pay rent", "its next date is never shown under Today")
	h.Click(Button("Undo"))
	h.WaitText("Reopened “Pay rent”")
	h.WaitVisible(Row("Pay rent").Within(Section("Today")))
	h.WaitState(rentBox, "checked", "false")
	assert.NotContains(t, h.Text(Row("Pay rent")), dayLabel(next), "back on the date it was ticked on")
	h.waitUntil("the server to put it back on today", movedTo(today))

	h.WaitGone(Button("Undo"))
	h.Click(rentBox)
	h.WaitText("Completed “Pay rent”")
	h.WaitGone(Row("Pay rent"))
	h.waitUntil("the server to move it to its next date", movedTo(next))
	read = homes()
	h.WaitGone(Button("Undo"))
	h.waitUntil("the home to be read again", func(context.Context) (bool, error) {
		return homes() > read, nil
	})
	h.waitUntil("the home's read to land", func(ctx context.Context) (bool, error) {
		return chromedp.Run(ctx, chromedp.Evaluate[bool](`!document.querySelector('[aria-busy="true"]')`))
	})
	assert.Zero(t, h.Count(Row("Pay rent").Within(Section("Today"))), "no longer due today")
	after := h.Task(u, rent.ID)
	require.NotNil(t, after.DueDate)
	assert.Equal(t, next, *after.DueDate)
	assert.Nil(t, after.CompletedAt, "a repeating task stays open")
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestCompleteWithMotion: in a tab that has not asked for less motion, a
// press of a row's box rings before anything is sent, and a second press
// meanwhile cancels: nothing is completed. Pressed and left, the task is
// completed and its row collapses and goes; Undo brings it back and
// reopens it. Two presses made in one task of the page's are surely inside
// one ring; that the cancelled task was never sent is known once a later
// task, pressed after it, has been completed, its own ring as long.
func TestCompleteWithMotion(t *testing.T) {
	h := New(t)
	m := h.NewTab(Motion)
	u := m.SignIn("mover")
	today := h.Me(u).Today
	water := h.CreateTask(u, wire.TaskCreate{Title: "Water plants", DueDate: &today})
	stamps := h.CreateTask(u, wire.TaskCreate{Title: "Buy stamps", DueDate: &today})
	m.Go("/")
	m.WaitVisible(Row("Water plants").Within(Section("Today")))
	var reduced bool
	m.Eval(`matchMedia("(prefers-reduced-motion: reduce)").matches`, &reduced)
	require.False(t, reduced, "the tab moves")

	m.Eval(`(() => {
		const box = [...document.querySelectorAll('[role="checkbox"]')]
			.find((b) => b.getAttribute("aria-label") === "Complete “Water plants”");
		box.click();
		box.click();
	})()`, nil)
	m.Click(Checkbox("Complete “Buy stamps”"))
	m.WaitText("Completed “Buy stamps”")
	m.WaitGone(Row("Buy stamps"))
	m.waitUntil("Buy stamps to be completed", func(context.Context) (bool, error) {
		return h.Task(u, stamps.ID).CompletedAt != nil, nil
	})
	assert.Nil(t, h.Task(u, water.ID).CompletedAt, "the cancelled ring sent nothing")
	assert.Equal(t, "false", m.State(Checkbox("Complete “Water plants”"))["checked"])
	assert.NotContains(t, m.Text(notifications), "Water plants")

	m.Click(Button("Undo"))
	m.WaitText("Reopened “Buy stamps”")
	m.WaitVisible(Row("Buy stamps").Within(Section("Today")))
	m.WaitState(Checkbox("Complete “Buy stamps”"), "checked", "false")
	assert.Nil(t, h.Task(u, stamps.ID).CompletedAt, "undo reopened it")
	m.RequireNoCSPViolations()
	m.RequireCleanConsole()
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

	// The due date and time, in the Due picker: a day of its calendar saves
	// at once, and the time on Enter; Escape closes it.
	due := thirtyFirstAfter(t, me.Today)
	h.Click(Button("Add a date"))
	h.WaitVisible(Dialog("Due"))
	h.ChooseDay(due)
	// The time waits for a date.
	h.WaitState(Field("Due time"), "disabled", "false")
	h.SetInputValue(Field("Due time"), "14:30")
	h.Press("Enter")
	h.Press("Escape")
	h.WaitGone(Dialog("Due"))
	h.WaitVisible(RoleMatching("button", `^Due: .*\b31\b.*, change$`))
	got = kept("Fix the side gate", func(x wire.Task) bool { return x.DueDate != nil && x.DueTime != nil })
	require.NotNil(t, got.DueDate)
	require.NotNil(t, got.DueTime)
	assert.Equal(t, due, *got.DueDate)
	assert.Equal(t, "14:30", got.DueTime.String())

	// The ready date of a one-off, from its pill's calendar, which a day
	// chosen closes.
	ready := addDays(t, due, -3)
	h.Click(Button("Add a ready date"))
	h.ChooseDay(ready)
	h.WaitGone(Dialog("Ready"))
	got = kept("Fix the side gate", func(x wire.Task) bool { return x.ReadyDate != nil })
	require.NotNil(t, got.ReadyDate)
	assert.Equal(t, ready, *got.ReadyDate)

	// The priority.
	h.Click(ValueButton("Priority"))
	h.Click(ListOption("P2"))
	h.WaitVisible(RoleMatching("button", `^Priority: P2, change$`))
	assert.Equal(t, 2, kept("Fix the side gate", func(x wire.Task) bool { return x.Priority == 2 }).Priority)

	// A label, from the project's own.
	h.Click(Button("Add a label"))
	h.Click(Checkbox("health"))
	h.Press("Escape")
	assert.Equal(t, []string{"health"}, kept("Fix the side gate", func(x wire.Task) bool { return len(x.Labels) > 0 }).Labels)
	assert.Contains(t, h.Text(panel), "health")

	// Monthly, on the 31st: the warning, then saved; a one-off's ready date
	// goes when it starts to repeat.
	h.Click(Button("Add a repeat"))
	h.Click(ListOption("Every month"))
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
	h.Click(ListOption("Work"))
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

// skippedToast is what a skip's toast says of a task with
// no due time: the occurrence skipped and the date the task moved to, as a
// completion's says it, "Skipped today; next due Sun 6 Dec" (toastDate).
func skippedToast(skipped, next, today wire.Date) string {
	return "Skipped " + toastDate(skipped, today) + "; next due " + toastDate(next, today)
}

// homeZones are zones whose clocks, at any instant, cover every hour: the
// suite's own first.
var homeZones = []string{testZone, "Pacific/Kiritimati", "Pacific/Auckland", "Asia/Kolkata", "Europe/Berlin",
	"UTC", "America/New_York", "America/Los_Angeles", "Pacific/Honolulu"}

// awayFromMidnight keeps u's clock, by the database's, between 03:00 and
// 21:00, so that a time two hours either side of now is today's and today
// lasts out the test: it moves u, through the server's own PATCH /me, to
// the first of homeZones whose clock reads so, testZone itself unless it is
// near midnight there (the app shows the account's dates and times, never
// the browser's). It returns u's today and the time now on u's clock.
func (h *Harness) awayFromMidnight(u *User) (wire.Date, time.Time) {
	h.T.Helper()
	ctx := context.Background()
	for _, zone := range homeZones {
		var clock string
		err := h.DB.Owner.QueryRow(ctx, `SELECT to_char(now() AT TIME ZONE $1, 'YYYY-MM-DD HH24:MI:SS')`, zone).
			Scan(&clock)
		require.NoError(h.T, err)
		now, err := time.Parse(time.DateTime, clock)
		require.NoError(h.T, err)
		if now.Hour() < 3 || now.Hour() >= 21 {
			continue
		}
		if zone != testZone {
			h.T.Logf("it is near midnight in %s: %s moves to %s, where it is %s", testZone, u.Username,
				zone, now.Format(time.TimeOnly))
			_, err := h.Ops.UpdateMe(ctx, u.ID, wire.UserPatch{Timezone: wire.Some(zone)})
			require.NoError(h.T, err)
		}
		today := h.Me(u).Today
		require.Equal(h.T, now.Format(time.DateOnly), today.String(), "u's today is the date on u's clock")
		return today, now
	}
	h.T.Fatalf("webtest: no zone's clock is between 03:00 and 21:00")
	return wire.Date{}, time.Time{}
}

// DueCell is the due cell of title's row: its <time>, unnamed, whose text
// is what the row says of the task's due date.
func DueCell(title string) El {
	return El{roles: []string{"time"}, name: "", desc: fmt.Sprintf("the due cell of %q", title)}.Within(Row(title))
}

// dueText is the text of title's due cell as a screen reader reads it, its
// visually hidden words included, white space made single spaces.
func (tab *Tab) dueText(title string) string {
	tab.t.Helper()
	return strings.Join(strings.Fields(tab.Text(DueCell(title))), " ")
}

// TestTodayHoldsWhatIsLate: the home's sections are by day (the owner's
// decision). A task due today at a time passed is under
// Today, first, its time in the warning's pill, said late ("Late, 08:00");
// one due later today is under Today too, unmarked; one due yesterday, at
// a time and without, is under Overdue, saying how late ("1 day late"). On
// a phone the rows say the same, within the page's width. Skipping the late
// one, a daily task, moves it to tomorrow, and the toast says which was
// skipped and where it went.
func TestTodayHoldsWhatIsLate(t *testing.T) {
	h := New(t)
	u := h.SignIn("latecomer")
	today, now := h.awayFromMidnight(u)
	at := func(hours int) *wire.TimeOfDay {
		t.Helper()
		then := now.Add(time.Duration(hours) * time.Hour)
		require.Equal(t, now.Day(), then.Day(), "the time is today's")
		tod, err := wire.NewTimeOfDay(then.Hour(), then.Minute())
		require.NoError(t, err)
		return &tod
	}
	yesterday, tomorrow := addDays(t, today, -1), addDays(t, today, 1)
	stretch := h.CreateTask(u, wire.TaskCreate{Title: "Stretch", DueDate: &today, DueTime: at(-2),
		RRule: ptr("FREQ=DAILY"), RepeatMode: ptr("schedule")})
	h.CreateTask(u, wire.TaskCreate{Title: "Call the bank", DueDate: &today, DueTime: at(2)})
	h.CreateTask(u, wire.TaskCreate{Title: "Water the plants", DueDate: &today})
	h.CreateTask(u, wire.TaskCreate{Title: "Send the invoice", DueDate: &yesterday, DueTime: at(-1)})
	h.CreateTask(u, wire.TaskCreate{Title: "Book the dentist", DueDate: &yesterday})
	require.True(t, h.Task(u, stretch.ID).IsOverdue, "the late one is overdue, by is_overdue's own meaning")

	h.Go("/")
	for _, name := range []string{"Overdue", "Today"} {
		h.WaitVisible(Button("Show the query for " + name + ": " + sectionRules[name]).Within(Section(name)))
	}
	for _, title := range []string{"Stretch", "Call the bank", "Water the plants"} {
		h.WaitVisible(Row(title).Within(Section("Today")))
	}
	for _, title := range []string{"Send the invoice", "Book the dentist"} {
		h.WaitVisible(Row(title).Within(Section("Overdue")))
	}
	assert.Zero(t, h.Count(Row("Stretch").Within(Section("Overdue"))), "what is late today is not under Overdue")
	// What is late comes first: by time, the untimed last.
	late, later, untimed := h.Box(Row("Stretch")), h.Box(Row("Call the bank")), h.Box(Row("Water the plants"))
	assert.Less(t, late.Y, later.Y, "the late one first")
	assert.Less(t, later.Y, untimed.Y, "the untimed one last")

	warn := h.Style(Heading("Overdue"), "color") // the warning colour, as Overdue's heading has it
	// The due cell's words: their colour and weight, its pill's.
	words := func(title, property string) string {
		t.Helper()
		var v string
		h.measure(DueCell(title), `function (p) { return getComputedStyle(this.firstElementChild)[p]; }`, &v, property)
		return v
	}
	assert.Equal(t, "Late, "+at(-2).String(), h.dueText("Stretch"), "late today: its time, said late")
	assert.Equal(t, warn, words("Stretch", "color"), "late today: in the warning colour")
	assert.Equal(t, "700", words("Stretch", "fontWeight"), "late today: in bold")
	assert.Equal(t, at(2).String(), h.dueText("Call the bank"), "later today: its time, not overdue")
	assert.NotEqual(t, warn, words("Call the bank", "color"))
	assert.Equal(t, "Today", h.dueText("Water the plants"))
	assert.Equal(t, "1 day late", h.dueText("Send the invoice"), "an earlier day: how late it is")
	assert.Equal(t, warn, words("Send the invoice", "color"))
	assert.Equal(t, "1 day late", h.dueText("Book the dentist"))
	// The date and time fit the desktop's column, whole, on one line, and
	// end where every row's due cell ends.
	invoice, dentist := h.Box(DueCell("Send the invoice")), h.Box(DueCell("Book the dentist"))
	assert.Equal(t, dentist.Height, invoice.Height, "one line, as a date alone")
	assert.Equal(t, dentist.X+dentist.Width, invoice.X+invoice.Width, "the column's edge")
	assert.Equal(t, dentist.Width, invoice.Width, "one column")

	// Skip this one, from the late one's menu: it moves to tomorrow, out of
	// Today, and the toast names the day skipped and the next, with its time.
	h.Hover(Link("Stretch"))
	h.Click(More("Stretch"))
	h.WaitVisible(RowMenu("Stretch"))
	h.Click(MenuItem("Skip this one").Within(RowMenu("Stretch")))
	h.WaitText(skippedToast(today, tomorrow, today) + ", " + at(-2).String())
	h.WaitAPIIdle()
	got := h.Task(u, stretch.ID)
	require.NotNil(t, got.DueDate)
	assert.Equal(t, tomorrow, *got.DueDate, "skipped to tomorrow")
	assert.Nil(t, got.CompletedAt)
	h.WaitGone(Row("Stretch").Within(Section("Today")))
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()

	// On a phone, the rows say the same, within the page's width.
	h.CreateTask(u, wire.TaskCreate{Title: "Stretch again", DueDate: &today, DueTime: at(-2)})
	h.Phone()
	h.Go("/")
	h.WaitVisible(Row("Stretch again").Within(Section("Today")))
	h.WaitVisible(Row("Send the invoice").Within(Section("Overdue")))
	assert.Equal(t, "Late, "+at(-2).String(), h.dueText("Stretch again"))
	assert.Equal(t, "1 day late", h.dueText("Send the invoice"))
	var overflow bool
	h.Eval(`document.documentElement.scrollWidth > document.documentElement.clientWidth`, &overflow)
	assert.False(t, overflow, "the page scrolls sideways on a phone")
	invoice, row := h.Box(DueCell("Send the invoice")), h.Box(Row("Send the invoice"))
	assert.LessOrEqual(t, invoice.X+invoice.Width, row.X+row.Width, "the due cell is within its row on a phone")
	assert.Equal(t, h.Box(DueCell("Book the dentist")).Height, invoice.Height, "one line on a phone too")
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestSkipReopenAndDelete: "Skip this one" moves a daily task to its next
// date and says which it skipped and where it went; Reopen reopens a
// completed one-off; Delete asks first,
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
	h.WaitText(skippedToast(today, next, today))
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
	h.OpenBeyond()
	h.Click(Link("Show all 53").Within(Section("Coming up")))
	h.WaitAt("/search", map[string]string{"where": sectionRules["Beyond"]})
	assert.Equal(t, sectionRules["Beyond"], h.Value(Field("WHERE clause")))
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
	// before it is left first, and its requests let end, so that the most
	// in flight is one page's. Waiting for a page to fall quiet is not
	// enough: its reads begin once GET /me has answered, which leaves a gap
	// with none in flight, and the window's focus can read every list
	// again at any moment.
	leave := func() {
		h.do("leave the page", chromedp.Navigate("about:blank"))
		h.WaitAPIIdle()
	}
	leave()
	h.Go("/")
	h.OpenBeyond()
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
	leave()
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
