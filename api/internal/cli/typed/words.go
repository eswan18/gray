package typed

import (
	"unicode"
	"unicode/utf8"
)

// isSpace is design 5.1's white space: Unicode's White_Space, exactly as
// unicode.IsSpace gives it. U+200B and U+FEFF are not.
func isSpace(r rune) bool { return unicode.IsSpace(r) }

// family is a quote character's family (design 5.1): 1 double, 2 single,
// 0 none. No other quotation mark counts.
func family(r rune) int {
	switch r {
	case '"', '\U0000201C', '\U0000201D':
		return 1
	case '\'', '\U00002018', '\U00002019':
		return 2
	}
	return 0
}

// isSigil reports whether r begins a name (design 5.3): / a project's, +
// and # a label's.
func isSigil(r rune) bool { return r == '/' || r == '+' || r == '#' }

// word is a word of the text (design 5.2).
type word struct {
	start, end   int    // code points, end exclusive
	bstart, bend int    // the same, in bytes
	text         string // as typed
	before       string // the white space before it; "" for the first word
	quoted       bool   // it begins with a quoted span: title text, never read
	named        bool   // it is a sigil (/, + or #) and a quoted span, after a backslash or not
	name         string // that span's content
	// backslashed is true when its first code point is a backslash, U+005C,
	// and more follow: it is an escape when the rest would begin a marker
	// (design 5.3), and text either way.
	backslashed bool
}

// backslash is the one code point that escapes (design 5.3): not the
// full-width backslash, the yen or won sign a font may draw for it, or the
// set minus.
const backslash = '\\'

// unescaped is w without its first code point, a backslash, standing in its
// place: what the escape test reads (design 5.3).
func (w word) unescaped() word {
	u := w
	u.start, u.bstart, u.text, u.backslashed = w.start+1, w.bstart+1, w.text[1:], false
	return u
}

// split splits text into words (design 5.2): white space between words is
// skipped; a quote character that is a word's first code point, or its
// second after a sigil (/, + or #), or its third after a backslash and a
// sigil, opens a quoted span when a later code point of its family is
// followed by white space or the end of the text, which closes it and ends
// the word; otherwise a word runs to the next white space.
func split(text string) []word {
	// Each code point and the byte it starts at. A byte that begins no
	// character is a code point of its own, as range over a string reads
	// it.
	var rs []rune
	var at []int
	for b := 0; b < len(text); {
		r, n := utf8.DecodeRuneInString(text[b:])
		rs = append(rs, r)
		at = append(at, b)
		b += n
	}
	at = append(at, len(text))

	// closer[f][k] is the first code point from k on of family f+1 that is
	// followed by white space or the end, or -1: each opening quote's
	// closing quote is found at once, so a text of quotes that never close
	// is split in linear time.
	n := len(rs)
	var closer [2][]int
	for f := range closer {
		closer[f] = make([]int, n+1)
		closer[f][n] = -1
	}
	for k := n - 1; k >= 0; k-- {
		closer[0][k], closer[1][k] = closer[0][k+1], closer[1][k+1]
		if f := family(rs[k]); f != 0 && (k+1 == n || isSpace(rs[k+1])) {
			closer[f-1][k] = k
		}
	}

	var ws []word
	for i := 0; i < n; {
		j := i
		for j < n && isSpace(rs[j]) {
			j++
		}
		if j == n {
			break
		}
		w := word{start: j}
		if len(ws) > 0 {
			w.before = text[at[i]:at[j]]
		}
		q := j // where an opening quote may be: first, after a sigil, or after a backslash and a sigil
		switch {
		case rs[j] == backslash && j+2 < n && isSigil(rs[j+1]):
			q = j + 2
		case isSigil(rs[j]) && j+1 < n:
			q = j + 1
		}
		end := -1
		if f := family(rs[q]); f != 0 {
			if c := closer[f-1][q+1]; c >= 0 {
				end = c + 1
			}
		}
		if end >= 0 {
			w.quoted = q == j
			if q != j {
				w.named, w.name = true, text[at[q+1]:at[end-1]]
			}
		} else {
			for end = j; end < n && !isSpace(rs[end]); end++ {
			}
		}
		w.end, w.bstart, w.bend = end, at[j], at[end]
		w.text = text[w.bstart:w.bend]
		w.backslashed = rs[j] == backslash && end-j > 1
		ws = append(ws, w)
		i = end
	}
	return ws
}
