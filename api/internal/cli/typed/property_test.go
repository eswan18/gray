package typed

import (
	"math/rand/v2"
	"strings"
	"testing"
	"unicode"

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

// rebuilt is design 5.9 as the test reads it, from split: the words not
// inside any part's span, each after the first with the white space before
// it.
func rebuilt(text string, parts []Part) string {
	var b strings.Builder
	first := true
	for _, w := range split(text) {
		inside := false
		for _, p := range parts {
			if p.Span.Start <= w.start && w.end <= p.Span.End {
				inside = true
			}
		}
		if inside {
			continue
		}
		if !first {
			b.WriteString(w.before)
		}
		b.WriteString(w.text)
		first = false
	}
	return b.String()
}

// checkProperties holds the result of text to the properties of design 10,
// and returns it.
func checkProperties(t testing.TB, text string) Result {
	t.Helper()
	r1, r2 := parseWorld(t, text), parseWorld(t, text)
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
	title := rebuilt(text, r1.Parts)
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
	// project back has made a label of the default project is kept too: a
	// second round, of labels only (design 5.8's two passes).
	var kept []string
	parts := r1.Parts
	for round := 1; ; round++ {
		for _, p := range parts {
			kept = append(kept, p.Text)
		}
		all := parseWorldKept(t, text, kept)
		require.Empty(t, all.UnusedKept, "keeping every part uses every kept text: %q", text)
		if len(all.Parts) == 0 {
			if all.Refusal == nil {
				require.Equal(t, rebuilt(text, nil), all.Title, "keeping every part gives the text: %q", text)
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
	for _, text := range propertyTexts(t) {
		if len(checkProperties(t, text).Parts) > 0 {
			read++
		}
	}
	minRead := map[int]int{1: 150, 2: 450, 3: 900}[builtThrough]
	require.Greater(t, read, minRead, "the random lines read markers often enough to test them")
}
