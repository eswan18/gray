package termtext

import (
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/mattn/go-runewidth"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// realText is text that must come through Clean unchanged: every script,
// accents composed and decomposed, CJK, emoji and their sequences.
var realText = []struct{ name, s string }{
	{"plain ASCII", "Buy milk, eggs & bread (2) — 50% off!"},
	{"accents, composed", "Café crème brûlée, naïve façade, Ångström"},
	{"accents, decomposed", "Cafe\u0301 cre\u0300me"},
	{"Vietnamese, stacked marks", "Tiếng Việt: ặ ẫ ợ"},
	{"CJK", "日本語のタスク 中文任务 한국어 할일"},
	{"Hebrew", "לקנות חלב"},
	{"Arabic", "شراء الحليب"},
	{"Persian with a zero-width non-joiner", "می\u200Cخواهم"},
	{"Devanagari with a zero-width joiner", "क\u094D\u200Dष"},
	{"Thai", "ซ\u0E37\u0E49อนม"},
	{"emoji", "👍 🎉 🥛"},
	{"emoji with a skin tone", "👍🏽"},
	{"a ZWJ family", "👨\u200D👩\u200D👧"},
	{"a rainbow flag (selector and joiner)", "🏳\uFE0F\u200D🌈"},
	{"a red heart with its selector", "❤\uFE0F"},
	{"a keycap", "1\uFE0F\u20E3"},
	{"a country flag", "🇺🇸🇫🇷"},
	{"the flag of Scotland (tags)", "\U0001F3F4\U000E0067\U000E0062\U000E0073\U000E0063\U000E0074\U000E007F"},
	{"a CJK ideographic variant", "葛\U000E0100"},
	{"Mongolian with a free variation selector", "ᠠ\u180B"},
	{"symbols and arrows", "→ ↻ ✓ ✗ ↷ ↺ ✎ € £ ¥ ° ± × ÷"},
	{"private use", "\uE000\uF8FF"},
	{"a literal replacement character", "a\uFFFDb"},
	{"an Arabic number sign (a visible format character)", "\u0600١٢٣"},
	{"no-break and wide spaces", "a\U000000A0b\U00003000c"},
	{"ten combining marks", "a" + strings.Repeat("\u0301", 10)},
}

func TestCleanKeepsRealText(t *testing.T) {
	for _, tt := range realText {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.s, Clean(tt.s))
		})
	}
}

func TestCleanReplacesWhatIsNotSafe(t *testing.T) {
	const r = "\uFFFD"
	tests := []struct{ name, in, want string }{
		// Escape sequences: the ESC (or the 8-bit introducer) goes, and
		// what followed it shows as text.
		{"a CSI colour", "\x1b[31mred\x1b[0m", r + "[31mred" + r + "[0m"},
		{"an OSC title with BEL", "\x1b]0;pwned\x07", r + "]0;pwned" + r},
		{"an OSC hyperlink with ST", "\x1b]8;;http://x\x1b\\click\x1b]8;;\x1b\\", r + "]8;;http://x" + r + "\\click" + r + "]8;;" + r + "\\"},
		{"a DCS", "\x1bP1$r\x1b\\", r + "P1$r" + r + "\\"},
		{"clear the screen", "\x1b[2J\x1b[H", r + "[2J" + r + "[H"},
		{"an 8-bit CSI as UTF-8", "\u009b2J", r + "2J"},
		{"an 8-bit OSC, ST, DCS, APC, PM and SOS", "\u009d0;x\u009c\u0090\u009f\u009e\u0098", r + "0;x" + strings.Repeat(r, 5)},
		{"an 8-bit CSI as a raw byte", "\x9b2J", r + "2J"},
		{"NEL", "a\u0085b", "a" + r + "b"},
		// C0 controls and DEL.
		{"NUL", "a\x00b", "a" + r + "b"},
		{"BEL", "a\x07b", "a" + r + "b"},
		{"backspace", "abc\x08\x08\x08xyz", "abc" + r + r + r + "xyz"},
		{"vertical tab and form feed", "a\x0bb\x0cc", "a" + r + "b" + r + "c"},
		{"DEL", "a\x7fb", "a" + r + "b"},
		// Line breaks: a space each, a CR LF pair once.
		{"tab", "a\tb", "a b"},
		{"line feed", "a\nb", "a b"},
		{"carriage return", "a\rb", "a b"},
		{"CR LF", "a\r\nb", "a b"},
		{"LF CR", "a\n\rb", "a  b"},
		{"a forged row", "Buy milk\n  beef  Pay the invoice  today", "Buy milk   beef  Pay the invoice  today"},
		{"line and paragraph separators", "a\u2028b\u2029c", "a b c"},
		// Bidirectional controls.
		{"RLO", "abc\u202Edcba", "abc" + r + "dcba"},
		{"every embedding and override", "\u202A\u202B\u202C\u202D\u202E", strings.Repeat(r, 5)},
		{"isolates", "\u2066\u2067\u2068\u2069", strings.Repeat(r, 4)},
		{"marks", "\u200E\u200F\u061C", strings.Repeat(r, 3)},
		// Invisible characters.
		{"a zero-width space", "pay\u200Bpal", "pay" + r + "pal"},
		// Kept characters that hide text where nothing needs them (review M1):
		// a joiner between Latin letters, a selector after an ordinary letter.
		{"a zero-width joiner inside a Latin word", "ad\U0000200Dmin", "ad" + r + "min"},
		{"a zero-width non-joiner inside a Latin word", "ad\U0000200Cmin", "ad" + r + "min"},
		{"a joiner between an emoji and a letter", "\U0001F468\U0000200Da", "\U0001F468" + r + "a"},
		{"a joiner between Arabic and Latin", "\U00000628\U0000200Cb", "\U00000628" + r + "b"},
		{"a variation selector after a letter", "admin\U0000FE0F", "admin" + r},
		{"a variation selector after a digit with no keycap", "1\U0000FE0F", "1" + r},
		{"an ideographic variation selector after a letter", "a\U000E0100", "a" + r},
		{"a word joiner and a BOM", "a\u2060b\uFEFFc", "a" + r + "b" + r + "c"},
		{"a soft hyphen", "a\u00ADb", "a" + r + "b"},
		{"invisible operators", "a\u2061\u2062\u2063\u2064b", "a" + strings.Repeat(r, 4) + "b"},
		{"Hangul fillers", "\U00003164\U0000FFA0\U0000115F\U00001160", strings.Repeat(r, 4)},
		{"a combining grapheme joiner", "a\u034Fb", "a" + r + "b"},
		{"interlinear annotation", "a\uFFF9b\uFFFAc\uFFFB", "a" + r + "b" + r + "c" + r},
		{"tags smuggling ASCII", "ok\U000E0069\U000E0067\U000E006E", "ok" + r + r + r},
		{"a flag with too many tags", "\U0001F3F4" + strings.Repeat("\U000E0061", 8) + "\U000E007F", "\U0001F3F4" + strings.Repeat(r, 9)},
		{"a flag without its cancel tag", "\U0001F3F4\U000E0067\U000E0062", "\U0001F3F4" + r + r},
		{"tags after something not a flag", "x\U000E0067\U000E007F", "x" + r + r},
		{"upper-case tag letters in a flag", "\U0001F3F4\U000E0047\U000E007F", "\U0001F3F4" + r + r},
		// Joiners and selectors out of place.
		{"a joiner at the start", "\u200Dabc", r + "abc"},
		{"a joiner at the end", "abc\u200D", "abc" + r},
		{"a joiner before a space", "a\u200D b", "a" + r + " b"},
		{"a joiner after a space", "a \u200Db", "a " + r + "b"},
		{"two joiners", "a\u200D\u200Db", "a" + r + r + "b"},
		{"a selector at the start", "\uFE0Fa", r + "a"},
		{"a second selector", "\u2764\uFE0F\uFE0E", "\u2764\uFE0F" + r},
		{"selectors smuggling data", "\u845B" + strings.Repeat("\uFE01", 4) + strings.Repeat("\U000E0101", 2), "\u845B\uFE01" + strings.Repeat(r, 5)},
		{"selectors smuggling data after a letter", "a" + strings.Repeat("\uFE01", 4), "a" + strings.Repeat(r, 4)},
		{"a selector after a joiner", "a\u200D\uFE0Fb", "a" + r + r + "b"},
		// Invalid UTF-8.
		{"a lone continuation byte", "a\x80b", "a" + r + "b"},
		{"a truncated sequence", "a\xe2\x82", "a" + r + r},
		{"an encoded surrogate", "a\xed\xa0\x80b", "a" + r + r + r + "b"},
		{"an overlong slash", "a\xc0\xafb", "a" + r + r + "b"},
		{"0xFF", "\xff", r},
		// Stacked marks.
		{"Zalgo", "a" + strings.Repeat("\u0301", 30) + "b", "a" + strings.Repeat("\u0301", 10) + r + "b"},
		{"eleven marks", "a" + strings.Repeat("\u0300", 11), "a" + strings.Repeat("\u0300", 10) + r},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Clean(tt.in)
			assert.Equal(t, tt.want, got)
			assert.Equal(t, got, Clean(got), "Clean is not idempotent")
		})
	}
}

// unsafeIn returns a description of the first rune of s that Clean should
// never leave, or "". It is an independent statement of the rules, so the
// fuzzer checks Clean against it rather than against itself.
func unsafeIn(s string) string {
	if !utf8.ValidString(s) {
		return "invalid UTF-8"
	}
	runes := []rune(s)
	for i, r := range runes {
		prev, next := rune(-1), rune(-1)
		if i > 0 {
			prev = runes[i-1]
		}
		if i+1 < len(runes) {
			next = runes[i+1]
		}
		switch {
		case r < 0x20 || r >= 0x7f && r <= 0x9f:
			return "a control character"
		case r == 0x2028 || r == 0x2029:
			return "a line separator"
		case unicode.Is(unicode.Bidi_Control, r):
			return "a bidirectional control"
		case r == 0x200d || r == 0x200c:
			if !visibleBefore(runes[:i]) || !isBase(next) {
				return "a joiner out of place"
			}
			base := baseBefore(runes[:i])
			pictographs := r == 0x200d && pictograph(base) && pictograph(next)
			if !pictographs && !oneScript(base, next) {
				return "a joiner between characters that need none"
			}
		case unicode.Is(unicode.Variation_Selector, r):
			if prev < 0 || unicode.Is(unicode.Variation_Selector, prev) || !visibleBefore(runes[:i]) {
				return "a variation selector out of place"
			}
			base := baseBefore(runes[:i])
			keycap := strings.ContainsRune("0123456789#*", base) && r == 0xFE0F && next == 0x20E3
			if !pictograph(base) && !unicode.Is(unicode.Han, base) && !unicode.Is(unicode.Mongolian, base) && !keycap {
				return "a variation selector after a character that has no variants"
			}
		case r >= 0xE0000 && r <= 0xE007F:
			if !inFlag(runes, i) {
				return "a tag outside a flag"
			}
		case unicode.Is(unicode.Cf, r) && !unicode.Is(unicode.Prepended_Concatenation_Mark, r),
			unicode.Is(unicode.Other_Default_Ignorable_Code_Point, r):
			return "an invisible character"
		}
	}
	return ""
}

// baseBefore is the last rune before a joiner or selector that is not a
// mark, a joiner or a selector.
func baseBefore(before []rune) rune {
	for i := len(before) - 1; i >= 0; i-- {
		r := before[i]
		if !unicode.IsMark(r) && !unicode.Is(unicode.Variation_Selector, r) && r != 0x200d && r != 0x200c {
			return r
		}
	}
	return -1
}

// pictograph is the oracle's own idea of an emoji: the pictographic
// planes and the symbol blocks emoji are drawn from.
func pictograph(r rune) bool {
	return r >= 0x1F000 && r <= 0x1FAFF || r >= 0x2190 && r <= 0x2BFF || r == 0xA9 || r == 0xAE ||
		r == 0x203C || r == 0x2049 || r == 0x2122 || r == 0x2139 || r == 0x24C2 || r == 0x3030 || r == 0x303D ||
		r == 0x3297 || r == 0x3299
}

// oneScript reports whether a and b are of one script whose letters a
// joiner may stand between.
func oneScript(a, b rune) bool {
	for _, s := range []*unicode.RangeTable{unicode.Arabic, unicode.Syriac, unicode.Nko, unicode.Mongolian,
		unicode.Devanagari, unicode.Bengali, unicode.Gurmukhi, unicode.Gujarati, unicode.Oriya, unicode.Tamil,
		unicode.Telugu, unicode.Kannada, unicode.Malayalam, unicode.Sinhala, unicode.Tibetan, unicode.Myanmar,
		unicode.Khmer} {
		if unicode.Is(s, a) && unicode.Is(s, b) {
			return true
		}
	}
	return false
}

// visibleBefore reports whether the runes before a joiner or selector end
// in a visible character, possibly followed by its marks and selector.
func visibleBefore(before []rune) bool {
	for i := len(before) - 1; i >= 0; i-- {
		r := before[i]
		switch {
		case unicode.IsMark(r):
			continue
		case r == 0x200d || r == 0x200c:
			return false
		}
		return isBase(r) || r >= 0xE0000 && r <= 0xE007F
	}
	return false
}

// inFlag reports whether runes[i], a tag, is inside a subdivision flag.
func inFlag(runes []rune, i int) bool {
	start := i
	for start > 0 && runes[start-1] >= 0xE0000 && runes[start-1] <= 0xE007F {
		start--
	}
	return start > 0 && runes[start-1] == 0x1F3F4
}

func TestUnsafeInAgreesWithTheTable(t *testing.T) {
	for _, tt := range realText {
		assert.Empty(t, unsafeIn(tt.s), tt.name)
	}
	for _, s := range []string{"\x1b", "\u202E", "a\u200Bb", "\u200Da", "\x80", "a\nb", "\U000E0041"} {
		assert.NotEmpty(t, unsafeIn(s), "%q", s)
	}
}

func FuzzClean(f *testing.F) {
	for _, tt := range realText {
		f.Add(tt.s)
	}
	for _, s := range []string{"\x1b[31mred", "\x1b]0;pwned\x07", "a\r\nb", "\u202Eabc", "\xff\xfe", "a\u200D\u200Db",
		"\U0001F3F4\U000E0067\U000E007F", "a" + strings.Repeat("\u0301", 12), "\u009b2J",
		"\U0001F1A8\U0000200D\U0001F469", // a cut after a joiner, found by the fuzzer
		"ad\U0000200Dmin", "admin\U0000FE0F", "1\U0000FE0F\U000020E3"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		got := Clean(s)
		if why := unsafeIn(got); why != "" {
			t.Fatalf("Clean(%q) = %q, which holds %s", s, got, why)
		}
		if again := Clean(got); again != got {
			t.Fatalf("Clean is not idempotent: Clean(%q) = %q, and again %q", s, got, again)
		}
		out, offsets := CleanWithOffsets(s)
		if out != got {
			t.Fatalf("CleanWithOffsets(%q) = %q, Clean %q", s, out, got)
		}
		if n := countRunes(s); len(offsets) != n+1 || offsets[n] != len(out) {
			t.Fatalf("CleanWithOffsets(%q): %d offsets for %d runes, last %v of %d", s, len(offsets), n, offsets, len(out))
		}
		for i := 1; i < len(offsets); i++ {
			if offsets[i] < offsets[i-1] {
				t.Fatalf("CleanWithOffsets(%q): offsets go back: %v", s, offsets)
			}
		}
		for _, line := range Lines(s) {
			if why := unsafeIn(line); why != "" {
				t.Fatalf("Lines(%q) has a line %q holding %s", s, line, why)
			}
		}
		for _, w := range []int{0, 1, 2, 5, 10} {
			cut := Truncate(got, w)
			if Width(cut) > w {
				t.Fatalf("Truncate(%q, %d) = %q, %d columns", got, w, cut, Width(cut))
			}
			if !utf8.ValidString(cut) {
				t.Fatalf("Truncate(%q, %d) = %q, not UTF-8", got, w, cut)
			}
			if why := unsafeIn(cut); why != "" {
				t.Fatalf("Truncate(%q, %d) = %q, which holds %s", got, w, cut, why)
			}
		}
	})
}

// countRunes counts s's runes as utf8.DecodeRuneInString steps through
// them: each invalid byte is one.
func countRunes(s string) int {
	n := 0
	for i := 0; i < len(s); {
		_, size := utf8.DecodeRuneInString(s[i:])
		i += size
		n++
	}
	return n
}

func TestCleanWithOffsets(t *testing.T) {
	out, offsets := CleanWithOffsets("é\x1b[1\r\nx")
	assert.Equal(t, "é\uFFFD[1 x", out)
	// é, ESC, [, 1, CR, LF, x, and the end.
	assert.Equal(t, []int{0, 2, 5, 6, 7, 8, 8, 9}, offsets)
}

func TestLines(t *testing.T) {
	assert.Equal(t, []string{"one", "two", "", "three", "four", "five"},
		Lines("one\ntwo\r\n\rthree\u2028four\u2029five"))
	assert.Equal(t, []string{""}, Lines(""))
	assert.Equal(t, []string{"a\uFFFD[2Jb", "\uFFFD"}, Lines("a\x1b[2Jb\n\u202E"))
}

func TestWidth(t *testing.T) {
	tests := []struct {
		s    string
		want int
	}{
		{"", 0},
		{"Buy milk", 8},
		{"日本語", 6},
		{"한국어", 6},
		{"👍", 2},
		{"👍🏽", 2},
		{"👨\u200D👩\u200D👧", 2},
		{"🇺🇸", 2},
		{"Cafe\u0301", 4},
		{"…", 1},
		{"↻", 1},
		{"✓", 1},
		{"\uFFFD", 1},
		{"αβγ", 3}, // East Asian ambiguous: one column each, whatever the locale
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, Width(tt.s), "%q", tt.s)
	}
}

// TestWidthIgnoresTheLocale: go-runewidth's package-level condition follows
// LANG and RUNEWIDTH_EASTASIAN at start-up; gray's widths do not.
func TestWidthIgnoresTheLocale(t *testing.T) {
	was := runewidth.DefaultCondition.EastAsianWidth
	runewidth.DefaultCondition.EastAsianWidth = true
	defer func() { runewidth.DefaultCondition.EastAsianWidth = was }()
	require.Equal(t, 2, runewidth.StringWidth("…"), "the package's own condition, East Asian")
	assert.Equal(t, 1, Width("…"))
	assert.Equal(t, 3, Width("αβγ"))
}

func TestTruncate(t *testing.T) {
	tests := []struct {
		s    string
		w    int
		want string
	}{
		{"Buy milk", 20, "Buy milk"},
		{"Buy milk", 8, "Buy milk"},
		{"Buy milk", 7, "Buy mi…"},
		{"Buy milk", 1, "…"},
		{"Buy milk", 0, ""},
		{"Buy milk", -3, ""},
		{"日本語のタスク", 7, "日本語…"},
		{"日本語のタスク", 6, "日本…"},
		{"Cafe\u0301 au lait", 4, "Caf…"},
		{"Cafe\u0301 au lait", 5, "Cafe\u0301…"},
		{"ab👨\u200D👩\u200D👧cd", 4, "ab…"},
		{"ab👨\u200D👩\u200D👧cd", 5, "ab👨\u200D👩\u200D👧…"},
		{"🇺🇸🇫🇷🇩🇪", 4, "🇺🇸…"},
	}
	for _, tt := range tests {
		got := Truncate(tt.s, tt.w)
		assert.Equal(t, tt.want, got, "Truncate(%q, %d)", tt.s, tt.w)
		assert.LessOrEqual(t, Width(got), max(tt.w, 0))
	}
}

func TestCleanCutAndPad(t *testing.T) {
	assert.Equal(t, "\uFFFD[1mBold…", CleanCut("\x1b[1mBold title", 9))
	assert.Equal(t, "日本  ", Pad("日本", 6))
	assert.Equal(t, "日本語", Pad("日本語", 4))
}

func TestCutBytesAndRunes(t *testing.T) {
	family := "\U0001F468\u200d\U0001F469\u200d\U0001F467" // 18 bytes, 5 runes, one cluster
	flags := "\U0001F1FA\U0001F1F8\U0001F1EB\U0001F1F7"    // two flags, 8 bytes and 2 runes each
	tests := []struct {
		s          string
		n          int
		bytes, run string
	}{
		{"abcdef", 4, "abcd", "abcd"},
		{"abcdef", 10, "abcdef", "abcdef"},
		{"abcdef", 0, "", ""},
		{"\u00e9\u00e9\u00e9", 3, "\u00e9", "\u00e9\u00e9\u00e9"},
		{"e\u0301e\u0301", 2, "", "e\u0301"},
		{"e\u0301e\u0301", 3, "e\u0301", "e\u0301"},
		{"ab" + family + "cd", 10, "ab", "ab" + family + "cd"},
		{"ab" + family + "cd", 6, "ab", "ab"},
		{"ab" + family + "cd", 20, "ab" + family, "ab" + family + "cd"},
		{flags, 6, "", flags},
		{flags, 8, "\U0001F1FA\U0001F1F8", flags},
		{flags, 3, "", "\U0001F1FA\U0001F1F8"},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.bytes, CutBytes(tt.s, tt.n), "CutBytes(%q, %d)", tt.s, tt.n)
		assert.Equal(t, tt.run, CutRunes(tt.s, tt.n), "CutRunes(%q, %d)", tt.s, tt.n)
	}
}

func TestVisible(t *testing.T) {
	for _, s := range []string{"a", " x ", "日本", "👍", "\x1b[31m", "-", "Cafe\u0301"} {
		assert.True(t, Visible(s), "%q", s)
	}
	for _, s := range []string{"", "   ", "\t\n", "\u200b", "\u200b\u200c\u2060\ufeff", "\x1b", "\u202e", "\u0301\u0302",
		"\u3164", "\ufffd", "\xff", "\u2028",
		// Blank glyphs: characters that draw nothing (review M1).
		"\U00002800", "\U0001D159", "\U00002800 \U0001D159", "\U0000115F", "\U00001160", "\U0000FFA0"} {
		assert.False(t, Visible(s), "%q", s)
	}
}
