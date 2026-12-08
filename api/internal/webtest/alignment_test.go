package webtest

import (
	"context"
	"fmt"
	"regexp"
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
// down the list, and nothing leaves the row. On a phone the due date
// shares the title's line, and the project's line runs the row's width,
// under the date, so that a long project shows whole beside a short title.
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
	for _, r := range []struct{ title, meta string }{{"Gym", long + " · P1 · repeats"}, {longTitle, long + " · P2"}} {
		what := fmt.Sprintf("the phone's row %.20q", r.title)
		meta := h.span(Row(r.title), r.meta)
		due := h.Box(DueCell(r.title))
		link := h.Box(Link(r.title))
		var whole bool
		h.measure(DueCell(r.title), `function () { return this.scrollWidth <= this.clientWidth; }`, &whole)
		assert.True(t, whole, "%s: the date is whole", what)
		assert.InDelta(t, middle(link), middle(due), 4, "%s: the date is on the title's line", what)
		assert.Greater(t, meta.Right, due.X, "%s: the project's line runs under the date", what)
		assert.InDelta(t, h.span(Row(r.title), "").Right, meta.Right, 0.5, "%s: the project's line runs to the row's end", what)
	}
	assert.False(t, h.span(Link("Gym"), "").cut(), "a short title is whole on a phone")
	assert.True(t, h.span(Link(longTitle), "").cut(), "a long title is cut on a phone")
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
// leaves the row. On a phone the labels lead the second line, which runs
// the row's width under the date.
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
	for _, title := range []string{"File it", longTitle} {
		what := fmt.Sprintf("the phone's row %.20q", title)
		due := h.Box(DueCell(title))
		link := h.Box(Link(title))
		var whole bool
		h.measure(DueCell(title), `function () { return this.scrollWidth <= this.clientWidth; }`, &whole)
		assert.True(t, whole, "%s: the date is whole", what)
		assert.InDelta(t, middle(link), middle(due), 4, "%s: the date is on the title's line", what)
	}
	assert.Contains(t, h.Text(Row("File it")), "#tax · P2", "the labels lead the phone's second line")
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

// TestPairedButtonsAreOneHeight: the buttons side by side in the task's
// editors (Save beside a borderless Cancel and Clear), in the name forms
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
		for _, row := range []string{"Due", "Ready"} {
			h.Click(ValueButton(row))
			h.WaitVisible(cancel)
			h.oneHeight(layout+" "+row, height, save, cancel, clear)
			h.Press("Escape")
			h.WaitGone(cancel)
		}
		h.Click(ValueButton("Repeats"))
		h.WaitVisible(cancel)
		h.oneHeight(layout+" Repeats", height, save, cancel)
		h.Press("Escape")
		h.WaitGone(cancel)
		h.Click(Button("Edit description"))
		h.WaitVisible(cancel)
		h.oneHeight(layout+" Description", height, save, cancel)
		h.Press("Escape")
		h.WaitGone(cancel)
		h.Click(ValueButton("Project"))
		h.Choose(Field("Project"), "New project…")
		h.WaitVisible(Field("Name of the new project"))
		h.oneHeight(layout+" a new project", height, Button("Add project"), cancel)
		h.Press("Escape")
		h.WaitGone(Field("Name of the new project"))
		h.Click(Button("Change labels"))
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
		h.Choose(Field("Project"), "Work")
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
				Button("Add a description"), ValueButton("Due"), ValueButton("Repeats")}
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
		var focus string
		h.Eval(`(() => {
			const probe = document.createElement("i");
			probe.style.color = "var(--gray-focus)";
			document.body.append(probe);
			const colour = getComputedStyle(probe).color;
			probe.remove();
			return colour;
		})()`, &focus)
		ring := func(e El, offset string) {
			t.Helper()
			h.WaitFocus(e)
			assert.Equal(t, "ring", h.FocusLook(), "%s (%s)", e, scheme)
			assert.Equal(t, "solid", h.Style(e, "outline-style"), "%s (%s)", e, scheme)
			assert.Equal(t, "2px", h.Style(e, "outline-width"), "%s (%s)", e, scheme)
			assert.Equal(t, focus, h.Style(e, "outline-color"), "%s (%s)", e, scheme)
			assert.Equal(t, offset, h.Style(e, "outline-offset"), "%s (%s)", e, scheme)
		}
		for _, f := range []struct{ value, field string }{{"Due", "Due date"}, {"Priority", "Priority"}} {
			h.Focus(ValueButton(f.value))
			h.Press("Enter")
			ring(Field(f.field), "-1px")
			if f.value == "Due" {
				h.Focus(Button("Save"))
				ring(Button("Save"), "2px")
			}
			h.Press("Escape")
			h.WaitGone(Field(f.field))
		}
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
// right after its heading's count, on the heading's line, which it never
// makes taller nor wraps, its centre within 0.5 px of the middle of the
// count's capitals and its ring a little taller than they are, at 390 px with a three-digit count ("OVERDUE
// 128") too; its target, centred on it, is 24 px on desktop and 44 on a
// phone, every edge of it the icon's, and, under a section's heading,
// ends before the first row. So on the Overview (Overdue, Today, Coming up
// and Beyond's row, closed), Upcoming, a project's screen and a saved
// filter's, whose Edit shares the heading's line. Pressed, the popover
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
		h.WaitVisible(Row("Read a book"))
		h.WaitSettled()
		for _, name := range []string{"Today", "Ready", "Coming up"} {
			check("Work's "+name, query(name).Within(Section(name)), true)
		}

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

// capsJS is a function of a text node: the middle of its capitals, between
// its baseline and its cap top. The baseline is a probe's, set after the
// text in a span that takes the node's place while it is measured (inside
// a flex box the text alone is an anonymous item, which a probe beside it
// would leave); the cap height is the canvas's measure of "H" in its font.
const capsJS = `(node) => {
	const span = document.createElement("span");
	const probe = document.createElement("span");
	probe.style.cssText = "display:inline-block;width:0;height:0;vertical-align:baseline";
	node.replaceWith(span);
	span.append(node, probe);
	const baseline = probe.getBoundingClientRect().bottom;
	span.replaceWith(node);
	const cs = getComputedStyle(node.parentElement);
	const ctx = document.createElement("canvas").getContext("2d");
	ctx.font = cs.fontWeight + " " + cs.fontSize + " " + cs.fontFamily;
	return baseline - ctx.measureText("H").actualBoundingBoxAscent / 2;
}`

// Words is a control's box, and the middle of its words' capitals.
type Words struct {
	Box  Box
	Caps float64
}

// ChipWords is a label's chip in a list of them: its name, its chip's box,
// and the middle of its name's capitals.
type ChipWords struct {
	Name string
	Box  Box
	Caps float64
}

// wordsJS measures Words for this, a control whose own text is its words.
const wordsJS = `function () {
	const caps = ` + capsJS + `;
	const text = [...this.childNodes].find((n) => n.nodeType === Node.TEXT_NODE && n.textContent.trim());
	if (!text) throw new Error("no words of its own");
	const r = this.getBoundingClientRect();
	return { Box: { X: r.left, Y: r.top, Width: r.width, Height: r.height }, Caps: caps(text) };
}`

// chipsJS measures ChipWords for each item of this, a list of labels: the
// item's chip (its first element) and its longest text, the name (not the
// "#" before it).
const chipsJS = `function () {
	const caps = ` + capsJS + `;
	return [...this.querySelectorAll(":scope > li")].map((li) => {
		const walk = document.createTreeWalker(li, NodeFilter.SHOW_TEXT);
		let name = null;
		for (let n = walk.nextNode(); n; n = walk.nextNode()) {
			if (!name || n.textContent.trim().length > name.textContent.trim().length) name = n;
		}
		const r = li.firstElementChild.getBoundingClientRect();
		return { Name: name.textContent, Box: { X: r.left, Y: r.top, Width: r.width, Height: r.height }, Caps: caps(name) };
	});
}`

// onLineOf returns the chips that share control's line: whose boxes
// overlap it from top to bottom.
func onLineOf(control Words, chips []ChipWords) []ChipWords {
	var same []ChipWords
	for _, c := range chips {
		if c.Box.Y < control.Box.Y+control.Box.Height && c.Box.Y+c.Box.Height > control.Box.Y {
			same = append(same, c)
		}
	}
	return same
}

// TestNewLabelIsLevelWithItsLabels: on a project's screen, "New label…"
// follows the project's labels on their line, its words' capitals centred
// within 0.5 px of each chip's name's on that line, on desktop and on a
// phone (a 32 px button by 28 px chips, a 44 px one by 32 px chips). When
// the labels wrap, it takes a line of its own under them, level with no
// chip; and once a label is made there, the row's note ("Created the
// label …") lies under the row, so that the button stays on its labels'
// line and level with them.
func TestNewLabelIsLevelWithItsLabels(t *testing.T) {
	h := New(t)
	u := h.SignIn("levellabels")
	// A project with one label for each layout, since one gains a label.
	one := map[string]wire.Project{}
	for _, layout := range []string{"desktop", "phone"} {
		one[layout] = h.CreateProject(u, "Work "+layout)
		h.CreateLabel(u, one[layout].ID, "finance")
	}
	many := h.CreateProject(u, "Errands")
	for i := range 24 {
		h.CreateLabel(u, many.ID, fmt.Sprintf("errand-%02d", i))
	}
	newLabel := Button("New label…")

	for _, layout := range []string{"desktop", "phone"} {
		target := 24.0
		if layout == "phone" {
			h.Phone()
			target = minTarget
		}
		look := func(project string) (Words, []ChipWords) {
			t.Helper()
			var w Words
			var chips []ChipWords
			h.measure(newLabel, wordsJS, &w)
			h.measure(Role("list", "Labels of "+project), chipsJS, &chips)
			assert.GreaterOrEqual(t, w.Box.Height, target, "%s %s: New label… is a %.0f px target", layout, project, target)
			return w, chips
		}
		level := func(what string, w Words, chips []ChipWords, want int) {
			t.Helper()
			same := onLineOf(w, chips)
			assert.Len(t, same, want, "%s %s: the labels on New label…'s line", layout, what)
			for _, c := range same {
				assert.InDelta(t, c.Caps, w.Caps, 0.5,
					"%s %s: New label…'s words (box %+v) are level with %q's (box %+v)", layout, what, w.Box, c.Name, c.Box)
			}
		}

		work := one[layout]
		h.Go("/projects/" + work.ID.String())
		h.WaitVisible(newLabel)
		h.WaitSettled()
		w, chips := look(work.Name)
		level("with one label", w, chips, 1)

		h.Click(newLabel)
		h.Type(Field("Name of the new label"), "urgent-"+layout)
		h.Press("Enter")
		h.WaitText("Created the label")
		h.WaitVisible(newLabel)
		h.WaitSettled()
		w, chips = look(work.Name)
		require.Len(t, chips, 2, "%s: the label made is listed", layout)
		level("with a label just made", w, chips, 2)

		h.Go("/projects/" + many.ID.String())
		h.WaitVisible(newLabel)
		h.WaitSettled()
		w, chips = look("Errands")
		lines := map[float64]bool{}
		bottom := 0.0
		for _, c := range chips {
			lines[c.Box.Y] = true
			bottom = max(bottom, c.Box.Y+c.Box.Height)
		}
		assert.Greater(t, len(lines), 1, "%s: 24 labels wrap", layout)
		assert.GreaterOrEqual(t, w.Box.Y, bottom, "%s: under wrapped labels, New label… takes a line of its own", layout)
		level("with wrapped labels", w, chips, 0)
		h.Axe(layout + ": a project's labels and New label…")
	}
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}
