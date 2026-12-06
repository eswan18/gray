package webtest

import (
	"fmt"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/wire"
)

// What lines up, and what stays put: a row's columns (web design 5, "A
// row"), the buttons side by side in an editor, a form and a dialog, the
// title's editor over the heading, and a field's focus. These are the
// measures that drift unseen; each is held here in the browser, where
// there is layout.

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
