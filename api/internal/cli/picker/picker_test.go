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
	"sync"
	"testing"
	"testing/synctest"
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

// atOnce is Options.After for a settle window that is over at once, so
// that keys typed before Pick starts are read.
func atOnce(time.Duration) <-chan time.Time {
	c := make(chan time.Time, 1)
	c <- time.Time{}
	return c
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
		Prompt: "Complete which task?", MakeRaw: term.MakeRaw, After: atOnce})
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
		_, err := Pick(context.Background(), tasks(), Options{Out: &out, MakeRaw: c.makeRaw, After: atOnce})
		require.ErrorContains(t, err, "reading the terminal: input/output error")
		assert.Equal(t, 1, c.restores)
		assert.True(t, strings.HasSuffix(out.String(), erase()))
	})
	t.Run("ctx cancelled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		c := &counting{keys: cancellingKeys{cancel}}
		var out strings.Builder
		_, err := Pick(ctx, tasks(), Options{Out: &out, MakeRaw: c.makeRaw, After: atOnce})
		require.ErrorIs(t, err, context.Canceled)
		assert.Equal(t, 1, c.restores)
		assert.True(t, strings.HasSuffix(out.String(), erase()))
	})
	t.Run("ctx cancelled before it starts", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		c := &counting{keys: erroringKeys{io.EOF}}
		_, err := Pick(ctx, tasks(), Options{Out: io.Discard, MakeRaw: c.makeRaw, After: atOnce})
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
		_, err := Pick(context.Background(), tasks(), Options{Out: io.Discard, MakeRaw: term.MakeRaw, After: atOnce})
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
			_, _ = Pick(context.Background(), tasks(), Options{Out: w, MakeRaw: term.MakeRaw, After: atOnce})
			t.Error("Pick returned rather than panicking")
		}()
		assert.Equal(t, 1, term.Counts().Restores)
		assert.False(t, term.Counts().Raw)
		assert.True(t, strings.HasSuffix(w.b.String(), erase()), "the drawing is erased even after a panic")
	})
	t.Run("a draw that fails", func(t *testing.T) {
		term := pickertest.NewTerminal()
		_, err := Pick(context.Background(), tasks(), Options{Out: failingWriter{}, MakeRaw: term.MakeRaw, After: atOnce})
		require.ErrorContains(t, err, "stderr is gone")
		assert.Equal(t, 1, term.Counts().Restores)
	})
	t.Run("abandoned", func(t *testing.T) {
		term := pickertest.NewTerminal()
		out := pickertest.NewBuffer()
		done := make(chan error, 1)
		go func() {
			_, err := Pick(context.Background(), tasks(), Options{Out: out, MakeRaw: term.MakeRaw, After: atOnce, Prompt: "Which?"})
			done <- err
		}()
		require.True(t, out.WaitFor("Which?", deadline), "the picker never drew")
		// Abandon erases only when no draw is under way, and the first
		// frame's draw is not over when its bytes arrive: it still holds
		// the drawing's lock for a moment, in which Abandon would rightly
		// leave the frame (CI's race run caught that moment). The picker
		// reads only between draws, and a moment with no key draws
		// nothing, so once it has read one, no draw is under way, nor
		// will one be.
		term.Type("")
		require.True(t, term.WaitReads(1, deadline), "the picker never read after its first frame")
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
	// Abandon waits for no draw. When one is under way it restores the
	// terminal, writes no erase, leaving the drawing on the terminal, and
	// nothing is drawn after it: gray's main exits at once. The draw is
	// held in its write here: the first frame's, its bytes out and its draw
	// not yet over (the moment CI's race run caught "abandoned" in), and a
	// redraw's, as a write to a terminal nobody reads waits.
	for _, tt := range []struct {
		name string
		at   int      // the write held: 1 is the first frame
		keys []string // typed as the picker starts
	}{
		{"abandoned while the first frame is drawn", 1, nil},
		{"abandoned while a draw waits on the terminal", 2, []string{"\x1b[B"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			term := pickertest.NewTerminal()
			w := &heldWriter{out: pickertest.NewBuffer(), at: tt.at, held: make(chan struct{}), release: make(chan struct{})}
			var releaseOnce sync.Once
			release := func() { releaseOnce.Do(func() { close(w.release) }) }
			defer func() { release(); term.Close() }() // a test that fails leaves no Pick waiting
			done := make(chan error, 1)
			go func() {
				_, err := Pick(context.Background(), tasks(), Options{Out: w, MakeRaw: term.MakeRaw, After: atOnce})
				done <- err
			}()
			term.Type(tt.keys...)
			select {
			case <-w.held:
			case <-time.After(deadline):
				t.Fatalf("write %d never began", tt.at)
			}
			drawn := w.out.String()
			abandoned := make(chan struct{})
			go func() { Abandon(); close(abandoned) }()
			select {
			case <-abandoned:
			case <-time.After(deadline):
				release()
				t.Fatal("Abandon waited for the draw")
			}
			assert.Equal(t, 1, term.Counts().Restores, "Abandon restores the terminal")
			assert.False(t, term.Counts().Raw)
			assert.Equal(t, drawn, w.out.String(), "Abandon wrote while a draw was under way")
			release()
			term.Type("")
			select {
			case err := <-done:
				require.ErrorIs(t, err, ErrCancelled)
			case <-time.After(deadline):
				t.Fatal("Pick did not return after Abandon")
			}
			assert.Equal(t, drawn, w.out.String(), "nothing is drawn after Abandon, nor erased")
			assert.Equal(t, 1, term.Counts().Restores, "and not restored again")
		})
	}
}

// A second stop signal can come at any moment, raw mode being entered
// among them, before the picker has drawn anything; gray exits as soon as
// Abandon returns. So Abandon either finds the terminal not yet raw, and
// Pick then never makes it so, or waits for raw mode to be on (a change of
// the terminal's settings, which needs no one to read the terminal) and
// restores it: when Abandon returns, the terminal is never in raw mode.
func TestAbandonAsRawModeIsEntered(t *testing.T) {
	t.Run("raw mode on, MakeRaw not yet returned", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			term := pickertest.NewTerminal()
			defer term.Close() // a test that fails leaves no Pick waiting
			entered, proceed := make(chan struct{}), make(chan struct{})
			makeRaw := func() (io.Reader, func() error, error) {
				keys, restore, err := term.MakeRaw()
				close(entered)
				<-proceed
				return keys, restore, err
			}
			out := pickertest.NewBuffer()
			done := make(chan error, 1)
			go func() {
				_, err := Pick(context.Background(), tasks(), Options{Out: out, MakeRaw: makeRaw, After: atOnce})
				done <- err
			}()
			<-entered
			var rawWhenAbandoned bool
			abandoned := make(chan struct{})
			go func() {
				Abandon()
				rawWhenAbandoned = term.Counts().Raw
				close(abandoned)
			}()
			// Abandon has returned, or waits and can go no further, before
			// MakeRaw returns: the moment is held open for as long as
			// Abandon could use it.
			synctest.Wait()
			close(proceed)
			<-abandoned
			assert.False(t, rawWhenAbandoned, "Abandon returned with the terminal in raw mode, and gray would exit so")
			term.Close()
			require.ErrorIs(t, <-done, ErrCancelled)
			assert.Equal(t, 1, term.Counts().Restores, "restored once")
			assert.False(t, term.Counts().Raw)
			assert.Empty(t, out.String(), "nothing drawn, nor erased")
		})
	})
	t.Run("before raw mode", func(t *testing.T) {
		term := pickertest.NewTerminal()
		out := pickertest.NewBuffer()
		s := newSession(tasks(), Options{Out: out})
		opened(s)
		defer closed(s)
		Abandon()
		_, err := s.rawMode(term.MakeRaw)
		require.ErrorIs(t, err, ErrCancelled)
		assert.Zero(t, term.Counts().MakeRaws, "raw mode is never entered once abandoned")
		assert.Empty(t, out.String(), "Abandon erases nothing that was never drawn")
	})
}

// heldWriter writes to out, and holds its write number at, once written,
// until release is closed: a draw under way, its lock held.
type heldWriter struct {
	out           *pickertest.Buffer
	at, writes    int
	held, release chan struct{}
}

func (w *heldWriter) Write(p []byte) (int, error) {
	n, err := w.out.Write(p)
	w.writes++
	if w.writes == w.at {
		close(w.held)
		<-w.release
	}
	return n, err
}

// picking is a Pick running in its own goroutine, on term, drawing on out.
type picking struct {
	term *pickertest.Terminal
	out  *pickertest.Buffer
	done chan run
}

// startPick types typedBefore on a new terminal, starts Pick over tasks()
// with o, its Out, MakeRaw and Discard set to that terminal's, and waits
// for the first frame.
func startPick(t *testing.T, typedBefore []string, o Options) *picking {
	t.Helper()
	p := &picking{term: pickertest.NewTerminal(), out: pickertest.NewBuffer(), done: make(chan run, 1)}
	p.term.Type(typedBefore...)
	o.Out, o.MakeRaw, o.Discard = p.out, p.term.MakeRaw, p.term.Discard
	go func() {
		i, err := Pick(context.Background(), tasks(), o)
		p.done <- run{index: i, err: err, out: p.out.String(), term: p.term.Counts()}
	}()
	require.True(t, p.out.WaitFor("Enter picks", deadline), "the picker never drew:\n%s", p.out.String())
	return p
}

// result waits for Pick to return.
func (p *picking) result(t *testing.T) run {
	t.Helper()
	select {
	case r := <-p.done:
		return r
	case <-time.After(deadline):
		p.term.Close()
		t.Fatal("Pick did not return")
		return run{}
	}
}

// What was typed before the list appeared, such as a second Enter, or a
// key typed while gray loaded the list, is discarded as the first frame is
// drawn, and chooses nothing.
func TestPickDiscardsWhatWasTypedBeforeTheList(t *testing.T) {
	p := startPick(t, []string{"j", "\r"}, Options{After: atOnce})
	assert.Equal(t, 1, p.term.Counts().Discards, "discarded before the first frame")
	p.term.Type("\x1b[B", "\x1b[B", "\r")
	r := p.result(t)
	require.NoError(t, r.err)
	assert.Equal(t, 2, r.index, "the keys typed before the list did nothing")
	assertEndedCleanly(t, r, 80)
}

// A key that arrives within Settle of the first frame, one already on its
// way as the list appeared, is ignored; the keys after it are not.
func TestPickIgnoresKeysJustAfterTheListAppears(t *testing.T) {
	settle := make(chan time.Time, 1)
	var asked []time.Duration
	after := func(d time.Duration) <-chan time.Time {
		asked = append(asked, d)
		return settle
	}
	p := startPick(t, nil, Options{After: after})
	// An Enter, and the first bytes of ↓, whose last byte comes after the
	// window: it is ↓, not a B typed into the filter.
	p.term.Type("\r", "\x1b[")
	require.True(t, p.term.WaitReads(2, deadline))
	settle <- time.Time{}
	p.term.Type("B", "\r")
	r := p.result(t)
	require.NoError(t, r.err)
	assert.Equal(t, 1, r.index, "the Enter within the window chose nothing")
	assert.Equal(t, []time.Duration{Settle}, asked, "the window is Settle long, and begins once")
	assert.Equal(t, 150*time.Millisecond, Settle)
	assertEndedCleanly(t, r, 80)
}

// A footer, such as a note that the list is only the first page, shows
// below the status line, cleaned and cut to the width.
func TestPickShowsAFooter(t *testing.T) {
	for _, width := range []int{80, 30} {
		p := startPick(t, nil, Options{After: atOnce, Width: width,
			Footer: "Only the first 200 tasks are listed: \x1b[31mnarrow them"})
		p.term.Type("\x1b", "")
		r := p.result(t)
		require.ErrorIs(t, r.err, ErrCancelled)
		screen := pickertest.NewScreen(width)
		snaps := screen.Play(r.out)
		require.NoError(t, screen.Err())
		require.NotEmpty(t, snaps)
		var lines []string
		for _, line := range strings.Split(snaps[0], "\n") {
			if strings.HasPrefix(line, "|") {
				lines = append(lines, line)
			}
		}
		require.GreaterOrEqual(t, len(lines), 2, "%s", snaps[0])
		last := lines[len(lines)-1]
		assert.Contains(t, last, "Only the first", "the footer is the last line:\n%s", snaps[0])
		assert.Contains(t, lines[len(lines)-2], "Enter picks", "below the status line")
		if width == 80 {
			assert.Contains(t, last, "\U0000FFFD[31mnarrow them")
		}
		assertEndedCleanly(t, r, width)
	}
}

// The filter holds at most maxFilter characters, and finds its matches
// once however many characters were typed at once, so that a long paste
// costs no more than a short one.
func TestPickFilterIsBounded(t *testing.T) {
	s := newSession(tasks(), Options{Out: io.Discard})
	assert.Equal(t, 1, s.searches)
	for range 3 * maxFilter {
		s.handle(event{k: keyRune, r: 'a'})
	}
	assert.Len(t, s.filter, maxFilter, "typing past the cap is ignored")
	assert.Equal(t, 200, maxFilter)
	require.NoError(t, s.draw())
	assert.Equal(t, 2, s.searches, "one search for all that was typed")

	// Through Pick: 21,000 characters pasted draw a few frames, not one a
	// read, once the filter is full.
	r := pickWith(t, tasks(), 80, 10, strings.Repeat("x", 21000), "\x1b", "")
	require.ErrorIs(t, r.err, ErrCancelled)
	frames := strings.Count(r.out, "Enter picks")
	assert.LessOrEqual(t, frames, 1+(maxFilter+readSize-1)/readSize, "a frame for each read until the filter is full, and none after")
}

// Home and End reach the ends of the matches as they are after the filter
// changed, not before.
func TestPickHomeAndEndAfterTheFilterChanges(t *testing.T) {
	r := pick(t, "buy", "\x7f\x7f\x7f\x1b[F", "\r")
	require.NoError(t, r.err)
	assert.Equal(t, 2, r.index, "End went to the last of all three tasks")
}

func TestPickEmpty(t *testing.T) {
	c := &counting{keys: erroringKeys{io.EOF}}
	var out strings.Builder
	i, err := Pick(context.Background(), nil, Options{Out: &out, MakeRaw: c.makeRaw, After: atOnce})
	require.ErrorIs(t, err, ErrNoItems)
	assert.Equal(t, -1, i)
	assert.Zero(t, c.makeRaws, "MakeRaw never called")
	assert.Empty(t, out.String())
}

func TestPickWithoutRawMode(t *testing.T) {
	term := pickertest.NewTerminal()
	term.RawErr = errors.New("inappropriate ioctl for device")
	var out strings.Builder
	_, err := Pick(context.Background(), tasks(), Options{Out: &out, MakeRaw: term.MakeRaw, After: atOnce})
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
	_, err = Pick(context.Background(), items, Options{Out: out, Width: 60, Prompt: "Pick \x1b[31m\x1b]0;x\x07", MakeRaw: term.MakeRaw, After: atOnce})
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
