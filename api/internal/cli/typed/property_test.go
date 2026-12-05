package typed

import (
	"math/rand/v2"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/stretchr/testify/require"
)

// vocabulary is what randomTexts builds lines from: markers, their forms,
// near misses, names, quotes and white space.
var vocabulary = []string{
	// keywords and their near misses
	"due", "Due", "DUE", "dues", "overdue", "every", "Every", "everyday", "at", "AT",
	"p1", "p2", "P3", "p4", "p0", "p5", "p10", "p1.",
	// dates
	"today", "tod", "tomorrow", "tom", "Tom", "yesterday", "tmrw", "mon", "fri", "Friday", "sun", "tues",
	"apr", "April", "may", "dec", "sept", "15", "4", "31", "30", "0", "123", "2028", "1430", "0000",
	"4/15", "4/15/2028", "12/5", "13/1", "2/30", "4/15/28", "2027-04-15", "1899-12-31", "2201-01-01",
	"2026-02-30", "12-05", "02-29", "13-01", "+3d", "+3D", "+2w", "+1m", "+1y", "+0d", "+12345d", "+3", "+d",
	"+3x", "++3d", "fri.", "15,",
	// times
	"2pm", "2PM", "2:30pm", "14:30", "9:05", "noon", "12am", "12pm", "25:00", "9:75", "0am", "13pm", "2", "1430",
	"midnight", "2p",
	// periods
	"day", "days", "week", "weeks", "month", "year", "weekday", "month-end", "3", "2w", "3d", "0d", "1001d",
	"mon,wed,fri", "mon,", "wed,", "fri", "monday,FRIDAY", "mon,,wed", "now", "then", "other",
	// names
	"/Home", "/home", "/Hoem", "/Work", "/garden", "/Garden", `/"Side project"`, "/\U0000201CSide project\U0000201D",
	"/'Side project'", "/", "/api/v1", "//x", `/""`, "+errand", "+plumbing", "+urgent", "+health", `+"to read"`,
	"+Errand", "+", "C++", "2+2",
	// quotes, alone and in words
	`"`, "'", "\U0000201C", "\U0000201D", "\U00002018", "\U00002019", `"due`, `fri"`, `"p1"`, "Anna's", "'90s", "Smiths'",
	`"a b"`, "\U000000AB", "\U000000BB",
	// plain words, and words outside ASCII
	"Buy", "milk", "Call", "mom", "Fix", "sink", "the", "a", "é", "ｄｕｅ", "\U00000501ue", "Caf\U000000E9",
	"\U0000017Fun", "p\U0000200B1",
}

// separators are the white space randomTexts puts between words.
var separators = []string{" ", " ", " ", " ", "  ", "\t", "\U000000A0", "\U00003000", "\n", ""}

// randomTexts is n lines from a seeded generator over vocabulary and
// separators, the same for the same seed: the random group of Task 5's
// fixture is randomTexts(1, 2000).
func randomTexts(seed uint64, n int) []string {
	r := rand.New(rand.NewPCG(seed, 2026))
	texts := make([]string, n)
	for i := range texts {
		var b strings.Builder
		if r.IntN(8) == 0 {
			b.WriteString(separators[r.IntN(len(separators))])
		}
		for k := range 1 + r.IntN(8) {
			if k > 0 {
				b.WriteString(separators[r.IntN(len(separators))])
			}
			b.WriteString(vocabulary[r.IntN(len(vocabulary))])
		}
		if r.IntN(8) == 0 {
			b.WriteString(separators[r.IntN(len(separators))])
		}
		texts[i] = b.String()
	}
	return texts
}

// propertyTexts are every case's text and 2,000 random ones.
func propertyTexts(t testing.TB) []string {
	t.Helper()
	var texts []string
	for _, row := range caseRows {
		texts = append(texts, row.text)
	}
	return append(texts, randomTexts(1, 2000)...)
}

// titleFromSpans is design 5.9 worked out from the text and the parts'
// spans alone, apart from split, so that a fault in split cannot hide in
// both: the text, a code point at a time (a byte that begins no character
// one code point, kept as it was), less each part's span and the run of
// white space just before it, without the white space around what is
// left.
func titleFromSpans(text string, parts []Part) string {
	var points []string
	var runes []rune
	for i := 0; i < len(text); {
		r, n := utf8.DecodeRuneInString(text[i:])
		points, runes = append(points, text[i:i+n]), append(runes, r)
		i += n
	}
	drop := make([]bool, len(points))
	for _, p := range parts {
		for k := p.Span.Start; k < p.Span.End && k < len(drop); k++ {
			drop[k] = true
		}
		for k := p.Span.Start - 1; k >= 0 && k < len(drop) && isWhiteSpace(runes[k]); k-- {
			drop[k] = true
		}
	}
	var b strings.Builder
	for k, s := range points {
		if !drop[k] {
			b.WriteString(s)
		}
	}
	return strings.TrimFunc(b.String(), isWhiteSpace)
}

// isWhiteSpace is design 5.1's white space, listed: the test's own, apart
// from the code's unicode.IsSpace (TestTitleFromSpansIsSplitsTitle holds
// the two together).
func isWhiteSpace(r rune) bool {
	switch r {
	case 0x09, 0x0A, 0x0B, 0x0C, 0x0D, 0x20, 0x85, 0xA0, 0x1680, 0x2000, 0x2001, 0x2002, 0x2003, 0x2004, 0x2005,
		0x2006, 0x2007, 0x2008, 0x2009, 0x200A, 0x2028, 0x2029, 0x202F, 0x205F, 0x3000:
		return true
	}
	return false
}

// variant is what a property's parse is given beside the text: today ("",
// the world's), now (-1, the world's) and the caller's values.
type variant struct {
	today string
	now   int
	given givenRow
}

// variants are the inputs the properties are held to, each text under one
// of them in turn: todays at leap days, month and year ends and the
// range's bounds; nows at the day's bounds and either side of the world's
// 10:00; and each field given, as a value and as a flag's none.
var variants = []variant{
	{"", -1, givenRow{}},
	{"2028-02-29", 0, givenRow{}},
	{"2027-02-28", 1440, givenRow{}},
	{"2026-12-31", 599, givenRow{due: "2027-01-01"}},
	{"1900-01-01", 1, givenRow{due: "none"}},
	{"2200-12-31", 1439, givenRow{at: "09:00"}},
	{"2027-01-31", 601, givenRow{at: "none", priority: 2}},
	{"", 600, givenRow{project: "Home"}},
	{"2026-12-07", 0, givenRow{rrule: "FREQ=WEEKLY"}},
	{"2026-12-06", 720, givenRow{rrule: "none"}},
	{"", 0, givenRow{rrule: "FREQ=MONTHLY;BYDAY=-1FR"}},
	{"2026-02-28", 30, givenRow{due: "2026-02-28", at: "23:59", priority: 1, project: "Work", rrule: "FREQ=DAILY"}},
}

// checkProperties holds the result of text in the world to the properties
// of design 10, and returns it.
func checkProperties(t testing.TB, text string) Result {
	t.Helper()
	return checkPropertiesIn(t, text, worldInput(t, "", -1, givenRow{}))
}

// checkPropertiesIn holds the result of text, given in, to the properties
// of design 10, and returns it.
func checkPropertiesIn(t testing.TB, text string, in Input) Result {
	t.Helper()
	parse := func(kept []string) Result { return Parse(text, kept, in, worldLabels) }
	r1, r2 := parse(nil), parse(nil)
	require.Equal(t, r1, r2, "deterministic: %q", text)
	requireSpansIn(t, text, r1)
	if len(r1.Parts) == 0 && r1.Refusal == nil {
		require.Equal(t, strings.TrimFunc(text, unicode.IsSpace), r1.Title, "no marker: the text, trimmed: %q", text)
	}
	if r1.Refusal == nil {
		for _, w := range split(text) {
			if w.quoted {
				require.Contains(t, r1.Title, w.text, "a quoted word is kept as typed: %q", text)
			}
		}
	}
	for _, w := range split(text) {
		for _, p := range r1.Parts {
			if w.quoted {
				require.False(t, p.Span.Start <= w.start && w.end <= p.Span.End, "a quoted word is never read: %q", text)
			}
		}
	}
	title := titleFromSpans(text, r1.Parts)
	if r1.Refusal == nil {
		require.Equal(t, title, r1.Title, "the title is the text less its parts: %q", text)
	} else {
		require.Empty(t, r1.Title, "a refused line has no title: %q", text)
		require.Nil(t, r1.DueDate)
		require.Nil(t, r1.DueTime)
		require.Nil(t, r1.Priority)
		require.Nil(t, r1.RRule)
		require.Empty(t, r1.Labels)
		require.False(t, r1.UsesNow)
		if r1.Refusal.Kind == RefusalNoTitle {
			require.Empty(t, title, "no title: nothing is left: %q", text)
		}
	}
	// Keeping every part reads nothing, once a label that putting its
	// project back has made a label of the project the caller gives, or
	// the default, is kept too: a second round, of labels only (design
	// 5.8's two passes).
	var kept []string
	parts := r1.Parts
	for round := 1; ; round++ {
		for _, p := range parts {
			kept = append(kept, p.Text)
		}
		all := parse(kept)
		require.Empty(t, all.UnusedKept, "keeping every part uses every kept text: %q", text)
		if len(all.Parts) == 0 {
			if all.Refusal == nil {
				require.Equal(t, titleFromSpans(text, nil), all.Title, "keeping every part gives the text: %q", text)
			}
			break
		}
		require.Less(t, round, 2, "keeping every part reads nothing after two rounds: %q", text)
		for _, p := range all.Parts {
			require.Equal(t, KindLabel, p.Kind, "only a label is read once what was read is kept: %q", text)
		}
		parts = all.Parts
	}
	return r1
}

func TestProperties(t *testing.T) {
	read := 0
	for i, text := range propertyTexts(t) {
		v := variants[i%len(variants)]
		if len(checkPropertiesIn(t, text, worldInput(t, v.today, v.now, v.given)).Parts) > 0 {
			read++
		}
	}
	require.Greater(t, read, 700, "the random lines read markers often enough to test them")
}

// TestTitleFromSpansIsSplitsTitle holds the test's own reading of design
// 5.9 to the code's on the cases, so that the property above tests the
// code and not a mistake of its own.
func TestTitleFromSpansIsSplitsTitle(t *testing.T) {
	for _, row := range caseRows {
		r := parseRow(t, row)
		if r.Refusal == nil {
			require.Equal(t, r.Title, titleFromSpans(row.text, r.Parts), "%s: %q", row.id, row.text)
		}
	}
	for r := rune(0); r <= unicode.MaxRune; r++ {
		require.Equal(t, unicode.IsSpace(r), isWhiteSpace(r), "%U", r)
	}
	require.Equal(t, "Pay   rent", titleFromSpans("Pay   rent  due fri", []Part{{Span: Span{12, 19}}}))
	require.Equal(t, "Fix sink", titleFromSpans("  p2\tFix sink\U00003000", []Part{{Span: Span{2, 4}}}))
	require.Equal(t, "a\xff b", titleFromSpans("a\xff b p1", []Part{{Span: Span{5, 7}}}))
}
