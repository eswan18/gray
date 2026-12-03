package termtext

import (
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
)

// family is a man, a woman and a girl joined by zero-width joiners: one
// grapheme cluster that gray's measure counts as 2 columns and many
// terminals draw as three emoji, 6 columns.
var family = "\U0001F468\u200d\U0001F469\u200d\U0001F467"

func TestMaxWidth(t *testing.T) {
	for _, tt := range []struct {
		s           string
		width, most int
	}{
		{"abc", 3, 3},
		{"牛乳", 4, 4},
		{family, 2, 6},
		{strings.Repeat(family, 3), 6, 18},
		{"❤\ufe0f", 1, 2},              // a heart with its emoji selector: 2 wherever it is drawn as an emoji
		{"\ufffd", 1, 2},               // U+FFFD is of ambiguous width
		{Ellipsis, 1, 2},               // and so is the ellipsis
		{"Cafe\u0301", 4, 4},           // a combining accent takes no column
		{"αβγ", 3, 6},                  // Greek: ambiguous width
		{"\U0001F44D\U0001F3FD", 2, 4}, // a thumb and its skin tone
	} {
		assert.Equal(t, tt.width, Width(tt.s), "Width(%q)", tt.s)
		assert.Equal(t, tt.most, MaxWidth(tt.s), "MaxWidth(%q)", tt.s)
		assert.GreaterOrEqual(t, MaxWidth(tt.s), Width(tt.s))
	}
}

func TestCutMax(t *testing.T) {
	assert.Equal(t, "abc", CutMax("abc", 3))
	assert.Equal(t, "a"+Ellipsis, CutMax("abcd", 3), "the ellipsis counts 2")
	assert.Equal(t, "", CutMax("abc", 0))
	assert.Equal(t, "牛"+Ellipsis, CutMax("牛乳です", 5))
	assert.Equal(t, family, CutMax(family, 6))
	cut := CutMax(strings.Repeat(family, 40), 20)
	assert.LessOrEqual(t, MaxWidth(cut), 20, "%q", cut)
	assert.True(t, utf8.ValidString(cut))
	// One cluster wider than the room is split rather than kept whole.
	long := strings.Repeat("\U0001F468\u200d", 39) + "\U0001F468"
	assert.LessOrEqual(t, MaxWidth(CutMax(long, 20)), 20)
	assert.NotEmpty(t, CutMax(long, 20))
	assert.LessOrEqual(t, MaxWidth(CutMax("abc", 1)), 1)
}

func TestWrap(t *testing.T) {
	assert.Equal(t, []string{"one two", "three"}, Wrap("one two three", 8))
	assert.Equal(t, []string{"one two three"}, Wrap("one two three", 0), "no width: as it is")
	assert.Equal(t, []string{"abcd", "efgh", "ij"}, Wrap("abcdefghij", 4), "a word longer than the line is split")
	// Spaces that would push text to the next line: the text starts a line
	// of its own, its leading spaces dropped.
	assert.Equal(t, []string{"", "you · 2026-12-02 09:00"},
		Wrap(strings.Repeat(" ", 76)+"  you · 2026-12-02 09:00", 76))
	assert.Equal(t, []string{"  - 1040"}, Wrap("  - 1040", 76), "the spaces that start a line are kept when it fits")
	for _, line := range Wrap(strings.Repeat(family+" ", 30), 10) {
		assert.LessOrEqual(t, MaxWidth(line), 10, "%q", line)
		assert.Equal(t, strings.TrimSpace(line), line)
	}
	assert.Equal(t, []string{""}, Wrap("", 10))
	// After a break at a space, what follows it may still not fit with the
	// next character: it breaks again.
	for _, line := range Wrap("error: \ufffd\ufffd\ufffd\ufffd\ufffd\U0001F00D"+family+family, 18) {
		assert.LessOrEqual(t, MaxWidth(line), 18, "%q", line)
	}
}

func TestSqueeze(t *testing.T) {
	assert.Equal(t, "Buy oat milk", Squeeze("Buy   oat  milk"))
	assert.Equal(t, " a b ", Squeeze(Clean("   a \t b   ")), "after cleaning, a tab is a space too")
	assert.Equal(t, "", Squeeze(""))
	// Any space character, alone or in a run, is one ordinary space, so no
	// kind of space can set a title out as columns (review M2).
	assert.Equal(t, "Buy oat milk", Squeeze("Buy\U000000A0\U000000A0\U000000A0oat\U00003000milk"))
	assert.Equal(t, "a b c d", Squeeze("a\U00002000\U00002001\U0000200Ab\U0000202Fc\U0000205F\t d"))
	assert.Equal(t, "a b", Squeeze("a\U000000A0b"))
	assert.Equal(t, "日本 語", Squeeze("日本\U00003000\U00003000語"))
}

// FuzzWrap: whatever the text, CutMax and Wrap keep within the width by the
// upper bound, keep valid UTF-8, and Wrap's lines after the first start
// with something other than a space and lose none of the text but spaces.
func FuzzWrap(f *testing.F) {
	f.Add(strings.Repeat(" ", 76) + "  you")
	f.Add(strings.Repeat(family, 20))
	f.Add("one two three four five six seven")
	f.Fuzz(func(t *testing.T, s string) {
		s = Clean(s)
		for _, w := range []int{2, 5, 10, 20, 80} {
			if cut := CutMax(s, w); MaxWidth(cut) > w || !utf8.ValidString(cut) {
				t.Fatalf("CutMax(%q, %d) = %q", s, w, cut)
			}
			lines := Wrap(s, w)
			var kept strings.Builder
			for i, line := range lines {
				if MaxWidth(line) > w || !utf8.ValidString(line) || strings.HasSuffix(line, " ") ||
					i > 0 && startsWithSpace(line) {
					t.Fatalf("Wrap(%q, %d)[%d] = %q", s, w, i, line)
				}
				kept.WriteString(line)
			}
			if strings.ReplaceAll(kept.String(), " ", "") != strings.ReplaceAll(s, " ", "") {
				t.Fatalf("Wrap(%q, %d) lost text: %q", s, w, lines)
			}
		}
	})
}

// startsWithSpace reports whether line starts with a space that is a
// character of its own, not one that carries a combining mark.
func startsWithSpace(line string) bool {
	if !strings.HasPrefix(line, " ") {
		return false
	}
	next, _ := utf8.DecodeRuneInString(line[1:])
	return !unicode.IsMark(next)
}

func TestCutMaxLeft(t *testing.T) {
	assert.Equal(t, "abc", CutMaxLeft("abc", 3))
	assert.Equal(t, "…ef", CutMaxLeft("abcdef", 4))
	assert.Equal(t, "…語", CutMaxLeft("日本語", 4))
	assert.Equal(t, "", CutMaxLeft("abc", 0))
	for _, s := range []string{"abcdef", "日本語のテキスト", "a\u0301b\u0301c\u0301d"} {
		for w := 1; w < 12; w++ {
			got := CutMaxLeft(s, w)
			assert.LessOrEqual(t, MaxWidth(got), max(w, 2), "%q at %d: %q", s, w, got)
			assert.True(t, strings.HasSuffix(s, strings.TrimPrefix(got, Ellipsis)), "%q at %d: %q", s, w, got)
		}
	}
}
