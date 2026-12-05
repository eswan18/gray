// Package picker is gray's interactive picker: a list of tasks drawn on the
// terminal, from which a person chooses one with the arrow keys, or by
// typing part of its title or short id, when a command that acts on one
// task is given no reference (design 5).
//
// It is, with render, the only code in gray that writes terminal control
// sequences, and its are a fixed few (draw.go): cursor movement, clearing,
// and hiding and showing the cursor. Every line it draws is cleaned
// (termtext.Clean), and cut so that an upper bound of its width
// (termtext.MaxWidth) stays inside the terminal, so that no text, however
// hostile, can wrap onto a line of its own or hide which row is selected.
//
// The terminal is in raw mode only while Pick runs, and Pick restores it
// on every way out: a choice, a cancel, an interrupt, a read error, a
// panic; and Abandon restores it for a process that exits while a picker
// is open, which it is from before raw mode is entered.
package picker

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"github.com/eswan18/gray/api/internal/cli/termtext"
)

// Item is one row the picker offers.
type Item struct {
	Key    string // the short id: what is typed matches it as a prefix
	Line   string // what the row shows; Pick cleans it again
	Search string // the title: what is typed matches it anywhere, ignoring case
}

// Options are how Pick draws and reads.
type Options struct {
	Out    io.Writer // the terminal the picker draws on: stderr
	Height int       // the most rows of items shown at once; 0 means 10
	Width  int       // the terminal's columns; 0 means 80
	Prompt string    // the question on the first line, such as "Complete which task?"
	// MakeRaw puts the terminal into raw mode and returns its keys, and how
	// to restore it. Pick calls it at most once, after checking that there
	// is something to pick and preparing every item, and restore is called
	// exactly once before Pick returns, whatever ends it: by Pick, or by
	// Abandon, which may call it from another goroutine. Abandon waits for
	// a MakeRaw under way, so MakeRaw must not wait on anything else.
	//
	// keys gives the terminal's bytes in chunks, as they come. A Read that
	// returns no byte and no error means a moment passed with no key: Pick
	// then notices that ctx is done, and takes a lone ESC before it as the
	// Escape key. A keys whose Read blocks until a key comes still works,
	// but then ctx is noticed only at the next key.
	MakeRaw func() (keys io.Reader, restore func() error, err error)
	// Discard drops what was typed on the terminal and not yet read
	// (Discard, on a real terminal); nil drops nothing. Pick calls it right
	// before the first frame, so that nothing typed before the list was
	// shown (Enter pressed twice, keys typed while the list loaded) acts on
	// it. (MakeRaw, on a real terminal, discards too, as it enters raw
	// mode.)
	Discard func() error
	// After is time.After, for the settle window (Settle); nil is
	// time.After. Tests give one that fires at once.
	After func(time.Duration) <-chan time.Time
	// Footer, when not "", is a line below the status line, such as a note
	// that the list holds only the first page of tasks.
	Footer string
}

// Settle is how long after the first frame is shown the picker ignores
// keys: a key already on its way when the list appeared, such as an Enter
// pressed twice, cannot choose a task the person has not seen.
const Settle = 150 * time.Millisecond

// maxFilter is the most characters the filter holds; more are ignored.
const maxFilter = 200

var (
	// ErrCancelled is a picker left without a choice: Escape, q, Ctrl-C,
	// or Ctrl-D with nothing typed.
	ErrCancelled = errors.New("nothing picked")
	// ErrNoItems is Pick given nothing to pick from. It never touches the
	// terminal then.
	ErrNoItems = errors.New("nothing to pick from")
	// ErrTerminalClosed is the terminal gone while the picker was open.
	ErrTerminalClosed = errors.New("the terminal closed before anything was picked; nothing was changed")
)

// Defaults for Options left zero.
const (
	defaultHeight = 10
	defaultWidth  = 80
)

// readSize is the most bytes one read takes. A key or a sequence split by
// it is put together by the decoder.
const readSize = 64

// Pick shows items on o.Out and returns the index of the one chosen.
//
// The keys: ↑ and ↓ (or Ctrl-P and Ctrl-N, and j and k before anything is
// typed) move; Page Up, Page Down, Home and End jump; Enter chooses;
// Escape, Ctrl-C, Ctrl-D before anything is typed, and q before anything is
// typed, cancel (ErrCancelled). Any other character filters the list: an
// item stays when its title contains what is typed, or its short id begins
// with it, both compared cleaned, composed (NFC) and case-folded, and never
// as a pattern. j, k and q are typed into the filter once it has begun,
// and / begins a filter without typing anything, so a filter can begin
// with them too. Backspace takes back a character, Ctrl-U all of them.
// Keys the picker does not know are ignored.
//
// What was typed before the first frame is discarded (o.Discard), and keys
// that arrive within Settle of it are ignored, so that nothing typed
// before the list was seen can choose from it. Bytes that follow Enter in
// the same read are dropped, never read as anything else, and restore is
// where the terminal's own pending input goes (SystemEnv's flushes it), so
// that text pasted in one burst cannot both choose and answer what comes
// next. The filter holds at most 200 characters.
//
// Pick returns ctx's error when ctx is done, noticed between reads, and
// ErrTerminalClosed when the keys end.
func Pick(ctx context.Context, items []Item, o Options) (index int, err error) {
	if len(items) == 0 {
		return -1, ErrNoItems
	}
	if err := ctx.Err(); err != nil {
		return -1, err
	}
	if o.MakeRaw == nil {
		return -1, errors.New("the picker has no terminal")
	}
	discard := o.Discard
	if discard == nil {
		discard = func() error { return nil }
	}
	after := o.After
	if after == nil {
		after = time.After
	}
	// Every item is prepared, and the picker made known to Abandon, before
	// the terminal is put in raw mode: from the moment raw mode is on,
	// Abandon can restore it (rawMode).
	s := newSession(items, o)
	opened(s)
	defer closed(s)
	keys, err := s.rawMode(o.MakeRaw)
	if err != nil {
		return -1, err
	}
	defer func() {
		// Every way out, a panic included, ends here: the drawing erased,
		// the cursor shown, the terminal restored, once.
		if rerr := s.end(); rerr != nil && err == nil {
			index, err = -1, fmt.Errorf("the terminal could not be restored (run reset): %w", rerr)
		}
	}()
	if s.abandoned() {
		// Abandoned as raw mode was entered: Abandon has restored it.
		return -1, ErrCancelled
	}
	// What was typed before the first frame: while gray fetched the list,
	// say, which it does before it opens the picker.
	_ = discard()
	if err := s.draw(); err != nil {
		return -1, err
	}
	settle, settled := after(Settle), false
	var dec decoder
	buf := make([]byte, readSize)
	for {
		n, rerr := keys.Read(buf)
		if !settled {
			select {
			case <-settle:
				settled = true
			default:
			}
		}
		var events []event
		switch {
		case n > 0:
			events = dec.feed(buf[:n])
		case rerr == nil:
			events = dec.idle()
		}
		if !settled {
			// Keys that were on their way as the list appeared: decoded, so
			// that a sequence they began is not taken for typing, and
			// dropped.
			events = nil
		}
		changed := false
		for _, ev := range events {
			switch s.handle(ev) {
			case outcomeChosen:
				return s.matches[s.sel], nil
			case outcomeCancelled:
				return -1, ErrCancelled
			case outcomeChanged:
				changed = true
			}
		}
		if err := ctx.Err(); err != nil {
			return -1, err
		}
		if s.abandoned() {
			return -1, ErrCancelled
		}
		switch {
		case errors.Is(rerr, io.EOF):
			return -1, ErrTerminalClosed
		case rerr != nil:
			return -1, fmt.Errorf("reading the terminal: %w", rerr)
		}
		if changed {
			if err := s.draw(); err != nil {
				return -1, err
			}
		}
	}
}

// prepared is an item as the picker shows and matches it.
type prepared struct {
	line   string // cleaned: one line
	key    string // the short id, cleaned and in lower case
	search string // the title as fold leaves it
}

// session is one open picker.
type session struct {
	out      io.Writer
	prompt   string
	width    int
	height   int
	items    []prepared
	matches  []int  // the indexes of the items that match the filter, in order
	sel      int    // the selected match, an index into matches
	top      int    // the first match in view
	filter   []rune // what has been typed
	slash    bool   // / began a filter, which is still empty
	stale    bool   // the filter changed since matches were found
	searches int    // how often matches were found, for tests
	footer   string // a line below the status line, or ""

	mu    sync.Mutex  // serialises the writes to out
	drawn bool        // something was written to out; under mu
	ended atomic.Bool // the drawing is over: Pick ended, or Abandon

	// terminal is the lock of the terminal's mode: held while raw mode is
	// entered and while it is restored, and over restore, restored and
	// restoreErr. It is a channel of one rather than a sync.Mutex so that
	// a test (testing/synctest) can see Abandon wait on it.
	terminal   chan struct{}
	restore    func() error // nil until raw mode is on
	restored   bool
	restoreErr error
}

func newSession(items []Item, o Options) *session {
	s := &session{out: o.Out, prompt: termtext.Squeeze(termtext.Clean(o.Prompt)), width: o.Width, height: o.Height,
		terminal: make(chan struct{}, 1), footer: termtext.Squeeze(termtext.Clean(o.Footer))}
	if s.width <= 0 {
		s.width = defaultWidth
	}
	if s.height <= 0 {
		s.height = defaultHeight
	}
	s.items = make([]prepared, len(items))
	for i, it := range items {
		s.items[i] = prepared{
			line:   termtext.Clean(it.Line),
			key:    strings.ToLower(termtext.Clean(it.Key)),
			search: fold(it.Search),
		}
	}
	s.refilter()
	return s
}

// outcome is what a key does.
type outcome int

const (
	outcomeNone      outcome = iota // nothing changes
	outcomeChanged                  // the frame changes
	outcomeChosen                   // the selected item is chosen
	outcomeCancelled                // nothing is chosen
)

// handle applies ev to s.
func (s *session) handle(ev event) outcome {
	switch ev.k {
	case keyUp:
		return s.move(-1)
	case keyDown:
		return s.move(1)
	case keyPageUp:
		return s.move(-s.height)
	case keyPageDown:
		return s.move(s.height)
	case keyHome:
		return s.move(-len(s.items))
	case keyEnd:
		return s.move(len(s.items))
	case keyEnter:
		s.findMatches()
		if len(s.matches) == 0 {
			return outcomeNone
		}
		return outcomeChosen
	case keyEscape, keyInterrupt:
		return outcomeCancelled
	case keyEOF:
		if s.filtering() {
			return outcomeNone
		}
		return outcomeCancelled
	case keyBackspace:
		switch {
		case len(s.filter) > 0:
			s.filter = s.filter[:len(s.filter)-1]
		case s.slash:
			s.slash = false
			return outcomeChanged
		default:
			return outcomeNone
		}
		s.stale = true
		return outcomeChanged
	case keyClear:
		if len(s.filter) == 0 {
			return outcomeNone
		}
		s.filter = nil
		s.stale = true
		return outcomeChanged
	case keyRune:
		return s.typed(ev.r)
	}
	return outcomeNone
}

// typed applies a character: before a filter has begun, j, k and q move
// and cancel, and / begins a filter; any other character that can be
// typed into a filter begins it or adds to it.
func (s *session) typed(r rune) outcome {
	if !s.filtering() {
		switch r {
		case 'j':
			return s.move(1)
		case 'k':
			return s.move(-1)
		case 'q':
			return outcomeCancelled
		case '/':
			s.slash = true
			return outcomeChanged
		}
	}
	if !typeable(r) || len(s.filter) >= maxFilter {
		return outcomeNone
	}
	s.filter = append(s.filter, r)
	s.slash = false
	s.stale = true
	return outcomeChanged
}

// typeable reports whether r may be typed into a filter: a character that
// shows (a letter, mark, number, punctuation mark, symbol or space) and
// that the cleaner keeps as it is.
func typeable(r rune) bool {
	return unicode.IsGraphic(r) && termtext.Clean(string(r)) == string(r)
}

// filtering reports whether a filter has begun: something typed, or /.
func (s *session) filtering() bool { return s.slash || len(s.filter) > 0 }

// move moves the selection by d matches, held to the list's ends, and
// scrolls to keep it in view.
func (s *session) move(d int) outcome {
	s.findMatches()
	if len(s.matches) == 0 {
		return outcomeNone
	}
	sel := min(max(s.sel+d, 0), len(s.matches)-1)
	if sel == s.sel {
		return outcomeNone
	}
	s.sel = sel
	s.scroll()
	return outcomeChanged
}

// scroll keeps the selection within the rows in view.
func (s *session) scroll() {
	switch {
	case s.sel < s.top:
		s.top = s.sel
	case s.sel >= s.top+s.height:
		s.top = s.sel - s.height + 1
	}
}

// inView is how many matches are in view.
func (s *session) inView() int { return min(len(s.matches)-s.top, s.height) }

// findMatches brings the matches up to date with the filter, once however
// many characters changed it: a paste costs one search, not one a
// character.
func (s *session) findMatches() {
	if s.stale {
		s.stale = false
		s.refilter()
	}
}

// refilter finds the items that match the filter, and selects the first.
func (s *session) refilter() {
	s.searches++
	want := fold(string(s.filter))
	prefix := strings.ToLower(termtext.Clean(string(s.filter)))
	s.matches = s.matches[:0]
	for i, it := range s.items {
		if want == "" || strings.Contains(it.search, want) || (prefix != "" && strings.HasPrefix(it.key, prefix)) {
			s.matches = append(s.matches, i)
		}
	}
	s.sel, s.top = 0, 0
}

// fold is s as the filter compares it: cleaned, its runs of spaces made
// one, composed (NFC), and each character case-folded (simple folding, to
// the smallest character of its case orbit, so that K, k and the Kelvin
// sign are one), then composed again.
func fold(s string) string {
	s = norm.NFC.String(termtext.Squeeze(termtext.Clean(s)))
	var b strings.Builder
	for _, r := range s {
		b.WriteRune(foldRune(r))
	}
	return norm.NFC.String(b.String())
}

// foldRune is the smallest character in r's simple case-folding orbit.
func foldRune(r rune) rune {
	least := r
	for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
		least = min(least, f)
	}
	return least
}

// draw writes s's frame, unless s has ended.
func (s *session) draw() error {
	s.findMatches()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ended.Load() {
		return nil
	}
	s.drawn = true
	_, err := io.WriteString(s.out, paint(s.view()))
	return err
}

// lockTerminal and unlockTerminal take and give back s.terminal.
func (s *session) lockTerminal()   { s.terminal <- struct{}{} }
func (s *session) unlockTerminal() { <-s.terminal }

// rawMode puts the terminal in raw mode with makeRaw and keeps how to
// restore it, unless s has ended already (Abandon), when it returns
// ErrCancelled having called nothing. It holds the terminal's lock
// throughout, which restoreTerminal takes too: whatever the moment of a
// second stop signal, Abandon either finds the terminal not yet raw, and
// then it never becomes so, or waits for raw mode to be on (a change of
// the terminal's settings, which needs no one to read the terminal) and
// restores it.
func (s *session) rawMode(makeRaw func() (io.Reader, func() error, error)) (io.Reader, error) {
	s.lockTerminal()
	defer s.unlockTerminal()
	if s.ended.Load() {
		return nil, ErrCancelled
	}
	keys, restore, err := makeRaw()
	if err != nil {
		return nil, fmt.Errorf("the terminal cannot be used for the picker: %w; give a task reference instead", err)
	}
	s.restore = restore
	return keys, nil
}

// restoreTerminal restores the terminal, once, if raw mode was entered,
// and returns restore's error.
func (s *session) restoreTerminal() error {
	s.lockTerminal()
	defer s.unlockTerminal()
	if s.restore != nil && !s.restored {
		s.restored = true // as sync.Once: once, even if restore panics
		s.restoreErr = s.restore()
	}
	return s.restoreErr
}

// end erases the drawing, shows the cursor and restores the terminal, the
// first time it is called, and returns restore's error.
func (s *session) end() (err error) {
	if !s.ended.CompareAndSwap(false, true) {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// Restored even if the write panics.
	defer func() { err = s.restoreTerminal() }()
	_, _ = io.WriteString(s.out, erase())
	return nil
}

// abandoned reports whether s was ended by Abandon.
func (s *session) abandoned() bool { return s.ended.Load() }

// open is the picker that is open, if any, for Abandon.
var open struct {
	sync.Mutex
	s *session
}

func opened(s *session) {
	open.Lock()
	defer open.Unlock()
	open.s = s
}

func closed(s *session) {
	open.Lock()
	defer open.Unlock()
	if open.s == s {
		open.s = nil
	}
}

// Abandon ends the picker that is open, if any, for a process about to
// exit without letting Pick return, as gray does at a second stop signal,
// so that it never leaves the terminal in raw mode. A picker is open from
// before its terminal is put in raw mode until after it is restored, so
// that whenever Abandon returns, the terminal is not in raw mode.
//
// It waits for no one to read the terminal: it restores the terminal's
// settings first, which waits at most for a change of them already under
// way (raw mode being entered, or restored), and then erases the drawing
// and shows the cursor only when something was drawn and no draw is in
// progress (a write to a terminal nobody reads can wait for ever; gray's
// main bounds that with a hard exit). Pick, if it is still running, then
// enters no raw mode and draws nothing more, and returns ErrCancelled.
func Abandon() {
	open.Lock()
	s := open.s
	open.Unlock()
	if s == nil {
		return
	}
	first := s.ended.CompareAndSwap(false, true)
	_ = s.restoreTerminal()
	if first && s.mu.TryLock() {
		if s.drawn {
			_, _ = io.WriteString(s.out, erase())
		}
		s.mu.Unlock()
	}
}
