package termtext

import (
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/clipperhouse/uax29/v2/graphemes"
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

// The characters of East Asian ambiguous width that ordinary titles hold:
// typographic quotes and apostrophes, the ellipsis, dashes, the
// multiplication sign, the degree sign. Each is one column on an ordinary
// terminal and two on one set for East Asian text.
var ambiguous = []string{"’", "‘", "“", "”", "…", "—", "–", "×", "°", "§", "±"}

func TestSlack(t *testing.T) {
	for _, s := range ambiguous {
		assert.Equal(t, 1, Width(s), "%q", s)
		assert.Equal(t, 2, MaxWidth(s), "%q", s)
		assert.Equal(t, 1, Slack(s), "%q", s)
	}
	assert.Equal(t, 0, Slack("Buy milk"))
	assert.Equal(t, 0, Slack("牛乳"), "wide everywhere: no slack")
	assert.Equal(t, 1, Slack("Anna’s parents"))
	assert.Equal(t, 4, Slack(family))
	assert.Equal(t, 3, Slack("Жук"), "Cyrillic is of ambiguous width")
	assert.Equal(t, 0, Slack(""))
}

func TestCutColumn(t *testing.T) {
	assert.Equal(t, "abc", CutColumn("abc", 3, 0), "whole when it fits")
	assert.Equal(t, "ab"+Ellipsis, CutColumn("abcd", 3, 1), "the ellipsis is one column and one of slack")
	assert.Equal(t, "abc", CutColumn("abcd", 3, 0), "no slack for the ellipsis: as much as fits")
	assert.Equal(t, "Anna’s parents", CutColumn("Anna’s parents", 20, 1))
	assert.Equal(t, "Anna"+Ellipsis, CutColumn("Anna’s parents", 10, 1), "slack 1 is the ellipsis': the ’ does not fit")
	assert.Equal(t, "Anna’s pa"+Ellipsis, CutColumn("Anna’s parents", 10, 2))
	assert.Equal(t, Ellipsis, CutColumn(family+" dinner", 10, 3), "a cluster is never split")
	assert.Equal(t, family+" d"+Ellipsis, CutColumn(family+" dinner", 5, 5))
	assert.Equal(t, "", CutColumn("abc", 0, 5))
	for _, s := range []string{"abcdef", "Anna’s “gift” — maybe…", "Купить молоко", family + family + "x", "牛乳を買う", "áb́c"} {
		for w := 0; w <= 12; w++ {
			for slack := 0; slack <= 6; slack++ {
				got := CutColumn(s, w, slack)
				assert.LessOrEqual(t, Width(got), w, "%q at %d, %d: %q", s, w, slack, got)
				assert.LessOrEqual(t, Slack(got), slack, "%q at %d, %d: %q", s, w, slack, got)
				assert.True(t, strings.HasPrefix(s, strings.TrimSuffix(got, Ellipsis)), "%q at %d, %d: %q", s, w, slack, got)
				assert.Equal(t, bruteCutColumn(s, w, slack), got, "%q at %d, %d", s, w, slack)
			}
		}
	}
}

// bruteCutColumn is CutColumn by trying every start of s between grapheme
// clusters, longest first.
func bruteCutColumn(s string, w, slack int) string {
	if Width(s) <= w && Slack(s) <= slack {
		return s
	}
	starts := clusterStarts(s)
	for i := len(starts) - 1; i >= 0; i-- {
		head := dropJoiners(s[:starts[i]])
		if w >= 1 && slack >= 1 {
			if c := head + Ellipsis; Width(c) <= w && Slack(c) <= slack {
				return c
			}
			continue
		}
		if Width(head) <= w && Slack(head) <= slack {
			return head
		}
	}
	return ""
}

// clusterStarts are the byte offsets at which s's grapheme clusters
// begin, the first of them 0.
func clusterStarts(s string) []int {
	var out []int
	g := graphemes.FromString(s)
	for g.Next() {
		out = append(out, g.Start())
	}
	return out
}

func TestWidestColumn(t *testing.T) {
	assert.Equal(t, 10, WidestColumn("abc", 10, 10), "a text that fits whole fits any column up to the room")
	assert.Equal(t, 14, WidestColumn("Anna’s parents", 20, 14))
	assert.Equal(t, 12, WidestColumn("Anna’s parents", 14, 14), "Anna’s pare… is 12 columns and 14 at its widest")
	assert.Equal(t, 9, WidestColumn("abcdefghijkl", 10, 12), "abcdefgh… is 9 columns and 10 at its widest")
	assert.Equal(t, 5, WidestColumn("Купить молоко", 10, 13), "Купи… is 5 columns, and 10 at its widest")
	assert.Equal(t, 0, WidestColumn("abc", 0, 3))
	for _, s := range append([]string{"abcdef", "Anna’s “gift” — maybe…", "Купить молоко", family + family + "x",
		"牛乳を買う", "áb́c", "’’’’’’’’’’", ""}, ambiguous...) {
		for room := 0; room <= 30; room++ {
			for most := 0; most <= 25; most++ {
				assert.Equal(t, bruteWidestColumn(s, room, most), WidestColumn(s, room, most), "%q, room %d, most %d", s, room, most)
			}
		}
	}
}

// bruteWidestColumn is WidestColumn by trying every width.
func bruteWidestColumn(s string, room, most int) int {
	for w := most; w > 0; w-- {
		if w+Slack(Truncate(s, w)) <= room {
			return w
		}
	}
	return 0
}

// FuzzColumn: whatever the text, CutColumn keeps within both bounds, is a
// start of the text and the longest that does, and WidestColumn is the
// widest column that holds it.
func FuzzColumn(f *testing.F) {
	f.Add("Anna’s parents", 10, 2)
	f.Add(family+family, 5, 3)
	f.Add("Купить молоко", 8, 4)
	f.Fuzz(func(t *testing.T, s string, w, slack int) {
		s = Clean(s)
		if len(s) > 400 || w < 0 || w > 60 || slack < 0 || slack > 60 {
			t.Skip()
		}
		got := CutColumn(s, w, slack)
		if Width(got) > w || Slack(got) > slack || !strings.HasPrefix(s, strings.TrimSuffix(got, Ellipsis)) ||
			got != bruteCutColumn(s, w, slack) {
			t.Fatalf("CutColumn(%q, %d, %d) = %q, not %q", s, w, slack, got, bruteCutColumn(s, w, slack))
		}
		room := w + slack
		if want, got := bruteWidestColumn(s, room, w), WidestColumn(s, room, w); want != got {
			t.Fatalf("WidestColumn(%q, %d, %d) = %d, not %d", s, room, w, got, want)
		}
	})
}
