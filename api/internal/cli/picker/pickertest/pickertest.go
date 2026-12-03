// Package pickertest is, for tests only, a terminal for the picker: Terminal,
// a keyboard and a stdin that a test types into chunk by chunk, with raw
// mode counted; and Screen, which plays what the picker writes onto a grid
// of a terminal's width, the way the widest-drawing terminal would, and
// fails on any control sequence the picker may not write and on any line
// that would wrap.
package pickertest

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/clipperhouse/uax29/v2/graphemes"

	"github.com/eswan18/gray/api/internal/cli/termtext"
)

// Terminal is a fake terminal: what a test types, as the picker's keys in
// raw mode and as stdin otherwise (a delete's question reads it). Each
// chunk typed is one read's bytes, as a terminal gives them; an empty chunk
// is a moment that passed with no key. A read waits for a chunk.
type Terminal struct {
	mu       sync.Mutex
	cond     *sync.Cond
	chunks   [][]byte
	closed   bool
	raw      bool
	makeRaws int
	restores int
	reads    int
	discards int
	// RawErr, when set, is MakeRaw's error; RestoreErr is restore's.
	RawErr, RestoreErr error
	// KeepOnRestore keeps what was typed and not read when raw mode is
	// restored, as a terminal would for keys typed just after: so that a
	// test can show what else discards them.
	KeepOnRestore bool
}

// NewTerminal returns a terminal with nothing typed.
func NewTerminal() *Terminal {
	t := &Terminal{}
	t.cond = sync.NewCond(&t.mu)
	return t
}

// Type queues chunks, each one read's bytes, in order.
func (t *Terminal) Type(chunks ...string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, c := range chunks {
		t.chunks = append(t.chunks, []byte(c))
	}
	t.cond.Broadcast()
}

// Close ends the input, as a terminal that has closed: every read after
// what was typed is io.EOF.
func (t *Terminal) Close() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.closed = true
	t.cond.Broadcast()
}

// Read gives the next chunk, as much of it as fits in p, keeping the rest
// for the next read; an empty chunk reads as no byte and no error.
func (t *Terminal) Read(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for len(t.chunks) == 0 && !t.closed {
		t.cond.Wait()
	}
	if len(t.chunks) == 0 {
		return 0, io.EOF
	}
	t.reads++
	t.cond.Broadcast()
	c := t.chunks[0]
	n := copy(p, c)
	if n < len(c) {
		t.chunks[0] = c[n:]
	} else {
		t.chunks = t.chunks[1:]
	}
	return n, nil
}

// MakeRaw is Env.MakeRaw and picker.Options.MakeRaw: raw mode on, the keys
// this terminal, and a restore that turns raw mode off and, as the real
// one, drops what was typed and not read.
func (t *Terminal) MakeRaw() (io.Reader, func() error, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.makeRaws++
	if t.RawErr != nil {
		return nil, nil, t.RawErr
	}
	t.raw = true
	return t, func() error {
		t.mu.Lock()
		defer t.mu.Unlock()
		t.restores++
		t.raw = false
		if !t.KeepOnRestore {
			t.chunks = nil
		}
		return t.RestoreErr
	}, nil
}

// Discard is Env.DiscardInput: it drops what was typed and not read.
func (t *Terminal) Discard() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.discards++
	t.chunks = nil
	return nil
}

// Counts are how often the terminal was put in raw mode, restored, read
// and discarded, and whether it is in raw mode now.
type Counts struct {
	MakeRaws, Restores, Reads, Discards int
	Raw                                 bool
}

// Counts returns t's counts.
func (t *Terminal) Counts() Counts {
	t.mu.Lock()
	defer t.mu.Unlock()
	return Counts{MakeRaws: t.makeRaws, Restores: t.restores, Reads: t.reads, Discards: t.discards, Raw: t.raw}
}

// WaitReads waits until n chunks have been read, for at most wait, and
// reports whether they were.
func (t *Terminal) WaitReads(n int, wait time.Duration) bool {
	return waitUntil(&t.mu, t.cond, wait, func() bool { return t.reads >= n })
}

// afterFunc is time.AfterFunc; the package's tests replace it.
var afterFunc = time.AfterFunc

// waitUntil waits, holding mu, until done reports true, for at most wait:
// cond is broadcast whenever what done reads changes, and once more when
// the time is up. It reports whether done came true.
//
// The time being up is a flag the timer sets under mu, never a reading of
// the clock: a waiter that compared the clock with a deadline of its own,
// taken after the timer was set, could be woken by the timer a moment
// before that deadline, or miss its broadcast entirely while it was held
// up on a slow machine, and then wait again with nothing left to wake it.
// (Test code in CI hung so, for 10 minutes, in a 20 ms wait.)
func waitUntil(mu *sync.Mutex, cond *sync.Cond, wait time.Duration, done func() bool) bool {
	up := false
	timer := afterFunc(wait, func() {
		mu.Lock()
		defer mu.Unlock()
		up = true
		cond.Broadcast()
	})
	defer timer.Stop()
	mu.Lock()
	defer mu.Unlock()
	for !done() {
		if up {
			return false
		}
		cond.Wait()
	}
	return true
}

// Pending is how many chunks are typed and not yet read.
func (t *Terminal) Pending() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.chunks)
}

// Buffer is an output stream tests can read while gray writes it, and wait
// on.
type Buffer struct {
	mu   sync.Mutex
	cond *sync.Cond
	b    strings.Builder
}

// NewBuffer returns an empty Buffer.
func NewBuffer() *Buffer {
	b := &Buffer{}
	b.cond = sync.NewCond(&b.mu)
	return b
}

func (b *Buffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.b.Write(p)
	b.cond.Broadcast()
	return len(p), nil
}

// String is what was written so far.
func (b *Buffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

// WaitFor waits until what was written holds s, for at most wait, and
// reports whether it came.
func (b *Buffer) WaitFor(s string, wait time.Duration) bool {
	return b.WaitForCount(s, 1, wait)
}

// WaitForCount waits until what was written holds s n times, for at most
// wait, and reports whether it did.
func (b *Buffer) WaitForCount(s string, n int, wait time.Duration) bool {
	return waitUntil(&b.mu, b.cond, wait, func() bool { return strings.Count(b.b.String(), s) >= n })
}

// escByte is ESC. It is written as a number, not a string escape: this
// package reads the picker's sequences, and writes none.
const escByte = 0x1b

// The picker's sequences, as the screen knows them.
var (
	esc       = string(rune(escByte))
	seqUp     = esc + "[A"
	seqClearL = esc + "[K"
	seqClearD = esc + "[J"
	seqHide   = esc + "[?25l"
	seqShow   = esc + "[?25h"
)

// Screen is a terminal's screen as the picker draws on it: rows of cells
// from the line the picker started on, Width columns wide, each grapheme
// cluster as wide as termtext.MaxWidth says, the widest any terminal draws
// it. It knows exactly the picker's sequences: CR, LF, cursor up, clear to
// the end of the line or of the screen, and hide and show the cursor.
type Screen struct {
	Width    int
	rows     [][]string // each row's cells: a cluster in its first cell, "" in the ones it covers, " " when blank
	row, col int
	Visible  bool
	err      error
}

// NewScreen returns an empty screen of width columns, the cursor shown at
// its top left.
func NewScreen(width int) *Screen {
	return &Screen{Width: width, rows: [][]string{nil}, Visible: true}
}

// Err is the first thing the picker wrote that a screen should never see:
// an unknown or malformed sequence, a control character, a move above the
// line the picker started on, or text that reached the last column, where
// a terminal would wrap it.
func (s *Screen) Err() error { return s.err }

func (s *Screen) fail(format string, args ...any) {
	if s.err == nil {
		s.err = fmt.Errorf(format, args...)
	}
}

// Play writes out onto the screen and returns a snapshot after each time
// the cursor is shown, which ends each of the picker's drawings and its
// erasing at the end.
func (s *Screen) Play(out string) []string {
	var snaps []string
	for len(out) > 0 && s.err == nil {
		c := out[0]
		switch {
		case c == escByte:
			seq, ok := s.sequence(out)
			if !ok {
				return snaps
			}
			out = out[len(seq):]
			if seq == seqShow {
				snaps = append(snaps, s.Snapshot())
			}
		case c == '\r':
			s.col = 0
			out = out[1:]
		case c == '\n':
			s.row++
			for len(s.rows) <= s.row {
				s.rows = append(s.rows, nil)
			}
			out = out[1:]
		case c < 0x20 || c == 0x7f:
			s.fail("the control character %#x reached the terminal", c)
			return snaps
		default:
			g := graphemes.FromString(out)
			g.Next()
			cluster := g.Value()
			out = out[len(cluster):]
			s.print(cluster)
		}
	}
	return snaps
}

// sequence reads the escape sequence at the start of out and applies it.
func (s *Screen) sequence(out string) (string, bool) {
	for _, seq := range []string{seqUp, seqClearL, seqClearD, seqHide, seqShow} {
		if !strings.HasPrefix(out, seq) {
			continue
		}
		switch seq {
		case seqUp:
			if s.row == 0 {
				s.fail("the cursor moved above the line the picker started on")
				return "", false
			}
			s.row--
		case seqClearL:
			s.clearRow(s.row, s.col)
		case seqClearD:
			s.clearRow(s.row, s.col)
			s.rows = s.rows[:s.row+1]
		case seqHide:
			s.Visible = false
		case seqShow:
			s.Visible = true
		}
		return seq, true
	}
	end := min(len(out), 12)
	s.fail("a control sequence the picker may not write: %q", out[:end])
	return "", false
}

func (s *Screen) clearRow(row, from int) {
	if from < len(s.rows[row]) {
		s.rows[row] = s.rows[row][:from]
	}
}

// print puts one grapheme cluster at the cursor.
func (s *Screen) print(cluster string) {
	for _, r := range cluster {
		if r >= 0x80 && r <= 0x9f {
			s.fail("the C1 control %U reached the terminal", r)
			return
		}
	}
	w := termtext.MaxWidth(cluster)
	if s.col+w > s.Width-1 {
		s.fail("text reached the last column of a %d-column terminal at row %d: %q", s.Width, s.row, cluster)
		return
	}
	line := s.rows[s.row]
	for len(line) < s.col+w {
		line = append(line, " ")
	}
	line[s.col] = cluster
	for i := 1; i < w; i++ {
		line[s.col+i] = ""
	}
	s.rows[s.row] = line
	s.col += w
}

// Lines are the screen's rows as text, without trailing spaces, from the
// picker's first line to the last row anything reached.
func (s *Screen) Lines() []string {
	out := make([]string, len(s.rows))
	for i, row := range s.rows {
		out[i] = strings.TrimRight(strings.Join(row, ""), " ")
	}
	for len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	return out
}

// Snapshot is the screen as text: its lines, then where the cursor is.
func (s *Screen) Snapshot() string {
	var b strings.Builder
	for _, l := range s.Lines() {
		b.WriteString("|" + l + "\n")
	}
	shown := "shown"
	if !s.Visible {
		shown = "hidden"
	}
	fmt.Fprintf(&b, "(cursor %s at row %d, column %d)\n", shown, s.row, s.col)
	return b.String()
}

// Cursor is the cursor's row and column.
func (s *Screen) Cursor() (row, col int) { return s.row, s.col }

// ErrNotAllowed is returned by a reader a test gives where nothing may be
// read.
var ErrNotAllowed = errors.New("pickertest: this read was not allowed")
