package typed

import (
	"strings"

	"github.com/eswan18/gray/api/internal/cli/dates"
)

// segment is a marker as Scan reads it (design 5.10, step 2): the words it
// would take and what they say, before anything that needs today or a
// list. Resolve decides whether it is taken.
type segment struct {
	kind        Kind
	first, last int // the words it covers, inclusive

	// due and date: the date and the time read, by their shapes (when.go).
	date                *dates.DateRead // nil for none (a time alone)
	dateFirst, dateLast int             // the date's words
	time                *timeRead       // nil for none
	timeFirst           bool            // the time came before the date (design 5.4's second form)

	// repeat: the preset and its rule, or why the period names none.
	preset, rule string
	periodFirst  int    // the period's first word
	badPeriod    string // WhyTooSmall or WhyTooLarge, or ""

	priority int    // priority
	name     string // project and label: the name, without its sigil or quotes
}

// keyword is word as the keywords and forms compare it (design 5.1): its
// ASCII letters in lower case, and ok false when it holds any code point
// outside printable ASCII, U+0021 to U+007E, so that a look-alike or a
// full-width letter is never read as one.
func keyword(word string) (string, bool) {
	b := []byte(word)
	for i, c := range b {
		switch {
		case c < 0x21 || c > 0x7e:
			return "", false
		case c >= 'A' && c <= 'Z':
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b), true
}

// isShortcut reports whether s is a word of design 5.3's row 4: "+", one or
// more ASCII digits, and one of d, w, m and y. Such a word is a relative
// date, never a label: it is dates.IsShortcutBody after the plus, the rule
// gray and the server hold a label's name to (migration 0012), so no label
// can be named by such a word.
func isShortcut(s string) bool {
	return s != "" && s[0] == '+' && dates.IsShortcutBody(s[1:])
}

// sigilKind is what a word that begins with sigil names (design 5.3, rows
// 5 and 6): a project after /, a label after + or #.
func sigilKind(sigil byte) Kind {
	if sigil == '/' {
		return KindProject
	}
	return KindLabel
}

// hashName reports whether name, what follows a # in a plain word, makes
// the word a label word (design 5.3, row 6): when it holds a code point
// other than an ASCII digit or #. So an issue number (#123), # alone and a
// heading's ## are text, with no note: # is common in titles where + is
// not. A label whose name is all digits takes + (+123) or quotes (#"123").
// A byte that begins no character is a code point that is neither.
func hashName(name string) bool {
	for i := 0; i < len(name); i++ {
		if c := name[i]; c != '#' && (c < '0' || c > '9') {
			return true
		}
	}
	return false
}

// readMarkers reads ws left to right (design 5.10, step 2): at each word
// not yet in a marker, the marker it begins, if any, or whether it is an
// escape: a backslash, then what would begin a marker in its place. A
// marker's words are never read again, whether Resolve takes it or not. An
// escape covers its own word only, and is never read: reading goes on at
// the next word. A word that begins with a backslash is never a marker's,
// so it is always met here. escapes are the escapes' words.
func readMarkers(ws []word) (segs []segment, escapes []int) {
	for i := 0; i < len(ws); {
		if w := ws[i]; w.backslashed {
			ws[i] = w.unescaped()
			_, ok := markerAt(ws, i)
			ws[i] = w
			if ok {
				escapes = append(escapes, i)
			}
			i++
			continue
		}
		if seg, ok := markerAt(ws, i); ok {
			segs = append(segs, seg)
			i = seg.last + 1
			continue
		}
		i++
	}
	return segs, escapes
}

// markerAt is the marker ws[i] begins (design 5.3), or false when it is
// text. A word that begins with a backslash begins none.
func markerAt(ws []word, i int) (segment, bool) {
	w := ws[i]
	switch {
	case w.quoted, w.backslashed:
		return segment{}, false
	case w.named:
		// Rows 5 and 6: a sigil and a quoted span with content, whatever
		// the content: #"123" names the label 123.
		if w.name == "" {
			return segment{}, false
		}
		return segment{kind: sigilKind(w.text[0]), first: i, last: i, name: w.name}, true
	}
	if s, ok := keyword(w.text); ok {
		switch s {
		case "due", "du": // du is due typed short, the same in everything (row 1)
			return dueAt(ws, i)
		case "every":
			return everyAt(ws, i)
		case "p1", "p2", "p3", "p4":
			return segment{kind: KindPriority, first: i, last: i, priority: int(s[1] - '0')}, true
		}
		if isShortcut(s) {
			return relativeAt(ws, i), true
		}
	}
	// Rows 5 and 6: a sigil and at least one more code point; after #, one
	// that is neither an ASCII digit nor #.
	if len(w.text) > 1 && isSigil(rune(w.text[0])) && (w.text[0] != '#' || hashName(w.text[1:])) {
		return segment{kind: sigilKind(w.text[0]), first: i, last: i, name: w.text[1:]}, true
	}
	return segment{}, false
}

// source is seg's source text: from its first word's first code point to
// its last word's last, as typed.
func (s *Scanned) source(seg segment) string { return s.between(seg.first, seg.last) }

// between is the text from word first's first code point to word last's
// last, as typed.
func (s *Scanned) between(first, last int) string {
	return s.text[s.words[first].bstart:s.words[last].bend]
}

// span is seg's span.
func (s *Scanned) span(seg segment) Span {
	return Span{s.words[seg.first].start, s.words[seg.last].end}
}

// title is the words not taken, each after the first with the white space
// that came before it in the text, an escape without its backslash, and
// nothing around them (design 5.9).
func (s *Scanned) title(taken []bool) string {
	var b strings.Builder
	first := true
	for i, w := range s.words {
		if taken[i] {
			continue
		}
		if !first {
			b.WriteString(w.before)
		}
		if s.escaped[i] {
			b.WriteString(w.text[1:])
		} else {
			b.WriteString(w.text)
		}
		first = false
	}
	return b.String()
}

// escapeOffsets are the code point offsets of the escapes' backslashes, in
// text order (design 5.15).
func (s *Scanned) escapeOffsets() []int {
	out := []int{}
	for i, w := range s.words {
		if s.escaped[i] {
			out = append(out, w.start)
		}
	}
	return out
}
