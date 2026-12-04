package webtest

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/wire"
)

// TestKeyboardOnly: from the top of the home, Tab reaches the skip link,
// the search, the account button, quick add, then each row's checkbox and
// title in order, each showing a focus outline; n focuses quick add, where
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
	h.WaitVisible(Row("Beta"))

	// Tab, from the top, in order, each with a visible outline.
	want := []El{Link("Skip to tasks"), Field("Search"), Button("Account"), Field("Add a task"),
		Checkbox("Complete “Alpha”"), Link("Alpha"), Checkbox("Complete “Beta”"), Link("Beta")}
	var reached []string
	next := 0
	for range 40 {
		if next == len(want) {
			break
		}
		h.Press("Tab")
		focused := h.Focused()
		reached = append(reached, focused)
		// The ring is the focused element's, or, for a field drawn inside a
		// frame (the header's search: its label, as the design draws it),
		// the frame's, which :focus-within rings.
		var outline string
		h.Eval(`(() => {
			const el = document.activeElement;
			const own = getComputedStyle(el).outlineStyle;
			const frame = el.matches("input, textarea, select") ? el.closest("label") : null;
			return own !== "none" || !frame ? own : getComputedStyle(frame).outlineStyle;
		})()`, &outline)
		assert.NotEqual(t, "none", outline, "%s has focus but no outline", focused)
		if h.HasFocus(want[next]) {
			next++
		}
	}
	require.Equal(t, len(want), next, "Tab never reached %s in order; it reached %v", want[min(next, len(want)-1)], reached)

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
