package webtest

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/wire"
)

// The toasts' words for what a task's actions did (web design 6,
// "Complete"): what the server did that the row cannot show, as the CLI's
// action lines say it, the dates in the rows' words.

// toastDate is a date as the toasts say it (dueWords): "today", and any
// other as a row writes it, "Sun 6 Dec" in today's year, "6 Jan 2027" in
// another.
func toastDate(d, today wire.Date) string {
	switch {
	case d == today:
		return "today"
	case d.Time().Year() != today.Time().Year():
		return d.Time().Format("2 Jan 2006")
	}
	return dayLabel(d)
}

// undoToast is the one toast offering Undo.
func undoToast() El {
	undo := Button("Undo")
	return El{roles: []string{"listitem"}, has: &undo, innermost: true, desc: "the toast offering Undo"}
}

// toastShape is what a toast's words measure: its title's and its
// description's height in lines, whether either is cut, and the toast's
// box.
type toastShape struct {
	TitleLines, DescriptionLines float64
	TitleCut, DescriptionCut     bool
	Left, Right                  float64
}

// shapeOf measures the toast e: its words are its first child's, the title
// and then the description.
func (tab *Tab) shapeOf(e El) toastShape {
	tab.t.Helper()
	var s toastShape
	tab.measure(e, `function () {
		const [title, description] = this.firstElementChild.children;
		const lines = (el) => el.getBoundingClientRect().height / parseFloat(getComputedStyle(el).lineHeight);
		const cut = (el) => el.scrollHeight > el.clientHeight + 1 || el.scrollWidth > el.clientWidth + 1;
		const box = this.getBoundingClientRect();
		return {
			TitleLines: lines(title), DescriptionLines: description ? lines(description) : 0,
			TitleCut: cut(title), DescriptionCut: description ? cut(description) : false,
			Left: box.left, Right: box.right,
		};
	}`, &s)
	return s
}

// TestCompletingARepeatingTaskSaysWhenItIsDueNext: ticking a daily task due
// today at 09:00 says, once the server has answered, when it is due next,
// "Next due <tomorrow>, 09:00", the date its row then shows and the server
// holds; its Undo says the date it is due on again; a repeat whose rule has
// no more dates says it repeats no more, and is done for good. On a 390 px
// phone a swipe's toast is two lines however long the title: the title cut
// to one, the next date whole under it, Undo and Dismiss 44 px targets.
// Axe passes with the toast showing, on both.
func TestCompletingARepeatingTaskSaysWhenItIsDueNext(t *testing.T) {
	h := New(t)
	u := h.SignIn("vitamins")
	today := h.Me(u).Today
	tomorrow := addDays(t, today, 1)
	nine, err := wire.NewTimeOfDay(9, 0)
	require.NoError(t, err)
	daily := func(title string) wire.Task {
		return h.CreateTask(u, wire.TaskCreate{Title: title, DueDate: &today, DueTime: &nine,
			RRule: ptr("FREQ=DAILY"), RepeatMode: ptr("schedule")})
	}
	vitamin := daily("Take vitamin")
	h.Go("/")
	h.WaitVisible(Row("Take vitamin"))

	h.Click(Checkbox("Complete “Take vitamin”"))
	next := "Next due " + toastDate(tomorrow, today) + ", 09:00"
	h.WaitText(next)
	words := h.Text(undoToast())
	assert.Contains(t, words, "Completed “Take vitamin”")
	assert.Less(t, strings.Index(words, "Completed “Take vitamin”"), strings.Index(words, next),
		"the next date is under the title")
	// The toast's date is the one the row now shows, and the server holds.
	assert.Equal(t, toastDate(tomorrow, today), h.dueText("Take vitamin"))
	got := h.Task(u, vitamin.ID)
	require.NotNil(t, got.DueDate)
	assert.Equal(t, tomorrow, *got.DueDate)
	assert.Nil(t, got.CompletedAt, "a repeating task stays open")
	desktop := h.shapeOf(undoToast())
	assert.InDelta(t, 1, desktop.TitleLines, 0.1, "the title is one line")
	assert.InDelta(t, 1, desktop.DescriptionLines, 0.1, "the next date is one line")
	assert.False(t, desktop.DescriptionCut, "the next date is cut")

	// Axe with the toast showing: focus in the notifications holds its window.
	h.Press("F8")
	h.Axe("a completion's toast")

	h.Click(Button("Undo"))
	h.WaitText("Reopened “Take vitamin”")
	h.WaitText("Due today, 09:00")
	h.WaitNoText(next)
	h.waitUntil("the server to hold the reopen", func(context.Context) (bool, error) {
		got := h.Task(u, vitamin.ID)
		return got.DueDate != nil && *got.DueDate == today, nil
	})

	// A repeat whose rule has no more dates: done for good, and said so.
	until := strings.ReplaceAll(today.String(), "-", "")
	lease := h.CreateTask(u, wire.TaskCreate{Title: "Renew the lease", DueDate: &today,
		RRule: ptr("FREQ=DAILY;UNTIL=" + until), RepeatMode: ptr("schedule")})
	h.Go("/")
	h.Click(Checkbox("Complete “Renew the lease”"))
	h.WaitText("Repeats no more")
	assert.Contains(t, h.Text(undoToast()), "Completed “Renew the lease”")
	h.waitUntil("the server to complete it for good", func(context.Context) (bool, error) {
		return h.Task(u, lease.ID).CompletedAt != nil, nil
	})
	assert.NotContains(t, h.Text(undoToast()), "Next due")
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()

	// On a phone, a swipe, and a title too long for one line.
	long := "Take the vitamin D with breakfast, then the iron tablet with lunch"
	daily(long)
	h.Phone()
	h.Go("/")
	h.WaitVisible(Row(long))
	h.Swipe(Row(long), 200)
	h.WaitText(next)
	toast := undoToast()
	assert.Contains(t, h.Text(toast), next)
	phone := h.shapeOf(toast)
	assert.InDelta(t, 1, phone.TitleLines, 0.1, "the title is one line on a phone")
	assert.True(t, phone.TitleCut, "the long title is what is cut")
	assert.InDelta(t, 1, phone.DescriptionLines, 0.1, "the next date is one line on a phone")
	assert.False(t, phone.DescriptionCut, "the next date is cut on a phone")
	assert.GreaterOrEqual(t, phone.Left, 16.0-0.5, "the toast keeps the page's gutter")
	assert.LessOrEqual(t, phone.Right, float64(phoneWidth)-16+0.5, "the toast keeps the page's gutter")
	for _, e := range []El{Button("Undo"), Button("Dismiss")} {
		b := h.Box(e.Within(toast))
		assert.GreaterOrEqual(t, b.Width, minTarget, "%s is %.0f px wide", e, b.Width)
		assert.GreaterOrEqual(t, b.Height, minTarget, "%s is %.0f px high", e, b.Height)
	}
	h.Press("F8")
	h.Axe("a completion's toast, on a phone")
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}
