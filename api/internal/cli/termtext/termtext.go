// Package termtext makes text from outside gray safe to print on a
// terminal, and measures it in the terminal's columns. It is the one place
// gray cleans text: the API client, sign-in, the commands and render all
// call Clean, so that a task's title, a server's error, identity's error
// description, a keychain's error or a file's contents can never run an
// escape sequence, move the cursor, reorder what is shown, hide characters
// or forge a line of gray's own output.
//
// What each kind of character becomes (Clean):
//
//   - Tab, line feed, carriage return (a CR LF pair counts once), and
//     Unicode's line and paragraph separators (U+2028, U+2029): one space,
//     so that a field stays on its line.
//   - Every other control character, C0 (U+0000–U+001F), DEL (U+007F) and
//     C1 (U+0080–U+009F, which holds NEL and the 8-bit CSI, OSC, DCS, ST,
//     SOS, PM and APC): U+FFFD. ESC is one of them, so no escape sequence
//     survives: what followed the ESC (such as "[31m" or "]0;title") is
//     shown as the plain text it is.
//   - Invalid UTF-8, each byte that does not start a valid sequence: U+FFFD.
//   - Bidirectional controls (U+061C, U+200E, U+200F, U+202A–U+202E,
//     U+2066–U+2069): U+FFFD, so that text cannot be shown in another order
//     than it is read.
//   - Other invisible characters, the default-ignorable code points and
//     the other format characters (zero-width space U+200B, word joiner
//     U+2060, the byte order mark U+FEFF, the soft hyphen U+00AD, the
//     Hangul fillers, tags U+E0000–U+E007F, variation selectors and the
//     like): U+FFFD, so that hidden text shows. Three are kept where real
//     text needs them, and only there: a zero-width joiner or non-joiner
//     (U+200D, U+200C) between two visible characters, as in emoji
//     sequences and in Persian and Indic scripts; one variation selector
//     after a visible character, as in a red heart emoji or a CJK variant; and the tag
//     characters of an emoji subdivision flag (🏴, one to seven tag letters
//     or digits, and a cancel tag), as in the flag of Scotland.
//   - Combining marks beyond the tenth on one character: the eleventh
//     becomes U+FFFD and the rest are removed, so that stacked marks
//     cannot spill over the lines around them. Real text uses far fewer.
//
// Everything else is kept as it is: letters of every script, right-to-left
// ones included, accents and other combining marks, CJK, emoji, symbols,
// private-use characters. Clean is idempotent: Clean(Clean(s)) ==
// Clean(s).
//
// Widths are display columns (Width), counted by grapheme cluster with
// go-runewidth: a CJK character or an emoji is two columns, a combining
// mark none. Characters whose width depends on the locale (East Asian
// ambiguous width) count as one column whatever the locale, so that
// output does not change with LANG.
package termtext

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/clipperhouse/uax29/v2/graphemes"
	"github.com/mattn/go-runewidth"
)

// Replacement is what a character that is not safe to show becomes.
const Replacement = '\uFFFD'

// Ellipsis ends text that was cut short.
const Ellipsis = "…"

// maxMarks is the most combining marks kept on one character.
const maxMarks = 10

// maxFlagTags is the most tag characters an emoji subdivision flag may
// have before its cancel tag.
const maxFlagTags = 7

const (
	zwnj      = '\u200C'
	zwj       = '\u200D'
	lineSep   = '\u2028'
	paraSep   = '\u2029'
	blackFlag = '\U0001F3F4'
	cancelTag = '\U000E007F'
)

// Clean returns s as one line that is safe on a terminal, as the package
// comment says.
func Clean(s string) string {
	out, _ := clean(s, false)
	return out
}

// CleanWithOffsets is Clean that also says where each of s's characters
// went: offsets[i] is the byte offset in the result at which the i-th rune
// of s begins (each invalid byte counting as one rune), and the last of
// offsets, one more than s has runes, is the result's length. A character
// that was removed begins where the next one does.
func CleanWithOffsets(s string) (string, []int) {
	return clean(s, true)
}

// cleaner is Clean's state.
type cleaner struct {
	b       strings.Builder
	record  bool
	offsets []int
	// attached: the last character written is a visible one, or a mark or
	// variation selector on one, so a joiner or a variation selector may
	// follow it.
	attached bool
	// selector: the visible character last written has its variation
	// selector already.
	selector bool
	// marks counts the combining marks written in a row; past maxMarks the
	// rest of the run is removed.
	marks int
	// last is the last character written that is not a mark, a joiner or
	// a selector: what a joiner or a selector after it belongs to.
	last rune
}

func clean(s string, record bool) (string, []int) {
	c := &cleaner{record: record}
	c.b.Grow(len(s))
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		c.mark()
		switch {
		case r == utf8.RuneError && size <= 1:
			c.replace()
		case r == '\r' && i+1 < len(s) && s[i+1] == '\n':
			c.space()
			c.mark() // the LF of the pair is removed
			size = 2
		case r == '\t' || r == '\n' || r == '\r' || r == lineSep || r == paraSep:
			c.space()
		case unicode.IsControl(r), unicode.Is(unicode.Bidi_Control, r):
			c.replace()
		case r == zwj || r == zwnj:
			if next, _ := utf8.DecodeRuneInString(s[i+size:]); c.attached && isBase(next) && joins(r, c.last, next) {
				c.b.WriteRune(r)
				c.attached, c.selector, c.marks = false, false, 0
			} else {
				c.replace()
			}
		case unicode.Is(unicode.Variation_Selector, r):
			if next, _ := utf8.DecodeRuneInString(s[i+size:]); c.attached && !c.selector && selects(c.last, r, next) {
				c.b.WriteRune(r)
				c.selector = true
			} else {
				c.replace()
			}
		case isInvisible(r):
			c.replace()
		case unicode.IsMark(r):
			c.combining(r)
		case r == blackFlag:
			c.base(r)
			if n := flagTags(s[i+size:]); n > 0 {
				for _, t := range s[i+size : i+size+n] {
					c.mark()
					c.b.WriteRune(t)
				}
				size += n
			}
		default:
			c.base(r)
		}
		i += size
	}
	if c.record {
		c.offsets = append(c.offsets, c.b.Len())
	}
	return c.b.String(), c.offsets
}

// mark records where the input's next rune begins in the output.
func (c *cleaner) mark() {
	if c.record {
		c.offsets = append(c.offsets, c.b.Len())
	}
}

// base writes a character that is not a mark, a joiner or a selector.
func (c *cleaner) base(r rune) {
	c.b.WriteRune(r)
	c.attached, c.selector, c.marks, c.last = isBase(r), false, 0, r
}

// combining writes a combining mark, up to maxMarks in a row; the next
// becomes U+FFFD and the rest of the run is removed.
func (c *cleaner) combining(r rune) {
	switch {
	case c.marks < maxMarks:
		c.b.WriteRune(r)
	case c.marks == maxMarks:
		c.b.WriteRune(Replacement)
		c.attached, c.selector = false, false
	default:
		return
	}
	c.marks++
}

func (c *cleaner) replace() {
	c.b.WriteRune(Replacement)
	c.attached, c.selector, c.marks, c.last = false, false, 0, Replacement
}

func (c *cleaner) space() {
	c.b.WriteByte(' ')
	c.attached, c.selector, c.marks, c.last = false, false, 0, ' '
}

// joiningScripts are the scripts whose text needs a zero-width joiner or
// non-joiner between its letters: the Arabic family, and the Brahmic
// scripts of South and South-East Asia, whose conjuncts they shape.
var joiningScripts = []*unicode.RangeTable{
	unicode.Arabic, unicode.Syriac, unicode.Nko, unicode.Mongolian, unicode.Devanagari, unicode.Bengali,
	unicode.Gurmukhi, unicode.Gujarati, unicode.Oriya, unicode.Tamil, unicode.Telugu, unicode.Kannada,
	unicode.Malayalam, unicode.Sinhala, unicode.Tibetan, unicode.Myanmar, unicode.Khmer,
}

// sameJoiningScript reports whether a and b are letters of one script of
// joiningScripts.
func sameJoiningScript(a, b rune) bool {
	for _, s := range joiningScripts {
		if unicode.Is(s, a) && unicode.Is(s, b) {
			return true
		}
	}
	return false
}

// joins reports whether the joiner j belongs between prev, the visible
// character before it (its marks and selector aside), and next: a
// zero-width joiner inside an emoji sequence, or either joiner between two
// letters of a script that needs it. Anywhere else it would only hide
// text: ad<ZWJ>min shows as admin.
func joins(j, prev, next rune) bool {
	if j == zwj && isEmoji(prev) && isEmoji(next) {
		return true
	}
	return sameJoiningScript(prev, next)
}

// keycapBases are the characters a keycap sequence (1, U+FE0F, U+20E3)
// starts with.
const keycapBases = "0123456789#*"

// enclosingKeycap ends a keycap sequence.
const enclosingKeycap = '\u20E3'

// selects reports whether the variation selector vs belongs after base:
// after an emoji, or a keycap's digit, # or * that the keycap mark follows,
// to choose its look; after a CJK ideograph or a Mongolian letter, to
// choose its variant. After anything else it would only hide text:
// admin<VS> shows as admin.
func selects(base, vs, next rune) bool {
	switch {
	case isEmoji(base), unicode.Is(unicode.Han, base), unicode.Is(unicode.Mongolian, base):
		return true
	case strings.ContainsRune(keycapBases, base):
		return vs == '\uFE0F' && next == enclosingKeycap
	}
	return false
}

// emojiRanges are where Unicode's pictographic characters, the bases and
// parts of emoji sequences, lie: the Unicode data's Extended_Pictographic,
// which Go's unicode package does not carry, to within the blocks that
// hold it.
var emojiRanges = &unicode.RangeTable{
	R16: []unicode.Range16{
		{Lo: 0x00A9, Hi: 0x00A9, Stride: 1}, {Lo: 0x00AE, Hi: 0x00AE, Stride: 1},
		{Lo: 0x203C, Hi: 0x203C, Stride: 1}, {Lo: 0x2049, Hi: 0x2049, Stride: 1},
		{Lo: 0x2122, Hi: 0x2122, Stride: 1}, {Lo: 0x2139, Hi: 0x2139, Stride: 1},
		{Lo: 0x2190, Hi: 0x21FF, Stride: 1}, {Lo: 0x2300, Hi: 0x23FF, Stride: 1},
		{Lo: 0x24C2, Hi: 0x24C2, Stride: 1}, {Lo: 0x25A0, Hi: 0x27BF, Stride: 1},
		{Lo: 0x2934, Hi: 0x2935, Stride: 1}, {Lo: 0x2B00, Hi: 0x2BFF, Stride: 1},
		{Lo: 0x3030, Hi: 0x3030, Stride: 1}, {Lo: 0x303D, Hi: 0x303D, Stride: 1},
		{Lo: 0x3297, Hi: 0x3297, Stride: 1}, {Lo: 0x3299, Hi: 0x3299, Stride: 1},
	},
	R32: []unicode.Range32{{Lo: 0x1F000, Hi: 0x1FAFF, Stride: 1}},
}

// isEmoji reports whether r is a pictographic character (emojiRanges).
func isEmoji(r rune) bool { return unicode.Is(emojiRanges, r) }

// blank are characters that are graphic to Unicode but draw nothing: the
// braille blank and the musical null notehead. (The Hangul fillers, which
// draw nothing either, are invisible characters Clean replaces.)
func blank(r rune) bool { return r == '\u2800' || r == '\U0001D159' }

// isBase reports whether r is a visible character that a joiner may join
// or a variation selector may follow: a letter, digit, punctuation mark or
// symbol, and not a space, a mark, an invisible character or U+FFFD.
func isBase(r rune) bool {
	return r != Replacement && unicode.IsGraphic(r) && !unicode.IsSpace(r) && !unicode.IsMark(r) && !isInvisible(r)
}

// isInvisible reports whether r is a format character (other than the
// visible Arabic and Syriac number signs, which are format characters too)
// or a default-ignorable code point: characters a terminal shows as
// nothing at all.
func isInvisible(r rune) bool {
	switch {
	case r < 0xAD:
		return false
	case unicode.Is(unicode.Cf, r):
		return !unicode.Is(unicode.Prepended_Concatenation_Mark, r)
	}
	return unicode.Is(unicode.Other_Default_Ignorable_Code_Point, r) || unicode.Is(unicode.Variation_Selector, r)
}

// flagTags returns the length in bytes of the tag characters that begin s
// when they complete an emoji subdivision flag: one to maxFlagTags tag
// digits or lower-case tag letters, then a cancel tag; otherwise 0.
func flagTags(s string) int {
	n := 0
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == cancelTag && n > 0:
			return i + size
		case n < maxFlagTags && (r >= 0xE0030 && r <= 0xE0039 || r >= 0xE0061 && r <= 0xE007A):
			n++
			i += size
		default:
			return 0
		}
	}
	return 0
}

// Lines returns s's lines, each cleaned. s is split at each line feed,
// carriage return (a CR LF pair is one break), and line or paragraph
// separator. It is for text shown over several lines, such as a task's
// description or a comment's body, whose lines the caller indents so that
// none of them can pass for a line of gray's own.
func Lines(s string) []string {
	var lines []string
	start := 0
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == '\r' && i+1 < len(s) && s[i+1] == '\n':
			lines = append(lines, Clean(s[start:i]))
			start = i + 2
			size = 2
		case r == '\n' || r == '\r' || r == lineSep || r == paraSep:
			lines = append(lines, Clean(s[start:i]))
			start = i + size
		}
		i += size
	}
	return append(lines, Clean(s[start:]))
}

// condition measures widths the same way whatever the environment holds:
// runewidth.NewCondition and the package's own functions follow LANG,
// LC_ALL, LC_CTYPE and RUNEWIDTH_EASTASIAN.
var condition = &runewidth.Condition{EastAsianWidth: false, StrictEmojiNeutral: true}

// Width is the number of columns s takes on a terminal. s should be clean:
// a control character counts as none.
func Width(s string) int { return condition.StringWidth(s) }

// Truncate returns s cut to at most w columns, ending in "…" when it was
// cut, and "" when w is not positive. It cuts only between grapheme
// clusters, so it never splits a character, a character from its marks, or
// an emoji sequence.
func Truncate(s string, w int) string {
	switch {
	case w <= 0:
		return ""
	case Width(s) <= w:
		return s
	}
	cut := condition.Truncate(s, w, Ellipsis)
	if kept, ok := strings.CutSuffix(cut, Ellipsis); ok {
		return dropJoiners(kept) + Ellipsis
	}
	return cut
}

// dropJoiners is s without the zero-width joiners and non-joiners that end
// it: where text is cut, a joiner would join what is kept to the ellipsis.
func dropJoiners(s string) string {
	for {
		r, size := utf8.DecodeLastRuneInString(s)
		if r != zwj && r != zwnj {
			return s
		}
		s = s[:len(s)-size]
	}
}

// CleanCut is Truncate(Clean(s), w): text from outside gray as one safe
// line of at most w columns.
func CleanCut(s string, w int) string { return Truncate(Clean(s), w) }

// Pad returns s followed by spaces to w columns; s as wide or wider is
// returned as it is.
func Pad(s string, w int) string {
	if n := w - Width(s); n > 0 {
		return s + strings.Repeat(" ", n)
	}
	return s
}

// CutBytes returns the longest start of s that is at most n bytes and ends
// between two grapheme clusters. s should be clean (valid UTF-8). It bounds
// how much of a long text is kept, without splitting a character, a
// character from its marks, or an emoji sequence.
func CutBytes(s string, n int) string {
	return cutWhile(s, func(end, _ int) bool { return end <= n })
}

// CutRunes is CutBytes counting runes rather than bytes.
func CutRunes(s string, n int) string {
	return cutWhile(s, func(_, runes int) bool { return runes <= n })
}

// cutWhile returns the longest run of s's grapheme clusters, from the
// start, for which within holds of the run's end and its count of runes.
func cutWhile(s string, within func(end, runes int) bool) string {
	end, runes := 0, 0
	g := graphemes.FromString(s)
	for g.Next() {
		n := runes + utf8.RuneCountInString(g.Value())
		if !within(g.End(), n) {
			break
		}
		end, runes = g.End(), n
	}
	return s[:end]
}

// Visible reports whether s, once cleaned, holds a character that shows
// something: a letter, digit, punctuation mark or symbol. Text that is
// empty, white space, invisible characters, blank glyphs (the braille
// blank, the musical null notehead), marks alone, or only what Clean
// replaced, is not.
func Visible(s string) bool {
	for _, r := range Clean(s) {
		if isBase(r) && !blank(r) {
			return true
		}
	}
	return false
}
