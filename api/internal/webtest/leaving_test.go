package webtest

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/wire"
)

// A value typed in a picker (the due time, a repeating task's ready lead)
// has no Save: it is saved as it is left, by Done or Back as by Enter, and
// Escape alone closes the picker with it unsent.
//
// And what closes a picker says whether its changes are kept: the Due
// picker, where everything chosen is saved at once, has Done; while it
// shows the repeat's form, which only its Save sends, it has Cancel.
func TestTypedValuesSaveAsTheyAreLeft(t *testing.T) {
	h := New(t)
	u := h.SignIn("leaver")
	me := h.Me(u)
	due := addDays(t, me.Today, 7)
	task := h.CreateTask(u, wire.TaskCreate{Title: "Water the garden", DueDate: &due,
		RRule: ptr("FREQ=WEEKLY"), RepeatMode: ptr("schedule"), ReadyLeadDays: ptr(2)})
	lead, clock := Field("Days before due"), Field("Due time")
	dueValue, readyValue := ValueButton("Due"), ValueButton("Ready")
	repeatsLine := RoleMatching("button", `^Repeats: `)
	readyLine := RoleMatching("button", `^Ready: `)
	held := func() wire.Task {
		t.Helper()
		h.WaitAPIIdle()
		return h.Task(u, task.ID)
	}
	holds := func(what string, cond func(wire.Task) bool) {
		t.Helper()
		h.waitUntil("the server to hold "+what, func(context.Context) (bool, error) {
			return cond(h.Task(u, task.ID)), nil
		})
	}
	leadIs := func(n int) func(wire.Task) bool {
		return func(x wire.Task) bool { return x.ReadyLeadDays != nil && *x.ReadyLeadDays == n }
	}
	timeIs := func(s string) func(wire.Task) bool {
		return func(x wire.Task) bool { return x.DueTime != nil && x.DueTime.String() == s }
	}

	h.Go("/task/" + task.ID.String())
	h.WaitVisible(Panel("Water the garden"))
	h.WaitSettled()

	// The lead, in its own picker: Escape leaves it unsent.
	ready := Dialog("Ready")
	h.Click(readyValue)
	h.WaitFocus(lead)
	assert.Zero(t, h.Count(Button("Save").Within(ready)), "the lead has no Save of its own")
	h.SetInputValue(lead, "5")
	h.Press("Escape")
	h.WaitGone(ready)
	h.WaitFocus(readyValue)
	got := held()
	require.NotNil(t, got.ReadyLeadDays)
	assert.Equal(t, 2, *got.ReadyLeadDays, "Escape sent the lead typed")
	// Enter saves it and closes the picker.
	h.Click(readyValue)
	h.WaitFocus(lead)
	assert.Equal(t, "2", h.Value(lead))
	h.SetInputValue(lead, "5")
	h.Press("Enter")
	h.WaitGone(ready)
	holds("the lead entered", leadIs(5))

	// The time, in the Due picker: Escape leaves it unsent, Done saves it.
	picker := Dialog("Due")
	h.Click(dueValue)
	h.WaitVisible(picker)
	h.SetInputValue(clock, "09:30")
	h.Press("Escape")
	h.WaitGone(picker)
	h.WaitFocus(dueValue)
	assert.Nil(t, held().DueTime, "Escape sent the time typed")
	h.Click(dueValue)
	h.WaitVisible(picker)
	assert.Empty(t, h.Value(clock))
	h.SetInputValue(clock, "09:30")
	h.Click(Button("Done").Within(picker))
	h.WaitGone(picker)
	holds("the time left typed", timeIs("09:30"))

	// The lead, in the Due picker's place: Back saves it.
	h.Click(dueValue)
	h.WaitVisible(picker)
	h.Click(readyLine.Within(picker))
	h.WaitFocus(lead)
	h.SetInputValue(lead, "4")
	h.Click(Button("Back").Within(picker))
	h.WaitFocus(readyLine.Within(picker))
	holds("the lead left typed", leadIs(4))

	// The repeat's form there is only drafted: no Done while it shows.
	done := Button("Done").Within(picker)
	h.WaitVisible(done)
	h.Click(repeatsLine.Within(picker))
	h.WaitVisible(Button("Save").Within(picker))
	h.WaitGone(done)
	h.Click(ListOption("Every day").Within(picker))
	h.Click(Button("Cancel").Within(picker))
	h.WaitVisible(done)
	h.Click(done)
	h.WaitGone(picker)
	got = held()
	require.NotNil(t, got.RRule)
	assert.Equal(t, "FREQ=WEEKLY", *got.RRule, "a repeat drafted and cancelled was sent")

	// On a phone each picker is a sheet, whose word at its top closes it.
	h.Phone()
	h.Go("/task/" + task.ID.String())
	sheet := Dialog("Water the garden")
	h.WaitVisible(sheet)
	h.WaitSettled()
	h.Click(readyValue.Within(sheet))
	h.WaitVisible(ready)
	h.SetInputValue(lead, "6")
	h.Click(Button("Done").Within(ready))
	h.WaitGone(ready)
	holds("the lead left typed on a phone", leadIs(6))
	// From the pill of a task with no lead too, whose picker stays the
	// person's to close once the lead shows; the task's sheet stays open
	// under it.
	h.Click(readyValue.Within(sheet))
	h.WaitVisible(ready)
	h.Click(Button("Clear").Within(ready))
	h.WaitGone(ready)
	h.Click(Button("Add a ready lead").Within(sheet))
	h.WaitVisible(ready)
	h.SetInputValue(lead, "3")
	h.Click(Button("Done").Within(ready))
	h.WaitGone(ready)
	holds("the lead left typed in its pill's picker", leadIs(3))
	h.WaitVisible(sheet)
	h.WaitFocus(readyValue.Within(sheet))

	h.Click(dueValue.Within(sheet))
	h.WaitVisible(picker)
	h.SetInputValue(clock, "10:45")
	h.Click(Button("Done").Within(picker))
	h.WaitGone(picker)
	holds("the time left typed on a phone", timeIs("10:45"))

	h.Click(dueValue.Within(sheet))
	h.WaitVisible(picker)
	h.WaitVisible(done)
	h.Click(repeatsLine.Within(picker))
	cancel := Button("Cancel").Within(picker)
	h.WaitVisible(cancel)
	h.WaitGone(done)
	h.Click(ListOption("Every day").Within(picker))
	h.Click(Button("Back").Within(picker))
	h.WaitVisible(done)
	h.WaitGone(cancel)
	h.Click(repeatsLine.Within(picker))
	h.WaitVisible(cancel)
	h.Click(ListOption("Every day").Within(picker))
	h.Click(cancel)
	h.WaitGone(picker)
	got = held()
	require.NotNil(t, got.RRule)
	assert.Equal(t, "FREQ=WEEKLY", *got.RRule, "a repeat drafted and cancelled was sent")
	h.RequireCleanConsole()
	h.RequireNoCSPViolations()
}
