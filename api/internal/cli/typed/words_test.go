package typed

import (
	"fmt"
	"strings"
	"testing"
	"unicode"

	"github.com/stretchr/testify/require"
)

// wordString is a word as TestSplit writes it: [start,end) text kind, the
// kind plain, quoted or named:<name>.
func wordString(w word) string {
	kind := "plain"
	switch {
	case w.quoted:
		kind = "quoted"
	case w.named:
		kind = "named:" + w.name
	}
	if w.backslashed {
		kind += " backslashed"
	}
	return fmt.Sprintf("[%d,%d) %s %s", w.start, w.end, w.text, kind)
}

func TestSplit(t *testing.T) {
	for _, tt := range []struct {
		text  string
		words []string
	}{
		{`Read "due tomorrow" essay`, []string{"[0,4) Read plain", `[5,19) "due tomorrow" quoted`, "[20,25) essay plain"}},
		// No closing quote: the quote is an ordinary character (8.35).
		{`Read "due tomorrow`, []string{"[0,4) Read plain", `[5,9) "due plain`, "[10,18) tomorrow plain"}},
		{`Email /"Side project"`, []string{"[0,5) Email plain", `[6,21) /"Side project" named:Side project`}},
		{"Email /\U0000201CSide project\U0000201D", []string{"[0,5) Email plain",
			"[6,21) /\U0000201CSide project\U0000201D named:Side project"}},
		// Any member of a family opens, and any closes.
		{"Email /\U0000201DSide project\U0000201D", []string{"[0,5) Email plain",
			"[6,21) /\U0000201DSide project\U0000201D named:Side project"}},
		{"Email /\U00002018Side project'", []string{"[0,5) Email plain",
			"[6,21) /\U00002018Side project' named:Side project"}},
		{`Email /'Side project'`, []string{"[0,5) Email plain", `[6,21) /'Side project' named:Side project`}},
		// A double quote does not close a single one.
		{`Email /'Side project"`, []string{"[0,5) Email plain", `[6,12) /'Side plain`, `[13,21) project" plain`}},
		{`Fix Anna's bike`, []string{"[0,3) Fix plain", "[4,10) Anna's plain", "[11,15) bike plain"}},
		{`He said "a "b" c" d`, []string{"[0,2) He plain", "[3,7) said plain", `[8,14) "a "b" quoted`,
			`[15,17) c" plain`, "[18,19) d plain"}},
		{`"a" "b"`, []string{`[0,3) "a" quoted`, `[4,7) "b" quoted`}},
		// The quote before the comma is not followed by white space.
		{`"Side project",`, []string{`[0,5) "Side plain`, `[6,15) project", plain`}},
		{"a\U000000A0b", []string{"[0,1) a plain", "[2,3) b plain"}},
		{"a\U0000200Bb", []string{"[0,3) a\U0000200Bb plain"}},
		{"a\U0000FEFFb", []string{"[0,3) a\U0000FEFFb plain"}},
		{`/""`, []string{`[0,3) /"" named:`}},
		{`""`, []string{`[0,2) "" quoted`}},
		{`"`, []string{`[0,1) " plain`}},
		{`/"`, []string{`[0,2) /" plain`}},
		{`/ "a"`, []string{"[0,1) / plain", `[2,5) "a" quoted`}},
		{"+", []string{"[0,1) + plain"}},
		{"é x", []string{"[0,1) é plain", "[2,3) x plain"}},
		{"  a  ", []string{"[2,3) a plain"}},
		{"", nil},
		{" \t\n", nil},
		// The quote must open the word: in the middle of one it is a letter.
		{`x"a b"`, []string{`[0,3) x"a plain`, `[4,6) b" plain`}},
		// After /, + or #, and no other character.
		{`#"a b"`, []string{`[0,6) #"a b" named:a b`}},
		{"#\U00002018a b\U00002019", []string{"[0,6) #\U00002018a b\U00002019 named:a b"}},
		{`#"123"`, []string{`[0,6) #"123" named:123`}},
		{`#""`, []string{`[0,3) #"" named:`}},
		{"#", []string{"[0,1) # plain"}},
		{`# "a"`, []string{"[0,1) # plain", `[2,5) "a" quoted`}},
		{`x#"a b"`, []string{`[0,4) x#"a plain`, `[5,7) b" plain`}},
		{`@"a b"`, []string{`[0,3) @"a plain`, `[4,6) b" plain`}},
		{"\U0000FF03\"a b\"", []string{"[0,3) \U0000FF03\"a plain", "[4,6) b\" plain"}},
		{`+"to read"`, []string{`[0,10) +"to read" named:to read`}},
		// A backslash before a word: a quote opens after it and a sigil, and
		// after it alone does not; a backslash alone is no escape's.
		{`\/"a b"`, []string{`[0,7) \/"a b" named:a b backslashed`}},
		{`\#"a b" x`, []string{`[0,7) \#"a b" named:a b backslashed`, "[8,9) x plain"}},
		{`\/""`, []string{`[0,4) \/"" named: backslashed`}},
		{`\"a b"`, []string{`[0,3) \"a plain backslashed`, `[4,6) b" plain`}},
		{`\ x`, []string{`[0,1) \ plain`, "[2,3) x plain"}},
		{`x \`, []string{"[0,1) x plain", `[2,3) \ plain`}},
		{`\\p1`, []string{`[0,4) \\p1 plain backslashed`}},
		{`a\p1`, []string{`[0,4) a\p1 plain`}},
		{"\U0000FF3Cp1", []string{"[0,3) \U0000FF3Cp1 plain"}},
		// A closing quote followed by a letter does not close.
		{`"a"b c"`, []string{`[0,7) "a"b c" quoted`}},
		// Other quotation marks are characters (design 5.1).
		{"\U000000ABa b\U000000BB", []string{"[0,2) \U000000ABa plain", "[3,5) b\U000000BB plain"}},
		{"\U0000201Ea b\U0000201C", []string{"[0,2) \U0000201Ea plain", "[3,5) b\U0000201C plain"}},
	} {
		var words []string
		for _, w := range split(tt.text) {
			words = append(words, wordString(w))
		}
		require.Equal(t, tt.words, words, "%q", tt.text)
	}
}

// TestEveryWhiteSpaceSeparates: each code point of Unicode's White_Space
// separates words, as design 5.1 lists them, and no other does.
func TestEveryWhiteSpaceSeparates(t *testing.T) {
	listed := []rune{0x09, 0x0A, 0x0B, 0x0C, 0x0D, 0x20, 0x85, 0xA0, 0x1680, 0x2000, 0x2001, 0x2002, 0x2003, 0x2004,
		0x2005, 0x2006, 0x2007, 0x2008, 0x2009, 0x200A, 0x2028, 0x2029, 0x202F, 0x205F, 0x3000}
	is := map[rune]bool{}
	for _, r := range listed {
		is[r] = true
		require.Equal(t, []string{"[0,1) a plain", "[2,3) b plain"},
			[]string{wordString(split("a" + string(r) + "b")[0]), wordString(split("a" + string(r) + "b")[1])}, "%U", r)
	}
	for r := rune(0); r <= unicode.MaxRune; r++ {
		if is[r] {
			continue
		}
		if r >= 0xD800 && r <= 0xDFFF {
			continue
		}
		require.Len(t, split("a"+string(r)+"b"), 1, "%U is not white space", r)
	}
}

// TestSplitRebuildsTheText: the words, each after the first with the white
// space before it, are the text without the white space around it; and a
// word's offsets are its code points.
func TestSplitRebuildsTheText(t *testing.T) {
	for _, text := range propertyTexts(t) {
		var b strings.Builder
		rs := []rune(text)
		for i, w := range split(text) {
			if i > 0 {
				require.NotEmpty(t, w.before, "%q", text)
				require.Empty(t, strings.TrimFunc(w.before, unicode.IsSpace), "%q", text)
			}
			b.WriteString(w.before)
			b.WriteString(w.text)
			require.Equal(t, string(rs[w.start:w.end]), w.text, "%q", text)
		}
		require.Equal(t, strings.TrimFunc(text, unicode.IsSpace), b.String(), "%q", text)
	}
}

// TestSplitKeepsBytesThatAreNotUTF8: text that is not UTF-8, which only the
// command line can give, is kept as it was, each stray byte a code point.
func TestSplitKeepsBytesThatAreNotUTF8(t *testing.T) {
	text := "a\xff b\xe2\x80 c"
	ws := split(text)
	require.Len(t, ws, 3)
	require.Equal(t, "a\xff", ws[0].text)
	require.Equal(t, [2]int{0, 2}, [2]int{ws[0].start, ws[0].end})
	require.Equal(t, "b\xe2\x80", ws[1].text)
	require.Equal(t, [2]int{3, 6}, [2]int{ws[1].start, ws[1].end})
	require.Equal(t, [2]int{7, 8}, [2]int{ws[2].start, ws[2].end})
	r := parseWorld(t, text+" p1")
	require.Equal(t, text, r.Title)
	require.Equal(t, Span{9, 11}, r.Parts[0].Span)
}

// TestSplitIsLinear: a text of many opening quotes that never close is
// split in time proportional to its length.
func TestSplitIsLinear(t *testing.T) {
	text := strings.Repeat(`"a `, 200000)
	ws := split(text)
	require.Len(t, ws, 200000)
	r := parseWorld(t, text)
	require.Equal(t, strings.TrimSpace(text), r.Title)
}
