package picker

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/internal/golden"
	"github.com/eswan18/gray/api/internal/cli/picker/pickertest"
	"github.com/eswan18/gray/api/internal/cli/termtext"
)

// deadline bounds every wait here; none is reached when the tests pass.
const deadline = 20 * time.Second

// tasks are the items most tests pick from.
func tasks() []Item {
	return []Item{
		{Key: "a3f9", Line: "a3f9  Buy milk      tomorrow", Search: "Buy milk"},
		{Key: "7c21", Line: "7c21  Water plants  Sat  ↻", Search: "Water plants"},
		{Key: "e80b", Line: "e80b  File taxes    p1  Apr 15", Search: "File taxes"},
	}
}

// run is one Pick over items, on a terminal of width columns showing
// height rows, with chunks typed before it starts (each one read's bytes;
// "" a moment with no key) and the input closed after them, so that a test
// whose keys do not end the picker fails rather than waits.
type run struct {
	index int
	err   error
	out   string
	term  pickertest.Counts
}

func pickWith(t *testing.T, items []Item, width, height int, chunks ...string) run {
	t.Helper()
	term := pickertest.NewTerminal()
	term.Type(chunks...)
	term.Close()
	out := pickertest.NewBuffer()
	i, err := Pick(context.Background(), items, Options{Out: out, Width: width, Height: height,
		Prompt: "Complete which task?", MakeRaw: term.MakeRaw})
	return run{index: i, err: err, out: out.String(), term: term.Counts()}
}

func pick(t *testing.T, chunks ...string) run {
	t.Helper()
	return pickWith(t, tasks(), 80, 10, chunks...)
}

// assertEndedCleanly asserts that raw mode was entered and restored exactly
// once, and that what the picker drew is erased and the cursor shown, so
// nothing is left on the terminal.
func assertEndedCleanly(t *testing.T, r run, width int) {
	t.Helper()
	assert.Equal(t, 1, r.term.MakeRaws, "raw mode entered once")
	assert.Equal(t, 1, r.term.Restores, "restored exactly once")
	assert.False(t, r.term.Raw, "the terminal is left in raw mode")
	assert.True(t, strings.HasSuffix(r.out, erase()), "the drawing is erased and the cursor shown at the end: %q", r.out)
	screen := pickertest.NewScreen(width)
	screen.Play(r.out)
	require.NoError(t, screen.Err())
	assert.Empty(t, screen.Lines(), "lines left on the terminal")
	row, col := screen.Cursor()
	assert.Equal(t, [2]int{0, 0}, [2]int{row, col}, "the cursor is back where the picker started")
	assert.True(t, screen.Visible, "the cursor is shown")
}

func TestPickEnterTakesTheFirst(t *testing.T) {
	r := pick(t, "\r")
	require.NoError(t, r.err)
	assert.Equal(t, 0, r.index)
	assertEndedCleanly(t, r, 80)

	r = pick(t, "\n")
	require.NoError(t, r.err)
	assert.Equal(t, 0, r.index)
}

func TestPickArrows(t *testing.T) {
	for _, tt := range []struct {
		name   string
		chunks []string
		want   int
	}{
		{"down, down, up", []string{"\x1b[B", "\x1b[B", "\x1b[A", "\r"}, 1},
		{"application mode", []string{"\x1bOB", "\x1bOB", "\x1bOA", "\r"}, 1},
		{"Ctrl-N and Ctrl-P", []string{"\x0e", "\x0e", "\x10", "\r"}, 1},
		{"j and k", []string{"j", "j", "k", "\r"}, 1},
		{"with a modifier", []string{"\x1b[1;5B", "\r"}, 1},
		{"several keys in one read", []string{"\x1b[B\x1b[B\r"}, 2},
		{"End, then Home", []string{"\x1b[F", "\r"}, 2},
		{"Home", []string{"\x1b[B", "\x1b[H", "\r"}, 0},
		{"Page Down", []string{"\x1b[6~", "\r"}, 2},
		{"Page Up", []string{"\x1b[6~", "\x1b[5~", "\r"}, 0},
		{"keypad Enter", []string{"\x1b[B", "\x1bOM"}, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := pick(t, tt.chunks...)
			require.NoError(t, r.err)
			assert.Equal(t, tt.want, r.index)
			assertEndedCleanly(t, r, 80)
		})
	}
}

func TestPickStopsAtTheEnds(t *testing.T) {
	r := pick(t, "\x1b[A", "k", "\r")
	require.NoError(t, r.err)
	assert.Equal(t, 0, r.index, "up at the top stays at the top")

	r = pick(t, "\x1b[B", "\x1b[B", "\x1b[B", "j", "\x1b[B", "\r")
	require.NoError(t, r.err)
	assert.Equal(t, 2, r.index, "down at the bottom stays at the bottom")
}

func TestPickFiltersAsYouType(t *testing.T) {
	for _, tt := range []struct {
		name   string
		chunks []string
		want   int
	}{
		{"a word of the title", []string{"w", "a", "t", "\r"}, 1},
		{"typed in one read", []string{"wat\r"}, 1},
		{"any case", []string{"W", "A", "T", "\r"}, 1},
		{"in the middle", []string{"t", "a", "x", "\r"}, 2},
		{"backspace widens again", []string{"w", "a", "t", "\x7f", "\x7f", "\x7f", "\x1b[B", "\x1b[B", "\r"}, 2},
		{"BS is backspace too", []string{"w", "\x08", "\x1b[B", "\r"}, 1},
		{"Ctrl-U clears", []string{"t", "a", "x", "\x15", "\r"}, 0},
		{"a short id's prefix", []string{"e", "8", "\r"}, 2},
		{"a short id's prefix in capitals", []string{"7", "C", "\r"}, 1},
		{"moving within the matches", []string{"i", "\x1b[B", "\r"}, 2},
		{"enter with no match chooses nothing", []string{"z", "z", "\r", "\x15", "\r"}, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := pick(t, tt.chunks...)
			require.NoError(t, r.err)
			assert.Equal(t, tt.want, r.index)
			assertEndedCleanly(t, r, 80)
		})
	}
}

// What is typed is text to find, never a pattern, and it is compared
// cleaned, composed and case-folded.
func TestPickFilterIsNeverAPattern(t *testing.T) {
	items := []Item{
		{Key: "1111", Line: "1111  anything", Search: "anything"},
		{Key: "2222", Line: "2222  50% off", Search: "50% off"},
		{Key: "3333", Line: "3333  a.b", Search: "a.b"},
		{Key: "4444", Line: "4444  [x]*", Search: "[x]*"},
		{Key: "5555", Line: "5555  café", Search: "cafe\U00000301"},
		{Key: "6666", Line: "6666  5 \U0000212A run", Search: "5 \U0000212A run"},
		{Key: "7777", Line: "7777  two  spaces", Search: "two  spaces"},
	}
	for _, tt := range []struct {
		name   string
		chunks []string
		want   int
	}{
		{"% is a percent sign", []string{"%", "\r"}, 1},
		{"_ is an underscore, matching nothing", []string{"_", "\r", "\x7f", "\r"}, 0},
		{". is a dot", []string{".", "\r"}, 2},
		{"* and [ are themselves", []string{"[", "x", "]", "*", "\r"}, 3},
		{"a composed é finds a decomposed one", []string{"café", "\r"}, 4},
		{"a decomposed é finds it too", []string{"cafe\U00000301", "\r"}, 4},
		{"k finds the Kelvin sign", []string{"/", "5 k", "\r"}, 5},
		{"one space finds two", []string{"/", "two spaces", "\r"}, 6},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := pickWith(t, items, 80, 10, tt.chunks...)
			require.NoError(t, r.err)
			assert.Equal(t, tt.want, r.index)
		})
	}
}

// j, k, q and / are keys until a filter begins; then they are typed.
func TestPickSlashBeginsAFilter(t *testing.T) {
	items := []Item{
		{Key: "1111", Line: "1111  jog", Search: "jog"},
		{Key: "2222", Line: "2222  quarterly report", Search: "quarterly report"},
		{Key: "3333", Line: "3333  kayak", Search: "kayak"},
		{Key: "4444", Line: "4444  a/b", Search: "a/b"},
	}
	for _, tt := range []struct {
		name   string
		chunks []string
		want   int
	}{
		{"/ then j", []string{"/", "j", "\r"}, 0},
		{"/ then q", []string{"/", "q", "u", "\r"}, 1},
		{"/ then k", []string{"/", "k", "a", "\r"}, 2},
		{"a filter begun takes j", []string{"o", "j", "\r", "\x15", "\x1b[B", "\r"}, 1},
		{"a filter begun takes /", []string{"a", "/", "\r"}, 3},
		{"backspace leaves the filter", []string{"/", "\x7f", "j", "\r"}, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := pickWith(t, items, 80, 10, tt.chunks...)
			require.NoError(t, r.err)
			assert.Equal(t, tt.want, r.index)
			assertEndedCleanly(t, r, 80)
		})
	}
}

func TestPickCancel(t *testing.T) {
	for _, tt := range []struct {
		name   string
		chunks []string
	}{
		{"Ctrl-C", []string{"\x03"}},
		{"Ctrl-C while typing", []string{"w", "a", "\x03"}},
		{"Ctrl-D with nothing typed", []string{"\x04"}},
		{"a lone Escape", []string{"\x1b", ""}},
		{"Escape while typing", []string{"w", "\x1b", ""}},
		{"Escape twice", []string{"\x1b\x1b"}},
		{"q", []string{"q"}},
		{"Escape, then a moment, then more keys", []string{"\x1b", "", "\r"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := pick(t, tt.chunks...)
			require.ErrorIs(t, r.err, ErrCancelled)
			assert.Equal(t, -1, r.index)
			assertEndedCleanly(t, r, 80)
		})
	}

	// Ctrl-D after typing does nothing: Enter then picks.
	r := pick(t, "w", "\x04", "\r")
	require.NoError(t, r.err)
	assert.Equal(t, 1, r.index)
}

// A sequence or a character split across reads is put together; a lone
// ESC is the Escape key only once a moment has passed after it.
func TestPickSplitAcrossReads(t *testing.T) {
	items := append(tasks(), Item{Key: "c0ff", Line: "c0ff  Café", Search: "Café"})
	for _, tt := range []struct {
		name   string
		chunks []string
		want   int
	}{
		{"ESC | [B", []string{"\x1b", "[B", "\r"}, 1},
		{"ESC [ | B", []string{"\x1b[", "B", "\r"}, 1},
		{"ESC | [ | B", []string{"\x1b", "[", "B", "\r"}, 1},
		{"ESC | O | B", []string{"\x1b", "O", "B", "\r"}, 1},
		{"ESC [ 6 | ~", []string{"\x1b[6", "~", "\r"}, 3},
		{"a character split", []string{"C", "a", "f", "\xc3", "\xa9", "\r"}, 3},
		{"a key, then the start of a sequence", []string{"\x1b[B\x1b", "[B", "\r"}, 2},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := pickWith(t, items, 80, 10, tt.chunks...)
			require.NoError(t, r.err)
			assert.Equal(t, tt.want, r.index)
			assertEndedCleanly(t, r, 80)
		})
	}
}

// Keys the picker does not know are ignored, and nothing a key sends is
// ever drawn but what the filter takes.
func TestPickIgnoresUnknownKeys(t *testing.T) {
	for _, tt := range []struct {
		name  string
		chunk string
	}{
		{"F1", "\x1bOP"},
		{"Ctrl-right", "\x1b[1;5C"},
		{"Insert", "\x1b[2~"},
		{"a mouse report", "\x1b[<0;10;5M"},
		{"Alt-x", "\x1bx"},
		{"Alt and a character", "\x1bé"},
		{"a control character", "\x01"},
		{"tab", "\t"},
		{"an invalid byte", "\xff"},
		{"C1 CSI", "\U0000009B"},
		{"a bidi override", "\U0000202E"},
		{"a zero-width space", "\U0000200B"},
		{"a sequence too long to be one", "\x1b[" + strings.Repeat("1;", 40) + "A"},
		{"one too long for one read", "\x1b[" + strings.Repeat("1;", 100) + "X"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := pick(t, tt.chunk, "", "\x1b[B", "\r")
			require.NoError(t, r.err)
			assert.Equal(t, 1, r.index)
			assertEndedCleanly(t, r, 80)
			screen := pickertest.NewScreen(80)
			snaps := screen.Play(r.out)
			require.NoError(t, screen.Err())
			for _, snap := range snaps {
				assert.NotContains(t, snap, "\x1b")
			}
		})
	}
}

// Pasted text that ends a pick cannot also answer what follows: what comes
// after Enter in the same read is dropped, and what the terminal holds
// unread is left to restore, which discards it.
func TestPickDropsWhatFollowsEnter(t *testing.T) {
	r := pick(t, "\x1b[B\ry\n", "y\n")
	require.NoError(t, r.err)
	assert.Equal(t, 1, r.index)
	assert.Equal(t, 1, r.term.Reads, "the picker read no further than the read that chose")
	assertEndedCleanly(t, r, 80)
}

// erroringKeys is a terminal whose reads fail.
type erroringKeys struct{ err error }

func (k erroringKeys) Read([]byte) (int, error) { return 0, k.err }

// cancellingKeys cancels its context at its first read, and then reads a
// moment with no key.
type cancellingKeys struct{ cancel context.CancelFunc }

func (k cancellingKeys) Read([]byte) (int, error) {
	k.cancel()
	return 0, nil
}

// counting wraps a terminal's restore to count it.
type counting struct {
	makeRaws, restores int
	keys               io.Reader
	restoreErr         error
}

func (c *counting) makeRaw() (io.Reader, func() error, error) {
	c.makeRaws++
	return c.keys, func() error { c.restores++; return c.restoreErr }, nil
}

// panickingWriter panics at its nth write.
type panickingWriter struct {
	n, writes int
	b         strings.Builder
}

func (w *panickingWriter) Write(p []byte) (int, error) {
	w.writes++
	if w.writes == w.n {
		panic("the terminal broke")
	}
	return w.b.Write(p)
}

// failingWriter fails every write.
type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("stderr is gone") }

func TestPickRestoresOnEveryExit(t *testing.T) {
	t.Run("a read error", func(t *testing.T) {
		c := &counting{keys: erroringKeys{errors.New("input/output error")}}
		var out strings.Builder
		_, err := Pick(context.Background(), tasks(), Options{Out: &out, MakeRaw: c.makeRaw})
		require.ErrorContains(t, err, "reading the terminal: input/output error")
		assert.Equal(t, 1, c.restores)
		assert.True(t, strings.HasSuffix(out.String(), erase()))
	})
	t.Run("ctx cancelled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		c := &counting{keys: cancellingKeys{cancel}}
		var out strings.Builder
		_, err := Pick(ctx, tasks(), Options{Out: &out, MakeRaw: c.makeRaw})
		require.ErrorIs(t, err, context.Canceled)
		assert.Equal(t, 1, c.restores)
		assert.True(t, strings.HasSuffix(out.String(), erase()))
	})
	t.Run("ctx cancelled before it starts", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		c := &counting{keys: erroringKeys{io.EOF}}
		_, err := Pick(ctx, tasks(), Options{Out: io.Discard, MakeRaw: c.makeRaw})
		require.ErrorIs(t, err, context.Canceled)
		assert.Zero(t, c.makeRaws, "raw mode never entered")
	})
	t.Run("a selection", func(t *testing.T) {
		assertEndedCleanly(t, pick(t, "\r"), 80)
	})
	t.Run("the terminal closed", func(t *testing.T) {
		r := pick(t)
		require.ErrorIs(t, r.err, ErrTerminalClosed)
		assertEndedCleanly(t, r, 80)
	})
	t.Run("restore fails", func(t *testing.T) {
		term := pickertest.NewTerminal()
		term.RestoreErr = errors.New("bad file descriptor")
		term.Type("\r")
		_, err := Pick(context.Background(), tasks(), Options{Out: io.Discard, MakeRaw: term.MakeRaw})
		require.ErrorContains(t, err, "the terminal could not be restored (run reset): bad file descriptor")
		assert.Equal(t, 1, term.Counts().Restores)
	})
	t.Run("a panic", func(t *testing.T) {
		term := pickertest.NewTerminal()
		term.Type("\x1b[B", "\r")
		w := &panickingWriter{n: 2} // the redraw after the first key
		func() {
			defer func() {
				assert.Equal(t, "the terminal broke", recover())
			}()
			_, _ = Pick(context.Background(), tasks(), Options{Out: w, MakeRaw: term.MakeRaw})
			t.Error("Pick returned rather than panicking")
		}()
		assert.Equal(t, 1, term.Counts().Restores)
		assert.False(t, term.Counts().Raw)
		assert.True(t, strings.HasSuffix(w.b.String(), erase()), "the drawing is erased even after a panic")
	})
	t.Run("a draw that fails", func(t *testing.T) {
		term := pickertest.NewTerminal()
		_, err := Pick(context.Background(), tasks(), Options{Out: failingWriter{}, MakeRaw: term.MakeRaw})
		require.ErrorContains(t, err, "stderr is gone")
		assert.Equal(t, 1, term.Counts().Restores)
	})
	t.Run("abandoned", func(t *testing.T) {
		term := pickertest.NewTerminal()
		out := pickertest.NewBuffer()
		done := make(chan error, 1)
		go func() {
			_, err := Pick(context.Background(), tasks(), Options{Out: out, MakeRaw: term.MakeRaw, Prompt: "Which?"})
			done <- err
		}()
		require.True(t, out.WaitFor("Which?", deadline), "the picker never drew")
		Abandon()
		assert.Equal(t, 1, term.Counts().Restores, "Abandon restores the terminal")
		assert.True(t, strings.HasSuffix(out.String(), erase()))
		drawn := out.String()
		term.Type("\x1b[B", "")
		select {
		case err := <-done:
			require.ErrorIs(t, err, ErrCancelled)
		case <-time.After(deadline):
			t.Fatal("Pick did not return after Abandon")
		}
		assert.Equal(t, drawn, out.String(), "nothing is drawn after Abandon")
		assert.Equal(t, 1, term.Counts().Restores, "and not restored again")
		Abandon() // with no picker open, nothing happens
		assert.Equal(t, 1, term.Counts().Restores)
	})
}

func TestPickEmpty(t *testing.T) {
	c := &counting{keys: erroringKeys{io.EOF}}
	var out strings.Builder
	i, err := Pick(context.Background(), nil, Options{Out: &out, MakeRaw: c.makeRaw})
	require.ErrorIs(t, err, ErrNoItems)
	assert.Equal(t, -1, i)
	assert.Zero(t, c.makeRaws, "MakeRaw never called")
	assert.Empty(t, out.String())
}

func TestPickWithoutRawMode(t *testing.T) {
	term := pickertest.NewTerminal()
	term.RawErr = errors.New("inappropriate ioctl for device")
	var out strings.Builder
	_, err := Pick(context.Background(), tasks(), Options{Out: &out, MakeRaw: term.MakeRaw})
	require.ErrorContains(t, err, "the terminal cannot be used for the picker: inappropriate ioctl for device")
	assert.Empty(t, out.String(), "nothing drawn")
	assert.Zero(t, term.Counts().Restores)
}

// frames plays out on a screen width columns wide and returns its snapshots,
// each headed with what led to it, for a golden.
func frames(t *testing.T, out string, width int, keys []string) string {
	t.Helper()
	screen := pickertest.NewScreen(width)
	snaps := screen.Play(out)
	require.NoError(t, screen.Err())
	var b strings.Builder
	for i, snap := range snaps {
		switch {
		case i == 0:
			b.WriteString("--- drawn\n")
		case i == len(snaps)-1:
			b.WriteString("--- after the picker\n")
		default:
			fmt.Fprintf(&b, "--- after %q\n", keys[i-1])
		}
		b.WriteString(snap)
	}
	return b.String()
}

func TestPickDraws(t *testing.T) {
	many := make([]Item, 14)
	for i := range many {
		id := fmt.Sprintf("%04x", 0xa000+i)
		many[i] = Item{Key: id, Line: fmt.Sprintf("%s  Task number %d", id, i+1), Search: fmt.Sprintf("Task number %d", i+1)}
	}
	for _, tt := range []struct {
		name          string
		items         []Item
		width, height int
		keys          []string
	}{
		{"moving", tasks(), 80, 10, []string{"\x1b[B", "\x1b[B", "\r"}},
		{"filtering", tasks(), 80, 10, []string{"w", "a", "t", "\x7f", "\x7f", "\x7f", "z", "\x7f", "/", "\r"}},
		{"narrow", tasks(), 40, 10, []string{"\x1b[B", "t", "a", "x", "e", "s", "\r"}},
		{"scrolling", many, 60, 4, []string{"\x1b[B", "\x1b[B", "\x1b[B", "\x1b[B", "\x1b[B", "\x1b[6~", "\x1b[H", "1", "\r"}},
		{"cancelled", tasks(), 80, 10, []string{"\x1b[B", "\x1b", ""}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := pickWith(t, tt.items, tt.width, tt.height, tt.keys...)
			if tt.name == "cancelled" {
				require.ErrorIs(t, r.err, ErrCancelled)
			} else {
				require.NoError(t, r.err)
			}
			got := frames(t, r.out, tt.width, tt.keys)
			golden.Check(t, "TestPickDraws/"+tt.name, []byte(got))
			// At most height rows of items, besides the prompt and status lines.
			for _, frame := range strings.Split(got, "--- ")[1:] {
				rows := strings.Count(frame, "\n|") - 1
				assert.LessOrEqual(t, rows, tt.height+1, "frame:\n%s", frame)
			}
		})
	}
}

// An item's text is cleaned before it is drawn: an escape sequence in a
// title shows as U+FFFD and plain text, and does nothing.
func TestPickDrawsCleanText(t *testing.T) {
	items := []Item{
		{Key: "a3f9", Line: "a3f9  Buy \x1b[31mmilk\x1b]0;owned\x07 \U0000202Egnp.exe\r\n  7c21  forged", Search: "x"},
		{Key: "7c21", Line: "7c21  Water plants", Search: "Water plants"},
	}
	r := pickWith(t, items, 80, 10, "\r")
	require.NoError(t, r.err)
	screen := pickertest.NewScreen(80)
	snaps := screen.Play(r.out)
	require.NoError(t, screen.Err())
	require.NotEmpty(t, snaps)
	assert.Contains(t, snaps[0], "Buy \U0000FFFD[31mmilk\U0000FFFD]0;owned\U0000FFFD \U0000FFFDgnp.exe   7c21  forged")
	assert.Equal(t, 2, strings.Count(snaps[0], "7c21"), "the forged row stays on the first row's line:\n%s", snaps[0])
	assert.Equal(t, 4, strings.Count(snaps[0], "|"), "prompt, two rows, status:\n%s", snaps[0])
	assertEndedCleanly(t, r, 80)
}

// Every line the picker draws fits an upper bound of the terminal's width,
// so no terminal wraps one, whatever the items hold: wide characters, emoji
// sequences, characters of ambiguous width, and text that would be wider
// than the terminal on its own.
func TestPickLinesFitTheWidth(t *testing.T) {
	hostile := []string{
		strings.Repeat("👨\U0000200D👩\U0000200D👧\U0000200D👦", 40),
		strings.Repeat("漢字", 60),
		strings.Repeat("\U0000FFFD…·", 50),
		strings.Repeat("e\U00000301", 120),
		"🇬🇧🇫🇷 " + strings.Repeat("❤\U0000FE0F", 70),
		strings.Repeat("\x1b[31m", 30),
		strings.Repeat("x", 500),
	}
	var items []Item
	for i, h := range hostile {
		id := fmt.Sprintf("%04x", 0xb000+i)
		items = append(items, Item{Key: id, Line: id + "  " + h, Search: h})
	}
	for _, width := range []int{1, 2, 5, 10, 20, 40, 80, 200} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			keys := []string{"\x1b[B", "\x1b[B", "/", strings.Repeat("漢", 100), "\x15", "x", "\r"}
			r := pickWith(t, items, width, 4, keys...)
			require.NoError(t, r.err)
			screen := pickertest.NewScreen(max(width, 2))
			screen.Play(r.out)
			require.NoError(t, screen.Err(), "a line ran to the terminal's last column")
			assertEndedCleanly(t, r, max(width, 2))
		})
	}
}

// The prompt keeps the end of a long filter in view, where typing goes.
func TestPickShowsTheEndOfALongFilter(t *testing.T) {
	r := pickWith(t, tasks(), 40, 10, "/", strings.Repeat("a", 60)+"XYZ", "\x1b", "")
	require.ErrorIs(t, r.err, ErrCancelled)
	screen := pickertest.NewScreen(40)
	snaps := screen.Play(r.out)
	require.NoError(t, screen.Err())
	require.GreaterOrEqual(t, len(snaps), 3)
	first := strings.SplitN(snaps[2], "\n", 2)[0]
	assert.True(t, strings.HasSuffix(first, "aaXYZ"), "%q", first)
	assert.Contains(t, first, "…")
	assert.LessOrEqual(t, termtext.MaxWidth(strings.TrimPrefix(first, "|")), 39)
}

func TestFold(t *testing.T) {
	for in, want := range map[string]string{
		"Water":           fold("wATER"),
		"\U0000212A":      fold("k"),
		"cafe\U00000301":  fold("CAFÉ"),
		"a  b":            fold("a b"),
		"a\tb":            fold("a b"),
		"\x1b[31m":        fold("\U0000FFFD[31M"),
		"ΣΊΣΥΦΟΣ":         fold("σίσυφος"),
		"straße":          fold("STRAßE"),
		"\U000000C5ngstr": fold("\U0000212Bngstr"),
	} {
		assert.Equal(t, want, fold(in), "%q", in)
	}
	assert.NotEqual(t, fold("a"), fold("b"))
}

// The picker writes no control sequence but its five fixed ones (draw.go),
// and builds none from data: in its source, every string or rune literal
// that holds ESC is one of them, in draw.go's declaration of them; and in
// what it writes, whatever the items and the prompt hold, every ESC starts
// one of them.
func TestThePickerWritesOnlyItsOwnSequences(t *testing.T) {
	allowed := []string{seqUp, seqClearLine, seqClearDown, seqHide, seqShow}
	assert.ElementsMatch(t, []string{"\x1b[A", "\x1b[K", "\x1b[J", "\x1b[?25l", "\x1b[?25h"}, allowed)

	files, err := filepath.Glob("*.go")
	require.NoError(t, err)
	checked := 0
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		checked++
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, path, nil, 0)
		require.NoError(t, err)
		ast.Inspect(f, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if !ok || (lit.Kind != token.STRING && lit.Kind != token.CHAR) {
				return true
			}
			v, err := strconv.Unquote(lit.Value)
			require.NoError(t, err)
			if !strings.ContainsRune(v, 0x1b) {
				return true
			}
			at := fset.Position(lit.Pos())
			assert.Equal(t, "draw.go", path, "%s: a literal with ESC outside draw.go's sequences", at)
			assert.Contains(t, allowed, v, "%s: %q is not one of the picker's sequences", at, v)
			return true
		})
	}
	assert.GreaterOrEqual(t, checked, 3)

	items := []Item{
		{Key: "\x1b[2J", Line: "a3f9  \x1b[2J\x1b[H\x1b]52;c;bad\x07\x1bPq\x1b\\\u009b2J", Search: "\x1b[31m"},
		{Key: "7c21", Line: "7c21  Water plants", Search: "Water plants"},
	}
	term := pickertest.NewTerminal()
	term.Type("\x1b[B", "\x1b", "[", "\x1b[2J", "", "w", "\x1b[A", "\x7f", "\r")
	term.Close()
	out := pickertest.NewBuffer()
	_, err = Pick(context.Background(), items, Options{Out: out, Width: 60, Prompt: "Pick \x1b[31m\x1b]0;x\x07", MakeRaw: term.MakeRaw})
	require.NoError(t, err)
	written := out.String()
	for i := 0; i < len(written); i++ {
		if written[i] != 0x1b {
			continue
		}
		ok := false
		for _, seq := range allowed {
			if strings.HasPrefix(written[i:], seq) {
				ok = true
			}
		}
		assert.True(t, ok, "an ESC that starts no sequence of the picker's: %q", written[i:min(i+12, len(written))])
	}
	assert.NotContains(t, written, "\u009b")
}
