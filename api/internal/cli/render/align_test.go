package render

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/termtext"
	"github.com/eswan18/gray/api/wire"
)

// The rule a list is laid out by, on a terminal of known width: every
// column is padded by Width, what an ordinary terminal draws, so that the
// columns line up there whatever characters the titles hold; and every
// line, drawn at its widest (each character of East Asian ambiguous width
// as two columns, each emoji sequence as its parts), is no wider than the
// terminal, so that the terminal never wraps a row. On a terminal that
// draws wider than Width, a row's columns may shift right by what its own
// text draws wider: shifted, never wrapped.

// ownersTasks are the owner's three rows: two titles alike but for a
// typographic apostrophe, which is one column on an ordinary terminal and
// two on one set for East Asian text, and a repeating task.
func ownersTasks() []wire.Task {
	return []wire.Task{
		task("792f", "Decided on a gift for Anna", due("2026-12-02"), priority(3)),
		task("5143", "Decided on a gift for Anna’s parents", due("2026-12-02"), priority(3)),
		task("c0f6", "Take vitamin", due("2026-12-02"), weekly),
	}
}

// columnOf is the column, by Width, at which cell begins in line: its last
// occurrence after two spaces, or -1.
func columnOf(line, cell string) int {
	at := strings.LastIndex(line, "  "+cell)
	if at < 0 {
		return -1
	}
	return termtext.Width(line[:at+2])
}

// TestTheOwnersRowsLineUp: the row whose title holds ’ has its priority,
// its due date and its repeat mark in the columns its neighbours have them
// in, as an ordinary terminal draws them, at every width that shows them;
// and no line is wider than the terminal at its widest.
func TestTheOwnersRowsLineUp(t *testing.T) {
	for _, w := range []int{50, 60, 64, 70, 80, 100, 200} {
		var b bytes.Buffer
		require.NoError(t, Tasks(&b, ownersTasks(), opts(w)))
		lines := strings.Split(strings.TrimSuffix(b.String(), "\n"), "\n")
		require.Len(t, lines, 3)
		assert.Equal(t, columnOf(lines[0], "p3"), columnOf(lines[1], "p3"), "width %d:\n%s", w, b.String())
		due := columnOf(lines[0], "tomorrow")
		assert.Positive(t, due, "width %d:\n%s", w, b.String())
		assert.Equal(t, due, columnOf(lines[1], "tomorrow"), "width %d:\n%s", w, b.String())
		assert.Equal(t, due, columnOf(lines[2], "tomorrow"), "width %d:\n%s", w, b.String())
		for _, line := range lines {
			assert.LessOrEqual(t, termtext.MaxWidth(line), w, "width %d: %q", w, line)
		}
	}
	// And beside a longer title, so that the row with ’ is not the widest.
	longer := append(ownersTasks(), task("1d2e", "Book the flights for the January trip", due("2026-12-02"), priority(3)))
	for _, w := range []int{60, 80, 100} {
		var b bytes.Buffer
		require.NoError(t, Tasks(&b, longer, opts(w)))
		lines := strings.Split(strings.TrimSuffix(b.String(), "\n"), "\n")
		require.Len(t, lines, 4)
		for _, i := range []int{0, 1, 3} {
			assert.Equal(t, columnOf(lines[0], "p3"), columnOf(lines[i], "p3"), "width %d:\n%s", w, b.String())
		}
		for i := range lines {
			assert.Equal(t, columnOf(lines[0], "tomorrow"), columnOf(lines[i], "tomorrow"), "width %d:\n%s", w, b.String())
		}
	}
	var b bytes.Buffer
	require.NoError(t, Tasks(&b, ownersTasks(), opts(80)))
	assert.Equal(t, ""+
		"  792f  Decided on a gift for Anna            p3  tomorrow\n"+
		"  5143  Decided on a gift for Anna’s parents  p3  tomorrow\n"+
		"  c0f6  Take vitamin                              tomorrow  ↻\n", b.String())
}

// TestTheOldLayoutFailsTheCheck is the control: the owner's rows laid out
// as gray laid them out before, each column padded by MaxWidth, fail the
// check above. Were the check unable to tell, it would prove nothing.
func TestTheOldLayoutFailsTheCheck(t *testing.T) {
	rows := [][]string{
		{"792f", "Decided on a gift for Anna", "p3", "tomorrow"},
		{"5143", "Decided on a gift for Anna’s parents", "p3", "tomorrow"},
		{"c0f6", "Take vitamin", "", "tomorrow"},
	}
	widths := make([]int, 4)
	for _, r := range rows {
		for i, c := range r {
			widths[i] = max(widths[i], termtext.MaxWidth(c))
		}
	}
	var lines []string
	for _, r := range rows {
		line := "  "
		for i, c := range r {
			line += c
			if i < len(r)-1 {
				line += strings.Repeat(" ", widths[i]-termtext.MaxWidth(c)+2)
			}
		}
		lines = append(lines, line)
	}
	assert.NotEqual(t, columnOf(lines[0], "p3"), columnOf(lines[1], "p3"), "%q", lines)
	assert.NotEqual(t, columnOf(lines[0], "tomorrow"), columnOf(lines[1], "tomorrow"), "%q", lines)
}

// TestTitlesOfAmbiguousCharactersLineUp: titles of the characters of
// ambiguous width that real titles hold (quotes, the ellipsis, dashes,
// the multiplication and degree signs, Greek and Cyrillic), alone, many,
// and long enough to be cut, keep every later column in place, at every
// width, and no line is wider than the terminal at its widest.
func TestTitlesOfAmbiguousCharactersLineUp(t *testing.T) {
	titles := []string{
		"Plain title",
		"Anna’s gift",
		"Read “The Hobbit” again",
		"Wait…",
		"2×4 boards — 8 of them",
		"Set the oven to 180°",
		"‘’“”…—–×°§±‘’“”…—–×°§±",
		"Купить молоко и хлеб",
		"Αγορά γάλακτος",
		strings.Repeat("’", 80),
		strings.Repeat("Bob’s “list” — ", 10),
		"Long plain title that will be cut on a narrow terminal for sure",
	}
	var set []wire.Task
	for i, title := range titles {
		set = append(set, task(fmt.Sprintf("%04x", 0xa000+i), title, due("2026-12-05"), priority(1+i%3), weekly, note("n")))
	}
	for w := 30; w <= 160; w++ {
		var b bytes.Buffer
		require.NoError(t, Tasks(&b, set, opts(w)))
		lines := strings.Split(strings.TrimSuffix(b.String(), "\n"), "\n")
		require.Len(t, lines, len(set))
		cols := map[string]int{}
		for i, line := range lines {
			assert.LessOrEqual(t, termtext.MaxWidth(line), w, "width %d: %q", w, line)
			for _, cell := range []string{NoteMark, "p" + strconv.Itoa(1+i%3), "Sat", RepeatMark} {
				kind := cell
				if strings.HasPrefix(cell, "p") {
					kind = "priority"
				}
				c := columnOf(line, cell)
				if c < 0 {
					continue // dropped on a narrow terminal: then on every line (below)
				}
				if want, ok := cols[kind]; ok {
					assert.Equal(t, want, c, "width %d: %s of %q", w, kind, line)
				} else {
					cols[kind] = c
				}
			}
		}
		for kind := range cols {
			for _, line := range lines {
				assert.NotEqual(t, -1, columnOfKind(line, kind), "width %d: %s is on some lines and not %q", w, kind, line)
			}
		}
	}
}

// columnOfKind is columnOf for a kind of cell: a priority is any of p1 to
// p3.
func columnOfKind(line, kind string) int {
	if kind != "priority" {
		return columnOf(line, kind)
	}
	for p := 1; p <= 3; p++ {
		if c := columnOf(line, "p"+strconv.Itoa(p)); c >= 0 {
			return c
		}
	}
	return -1
}

// The pieces generated titles are made of: words, characters of ambiguous
// width, wide characters, emoji and their sequences, combining marks,
// characters cleaning replaces, and runs of spaces, which cleaning keeps
// one of. None is a cell of gray's own (a priority, a due date, a mark),
// so that the check can find those by their text.
var titlePieces = []string{
	"Buy", "milk", "Anna", "gift", "parents", "Call", "bank", "Read", "book", "x",
	"’", "‘", "“", "”", "…", "—", "–", "×", "°", "§", "±", "·", "→",
	"Купить", "Αγορά", "牛乳", "한국어", "日本語",
	"🌱", "💧", "👍🏽", "❤\ufe0f", "\U0001F468\u200d\U0001F469\u200d\U0001F467", "🏳\ufe0f\u200d🌈", "🇺🇸", "1\ufe0f\u20e3",
	"Cafe\u0301", "a\u0301\u0302\u0303", "\x1b[2J", "\t", "\u200b", "\ufffd",
	" ", " ", " ", " ", "   ",
}

// labelPieces are what generated label names are made of: no spaces, so
// that a list's labels, joined by ", ", never hold two in a row; and none
// begins as a cell of gray's own does.
var labelPieces = []string{"errand", "home", "kids", "’q", "Жук", "牛", "🌱", "×", "…", "ü"}

// genTitle is a title of up to n pieces, or a long one.
func genTitle(rng *rand.Rand, pieces []string, n int) string {
	if rng.IntN(10) == 0 {
		n *= 10 // long enough to be cut on any terminal
	}
	var b strings.Builder
	for range 1 + rng.IntN(n) {
		b.WriteString(pieces[rng.IntN(len(pieces))])
	}
	return strings.TrimSpace(b.String())
}

// genTasks is a list of one to eight tasks with every column gray shows
// mixed at random: titles, short ids of four to six digits (a few with a
// character that draws wider somewhere, as a hostile server's), notes,
// priorities, due dates with and without a time, overdue, repeats and
// labels.
func genTasks(rng *rand.Rand) []wire.Task {
	dues := []string{"", "2026-12-01", "2026-12-02", "2026-12-05", "2026-12-15", "2027-04-15", "2026-11-28"}
	var tasks []wire.Task
	for i := range 1 + rng.IntN(8) {
		id := fmt.Sprintf("%06x", rng.IntN(1<<24))[:4+rng.IntN(3)]
		id = fmt.Sprintf("%s%d", id[:len(id)-1], i%10)
		if rng.IntN(10) == 0 {
			id += "\x1b" // a server's short id that is not hex: U+FFFD, two columns at its widest
		}
		t := task(id, genTitle(rng, titlePieces, 8), priority(1+rng.IntN(4)))
		if d := dues[rng.IntN(len(dues))]; d != "" {
			due(d)(&t)
			if rng.IntN(3) == 0 {
				t.DueTime = timeOfDay("09:30")
			}
			t.IsOverdue = d < "2026-12-01"
		}
		if rng.IntN(3) == 0 {
			weekly(&t)
		}
		if rng.IntN(3) == 0 {
			note("A note.")(&t)
		}
		if rng.IntN(2) == 0 {
			var names []string
			for range 1 + rng.IntN(3) {
				names = append(names, genTitle(rng, labelPieces, 3))
			}
			labels(names...)(&t)
		}
		tasks = append(tasks, t)
	}
	return tasks
}

// rowCells are the cells of gray's own a task's line shows after its
// title, by kind, as the line shows them without colour: the note mark,
// the priority, the due label, the repeat mark, the done mark. A kind the
// task has not is left out.
func rowCells(t wire.Task) [][2]string {
	var out [][2]string
	if hasNote(t) {
		out = append(out, [2]string{"note", NoteMark})
	}
	if t.Priority != 4 {
		out = append(out, [2]string{"priority", "p" + strconv.Itoa(t.Priority)})
	}
	if t.DueDate != nil {
		d := DueLabel(*t.DueDate, today)
		if t.DueTime != nil {
			d += " " + t.DueTime.String()
		}
		if t.IsOverdue {
			d += "!"
		}
		out = append(out, [2]string{"due", d})
	}
	if t.IsRecurring {
		out = append(out, [2]string{"repeat", RepeatMark})
	}
	if t.CompletedAt != nil {
		out = append(out, [2]string{"done", DoneMark})
	}
	return out
}

// checkRows holds lines, a list of tasks at width w, to the rule: no line
// wider than w at its widest (or than the floor a list keeps where w is
// too narrow for its titles' ten columns); and each kind of cell after the
// title (each of gray's own, and the labels) begins, by Width, in one
// column on every line that shows it, and is shown on every line whose
// task has it or on none (a column a narrow terminal drops).
func checkRows(tasks []wire.Task, lines []string, w int) error {
	if len(lines) != len(tasks) {
		return fmt.Errorf("%d lines for %d tasks", len(lines), len(tasks))
	}
	cols := map[string]int{}
	shown := map[string][2]int{} // kind: lines that have it, and that show it
	idsWidth, idsSlack := 0, 0
	for _, t := range tasks {
		id := termtext.CleanCut(t.ShortID, maxIDWidth)
		idsWidth, idsSlack = max(idsWidth, termtext.Width(id)), max(idsSlack, termtext.Slack(id))
	}
	// A list keeps its titles ten columns, at their widest, on a terminal
	// too narrow for them: then a line is as wide as that.
	floor := 2 + idsWidth + idsSlack + 2 + minTitleWidth
	for i, line := range lines {
		if got := termtext.MaxWidth(line); got > max(w, floor) {
			return fmt.Errorf("a line of %d columns at its widest at width %d: %q", got, w, line)
		}
		// The title begins after the column of short ids, padded by Width,
		// and no cell after it is sought before it.
		id := termtext.CleanCut(tasks[i].ShortID, maxIDWidth)
		titleStart := 2 + len(id) + idsWidth - termtext.Width(id) + 2
		end := len(line)
		var found [][2]any
		if len(tasks[i].Labels) > 0 {
			// The labels are the last cell, and hold no two spaces in a row:
			// they begin after the line's last two, with the first label's
			// first character, which no cell of gray's begins with.
			at := strings.LastIndex(line, "  ")
			c := shown["labels"]
			c[0]++
			if at >= titleStart && firstRune(line[at+2:]) == firstRune(labelList(tasks[i].Labels)) {
				c[1]++
				found = append(found, [2]any{"labels", termtext.Width(line[:at+2])})
				end = at
			}
			shown["labels"] = c
		}
		cells := rowCells(tasks[i])
		for j := len(cells) - 1; j >= 0; j-- {
			kind, text := cells[j][0], cells[j][1]
			c := shown[kind]
			c[0]++
			if at := strings.LastIndex(line[:end], "  "+text); at >= titleStart {
				c[1]++
				found = append(found, [2]any{kind, termtext.Width(line[:at+2])})
				end = at
			}
			shown[kind] = c
		}
		for _, f := range found {
			kind, col := f[0].(string), f[1].(int)
			if want, ok := cols[kind]; ok && want != col {
				return fmt.Errorf("the %s of line %d begins in column %d, not %d:\n%s", kind, i, col, want, strings.Join(lines, "\n"))
			}
			cols[kind] = col
		}
	}
	for kind, c := range shown {
		if c[1] != 0 && c[1] != c[0] {
			return fmt.Errorf("%s is shown on %d of the %d lines that have it:\n%s", kind, c[1], c[0], strings.Join(lines, "\n"))
		}
	}
	return nil
}

// firstRune is the first character of s, or "".
func firstRune(s string) string {
	for _, r := range s {
		return string(r)
	}
	return ""
}

// TestEveryRowFitsAndLinesUp is the rule over generated lists (genTasks),
// each at four widths drawn from 20 (2 + a six-digit id + 2 + a title's ten
// columns) to 219: every line fits at its widest, and every column after
// the title begins in one place on every line.
func TestEveryRowFitsAndLinesUp(t *testing.T) {
	cases := 3000
	if testing.Short() {
		cases = 300
	}
	rng := newRand(2026, 12)
	for n := range cases {
		tasks := genTasks(rng)
		for _, w := range []int{20 + rng.IntN(10), 30 + rng.IntN(30), 60 + rng.IntN(40), 100 + rng.IntN(120)} {
			var b bytes.Buffer
			require.NoError(t, Tasks(&b, tasks, opts(w)))
			if err := checkRows(tasks, strings.Split(strings.TrimSuffix(b.String(), "\n"), "\n"), w); err != nil {
				t.Fatalf("case %d, width %d: %v\ntitles: %q", n, w, err, titlesOf(tasks))
			}
		}
	}
}

// newRand is a source of random numbers seeded with a and b, so that a
// failing case is the same case again.
func newRand(a, b uint64) *rand.Rand { return rand.New(rand.NewPCG(a, b)) }

// titlesOf is the titles of tasks, for a failure's message.
func titlesOf(tasks []wire.Task) []string {
	var out []string
	for _, t := range tasks {
		out = append(out, t.Title)
	}
	return out
}

// TestOneTitleCannotNarrowEveryOther: a title that draws far wider on some
// terminal than on an ordinary one (forty emoji joined into one sequence:
// two columns to gray's measure, eighty where they are drawn apart) does
// not take the room it would need from every row: the column keeps at
// least half the room the line leaves it, and that title alone is cut
// shorter, on its own row. A title of ordinary characters of ambiguous
// width, at most twice its Width anywhere, is never cut shorter than the
// column.
func TestOneTitleCannotNarrowEveryOther(t *testing.T) {
	joined := strings.Repeat("\U0001F468\u200d", 39) + "\U0001F468"
	plain := strings.Repeat("Plan the move ", 6)
	cyrillic := strings.Repeat("Купить молоко ", 6)
	for _, w := range []int{40, 60, 80, 120} {
		var b bytes.Buffer
		require.NoError(t, Tasks(&b, []wire.Task{
			task("a3f9", plain, due("2026-12-02")),
			task("b4e0", "Go "+joined+" now", due("2026-12-02")),
			task("c5d1", cyrillic, due("2026-12-02")),
		}, opts(w)))
		lines := strings.Split(strings.TrimSuffix(b.String(), "\n"), "\n")
		require.Len(t, lines, 3)
		if err := checkRows([]wire.Task{task("a3f9", plain, due("2026-12-02")), task("b4e0", "x", due("2026-12-02")),
			task("c5d1", "x", due("2026-12-02"))}, lines, w); err != nil {
			t.Fatalf("width %d: %v", w, err)
		}
		room := w - (2 + 4 + 2 + 2 + len("tomorrow"))
		shown := strings.TrimRight(strings.TrimSuffix(lines[0][len("  a3f9  "):], "tomorrow"), " ")
		assert.GreaterOrEqual(t, termtext.Width(shown), room/2, "width %d:\n%s", w, b.String())
		assert.NotContains(t, lines[1], "\U0001F468", "width %d: the sequence does not fit beside the others; it is cut", w)
		cut := strings.TrimRight(strings.TrimSuffix(lines[2][len("  c5d1  "):], "tomorrow"), " ")
		assert.Equal(t, termtext.Width(shown), termtext.Width(cut), "width %d: Cyrillic is cut to the column, as plain text is:\n%s", w, b.String())
	}
}
