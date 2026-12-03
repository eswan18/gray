package picker

import (
	"unicode/utf8"
)

// key is what a keystroke, or a sequence of bytes a terminal sends for one,
// means to the picker. Anything else a terminal sends is no key, and is
// ignored.
type key int

const (
	keyRune      key = iota + 1 // a character: event.r
	keyUp                       // ↑, Ctrl-P
	keyDown                     // ↓, Ctrl-N
	keyPageUp                   // Page Up
	keyPageDown                 // Page Down
	keyHome                     // Home
	keyEnd                      // End
	keyEnter                    // Enter (CR or LF)
	keyEscape                   // Escape on its own
	keyInterrupt                // Ctrl-C
	keyEOF                      // Ctrl-D
	keyBackspace                // Backspace or Delete (DEL, BS)
	keyClear                    // Ctrl-U: clears the filter
)

// event is one key, with its character for keyRune.
type event struct {
	k key
	r rune
}

// The bytes the decoder knows on their own.
const (
	esc       = 0x1b
	ctrlC     = 0x03
	ctrlD     = 0x04
	backspace = 0x08
	ctrlN     = 0x0e
	ctrlP     = 0x10
	ctrlU     = 0x15
	del       = 0x7f
)

// maxPending bounds the bytes of one escape sequence or character the
// decoder holds while it waits for the rest: a sequence longer than this is
// none the picker knows, and is dropped.
const maxPending = 32

// decoder turns the terminal's bytes into keys. It is fed chunk by chunk,
// as reads return them, and holds an escape sequence or a character that a
// chunk ends in the middle of until the next chunk completes it: a terminal
// usually writes a sequence whole, but a read can still split it (a slow
// link, or a buffer that fills). A lone ESC is the Escape key only once a
// moment has passed with no byte after it (idle), since it also starts
// every sequence. Bytes that make no key the picker knows (an unknown
// sequence, a control character, an invalid UTF-8 byte) are dropped; no
// byte is ever echoed.
type decoder struct {
	pending []byte
	// skipping is a CSI sequence too long to hold, dropped as it comes,
	// up to and including its final byte.
	skipping bool
}

// feed decodes chunk, after whatever an earlier chunk left pending, and
// returns the keys it completes, in order.
func (d *decoder) feed(chunk []byte) []event {
	for d.skipping && len(chunk) > 0 {
		c := chunk[0]
		chunk = chunk[1:]
		if c < 0x20 || c > 0x3f {
			// Its final byte, or a byte that ends it anyway.
			d.skipping = false
		}
	}
	d.pending = append(d.pending, chunk...)
	var out []event
	b := d.pending
	for len(b) > 0 {
		ev, n := decodeOne(b)
		if n == 0 {
			// Incomplete: wait for more, unless it is already too long to
			// be anything the picker knows; a CSI sequence that long is
			// dropped to its end.
			if len(b) > maxPending {
				d.skipping = len(b) >= 2 && b[0] == esc && b[1] == '['
				b = nil
			}
			break
		}
		if ev.k != 0 {
			out = append(out, ev)
		}
		b = b[n:]
	}
	d.pending = append(d.pending[:0], b...)
	return out
}

// idle is a moment passed with no byte from the terminal: a pending lone
// ESC was the Escape key, and anything else pending is a sequence cut
// short, dropped.
func (d *decoder) idle() []event {
	lone := len(d.pending) == 1 && d.pending[0] == esc
	d.pending = d.pending[:0]
	d.skipping = false
	if lone {
		return []event{{k: keyEscape}}
	}
	return nil
}

// decodeOne decodes the key at the start of b: the event (k 0 for bytes
// that are no key) and how many bytes it took, or n 0 when b holds only
// the start of a sequence or character and more must come.
func decodeOne(b []byte) (ev event, n int) {
	switch c := b[0]; {
	case c == esc:
		return decodeEscape(b)
	case c == '\r' || c == '\n':
		return event{k: keyEnter}, 1
	case c == ctrlP:
		return event{k: keyUp}, 1
	case c == ctrlN:
		return event{k: keyDown}, 1
	case c == ctrlC:
		return event{k: keyInterrupt}, 1
	case c == ctrlD:
		return event{k: keyEOF}, 1
	case c == del || c == backspace:
		return event{k: keyBackspace}, 1
	case c == ctrlU:
		return event{k: keyClear}, 1
	case c < 0x20:
		return event{}, 1 // another control character: no key
	case c < utf8.RuneSelf:
		return event{k: keyRune, r: rune(c)}, 1
	}
	if !utf8.FullRune(b) {
		return event{}, 0
	}
	r, size := utf8.DecodeRune(b)
	if r == utf8.RuneError && size <= 1 {
		return event{}, 1 // a byte that starts no character
	}
	return event{k: keyRune, r: r}, size
}

// decodeEscape decodes b, which starts with ESC: a CSI sequence (ESC [
// parameters final), an SS3 one (ESC O letter), two ESCs (the first is the
// Escape key), or ESC and another byte (Alt and a key, which the picker
// does not use).
func decodeEscape(b []byte) (event, int) {
	if len(b) < 2 {
		return event{}, 0
	}
	switch b[1] {
	case '[':
		return decodeCSI(b)
	case 'O':
		if len(b) < 3 {
			return event{}, 0
		}
		return event{k: map[byte]key{'A': keyUp, 'B': keyDown, 'H': keyHome, 'F': keyEnd, 'M': keyEnter}[b[2]]}, 3
	case esc:
		return event{k: keyEscape}, 1
	}
	if b[1] >= utf8.RuneSelf {
		if !utf8.FullRune(b[1:]) {
			return event{}, 0
		}
		_, size := utf8.DecodeRune(b[1:])
		return event{}, 1 + size
	}
	return event{}, 2
}

// decodeCSI decodes a CSI sequence, ESC [ then parameter bytes (0x30–0x3F),
// intermediate bytes (0x20–0x2F) and one final byte (0x40–0x7E). The
// arrows, Home and End are known whatever their parameters (a modifier
// such as Ctrl changes nothing here), and Page Up and Down as 5~ and 6~;
// any other sequence is no key. A byte that cannot be part of a CSI ends
// it there, as no key.
func decodeCSI(b []byte) (event, int) {
	i := 2
	for i < len(b) && b[i] >= 0x20 && b[i] <= 0x3f {
		i++
	}
	if i == len(b) {
		return event{}, 0
	}
	final := b[i]
	if final < 0x40 || final > 0x7e {
		return event{}, i
	}
	params := string(b[2:i])
	switch final {
	case 'A':
		return event{k: keyUp}, i + 1
	case 'B':
		return event{k: keyDown}, i + 1
	case 'H':
		return event{k: keyHome}, i + 1
	case 'F':
		return event{k: keyEnd}, i + 1
	case '~':
		return event{k: map[string]key{"5": keyPageUp, "6": keyPageDown, "1": keyHome, "7": keyHome,
			"4": keyEnd, "8": keyEnd}[params]}, i + 1
	}
	return event{}, i + 1
}
