package dates

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/wire"
)

func mustDate(s string) wire.Date {
	d, err := wire.ParseDate(s)
	if err != nil {
		panic(err)
	}
	return d
}

// planToday is the plan's today, 2026-12-01, a Tuesday.
var planToday = mustDate("2026-12-01")

// parseRow is a row of TestParse: input against today ("" is planToday)
// gives want ("none" for no date).
type parseRow struct{ input, today, want string }

var parseRows = []parseRow{
	{"today", "", "2026-12-01"},
	{"Today", "", "2026-12-01"},
	{"TODAY", "", "2026-12-01"},
	{"tomorrow", "", "2026-12-02"},
	{"yesterday", "", "2026-11-30"},
	// A weekday is the next one strictly after today: on a Tuesday, "tue"
	// is a week away.
	{"tue", "", "2026-12-08"},
	{"tuesday", "", "2026-12-08"},
	{"wed", "", "2026-12-02"},
	{"wednesday", "", "2026-12-02"},
	{"thu", "", "2026-12-03"},
	{"fri", "", "2026-12-04"},
	{"Friday", "", "2026-12-04"},
	{"sat", "", "2026-12-05"},
	{"sun", "", "2026-12-06"},
	{"mon", "", "2026-12-07"},
	{"Monday", "", "2026-12-07"},
	{"fri", "2026-12-04", "2026-12-11"}, // on a Friday, the next Friday
	{"sat", "2026-12-31", "2027-01-02"},
	{"+0d", "", "2026-12-01"},
	{"+3d", "", "2026-12-04"},
	{"+3D", "", "2026-12-04"},
	{"+2w", "", "2026-12-15"},
	{"+0w", "", "2026-12-01"},
	{"+1m", "", "2027-01-01"},
	{"+0m", "", "2026-12-01"},
	{"+1y", "", "2027-12-01"},
	{"+12m", "", "2027-12-01"},
	{"+0003d", "", "2026-12-04"},
	{"+9999d", "", "2054-04-17"},
	{"+1m", "2026-01-31", "2026-02-28"},
	{"+1m", "2028-01-31", "2028-02-29"},
	{"+1m", "2026-03-31", "2026-04-30"},
	{"+13m", "2026-01-31", "2027-02-28"},
	{"+1y", "2028-02-29", "2029-02-28"},
	{"+4y", "2028-02-29", "2032-02-29"},
	{"+100y", "2000-02-29", "2100-02-28"}, // 2100 is not a leap year
	{"+1d", "2028-02-28", "2028-02-29"},
	{"+1d", "2026-02-28", "2026-03-01"},
	{"tomorrow", "2026-12-31", "2027-01-01"},
	{"yesterday", "2027-01-01", "2026-12-31"},
	{"tomorrow", "2026-02-28", "2026-03-01"},
	{"tomorrow", "2028-02-28", "2028-02-29"},
	{"yesterday", "2028-03-01", "2028-02-29"},
	{"+1d", "2026-03-08", "2026-03-09"}, // US clocks go forward
	{"+1d", "2026-03-29", "2026-03-30"}, // EU clocks go forward
	{"+1d", "2026-10-25", "2026-10-26"}, // EU clocks go back
	{"+1w", "2026-11-01", "2026-11-08"}, // US clocks go back
	{"sun", "2026-11-01", "2026-11-08"}, // a Sunday; US clocks go back
	{"2026-12-05", "", "2026-12-05"},
	{"2020-02-29", "", "2020-02-29"},
	{"1900-01-01", "", "1900-01-01"},
	{"12-05", "", "2026-12-05"},
	{"12-01", "", "2026-12-01"}, // today is not in the past
	{"11-30", "", "2027-11-30"},
	{"01-01", "2026-12-31", "2027-01-01"},
	{"12-31", "2026-12-31", "2026-12-31"},
	{"02-29", "", "2028-02-29"},
	{"02-29", "2028-02-29", "2028-02-29"},
	{"02-29", "2028-03-01", "2032-02-29"},
	{"02-29", "2096-03-01", "2104-02-29"}, // 2100 is no leap year: eight years on
	{"  tomorrow  ", "", "2026-12-02"},
	{"\ttomorrow\n", "", "2026-12-02"},
	{"none", "", "none"},
	{"None", "", "none"},
	{" NONE ", "", "none"},
	// The typed forms (typed entry design 5.4, 7.7): one date grammar.
	{"tod", "", "2026-12-01"},
	{"TOD", "", "2026-12-01"},
	{"tom", "", "2026-12-02"},
	{"Tom", "", "2026-12-02"},
	{"apr 15", "", "2027-04-15"},
	{"15 apr", "", "2027-04-15"},
	{"april 15", "", "2027-04-15"},
	{"APR 15", "", "2027-04-15"},
	{"15 April", "", "2027-04-15"},
	{"apr 05", "", "2027-04-05"},
	{"dec 1", "", "2026-12-01"}, // today is not in the past
	{"nov 30", "", "2027-11-30"},
	{"feb 29", "", "2028-02-29"},
	{"29 feb", "2028-02-29", "2028-02-29"},
	{"jan 1", "2026-12-31", "2027-01-01"},
	{"apr 15 2028", "", "2028-04-15"},
	{"15 apr 2028", "", "2028-04-15"},
	{"feb 29 2028", "", "2028-02-29"},
	{"jan 1 1900", "", "1900-01-01"},
	{"4/15", "", "2027-04-15"},
	{"04/15", "", "2027-04-15"},
	{"12/5", "", "2026-12-05"},
	{"12/05", "", "2026-12-05"}, // an error before the typed forms
	{"12/1", "", "2026-12-01"},
	{"2/29", "", "2028-02-29"},
	{"4/15/2028", "", "2028-04-15"},
	{"1/1/2027", "", "2027-01-01"},
	{"may 5", "", "2027-05-05"},
	{"jun 1", "", "2027-06-01"},
	{"june 1", "", "2027-06-01"},
	{"sep 9", "", "2027-09-09"},
	{"september 9", "", "2027-09-09"},
	{"  apr   15  ", "", "2027-04-15"},
	// Any white space of typed entry's (design 5.1, 7.7) around and between
	// the words, not only ASCII's.
	{"apr\t15", "", "2027-04-15"},
	{"apr\U000000A015", "", "2027-04-15"},
	{"\U00003000apr\U0000200315\U00000085", "", "2027-04-15"},
	{"apr\U0000202815\U00002029\U0000205F2028", "", "2028-04-15"},
	{"\U00001680tom\U0000202F", "", "2026-12-02"},
	{"\U000000A0none\U000000A0", "", "none"},
}

func TestParse(t *testing.T) {
	for _, tt := range parseRows {
		today := planToday
		if tt.today != "" {
			today = mustDate(tt.today)
		}
		d, none, err := Parse(tt.input, today)
		require.NoError(t, err, "%q on %s", tt.input, today)
		if tt.want == "none" {
			assert.True(t, none, "%q", tt.input)
			assert.True(t, d.IsZero())
			continue
		}
		assert.False(t, none, "%q", tt.input)
		assert.Equal(t, tt.want, d.String(), "%q on %s", tt.input, today)
	}
}

// dateErrors are inputs Parse refuses whatever today is, each with what
// its message must say beyond the forms ("" for not understood at all).
var dateErrors = []struct{ input, why string }{
	{"", ""},
	{"   ", ""},
	{"next friday", ""},
	{"fri next", ""},
	{"friday!", ""},
	{"+3", ""},
	{"3d", ""},
	{"+d", ""},
	{"+-3d", ""},
	{"-3d", ""},
	{"+3x", ""},
	{"+3dd", ""},
	{"+ 3d", ""},
	{"+10000d", ""},
	{"2026-1-5", ""},
	{"2026-12-05x", ""},
	{"2026-12-05 ", ""}, // trimmed: accepted; see below
	{"20261205", ""},
	{"2026-02-30", "2026-02-30 is not a date"},
	{"2026-13-01", "there is no month 13"},
	{"2026-00-10", "there is no month 0"},
	{"2026-04-00", "there is no day 0"},
	{"0000-01-01", "the year must be from 0001 to 9999"},
	{"04-31", "there is no 31 April"},
	{"02-30", "there is no 30 February"},
	{"00-10", "there is no month 0"},
	{"13-01", "there is no month 13"},
	{"12-00", "there is no day 0"},
	{"1-5", ""},
	{"tomorow", ""},
	{"tmrw", ""},
	{"mon,tue", ""},
	{"tues", ""},
	{"thurs", ""},
	{"weds", ""},
	{"today today", ""},
	{"to day", ""},
	{"todays", ""},
	{"nonee", ""},
	{"now", ""},
	// Only ASCII, and only English: no look-alike letters, whatever the
	// locale. A dotless i, a dotted capital I, a long s, a Kelvin sign.
	{"fr\u0131day", ""},
	{"FR\u0130DAY", ""},
	{"\u017Fun", ""},
	{"tue\u017Fday", ""},
	{"\u212Aday", ""},
	{"vendredi", ""},
	{"ｔｏｄａｙ", ""}, // full-width letters
	{"today\u200b", ""},
	{"\u202etoday", ""},
	{"today\x00", ""},
	{"+３d", ""}, // a full-width digit
	{"+\u0663d", ""},
	// The typed forms' near misses (typed entry design 5.4).
	{"feb 30", "there is no 30 February"},
	{"30 feb", "there is no 30 February"},
	{"2/30", "there is no 30 February"},
	{"13/1", "there is no month 13"},
	{"0/5", "there is no month 0"},
	{"apr 0", "there is no day 0"},
	{"apr 32", "there is no 32 April"},
	{"feb 29 2027", "2027-02-29 is not a date (February 2027 has 28 days)"},
	{"4/31/2027", "2027-04-31 is not a date (April 2027 has 30 days)"},
	{"apr 15 15", ""}, // 15 is no year
	{"apr", ""},
	{"15", ""},
	{"apr 15 2028 x", ""},
	{"apr 123", ""},
	{"4/15/28", ""},
	{"4/15/2027/1", ""},
	{"4/", ""},
	{"/15", ""},
	{"100/200", ""},
	{"sept 1", ""},
	{"15th apr", ""},
	{"apr\U0000200B15", ""}, // a zero-width space is no white space
	{"\U0000FEFFtom", ""},
	{"apr 15,", ""},
	{"+12345d", ""},
}

func TestParseRefuses(t *testing.T) {
	for _, tt := range dateErrors {
		if tt.input == "2026-12-05 " {
			continue
		}
		_, none, err := Parse(tt.input, planToday)
		require.Error(t, err, "%q", tt.input)
		assert.False(t, none)
		var e *Error
		require.True(t, errors.As(err, &e), "%q: %T", tt.input, err)
		assert.Equal(t, "--due", e.Flag)
		assert.Equal(t, tt.input, e.Input)
		assert.Equal(t, dateForms, e.Forms)
		msg := err.Error()
		assert.Contains(t, msg, "Use one of: today (tod), tomorrow (tom), yesterday, a weekday (mon … sun), apr 15 or 15 apr (with a year: apr 15 2027), 4/15 (4/15/2027), +3d, +2w, +1m, +1y, 2026-12-05, 12-05, none.")
		if tt.why != "" {
			assert.Contains(t, msg, tt.why, "%q says what it understood", tt.input)
		} else {
			assert.Contains(t, msg, "is not a date gray understands", "%q", tt.input)
		}
	}
}

func TestParseErrorText(t *testing.T) {
	_, _, err := Parse("next friday", planToday)
	forms := ` Use one of: today (tod), tomorrow (tom), yesterday, a weekday (mon … sun), apr 15 or 15 apr ` +
		`(with a year: apr 15 2027), 4/15 (4/15/2027), +3d, +2w, +1m, +1y, 2026-12-05, 12-05, none.`
	assert.EqualError(t, err, `--due "next friday" is not a date gray understands.`+forms)
	_, _, err = Parse("2026-02-30", planToday)
	assert.EqualError(t, err, `--due "2026-02-30": 2026-02-30 is not a date (February 2026 has 28 days).`+forms)
	_, _, err = Parse("04-31", planToday)
	assert.EqualError(t, err, `--due "04-31": there is no 31 April.`+forms)

	var e *Error
	require.ErrorAs(t, err, &e)
	ready := e.WithFlag("--ready")
	assert.True(t, strings.HasPrefix(ready.Error(), `--ready "04-31": `), ready.Error())
	assert.Equal(t, "--due", e.Flag, "WithFlag makes a copy")
	_, _, err = Parse("feb 30", planToday)
	assert.EqualError(t, err, `--due "feb 30": there is no 30 February.`+forms)
	_, _, err = Parse("apr 15 15", planToday)
	assert.EqualError(t, err, `--due "apr 15 15" is not a date gray understands.`+forms)

	// Input is quoted, escaped and cut, so a message stays one short line.
	_, _, err = Parse("\x1b[2J"+strings.Repeat("x", 200), planToday)
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "\x1b")
	assert.Less(t, len(err.Error()), 300)
}

// TestParseRefusesResultsPastTheCalendar: a date past 9999-12-31 or before
// 0001-01-01 cannot be written, so it is refused, saying why.
func TestParseRefusesResultsPastTheCalendar(t *testing.T) {
	for _, tt := range []struct{ input, today string }{
		{"+9999y", ""},
		{"+1d", "9999-12-31"},
		{"tomorrow", "9999-12-31"},
		{"+1m", "9999-12-01"},
		{"+1y", "9999-01-01"},
		{"fri", "9999-12-31"},
		{"01-01", "9999-12-31"},
		{"yesterday", "0001-01-01"},
		{"jan 1", "9999-12-31"},
		{"1/1", "9999-12-31"},
	} {
		today := planToday
		if tt.today != "" {
			today = mustDate(tt.today)
		}
		_, _, err := Parse(tt.input, today)
		require.Error(t, err, "%q on %s", tt.input, today)
		var e *Error
		require.ErrorAs(t, err, &e)
		assert.NotEmpty(t, e.Why, "%q on %s says why", tt.input, today)
	}
	d, _, err := Parse("+9999w", planToday)
	require.NoError(t, err)
	assert.Equal(t, "2218-07-21", d.String(), "past the server's 2200 but a date: the server says so")
}

func TestParseNeedsAToday(t *testing.T) {
	_, _, err := Parse("tomorrow", wire.Date{})
	assert.Error(t, err, "a relative date with no today is never computed from year 0")
	d, _, err := Parse("2026-12-05", wire.Date{})
	require.NoError(t, err, "a full date needs no today")
	assert.Equal(t, "2026-12-05", d.String())
	_, none, err := Parse("none", wire.Date{})
	require.NoError(t, err)
	assert.True(t, none)
}

func TestNeedsToday(t *testing.T) {
	for _, s := range []string{"today", "tomorrow", "yesterday", "mon", "Friday", "+3d", "+0w", "+1m", "+9999y",
		"12-05", "02-29", " today ", "tod", "tom", "apr 15", "15 apr", "4/15", "feb 29"} {
		assert.True(t, NeedsToday(s), "%q", s)
	}
	for _, s := range []string{"none", "2026-12-05", "garbage", "", "04-31", "13-01", "+10000d", "2026-02-30", "tues",
		"apr 15 2028", "15 apr 2028", "4/15/2028", "feb 30", "apr 15 15", "4/15 x"} {
		assert.False(t, NeedsToday(s), "%q", s)
	}
}

// TestNeedsTodayAgreesWithParse: when NeedsToday is false, Parse gives the
// same answer for every today, so a command that does not ask GET /me
// loses nothing.
func TestNeedsTodayAgreesWithParse(t *testing.T) {
	todays := []wire.Date{{}, planToday, mustDate("0001-01-01"), mustDate("9999-12-31"), mustDate("2028-02-29")}
	inputs := []string{"none", "2026-12-05", "garbage", "04-31", "+10000d", "2026-02-30"}
	for _, r := range parseRows {
		inputs = append(inputs, r.input)
	}
	for _, e := range dateErrors {
		inputs = append(inputs, e.input)
	}
	for _, in := range inputs {
		if NeedsToday(in) {
			continue
		}
		d0, n0, e0 := Parse(in, todays[0])
		for _, today := range todays[1:] {
			d, n, e := Parse(in, today)
			assert.Equal(t, d0, d, "%q", in)
			assert.Equal(t, n0, n, "%q", in)
			assert.Equal(t, e0 == nil, e == nil, "%q", in)
		}
	}
}

func FuzzParse(f *testing.F) {
	for _, r := range parseRows {
		f.Add(r.input, 2026, 12, 1)
	}
	for _, e := range dateErrors {
		f.Add(e.input, 2028, 2, 29)
	}
	f.Add(strings.Repeat("+", 5000)+"d", 9999, 12, 31)
	f.Fuzz(func(t *testing.T, input string, y, m, d int) {
		today, err := wire.NewDate(1+abs(y)%9999, timeMonth(m), 1+abs(d)%28)
		if err != nil {
			t.Skip()
		}
		got, none, err := Parse(input, today)
		again, againNone, againErr := Parse(input, today)
		if got != again || none != againNone || (err == nil) != (againErr == nil) {
			t.Fatalf("Parse(%q, %s) is not deterministic", input, today)
		}
		switch {
		case err != nil:
			var e *Error
			if !errors.As(err, &e) {
				t.Fatalf("Parse(%q): %T, not an *Error", input, err)
			}
			msg := err.Error()
			if len(msg) > maxMessage(dateForms) || strings.ContainsAny(msg, "\x00\x1b\n\r") {
				t.Fatalf("Parse(%q): the message %q is not one short clean line", input, msg)
			}
		case none:
			if !got.IsZero() {
				t.Fatalf("Parse(%q) = none and %s", input, got)
			}
		default:
			if got.IsZero() || got.String() != mustDate(got.String()).String() {
				t.Fatalf("Parse(%q, %s) = %v, not a date", input, today, got)
			}
			if !NeedsToday(input) {
				if other, _, err := Parse(input, mustDate("2000-06-15")); err != nil || other != got {
					t.Fatalf("Parse(%q) needs no today, but depends on it: %s and %s (%v)", input, got, other, err)
				}
			}
		}
	})
}

// maxMessage is the longest an error can be: its flag and words, at most
// maxQuoted code points of input, each escaped to at most 10 bytes
// (\U0010FFFF) and cut with "…", and every form. A message of 40 escaped
// code points is one line, but not one of 400 bytes once the typed forms
// joined the list (FuzzParse's corpus).
func maxMessage(forms []string) int {
	return len(`--ready "": what was understood of it, at most a short sentence.  Use one of: .`) + 60 +
		maxQuoted*len(`\U0010FFFF`) + len("…") + len(strings.Join(forms, ", "))
}

func abs(n int) int {
	if n < 0 {
		return -(n + 1)
	}
	return n
}

func timeMonth(m int) time.Month { return time.Month(1 + abs(m)%12) }

// TestDateWords: DateWords reads a date at the start of some words, by
// shape and without today (typed entry design 5.4); On gives the date.
func TestDateWords(t *testing.T) {
	today := mustDate("2026-12-04") // a Friday, the typed cases' today
	for _, tt := range []struct {
		words    []string
		shape    DateShape
		n        int
		want     string // the date On gives, for ADate
		why      string // NoSuchDate
		relative bool
	}{
		{nil, NotADate, 0, "", "", false},
		{[]string{"due"}, NotADate, 0, "", "", false},
		{[]string{"apr", "15", "x"}, ADate, 2, "2027-04-15", "", true},
		{[]string{"Apr", "15"}, ADate, 2, "2027-04-15", "", true},
		{[]string{"apr", "15", "2028", "x"}, ADate, 3, "2028-04-15", "", false},
		{[]string{"15", "apr"}, ADate, 2, "2027-04-15", "", true},
		{[]string{"15", "apr", "2028"}, ADate, 3, "2028-04-15", "", false},
		{[]string{"apr", "15", "15"}, ADate, 2, "2027-04-15", "", true},
		{[]string{"apr", "15", "1430"}, ADate, 3, "1430-04-15", "", false},
		{[]string{"dec", "4"}, ADate, 2, "2026-12-04", "", true},
		{[]string{"dec", "3"}, ADate, 2, "2027-12-03", "", true},
		{[]string{"feb", "30"}, NoSuchDate, 2, "", NoSuchDay, false},
		{[]string{"feb", "29", "2027"}, NoSuchDate, 3, "", NoSuchDay, false},
		{[]string{"2026-13-01"}, NoSuchDate, 1, "", NoSuchDay, false},
		{[]string{"1899-02-29"}, NoSuchDate, 1, "", NoSuchDay, false},
		{[]string{"+12345d"}, NoSuchDate, 1, "", TooFar, false},
		{[]string{"+00003d"}, NoSuchDate, 1, "", TooFar, false},
		{[]string{"+0003d"}, ADate, 1, "2026-12-07", "", true},
		{[]string{"apr", "123"}, NotADate, 0, "", "", false},
		{[]string{"15", "x"}, NotADate, 0, "", "", false},
		{[]string{"4/5"}, ADate, 1, "2027-04-05", "", true},
		{[]string{"12/4"}, ADate, 1, "2026-12-04", "", true},
		{[]string{"4/15/2028"}, ADate, 1, "2028-04-15", "", false},
		{[]string{"100/200"}, NotADate, 0, "", "", false},
		{[]string{"13/45"}, NoSuchDate, 1, "", NoSuchDay, false},
		{[]string{"tom", "2pm"}, ADate, 1, "2026-12-05", "", true},
		{[]string{"TOD"}, ADate, 1, "2026-12-04", "", true},
		{[]string{"fri"}, ADate, 1, "2026-12-11", "", true},
		{[]string{"yesterday"}, ADate, 1, "2026-12-03", "", true},
		{[]string{"apr", "\U0000FF11\U0000FF15"}, NotADate, 0, "", "", false}, // full-width digits
		{[]string{"\U00000430pr", "15"}, NotADate, 0, "", "", false},          // a Cyrillic a
		{[]string{"apr 15"}, NotADate, 0, "", "", false},                      // one word, with a space
		{[]string{"tmrw"}, NotADate, 0, "", "", false},
		{[]string{"fri."}, NotADate, 0, "", "", false},
		{[]string{"+3"}, NotADate, 0, "", "", false},
		{[]string{"+3x"}, NotADate, 0, "", "", false},
	} {
		got := DateWords(tt.words)
		require.Equal(t, tt.shape, got.Shape, "%q", tt.words)
		require.Equal(t, tt.n, got.Words, "%q", tt.words)
		require.Equal(t, tt.why, got.Why, "%q", tt.words)
		switch tt.shape {
		case ADate:
			assert.Equal(t, tt.relative, got.Date.Relative(), "%q", tt.words)
			d, err := got.Date.On(today)
			require.NoError(t, err, "%q", tt.words)
			assert.Equal(t, tt.want, d.String(), "%q", tt.words)
			assert.Empty(t, got.Detail)
		case NoSuchDate:
			assert.NotEmpty(t, got.Detail, "%q says what is wrong", tt.words)
		}
	}
}

// TestDateWordsOnNeedsToday: a relative date has no date without today,
// and a date the calendar cannot write is refused, saying why.
func TestDateWordsOnNeedsToday(t *testing.T) {
	_, err := DateWords([]string{"tom"}).Date.On(wire.Date{})
	assert.EqualError(t, err, "it is relative to today, which is not known")
	d, err := DateWords([]string{"apr", "15", "2028"}).Date.On(wire.Date{})
	require.NoError(t, err)
	assert.Equal(t, "2028-04-15", d.String())
	_, err = DateWords([]string{"0000-01-01"}).Date.On(planToday)
	assert.EqualError(t, err, "the year must be from 0001 to 9999")
	_, err = DateWords([]string{"apr", "15", "0000"}).Date.On(planToday)
	assert.EqualError(t, err, "the year must be from 0001 to 9999")
	_, err = DateWords([]string{"+9999y"}).Date.On(planToday)
	assert.EqualError(t, err, "that is after 9999-12-31")
}

func TestWeekdayName(t *testing.T) {
	for in, want := range map[string]time.Weekday{"mon": time.Monday, "Monday": time.Monday, "FRI": time.Friday,
		"sunday": time.Sunday, "Sat": time.Saturday} {
		got, ok := WeekdayName(in)
		require.True(t, ok, "%q", in)
		assert.Equal(t, want, got, "%q", in)
	}
	for _, in := range []string{"", "tues", "mon,", "m", "\U0000017Fun", "today"} {
		_, ok := WeekdayName(in)
		assert.False(t, ok, "%q", in)
	}
}
