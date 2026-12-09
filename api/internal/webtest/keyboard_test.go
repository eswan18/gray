package webtest

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/wire"
)

// TestKeyboardOnly: from the top of the home, Tab reaches the skip link,
// the search, the account button, quick add, then Beyond's toggle, which
// Enter opens, then each of its rows' checkbox and title in order, each
// showing its focus (its own ring, or, for the search and quick add, their
// frame's: FocusLook); n focuses quick add, where
// j, x, n and / are typed, not obeyed; Escape leaves it; j j selects the
// second row; Enter opens its panel and Escape closes it, focus going back
// to the row; x completes it; ? opens the list of shortcuts, and Escape
// closes it.
func TestKeyboardOnly(t *testing.T) {
	h := New(t)
	u := h.SignIn("typist")
	h.CreateTask(u, wire.TaskCreate{Title: "Alpha"})
	beta := h.CreateTask(u, wire.TaskCreate{Title: "Beta"})
	h.Go("/")
	// Undated, both are in Beyond, closed.
	h.WaitVisible(Beyond)

	// Tab, from the top, in order, each showing its focus; Enter on
	// Beyond's toggle opens it.
	const beyondAt = 4
	want := []El{Link("Skip to tasks"), Field("Search"), Button("Account"), Field("Add a task"),
		Beyond, Checkbox("Complete “Alpha”"), Link("Alpha"), Checkbox("Complete “Beta”"), Link("Beta")}
	var reached []string
	next := 0
	for range 40 {
		if next == len(want) {
			break
		}
		h.Press("Tab")
		focused := h.Focused()
		reached = append(reached, focused)
		// The focus is the element's own ring, or, for a field drawn bare
		// inside a frame (the header's search, quick add), the frame's.
		look := h.FocusLook()
		assert.Contains(t, []string{"ring", "frame"}, look, "%s has focus but shows %s", focused, look)
		if h.HasFocus(want[next]) {
			if next == beyondAt {
				h.Press("Enter")
				h.WaitState(Beyond, "expanded", "true")
			}
			next++
		}
	}
	require.Equal(t, len(want), next, "Tab never reached %s in order; it reached %v", want[min(next, len(want)-1)], reached)

	// A row's checkbox: a target of at least 24 px (WCAG 2.5.8), its box
	// drawn at 22.
	box := h.Box(Checkbox("Complete “Alpha”"))
	assert.GreaterOrEqual(t, box.Width, 24.0, "the checkbox's target width")
	assert.GreaterOrEqual(t, box.Height, 24.0, "the checkbox's target height")
	var drawn float64
	h.Eval(`document.querySelector('[role="checkbox"] > span').getBoundingClientRect().width`, &drawn)
	assert.InDelta(t, 22, drawn, 0.5, "the box as drawn")

	// n, from the row's link: quick add, where the shortcuts' keys are
	// only text; Escape leaves the field (proposed).
	h.Press("n")
	h.WaitFocus(Field("Add a task"))
	for _, k := range []string{"j", "x", "n", "/"} {
		h.Press(k)
	}
	assert.Equal(t, "jxn/", h.Value(Field("Add a task")))
	assert.Equal(t, "/", h.Location(), "no shortcut fired in the field")
	assert.Equal(t, "false", h.State(Checkbox("Complete “Alpha”"))["checked"])
	h.SetInputValue(Field("Add a task"), "")
	h.Press("Escape")
	assert.False(t, h.HasFocus(Field("Add a task")), "Escape leaves quick add")

	// j j: the second row; Enter opens it; Escape closes it, focus back on
	// the row.
	h.Press("j")
	h.Press("j")
	h.WaitFocus(Link("Beta"))
	h.Press("Enter")
	h.WaitURL("/task/" + beta.ID.String())
	h.WaitVisible(Panel("Beta"))
	h.Press("Escape")
	h.WaitURL("/")
	h.WaitFocus(Link("Beta"))

	// x completes the selection.
	h.Press("x")
	h.WaitState(Checkbox("Complete “Beta”"), "checked", "true")
	h.WaitText("Completed “Beta”")

	// ? lists the shortcuts.
	h.Press("?")
	h.WaitVisible(Dialog("Keyboard shortcuts"))
	h.Press("Escape")
	h.WaitGone(Dialog("Keyboard shortcuts"))
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestAFramedFieldShowsItsFocusOnItsFrame: quick add's field and the
// header's search, each drawn bare inside a frame (web/src/ui/field-frame.ts),
// show the keyboard's focus on the frame, in either theme: the frame's
// border and a 1 px shadow outside it in the focus colour, the field with no
// outline of its own, and nothing moved. More, beside the field in quick
// add's frame, keeps its own ring, the global one, and the frame then shows
// no focus. A title too long makes the field invalid: its message is shown,
// and the frame's focus still.
func TestAFramedFieldShowsItsFocusOnItsFrame(t *testing.T) {
	h := New(t)
	u := h.SignIn("framed")
	h.CreateTask(u, wire.TaskCreate{Title: "Alpha"})
	quickAdd := Field("Add a task")
	more := RoleMatching("button", `^More($| ·)`)
	for _, scheme := range []string{"light", "dark"} {
		h.SetScheme(scheme)
		h.Go("/")
		h.WaitVisible(Beyond)
		h.WaitAttr("html", "data-theme", scheme)
		h.WaitSettled()
		// The focus colour in quick add's frame, which lies in the slab,
		// drawn in the other theme (web/src/index.css).
		var focus string
		h.Eval(`(() => {
			const probe = document.createElement("i");
			probe.style.color = "var(--gray-focus)";
			document.querySelector('[aria-label="Add a task"]').closest("form").append(probe);
			const colour = getComputedStyle(probe).color;
			probe.remove();
			return colour;
		})()`, &focus)

		for _, f := range []struct {
			field El
			key   string
		}{{quickAdd, "n"}, {Field("Search"), "/"}} {
			before := h.framedBoxes()
			h.Press(f.key)
			h.WaitFocus(f.field)
			assert.Equal(t, "frame", h.FocusLook(), "%s (%s)", f.field, scheme)
			assert.Equal(t, before, h.framedBoxes(), "%s's focus moved the field or its frame (%s)", f.field, scheme)
			h.Eval(`document.activeElement.blur()`, nil)
		}

		// More, the next stop after the field, in the same frame: its own
		// ring; the frame only its line darkened, which is no focus colour.
		h.Press("n")
		h.WaitFocus(quickAdd)
		h.Press("Tab")
		h.WaitFocus(more)
		assert.Equal(t, "ring", h.FocusLook(), "More (%s)", scheme)
		assert.Equal(t, "solid", h.Style(more, "outline-style"), "More's ring (%s)", scheme)
		assert.Equal(t, "2px", h.Style(more, "outline-width"), "More's ring (%s)", scheme)
		assert.Equal(t, "2px", h.Style(more, "outline-offset"), "More's ring (%s)", scheme)
		assert.Equal(t, focus, h.Style(more, "outline-color"), "More's ring (%s)", scheme)
		var frame struct{ Border, Shadow string }
		h.Eval(`(() => {
			const s = getComputedStyle(document.querySelector('[aria-label="Add a task"]').closest("form"));
			return { Border: s.borderTopColor, Shadow: s.boxShadow };
		})()`, &frame)
		assert.NotEqual(t, focus, frame.Border, "the frame's border while More has focus (%s)", scheme)
		assert.NotContains(t, frame.Shadow, focus, "the frame's shadow while More has focus (%s)", scheme)

		// Invalid, and focused: the message, and the frame's focus still.
		h.SetInputValue(quickAdd, strings.Repeat("a", 501))
		h.WaitText("A title is at most 500 characters.")
		assert.Equal(t, "true", h.Attr(quickAdd, "aria-invalid"))
		h.WaitFocus(quickAdd)
		assert.Equal(t, "frame", h.FocusLook(), "an invalid field's focus (%s)", scheme)
		h.SetInputValue(quickAdd, "")
		h.Eval(`document.activeElement.blur()`, nil)
	}
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// framedBoxes are the boxes of every framed field on the page and of its
// frame (as FocusLook finds it), as JSON.
func (tab *Tab) framedBoxes() string {
	tab.t.Helper()
	var boxes string
	tab.Eval(`JSON.stringify([...document.querySelectorAll("[data-framed-field]")].map((el) => {
		let frame = el.parentElement;
		while (frame && getComputedStyle(frame).borderTopWidth === "0px") frame = frame.parentElement;
		return [el, frame].map((e) => {
			const r = e.getBoundingClientRect();
			return [r.x, r.y, r.width, r.height];
		});
	}))`, &boxes)
	return boxes
}

// TestThePanelOverThePage: from 768 to 1,099 px wide (the rail collapsed)
// a task's panel lies over the page, below the header. The header's search
// and account button stay uncovered and in reach, the header held at the
// top when the page is scrolled; Tab goes from the header through the
// rail, which stays in reach, into the panel and round again, never to a
// row or quick add beneath it; j, k, x and n leave the rows alone; the
// skip link goes to the panel's title. Escape closes it, focus goes back to
// the task's row, and the rows are in reach again.
func TestThePanelOverThePage(t *testing.T) {
	h := New(t)
	u := h.SignIn("narrow")
	alpha := h.CreateTask(u, wire.TaskCreate{Title: "Alpha"})
	// Enough rows to scroll the page at this height.
	for i := range 30 {
		h.CreateTask(u, wire.TaskCreate{Title: fmt.Sprintf("Filler %02d", i)})
	}
	h.Viewport(960, 700)
	h.Go("/")
	h.OpenBeyond()
	h.WaitVisible(Row("Alpha"))
	h.Click(Link("Alpha"))
	h.WaitURL("/task/" + alpha.ID.String())
	h.WaitVisible(Panel("Alpha"))
	h.WaitFocus(Heading("Alpha"))
	h.WaitSettled()
	// WCAG's rules only: the page beneath is inert, so, as under any modal
	// layer, the document's accessibility tree holds neither main nor the
	// home's h1, which two of axe's best practices (landmark-one-main,
	// page-has-heading-one) look for. Beside the page, from 1,100 px,
	// TestEveryScreenIsAccessible holds the panel to all of them.
	h.AxeWCAG("the panel over the page")

	// Below the header's rule, scrolled or not; the search and the account
	// button uncovered (Click fails on a covered element).
	for _, scroll := range []int{0, 600} {
		h.Eval(fmt.Sprintf(`window.scrollTo(0, %d), window.scrollY`, scroll), new(float64))
		h.WaitStill()
		header, panel := h.Box(Role("banner", "")), h.Box(Panel("Alpha"))
		assert.InDelta(t, 0, header.Y, 0.5, "scrolled %d: the header is at the top", scroll)
		assert.InDelta(t, header.Y+header.Height, panel.Y, 0.5, "scrolled %d: the panel starts at the header's rule", scroll)
		h.Click(Button("Account"))
		h.WaitVisible(MenuItem("Sign out"))
		h.Press("Escape")
		h.WaitGone(MenuItem("Sign out"))
		h.Click(Field("Search"))
		h.WaitFocus(Field("Search"))
	}

	// Tab from the account button: through the rail, into the panel, round
	// its controls and back to the header, never beneath it.
	h.Focus(Button("Account"))
	where := func() string {
		var s string
		h.Eval(`(() => {
			const el = document.activeElement;
			if (!el || el === document.body) return "nowhere";
			if (el.closest("main")) return "main";
			if (el.closest("aside")) return "panel";
			if (el.closest("header")) return "header";
			if (el.closest("nav")) return "rail";
			return "page";
		})()`, &s)
		return s
	}
	var path []string
	for range 40 {
		h.Press("Tab")
		path = append(path, where()+" "+h.Focused())
	}
	assert.True(t, strings.HasPrefix(path[0], "rail "), "Tab from the account button goes into the rail, not to %s", path[0])
	firstInPanel := slices.IndexFunc(path, func(p string) bool { return strings.HasPrefix(p, "panel ") })
	require.Positive(t, firstInPanel, "Tab went on from the rail into the panel: %v", path)
	for _, p := range path[:firstInPanel] {
		assert.True(t, strings.HasPrefix(p, "rail "), "between the header and the panel, only the rail: %v", path)
	}
	for _, p := range path {
		assert.False(t, strings.HasPrefix(p, "main "), "Tab reached %s, beneath the panel: %v", p, path)
	}
	assert.True(t, slices.ContainsFunc(path, func(p string) bool { return strings.HasPrefix(p, "header ") }),
		"Tab came round to the header again: %v", path)
	// Shift+Tab from the panel's first control goes back to the rail's
	// last stop, Keep open.
	h.Focus(Button("Account"))
	for range firstInPanel + 1 {
		h.Press("Tab")
	}
	require.True(t, strings.HasPrefix(where(), "panel"), "the panel's first control has focus")
	h.Press("Tab", chromedp.ModifierShift)
	h.WaitFocus(Button("Keep open"))
	// Escape in the rail: past it is the panel, main being inert.
	h.Press("Escape")
	h.WaitFocus(Heading("Alpha"))
	assert.Equal(t, "/task/"+alpha.ID.String(), h.Location(), "Escape in the rail closes the rail alone")

	// The rows' keys: nothing beneath the panel moves or completes.
	h.Focus(Heading("Alpha"))
	for _, k := range []string{"j", "j", "k", "x", "n"} {
		h.Press(k)
	}
	assert.Equal(t, "panel", where(), "focus stays in the panel")
	assert.Equal(t, "/task/"+alpha.ID.String(), h.Location())
	assert.Nil(t, h.Task(u, alpha.ID).CompletedAt, "x completed nothing")

	// The skip link: the panel's title.
	h.Focus(Link("Skip to tasks"))
	h.Press("Enter")
	h.WaitFocus(Heading("Alpha"))

	// Escape: closed, focus on the task's row, and the rows in reach.
	h.Press("Escape")
	h.WaitURL("/")
	h.WaitGone(Panel("Alpha"))
	h.WaitFocus(Link("Alpha"))
	h.Press("j")
	h.WaitFocus(Link("Alpha"))
	h.Press("j")
	h.WaitFocus(Link("Filler 00"))
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestThePickersTakeTheKeyboard: the panel's Priority and Project pickers
// save nothing while the arrows go through their choices, and save the one
// they are on at Enter, which closes the picker and puts focus back on the
// value. Focus stays on the list (Priority) or on the filter's field
// (Project), which names the choice the arrows are on.
func TestThePickersTakeTheKeyboard(t *testing.T) {
	h := New(t)
	u := h.SignIn("arrows")
	h.CreateProject(u, "Work")
	task := h.CreateTask(u, wire.TaskCreate{Title: "Sort the post"})
	h.Go("/task/" + task.ID.String())
	h.WaitVisible(Panel("Sort the post"))
	h.WaitSettled()

	// on is the words of the choice the arrows are on: the option the
	// focused list or field names (aria-activedescendant).
	on := func(e El) string {
		require.Equal(t, true, h.HasFocus(e), "%s has focus", e)
		var words string
		h.Eval(`(() => {
			const id = document.activeElement?.getAttribute("aria-activedescendant");
			return (id && document.getElementById(id)?.getAttribute("aria-label")) ||
				(id && document.getElementById(id)?.textContent) || "";
		})()`, &words)
		return words
	}

	// Priority: from None, two arrows up, then Enter.
	h.Click(ValueButton("Priority"))
	list := Role("listbox", "Priority")
	h.WaitFocus(list)
	assert.Equal(t, "None", on(list), "the keys start on the task's own")
	h.Press("ArrowUp")
	h.Press("ArrowUp")
	assert.Equal(t, "P2", on(list))
	h.WaitAPIIdle()
	assert.Equal(t, 4, h.Task(u, task.ID).Priority, "the arrows saved nothing")
	h.Press("Enter")
	h.WaitGone(Dialog("Priority"))
	h.WaitFocus(Button("Priority: P2, change"))
	h.WaitAPIIdle()
	assert.Equal(t, 2, h.Task(u, task.ID).Priority, "Enter saved what the arrows were on")

	// Project: an arrow, then Enter.
	h.Click(ValueButton("Project"))
	filter := Role("combobox", "Filter projects")
	h.WaitFocus(filter)
	before := on(filter)
	h.Press("ArrowDown")
	label := on(filter)
	require.NotEqual(t, before, label, "the arrow moved")
	h.WaitAPIIdle()
	assert.Equal(t, task.ProjectID, h.Task(u, task.ID).ProjectID, "the arrow moved nothing")
	h.Press("Enter")
	h.WaitGone(Dialog("Project"))
	h.WaitFocus(Button("Project: " + label + ", change"))
	h.WaitAPIIdle()
	assert.Equal(t, h.projectNamed(u, label).ID, h.Task(u, task.ID).ProjectID, "Enter moved it where the arrow was")
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}
