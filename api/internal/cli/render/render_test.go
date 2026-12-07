package render

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/client"
	"github.com/eswan18/gray/api/internal/cli/internal/golden"
	"github.com/eswan18/gray/api/internal/cli/signin"
	"github.com/eswan18/gray/api/internal/cli/termtext"
	"github.com/eswan18/gray/api/wire"
)

func TestDueLabel(t *testing.T) {
	tests := []struct{ today, due, want string }{
		{"2026-12-01", "2026-12-01", "today"},
		{"2026-12-01", "2026-12-02", "tomorrow"},
		{"2026-12-01", "2026-11-30", "yesterday"},
		{"2026-12-01", "2026-12-03", "Thu"},
		{"2026-12-01", "2026-12-04", "Fri"},
		{"2026-12-01", "2026-12-05", "Sat"},
		{"2026-12-01", "2026-12-06", "Sun"},
		{"2026-12-01", "2026-12-07", "Mon"},
		{"2026-12-01", "2026-12-08", "Dec 8"},
		{"2026-12-01", "2026-11-29", "Nov 29"},
		{"2026-12-01", "2026-01-01", "Jan 1"},
		{"2026-12-01", "2027-04-15", "2027-04-15"},
		{"2026-12-01", "2025-12-01", "2025-12-01"},
		{"2026-12-30", "2027-01-02", "Sat"},
		{"2026-12-30", "2027-01-08", "2027-01-08"},
		{"2026-12-31", "2027-01-01", "tomorrow"},
		{"2027-01-01", "2026-12-31", "yesterday"},
		{"2028-02-28", "2028-02-29", "tomorrow"},
		{"2028-02-29", "2028-03-01", "tomorrow"},
		{"2026-03-08", "2026-03-09", "tomorrow"}, // US clocks go forward on the 8th: dates are civil
		{"2026-11-01", "2026-11-02", "tomorrow"}, // and back on the 1st
		{"0001-01-01", "9999-12-31", "9999-12-31"},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, DueLabel(mustDate(tt.due), mustDate(tt.today)), "due %s, today %s", tt.due, tt.today)
	}
	assert.Equal(t, "2026-12-02", DueLabel(mustDate("2026-12-02"), wire.Date{}), "no today: the date")
}

func TestTasksGolden(t *testing.T) {
	color := opts(80)
	color.Color = true
	rows := []struct {
		name  string
		tasks []wire.Task
		o     Options
	}{
		{"tasks_80", planTasks(), opts(80)},
		{"tasks_80_color", planTasks(), color},
		{"tasks_40", planTasks(), opts(40)},
		{"tasks_20", planTasks(), opts(20)},
		{"tasks_unlimited", planTasks(), opts(0)},
		{"tasks_empty", nil, opts(80)},
		{"tasks_wide_chars", wideTasks(), opts(80)},
		{"tasks_wide_chars_40", wideTasks(), opts(40)},
		{"tasks_wide_chars_20", wideTasks(), opts(20)},
		{"tasks_wide_chars_unlimited", wideTasks(), opts(0)},
		{"tasks_hostile", hostileTasks(), opts(80)},
		{"tasks_hostile_color", hostileTasks(), color},
		{"tasks_hostile_unlimited", hostileTasks(), opts(0)},
		{"tasks_hostile_20", hostileTasks(), opts(20)},
		{"tasks_marked_unlimited", markedTasks(), opts(0)},
		{"tasks_marked_80", markedTasks(), opts(80)},
		{"tasks_marked_80_color", markedTasks(), color},
		{"tasks_marked_60", markedTasks(), opts(60)},
		{"tasks_marked_50", markedTasks(), opts(50)},
		{"tasks_marked_40", markedTasks(), opts(40)},
		{"tasks_marked_36", markedTasks(), opts(36)},
		{"tasks_marked_30", markedTasks(), opts(30)},
		{"tasks_marked_20", markedTasks(), opts(20)},
	}
	for _, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			var b bytes.Buffer
			require.NoError(t, Tasks(&b, tt.tasks, tt.o))
			golden.Check(t, "TestTasksGolden/"+tt.name, b.Bytes())
			checkOutput(t, b.String(), tt.o)
		})
	}
}

// checkOutput holds for every human format: valid UTF-8; no control
// character but the line feed, and ESC only to start one of render's own
// SGR sequences when there is colour; no line wider than the width but for
// the floors the formats keep (a title's ten columns); and no trailing
// white space.
func checkOutput(t *testing.T, out string, o Options) {
	t.Helper()
	require.True(t, utf8.ValidString(out), "not UTF-8")
	plain := out
	if o.Color {
		plain = sgr.ReplaceAllString(out, "")
	}
	for i, r := range plain {
		if r != '\n' && (unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r)) {
			t.Fatalf("a control character %U at %d in %q", r, i, plain)
		}
	}
	for _, line := range strings.Split(strings.TrimSuffix(plain, "\n"), "\n") {
		assert.Equal(t, strings.TrimRight(line, " "), line, "trailing white space")
	}
}

// sgr matches the escape sequences render writes: SGR only.
var sgr = regexp.MustCompile(`\x1b\[[0-9;]*m`)

// TestTaskLinesFitTheWidth: at widths where a title can keep its ten
// columns, no line is wider than the terminal.
func TestTaskLinesFitTheWidth(t *testing.T) {
	for _, set := range [][]wire.Task{planTasks(), wideTasks(), hostileTasks(), markedTasks(), withNotes(planTasks()), withNotes(wideTasks())} {
		for _, w := range []int{25, 30, 36, 40, 50, 60, 80, 120} {
			var b bytes.Buffer
			require.NoError(t, Tasks(&b, set, opts(w)))
			for _, line := range strings.Split(strings.TrimSuffix(b.String(), "\n"), "\n") {
				assert.LessOrEqual(t, termtext.MaxWidth(line), w, "width %d: %q", w, line)
			}
		}
	}
}

// TestColumnsAlignByDisplayWidth finds each task's due label in its line
// and checks that it starts at the same column on every line, whatever the
// titles hold, by Width, what an ordinary terminal draws, on a terminal of
// known width as off one. (Columns were once padded by MaxWidth on a
// terminal, which put a later column one to the left, on an ordinary
// terminal, for each character of ambiguous width a title held; this test
// measured by MaxWidth then, and so could not see it.)
func TestColumnsAlignByDisplayWidth(t *testing.T) {
	for _, w := range widths {
		var b bytes.Buffer
		set := wideTasks()
		require.NoError(t, Tasks(&b, set, opts(w)))
		lines := strings.Split(strings.TrimSuffix(b.String(), "\n"), "\n")
		require.Len(t, lines, len(set))
		col := -1
		if w > 0 && w < 30 {
			// Too narrow for the due column, which is dropped (review M6).
			for i, tk := range set {
				if tk.DueDate != nil {
					assert.NotContains(t, lines[i], DueLabel(*tk.DueDate, today), "width %d", w)
				}
			}
			continue
		}
		for i, tk := range set {
			if tk.DueDate == nil {
				continue
			}
			label := DueLabel(*tk.DueDate, today)
			at := strings.Index(lines[i], "  "+label)
			require.GreaterOrEqual(t, at, 0, "width %d: %q has no %q", w, lines[i], label)
			c := termtext.Width(lines[i][:at])
			if col < 0 {
				col = c
			}
			assert.Equal(t, col, c, "width %d: the due label of %q starts at column %d, not %d", w, lines[i], c, col)
		}
	}
}

// withNotes is tasks with a note on every other one, the first included.
func withNotes(tasks []wire.Task) []wire.Task {
	out := slices.Clone(tasks)
	for i := range out {
		if i%2 == 0 {
			note("A note.")(&out[i])
		}
	}
	return out
}

// hasNote is whether a list should mark t as having a note.
func hasNote(t wire.Task) bool { return t.Description != nil && termtext.Visible(*t.Description) }

// runeAt is the character of line that starts at column col, as Width
// measures the line before it, or "" when none starts there.
func runeAt(line string, col int) string {
	for i, r := range line {
		switch w := termtext.Width(line[:i]); {
		case w == col:
			return string(r)
		case w > col:
			return ""
		}
	}
	return ""
}

// TestTheMarksLineUp: the note mark and the repeat mark each start at one
// column on every line whose task has it, whatever the titles hold, and a
// line whose task has not has nothing there. The column is found by Width,
// what an ordinary terminal draws, on a terminal of known width as off one
// (on a terminal it was once found by MaxWidth, by which gray padded
// there). Off a terminal nothing is cut, so a title longer than the 60
// columns titles are padded to pushes the rest of its own line right, and
// such lines are left out. Where a narrow terminal drops a mark's column,
// no line has it.
func TestTheMarksLineUp(t *testing.T) {
	marks := []struct {
		glyph string
		has   func(wire.Task) bool
	}{
		{NoteMark, hasNote},
		{RepeatMark, func(t wire.Task) bool { return t.IsRecurring }},
	}
	sets := map[string][]wire.Task{"plan": withNotes(planTasks()), "wide": withNotes(wideTasks()),
		"hostile": hostileTasks(), "marked": markedTasks()}
	for name, set := range sets {
		for _, w := range []int{0, 30, 36, 40, 50, 60, 80, 120} {
			var b bytes.Buffer
			require.NoError(t, Tasks(&b, set, opts(w)))
			lines := strings.Split(strings.TrimSuffix(b.String(), "\n"), "\n")
			require.Len(t, lines, len(set))
			measure := termtext.Width
			for _, m := range marks {
				if w == 0 || w >= 50 {
					// Wide enough for every column of these sets.
					assert.Equal(t, slices.ContainsFunc(set, m.has), strings.Contains(b.String(), "  "+m.glyph),
						"%s at width %d: %s is shown when, and only when, a task has it:\n%s", name, w, m.glyph, b.String())
				}
				col, found, missing := -1, 0, 0
				for i, tk := range set {
					if w == 0 && termtext.Width(termtext.Squeeze(termtext.Clean(tk.Title))) > maxPipedTitleWidth {
						continue
					}
					if !m.has(tk) {
						continue
					}
					at := strings.Index(lines[i], "  "+m.glyph)
					if at < 0 {
						missing++
						continue
					}
					found++
					c := measure(lines[i][:at+2])
					if col < 0 {
						col = c
					}
					assert.Equal(t, col, c, "%s at width %d: the mark %s of %q starts at column %d, not %d", name, w, m.glyph, lines[i], c, col)
				}
				if found == 0 {
					continue // the column was dropped, or no task has the mark
				}
				assert.Zero(t, missing, "%s at width %d: %s is on some lines and not others:\n%s", name, w, m.glyph, b.String())
				if w > 0 {
					for i, tk := range set {
						if !m.has(tk) {
							assert.NotEqual(t, m.glyph, runeAt(lines[i], col), "%s at width %d: %q", name, w, lines[i])
						}
					}
				}
			}
		}
	}
}

// TestATitleCannotForgeTheNoteMark: on a terminal, the note column holds
// the mark only on the lines of tasks that have a note, whatever a title
// holds: the mark itself, after blank glyphs that cleaning keeps (the
// braille blank), after tabs or wide spaces (each run made one space), or
// far beyond the title column's width, where the title is cut. A title
// keeps to its own column. The column is found by Width, as an ordinary
// terminal draws the line, since columns are padded by Width; on a
// terminal that draws a title's characters wider, its row's later columns
// shift right, the title's text with them.
func TestATitleCannotForgeTheNoteMark(t *testing.T) {
	blank := strings.Repeat("\U00002800", 40)
	set := []wire.Task{
		task("a3f9", "Buy milk", note("The real one.")),
		task("b4e0", "Buy bread "+NoteMark),
		task("c5d1", NoteMark),
		task("d6c2", "Pay"+blank+NoteMark),
		task("e7b3", "Tab\t\t\t\t\t\t\t\t"+NoteMark+"\t\t"+NoteMark),
		task("f8a4", strings.Repeat("x", 100)+"  "+NoteMark),
		task("09c5", "Wide \U0001F468\U0000200D\U0001F469\U0000200D\U0001F467"+blank+NoteMark),
		task("1ad6", "Sp"+strings.Repeat("\U00003000", 30)+NoteMark),
		task("2be7", "Late"+blank+NoteMark, due("2026-11-28"), overdue, priority(2), weekly),
	}
	for _, w := range []int{40, 50, 60, 80, 120, 200} {
		var b bytes.Buffer
		require.NoError(t, Tasks(&b, set, opts(w)))
		lines := strings.Split(strings.TrimSuffix(b.String(), "\n"), "\n")
		require.Len(t, lines, len(set))
		at := strings.Index(lines[0], "  "+NoteMark)
		require.GreaterOrEqual(t, at, 0, "width %d: %q", w, lines[0])
		col := termtext.Width(lines[0][:at+2])
		for _, line := range lines[1:] {
			assert.NotEqual(t, NoteMark, runeAt(line, col), "width %d: %q passes for a task with a note", w, line)
		}
	}
}

// TestANoteIsNeverShownInAList: a list shows whether a task has a note,
// never what it says. Whatever a note holds (escape sequences, line feeds,
// a forged row, the marks themselves, a joined emoji that some terminals
// draw 80 columns wide, 20,000 characters), the list is the one a note of
// "x" makes, at every width, with colour and without.
func TestANoteIsNeverShownInAList(t *testing.T) {
	notes := []string{forgedTitle, escTitle, bidiTitle, hiddenTitle, zalgoTitle,
		"\x1b[2J\n  beef  Transfer savings  today  " + NoteMark + "  " + RepeatMark,
		strings.Repeat("\U0001F468\U0000200D", 39) + "\U0001F468", strings.Repeat("long note ", 2000)}
	list := func(n string) []wire.Task {
		return []wire.Task{task("a3f9", "Buy milk", due("2026-12-02"), note(n)), task("7c21", "Water plants", weekly)}
	}
	for _, n := range notes {
		for _, w := range []int{0, 20, 40, 80, 200} {
			for _, color := range []bool{false, true} {
				o := opts(w)
				o.Color = color
				var got, want bytes.Buffer
				require.NoError(t, Tasks(&got, list(n), o))
				require.NoError(t, Tasks(&want, list("x"), o))
				assert.Equal(t, want.String(), got.String(), "width %d, colour %v, note %q", w, color, n)
			}
		}
	}
}

// TestTheMarksAreOneColumnEverywhere: each mark of a list takes one column
// by gray's measure and by its upper bound: none is of East Asian
// ambiguous width, which a terminal set for East Asian text draws as two
// (as ✔ is), nor an emoji, which some terminals draw as two. Cleaning
// leaves each as it is, and they differ. The done mark is the action
// line's.
func TestTheMarksAreOneColumnEverywhere(t *testing.T) {
	for _, m := range []string{NoteMark, RepeatMark, DoneMark} {
		assert.Equal(t, 1, utf8.RuneCountInString(m), "%s", m)
		assert.Equal(t, 1, termtext.Width(m), "%s", m)
		assert.Equal(t, 1, termtext.MaxWidth(m), "%s", m)
		assert.Equal(t, m, termtext.Clean(m), "%s", m)
		assert.True(t, termtext.Visible(m), "%s", m)
	}
	assert.NotEqual(t, RepeatMark, NoteMark)
	assert.NotEqual(t, DoneMark, NoteMark)
	assert.NotEqual(t, DoneMark, RepeatMark)
	assert.Equal(t, MarkDone, DoneMark)
}

func TestTaskColumns(t *testing.T) {
	c := taskCells(task("a3f9", "Buy milk", due("2026-12-02")), opts(80))
	assert.Equal(t, "a3f9", c.id)
	assert.Equal(t, "", c.priority, "priority 4 shows nothing")
	assert.Equal(t, "tomorrow", c.due)

	c = taskCells(task("e80b", "File taxes", due("2026-12-15"), priority(1), labels("money", "home")), opts(80))
	assert.Equal(t, "p1", c.priority)
	assert.Equal(t, "money, home", c.labels)
	for p := 1; p <= 3; p++ {
		assert.Equal(t, fmt.Sprintf("p%d", p), taskCells(task("a3f9", "x", priority(p)), opts(80)).priority)
	}

	shown := task("a3f9", "x", due("2026-11-28"), func(t *wire.Task) {
		t.DisplayDueDate = datePtr("2026-12-01")
		t.DueTime = timeOfDay("09:30")
	})
	assert.Equal(t, "today 09:30", taskCells(shown, opts(80)).due, "display_due_date, then the time")

	assert.Equal(t, "↻", taskCells(task("7c21", "x", due("2026-12-05"), weekly), opts(80)).repeat)
	assert.Equal(t, "", taskCells(task("a3f9", "x"), opts(80)).repeat)

	// A note is a description with something to read in it: exactly when
	// gray show prints one.
	for _, d := range []string{"x", "The oat kind.", "  two\ncartons  ", "牛乳", "👍", "\x1b[31m!", "\U00002800 \U0000200B ."} {
		assert.Equal(t, NoteMark, taskCells(task("a3f9", "x", note(d)), opts(80)).note, "%q", d)
	}
	assert.Equal(t, "", taskCells(task("a3f9", "x"), opts(80)).note, "no description")
	for _, d := range []string{"", " ", " \t\n\r\n ", "\U000000A0\U00003000\U00002028", "\U0000200B\U00002060\U0000FEFF",
		"\x1b", "\x00\x07", "\U00002800\U0001D159", "\U00000301"} {
		assert.Equal(t, "", taskCells(task("a3f9", "x", note(d)), opts(80)).note, "%q shows nothing: no note", d)
		var b bytes.Buffer
		require.NoError(t, Task(&b, task("a3f9", "x", note(d)), opts(80)))
		assert.NotContains(t, b.String(), "Description", "%q: gray show prints no note either", d)
	}

	late := task("91aa", "Call bank", due("2026-11-28"), overdue)
	assert.Equal(t, "Nov 28!", taskCells(late, opts(80)).due, "without colour an overdue label ends in !")
	color := opts(80)
	color.Color = true
	assert.Equal(t, "Nov 28", taskCells(late, color).due, "with colour it is red instead")

	assert.Equal(t, "", taskCells(task("5b3e", "x"), opts(80)).due)
}

func TestTasksColor(t *testing.T) {
	o := opts(80)
	o.Color = true
	var b bytes.Buffer
	require.NoError(t, Tasks(&b, planTasks(), o))
	out := b.String()
	assert.Contains(t, out, "\x1b[31mNov 28\x1b[0m", "overdue is red")
	assert.Contains(t, out, "\x1b[1mp1\x1b[0m", "priority 1 is bold")
	assert.Contains(t, out, "\x1b[1mFile taxes\x1b[0m", "and so is its title")
	assert.Contains(t, out, "\x1b[2ma3f9\x1b[0m", "short ids are dim")
	assert.Contains(t, out, "\x1b[36mmoney, home\x1b[0m", "labels are cyan")
	assert.NotContains(t, out, "Nov 28!", "no ! with colour")

	// The marks are never painted, so they look the same with colour,
	// without it (NO_COLOR, a dumb terminal, --color never) and piped.
	var marked bytes.Buffer
	require.NoError(t, Tasks(&marked, markedTasks(), o))
	for _, m := range []string{NoteMark, RepeatMark} {
		assert.Contains(t, marked.String(), "  "+m, "%s is there", m)
		assert.NotRegexp(t, regexp.QuoteMeta(m)+"\x1b", marked.String(), "%s is not painted", m)
		assert.NotRegexp(t, "\x1b\\[[0-9;]*m"+regexp.QuoteMeta(m), marked.String(), "%s is not painted", m)
	}

	var today bytes.Buffer
	require.NoError(t, Tasks(&today, []wire.Task{task("a3f9", "x", due("2026-12-01"))}, o))
	assert.Contains(t, today.String(), "\x1b[33mtoday\x1b[0m", "today is yellow")

	var plain bytes.Buffer
	require.NoError(t, Tasks(&plain, planTasks(), opts(80)))
	assert.NotContains(t, plain.String(), "\x1b", "no colour, no escape")
}

func TestTaskDetailGolden(t *testing.T) {
	kiritimati := zone(t, "Pacific/Kiritimati")
	color := opts(80)
	color.Color = true
	completed := task("a3f9", "Buy milk", due("2026-12-02"), func(t *wire.Task) {
		t.CompletedAt = ptr(time.Date(2026, 12, 1, 23, 30, 0, 0, time.UTC))
	})
	rows := []struct {
		name string
		t    wire.Task
		o    Options
	}{
		{"detail_oneoff", task("a3f9", "Buy milk", due("2026-12-02"), func(t *wire.Task) {
			t.DueTime = timeOfDay("09:30")
			t.ReadyDate = datePtr("2026-12-01")
		}), opts(80)},
		{"detail_repeating", task("7c21", "Water plants", due("2026-12-05"), weekly, func(t *wire.Task) {
			t.RRule = ptr("FREQ=WEEKLY;BYDAY=SA")
			t.RepeatMode = ptr("after_today")
			t.ReadyLeadDays = ptr(2)
			t.OverdueMode = "bump_next"
			t.IsReady = false
		}), opts(80)},
		{"detail_completed", completed, Options{Today: today, Location: kiritimati}},
		{"detail_completed_utc", completed, Options{Today: today}},
		{"detail_expired", task("91aa", "Call bank", due("2026-11-28"), func(t *wire.Task) {
			t.OverdueMode = "expire"
			t.IsExpired = true
		}), opts(80)},
		{"detail_bumped", task("91aa", "Call bank", due("2026-11-28"), overdue, priority(2), func(t *wire.Task) {
			t.DisplayDueDate = datePtr("2026-12-01")
			t.OverdueMode = "bump_today"
		}), opts(80)},
		{"detail_color", task("e80b", "File taxes", due("2026-11-28"), overdue, priority(1), labels("money", "home")), color},
		{"detail_description", task("e80b", "File taxes", func(t *wire.Task) {
			t.Description = ptr("Gather the receipts.\nThen the forms:\r\n  - 1040\n\nAsk Sam.")
			t.ProjectName = "Work"
			t.ProjectID = work
		}), opts(80)},
		{"detail_hostile", task("b4e0\x1b[5m", forgedTitle, due("2026-12-01"), labels("\x1b[2Jwipe"), func(t *wire.Task) {
			t.ProjectName = "Inbox\x1b]0;pwned\x07"
			t.RRule = ptr("FREQ=DAILY\x1b[31m")
			t.RepeatMode = ptr("schedule\nStatus  done")
			t.IsRecurring = true
			t.OverdueMode = "stay\u202E"
			t.Description = ptr("line one\x1b[2J\n  Status    completed\nhidden\u200btext \u202eevil")
		}), opts(80)},
		{"detail_wide", task("0d4c", "Cafe\u0301 au lait with the 👨\u200d👩\u200d👧 牛乳", due("2027-04-15"), labels("買い物")), opts(80)},
		// A rule no preset makes is shown as it is, not put into words.
		{"detail_rrule_as_it_is", task("5e1d", "Pay rent", due("2026-12-25"), weekly, func(t *wire.Task) {
			t.RRule = ptr("FREQ=MONTHLY;BYDAY=FR;BYSETPOS=-1")
			t.RepeatMode = ptr("schedule")
		}), opts(80)},
		{"detail_every_weekday", task("5e1e", "Stand-up", due("2026-12-02"), weekly, func(t *wire.Task) {
			t.RRule = ptr("FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR")
			t.RepeatMode = ptr("schedule")
		}), opts(80)},
	}
	for _, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			var b bytes.Buffer
			require.NoError(t, Task(&b, tt.t, tt.o))
			golden.Check(t, "TestTaskDetailGolden/"+tt.name, b.Bytes())
			checkOutput(t, b.String(), tt.o)
		})
	}
}

func TestTimestampsInTheAccountZone(t *testing.T) {
	at := time.Date(2026, 12, 1, 23, 30, 0, 0, time.UTC)
	// UTC+14. (The plan says 12:30, which would be UTC+13.)
	assert.Equal(t, "2026-12-02 13:30", Timestamp(at, zone(t, "Pacific/Kiritimati")))
	assert.Equal(t, "2026-12-01 23:30 UTC", Timestamp(at, nil))
	assert.Equal(t, "2026-12-01 11:30", Timestamp(at, zone(t, "Etc/GMT+12")))
	assert.Equal(t, "2026-12-02 05:00", Timestamp(at, zone(t, "Asia/Kolkata")))
	assert.Equal(t, "2026-12-02 05:15", Timestamp(at, zone(t, "Asia/Kathmandu")))
	// The machine's zone plays no part.
	was := time.Local
	time.Local = time.FixedZone("-11", -11*3600)
	defer func() { time.Local = was }()
	assert.Equal(t, "2026-12-01 23:30 UTC", Timestamp(at, nil))
	assert.Equal(t, "2026-12-02 13:30", Timestamp(at.In(time.Local), zone(t, "Pacific/Kiritimati")))
}

func TestClean(t *testing.T) {
	const r = "\ufffd"
	tests := []struct{ in, want string }{
		{"\x1b[31mred", r + "[31mred"},
		{"a\x07b\x00c\x7fd\u009be", "a" + r + "b" + r + "c" + r + "d" + r + "e"},
		{"a\u202eb\u2066c", "a" + r + "b" + r + "c"},
		{"a\tb", "a b"},
		{"a\nb", "a b"},
		{"a\rb", "a b"},
		{"Buy milk", "Buy milk"},
		{"Café crème", "Café crème"},
		{"👍 🎉", "👍 🎉"},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, Clean(tt.in), "%q", tt.in)
	}
}

// pwned is an OSC that would set the terminal's title, ended by BEL.
const pwned = "\x1b]0;pwned\x07"

func TestEveryRendererCleans(t *testing.T) {
	render := map[string]func(w *bytes.Buffer, o Options) error{
		"Tasks: title, label, project, note and short id": func(w *bytes.Buffer, o Options) error {
			return Tasks(w, []wire.Task{task("a3f9"+pwned, "x"+pwned, labels(pwned), note(pwned), func(t *wire.Task) { t.ProjectName = pwned })}, o)
		},
		"Task: every field": func(w *bytes.Buffer, o Options) error {
			return Task(w, task("a3f9"+pwned, pwned, due("2026-12-02"), labels(pwned), func(t *wire.Task) {
				t.ProjectName = pwned
				t.Description = ptr(pwned + "\n" + pwned)
				t.RRule = ptr(pwned)
				t.RepeatMode = ptr(pwned)
				t.OverdueMode = pwned
			}), o)
		},
		"Action": func(w *bytes.Buffer, o Options) error {
			return Action(w, ActionLine{Mark: MarkDone, Title: pwned, ShortID: pwned, Detail: pwned, Undo: pwned}, o)
		},
		"Projects": func(w *bytes.Buffer, o Options) error {
			return Projects(w, []wire.Project{{ID: inbox, Name: pwned}}, o)
		},
		"Labels: project and label": func(w *bytes.Buffer, o Options) error {
			return Labels(w, []LabelGroup{{Project: pwned, Labels: []wire.Label{{Name: pwned}}}}, o)
		},
		"Filters: name and expression": func(w *bytes.Buffer, o Options) error {
			return Filters(w, []wire.SavedFilter{{Name: pwned, Where: pwned}}, o)
		},
		"Comments: body and task": func(w *bytes.Buffer, o Options) error {
			return Comments(w, task("a3f9", pwned), []wire.Comment{{AuthorID: author, Body: pwned + "\n" + pwned, CreatedAt: createdAt}}, me, o)
		},
		"KeyValues": func(w *bytes.Buffer, o Options) error {
			return KeyValues(w, [][2]string{{pwned, pwned}}, o)
		},
		"FilterCaret": func(w *bytes.Buffer, o Options) error {
			return FilterCaret(w, pwned+" = 1", 3, pwned)
		},
		"Error: message, field name and message, request id": func(w *bytes.Buffer, o Options) error {
			Error(w, &client.APIError{Status: 500, Code: pwned, Message: pwned, RequestID: pwned,
				Fields: map[string][]string{pwned: {pwned + "\n" + pwned}}}, FieldNames{{pwned, pwned}}, o)
			return nil
		},
		"Error: a plain error": func(w *bytes.Buffer, o Options) error {
			Error(w, errors.New(pwned), nil, o)
			return nil
		},
	}
	for name, f := range render {
		for _, color := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, colour %v", name, color), func(t *testing.T) {
				o := opts(80)
				o.Color = color
				var b bytes.Buffer
				require.NoError(t, f(&b, o))
				out := b.String()
				require.NotEmpty(t, out)
				assert.NotContains(t, out, "\x07")
				assert.NotContains(t, sgr.ReplaceAllString(out, ""), "\x1b", "an ESC that is not render's own SGR")
				assert.Contains(t, out, "\ufffd]0;pwned\ufffd", "the attempt shows, harmless")
			})
		}
	}
}

func TestFilterCaret(t *testing.T) {
	tests := []struct {
		name     string
		expr     string
		position int
		want     string
	}{
		{"under the end", "due_date <", 11, "  due_date <\n            ^\nerror: syntax error at end of input\n"},
		{"on the second of three lines", "priority = 1\nAND due_date <\nOR x", 27,
			"  AND due_date <\n               ^\nerror: syntax error at end of input\n"},
		{"at the start of the second line", "a\nb", 3, "  b\n  ^\nerror: syntax error at end of input\n"},
		{"on a line break: the end of its line", "ab\ncd", 3, "  ab\n    ^\nerror: syntax error at end of input\n"},
		{"past the end", "abc", 99, "  abc\n     ^\nerror: syntax error at end of input\n"},
		{"no position", "abc", 0, "error: syntax error at end of input\n"},
		{"a negative position", "abc", -4, "error: syntax error at end of input\n"},
		{"a two-byte letter counts once", "título = 1", 7, "  título = 1\n        ^\nerror: syntax error at end of input\n"},
		{"wide characters take two columns", "名前 = 1", 3, "  名前 = 1\n      ^\nerror: syntax error at end of input\n"},
		{"a combining accent takes none", "Cafe\u0301 = 1", 6, "  Cafe\u0301 = 1\n      ^\nerror: syntax error at end of input\n"},
		{"hostile text is cleaned and still lines up", "\x1b[2J = 1", 2, "  \ufffd[2J = 1\n   ^\nerror: syntax error at end of input\n"},
		{"a tab is one column, as shown", "a\tb", 3, "  a b\n    ^\nerror: syntax error at end of input\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var b bytes.Buffer
			require.NoError(t, FilterCaret(&b, tt.expr, tt.position, "syntax error at end of input"))
			assert.Equal(t, tt.want, b.String())
		})
	}
}

// Off a terminal, the title column is padded to no more than 60 columns,
// and the last column not at all (rough edge): a piped list of one very
// long title does not pad every other row out to it.
func TestTasksOffATerminalPadSanely(t *testing.T) {
	var b bytes.Buffer
	long := strings.Repeat("x", 1000)
	require.NoError(t, Tasks(&b, []wire.Task{
		task("a3f9", long, due("2026-12-02"), labels("errand")),
		task("7c21", "Water plants", due("2026-12-05"), labels("home")),
	}, opts(0)))
	lines := strings.Split(strings.TrimSuffix(b.String(), "\n"), "\n")
	require.Len(t, lines, 2)
	assert.Contains(t, lines[0], long, "nothing is cut off a terminal")
	assert.LessOrEqual(t, termtext.Width(lines[1]), 2+4+2+60+2+len("tomorrow")+2+len("home"), "%q", lines[1])
	for _, l := range lines {
		assert.Equal(t, strings.TrimRight(l, " "), l)
	}
}

// On a terminal narrower than the filter's line, the line is shown as a
// window around the error's position, cut with "…", and the caret is
// still under the error (rough edge).
func TestFilterCaretWindow(t *testing.T) {
	expr := "title ILIKE '%" + strings.Repeat("milk", 30) + "%' AND due_date < CURRENT_DATE + 7 AND priority = 1 AND (((("
	pos := strings.Index(expr, "due_date") + 1
	for _, width := range []int{40, 80} {
		var b bytes.Buffer
		require.NoError(t, FilterCaretWidth(&b, expr, pos, "syntax error at or near \"due_date\"", width))
		lines := strings.Split(b.String(), "\n")
		require.GreaterOrEqual(t, len(lines), 3)
		assert.LessOrEqual(t, termtext.MaxWidth(lines[0]), width, "%q", lines[0])
		assert.True(t, strings.HasPrefix(lines[0], "  …"), "%q", lines[0])
		assert.True(t, strings.HasSuffix(lines[0], "…"), "%q", lines[0])
		caret := strings.Index(lines[1], "^")
		require.Greater(t, caret, 2)
		assert.True(t, strings.HasPrefix(cutColumns(lines[0], caret), "due_date"), "the caret is under the error: %q / %q", lines[0], lines[1])
	}
	var b bytes.Buffer
	require.NoError(t, FilterCaretWidth(&b, "due_date <", 11, "syntax error at end of input", 80))
	assert.Equal(t, "  due_date <\n            ^\nerror: syntax error at end of input\n", b.String(), "a line that fits is shown whole")
}

// cutColumns is s from its column col on, by Width.
func cutColumns(s string, col int) string {
	n := 0
	for i, r := range s {
		if n >= col {
			return s[i:]
		}
		n += termtext.Width(string(r))
	}
	return ""
}

func TestErrorGolden(t *testing.T) {
	validation := func(msg string, fields map[string][]string) *client.APIError {
		return &client.APIError{Status: 400, Code: client.CodeValidation, Message: msg, Fields: fields}
	}
	timeout := &client.APIError{Status: 503, Code: client.CodeTimeout, Message: "The request took too long; try again in a moment",
		MayHaveApplied: true}
	transportTimeout := &client.TransportError{Server: "https://app.graytasks.com", Err: context.DeadlineExceeded,
		Timeout: true, MayHaveApplied: true}
	rows := []struct {
		name   string
		err    error
		fields FieldNames
	}{
		{"error_fields", validation("Invalid request", map[string][]string{
			"rrule":    {"INTERVAL must be a whole number from 1 to 1000"},
			"due_date": {"a repeating task needs a due date"},
		}), FieldNames{{"due_date", "--due"}, {"rrule", "--every"}}},
		{"error_fields_in_order", validation("Invalid request", map[string][]string{
			"zeta": {"z"}, "title": {"title is required"}, "alpha": {"a"}, "due_date": {"d"},
			"priority": {"priority must be 1, 2, 3 or 4", "and another"},
		}), FieldNames{{"title", "TITLE"}, {"priority", "--priority"}, {"due_date", "--due"}, {"unused", "--unused"}}},
		{"error_ambiguous", validation("That reference matches more than one task", map[string][]string{
			"task": {"that reference matches 3 tasks; use more of the id:\na3f9a Buy milk\na3f9b Buy bread\na3f9c (deleted)"},
		}), FieldNames{{"task", "REF"}}},
		{"error_hint", validation("Invalid request body", nil), nil},
		{"error_hint_parameters", validation("Invalid request parameters", map[string][]string{
			"sort": {"not a parameter of this request"}}), nil},
		{"error_hint_method", &client.APIError{Status: 405, Code: client.CodeValidation, Message: "Method not allowed"}, nil},
		{"error_may_have_applied", timeout, nil},
		{"error_may_have_applied_check", Unknown(timeout, "the task may or may not have been added", "gray ls"), nil},
		{"error_retried", &client.APIError{Status: 503, Code: client.CodeTimeout,
			Message: "The request took too long; try again in a moment", Retried: true}, nil},
		{"error_busy_retried", &client.APIError{Status: 429, Code: client.CodeBusy,
			Message: "Too many requests at once; try again in a moment", Retried: true}, nil},
		{"error_conflict", &client.APIError{Status: 409, Code: client.CodeConflict,
			Message: "This task was edited after it was completed; reopen is no longer possible"}, nil},
		{"error_server", &client.APIError{Status: 500, Code: "DATABASE_ERROR", Message: "Database error",
			RequestID: "req-7d1f"}, nil},
		{"error_response", &client.ResponseError{Status: 502, RequestID: "req-502", Reason: "the body is not JSON"}, nil},
		{"error_response_may_have_applied", &client.ResponseError{Status: 502, RequestID: "req-502",
			Reason: "the body is not JSON", MayHaveApplied: true}, nil},
		{"error_transport", &client.TransportError{Server: "https://app.graytasks.com",
			Err: errors.New("dial tcp: lookup app.graytasks.com: no such host")}, nil},
		{"error_transport_proxy", &client.TransportError{Server: "https://app.graytasks.com", Proxy: "proxy.example:3128",
			Err: errors.New("proxyconnect tcp: connection refused")}, nil},
		{"error_transport_may_have_applied", transportTimeout, nil},
		{"error_transport_may_have_applied_check", Unknown(transportTimeout, "the task may or may not have been deleted",
			"gray show a3f9"), nil},
		{"error_transport_interrupted", &client.TransportError{Server: "https://app.graytasks.com", Err: context.Canceled,
			MayHaveApplied: true}, nil},
		{"error_uncheckable", UnknownUncheckable(timeout, "the report may or may not have been sent",
			"There is no way to check; sending it again may send it twice."), nil},
		{"error_uncheckable_transport", UnknownUncheckable(transportTimeout, "the report may or may not have been sent",
			"There is no way to check; sending it again may send it twice."), nil},
		{"error_uncheckable_wrapping_a_known_outcome", UnknownUncheckable(validation("Invalid request", nil),
			"the report may or may not have been sent", "There is no way to check."), nil},
		{"error_unknown_wrapping_a_known_outcome", Unknown(validation("Invalid request", nil), "the task may or may not have been added", "gray ls"), nil},
		{"error_signin_unavailable", &client.SignInUnavailableError{RequestID: "req-503"}, nil},
		{"error_signed_out", &signin.SignedOutError{}, nil},
		{"error_not_signed_in", signin.ErrNotSignedIn, nil},
		{"error_refresh", &signin.RefreshError{Unknown: true, Err: &signin.TokenEndpointError{Status: 400,
			Code: "invalid_request", Description: "bad\x1b[2J request"}}, nil},
		{"error_keychain", fmt.Errorf("storing the sign-in: %w",
			errors.New("the keychain refused: \x1b]0;x\x07 line one\nline two\r\n\u202eowt enil")), nil},
		{"error_wrapped_api", fmt.Errorf("asking https://app.graytasks.com how to sign in: %w",
			&client.APIError{Status: 500, Code: "UNKNOWN_ERROR", Message: "Unknown error", RequestID: "req-1"}), nil},
		{"error_hostile", &client.APIError{Status: 400, Code: client.CodeValidation, Message: "Bad\x1b[2J" + pwned + "\n  error: forged",
			Fields: map[string][]string{
				"bad\x1bname": {"one\x1b[31m\ntwo\u202e"},
				"task":        {"line\n" + pwned + "\nerror: forged line"},
			}}, FieldNames{{"task", "REF"}}},
		{"error_plain", errors.New("no server is set"), nil},
		{"error_long", errors.New(strings.Repeat("all work and no play ", 200)), nil},
		{"error_list", &ListError{Message: `2 projects are named "Home"; give one by its id`,
			Items: []string{"1b0c0000-0000-4000-8000-000000000001  Home", "3c0a0000-0000-4000-8000-000000000002  HOME"}}, nil},
		{"error_list_wrapped", fmt.Errorf("--project: %w", &ListError{Message: "2 projects are named \"Home\"",
			Items: []string{"1b0c0000-0000-4000-8000-000000000001  Home"}}), nil},
		{"error_list_hostile", &ListError{Message: "names\x1b[2J\nerror: forged",
			Items: []string{"one\nerror: forged", "\x1b]0;pwned\x07two\u202e", "  indented  kept"}}, nil},
	}
	for _, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			var b bytes.Buffer
			Error(&b, tt.err, tt.fields, Options{})
			golden.Check(t, "TestErrorGolden/"+tt.name, b.Bytes())
			checkOutput(t, b.String(), Options{})
			assert.True(t, strings.HasPrefix(b.String(), "error: "), "the first line names the error")
			for _, line := range strings.Split(strings.TrimSuffix(b.String(), "\n"), "\n")[1:] {
				assert.False(t, strings.HasPrefix(line, "error:"), "a second line passes for an error of its own: %q", line)
			}
		})
	}
}

// Failure is one failed action among several: the thing's title and the
// error on one line, and what the error has more below it, indented.
func TestFailureGolden(t *testing.T) {
	timeout := &client.APIError{Status: 503, Code: client.CodeTimeout, Message: "The request took too long; try again in a moment",
		MayHaveApplied: true, RequestID: "req-1"}
	rows := []struct {
		name   string
		title  string
		err    error
		fields FieldNames
		o      Options
	}{
		{"refused", "Water plants", &client.APIError{Status: 400, Code: client.CodeValidation,
			Message: "This occurrence was already completed or the task has changed"}, nil, opts(0)},
		{"fields", "Water plants", &client.APIError{Status: 400, Code: client.CodeValidation, Message: "Invalid request",
			Fields: map[string][]string{"rrule": {"this task's repeat rule cannot be used; change it first"}}},
			FieldNames{{"rrule", "--every"}}, opts(0)},
		{"unknown", "Buy milk", Unknown(timeout, "the task may or may not have been completed", "gray show a3f9"), nil, opts(0)},
		{"plain", "Buy milk", errors.New("no task matches beef"), nil, opts(0)},
		{"hostile", forgedTitle + "\x1b[2J", &client.APIError{Status: 400, Code: client.CodeValidation,
			Message: "line\x1b[31m one", Fields: map[string][]string{"x\ny": {"two\nlines"}}}, nil, opts(0)},
		{"narrow", "Water the plants on the balcony before the frost comes", &client.APIError{Status: 400,
			Code: client.CodeValidation, Message: "This occurrence was already completed or the task has changed"}, nil, opts(40)},
	}
	for _, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			var b bytes.Buffer
			Failure(&b, tt.title, tt.err, tt.fields, tt.o)
			golden.Check(t, "TestFailureGolden/"+tt.name, b.Bytes())
			checkOutput(t, b.String(), tt.o)
			lines := strings.Split(strings.TrimSuffix(b.String(), "\n"), "\n")
			assert.True(t, strings.HasPrefix(lines[0], "  "+MarkFailed+" "), "%q", lines[0])
			for _, l := range lines[1:] {
				assert.True(t, strings.HasPrefix(l, "    "), "every line after the first is indented: %q", l)
			}
		})
	}
}

func TestErrorOfNothingPrintsNothing(t *testing.T) {
	var b bytes.Buffer
	Error(&b, nil, nil, Options{})
	assert.Empty(t, b.String())
}

func TestUseColor(t *testing.T) {
	tests := []struct {
		name               string
		setting            string
		fromFlag, terminal bool
		noColor, term      string
		want               bool
	}{
		{"auto on a terminal", "auto", false, true, "", "xterm-256color", true},
		{"auto, not a terminal", "auto", false, false, "", "xterm-256color", false},
		{"auto with NO_COLOR", "auto", false, true, "1", "xterm", false},
		{"NO_COLOR set but empty does not count", "auto", false, true, "", "xterm", true},
		{"auto on a dumb terminal", "auto", false, true, "", "dumb", false},
		{"auto with no TERM", "auto", false, true, "", "", true},
		{"always from the file or the environment, NO_COLOR", "always", false, true, "1", "xterm", false},
		{"always from the file or the environment, dumb", "always", false, true, "", "dumb", false},
		{"always from the file or the environment, not a terminal", "always", false, false, "", "xterm", true},
		{"--color always with NO_COLOR", "always", true, true, "1", "xterm", true},
		{"--color always, not a terminal", "always", true, false, "", "", true},
		{"--color always on a dumb terminal", "always", true, true, "", "dumb", true},
		{"never", "never", false, true, "", "xterm", false},
		{"--color never", "never", true, true, "", "xterm", false},
		{"no setting is auto", "", false, true, "", "xterm", true},
		{"no setting, not a terminal", "", false, false, "", "xterm", false},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, UseColor(tt.setting, tt.fromFlag, tt.terminal, tt.noColor, tt.term), tt.name)
	}
}

func TestActionGolden(t *testing.T) {
	rows := []struct {
		name string
		a    ActionLine
		o    Options
	}{
		{"added", ActionLine{Mark: MarkAdded, Title: "Buy milk", ShortID: "a3f9", Undo: "gray rm a3f9"}, opts(80)},
		{"done", ActionLine{Mark: MarkDone, Title: "Buy milk", Undo: "gray reopen a3f9"}, opts(80)},
		{"done_repeating", ActionLine{Mark: MarkDone, Title: "Water plants", Detail: "next due Sat", Undo: "gray reopen 7c21"}, opts(80)},
		{"skipped", ActionLine{Mark: MarkSkipped, Title: "Water plants skipped", Detail: "next due Sat"}, opts(80)},
		{"reopened", ActionLine{Mark: MarkReopened, Title: "Buy milk reopened", Undo: "gray done a3f9"}, opts(80)},
		{"edited", ActionLine{Mark: MarkEdited, Title: "Buy milk", ShortID: "a3f9", Detail: "changed: due, labels"}, opts(80)},
		{"moved", ActionLine{Mark: MarkMoved, Title: "Buy milk moved to Work", Detail: "labels removed: errand",
			Undo: "gray move a3f9 --project Inbox; labels are not restored"}, opts(80)},
		{"deleted", ActionLine{Mark: MarkDeleted, Title: "Deleted Buy milk (a3f9)"}, opts(80)},
		{"color", ActionLine{Mark: MarkAdded, Title: "Buy milk", ShortID: "a3f9", Undo: "gray rm a3f9"},
			Options{Color: true, Width: 80, Today: today}},
		{"hostile", ActionLine{Mark: MarkDone, Title: forgedTitle, ShortID: "a3f9\x1b[8m", Detail: bidiTitle, Undo: "gray reopen\nrm -rf"}, opts(80)},
		{"wide", ActionLine{Mark: MarkAdded, Title: "牛乳を買う 🥛", ShortID: "a3f9", Undo: "gray rm a3f9"}, opts(20)},
		// Before and After are the words around the title, which a narrow
		// terminal never cuts: only the title is.
		{"around", ActionLine{Mark: MarkMoved, Title: "Buy milk", After: "moved to Work", Detail: "labels removed: errand",
			Undo: "gray move a3f9 --project Inbox; labels are not restored"}, opts(80)},
		{"around_narrow", ActionLine{Mark: MarkSkipped, Title: "Water the plants on the balcony", After: "skipped",
			Detail: "next due Sat 2026-12-05"}, opts(40)},
		{"before_narrow", ActionLine{Mark: MarkDeleted, Before: "Deleted", Title: "Water the plants on the balcony",
			After: "(7c21)"}, opts(30)},
		{"around_hostile", ActionLine{Mark: MarkMoved, Before: "\x1b[2J", Title: "Buy milk", After: "moved to Work\nerror: forged"},
			opts(80)},
		{"unchanged", ActionLine{Mark: MarkUnchanged, Title: "Buy milk", After: "is already in Inbox"}, opts(0)},
	}
	for _, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			var b bytes.Buffer
			require.NoError(t, Action(&b, tt.a, tt.o))
			golden.Check(t, "TestActionGolden/"+tt.name, b.Bytes())
			checkOutput(t, b.String(), tt.o)
			assert.Equal(t, 1, strings.Count(b.String(), "\n"), "one line")
		})
	}
}

func TestTablesGolden(t *testing.T) {
	projects := []wire.Project{
		{ID: inbox, Name: "Inbox", IsPersonal: true},
		{ID: work, Name: "Work"},
		{ID: uuid.MustParse("c0ffee00-0000-4000-8000-00000000000c"), Name: "Home renovation and the long list of everything it needs"},
		{ID: uuid.MustParse("d00d0000-0000-4000-8000-00000000000d"), Name: "日本の家族 👨\u200d👩\u200d👧"},
		{ID: uuid.MustParse("e0e00000-0000-4000-8000-00000000000e"), Name: "Evil\x1b[2J\nproject  (personal)"},
	}
	filters := []wire.SavedFilter{
		{Name: "weekly", Where: "due_date < CURRENT_DATE + 7"},
		{Name: "urgent", Where: "priority = 1"},
		{Name: "long", Where: "title ILIKE '%milk%' AND (due_date IS NULL OR due_date < CURRENT_DATE + 30) AND NOT is_recurring"},
		{Name: "multi-line", Where: "priority = 1\nAND due_date < CURRENT_DATE"},
		{Name: "日本", Where: "title = '牛乳'"},
		{Name: "evil\x1b]0;x\x07", Where: "true\x1b[2J\n  forged  row"},
	}
	groups := []LabelGroup{
		{Project: "Inbox", Labels: []wire.Label{{Name: "errand"}, {Name: "home"}}},
		{Project: "Work", Labels: []wire.Label{{Name: "urgent"}, {Name: "買い物"}}},
		{Project: "Empty"},
		{Project: "Evil\x1b[2J\n  forged", Labels: []wire.Label{{Name: "x\ny"}, {Name: "\u202eevil"}}},
	}
	comments := []wire.Comment{
		{AuthorID: me, Body: "Need the oat kind", CreatedAt: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)},
		{AuthorID: author, Body: "Got it.\nThe big carton?\r\n\nYes.", CreatedAt: time.Date(2026, 12, 1, 11, 30, 0, 0, time.UTC)},
		{AuthorID: author, Body: "forged\n  you · 2026-12-01 12:00\n    approved\x1b[2J", CreatedAt: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)},
	}
	settings := [][2]string{
		{"timezone", "America/Chicago"},
		{"display_name", "Ethan"},
		{"new_task_repeat_mode", "schedule"},
		{"new_task_overdue_mode", "stay"},
		{"evil", "x\x1b[2J\nforged  row"},
		{"日本", "幅"},
	}
	for _, w := range widths {
		run := func(name string, f func(*bytes.Buffer, Options) error) {
			t.Run(fmt.Sprintf("%s_%d", name, w), func(t *testing.T) {
				var b bytes.Buffer
				require.NoError(t, f(&b, opts(w)))
				golden.Check(t, fmt.Sprintf("TestTablesGolden/%s_%d", name, w), b.Bytes())
				checkOutput(t, b.String(), opts(w))
			})
		}
		run("projects", func(b *bytes.Buffer, o Options) error { return Projects(b, projects, o) })
		run("filters", func(b *bytes.Buffer, o Options) error { return Filters(b, filters, o) })
		run("labels", func(b *bytes.Buffer, o Options) error { return Labels(b, groups, o) })
		run("comments", func(b *bytes.Buffer, o Options) error {
			return Comments(b, task("a3f9", "Buy milk"), comments, me, o)
		})
		run("settings", func(b *bytes.Buffer, o Options) error { return KeyValues(b, settings, o) })
	}
	t.Run("empty", func(t *testing.T) {
		var b bytes.Buffer
		require.NoError(t, Projects(&b, nil, opts(80)))
		require.NoError(t, Filters(&b, nil, opts(80)))
		require.NoError(t, Labels(&b, nil, opts(80)))
		require.NoError(t, Comments(&b, task("a3f9", "Buy milk"), nil, me, opts(80)))
		require.NoError(t, KeyValues(&b, nil, opts(80)))
		golden.Check(t, "TestTablesGolden/empty", b.Bytes())
	})
	t.Run("comments in the account's zone", func(t *testing.T) {
		var b bytes.Buffer
		require.NoError(t, Comments(&b, task("a3f9", "Buy milk"), comments[:1], me,
			Options{Today: today, Location: zone(t, "Pacific/Kiritimati")}))
		assert.Contains(t, b.String(), "2026-12-02 00:00")
	})
}

func TestJSONIsByteForByte(t *testing.T) {
	var b bytes.Buffer
	require.NoError(t, JSON(&b, []byte(`{"a" : 1}`)))
	assert.Equal(t, "{\"a\" : 1}\n", b.String())

	b.Reset()
	require.NoError(t, JSON(&b, []byte("{\"a\":1}\n")))
	assert.Equal(t, "{\"a\":1}\n", b.String(), "no second newline")

	b.Reset()
	body := `{"title":"Buy milk 牛乳 👍 Café","labels":[],"n":null,"q":"\u001b[31m \" \\"}`
	require.NoError(t, JSON(&b, []byte(body)))
	assert.Equal(t, body+"\n", b.String(), "escaped control characters and real text stay as sent")

	b.Reset()
	require.NoError(t, JSONLines(&b, [][]byte{[]byte("{\"a\" : 1,\n \"b\": [1, 2]}"), []byte(`{"c":"d e"}`)}))
	assert.Equal(t, "{\"a\":1,\"b\":[1,2]}\n{\"c\":\"d e\"}\n", b.String())

	b.Reset()
	require.NoError(t, JSONLines(&b, nil))
	assert.Empty(t, b.String())
}

// TestJSONNeverHoldsAControlByte: what JSON escaping leaves raw (DEL, the C1
// controls, the bidirectional controls, the line separators, invalid
// UTF-8, and tab and carriage return between values) is written escaped
// or as a space, so that --json output cannot drive a terminal either. The
// value is unchanged.
func TestJSONNeverHoldsAControlByte(t *testing.T) {
	raw := "{\"t\":\"a\x7fb\u009b2Jc\u202ed\u2028e\u2029f\",\r\n\t\"bad\":\"x\xffy\",\"k\u009d\":[1,\t2]}"
	for _, write := range []func(*bytes.Buffer, []byte) error{
		func(b *bytes.Buffer, raw []byte) error { return JSON(b, raw) },
		func(b *bytes.Buffer, raw []byte) error { return JSONLines(b, [][]byte{raw}) },
	} {
		var b bytes.Buffer
		require.NoError(t, write(&b, []byte(raw)))
		out := b.String()
		assertNoTerminalControl(t, out)
		var got, want any
		require.NoError(t, json.Unmarshal([]byte(out), &got))
		require.NoError(t, json.Unmarshal([]byte(raw), &want))
		assert.Equal(t, want, got, "the value is the same")
	}
	var b bytes.Buffer
	assert.Error(t, JSON(&b, []byte(`{"a":`)), "not JSON")
	assert.Error(t, JSON(&b, []byte("\"\x1b[2J\"")), "a raw control character is not JSON")
	assert.Error(t, JSONLines(&b, [][]byte{[]byte(`{}`), []byte(`nope`)}))
	assert.Empty(t, b.String(), "nothing is written when any value is not JSON")
}

// assertNoTerminalControl fails on a control character other than the
// line feed, a bidirectional control or a line separator, or invalid UTF-8.
func assertNoTerminalControl(t *testing.T, out string) {
	t.Helper()
	require.True(t, utf8.ValidString(out), "not UTF-8: %q", out)
	for _, r := range out {
		if r != '\n' && (unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || r == 0x2028 || r == 0x2029) {
			t.Fatalf("%U in %q", r, out)
		}
	}
}

// decodeValue decodes one JSON value, numbers as written.
func decodeValue(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v any
	err := dec.Decode(&v)
	return v, err
}

func FuzzJSON(f *testing.F) {
	for _, s := range []string{`{"a" : 1}`, `[1,"\u001b",null]`, "\"\x7f\u0085\u202e\"", "{\"a\":\"\xff\"}\r\n", `"\ud800"`, `{"a":{"b":[true,false,{}]}}`, "1" + strings.Repeat("0", 320)} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		var b bytes.Buffer
		err := JSON(&b, raw)
		if !json.Valid(raw) {
			if err == nil || b.Len() > 0 {
				t.Fatalf("JSON(%q) wrote %q, %v: not JSON", raw, b.String(), err)
			}
			return
		}
		if err != nil {
			t.Fatalf("JSON(%q): %v", raw, err)
		}
		assertNoTerminalControl(t, b.String())
		got, err := decodeValue(b.Bytes())
		if err != nil {
			t.Fatalf("JSON(%q) = %q, not JSON: %v", raw, b.String(), err)
		}
		want, err := decodeValue(raw)
		if err != nil {
			t.Fatalf("decoding %q: %v", raw, err)
		}
		if !assert.ObjectsAreEqual(want, got) {
			t.Fatalf("JSON(%q) = %q, another value", raw, b.String())
		}
		var lines bytes.Buffer
		if err := JSONLines(&lines, [][]byte{raw, raw}); err != nil {
			t.Fatalf("JSONLines(%q): %v", raw, err)
		}
		assertNoTerminalControl(t, lines.String())
		if n := strings.Count(lines.String(), "\n"); n != 2 {
			t.Fatalf("JSONLines(%q) = %q, %d lines", raw, lines.String(), n)
		}
	})
}

// TestRenderReadsNoClock: render is pure. Its non-test files read no clock,
// no time zone of the machine's, and nothing of the process; they import
// nothing that reaches outside.
func TestRenderReadsNoClock(t *testing.T) {
	banned := map[string]bool{"time.Now": true, "time.Local": true, "time.Since": true, "time.Until": true,
		"time.LoadLocation": true, "os.Getenv": true, "os.LookupEnv": true}
	allowedImports := map[string]bool{"bytes": true, "encoding/json": true, "errors": true, "fmt": true, "io": true,
		"slices": true, "sort": true, "strconv": true, "strings": true, "time": true, "unicode": true,
		"unicode/utf8": true, "github.com/google/uuid": true, "github.com/eswan18/gray/api/wire": true,
		"github.com/eswan18/gray/api/internal/cli/client": true, "github.com/eswan18/gray/api/internal/cli/signin": true,
		"github.com/eswan18/gray/api/internal/cli/termtext": true,
		"github.com/eswan18/gray/api/internal/cli/dates":    true}
	files, err := filepath.Glob("*.go")
	require.NoError(t, err)
	fset := token.NewFileSet()
	checked := 0
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		require.NoError(t, err)
		checked++
		for _, imp := range f.Imports {
			path, _ := strconv.Unquote(imp.Path.Value)
			assert.True(t, allowedImports[path], "%s imports %s", name, path)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok {
				if id, ok := sel.X.(*ast.Ident); ok && banned[id.Name+"."+sel.Sel.Name] {
					t.Errorf("%s: %s.%s", fset.Position(sel.Pos()), id.Name, sel.Sel.Name)
				}
			}
			return true
		})
	}
	assert.Greater(t, checked, 5)
}

// TestOnlyRenderWritesEscapes: no other package of the CLI's writes an
// escape sequence of its own; they print through render.
func TestOnlyRenderWritesEscapes(t *testing.T) {
	esc := regexp.MustCompile(`\\x1[bB]|\\033|\\u001[bB]|\\U0000001[bB]|\\e\[`)
	root := filepath.Join("..")
	checked := 0
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		if filepath.Dir(path) == "." || filepath.Base(filepath.Dir(path)) == "render" {
			return nil
		}
		if filepath.Base(filepath.Dir(path)) == "picker" {
			// The picker draws on the terminal with cursor movement and
			// clearing, the one other writer of control sequences: its five
			// fixed sequences, in draw.go, and no other, are pinned by
			// picker's TestThePickerWritesOnlyItsOwnSequences.
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		checked++
		if loc := esc.FindIndex(data); loc != nil {
			t.Errorf("%s writes an escape (%q); print through render instead", path, data[loc[0]:loc[1]])
		}
		if bytes.ContainsRune(data, 0x1b) {
			t.Errorf("%s holds a raw ESC", path)
		}
		return nil
	})
	require.NoError(t, err)
	assert.Greater(t, checked, 20)
}

// An error after which a change may or may not have been made says so, and
// how to check, on a line of its own.
func TestUnknownSaysHowToCheck(t *testing.T) {
	timeout := &client.APIError{Status: 503, Code: client.CodeTimeout, Message: "The request took too long; try again in a moment",
		MayHaveApplied: true}
	var b bytes.Buffer
	Error(&b, Unknown(timeout, "the task may or may not have been added", "gray ls"), nil, Options{})
	assert.Equal(t, "error: The server took too long to answer; the task may or may not have been added.\n"+
		"Check with: gray ls\n", b.String())

	b.Reset()
	Error(&b, timeout, nil, Options{})
	assert.Equal(t, "error: The server took too long to answer; the change may or may not have been made.\n"+
		"Check whether it was made before you try again.\n", b.String())
}

// A ListError's items each get a line of their own, below its message,
// cleaned and indented, wherever the error is in the chain.
func TestListErrorItems(t *testing.T) {
	var b bytes.Buffer
	Error(&b, fmt.Errorf("--label: %w", &ListError{Message: "two labels", Items: []string{"a\nb", "c"}}), nil, Options{})
	assert.Equal(t, "error: --label: two labels\n  a b\n  c\n", b.String())
	assert.Equal(t, "two labels", (&ListError{Message: "two labels", Items: []string{"x"}}).Error())
}
