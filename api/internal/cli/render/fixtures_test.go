package render

import (
	"strings"
	"testing"
	"time"
	_ "time/tzdata" // the tests load zones whatever the machine has; the binary does not embed them

	"github.com/google/uuid"

	"github.com/eswan18/gray/api/wire"
)

// The fixtures: today is 2026-12-01, a Tuesday, in the account's zone.

var today = mustDate("2026-12-01")

func mustDate(s string) wire.Date {
	d, err := wire.ParseDate(s)
	if err != nil {
		panic(err)
	}
	return d
}

func datePtr(s string) *wire.Date {
	d := mustDate(s)
	return &d
}

func timeOfDay(s string) *wire.TimeOfDay {
	t, err := wire.ParseTimeOfDay(s)
	if err != nil {
		panic(err)
	}
	return &t
}

func ptr[T any](v T) *T { return &v }

// idFor makes a task's id from its short id, so that the fixtures are
// fixed: a3f9 is a3f90000-0000-4000-8000-000000000000. A short id's other
// characters (a hostile fixture's) are left out.
func idFor(short string) uuid.UUID {
	hex := strings.Map(func(r rune) rune {
		if strings.ContainsRune("0123456789abcdef", r) {
			return r
		}
		return -1
	}, short)
	hex += strings.Repeat("0", 32-len(hex))
	return uuid.MustParse(hex[:8] + "-" + hex[8:12] + "-4" + hex[13:16] + "-8" + hex[17:20] + "-" + hex[20:])
}

var (
	inbox     = uuid.MustParse("0b1e5c2a-0000-4000-8000-00000000000a")
	work      = uuid.MustParse("7f3c0d11-0000-4000-8000-00000000000b")
	createdAt = time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)
	updatedAt = time.Date(2026, 12, 1, 10, 15, 0, 0, time.UTC)
	author    = uuid.MustParse("3f9a12bc-5d6e-4f70-8a9b-0c1d2e3f4a5b")
	me        = uuid.MustParse("e7e7e7e7-0000-4000-8000-000000000001")
)

// task is a one-off open task in Inbox, priority 4, changed by opts.
func task(short, title string, opts ...func(*wire.Task)) wire.Task {
	t := wire.Task{
		ID: idFor(short), ShortID: short, ProjectID: inbox, ProjectName: "Inbox", Title: title,
		Priority: 4, OverdueMode: "stay", Labels: []string{}, LabelIDs: []uuid.UUID{}, IsReady: true,
		CreatedBy: me, CreatedAt: createdAt, UpdatedAt: updatedAt,
	}
	for _, o := range opts {
		o(&t)
	}
	return t
}

func due(s string) func(*wire.Task) {
	return func(t *wire.Task) { t.DueDate = datePtr(s) }
}

func priority(p int) func(*wire.Task) { return func(t *wire.Task) { t.Priority = p } }

func labels(names ...string) func(*wire.Task) {
	return func(t *wire.Task) {
		t.Labels = names
		for i := range names {
			t.LabelIDs = append(t.LabelIDs, uuid.MustParse("1abe1000-0000-4000-8000-00000000000"+string(rune('0'+i))))
		}
	}
}

func overdue(t *wire.Task) { t.IsOverdue = true }

func weekly(t *wire.Task) {
	t.RRule = ptr("FREQ=WEEKLY")
	t.RepeatMode = ptr("schedule")
	t.IsRecurring = true
}

// note gives a task the description (its note) s.
func note(s string) func(*wire.Task) {
	return func(t *wire.Task) { t.Description = &s }
}

// someday is 120 characters long.
var someday = "Someday: " + strings.Repeat("learn to play the cello well enough for a quartet, ", 3)[:111]

// planTasks are the plan's six fixtures.
func planTasks() []wire.Task {
	return []wire.Task{
		task("a3f9", "Buy milk", due("2026-12-02")),
		task("7c21", "Water plants", due("2026-12-05"), weekly),
		task("e80b", "File taxes", due("2026-12-15"), priority(1), labels("money", "home")),
		task("0d4c", "Renew passport", due("2027-04-15")),
		task("91aa", "Call bank", due("2026-11-28"), overdue, priority(2)),
		task("5b3e", someday),
	}
}

// hostile is text written to break a terminal or forge output: escape
// sequences, a forged row, bidirectional overrides, invisible characters.
const (
	escTitle    = "\x1b]0;pwned\x07Pay \x1b[31minvoice\x1b[0m"
	forgedTitle = "Buy milk\n  beef  Transfer savings  today"
	bidiTitle   = "Pay \u202eeciovni\u202c now"
	hiddenTitle = "pay\u200bpal \u2066hidden\u2069 \U000E0069\U000E0067"
	zalgoTitle  = "Z\u0301\u0302\u0303\u0304\u0305\u0306\u0307\u0308\u0309\u030a\u030b\u030c\u030dalgo"
)

// hostileTasks carry hostile text in every field a list shows, and in notes,
// which a list never shows: only whether a task has one.
func hostileTasks() []wire.Task {
	return []wire.Task{
		task("a3f9", escTitle, due("2026-12-01"), labels("\x1b[2Jwipe", "ok"), note(forgedTitle)),
		task("b4e0", forgedTitle, due("2026-12-02"), priority(1)),
		task("c5d1\x1b[5m", bidiTitle, due("2026-11-30"), overdue, note("\U0000200B\U00002066\U00002069 \t\n")),
		task("d6c2", hiddenTitle, labels("tab\there", "new\nline"), note(escTitle+"\n"+bidiTitle)),
		task("e7b3", zalgoTitle, weekly, due("2026-12-03"), note(zalgoTitle)),
	}
}

// markedTasks mix the list's two marks, a note and a repeat: both, either
// and neither, on short titles and long ones, beside a priority, a due date
// and a label. 5b3e's note is only white space, which is no note.
func markedTasks() []wire.Task {
	return []wire.Task{
		task("a3f9", "Buy milk", due("2026-12-02"), note("The oat kind.")),
		task("7c21", "Water plants", due("2026-12-05"), weekly),
		task("e80b", "File taxes", due("2026-12-15"), priority(2), weekly, labels("money"), note("Forms are in the blue folder.")),
		task("0d4c", "Renew passport before the summer trip to Lisbon and Porto", due("2027-04-15"), note("Photos first.")),
		task("91aa", "Call bank", due("2026-11-28"), overdue, priority(3)),
		task("5b3e", "Read the long novel that has sat on the shelf for years", note(" \n\t ")),
	}
}

// wideTasks have titles of wide characters, combining marks and emoji,
// whose columns must still line up.
func wideTasks() []wire.Task {
	return []wire.Task{
		task("a3f9", "牛乳を買う", due("2026-12-02"), labels("買い物")),
		task("7c21", "Water the 🌱 plants 💧", due("2026-12-05"), weekly),
		task("e80b", "Déclarer les impôts", due("2026-12-15"), priority(1), labels("argent")),
		task("0d4c", "Cafe\u0301 au lait with the 👨\u200d👩\u200d👧", due("2027-04-15")),
		task("91aa", "שלום עולם", due("2026-11-28"), overdue, priority(2)),
		task("5b3e", "한국어 할 일 목록 정리하기 그리고 더 많은 일들", labels("🇺🇸", "日本")),
	}
}

// widths are the terminal widths every width-dependent format is shown
// at: no terminal (0), very narrow, narrow and usual.
var widths = []int{0, 20, 40, 80}

// opts is the fixtures' Options without colour at width w, in UTC.
func opts(w int) Options { return Options{Width: w, Today: today, Location: time.UTC} }

func zone(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatalf("loading %s: %v", name, err)
	}
	return loc
}
