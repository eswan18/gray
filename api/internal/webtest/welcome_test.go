package webtest

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/wire"
)

// The welcome (web design 5, "A first visit"): an account that has never
// had a task is welcomed on the Overview, under quick add, with an example
// of typing a task, until its first task is added.

const welcome = "Welcome to Gray Tasks!"

// example is the introduction's example: a figure whose picture is hidden
// from assistive technology, so read by its text as shown.
var example = Role("figure", "An example")

// described is how the example's one description, for a screen reader,
// begins: a line of its own in its text, which names every line it types.
const described = "An example of quick add."

// shownOf is the example's text as shown, without its description: what
// the picture shows.
func shownOf(text string) string {
	var shown []string
	for _, line := range strings.Split(text, "\n") {
		if !strings.HasPrefix(strings.TrimSpace(line), described) {
			shown = append(shown, line)
		}
	}
	return strings.Join(shown, "\n")
}

// exampleShows is the example's picture's text now.
func (tab *Tab) exampleShows() string {
	tab.t.Helper()
	return shownOf(tab.Text(example))
}

// waitExample waits until the example's picture shows s.
func (tab *Tab) waitExample(s string) {
	tab.t.Helper()
	tab.waitUntil(fmt.Sprintf("the example to show %q", s), func(ctx context.Context) (bool, error) {
		f, err := tab.only(ctx, example)
		if err != nil || f == nil {
			return false, err
		}
		var text string
		if err := tab.callOn(ctx, f.backend, `function () { return this.innerText; }`, &text); err != nil {
			return false, err
		}
		return strings.Contains(shownOf(text), s), nil
	})
}

// TestANewAccountIsWelcomed: a brand-new account signs in and sees
// "Welcome to Gray Tasks!" under quick add in place of the empty
// sections, and the example, standing still under reduced motion (the
// suite's): the first line typed whole with its chips, described once
// for a screen reader. Next steps it, a line at a time; Play plays it on
// from there, and Pause stops it. A line to try fills the person's own
// field and sends nothing; Enter adds it, and the welcome gives way to the
// Overview, the task in its section, and stays gone after a reload. axe
// finds nothing on it in either theme.
func TestANewAccountIsWelcomed(t *testing.T) {
	h := New(t)
	h.Go("/")
	h.WaitText("Sign in to see your tasks.")
	u := h.SignInThroughTheApp("newcomer")
	h.WaitURL("/")
	h.WaitVisible(Heading(welcome))
	h.WaitVisible(ScreenHeading("Overview"))
	h.WaitText("Gray lets you add tasks in natural language.")
	h.WaitText("Try it: type a task above and press Enter.")
	assert.Zero(t, h.Count(Section("Coming up")), "the welcome is in place of the sections")
	h.Axe("the welcome")

	// The example stands still: the first line typed whole, read.
	h.WaitVisible(example)
	shown := h.exampleShows()
	for _, s := range []string{"Water the plants due tom 9am every 3 days p2 /Home #garden", "Tomorrow, 09:00",
		"Every 3 days", "P2", "Home", "garden", "Gray extracts relevant details from your task as you type"} {
		assert.Contains(t, shown, s)
	}
	assert.NotContains(t, shown, "Watch Friday Night Lights")
	assert.Contains(t, h.Text(example), described+" Typing “Water the plants due tom 9am every 3 days p2 "+
		"/Home #garden” adds “Water the plants”, reading due tomorrow at 09:00, repeats every 3 days, "+
		"priority 2, project Home, label garden.", "one description, in words, for a screen reader")

	// Next: the second line typed whole, the first added below it.
	h.Click(Button("Next example"))
	h.waitExample("Other day words aren’t parsed.")
	shown = h.exampleShows()
	assert.Contains(t, shown, "Due dates are detected by the presence of “due …” or “du …”.")
	assert.Contains(t, shown, "Watch Friday Night Lights")
	assert.Contains(t, shown, "Water the plants")
	assert.NotContains(t, shown, "Tomorrow, 09:00", "the first line's chips went with it")
	// Play: on from there, a key at a time, into the third line, which
	// only playing reaches.
	h.Click(Button("Play the example"))
	h.WaitVisible(Button("Pause the example"))
	h.waitExample("Use quotes to name projects or labels that have a space.")
	h.Click(Button("Pause the example"))
	h.WaitVisible(Button("Play the example"))
	assert.Contains(t, h.exampleShows(), "Watch Friday Night Lights", "the second line was added on the way")

	// A line to try: in the person's own field, focused, and nothing sent.
	field := Field("Add a task")
	h.Click(Button("Try “Renew the passport p1”"))
	h.WaitFocus(field)
	assert.Equal(t, "Renew the passport p1", h.Value(field))
	h.WaitVisible(Role("list", "Read from the title"))
	tasks, err := h.Ops.ListTasks(context.Background(), u.ID, wire.TaskListParams{})
	require.NoError(t, err)
	assert.Empty(t, tasks, "a line to try adds nothing by itself")

	h.Press("Enter")
	h.WaitText("Added “Renew the passport”")
	h.WaitGone(Heading(welcome))
	// Undated, it is in Beyond, closed, which says it holds one: the
	// Overview is not left looking empty.
	h.WaitVisible(Button("Beyond, 1 task").Within(Section("Coming up")))
	h.WaitText("Nothing due today.")
	h.WaitText("Nothing due in the next seven days.")
	h.OpenBeyond()
	h.WaitVisible(Row("Renew the passport").Within(Section("Coming up")))
	assert.Equal(t, 1, h.Task(u, h.taskID(u, "Renew the passport")).Priority)
	h.Reload()
	h.OpenBeyond()
	h.WaitVisible(Row("Renew the passport"))
	assert.Zero(t, h.Count(Heading(welcome)), "an account with a task is not welcomed again")
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestANewAccountIsWelcomedOnAPhone: on a phone the welcome is first in
// the column, its invitation points at the add button, a line to try opens
// the add sheet with the line in its field, and the task added there ends
// the welcome; axe finds nothing on it in either theme, and its controls
// are 44 px targets.
func TestANewAccountIsWelcomedOnAPhone(t *testing.T) {
	h := New(t)
	h.SignIn("phone-newcomer")
	h.Phone()
	h.Go("/")
	h.WaitVisible(Heading(welcome))
	h.WaitText("Try it: tap + at the bottom of the screen and type a task.")
	h.WaitVisible(example)
	h.Axe("the welcome on a phone")
	for _, b := range []El{Button("Hide the introduction"), Button("Play the example"), Button("Next example"),
		Button("Replay the example"), Button("Try “Call the dentist due tom 2pm”")} {
		box := h.Box(b)
		assert.GreaterOrEqual(t, box.Height, minTarget, "%s is %.0f px tall", b, box.Height)
		assert.GreaterOrEqual(t, box.Width, minTarget, "%s is %.0f px wide", b, box.Width)
	}

	h.Click(Button("Try “Call the dentist due tom 2pm”"))
	sheet := Dialog("Add a task")
	h.WaitVisible(sheet)
	field := Field("Add a task").Within(sheet)
	h.WaitFocus(field)
	assert.Equal(t, "Call the dentist due tom 2pm", h.Value(field))
	h.Click(Button("Add").Within(sheet))
	h.WaitGone(sheet)
	h.WaitText("Added “Call the dentist”")
	h.WaitGone(Heading(welcome))
	h.WaitVisible(Section("Coming up"))
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// TestAnAccountThatHasHadTasksIsNotWelcomed: an account whose only task is
// done sees the empty Overview's line, not the welcome; anyone can ask for
// the introduction from the account menu, from any screen, and is brought
// to the Overview with it shown above the sections and its heading
// focused, until they hide it.
func TestAnAccountThatHasHadTasksIsNotWelcomed(t *testing.T) {
	h := New(t)
	u := h.SignIn("finisher")
	done := h.CreateTask(u, wire.TaskCreate{Title: "Done already"})
	_, err := h.Ops.CompleteTask(context.Background(), u.ID, done.ID.String(), wire.CompleteRequest{})
	require.NoError(t, err)
	h.Go("/")
	h.WaitText("Nothing yet. Add a task above: tasks due this week appear under Today and Coming up, the rest under Beyond, at the end.")
	assert.Zero(t, h.Count(Heading(welcome)), "an account whose tasks are done is not new")

	h.CreateTask(u, wire.TaskCreate{Title: "Still to do"})
	h.Go("/today")
	h.WaitVisible(ScreenHeading("Today"))
	h.Click(Button("Account"))
	h.Click(MenuItem("Show the introduction"))
	h.WaitURL("/")
	h.WaitVisible(Heading(welcome))
	h.WaitFocus(Heading(welcome))
	h.WaitVisible(Section("Coming up"))
	h.WaitVisible(example)
	h.Click(Button("Hide the introduction"))
	h.WaitGone(Heading(welcome))
	h.OpenBeyond()
	h.WaitVisible(Row("Still to do"))
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}
