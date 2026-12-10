package webtest

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/wire"
)

// What lines up, and what stays put: a row's columns, the buttons side
// by side in an editor, a form and a dialog, the title's editor over the
// heading, and a field's focus. These are the measures that drift unseen;
// each is held here in the browser, where there is layout.

// measure runs fn, a function of the element e as this, with args, and
// decodes what it returns into out.
func (tab *Tab) measure(e El, fn string, out any, args ...any) {
	tab.t.Helper()
	f := tab.one(e)
	ctx, cancel := tab.step()
	defer cancel()
	if err := tab.callOn(ctx, f.backend, fn, out, args...); err != nil {
		tab.fail("measure %s: %v", e.desc, err)
	}
}

// moveMouseAway rests the mouse on the page's top left corner, the header's
// edge, away from every row.
func (tab *Tab) moveMouseAway() {
	tab.t.Helper()
	tab.do("move the mouse away", chromedp.MouseEvent(chromedp.MouseMoved, 2, 2))
	tab.WaitStill()
}

// Span is an element's extent across: its box's edges and width, and the
// width its text would take uncut.
type Span struct{ Left, Right, Width, Text float64 }

// cut reports whether s's text is wider than its box, and so cut.
func (s Span) cut() bool { return s.Text > s.Width+0.5 }

// spanJS measures this, or its descendant whose own text is the argument
// (when one is given): its box, and its text's whole width.
const spanJS = `function (text) {
	const own = (e) => [...e.childNodes].filter((n) => n.nodeType === Node.TEXT_NODE).map((n) => n.textContent).join("");
	const el = text ? [...this.querySelectorAll("*")].find((e) => own(e) === text) : this;
	if (!el) throw new Error("no element says " + JSON.stringify(text));
	const r = el.getBoundingClientRect();
	const range = document.createRange();
	range.selectNodeContents(el);
	return { Left: r.left, Right: r.right, Width: r.width, Text: range.getBoundingClientRect().width };
}`

// ownBox is the box of the element inside e whose own text is text.
func (tab *Tab) ownBox(e El, text string) Box {
	tab.t.Helper()
	var b Box
	tab.measure(e, `function (text) {
	const own = (e) => [...e.childNodes].filter((n) => n.nodeType === Node.TEXT_NODE).map((n) => n.textContent).join("");
	const el = [...this.querySelectorAll("*")].find((e) => own(e) === text);
	if (!el) throw new Error("no element says " + JSON.stringify(text));
	const r = el.getBoundingClientRect();
	return { X: r.x, Y: r.y, Width: r.width, Height: r.height };
}`, &b, text)
	return b
}

// span is e's Span, or that of the element inside it that says text.
func (tab *Tab) span(e El, text string) Span {
	tab.t.Helper()
	var s Span
	tab.measure(e, spanJS, &s, text)
	return s
}

// TestARowsColumnsShareItsLine: on desktop a row's title takes what it
// needs first, and its project the room left, from 160 px of it up to
// 320 px: a short title leaves a long project whole, a long title (500
// characters) is cut and leaves the project 160 px, a short project is
// whole beside anything, in either direction. Whatever the title and the
// project, every project ends at one edge, the due column and the ⋮ line up
// down the list, and nothing leaves the row. On a phone the title has the
// row's width beside the checkbox, and under it, from its edge, lies the
// project's line, which ends in the priority, the repeat mark and the
// date, whole, centred on the project's words, every date ending at one
// edge, the repeat mark just before it: the project is what is cut, and
// the row stays 60 px tall.
func TestARowsColumnsShareItsLine(t *testing.T) {
	h := New(t)
	u := h.SignIn("columns")
	me := h.Me(u)
	long := "Quarterly planning for the household budget review"
	rtl := "פרויקט הבית המשותף שלנו לשנה הבאה"
	projects := map[string]uuid.UUID{}
	for _, name := range []string{long, rtl, "Home"} {
		projects[name] = h.CreateProject(u, name).ID
	}
	// Titles of 500 characters, the most a title may have, ending in no
	// space, which the server would trim.
	long500 := func(words string) string {
		r := []rune(strings.Repeat(words, 500/len([]rune(words))+1))
		return string(r[:499]) + "!"
	}
	longTitle := long500("Write the long-form quarterly review. ")
	rtlTitle := long500("להתקשר לסבתא לגבי ארוחת השבת ")
	yesterday := addDays(t, me.Today, -1)
	nine, err := wire.NewTimeOfDay(9, 0)
	require.NoError(t, err)
	rows := []struct {
		title, project string
		short          bool // the title leaves the project room
	}{
		{"Gym", long, true},
		{longTitle, long, false},
		{"לקרוא", rtl, true},
		{rtlTitle, rtl, false},
		{"Renew " + longTitle[6:], "Home", false},
		{"Buy stamps", "Home", true},
	}
	for i, r := range rows {
		in := wire.TaskCreate{Title: r.title, ProjectID: new(projects[r.project]), DueDate: &yesterday,
			DueTime: &nine, Priority: new(1 + i%3)}
		if i%2 == 0 {
			in.RRule, in.RepeatMode = new("FREQ=WEEKLY"), new("schedule")
		}
		h.CreateTask(u, in)
	}
	h.Go("/")
	for _, r := range rows {
		h.WaitVisible(Row(r.title))
	}
	h.WaitSettled()

	var edge, dueLeft, dueRight, more float64
	for i, r := range rows {
		what := fmt.Sprintf("row %d (%.20q)", i, r.title)
		title := h.span(Link(r.title), "")
		project := h.span(Row(r.title), r.project)
		due := h.Box(DueCell(r.title))
		dots := h.Box(More(r.title))
		line := h.span(Row(r.title), "")
		if i == 0 {
			edge, dueLeft, dueRight, more = project.Right, due.X, due.X+due.Width, dots.X
		}
		assert.InDelta(t, edge, project.Right, 0.5, "%s: every project ends at one edge", what)
		assert.InDelta(t, dueLeft, due.X, 0.5, "%s: the due column lines up", what)
		assert.InDelta(t, dueRight, due.X+due.Width, 0.5, "%s: the due column lines up", what)
		assert.InDelta(t, more, dots.X, 0.5, "%s: the ⋮ lines up", what)
		assert.LessOrEqual(t, title.Right, project.Left, "%s: the title stops before the project", what)
		assert.LessOrEqual(t, dots.X+dots.Width, line.Right+0.5, "%s: nothing leaves the row", what)
		least, most := min(project.Text, 160), min(project.Text, 320)
		if r.short {
			assert.False(t, title.cut(), "%s: a short title is whole", what)
			assert.InDelta(t, most, project.Width, 0.5, "%s: the project takes the room the title leaves, up to 320 px", what)
		} else {
			assert.True(t, title.cut(), "%s: a long title is cut", what)
			assert.InDelta(t, least, project.Width, 0.5, "%s: beside a long title the project keeps 160 px of itself", what)
		}
		assert.Equal(t, project.Text > project.Width+0.5, project.cut(), "%s", what)
	}
	assert.False(t, h.span(Row("Gym"), long).cut(), "a long project beside a short title is whole")
	h.Axe("rows of long and short titles and projects")

	h.Phone()
	h.Go("/")
	h.WaitVisible(Row("Gym"))
	h.WaitSettled()
	for i, r := range rows {
		what := fmt.Sprintf("the phone's row %.20q", r.title)
		pill := fmt.Sprintf("P%d", 1+i%3)
		project, words := h.span(Row(r.title), r.project), h.ownBox(Row(r.title), r.project)
		priority, pillBox := h.span(Row(r.title), pill), h.ownBox(Row(r.title), pill)
		due := h.Box(DueCell(r.title))
		link := h.Box(Link(r.title))
		if i == 0 {
			dueRight = due.X + due.Width
		}
		var whole bool
		h.measure(DueCell(r.title), `function () { return this.scrollWidth <= this.clientWidth; }`, &whole)
		assert.True(t, whole, "%s: the date is whole", what)
		assert.False(t, priority.cut(), "%s: the priority is whole", what)
		assert.InDelta(t, dueRight, due.X+due.Width, 0.5, "%s: every date ends at one edge", what)
		assert.GreaterOrEqual(t, due.Y, link.Y+link.Height-0.5, "%s: the date lies under the title", what)
		assert.InDelta(t, middle(words), middle(due), 1, "%s: the date is centred on the project's words", what)
		assert.InDelta(t, middle(words), middle(pillBox), 1, "%s: the priority is centred on the project's words", what)
		assert.LessOrEqual(t, priority.Right, due.X, "%s: the priority comes before the date", what)
		if i%2 == 0 {
			repeat := h.Box(Role("image", "Repeats").Within(Row(r.title)))
			assert.LessOrEqual(t, priority.Right, repeat.X, "%s: the repeat mark comes after the priority", what)
			assert.InDelta(t, 6, due.X-(repeat.X+repeat.Width), 0.5, "%s: the repeat mark lies just before the date", what)
			assert.InDelta(t, middle(due), middle(repeat), 1, "%s: the repeat mark is centred on the date", what)
		}
		assert.LessOrEqual(t, project.Right, priority.Left, "%s: the project's line stops before the priority", what)
		assert.Equal(t, project.Text > project.Width+0.5, project.cut(), "%s", what)
		var height float64
		h.measure(Row(r.title), `function () { return this.querySelector("[data-row-line]").getBoundingClientRect().height; }`, &height)
		assert.InDelta(t, 60, height, 0.5, "%s: the row is 60 px tall", what)
	}
	for _, title := range []string{"Gym", longTitle} {
		what := fmt.Sprintf("the phone's row %.20q", title)
		assert.InDelta(t, h.Box(Link(title)).X, h.span(Row(title), long).Left, 0.5, "%s: the project's line starts at the title's edge", what)
		assert.True(t, h.span(Row(title), long).cut(), "%s: a long project is cut beside the priority and the date", what)
	}
	assert.False(t, h.span(Link("Gym"), "").cut(), "a short title is whole on a phone")
	cut := h.span(Link(longTitle), "")
	assert.True(t, cut.cut(), "a long title is cut on a phone")
	assert.InDelta(t, dueRight, cut.Right, 0.5, "a long title has the row's width, to the dates' edge")
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// labelsSpanJS measures the labels a row shows in the labels variant (a
// project's screen): the element holding the first label's <bdi>, whose
// text is the argument, and the count after it; its box, and its text's
// whole width.
const labelsSpanJS = `function (text) {
	const bdi = [...this.querySelectorAll("bdi")].find((e) => e.textContent === text);
	if (!bdi) throw new Error("no label says " + JSON.stringify(text));
	const el = bdi.parentElement;
	const r = el.getBoundingClientRect();
	const range = document.createRange();
	range.selectNodeContents(el);
	return { Left: r.left, Right: r.right, Width: r.width, Text: range.getBoundingClientRect().width };
}`

// TestARowsLabelsShareItsLineOnAProjectsScreen: on a project's screen a
// row shows its labels ("#finance +1") where the Overview's shows its
// project, in the same column: the title takes what it needs first, the
// labels the room left, from 160 px of them up to 320 px; every row's
// labels end at one edge, the due column and the ⋮ line up, and nothing
// leaves the row. On a phone the labels lead the line under the title,
// which ends in the priority and the date, whole, centred on the labels'
// words.
func TestARowsLabelsShareItsLineOnAProjectsScreen(t *testing.T) {
	h := New(t)
	u := h.SignIn("labelcolumns")
	me := h.Me(u)
	work := h.CreateProject(u, "Work")
	longLabel := h.CreateLabel(u, work.ID, "the household's quarterly budget review with the accountant")
	short := h.CreateLabel(u, work.ID, "tax")
	rtl := h.CreateLabel(u, work.ID, "פרויקט הבית המשותף שלנו")
	long500 := func(words string) string {
		r := []rune(strings.Repeat(words, 500/len([]rune(words))+1))
		return string(r[:499]) + "!"
	}
	longTitle := long500("Write the long-form quarterly review. ")
	yesterday := addDays(t, me.Today, -1)
	// A row shows its first label by code point, as the server orders a
	// task's labels, and how many more.
	rows := []struct {
		title string
		label wire.Label // the first
		more  []uuid.UUID
		short bool // the title leaves the labels room
	}{
		{"Gym", longLabel, []uuid.UUID{rtl.ID}, true},
		{longTitle, longLabel, nil, false},
		{"Call", rtl, nil, true},
		{"Pay " + longTitle[4:], short, []uuid.UUID{rtl.ID}, false},
		{"File it", short, nil, true},
	}
	for i, r := range rows {
		h.CreateTask(u, wire.TaskCreate{Title: r.title, ProjectID: &work.ID, DueDate: &yesterday,
			Priority: new(1 + i%3), LabelIDs: append([]uuid.UUID{r.label.ID}, r.more...)})
	}
	h.Go("/projects/" + work.ID.String())
	for _, r := range rows {
		h.WaitVisible(Row(r.title))
	}
	h.WaitSettled()

	var edge, dueLeft, dueRight, more float64
	for i, r := range rows {
		what := fmt.Sprintf("row %d (%.20q)", i, r.title)
		title := h.span(Link(r.title), "")
		var labels Span
		h.measure(Row(r.title), labelsSpanJS, &labels, "#"+r.label.Name)
		due := h.Box(DueCell(r.title))
		dots := h.Box(More(r.title))
		line := h.span(Row(r.title), "")
		if i == 0 {
			edge, dueLeft, dueRight, more = labels.Right, due.X, due.X+due.Width, dots.X
		}
		assert.InDelta(t, edge, labels.Right, 0.5, "%s: every row's labels end at one edge", what)
		assert.InDelta(t, dueLeft, due.X, 0.5, "%s: the due column lines up", what)
		assert.InDelta(t, dueRight, due.X+due.Width, 0.5, "%s: the due column lines up", what)
		assert.InDelta(t, more, dots.X, 0.5, "%s: the ⋮ lines up", what)
		assert.LessOrEqual(t, title.Right, labels.Left, "%s: the title stops before the labels", what)
		assert.LessOrEqual(t, dots.X+dots.Width, line.Right+0.5, "%s: nothing leaves the row", what)
		least, most := min(labels.Text, 160), min(labels.Text, 320)
		if r.short {
			assert.False(t, title.cut(), "%s: a short title is whole", what)
			assert.InDelta(t, most, labels.Width, 0.5, "%s: the labels take the room the title leaves, up to 320 px", what)
		} else {
			assert.True(t, title.cut(), "%s: a long title is cut", what)
			assert.InDelta(t, least, labels.Width, 0.5, "%s: beside a long title the labels keep 160 px of themselves", what)
		}
	}
	var gym Span
	h.measure(Row("Gym"), labelsSpanJS, &gym, "#"+longLabel.Name)
	assert.True(t, gym.cut(), "labels wider than 320 px are cut even beside a short title")
	var file Span
	h.measure(Row("File it"), labelsSpanJS, &file, "#tax")
	assert.False(t, file.cut(), "short labels are whole")
	h.Axe("a project's rows of long and short titles and labels")

	h.Phone()
	h.Go("/projects/" + work.ID.String())
	h.WaitVisible(Row("File it"))
	h.WaitSettled()
	for _, r := range rows {
		if r.title != "File it" && r.title != longTitle {
			continue
		}
		what := fmt.Sprintf("the phone's row %.20q", r.title)
		due := h.Box(DueCell(r.title))
		link := h.Box(Link(r.title))
		var whole bool
		h.measure(DueCell(r.title), `function () { return this.scrollWidth <= this.clientWidth; }`, &whole)
		assert.True(t, whole, "%s: the date is whole", what)
		assert.GreaterOrEqual(t, due.Y, link.Y+link.Height-0.5, "%s: the date lies under the title", what)
		assert.InDelta(t, middle(h.ownBox(Row(r.title), "#"+r.label.Name)), middle(due), 1,
			"%s: the date is centred on the labels' words", what)
	}
	var tax Span
	h.measure(Row("File it"), labelsSpanJS, &tax, "#tax")
	assert.InDelta(t, h.Box(Link("File it")).X, tax.Left, 0.5, "the labels lead the phone's line under the title")
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestARowsTitleIsUnderlinedUnderTheMouseOrTheKeyboard: a row's title is
// underlined while the mouse rests on its row and while the keyboard's
// focus is on it, and only then: not once the mouse has left, not after a
// click opened the task and the mouse moved on, not when focus comes back
// to it from a click on Close.
func TestARowsTitleIsUnderlinedUnderTheMouseOrTheKeyboard(t *testing.T) {
	h := New(t)
	u := h.SignIn("underline")
	for _, title := range []string{"Alpha", "Bravo", "Charlie"} {
		h.CreateTask(u, wire.TaskCreate{Title: title})
	}
	h.Go("/")
	h.OpenBeyond()
	h.WaitVisible(Row("Charlie"))
	h.WaitSettled()
	underline := func(e El) string {
		h.WaitStill()
		return h.Style(e, "text-decoration-line")
	}
	h.Hover(Link("Bravo"))
	assert.Equal(t, "underline", underline(Link("Bravo")), "under the mouse")
	h.moveMouseAway()
	assert.Equal(t, "none", underline(Link("Bravo")), "once the mouse has left")

	h.Click(Link("Bravo"))
	h.WaitVisible(Panel("Bravo"))
	h.moveMouseAway()
	assert.Equal(t, "none", underline(Link("Bravo")), "after a click opened the task")
	h.Click(Button("Close").Within(Panel("Bravo")))
	h.WaitGone(Panel("Bravo"))
	h.WaitFocus(Link("Bravo"))
	h.moveMouseAway()
	assert.Equal(t, "none", underline(Link("Bravo")), "focus back from a click on Close")

	h.Eval(`(document.activeElement.blur(), true)`, nil)
	h.Press("j")
	h.WaitFocus(Link("Alpha"))
	assert.Equal(t, "underline", underline(Link("Alpha")), "the keyboard's focus")
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// oneHeight checks that buttons share one line at one height, want px.
func (tab *Tab) oneHeight(what string, want float64, buttons ...El) {
	tab.t.Helper()
	first := tab.Box(buttons[0])
	for _, b := range buttons {
		box := tab.Box(b)
		assert.InDelta(tab.t, want, box.Height, 0.5, "%s: %s is %.1f px high", what, b, box.Height)
		assert.InDelta(tab.t, middle(first), middle(box), 0.5, "%s: %s shares %s's line", what, b, buttons[0])
	}
}

// TestPairedButtonsAreOneHeight: the buttons of the task's pickers and
// editors (Ready's Clear; the repeat's Save beside a borderless Cancel,
// which a phone's sheet has at its top instead), in the name forms
// (Add project, Add label and Cancel) and in the dialogs (the time zone's,
// a move's and a delete's) share a line at one height, 32 px on desktop
// and 44 on a phone; and a dialog's confirm is drawn in one weight in
// every dialog, the time zone's Save too.
func TestPairedButtonsAreOneHeight(t *testing.T) {
	h := New(t)
	u := h.SignIn("pairs")
	me := h.Me(u)
	h.CreateProject(u, "Work")
	errands := h.CreateLabel(u, me.PersonalProjectID, "errands")
	tomorrow := addDays(t, me.Today, 1)
	task := h.CreateTask(u, wire.TaskCreate{Title: "Plan the garden", DueDate: &tomorrow,
		ReadyDate: &me.Today, Description: new("Order seeds."), LabelIDs: []uuid.UUID{errands.ID}})
	save, cancel, clear := Button("Save"), Button("Cancel"), Button("Clear")

	for _, layout := range []string{"desktop", "phone"} {
		height, view := desktopControl, Panel("Plan the garden")
		if layout == "phone" {
			h.Phone()
			height, view = minTarget, Dialog("Plan the garden")
		}
		h.Go("/task/" + task.ID.String())
		h.WaitVisible(view)
		h.WaitSettled()
		h.Click(ValueButton("Ready"))
		ready := Dialog("Ready")
		h.WaitVisible(ready)
		h.oneHeight(layout+" Ready", height, clear.Within(ready))
		h.Press("Escape")
		h.WaitGone(ready)
		h.Click(Button("Add a repeat"))
		repeats := Dialog("Repeats")
		h.WaitVisible(repeats)
		if layout == "phone" {
			h.oneHeight(layout+" Repeats", height, save.Within(repeats))
		} else {
			h.oneHeight(layout+" Repeats", height, save.Within(repeats), cancel.Within(repeats))
		}
		h.Press("Escape")
		h.WaitGone(repeats)
		h.Click(Button("Edit description"))
		h.WaitVisible(cancel)
		h.oneHeight(layout+" Description", height, save, cancel)
		h.Press("Escape")
		h.WaitGone(cancel)
		h.Click(ValueButton("Project"))
		h.Click(ListOption("New project…"))
		h.WaitVisible(Field("Name of the new project"))
		h.oneHeight(layout+" a new project", height, Button("Add project"), cancel)
		// Escape goes back to the list, then closes the picker.
		h.Press("Escape")
		h.WaitGone(Field("Name of the new project"))
		h.Press("Escape")
		h.WaitGone(Dialog("Project"))
		h.Click(LabelsValue())
		labels := Dialog("Labels")
		h.WaitVisible(labels)
		h.Click(Button("New label…").Within(labels))
		h.WaitVisible(Field("Name of the new label"))
		h.oneHeight(layout+" a new label", height, Button("Add label").Within(labels), cancel.Within(labels))
		h.Press("Escape")
		h.WaitGone(Field("Name of the new label"))
		h.Press("Escape")
		h.WaitGone(labels)

		deleteTask := Button("Delete")
		if layout == "phone" {
			deleteTask = Button("Delete task")
		}
		h.Click(deleteTask.Within(view))
		del := Dialog("Delete this task?")
		h.WaitVisible(del)
		h.WaitStill()
		h.oneHeight(layout+" Delete this task?", height, cancel.Within(del), Button("Delete").Within(del))
		weight := h.Style(Button("Delete").Within(del), "font-weight")
		h.Press("Escape")
		h.WaitGone(del)

		h.Click(ValueButton("Project"))
		h.Click(ListOption("Work"))
		move := Dialog("Move to Work?")
		h.WaitVisible(move)
		h.WaitStill()
		h.oneHeight(layout+" Move to Work?", height, cancel.Within(move), Button("Move").Within(move))
		assert.Equal(t, weight, h.Style(Button("Move").Within(move), "font-weight"), "%s: Move's weight", layout)
		h.Click(cancel.Within(move))
		h.WaitGone(move)

		h.Go("/")
		h.WaitVisible(Button("Account"))
		h.WaitSettled()
		h.Click(Button("Account"))
		h.WaitVisible(Role("menu", ""))
		h.Click(RoleMatching("menuitem", `^Time zone: `))
		zone := Dialog("Time zone")
		h.WaitVisible(zone)
		h.WaitStill()
		h.oneHeight(layout+" Time zone", height, cancel.Within(zone), save.Within(zone))
		assert.Equal(t, weight, h.Style(save.Within(zone), "font-weight"),
			"%s: the time zone's Save is drawn in every dialog's weight", layout)
		h.Press("Escape")
		h.WaitGone(zone)
	}
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TitleText is where a title's text lies: its first line's top, its left
// edge, the width it wraps in, its lines and their height.
type TitleText struct{ Left, Top, Width, Lines, LineHeight float64 }

// TestTheTitleEditsInPlace: the title's editor takes the heading's place
// and moves nothing else: the checkbox, Close, the description's button
// and the fields below stay where they were, to the pixel, as it opens and
// as it closes, for a title of one line and one of several, beside the
// home and in a phone's sheet. Its text lies where the heading's did,
// wraps in the same width to as many lines, and its frame is drawn around
// that, outside the heading's box.
func TestTheTitleEditsInPlace(t *testing.T) {
	h := New(t)
	u := h.SignIn("inplace")
	me := h.Me(u)
	tomorrow := addDays(t, me.Today, 1)
	titles := []string{"Plan the garden",
		"Write the long-form quarterly review document covering every project, its budget, its risks, and what we learned"}
	ids := map[string]uuid.UUID{}
	for _, title := range titles {
		ids[title] = h.CreateTask(u, wire.TaskCreate{Title: title, DueDate: &tomorrow}).ID
	}
	// The heading's button centres its lines in it (a phone's one line in
	// 44 px); a line of the text inside is a rect of its own.
	const headingText = `function () {
		const lines = this.querySelector("span").getClientRects().length;
		const lh = parseFloat(getComputedStyle(this).lineHeight);
		const r = this.getBoundingClientRect();
		return { Left: r.left, Top: r.top + (r.height - lines * lh) / 2, Width: r.width, Lines: lines, LineHeight: lh };
	}`
	const fieldText = `function () {
		const s = getComputedStyle(this);
		const px = (p) => parseFloat(s[p]);
		const r = this.getBoundingClientRect();
		const lh = parseFloat(s.lineHeight);
		const height = r.height - px("borderTopWidth") - px("borderBottomWidth") - px("paddingTop") - px("paddingBottom");
		return {
			Left: r.left + px("borderLeftWidth") + px("paddingLeft"),
			Top: r.top + px("borderTopWidth") + px("paddingTop"),
			Width: r.width - px("borderLeftWidth") - px("borderRightWidth") - px("paddingLeft") - px("paddingRight"),
			Lines: Math.round(height / lh), LineHeight: lh,
		};
	}`
	for _, layout := range []string{"desktop", "phone"} {
		if layout == "phone" {
			h.Phone()
		}
		for _, title := range titles {
			what := fmt.Sprintf("%s, %.15q", layout, title)
			task := Panel(title)
			if layout == "phone" {
				task = Dialog(title)
			}
			h.Go("/task/" + ids[title].String())
			h.WaitVisible(task)
			h.WaitSettled()
			still := []El{Checkbox("Complete “" + title + "”").Within(task), Button("Close").Within(task),
				Button("Add a description"), ValueButton("Due"), Button("Add a repeat"), ValueButton("Priority")}
			boxes := func() []Box {
				h.WaitStill()
				var all []Box
				for _, e := range still {
					all = append(all, h.Box(e))
				}
				return all
			}
			before := boxes()
			var heading TitleText
			h.measure(ValueButton("Title"), headingText, &heading)
			if title == titles[1] {
				require.Greater(t, heading.Lines, 1.0, "%s: the long title wraps", what)
			}

			h.Click(ValueButton("Title"))
			h.WaitFocus(Field("Title"))
			assert.Equal(t, before, boxes(), "%s: opening the title's editor moved nothing", what)
			var field TitleText
			h.measure(Field("Title"), fieldText, &field)
			assert.InDelta(t, heading.Left, field.Left, 0.5, "%s: the text starts where the heading's did", what)
			assert.InDelta(t, heading.Top, field.Top, 0.5, "%s: the first line is where the heading's was", what)
			assert.InDelta(t, heading.Width, field.Width, 0.5, "%s: the text wraps in the heading's width", what)
			assert.Equal(t, heading.Lines, field.Lines, "%s: as many lines as the heading's", what)
			assert.Equal(t, heading.LineHeight, field.LineHeight, "%s: of the heading's height", what)
			assert.Equal(t, "ring", h.FocusLook(), "%s: the editor's focus", what)

			h.Press("Escape")
			h.WaitGone(Field("Title"))
			assert.Equal(t, before, boxes(), "%s: closing the title's editor moved nothing", what)
		}
	}
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestAFieldsFocusIsOneFrame: a field that is its own box (an editor's
// date, select or textarea, the title's editor, the comment box, the
// search's field) shows the keyboard's focus as the global ring laid over
// its own border, 1 px in from its outer edge (web/src/ui/control.ts): one
// 2 px frame in the focus colour, as a framed field's, with nothing
// between the border and the ring. A button keeps the ring 2 px out.
func TestAFieldsFocusIsOneFrame(t *testing.T) {
	h := New(t)
	u := h.SignIn("oneframe")
	me := h.Me(u)
	tomorrow := addDays(t, me.Today, 1)
	task := h.CreateTask(u, wire.TaskCreate{Title: "Plan the garden", DueDate: &tomorrow, Description: new("Order seeds.")})
	for _, scheme := range []string{"light", "dark"} {
		h.SetScheme(scheme)
		h.Go("/task/" + task.ID.String())
		h.WaitVisible(Panel("Plan the garden"))
		h.WaitAttr("html", "data-theme", scheme)
		h.WaitSettled()
		// The focus colour at where: the page's, or the slab's, which is
		// drawn in the other theme (web/src/index.css).
		focusIn := func(where string) string {
			var colour string
			h.Eval(`((where) => {
				const probe = document.createElement("i");
				probe.style.color = "var(--gray-focus)";
				document.querySelector(where).append(probe);
				const colour = getComputedStyle(probe).color;
				probe.remove();
				return colour;
			})(`+strconv.Quote(where)+`)`, &colour)
			return colour
		}
		focus := focusIn("body")
		ring := func(e El, offset string) {
			t.Helper()
			h.WaitFocus(e)
			assert.Equal(t, "ring", h.FocusLook(), "%s (%s)", e, scheme)
			assert.Equal(t, "solid", h.Style(e, "outline-style"), "%s (%s)", e, scheme)
			assert.Equal(t, "2px", h.Style(e, "outline-width"), "%s (%s)", e, scheme)
			assert.Equal(t, focus, h.Style(e, "outline-color"), "%s (%s)", e, scheme)
			assert.Equal(t, offset, h.Style(e, "outline-offset"), "%s (%s)", e, scheme)
		}
		// The pickers' fields: Due's time, and Project's filter.
		h.Focus(ValueButton("Due"))
		h.Press("Enter")
		h.WaitVisible(Dialog("Due"))
		h.Focus(Field("Due time"))
		ring(Field("Due time"), "-1px")
		h.Focus(Button("Done"))
		ring(Button("Done"), "2px")
		h.Press("Escape")
		h.WaitGone(Dialog("Due"))
		h.Focus(ValueButton("Project"))
		h.Press("Enter")
		ring(Field("Filter projects"), "-1px")
		h.Press("Escape")
		h.WaitGone(Dialog("Project"))
		h.Focus(Button("Edit description"))
		h.Press("Enter")
		ring(Field("Description"), "-1px")
		h.Press("Escape")
		h.WaitGone(Field("Description"))
		h.Focus(ValueButton("Title"))
		h.Press("Enter")
		ring(Field("Title"), "-1px")
		h.Press("Escape")
		h.WaitGone(Field("Title"))
		h.Focus(Field("Add a comment"))
		ring(Field("Add a comment"), "-1px")
		h.Go("/search")
		h.WaitVisible(Field("Search titles"))
		h.WaitSettled()
		// The search's field lies in its slab: its ring is the slab's colour.
		focus = focusIn("[data-slab]")
		h.Focus(Field("Search titles"))
		ring(Field("Search titles"), "-1px")
	}
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// QueryLine is how a list's query button (SectionQuery) sits on its
// heading's line: the line's box (a section's heading line, a screen
// heading's, or Beyond's row), the box of the words that head it (the
// heading, or Beyond's toggle) and how many lines they take, the box of
// what the icon follows (the count, or the toggle), the button's box and
// the icon's, its ring's height (its circle and stroke), the count's cap
// height and the middle of its capitals (between its baseline and its cap
// top: the baseline from a probe set on it, the cap height from the
// canvas's measure of "H" in its font), the target (the ::after centred on
// the button), the top of what follows a section's heading line (its first
// row, or its empty line), and whether a tap 1 px inside each corner and
// edge of the target reaches the button.
type QueryLine struct {
	Line, Heading, Before, Button, Icon, Target Box
	Ring, Cap, CapMiddle, Words, Next           float64
	Edges                                       bool
}

// queryLineJS measures QueryLine for this, the query's button.
const queryLineJS = `function () {
	this.scrollIntoView({ block: "center" });
	const box = (r) => ({ X: r.left, Y: r.top, Width: r.width, Height: r.height });
	const before = this.previousElementSibling;
	let line, heading;
	if (before.tagName === "H3") {
		line = this.parentElement; heading = before.querySelector("button");
	} else if (this.parentElement.querySelector(":scope > h2")) {
		line = this.parentElement; heading = line.querySelector(":scope > h2");
	} else if (this.closest("[data-slab-line]")) {
		// A screen's count line, under its heading in the slab.
		line = this.closest("[data-slab-line]"); heading = line;
	} else {
		heading = this.closest("main").querySelector("h1"); line = heading.parentElement;
	}
	// The heading's lines: its words' boxes, grouped where they overlap.
	const range = document.createRange();
	range.selectNodeContents(heading);
	const rects = [...range.getClientRects()].filter((r) => r.width > 0 && r.height > 0).sort((a, b) => a.top - b.top);
	let lines = 0, bottom = -Infinity;
	for (const r of rects) {
		if (r.top >= bottom - 0.5) lines++;
		bottom = Math.max(bottom, r.bottom);
	}
	// The count's words: a section's or a screen's figures, Beyond's "2 tasks".
	const count = before.tagName === "H3" ? before.querySelector("button span:last-of-type") : before.querySelector('[aria-hidden="true"]');
	const probe = document.createElement("span");
	probe.style.cssText = "display:inline-block;width:0;height:0;vertical-align:baseline";
	count.append(probe);
	const baseline = probe.getBoundingClientRect().bottom;
	probe.remove();
	const cs = getComputedStyle(count);
	const ctx = document.createElement("canvas").getContext("2d");
	ctx.font = cs.fontWeight + " " + cs.fontSize + " " + cs.fontFamily;
	const cap = ctx.measureText("H").actualBoundingBoxAscent;
	const svg = this.querySelector("svg");
	const scale = svg.getBoundingClientRect().height / svg.viewBox.baseVal.height;
	const ring = svg.querySelector("circle").getBoundingClientRect().height + parseFloat(getComputedStyle(svg).strokeWidth) * scale;
	const button = this.getBoundingClientRect();
	const a = getComputedStyle(this, "::after");
	const w = parseFloat(a.width), h = parseFloat(a.height);
	const t = { X: button.left + button.width / 2 - w / 2, Y: button.top + button.height / 2 - h / 2, Width: w, Height: h };
	const hits = (x, y) => document.elementFromPoint(x, y)?.closest("button") === this;
	const edges = [[t.X + 1, t.Y + 1], [t.X + t.Width - 1, t.Y + 1], [t.X + 1, t.Y + t.Height - 1],
		[t.X + t.Width - 1, t.Y + t.Height - 1], [t.X + t.Width / 2, t.Y + 1], [t.X + t.Width / 2, t.Y + t.Height - 1],
		[t.X + 1, t.Y + t.Height / 2], [t.X + t.Width - 1, t.Y + t.Height / 2]];
	const next = line.tagName === "DIV" && heading.tagName === "H2" ? line.nextElementSibling : null;
	return {
		Line: box(line.getBoundingClientRect()), Heading: box(heading.getBoundingClientRect()),
		Before: box(before.getBoundingClientRect()), Button: box(button), Icon: box(svg.getBoundingClientRect()), Target: t,
		Ring: ring, Cap: cap, CapMiddle: baseline - cap / 2,
		Words: lines, Next: next ? next.getBoundingClientRect().top : 0,
		Edges: edges.every(([x, y]) => hits(x, y)),
	};
}`

// queryLine measures the query button e on its line.
func (tab *Tab) queryLine(e El) QueryLine {
	tab.t.Helper()
	var q QueryLine
	tab.measure(e, queryLineJS, &q)
	return q
}

// TestAListsQuerySharesItsHeadingsLine: every list's query is a quiet icon
// right after its count, on the count's line (a section's heading's, or a
// screen's count line under its heading), which it never makes taller nor
// wraps, its centre within 0.5 px of the middle of the count's capitals
// and its ring a little taller than they are, at 390 px with a
// three-digit count ("Overdue 128") too; its target, centred on it, is 24 px on desktop and 44 on a
// phone, every edge of it the icon's, and, under a section's heading,
// ends before the first row. So on the Overview (Overdue, Today, Coming up
// and Beyond's row, closed), Upcoming, a project's screen (the same, and
// no Overdue) and a saved filter's, whose Edit shares the heading's line. Pressed, the popover
// holds "Query" and the whole clause, selected, ready to copy, and passes
// axe in both themes.
func TestAListsQuerySharesItsHeadingsLine(t *testing.T) {
	h := New(t)
	u := h.SignIn("queries")
	me := h.Me(u)
	work := h.CreateProject(u, "Work")
	yesterday, soon := addDays(t, me.Today, -1), addDays(t, me.Today, 2)
	for i := range 128 {
		h.CreateTask(u, wire.TaskCreate{Title: fmt.Sprintf("Late %03d", i), DueDate: &yesterday})
	}
	h.CreateTask(u, wire.TaskCreate{Title: "Water the plants", DueDate: &me.Today, ProjectID: &work.ID})
	h.CreateTask(u, wire.TaskCreate{Title: "Renew the passport", DueDate: &soon, ProjectID: &work.ID})
	h.CreateTask(u, wire.TaskCreate{Title: "Read a book", ProjectID: &work.ID})
	filter, err := h.Ops.CreateFilter(context.Background(), u.ID,
		wire.FilterCreate{Name: "Everything due soon", Where: "due_date <= CURRENT_DATE + 7"})
	require.NoError(t, err)

	query := func(name string) El {
		return RoleMatching("button", `^Show the query for `+regexp.QuoteMeta(name)+`: `)
	}
	for _, layout := range []string{"desktop", "phone"} {
		target := 24.0
		if layout == "phone" {
			h.Phone()
			target = minTarget
		}
		check := func(what string, e El, section bool) {
			t.Helper()
			q := h.queryLine(e)
			assert.Equal(t, 1.0, q.Words, "%s %s: the heading's words are one line", layout, what)
			assert.InDelta(t, q.Heading.Height, q.Line.Height, 0.5,
				"%s %s: the line is its heading's, neither taller nor wrapped", layout, what)
			assert.InDelta(t, q.CapMiddle, q.Icon.Y+q.Icon.Height/2, 0.5,
				"%s %s: the icon is centred on the middle of its count's capitals", layout, what)
			assert.Greater(t, q.Ring, q.Cap, "%s %s: the ring stands over the capitals", layout, what)
			assert.LessOrEqual(t, q.Ring, 1.3*q.Cap, "%s %s: the ring is %.1f px by capitals %.1f px tall", layout, what, q.Ring, q.Cap)
			assert.Greater(t, q.Icon.X, q.Before.X+q.Before.Width, "%s %s: the icon follows the count", layout, what)
			assert.GreaterOrEqual(t, q.Target.Width, target, "%s %s: its target is %.0f px wide", layout, what, q.Target.Width)
			assert.GreaterOrEqual(t, q.Target.Height, target, "%s %s: its target is %.0f px high", layout, what, q.Target.Height)
			assert.True(t, q.Edges, "%s %s: a tap at an edge of the target misses the icon", layout, what)
			if section {
				assert.LessOrEqual(t, q.Target.Y+q.Target.Height, q.Next+0.5,
					"%s %s: the target ends before the first row", layout, what)
			}
		}

		h.Go("/")
		h.WaitVisible(Row("Water the plants"))
		h.WaitSettled()
		assert.Contains(t, h.Text(Section("Overdue")), "128")
		for _, name := range []string{"Overdue", "Today", "Coming up"} {
			check(name, query(name).Within(Section(name)), true)
		}
		check("Beyond", query("Beyond").Within(Section("Coming up")), false)
		assert.Equal(t, "false", h.State(Beyond)["expanded"], "Beyond is closed, its query there all the same")

		h.Click(query("Overdue"))
		popover := Dialog("Overdue")
		h.WaitVisible(popover)
		assert.Regexp(t, `^Overdue\s+Query\s+`+regexp.QuoteMeta(sectionRules["Overdue"])+`$`, h.Text(popover),
			"%s: its title, \"Query\", then the clause whole", layout)
		var selected string
		h.Eval(`window.getSelection().toString()`, &selected)
		assert.Equal(t, sectionRules["Overdue"], selected, "%s: the clause is selected, ready to copy", layout)
		h.Axe("a section's query, " + layout)
		h.Press("Escape")
		h.WaitGone(popover)
		h.WaitFocus(query("Overdue"))

		h.Go("/upcoming")
		h.WaitVisible(Row("Renew the passport"))
		h.WaitSettled()
		check("Upcoming", query("Upcoming"), false)

		h.Go("/projects/" + work.ID.String())
		h.WaitVisible(Row("Water the plants"))
		h.WaitSettled()
		for _, name := range []string{"Today", "Coming up"} {
			check("Work's "+name, query(name).Within(Section(name)), true)
		}
		check("Work's Beyond", query("Beyond").Within(Section("Coming up")), false)

		h.Go("/filters/" + filter.ID.String())
		h.WaitVisible(Row("Late 000"))
		h.WaitSettled()
		check("a saved filter", query(filter.Name), false)
		heading, edit := h.Box(ScreenHeading(filter.Name)), h.Box(Button("Edit filter"))
		assert.InDelta(t, heading.Y+heading.Height/2, edit.Y+edit.Height/2, 1.5,
			"%s: Edit is on the heading's line, centred on it", layout)
	}
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestNewLabelSitsOnTheLineOfAProjectsLabels: on a project's screen "New
// label…" shares the middle of the line its chips are on, on desktop and on
// a phone, and keeps it while what was made is said, on a line of its own
// under them.
func TestNewLabelSitsOnTheLineOfAProjectsLabels(t *testing.T) {
	h := New(t)
	u := h.SignIn("newlabelline")
	p := h.CreateProject(u, "Work")
	for _, name := range []string{"errands", "finance"} {
		h.CreateLabel(u, p.ID, name)
	}
	labels := Role("list", "Labels of Work")
	onOneLine := func(what string) {
		t.Helper()
		chip := h.Box(Button("errands").Within(labels))
		assert.InDelta(t, middle(chip), middle(h.Box(Button("New label…"))), 0.5,
			"%s: New label… and the chips share their line's middle", what)
	}

	h.Go("/projects/" + p.ID.String())
	h.WaitVisible(Button("New label…"))
	h.WaitSettled()
	onOneLine("desktop")
	first := Button("errands").Within(labels)
	second := Button("finance").Within(labels)
	before := h.Box(second)
	h.Click(first)
	h.WaitText("No open tasks with this label.")
	assert.Equal(t, before.X, h.Box(second).X)
	h.Click(first)
	h.WaitText("No open tasks in this project.")
	assert.Equal(t, before.X, h.Box(second).X)

	h.Click(Button("New label…"))
	h.Type(Field("Name of the new label"), "waiting")
	h.Press("Enter")
	h.WaitText("Created the label")
	h.WaitVisible(Button("New label…"))
	h.WaitSettled()
	assert.Contains(t, h.Text(labels), "waiting")
	onOneLine("desktop, saying the label was made")

	h.Phone()
	h.Go("/projects/" + p.ID.String())
	h.WaitVisible(Button("New label…"))
	h.WaitSettled()
	onOneLine("phone")
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// FieldLines is how the task panel's fields line up: each row's label,
// icon and value (FieldLine); the group headings' left edges; the date's
// tile and the two lines beside it; and the pills' baselines, by line.
type FieldLines struct {
	Rows      []FieldLine
	Headings  []float64
	Tile      Box
	DateLines Box
	Pills     [][]float64
}

// FieldLine is one row: its label's words, baseline and lines; the middle
// of its label's line and of its icon, and the icon's left edge; where its
// value's content starts; and the baselines of the value's words on its
// first line (the value, its aside, a badge's or chips' words).
type FieldLine struct {
	Name                   string
	Label, LabelLines      float64
	LineMiddle, IconMiddle float64
	IconLeft, ValueLeft    float64
	FirstLine              []float64
}

// fieldLinesJS measures FieldLines in this, the panel or the sheet.
const fieldLinesJS = `function () {
	const baseline = (el) => {
		const p = document.createElement("span");
		p.style.cssText = "display:inline-block;width:0;height:0;vertical-align:baseline";
		el.insertBefore(p, el.firstChild);
		const y = p.getBoundingClientRect().bottom;
		p.remove();
		return y;
	};
	// The elements that hold words shown: their own text, a box wider than
	// a visually hidden one's.
	const words = (root) => [root, ...root.querySelectorAll("*")].filter((e) => {
		const own = [...e.childNodes].filter((n) => n.nodeType === Node.TEXT_NODE).map((n) => n.textContent).join("");
		const r = e.getBoundingClientRect();
		return /\S/.test(own.replace(/\u200b/g, "")) && r.width > 1 && r.height > 1;
	});
	const box = (r) => ({ X: r.left, Y: r.top, Width: r.width, Height: r.height });
	const named = /^(Repeats|Ready|When overdue|Project|Priority|Labels): .*, change$/;
	const rows = [...this.querySelectorAll("button")].filter((b) =>
		named.test(b.getAttribute("aria-label") ?? "") || b.textContent.trim() === "Add a label");
	const Rows = rows.map((b) => {
		let row = b;
		while (row && getComputedStyle(row).display !== "grid") row = row.parentElement;
		const [mark, label] = row.children;
		const icon = mark.querySelector("svg").getBoundingClientRect();
		const l = label.getBoundingClientRect();
		const s = getComputedStyle(b);
		const inside = words(b);
		const first = inside[0].getBoundingClientRect();
		return {
			Name: label.textContent,
			Label: baseline(label),
			LabelLines: Math.round(l.height / parseFloat(getComputedStyle(label).lineHeight)),
			LineMiddle: l.top + l.height / 2,
			IconMiddle: icon.top + icon.height / 2,
			IconLeft: icon.left,
			ValueLeft: b.getBoundingClientRect().left + parseFloat(s.borderLeftWidth) + parseFloat(s.paddingLeft),
			FirstLine: inside.filter((e) => e.getBoundingClientRect().top < first.bottom).map(baseline),
		};
	});
	const headline = [...this.querySelectorAll("button")].find((b) =>
		/^Due: /.test(b.getAttribute("aria-label") ?? "") || b.textContent.trim() === "Add a date");
	const pills = [...this.querySelectorAll("button")].filter((b) =>
		/^(Today|Tomorrow|In a week)\b|^Add a (repeat|ready date|ready lead)$/.test(b.getAttribute("aria-label") ?? b.textContent.replace(/\u200b/g, "").trim()));
	return {
		Rows,
		Headings: [...this.querySelectorAll("[role=group] > h2, [role=group] > h3")].map((h) => h.getBoundingClientRect().left),
		Tile: headline ? box(headline.children[0].getBoundingClientRect()) : null,
		DateLines: headline ? box(headline.children[1].getBoundingClientRect()) : null,
		// The pills' baselines, by the line each is on (they wrap).
		Pills: Object.values(Object.groupBy(pills, (p) => Math.round(p.getBoundingClientRect().top)))
			.map((line) => line.map((p) => baseline(words(p)[0]))),
	};
}`

// rowHeightJS is the height of the row this, a value's button, is in.
const rowHeightJS = `function () {
	let row = this;
	while (row && getComputedStyle(row).display !== "grid") row = row.parentElement;
	return row.getBoundingClientRect().height;
}`

// TestTheTaskPanelsFieldsAlign: in the task's panel and in a phone's
// sheet, in both themes, every row's label, value and small words share
// one baseline, its icon centred on that line; no label wraps; the values
// start at one left edge across both groups; the group headings, the
// icons and the date's tile share a left edge, and the tile is centred on
// the two lines beside it; the pills share one baseline; and on desktop a
// row is as tall under the mouse as at rest.
func TestTheTaskPanelsFieldsAlign(t *testing.T) {
	h := New(t)
	u := h.SignIn("aligned")
	me := h.Me(u)
	home := h.CreateProject(u, "Home")
	errands := h.CreateLabel(u, home.ID, "errands")
	garden := h.CreateLabel(u, home.ID, "garden")
	due := addDays(t, me.Today, 9)
	full := h.CreateTask(u, wire.TaskCreate{Title: "Pay the quarterly tax", ProjectID: &home.ID, DueDate: &due,
		RRule: ptr("FREQ=MONTHLY;INTERVAL=3"), RepeatMode: ptr("schedule"), ReadyLeadDays: ptr(7), Priority: ptr(1),
		LabelIDs: []uuid.UUID{errands.ID, garden.ID}})
	bare := h.CreateTask(u, wire.TaskCreate{Title: "Think about the shed"})
	near := func(want, got float64, tolerance float64, format string, args ...any) {
		t.Helper()
		assert.InDelta(t, want, got, tolerance, append([]any{format}, args...)...)
	}

	for _, layout := range []string{"desktop", "phone"} {
		if layout == "phone" {
			h.Phone()
		}
		for _, scheme := range []string{"light", "dark"} {
			h.SetScheme(scheme)
			what := layout + ", " + scheme
			view := func(title string) El {
				if layout == "phone" {
					return Dialog(title)
				}
				return Panel(title)
			}

			h.Go("/task/" + full.ID.String())
			h.WaitVisible(view("Pay the quarterly tax"))
			h.WaitAttr("html", "data-theme", scheme)
			h.WaitSettled()
			h.WaitStill()
			var f FieldLines
			h.measure(view("Pay the quarterly tax"), fieldLinesJS, &f)
			names := []string{}
			for _, r := range f.Rows {
				names = append(names, r.Name)
			}
			require.Equal(t, []string{"Repeats", "Ready", "When overdue", "Project", "Priority", "Labels"}, names,
				"%s: the rows", what)
			for _, r := range f.Rows {
				assert.Equal(t, 1.0, r.LabelLines, "%s: %s's label is one line", what, r.Name)
				require.NotEmpty(t, r.FirstLine, "%s: %s's value has words", what, r.Name)
				for i, b := range r.FirstLine {
					near(r.Label, b, 0.5, "%s: %s's words (%d of the first line) are on the label's baseline", what, r.Name, i)
				}
				near(r.LineMiddle, r.IconMiddle, 1, "%s: %s's icon is centred on its line", what, r.Name)
				near(f.Rows[0].ValueLeft, r.ValueLeft, 0.5, "%s: %s's value starts at the values' edge", what, r.Name)
				near(f.Rows[0].IconLeft, r.IconLeft, 0.5, "%s: %s's icon is at the icons' edge", what, r.Name)
			}
			require.Len(t, f.Headings, 2, "%s: Schedule and Organize", what)
			for _, left := range f.Headings {
				near(left, f.Rows[0].IconLeft, 1, "%s: a group's heading starts at the icons' edge", what)
			}
			near(f.Headings[0], f.Tile.X, 1, "%s: the tile starts at the headings' edge", what)
			near(f.DateLines.Y+f.DateLines.Height/2, f.Tile.Y+f.Tile.Height/2, 1,
				"%s: the tile is centred on the date's two lines", what)

			if layout == "desktop" {
				// Under the mouse a value shows the chip's ground in its own
				// padding: nothing moves.
				for _, r := range f.Rows {
					value := RoleMatching("button", `^`+regexp.QuoteMeta(r.Name)+`: .*, change$`)
					h.moveMouseAway()
					var rest, hover float64
					h.measure(value, rowHeightJS, &rest)
					h.Hover(value)
					h.WaitStill()
					h.measure(value, rowHeightJS, &hover)
					assert.Equal(t, rest, hover, "%s: %s's row is as tall under the mouse", what, r.Name)
				}
				h.moveMouseAway()
			}

			// A task with nothing set: the quick dates and the ready date's pill.
			h.Go("/task/" + bare.ID.String())
			h.WaitVisible(view("Think about the shed"))
			h.WaitSettled()
			h.WaitStill()
			var b FieldLines
			h.measure(view("Think about the shed"), fieldLinesJS, &b)
			count := 0
			for l, line := range b.Pills {
				for i, p := range line {
					count++
					near(line[0], p, 0.5, "%s: pill %d of line %d is on its line's baseline", what, i, l)
				}
			}
			require.Equal(t, 4, count, "%s: three quick dates and Ready date", what)
			near(b.Headings[0], b.Tile.X, 1, "%s: the empty tile starts at the headings' edge", what)
		}
	}
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}
