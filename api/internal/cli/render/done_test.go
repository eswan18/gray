package render

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/internal/golden"
	"github.com/eswan18/gray/api/internal/cli/termtext"
	"github.com/eswan18/gray/api/wire"
)

// completed marks a task completed for good, as the server returns it: its
// completed_at set, and never overdue.
func completed(t *wire.Task) {
	t.CompletedAt = ptr(time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC))
	t.IsOverdue = false
}

// expired is a task that lapsed, an expire task past its day: not done. No
// list holds one (api.tasks leaves them out); gray show does.
func expired(t *wire.Task) {
	t.OverdueMode = "expire"
	t.IsExpired = true
}

// doneTasks mix finished and open tasks, as a filter that does not say
// completed_at IS NULL lists them (the owner's `gray ls --filter today`):
// done ones and open ones, with each of gray's columns, priority 1 among
// them, due today, and a repeating task whose series ended.
func doneTasks() []wire.Task {
	return []wire.Task{
		task("a3f9", "Buy milk", due("2026-12-01"), completed),
		task("7c21", "Water plants", due("2026-12-01"), weekly),
		task("e80b", "File taxes", due("2026-12-01"), priority(1), labels("money"), completed),
		task("0d4c", "Call the bank about the card", due("2026-12-01"), priority(1), note("Ask for a new one.")),
		task("91aa", "Pay rent", due("2026-12-01"), weekly, completed),
		task("5b3e", "Renew passport", due("2026-12-01")),
	}
}

func TestDoneGolden(t *testing.T) {
	color := opts(80)
	color.Color = true
	for _, tt := range []struct {
		name string
		o    Options
	}{
		{"done_80", opts(80)},
		{"done_80_color", color},
		{"done_unlimited", opts(0)},
		{"done_40", opts(40)},
		{"done_24", opts(24)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var b bytes.Buffer
			require.NoError(t, Tasks(&b, doneTasks(), tt.o))
			golden.Check(t, "TestTasksGolden/"+tt.name, b.Bytes())
			checkOutput(t, b.String(), tt.o)
		})
	}
}

// TestTheDoneMarkIsShownOnlyForDoneTasks: a list with a completed task has
// a column of DoneMark, which holds the mark on the lines of completed
// tasks and nothing on the others, in one column, at every width that
// keeps it, on a terminal and off one; a list without one has no such
// column, and is the list it was before there was one. An expired task,
// which lapsed rather than was done, and a repeating task, which a
// completion moves on, have no mark.
func TestTheDoneMarkIsShownOnlyForDoneTasks(t *testing.T) {
	for _, w := range []int{0, 30, 40, 60, 80, 120} {
		var b bytes.Buffer
		set := append(doneTasks(), task("c5d1", "Call the plumber", due("2026-11-28"), expired))
		require.NoError(t, Tasks(&b, set, opts(w)))
		lines := strings.Split(strings.TrimSuffix(b.String(), "\n"), "\n")
		require.Len(t, lines, len(set))
		col := -1
		for i, tk := range set {
			done := tk.CompletedAt != nil
			at := columnOf(lines[i], DoneMark)
			if !done {
				assert.Equal(t, -1, at, "width %d: %q is not done", w, lines[i])
				continue
			}
			require.GreaterOrEqual(t, at, 0, "width %d: %q is done", w, lines[i])
			if col < 0 {
				col = at
			}
			assert.Equal(t, col, at, "width %d: %q", w, lines[i])
		}
		for i, tk := range set {
			if tk.CompletedAt == nil {
				assert.NotEqual(t, DoneMark, runeAt(lines[i], col), "width %d: %q", w, lines[i])
			}
		}
	}
	for _, set := range [][]wire.Task{planTasks(), markedTasks(), wideTasks(), hostileTasks()} {
		for _, w := range []int{0, 40, 80} {
			var b bytes.Buffer
			require.NoError(t, Tasks(&b, set, opts(w)))
			assert.NotContains(t, b.String(), DoneMark, "width %d: no task is done, so no column", w)
		}
	}
}

// TestATitleCannotForgeTheDoneMark: whatever an open task's title holds,
// the done mark itself among it, the done column holds the mark only on
// the lines of completed tasks.
func TestATitleCannotForgeTheDoneMark(t *testing.T) {
	blank := strings.Repeat("\U00002800", 40)
	set := []wire.Task{
		task("a3f9", "Buy milk", completed),
		task("b4e0", "Buy bread "+DoneMark),
		task("c5d1", DoneMark),
		task("d6c2", "Pay"+blank+DoneMark, due("2026-12-02")),
		task("e7b3", "Tab\t\t\t\t\t\t\t\t"+DoneMark+"\t\t"+DoneMark, priority(2)),
		task("f8a4", strings.Repeat("x", 100)+"  "+DoneMark),
		task("09c5", "Sp"+strings.Repeat("\U00003000", 30)+DoneMark, weekly, note("n")),
	}
	for _, w := range []int{0, 40, 50, 60, 80, 120, 200} {
		var b bytes.Buffer
		require.NoError(t, Tasks(&b, set, opts(w)))
		lines := strings.Split(strings.TrimSuffix(b.String(), "\n"), "\n")
		require.Len(t, lines, len(set))
		col := columnOf(lines[0], DoneMark)
		require.GreaterOrEqual(t, col, 0, "width %d: %q", w, lines[0])
		for i, line := range lines[1:] {
			if w == 0 && termtext.Width(termtext.Squeeze(termtext.Clean(set[i+1].Title))) > maxPipedTitleWidth {
				continue // off a terminal, a title past 60 columns pushes its own line right
			}
			assert.NotEqual(t, DoneMark, runeAt(line, col), "width %d: %q passes for a done task", w, line)
		}
	}
}

// TestTheDoneMarkIsDroppedLast: on a terminal too narrow for gray's own
// columns beside a title's ten, they are dropped, the least needed first:
// the note mark, the repeat mark, the priority, the due date, and the done
// mark last, since whether a task is done changes what every other column
// of its row means. So wherever one of those is shown, every one dropped
// after it is shown too.
func TestTheDoneMarkIsDroppedLast(t *testing.T) {
	set := []wire.Task{
		task("a3f9", "Buy the milk on the way home", due("2026-12-15"), priority(2), weekly, note("n"), completed),
		task("7c21", "Water the plants on the balcony", due("2026-12-05")),
	}
	order := []string{NoteMark, RepeatMark, "p2", "Dec 15", DoneMark}
	seen := map[string]bool{}
	for w := 18; w <= 60; w++ {
		var b bytes.Buffer
		require.NoError(t, Tasks(&b, set, opts(w)))
		first := strings.SplitN(b.String(), "\n", 2)[0]
		for i, cell := range order {
			if !strings.Contains(first, "  "+cell) {
				continue
			}
			seen[cell] = true
			for _, later := range order[i+1:] {
				assert.Contains(t, first, "  "+later, "width %d: %s is shown, so %s must be:\n%s", w, cell, later, b.String())
			}
		}
	}
	for _, cell := range order {
		assert.True(t, seen[cell], "%s is shown at some width", cell)
	}
}

// TestDoneWithColour: with colour, the done mark is green and a completed
// task's title dim, so that the eye passes over it; a completed task of
// priority 1 is dim, not bold, and its p1 plain, since a finished task's
// priority no longer asks for attention; a completed task due today is
// not yellow. Without colour the mark alone says it, and an open task's
// line is as it was.
func TestDoneWithColour(t *testing.T) {
	o := opts(80)
	o.Color = true
	var b bytes.Buffer
	require.NoError(t, Tasks(&b, doneTasks(), o))
	lines := strings.Split(strings.TrimSuffix(b.String(), "\n"), "\n")
	assert.Contains(t, lines[0], "\x1b[2mBuy milk\x1b[0m", "a done title is dim")
	assert.Contains(t, lines[0], "\x1b["+green+"m"+DoneMark+"\x1b[0m", "the mark is green")
	assert.Contains(t, lines[0], "  today  ", "a done task due today is not yellow")
	assert.Contains(t, lines[2], "\x1b[2mFile taxes\x1b[0m", "a done p1 title is dim")
	assert.NotContains(t, lines[2], "\x1b[1m", "and nothing on its line is bold")
	assert.Contains(t, lines[3], "\x1b[1mCall the bank about the card\x1b[0m", "an open p1 title is bold")
	assert.Contains(t, lines[3], "\x1b[33mtoday\x1b[0m", "an open task due today is yellow")
	assert.NotContains(t, lines[1], DoneMark)
	var plain bytes.Buffer
	require.NoError(t, Tasks(&plain, doneTasks(), opts(80)))
	assert.NotContains(t, plain.String(), "\x1b")
	assert.Equal(t, 3, strings.Count(plain.String(), "  "+DoneMark))
}

// TestEveryRowFitsAndLinesUpWithDoneTasks is TestEveryRowFitsAndLinesUp's
// rule over generated lists in which some tasks are done: the done mark's
// column, too, begins in one place on every line that shows it.
func TestEveryRowFitsAndLinesUpWithDoneTasks(t *testing.T) {
	cases := 2000
	if testing.Short() {
		cases = 200
	}
	rng := newRand(2026, 1205)
	for n := range cases {
		tasks := genTasks(rng)
		for i := range tasks {
			if rng.IntN(3) == 0 {
				completed(&tasks[i])
			}
		}
		for _, w := range []int{0, 20 + rng.IntN(10), 30 + rng.IntN(30), 60 + rng.IntN(40), 100 + rng.IntN(120)} {
			var b bytes.Buffer
			require.NoError(t, Tasks(&b, tasks, opts(w)))
			lines := strings.Split(strings.TrimSuffix(b.String(), "\n"), "\n")
			if w == 0 {
				// Off a terminal nothing is cut: only that the mark is on
				// exactly the done tasks' lines.
				for i, tk := range tasks {
					if got := strings.Contains(lines[i], "  "+DoneMark); got != (tk.CompletedAt != nil) {
						t.Fatalf("case %d, off a terminal: %q, done %v", n, lines[i], tk.CompletedAt != nil)
					}
				}
				continue
			}
			if err := checkRows(tasks, lines, w); err != nil {
				t.Fatalf("case %d, width %d: %v\ntitles: %q", n, w, err, titlesOf(tasks))
			}
		}
	}
}

// TestTheHeadersSayDone: gray show's first line and gray comment list's,
// the task's short id and title, end in the done mark when the task is
// done, as its line of a list does, and not otherwise; and they still fit.
func TestTheHeadersSayDone(t *testing.T) {
	for _, w := range []int{0, 20, 40, 80} {
		for _, done := range []bool{false, true} {
			tk := task("a3f9", strings.Repeat("Buy milk ", 10)+"’")
			if done {
				completed(&tk)
			}
			var show, comments bytes.Buffer
			require.NoError(t, Task(&show, tk, opts(w)))
			require.NoError(t, Comments(&comments, tk, nil, me, opts(w)))
			for name, out := range map[string]string{"show": show.String(), "comments": comments.String()} {
				first := strings.SplitN(out, "\n", 2)[0]
				assert.Equal(t, done, strings.HasSuffix(first, "  "+DoneMark), "%s at width %d: %q", name, w, first)
				assert.True(t, strings.HasPrefix(first, "  a3f9  Buy milk"), "%s at width %d: %q", name, w, first)
				if w > 0 {
					assert.LessOrEqual(t, termtext.MaxWidth(first), max(w, 2+4+2+minTitleWidth+3), "%s at width %d: %q", name, w, first)
				}
			}
		}
	}
	o := opts(80)
	o.Color = true
	var b bytes.Buffer
	tk := task("e80b", "File taxes", priority(1), completed)
	require.NoError(t, Task(&b, tk, o))
	assert.True(t, strings.HasPrefix(b.String(), "  \x1b[2me80b\x1b[0m  \x1b[2mFile taxes\x1b[0m  \x1b["+green+"m"+DoneMark+"\x1b[0m\n"),
		"%q", b.String())
}
