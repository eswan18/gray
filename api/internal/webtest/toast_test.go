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

// notifications is the toasts' region, Radix's, which F8 reaches.
var notifications = Region("Notifications (F8)")

// holdToasts presses F8, as a keyboard user does to reach Undo, and waits
// until focus is in the notifications. While it stays there every toast is
// held (ui/toast.tsx's usePause, and Radix's own pause): no undo window
// runs, and no toast's own duration either, however slow the steps after
// it.
func (tab *Tab) holdToasts() {
	tab.t.Helper()
	tab.Press("F8")
	tab.WaitFocusWithin(notifications)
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
// "Next due <tomorrow>, 09:00", the date the server holds, while its row
// stays completed until the window closes; its Undo says the date it is due on again; a repeat whose rule has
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
	// The toast's date is the one the server holds; the row stays as
	// ticked, completed, while Undo is offered.
	assert.Equal(t, "true", h.State(Checkbox("Complete “Take vitamin”"))["checked"])
	got := h.Task(u, vitamin.ID)
	require.NotNil(t, got.DueDate)
	assert.Equal(t, tomorrow, *got.DueDate)
	assert.Nil(t, got.CompletedAt, "a repeating task stays open")
	desktop := h.shapeOf(undoToast())
	assert.InDelta(t, 1, desktop.TitleLines, 0.1, "the title is one line")
	assert.InDelta(t, 1, desktop.DescriptionLines, 0.1, "the next date is one line")
	assert.False(t, desktop.DescriptionCut, "the next date is cut")

	// Axe with the toast showing: focus in the notifications holds its window.
	h.holdToasts()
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
	h.holdToasts()
	h.Axe("a completion's toast, on a phone")
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}

// overlaps says whether boxes a and b share any area.
func (a Box) overlaps(b Box) bool {
	return a.X < b.X+b.Width && b.X < a.X+a.Width && a.Y < b.Y+b.Height && b.Y < a.Y+a.Height
}

// onTop says whether the element drawn at the middle of e's box, the one a
// tap there reaches, is e or inside it.
func (tab *Tab) onTop(e El) bool {
	tab.t.Helper()
	var top bool
	tab.measure(e, `function () {
		const r = this.getBoundingClientRect();
		const hit = document.elementFromPoint(r.x + r.width / 2, r.y + r.height / 2);
		return hit !== null && this.contains(hit);
	}`, &top)
	return top
}

// TestToastsLieAtTheTopOfAPhone (web design 9, "Toasts"): on a phone a
// toast lies at the top, just under the header, as wide as the page's
// gutters leave, wholly on screen and clear of the header's controls and of
// the add button, which stays where it is; with the page scrolled it goes up
// with the header, to the top gutter. Over the add sheet it lies above the
// sheet, clear of its header, and its Undo works and closes no sheet. Axe
// finds nothing with one shown. On desktop it lies at the bottom left, as
// before.
func TestToastsLieAtTheTopOfAPhone(t *testing.T) {
	h := New(t)
	u := h.SignIn("toptoasts")
	today := h.Me(u).Today
	rent := h.CreateTask(u, wire.TaskCreate{Title: "Pay rent", DueDate: &today})
	// Enough rows to scroll the page.
	for i := 1; i <= 20; i++ {
		h.CreateTask(u, wire.TaskCreate{Title: fmt.Sprintf("Errand %02d", i), DueDate: &today})
	}
	h.Phone()
	h.Go("/")
	h.WaitVisible(Row("Pay rent"))
	h.WaitSettled()
	add := Button("Add a task")
	addAt := h.Box(add)
	const gap = 8.0

	// Under the header, the gutters' width, clear of the header's controls
	// and the add button.
	h.Click(Checkbox("Complete “Pay rent”"))
	h.WaitText("Completed “Pay rent”")
	toast := undoToast()
	h.WaitStill()
	header, at := h.Box(Role("banner", "")), h.Box(toast)
	assert.InDelta(t, header.Y+header.Height+gap, at.Y, 1, "the toast lies just under the header")
	assert.InDelta(t, 16, at.X, 0.5, "the toast keeps the page's left gutter")
	assert.InDelta(t, phoneWidth-32, at.Width, 0.5, "the toast is as wide as the gutters leave")
	assert.LessOrEqual(t, at.Y+at.Height, float64(phoneHeight), "the toast is wholly on screen")
	for _, e := range []El{Button("Search"), Button("Account"), Button("Go to: Overview"), add} {
		assert.False(t, at.overlaps(h.Box(e)), "the toast covers %s", e)
	}
	assert.Equal(t, addAt, h.Box(add), "the add button moved for the toast")
	// A title of one line is level with Undo beside it, whose target is
	// taller: measured by the text's own box, not its block's.
	var mid struct{ Title, Undo float64 }
	h.Eval(`(() => {
		const li = [...document.querySelectorAll("li")].find((e) => e.textContent.includes("Completed “Pay rent”"));
		const range = document.createRange();
		const walker = document.createTreeWalker(li, NodeFilter.SHOW_TEXT);
		let title = null;
		for (let n = walker.nextNode(); n; n = walker.nextNode()) if (n.data.includes("Completed")) title = n;
		range.selectNodeContents(title);
		const t = range.getBoundingClientRect();
		const u = [...li.querySelectorAll("button")].find((b) => b.textContent.trim() === "Undo").getBoundingClientRect();
		return { Title: t.top + t.height / 2, Undo: u.top + u.height / 2 };
	})()`, &mid)
	assert.InDelta(t, mid.Undo, mid.Title, 1.5, "the title is level with Undo")

	// The add sheet opened from the button, the toast still showing: above
	// the sheet and clear of its header, its Undo in reach.
	h.Click(add)
	sheet := Dialog("Add a task")
	h.WaitVisible(sheet)
	h.waitUntil("the toast under the highest a sheet's header reaches", func(context.Context) (bool, error) {
		return h.Box(toast).Y >= sheetGap+65+gap-1, nil
	})
	at = h.Box(toast)
	assert.InDelta(t, sheetGap+65+gap, at.Y, 1, "with a sheet open the toast lies under the band of its header")
	for _, e := range []El{Button("Close").Within(sheet), Heading("Add a task").Within(sheet)} {
		assert.False(t, at.overlaps(h.Box(e)), "the toast covers the sheet's %s", e)
	}
	assert.True(t, h.onTop(toast), "the toast is drawn under the sheet")
	h.Click(Button("Undo").Within(toast))
	h.WaitText("Reopened “Pay rent”")
	h.waitUntil("the server to hold the reopen", func(context.Context) (bool, error) {
		return h.Task(u, rent.ID).CompletedAt == nil, nil
	})
	h.WaitVisible(sheet)
	h.Click(Button("Close").Within(sheet))
	h.WaitGone(sheet)

	// Another, held (the notifications focused): axe; then the page
	// scrolled, the toast goes up with the header to the top gutter, and
	// comes back down under it, held all the while. The reopen's toast goes
	// first, on its own: the hold would keep it too, and the new toast would
	// lie under it.
	h.WaitNoText("Reopened “Pay rent”")
	h.Click(Checkbox("Complete “Errand 01”"))
	h.WaitText("Completed “Errand 01”")
	h.holdToasts()
	h.Axe("a toast at the top of a phone")
	h.Eval(`window.scrollTo(0, 600), window.scrollY`, new(float64))
	h.waitUntil("the toast at the top gutter, the header scrolled away", func(context.Context) (bool, error) {
		b := h.Box(toast)
		return b.Y > gap-1 && b.Y < gap+1, nil
	})
	assert.Equal(t, addAt, h.Box(add), "the add button moved as the page scrolled")
	h.Eval(`window.scrollTo(0, 0), window.scrollY`, new(float64))
	h.waitUntil("the toast under the header again", func(context.Context) (bool, error) {
		b, hd := h.Box(toast), h.Box(Role("banner", ""))
		return b.Y > hd.Y+hd.Height+gap-1 && b.Y < hd.Y+hd.Height+gap+1, nil
	})
	assert.True(t, h.HasFocusWithin(notifications), "focus left the notifications, and the toast's hold, as the page scrolled")
	h.Click(Button("Dismiss").Within(toast))
	h.WaitGone(toast)
	assert.Equal(t, addAt, h.Box(add), "the add button moved once the toast went")

	// Desktop: the bottom left, as before.
	d := h.NewTab()
	du := d.SignIn("toptoasts-desktop")
	dtoday := h.Me(du).Today
	h.CreateTask(du, wire.TaskCreate{Title: "Pay the gas bill", DueDate: &dtoday})
	d.Go("/")
	d.WaitVisible(Row("Pay the gas bill"))
	d.Click(Checkbox("Complete “Pay the gas bill”"))
	d.WaitText("Completed “Pay the gas bill”")
	d.WaitStill()
	b := d.Box(undoToast())
	assert.InDelta(t, 24, b.X, 0.5, "on desktop the toast lies at the left")
	assert.InDelta(t, desktopHeight-24, b.Y+b.Height, 0.5, "on desktop the toast lies at the bottom")
	assert.InDelta(t, 360, b.Width, 0.5, "on desktop the toast is 360 px wide")
	h.RequireNoCSPViolations()
	h.RequireCleanConsole()
}
