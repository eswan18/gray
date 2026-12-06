package typed

import (
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/dates"
)

// vocabulary is what randomTexts builds lines from: markers, their forms,
// near misses, names, quotes and white space.
var vocabulary = []string{
	// keywords and their near misses
	"due", "Due", "DUE", "dues", "overdue", "every", "Every", "everyday", "at", "AT",
	"du", "Du", "DU", "dune", "duo", "jour",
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
	// # for a label, and # that is text
	"#errand", "#ERRAND", "#plumbing", "#urgent", `#"to read"`, "#\U0000201Cto read\U0000201D", `#""`, "#", "##",
	"#123", "#42", "#1#2", `#"123"`, "#3d", "#fff", "#errand.", "#123,", "##errand", "#+3d", "+#x", "C#", "a#b",
	"+123", "#1e3", "\U0000FF03errand",
	// a backslash: escapes, and backslashes that escape nothing
	`\#fff`, `\p1`, `\P2`, `\/Home`, `\+errand`, `\#errand`, `\due`, `\du`, `\every`, `\+3d`, `\/"Side project"`,
	`\#123`, `\\p1`, `\`, `C:\temp`, `\o/`, `\p5`, "\U0000FF3Cp1", "\U000000A5p1",
	// quotes, alone and in words
	`"`, "'", "\U0000201C", "\U0000201D", "\U00002018", "\U00002019", `"due`, `fri"`, `"p1"`, "Anna's", "'90s", "Smiths'",
	`"a b"`, "\U000000AB", "\U000000BB",
	// plain words, and words outside ASCII
	"Buy", "milk", "Call", "mom", "Fix", "sink", "the", "a", "é", "ｄｕｅ", "\U00000501ue", "Caf\U000000E9",
	"\U0000017Fun", "p\U0000200B1", "\U0000FF44\U0000FF55", "\U00000501u",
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

// titleFromSpans is design 5.9 worked out from the text, the parts' spans
// and the escapes alone, apart from split, so that a fault in split cannot
// hide in both: the text, a code point at a time (a byte that begins no
// character one code point, kept as it was), less each part's span and the
// run of white space just before it, and less each escape's backslash,
// without the white space around what is left.
func titleFromSpans(text string, parts []Part, escapes []int) string {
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
	for _, e := range escapes {
		if e >= 0 && e < len(drop) {
			drop[e] = true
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
	if len(r1.Parts) == 0 && len(r1.Escapes) == 0 && r1.Refusal == nil {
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
	title := titleFromSpans(text, r1.Parts, r1.Escapes)
	if r1.Refusal == nil {
		require.Equal(t, title, r1.Title, "the title is the text less its parts and its escapes' backslashes: %q", text)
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
				require.Equal(t, titleFromSpans(text, nil, all.Escapes), all.Title, "keeping every part gives the text: %q",
					text)
				require.Equal(t, r1.Escapes, all.Escapes, "kept texts change no escape: %q", text)
			}
			break
		}
		require.Less(t, round, 2, "keeping every part reads nothing after two rounds: %q", text)
		for _, p := range all.Parts {
			require.Equal(t, KindLabel, p.Kind, "only a label is read once what was read is kept: %q", text)
		}
		parts = all.Parts
	}
	requireMarkersAtWordStarts(t, text, r1)
	requireSigilsAlike(t, text, in, r1)
	requireEscapesChangeTheReading(t, text, in, r1)
	return r1
}

// codePoints is text a code point at a time, each as typed: a byte that
// begins no character is one code point, kept as it was.
func codePoints(text string) []string {
	var points []string
	for i := 0; i < len(text); {
		_, n := utf8.DecodeRuneInString(text[i:])
		points = append(points, text[i:i+n])
		i += n
	}
	return points
}

// onlyDigitsAndHashes reports whether s holds nothing but ASCII digits and
// #: what # may not begin a label's name with alone (design 5.3).
func onlyDigitsAndHashes(s string) bool {
	return strings.Trim(s, "0123456789#") == ""
}

// requireMarkersAtWordStarts holds r's parts and notes to design 5.3, read
// here from the text apart from split: each begins at the first code point
// of a run of code points that are not white space, and ends at the last,
// so that a sigil inside a word (C#, a#b, C++, 2+2) begins nothing; and none
// begins at a # whose run is # and ASCII digits alone (#, ##, #123), which
// is text with no note.
func requireMarkersAtWordStarts(t testing.TB, text string, r Result) {
	t.Helper()
	points := codePoints(text)
	white := func(k int) bool {
		r, _ := utf8.DecodeRuneInString(points[k])
		return isWhiteSpace(r)
	}
	spans := make([]Span, 0, len(r.Parts)+len(r.Notes))
	for _, p := range r.Parts {
		spans = append(spans, p.Span)
	}
	for _, n := range r.Notes {
		spans = append(spans, n.Span)
	}
	for _, s := range spans {
		require.True(t, s.Start == 0 || !white(s.Start) && white(s.Start-1), "%q: %v begins inside a word", text, s)
		require.True(t, s.End == len(points) || white(s.End), "%q: %v ends inside a word", text, s)
		if points[s.Start] == "#" {
			end := s.Start + 1
			for end < len(points) && !white(end) {
				end++
			}
			run := strings.Join(points[s.Start+1:end], "")
			require.False(t, onlyDigitsAndHashes(run), "%q: %v begins at # and digits alone", text, s)
		}
		require.NotContains(t, r.Escapes, s.Start, "%q: %v begins at an escape", text, s)
	}
	// An escape is a backslash, U+005C and no other, that begins a word and
	// is followed by more of it (design 5.3).
	for i, e := range r.Escapes {
		require.True(t, e >= 0 && e+1 < len(points), "%q: escape %d", text, e)
		require.Equal(t, `\`, points[e], "%q: escape %d is a backslash", text, e)
		require.True(t, (e == 0 || white(e-1)) && !white(e+1), "%q: escape %d begins a word", text, e)
		require.True(t, i == 0 || r.Escapes[i-1] < e, "%q: escapes in text order", text)
	}
}

// readingAt is r as what was read and where, as the text less its code
// point k would place it: every offset after k one less, and its escapes
// left out, so that a line and the line less one backslash can be
// compared. Where counts: \due +12345d and due +12345d give one note, but
// on +12345d alone in the first, where the escape left +12345d a marker of
// its own, and on the whole phrase in the second (design 5.3).
func readingAt(r Result, k int) Result {
	r.Parts, r.Notes, r.Escapes = slices.Clone(r.Parts), slices.Clone(r.Notes), nil
	moved := func(s Span) Span {
		if s.Start > k {
			s.Start--
		}
		if s.End > k {
			s.End--
		}
		return s
	}
	for i := range r.Parts {
		r.Parts[i].Span = moved(r.Parts[i].Span)
	}
	for i := range r.Notes {
		r.Notes[i].Span = moved(r.Notes[i].Span)
	}
	return r
}

// requireEscapesChangeTheReading holds a backslash to design 5.3's
// promise: it disappears only when it changed what was read. Without an
// escape's backslash the line reads otherwise (its word begins a marker);
// without any other backslash that begins a word and is followed by more
// of it, nothing begins where the backslash was (it escaped nothing).
func requireEscapesChangeTheReading(t testing.TB, text string, in Input, r Result) {
	t.Helper()
	points := codePoints(text)
	for k, p := range points {
		if p != `\` || k+1 == len(points) {
			continue
		}
		next, _ := utf8.DecodeRuneInString(points[k+1])
		if prev, _ := utf8.DecodeRuneInString(strings.Join(points[max(k-1, 0):k], "")); k > 0 && !isWhiteSpace(prev) ||
			isWhiteSpace(next) {
			continue
		}
		without := strings.Join(points[:k], "") + strings.Join(points[k+1:], "")
		other := Parse(without, nil, in, worldLabels)
		if slices.Contains(r.Escapes, k) {
			require.NotEqual(t, readingAt(r, k), readingAt(other, len(points)),
				"%q: the escape at %d changed nothing that was read", text, k)
			continue
		}
		for _, part := range other.Parts {
			require.NotEqual(t, k, part.Span.Start, "%q: the backslash at %d stayed, but escaped a marker", text, k)
		}
		for _, n := range other.Notes {
			require.NotEqual(t, k, n.Span.Start, "%q: the backslash at %d stayed, but escaped a marker", text, k)
		}
	}
}

// requireSigilsAlike holds # to + (design 5.3, 5.8): the text, with the
// sigil of each label word r read or noted swapped (# for +, + for #), reads
// exactly as r, part for part and note for note, but for the sigils. A +
// word whose name is # and ASCII digits alone is left as it is, since #
// begins no such name; so is a # word that + would make a relative date
// (#3d), which + always is.
func requireSigilsAlike(t testing.TB, text string, in Input, r Result) {
	t.Helper()
	points := codePoints(text)
	// swap swaps the sigil of the word s, if it may be.
	swap := func(s Span) bool {
		rest := strings.Join(points[s.Start+1:s.End], "")
		switch {
		case points[s.Start] == "+" && !onlyDigitsAndHashes(rest):
			points[s.Start] = "#"
		case points[s.Start] == "#" && !dates.IsShortcutBody(rest):
			points[s.Start] = "+"
		default:
			return false
		}
		return true
	}
	var parts, notes []int // the indices of the parts and notes swapped
	for i, p := range r.Parts {
		if p.Kind == KindLabel && swap(p.Span) {
			parts = append(parts, i)
		}
	}
	for i, n := range r.Notes {
		label := n.Kind == NoteUnknownLabel || n.Kind == NoteAmbiguousLabel || n.Kind == NoteNotLookedUp && n.Why == ListLabels
		if label && swap(n.Span) {
			notes = append(notes, i)
		}
	}
	if len(parts)+len(notes) == 0 {
		return
	}
	other := strings.Join(points, "")
	spanText := func(s Span) string { return strings.Join(points[s.Start:s.End], "") }
	want := r
	want.Parts, want.Notes = slices.Clone(r.Parts), slices.Clone(r.Notes)
	for _, i := range parts {
		want.Parts[i].Text = spanText(want.Parts[i].Span)
	}
	for _, i := range notes {
		want.Notes[i].Text = spanText(want.Notes[i].Span)
	}
	if r.Refusal == nil {
		want.Title = titleFromSpans(other, r.Parts, r.Escapes)
	}
	require.Equal(t, want, Parse(other, nil, in, worldLabels), "%q and %q read alike but for their sigils", text, other)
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
			require.Equal(t, r.Title, titleFromSpans(row.text, r.Parts, r.Escapes), "%s: %q", row.id, row.text)
		}
	}
	for r := rune(0); r <= unicode.MaxRune; r++ {
		require.Equal(t, unicode.IsSpace(r), isWhiteSpace(r), "%U", r)
	}
	require.Equal(t, "Pay   rent", titleFromSpans("Pay   rent  due fri", []Part{{Span: Span{12, 19}}}, nil))
	require.Equal(t, "Fix sink", titleFromSpans("  p2\tFix sink\U00003000", []Part{{Span: Span{2, 4}}}, nil))
	require.Equal(t, "a\xff b", titleFromSpans("a\xff b p1", []Part{{Span: Span{5, 7}}}, nil))
	require.Equal(t, "x #fff", titleFromSpans(`x \#fff p1`, []Part{{Span: Span{8, 10}}}, []int{2}))
}
