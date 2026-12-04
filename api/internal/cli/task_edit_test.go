package cli

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/fakeapi"
	"github.com/eswan18/gray/api/wire"
)

// The requests edit makes, as apiEnv.calls shows them.
var (
	callGetMilk   = getCall("a3f9")
	callGetWater  = getCall("7c21")
	callPatchMilk = "PATCH " + actionPath(milkID, "")
	callPatchWtr  = "PATCH " + actionPath(waterID, "")
	callPutLabels = "PUT " + actionPath(milkID, "/labels")
	callMoveMilk  = "POST " + actionPath(milkID, "/move")
)

func patched(id string, rs ...fakeapi.Reply) func(*apiEnv) {
	return writeReply(http.MethodPatch, id, "", rs...)
}

func labelled(rs ...fakeapi.Reply) func(*apiEnv) {
	return writeReply(http.MethodPut, milkID, "/labels", rs...)
}

// inboxLabels answers GET Inbox's labels: errand and home.
func inboxLabels(s *apiEnv) {
	s.fake.Reply(http.MethodGet, labelsPath(fakeapi.Inbox.ID),
		fakeapi.OK([]wire.Label{label("errand", fakeapi.Inbox), label("home", fakeapi.Inbox)}))
}

func labelIDs(names ...string) string {
	ids := make([]string, len(names))
	for i, n := range names {
		ids[i] = `"` + fakeapi.LabelID(n).String() + `"`
	}
	return `{"label_ids":[` + strings.Join(ids, ",") + `]}`
}

func TestEdit(t *testing.T) {
	me := func(s *apiEnv) { s.replyMe() }
	bumpNext := func(t *wire.Task) { t.OverdueMode = "bump_next" }
	ok := fakeapi.OK(buyMilk())
	patchMilk := func(body string) map[string]string { return map[string]string{callPatchMilk: body} }
	patchWater := func(body string) map[string]string { return map[string]string{callPatchWtr: body} }
	put := func(body string) map[string]string { return map[string]string{callPutLabels: body} }
	long := strings.Repeat("ü", 501)
	rows := []actionRow{
		{name: "title", args: []string{"edit", "a3f9", "-t", "Buy oat milk"},
			before: all(taskReply("a3f9", buyMilk()), patched(milkID, fakeapi.OK(buyMilk(func(t *wire.Task) { t.Title = "Buy oat milk" })))),
			calls:  []string{callGetMilk, callPatchMilk}, bodies: patchMilk(`{"title":"Buy oat milk"}`),
			stdout: "  ✎ Buy oat milk   a3f9   changed: title\n"},
		{name: "title long form", args: []string{"edit", "a3f9", "--title", "Buy oat milk"},
			before: all(taskReply("a3f9", buyMilk()), patched(milkID, ok)),
			calls:  []string{callGetMilk, callPatchMilk}, bodies: patchMilk(`{"title":"Buy oat milk"}`)},
		{name: "due fri", args: []string{"edit", "a3f9", "--due", "fri"},
			before: all(taskReply("a3f9", buyMilk()), me, patched(milkID, fakeapi.OK(buyMilk(fakeapi.Due("2026-12-04"))))),
			calls:  []string{callGetMilk, callMe, callPatchMilk}, bodies: patchMilk(`{"due_date":"2026-12-04"}`),
			stdout: "  ✎ Buy milk   a3f9   changed: due\n"},
		{name: "due a date needs no today", args: []string{"edit", "a3f9", "--due", "2026-12-24"},
			before: all(taskReply("a3f9", buyMilk()), patched(milkID, ok)),
			calls:  []string{callGetMilk, callPatchMilk}, bodies: patchMilk(`{"due_date":"2026-12-24"}`)},
		{name: "due none", args: []string{"edit", "a3f9", "--due", "none"},
			before: all(taskReply("a3f9", buyMilk()), patched(milkID, fakeapi.OK(buyMilk(undated)))),
			calls:  []string{callGetMilk, callPatchMilk}, bodies: patchMilk(`{"due_date":null}`)},
		{name: "at", args: []string{"edit", "a3f9", "--at", "09:30"},
			before: all(taskReply("a3f9", buyMilk()), patched(milkID, ok)),
			calls:  []string{callGetMilk, callPatchMilk}, bodies: patchMilk(`{"due_time":"09:30"}`),
			stdout: "  ✎ Buy milk   a3f9   changed: time\n"},
		{name: "at none", args: []string{"edit", "a3f9", "--at", "none"},
			before: all(taskReply("a3f9", buyMilk()), patched(milkID, ok)),
			calls:  []string{callGetMilk, callPatchMilk}, bodies: patchMilk(`{"due_time":null}`)},
		{name: "priority", args: []string{"edit", "a3f9", "-p", "2"},
			before: all(taskReply("a3f9", buyMilk()), patched(milkID, ok)),
			calls:  []string{callGetMilk, callPatchMilk}, bodies: patchMilk(`{"priority":2}`)},
		{name: "note", args: []string{"edit", "a3f9", "-n", "the oat kind"},
			before: all(taskReply("a3f9", buyMilk()), patched(milkID, ok)),
			calls:  []string{callGetMilk, callPatchMilk}, bodies: patchMilk(`{"description":"the oat kind"}`),
			stdout: "  ✎ Buy milk   a3f9   changed: note\n"},
		{name: "note cleared", args: []string{"edit", "a3f9", "-n", ""},
			before: all(taskReply("a3f9", buyMilk()), patched(milkID, ok)),
			calls:  []string{callGetMilk, callPatchMilk}, bodies: patchMilk(`{"description":null}`)},
		{name: "every week on a one-off", args: []string{"edit", "a3f9", "--every", "week"},
			before: all(taskReply("a3f9", buyMilk()), patched(milkID, fakeapi.OK(buyMilk(fakeapi.Repeating("FREQ=WEEKLY", "schedule"))))),
			calls:  []string{callGetMilk, callPatchMilk}, bodies: patchMilk(`{"rrule":"FREQ=WEEKLY"}`),
			stdout: "  ✎ Buy milk   a3f9   changed: repeat\n"},
		{name: "every month on the 31st", args: []string{"edit", "a3f9", "--every", "month", "--due", "2027-01-31"},
			before: all(taskReply("a3f9", buyMilk()), patched(milkID, ok)),
			calls:  []string{callGetMilk, callPatchMilk}, bodies: patchMilk(`{"due_date":"2027-01-31","rrule":"FREQ=MONTHLY"}`),
			stderr: "warning: this task repeats on the 31st, so it skips the months that have no 31st " +
				"(the first is February 2027); --every month-end repeats on the last day of every month instead\n"},
		{name: "every year on a task due 29 February", args: []string{"edit", "a3f9", "--every", "year"},
			before: all(taskReply("a3f9", buyMilk(fakeapi.Due("2028-02-29"))), patched(milkID, ok)),
			calls:  []string{callGetMilk, callPatchMilk}, bodies: patchMilk(`{"rrule":"FREQ=YEARLY"}`),
			stderr: "warning: this task repeats on 29 February, so it repeats only in leap years (the first year it skips is 2029)\n"},
		{name: "every 12 months on the 31st skips none", args: []string{"edit", "a3f9", "--every", "12m", "--due", "2027-01-31"},
			before: all(taskReply("a3f9", buyMilk()), patched(milkID, ok)),
			calls:  []string{callGetMilk, callPatchMilk}, bodies: patchMilk(`{"due_date":"2027-01-31","rrule":"FREQ=MONTHLY;INTERVAL=12"}`)},
		{name: "every month on a repeating task", args: []string{"edit", "7c21", "--every", "month"},
			before: all(taskReply("7c21", waterPlants()), patched(waterID, fakeapi.OK(waterPlants()))),
			calls:  []string{callGetWater, callPatchWtr}, bodies: patchWater(`{"rrule":"FREQ=MONTHLY"}`)},
		{name: "every none on a bump_next task", args: []string{"edit", "7c21", "--every", "none"},
			before: all(taskReply("7c21", waterPlants(bumpNext)), patched(waterID, fakeapi.OK(waterPlants()))),
			calls:  []string{callGetWater, callPatchWtr},
			bodies: patchWater(`{"ready_lead_days":null,"rrule":null,"repeat_mode":null,"overdue_mode":"stay"}`),
			stderr: "note: overdue mode is now stay; only a repeating task can bump to its next occurrence\n"},
		{name: "every none with overdue", args: []string{"edit", "7c21", "--every", "none", "--overdue", "expire"},
			before: all(taskReply("7c21", waterPlants(bumpNext)), patched(waterID, fakeapi.OK(waterPlants()))),
			calls:  []string{callGetWater, callPatchWtr},
			bodies: patchWater(`{"ready_lead_days":null,"rrule":null,"repeat_mode":null,"overdue_mode":"expire"}`)},
		{name: "every none, overdue stay already", args: []string{"edit", "7c21", "--every", "none"},
			before: all(taskReply("7c21", waterPlants()), patched(waterID, fakeapi.OK(waterPlants()))),
			calls:  []string{callGetWater, callPatchWtr},
			bodies: patchWater(`{"ready_lead_days":null,"rrule":null,"repeat_mode":null}`)},
		{name: "rrule", args: []string{"edit", "7c21", "--rrule", "FREQ=MONTHLY;BYDAY=FR;BYSETPOS=-1"},
			before: all(taskReply("7c21", waterPlants()), patched(waterID, fakeapi.OK(waterPlants()))),
			calls:  []string{callGetWater, callPatchWtr}, bodies: patchWater(`{"rrule":"FREQ=MONTHLY;BYDAY=FR;BYSETPOS=-1"}`)},
		{name: "repeat mode", args: []string{"edit", "7c21", "--repeat-mode", "after-today"},
			before: all(taskReply("7c21", waterPlants()), patched(waterID, fakeapi.OK(waterPlants()))),
			calls:  []string{callGetWater, callPatchWtr}, bodies: patchWater(`{"repeat_mode":"after_today"}`)},
		{name: "overdue", args: []string{"edit", "7c21", "--overdue", "bump-next"},
			before: all(taskReply("7c21", waterPlants()), patched(waterID, fakeapi.OK(waterPlants()))),
			calls:  []string{callGetWater, callPatchWtr}, bodies: patchWater(`{"overdue_mode":"bump_next"}`)},
		{name: "ready a lead on a repeating task", args: []string{"edit", "7c21", "--ready", "2d"},
			before: all(taskReply("7c21", waterPlants()), patched(waterID, fakeapi.OK(waterPlants()))),
			calls:  []string{callGetWater, callPatchWtr}, bodies: patchWater(`{"ready_lead_days":2}`)},
		{name: "ready a date on a one-off", args: []string{"edit", "a3f9", "--ready", "fri"},
			before: all(taskReply("a3f9", buyMilk()), me, patched(milkID, ok)),
			calls:  []string{callGetMilk, callMe, callPatchMilk}, bodies: patchMilk(`{"ready_date":"2026-12-04"}`)},
		{name: "ready none on a one-off", args: []string{"edit", "a3f9", "--ready", "none"},
			before: all(taskReply("a3f9", buyMilk()), patched(milkID, ok)),
			calls:  []string{callGetMilk, callPatchMilk}, bodies: patchMilk(`{"ready_date":null}`)},
		{name: "ready none on a repeating task", args: []string{"edit", "7c21", "--ready", "none"},
			before: all(taskReply("7c21", waterPlants()), patched(waterID, fakeapi.OK(waterPlants()))),
			calls:  []string{callGetWater, callPatchWtr}, bodies: patchWater(`{"ready_lead_days":null}`)},
		{name: "ready a lead on a task made repeating", args: []string{"edit", "a3f9", "--every", "week", "--ready", "2d"},
			before: all(taskReply("a3f9", buyMilk()), patched(milkID, ok)),
			calls:  []string{callGetMilk, callPatchMilk}, bodies: patchMilk(`{"ready_lead_days":2,"rrule":"FREQ=WEEKLY"}`)},
		{name: "ready a date on a task that stops repeating", args: []string{"edit", "7c21", "--every", "none", "--ready", "2026-12-24"},
			before: all(taskReply("7c21", waterPlants()), patched(waterID, fakeapi.OK(waterPlants()))),
			calls:  []string{callGetWater, callPatchWtr},
			bodies: patchWater(`{"ready_date":"2026-12-24","ready_lead_days":null,"rrule":null,"repeat_mode":null}`)},
		{name: "ready a lead on a one-off", args: []string{"edit", "a3f9", "--ready", "2d"}, before: taskReply("a3f9", buyMilk()),
			calls: []string{callGetMilk}, code: ExitUsage},
		{name: "ready a date on a repeating task", args: []string{"edit", "7c21", "--ready", "fri"},
			before: taskReply("7c21", waterPlants()), calls: []string{callGetWater}, code: ExitUsage},
		{name: "ready not understood", args: []string{"edit", "a3f9", "--ready", "soon"}, code: ExitUsage},
		{name: "labels set", args: []string{"edit", "a3f9", "--label", "home", "--label", "errand"},
			before: all(taskReply("a3f9", buyMilk()), inboxLabels, labelled(fakeapi.OK(buyMilk(fakeapi.Labels("home", "errand"))))),
			calls:  []string{callGetMilk, callInboxLabel, callPutLabels}, bodies: put(labelIDs("home", "errand")),
			stdout: "  ✎ Buy milk   a3f9   changed: labels\n"},
		{name: "labels none", args: []string{"edit", "a3f9", "--label", "none"},
			before: all(taskReply("a3f9", buyMilk()), labelled(fakeapi.OK(buyMilk(fakeapi.Labels())))),
			calls:  []string{callGetMilk, callPutLabels}, bodies: put(`{"label_ids":[]}`)},
		{name: "labels none and another", args: []string{"edit", "a3f9", "--label", "none", "--label", "home"}, code: ExitUsage},
		{name: "add a label", args: []string{"edit", "a3f9", "--add-label", "home"},
			before: all(taskReply("a3f9", buyMilk()), inboxLabels, labelled(fakeapi.OK(buyMilk(fakeapi.Labels("errand", "home"))))),
			calls:  []string{callGetMilk, callInboxLabel, callPutLabels}, bodies: put(labelIDs("errand", "home"))},
		{name: "add a label it has", args: []string{"edit", "a3f9", "--add-label", "Errand"},
			before: all(taskReply("a3f9", buyMilk()), inboxLabels, labelled(fakeapi.OK(buyMilk()))),
			calls:  []string{callGetMilk, callInboxLabel, callPutLabels}, bodies: put(labelIDs("errand"))},
		{name: "remove a label", args: []string{"edit", "a3f9", "--rm-label", "errand"},
			before: all(taskReply("a3f9", buyMilk()), labelled(fakeapi.OK(buyMilk(fakeapi.Labels())))),
			calls:  []string{callGetMilk, callPutLabels}, bodies: put(`{"label_ids":[]}`)},
		{name: "remove one of two, keeping order", args: []string{"edit", "a3f9", "--rm-label", "home"},
			before: all(taskReply("a3f9", buyMilk(fakeapi.Labels("home", "errand", "car"))), labelled(fakeapi.OK(buyMilk()))),
			calls:  []string{callGetMilk, callPutLabels}, bodies: put(labelIDs("errand", "car"))},
		{name: "add and remove", args: []string{"edit", "a3f9", "--add-label", "home", "--rm-label", "errand"},
			before: all(taskReply("a3f9", buyMilk()), inboxLabels, labelled(fakeapi.OK(buyMilk(fakeapi.Labels("home"))))),
			calls:  []string{callGetMilk, callInboxLabel, callPutLabels}, bodies: put(labelIDs("home"))},
		{name: "remove a label it has not", args: []string{"edit", "a3f9", "--rm-label", "nope"},
			before: taskReply("a3f9", buyMilk()), calls: []string{callGetMilk}, code: ExitFailure,
			stderr: `error: the task has no label "nope"`},
		{name: "add a label the project has not", args: []string{"edit", "a3f9", "--add-label", "urgent"},
			before: all(taskReply("a3f9", buyMilk()), inboxLabels), calls: []string{callGetMilk, callInboxLabel}, code: ExitFailure,
			stderr: `no label "urgent" in project Inbox; create it with: gray label add urgent --project Inbox`},
		{name: "add and remove the same", args: []string{"edit", "a3f9", "--add-label", "home", "--rm-label", "HOME"}, code: ExitUsage},
		{name: "label and add-label", args: []string{"edit", "a3f9", "--label", "x", "--add-label", "y"}, code: ExitUsage},
		{name: "label and rm-label", args: []string{"edit", "a3f9", "--label", "x", "--rm-label", "y"}, code: ExitUsage},
		{name: "too many labels", args: append([]string{"edit", "a3f9"}, strings.Split(strings.Repeat("-l a ", 51), " ")[:102]...),
			code: ExitUsage},
		{name: "nothing to change", args: []string{"edit", "a3f9"}, code: ExitUsage, stderr: "nothing to change"},
		{name: "no reference", args: []string{"edit", "--due", "fri"}, code: ExitUsage},
		{name: "two references", args: []string{"edit", "a3f9", "7c21", "-t", "x"}, code: ExitUsage},
		{name: "malformed reference", args: []string{"edit", "a3f", "-t", "x"}, code: ExitUsage},
		{name: "an empty title", args: []string{"edit", "a3f9", "-t", " "}, code: ExitUsage},
		{name: "a title too long", args: []string{"edit", "a3f9", "-t", long}, code: ExitUsage},
		{name: "a note too long", args: []string{"edit", "a3f9", "-n", strings.Repeat("ü", 20001)}, code: ExitUsage},
		{name: "a bad priority", args: []string{"edit", "a3f9", "-p", "0"}, code: ExitUsage},
		{name: "a bad time", args: []string{"edit", "a3f9", "--at", "25:00"}, code: ExitUsage},
		{name: "a bad date", args: []string{"edit", "a3f9", "--due", "someday"}, code: ExitUsage},
		{name: "every and rrule", args: []string{"edit", "a3f9", "--every", "week", "--rrule", "FREQ=DAILY"}, code: ExitUsage},
		{name: "every that would never repeat", args: []string{"edit", "a3f9", "--every", "175y"},
			before: taskReply("a3f9", buyMilk()), calls: []string{callGetMilk}, code: ExitUsage},
		{name: "due and labels, the labels refused", args: []string{"edit", "a3f9", "--due", "fri", "--label", "home"},
			before: all(taskReply("a3f9", buyMilk()), me, inboxLabels, patched(milkID, fakeapi.OK(buyMilk(fakeapi.Due("2026-12-04")))),
				labelled(invalid("Invalid request", map[string][]string{"label_ids": {"a task may have at most 50 labels"}}))),
			calls: []string{callGetMilk, callMe, callInboxLabel, callPatchMilk, callPutLabels}, code: ExitFailure,
			bodies: map[string]string{callPatchMilk: `{"due_date":"2026-12-04"}`, callPutLabels: labelIDs("home")},
			stdout: "  ✎ Buy milk   a3f9   changed: due\n",
			stderr: "error: Applied: due. Not applied: labels: Invalid request.\n  --label: a task may have at most 50 labels\n"},
		{name: "due and labels, the labels timed out twice", args: []string{"edit", "a3f9", "--due", "2026-12-04", "--add-label", "home"},
			before: all(taskReply("a3f9", buyMilk()), inboxLabels, patched(milkID, fakeapi.OK(buyMilk(fakeapi.Due("2026-12-04")))),
				labelled(timeout(), timeout())),
			calls: []string{callGetMilk, callInboxLabel, callPatchMilk, callPutLabels, callPutLabels}, code: ExitFailure,
			stdout: "  ✎ Buy milk   a3f9   changed: due\n",
			stderr: "error: Applied: due. Setting the labels timed out and may or may not have happened; check with gray show a3f9.\n"},
		{name: "due and labels", args: []string{"edit", "a3f9", "--due", "fri", "--label", "home"},
			before: all(taskReply("a3f9", buyMilk()), me, inboxLabels, patched(milkID, fakeapi.OK(buyMilk(fakeapi.Due("2026-12-04")))),
				labelled(fakeapi.OK(buyMilk(fakeapi.Due("2026-12-04"), fakeapi.Labels("home"))))),
			calls:  []string{callGetMilk, callMe, callInboxLabel, callPatchMilk, callPutLabels},
			stdout: "  ✎ Buy milk   a3f9   changed: due, labels\n"},
		{name: "the patch refused, labels not sent", args: []string{"edit", "a3f9", "--due", "2026-12-04", "--label", "home"},
			before: all(taskReply("a3f9", buyMilk()), inboxLabels,
				patched(milkID, invalid("Invalid request", map[string][]string{"due_date": {"due_date must be on or before 2200-12-31"}}))),
			calls: []string{callGetMilk, callInboxLabel, callPatchMilk}, code: ExitFailure,
			stderr: "error: Invalid request\n  --due: due_date must be on or before 2200-12-31\nNothing was changed.\n"},
		{name: "the patch refused", args: []string{"edit", "a3f9", "--due", "2026-12-04"},
			before: all(taskReply("a3f9", buyMilk()),
				patched(milkID, invalid("Invalid request", map[string][]string{"due_date": {"due_date must be on or before 2200-12-31"}}))),
			calls: []string{callGetMilk, callPatchMilk}, code: ExitFailure,
			stderr: "error: Invalid request\n  --due: due_date must be on or before 2200-12-31\n"},
		{name: "timeout twice", args: []string{"edit", "a3f9", "--due", "fri"},
			before: all(taskReply("a3f9", buyMilk()), me, patched(milkID, timeout(), timeout())),
			calls:  []string{callGetMilk, callMe, callPatchMilk, callPatchMilk}, code: ExitFailure},
		{name: "timeout then done", args: []string{"edit", "a3f9", "-t", "x"},
			before: all(taskReply("a3f9", buyMilk()), patched(milkID, timeout(), ok)),
			calls:  []string{callGetMilk, callPatchMilk, callPatchMilk}},
		{name: "everything", args: []string{"edit", "a3f9", "-t", "Pay rent", "--due", "2026-12-25", "--at", "08:00", "--every", "month",
			"--repeat-mode", "from-completion", "--overdue", "bump-today", "--ready", "1w", "-p", "2", "-n", "by transfer"},
			before: all(taskReply("a3f9", buyMilk()), patched(milkID, ok)),
			calls:  []string{callGetMilk, callPatchMilk},
			bodies: patchMilk(`{"title":"Pay rent","description":"by transfer","priority":2,"due_date":"2026-12-25","due_time":"08:00",` +
				`"ready_lead_days":7,"rrule":"FREQ=MONTHLY","repeat_mode":"from_completion","overdue_mode":"bump_today"}`),
			stdout: "  ✎ Buy milk   a3f9   changed: title, due, time, repeat, repeat mode, overdue, ready, priority, note\n"},
		{name: "json", args: []string{"edit", "a3f9", "-t", "x", "--json"},
			before: all(taskReply("a3f9", buyMilk()), patched(milkID, ok)), calls: []string{callGetMilk, callPatchMilk}},
		{name: "json with labels is the last answer", args: []string{"edit", "a3f9", "-t", "x", "--label", "none", "--json"},
			before: all(taskReply("a3f9", buyMilk()), patched(milkID, ok), labelled(fakeapi.OK(buyMilk(fakeapi.Labels())))),
			calls:  []string{callGetMilk, callPatchMilk, callPutLabels}},
		{name: "a hostile answer", args: []string{"edit", "a3f9", "-t", "x"},
			before: all(taskReply("a3f9", buyMilk()), patched(milkID, fakeapi.OK(buyMilk(func(t *wire.Task) {
				t.Title, t.ShortID = "x\x1b[2J\nerror: forged", "a3f9\x1b[5m"
			})))),
			calls: []string{callGetMilk, callPatchMilk}},
		{name: "width 80", args: []string{"edit", "a3f9", "--due", "2026-12-24", "--label", "home"}, env: widths(80),
			before: all(taskReply("a3f9", buyMilk()), inboxLabels, patched(milkID, ok),
				labelled(invalid("Invalid request", map[string][]string{"label_ids": {"label 7f3e is not a label of this task's project"}}))),
			calls: []string{callGetMilk, callInboxLabel, callPatchMilk, callPutLabels}, code: ExitFailure},
		{name: "width 40", args: []string{"edit", "a3f9", "--due", "2026-12-24", "--label", "home"}, env: widths(40),
			before: all(taskReply("a3f9", buyMilk()), inboxLabels, patched(milkID, ok),
				labelled(invalid("Invalid request", map[string][]string{"label_ids": {"label 7f3e is not a label of this task's project"}}))),
			calls: []string{callGetMilk, callInboxLabel, callPatchMilk, callPutLabels}, code: ExitFailure},
	}
	runActionRows(t, "TestEdit", rows)
}

// A rule given to --rrule whose day is not its due date's is not warned of,
// whether the edit gives the rule or the due date.
func TestEditWarnsOnlyOfWhatIsSkipped(t *testing.T) {
	for _, tt := range []struct {
		rule, due string
		args      []string
	}{
		{"FREQ=MONTHLY;BYMONTHDAY=15", "2027-01-31", []string{"--rrule", "FREQ=MONTHLY;BYMONTHDAY=15", "--due", "2027-01-31"}},
		{"FREQ=MONTHLY;BYDAY=-1FR", "2027-01-31", []string{"--rrule", "FREQ=MONTHLY;BYDAY=-1FR"}},
		{"FREQ=YEARLY;BYMONTH=3", "2028-02-29", []string{"--due", "2028-02-29"}},
	} {
		s := newAPIEnv(t)
		was := buyMilk(fakeapi.Due(tt.due), fakeapi.Repeating(tt.rule, "schedule"))
		s.fake.Reply(http.MethodGet, pathTasks+"/a3f9", fakeapi.OK(was))
		s.fake.Reply(http.MethodPatch, actionPath(milkID, ""), fakeapi.OK(was))
		r := s.run(append([]string{"edit", "a3f9"}, tt.args...)...)
		require.Equal(t, ExitOK, r.code, r.stderr)
		assert.Empty(t, r.stderr, "%v", tt.args)
	}
}

// A one-off task may have a ready date and a repeating one a lead, never
// the other way round, and a due time needs a due date (the server's
// rules): an edit that changes which kind the task is, or clears its due
// date, sends the whole change, carrying the ready date or lead over,
// counted from the due date the task ends with, so that the task is ready
// on the same day, and says what it did. --ready given says what it is.
func TestEditCarriesTheReadyOver(t *testing.T) {
	readyOn := func(s string) func(*wire.Task) {
		return func(t *wire.Task) {
			d, err := wire.ParseDate(s)
			if err != nil {
				panic(err)
			}
			t.ReadyDate = &d
		}
	}
	lead := func(days int) func(*wire.Task) { return func(t *wire.Task) { t.ReadyLeadDays = &days } }
	at := func(t *wire.Task) { t.DueTime = timeOfDay(t2("09:30")) }
	bumpNext := func(t *wire.Task) { t.OverdueMode = "bump_next" }
	const toLead = ", as a repeating task has no ready date\n"
	const toDate = ", as a one-off task has no lead\n"
	for _, tt := range []struct {
		name   string
		task   wire.Task
		args   []string
		body   string
		stderr string
	}{
		{"a ready date becomes a lead", buyMilk(fakeapi.Due("2027-01-10"), readyOn("2027-01-08")), []string{"--every", "week"},
			`{"ready_date":null,"ready_lead_days":2,"rrule":"FREQ=WEEKLY"}`,
			"note: the ready date 2027-01-08 is now a lead (ready 2 days before each due date)" + toLead},
		{"by --rrule too", buyMilk(fakeapi.Due("2027-01-10"), readyOn("2027-01-09")), []string{"--rrule", "FREQ=DAILY"},
			`{"ready_date":null,"ready_lead_days":1,"rrule":"FREQ=DAILY"}`,
			"note: the ready date 2027-01-09 is now a lead (ready 1 day before each due date)" + toLead},
		{"counted from the new due date", buyMilk(fakeapi.Due("2027-01-10"), readyOn("2027-01-08")),
			[]string{"--every", "week", "--due", "2027-01-15"},
			`{"due_date":"2027-01-15","ready_date":null,"ready_lead_days":7,"rrule":"FREQ=WEEKLY"}`,
			"note: the ready date 2027-01-08 is now a lead (ready 7 days before each due date)" + toLead},
		{"a ready date on the due date", buyMilk(fakeapi.Due("2027-01-10"), readyOn("2027-01-10")), []string{"--every", "week"},
			`{"ready_date":null,"ready_lead_days":0,"rrule":"FREQ=WEEKLY"}`,
			"note: the ready date 2027-01-10 is now a lead (ready on each due date)" + toLead},
		{"a ready date after the due date", buyMilk(fakeapi.Due("2027-01-10"), readyOn("2027-01-12")), []string{"--every", "week"},
			`{"ready_date":null,"rrule":"FREQ=WEEKLY"}`,
			"note: the ready date 2027-01-12 was removed: it is after the due date, and a repeating task is ready a number " +
				"of days before each due date (give one with --ready)\n"},
		{"a ready date too long before", buyMilk(fakeapi.Due("2040-01-10"), readyOn("2027-01-08")), []string{"--every", "year"},
			`{"ready_date":null,"rrule":"FREQ=YEARLY"}`,
			"note: the ready date 2027-01-08 was removed: it is more than 3660 days before the due date, the longest lead " +
				"a repeating task may have (give one with --ready)\n"},
		{"a lead given", buyMilk(fakeapi.Due("2027-01-10"), readyOn("2027-01-08")), []string{"--every", "week", "--ready", "3d"},
			`{"ready_date":null,"ready_lead_days":3,"rrule":"FREQ=WEEKLY"}`, ""},
		{"no lead given", buyMilk(fakeapi.Due("2027-01-10"), readyOn("2027-01-08")), []string{"--every", "week", "--ready", "none"},
			`{"ready_date":null,"ready_lead_days":null,"rrule":"FREQ=WEEKLY"}`, ""},
		{"no ready date", buyMilk(fakeapi.Due("2027-01-10")), []string{"--every", "week"}, `{"rrule":"FREQ=WEEKLY"}`, ""},
		{"a lead becomes a ready date", waterPlants(lead(2)), []string{"--every", "none"},
			`{"ready_date":"2026-11-26","ready_lead_days":null,"rrule":null,"repeat_mode":null}`,
			"note: the lead (ready 2 days before each due date) is now the ready date 2026-11-26" + toDate},
		{"counted back from the new due date", waterPlants(lead(2)), []string{"--every", "none", "--due", "2027-01-10"},
			`{"due_date":"2027-01-10","ready_date":"2027-01-08","ready_lead_days":null,"rrule":null,"repeat_mode":null}`,
			"note: the lead (ready 2 days before each due date) is now the ready date 2027-01-08" + toDate},
		{"a lead of none days", waterPlants(lead(0)), []string{"--every", "none"},
			`{"ready_date":"2026-11-28","ready_lead_days":null,"rrule":null,"repeat_mode":null}`,
			"note: the lead (ready on each due date) is now the ready date 2026-11-28" + toDate},
		{"a lead with no due date left", waterPlants(lead(2)), []string{"--every", "none", "--due", "none"},
			`{"due_date":null,"ready_lead_days":null,"rrule":null,"repeat_mode":null}`,
			"note: the lead (ready 2 days before each due date) was removed: the task has no due date to count it back " +
				"from, and a one-off task has no lead (give a ready date with --ready)\n"},
		{"a lead that would fall before 1900", waterPlants(lead(10)), []string{"--every", "none", "--due", "1900-01-05"},
			`{"due_date":"1900-01-05","ready_lead_days":null,"rrule":null,"repeat_mode":null}`,
			"note: the lead (ready 10 days before each due date) was removed: counted back from the due date it would " +
				"fall before 1900-01-01 (give a ready date with --ready)\n"},
		{"a ready date given", waterPlants(lead(2)), []string{"--every", "none", "--ready", "2026-12-24"},
			`{"ready_date":"2026-12-24","ready_lead_days":null,"rrule":null,"repeat_mode":null}`, ""},
		{"bump_next and a lead", waterPlants(lead(2), bumpNext), []string{"--every", "none"},
			`{"ready_date":"2026-11-26","ready_lead_days":null,"rrule":null,"repeat_mode":null,"overdue_mode":"stay"}`,
			"note: overdue mode is now stay; only a repeating task can bump to its next occurrence\n" +
				"note: the lead (ready 2 days before each due date) is now the ready date 2026-11-26" + toDate},
		{"no lead", waterPlants(), []string{"--every", "none"},
			`{"ready_lead_days":null,"rrule":null,"repeat_mode":null}`, ""},
		{"a due date cleared takes its time", buyMilk(at), []string{"--due", "none"},
			`{"due_date":null,"due_time":null}`,
			"note: the due time 09:30 was removed too, as a task without a due date has no due time\n"},
		{"unless --at is given", buyMilk(at), []string{"--due", "none", "--at", "10:00"},
			`{"due_date":null,"due_time":"10:00"}`, ""},
		{"a due date changed keeps its time", buyMilk(at), []string{"--due", "2027-01-10"}, `{"due_date":"2027-01-10"}`, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := newAPIEnv(t)
			s.fake.Reply(http.MethodGet, pathTasks+"/"+tt.task.ShortID, fakeapi.OK(tt.task))
			s.fake.Reply(http.MethodPatch, actionPath(tt.task.ID.String(), ""), fakeapi.OK(tt.task))
			r := s.run(append([]string{"edit", tt.task.ShortID}, tt.args...)...)
			require.Equal(t, ExitOK, r.code, r.stderr)
			assert.Equal(t, tt.body, s.body(t, http.MethodPatch, actionPath(tt.task.ID.String(), "")))
			assert.Equal(t, tt.stderr, r.stderr)
		})
	}

	// A refused edit says nothing of what it would have carried over.
	s := newAPIEnv(t)
	s.fake.Reply(http.MethodGet, pathTasks+"/a3f9", fakeapi.OK(buyMilk(fakeapi.Due("2027-01-10"), readyOn("2027-01-08"))))
	s.fake.Reply(http.MethodPatch, actionPath(milkID, ""), invalid("Invalid request", map[string][]string{"rrule": {"no"}}))
	r := s.run("edit", "a3f9", "--every", "week")
	assert.Equal(t, ExitFailure, r.code)
	assert.NotContains(t, r.stderr, "note:")
}

func TestEditMovesWithP(t *testing.T) {
	projects := func(s *apiEnv) {
		s.fake.Reply(http.MethodGet, pathProjects, fakeapi.OK([]wire.Project{fakeapi.Inbox, fakeapi.Work}))
	}
	inWork := func(t *wire.Task) {
		t.ProjectID, t.ProjectName, t.Labels, t.LabelIDs = fakeapi.Work.ID, "Work", []string{}, []uuid.UUID{}
	}
	moved := fakeapi.OK(wire.MoveResult{Task: buyMilk(inWork), RemovedLabels: []string{"errand"}})
	ok := fakeapi.OK(buyMilk())
	move := func(rs ...fakeapi.Reply) func(*apiEnv) { return writeReply(http.MethodPost, milkID, "/move", rs...) }
	workBody := `{"project_id":"` + fakeapi.Work.ID.String() + `"}`
	const moveLine = "  → Buy milk moved to Work   labels removed: errand   (undo: gray move a3f9 --project Inbox; labels are not restored)\n"
	refusal := "error: --project cannot be combined with label flags: labels belong to a project, so a move removes them. " +
		"Move first (gray edit a3f9 -P work), then set labels (gray edit a3f9 --label …)\n"
	rows := []actionRow{
		{name: "a move alone", args: []string{"edit", "a3f9", "-P", "work"},
			before: all(taskReply("a3f9", buyMilk()), projects, move(moved)),
			calls:  []string{callGetMilk, callProjects, callMoveMilk}, bodies: map[string]string{callMoveMilk: workBody},
			stdout: moveLine},
		{name: "fields and a move", args: []string{"edit", "a3f9", "-P", "work", "-t", "Oat milk", "--due", "fri"},
			before: all(taskReply("a3f9", buyMilk()), func(s *apiEnv) { s.replyMe() }, projects,
				patched(milkID, fakeapi.OK(buyMilk(func(t *wire.Task) { t.Title = "Oat milk" }))), move(moved)),
			calls:  []string{callGetMilk, callMe, callProjects, callPatchMilk, callMoveMilk},
			bodies: map[string]string{callPatchMilk: `{"title":"Oat milk","due_date":"2026-12-04"}`, callMoveMilk: workBody},
			stdout: "  ✎ Oat milk   a3f9   changed: title, due\n" + moveLine},
		{name: "its own project", args: []string{"edit", "a3f9", "-P", "inbox"},
			before: all(taskReply("a3f9", buyMilk()), projects), calls: []string{callGetMilk, callProjects},
			stdout: "  = Buy milk is already in Inbox\n"},
		{name: "its own project and a title", args: []string{"edit", "a3f9", "-P", "inbox", "-t", "x"},
			before: all(taskReply("a3f9", buyMilk()), projects, patched(milkID, fakeapi.OK(buyMilk(func(t *wire.Task) { t.Title = "x" })))),
			calls:  []string{callGetMilk, callProjects, callPatchMilk},
			stdout: "  ✎ x   a3f9   changed: title\n  = x is already in Inbox\n"},
		{name: "no such project", args: []string{"edit", "a3f9", "-P", "nope", "-t", "x"},
			before: all(taskReply("a3f9", buyMilk()), projects), calls: []string{callGetMilk, callProjects}, code: ExitFailure,
			stderr: `error: no project named "nope" (see gray project list)` + "\n"},
		{name: "with --label", args: []string{"edit", "a3f9", "-P", "work", "--label", "home"}, code: ExitUsage, stderr: refusal},
		{name: "with --add-label", args: []string{"edit", "a3f9", "-P", "work", "--add-label", "home"}, code: ExitUsage, stderr: refusal},
		{name: "with --rm-label", args: []string{"edit", "a3f9", "-P", "work", "--rm-label", "errand"}, code: ExitUsage, stderr: refusal},
		{name: "the patch refused", args: []string{"edit", "a3f9", "-P", "work", "-t", "x"},
			before: all(taskReply("a3f9", buyMilk()), projects,
				patched(milkID, invalid("Invalid request", map[string][]string{"title": {"title must be at most 500 characters"}}))),
			calls: []string{callGetMilk, callProjects, callPatchMilk}, code: ExitFailure,
			stderr: "error: Invalid request\n  --title: title must be at most 500 characters\nNothing was changed.\n"},
		{name: "the patch timed out twice", args: []string{"edit", "a3f9", "-P", "work", "-t", "x"},
			before: all(taskReply("a3f9", buyMilk()), projects, patched(milkID, timeout(), timeout())),
			calls:  []string{callGetMilk, callProjects, callPatchMilk, callPatchMilk}, code: ExitFailure,
			stderr: "The move to Work was not attempted.\n"},
		{name: "the move not found", args: []string{"edit", "a3f9", "-P", "work", "-t", "x"},
			before: all(taskReply("a3f9", buyMilk()), projects, patched(milkID, fakeapi.OK(buyMilk(func(t *wire.Task) { t.Title = "x" }))),
				move(notFound)),
			calls: []string{callGetMilk, callProjects, callPatchMilk, callMoveMilk}, code: ExitFailure,
			stdout: "  ✎ x   a3f9   changed: title\n",
			stderr: "error: Applied: title. Not applied: the move to Work: no project \"Work\" was found (see gray project list).\n"},
		{name: "the move timed out", args: []string{"edit", "a3f9", "-P", "work", "-t", "x"},
			before: all(taskReply("a3f9", buyMilk()), projects, patched(milkID, fakeapi.OK(buyMilk(func(t *wire.Task) { t.Title = "x" }))),
				move(timeout())),
			calls: []string{callGetMilk, callProjects, callPatchMilk, callMoveMilk}, code: ExitFailure,
			stdout: "  ✎ x   a3f9   changed: title\n",
			stderr: "error: Applied: title. The move to Work timed out and may or may not have happened; check with gray show a3f9.\n"},
		{name: "the move refused with a conflict", args: []string{"edit", "a3f9", "-P", "work"},
			before: all(taskReply("a3f9", buyMilk()), projects, move(fakeapi.Err(http.StatusConflict, "CONFLICT", "The task has changed", nil))),
			calls:  []string{callGetMilk, callProjects, callMoveMilk}, code: ExitFailure, stderr: "error: The task has changed\n"},
		{name: "the move alone timed out", args: []string{"edit", "a3f9", "-P", "work"},
			before: all(taskReply("a3f9", buyMilk()), projects, move(timeout())),
			calls:  []string{callGetMilk, callProjects, callMoveMilk}, code: ExitFailure,
			stderr: "the task may or may not have been moved.\nRequest id: fake-3\nCheck with: gray show a3f9\n"},
		{name: "by full id", args: []string{"edit", "a3f9", "-P", fakeapi.Work.ID.String()},
			before: all(taskReply("a3f9", buyMilk()), move(moved)), calls: []string{callGetMilk, callMoveMilk},
			bodies: map[string]string{callMoveMilk: workBody}, stdout: moveLine},
		{name: "json", args: []string{"edit", "a3f9", "-P", "work", "-t", "x", "--json"},
			before: all(taskReply("a3f9", buyMilk()), projects, patched(milkID, ok), move(moved)),
			calls:  []string{callGetMilk, callProjects, callPatchMilk, callMoveMilk}},
		{name: "width 40", args: []string{"edit", "a3f9", "-P", "work", "-t", "x"}, env: widths(40),
			before: all(taskReply("a3f9", buyMilk()), projects, patched(milkID, fakeapi.OK(buyMilk(func(t *wire.Task) { t.Title = "x" }))),
				move(notFound)),
			calls: []string{callGetMilk, callProjects, callPatchMilk, callMoveMilk}, code: ExitFailure},
	}
	runActionRows(t, "TestEditMovesWithP", rows)
}

// The half-applied message never claims a move that did not happen, and
// never says the outcome is unknown twice.
func TestEditHalfAppliedSaysWhatWasApplied(t *testing.T) {
	s := newAPIEnv(t)
	s.fake.Reply(http.MethodGet, pathTasks+"/a3f9", fakeapi.OK(buyMilk()))
	s.fake.Reply(http.MethodGet, pathProjects, fakeapi.OK([]wire.Project{fakeapi.Inbox, fakeapi.Work}))
	s.fake.Reply(http.MethodPatch, actionPath(milkID, ""), fakeapi.OK(buyMilk()))
	s.fake.Reply(http.MethodPost, actionPath(milkID, "/move"), timeout())
	r := s.run("edit", "a3f9", "-P", "work", "-t", "x", "--due", "2026-12-04")
	assert.Equal(t, ExitFailure, r.code)
	assert.Equal(t, "error: Applied: title, due. The move to Work timed out and may or may not have happened; "+
		"check with gray show a3f9.\n", r.stderr)
	assert.Equal(t, 1, strings.Count(r.stderr, "may or may not"))
	assert.NotContains(t, r.stdout, "moved to")
}

func TestEditJSONIsTheServersBytes(t *testing.T) {
	s := newAPIEnv(t)
	s.fake.Reply(http.MethodGet, pathTasks+"/a3f9", fakeapi.OK(buyMilk()))
	body, reply := raw(t, buyMilk(func(t *wire.Task) { t.Title = "x\x1b[31m" }))
	s.fake.Reply(http.MethodPatch, actionPath(milkID, ""), reply)
	r := s.run("edit", "a3f9", "-t", "x", "--json")
	require.Equal(t, ExitOK, r.code, r.stderr)
	assert.Equal(t, string(body), r.stdout)
	assert.Empty(t, r.stderr)
}
