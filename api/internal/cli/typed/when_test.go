package typed

import (
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/dates"
	"github.com/eswan18/gray/api/wire"
)

func tod(h, m int) wire.TimeOfDay {
	t, err := wire.NewTimeOfDay(h, m)
	if err != nil {
		panic(err)
	}
	return t
}

func ptr[T any](v T) *T { return &v }

func mustLand(t *testing.T, rule string) landing {
	t.Helper()
	l, ok := landsOn(rule)
	require.True(t, ok, rule)
	return l
}

func TestImplied(t *testing.T) {
	fri := mustDate("2026-12-04")
	nine, two := tod(9, 0), tod(14, 0)
	weekdays := mustLand(t, "FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR")
	monWedFri := mustLand(t, "FREQ=WEEKLY;BYDAY=MO,WE,FR")
	monthEnd := mustLand(t, "FREQ=MONTHLY;BYMONTHDAY=-1")
	every := mustLand(t, "FREQ=WEEKLY;INTERVAL=2")
	tue := mustLand(t, "FREQ=WEEKLY;BYDAY=TU")
	for _, tt := range []struct {
		name  string
		lands landing
		at    *wire.TimeOfDay
		now   int
		today string
		want  string
	}{
		{"weekdays, 9:00 past (5.3)", weekdays, &nine, 600, "", "2026-12-07"},
		{"weekdays, 14:00 ahead (8.18)", weekdays, &two, 600, "", "2026-12-04"},
		{"mon,wed,fri on a Friday (5.4, design 5.11)", monWedFri, nil, 600, "", "2026-12-04"},
		{"tue on a Friday (5.5)", tue, nil, 600, "", "2026-12-08"},
		{"month-end (5.7)", monthEnd, nil, 600, "", "2026-12-31"},
		{"month-end on the last day", monthEnd, nil, 600, "2027-02-28", "2027-02-28"},
		{"month-end on the last day, the time past", monthEnd, &nine, 600, "2027-02-28", "2027-03-31"},
		{"month-end in a leap February", monthEnd, nil, 0, "2028-02-28", "2028-02-29"},
		{"every 2 weeks, no time", every, nil, 600, "", "2026-12-04"},
		{"every 2 weeks, 9:00 past", every, &nine, 600, "", "2026-12-05"},
		{"a time alone, past (2.7)", anyDay, &nine, 600, "", "2026-12-05"},
		{"a time alone, this minute (8.19)", anyDay, ptr(tod(10, 0)), 600, "", "2026-12-04"},
		{"a time alone, the minute over", anyDay, ptr(tod(10, 0)), 601, "", "2026-12-05"},
		{"the day is over", anyDay, ptr(tod(23, 59)), 1440, "", "2026-12-05"},
		{"nothing has passed", anyDay, ptr(tod(0, 0)), 0, "", "2026-12-04"},
		{"the year's last day", anyDay, &nine, 600, "2026-12-31", "2027-01-01"},
		{"the range's last day: not held to it (11.13)", anyDay, &nine, 600, "2200-12-31", "2201-01-01"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			today := fri
			if tt.today != "" {
				today = mustDate(tt.today)
			}
			got, ok := implied(tt.lands, today, tt.at, tt.now)
			require.True(t, ok)
			require.Equal(t, tt.want, got.String())
		})
	}
}

func TestLandsOn(t *testing.T) {
	for _, preset := range []string{"day", "week", "month", "year", "3d", "2w", "6m", "1y", "1000d", "weekday",
		"mon,wed,fri", "sun", "mon,tue,wed,thu,fri,sat,sun", "sat,sun", "month-end"} {
		rule, _, err := dates.Every(preset)
		require.NoError(t, err, preset)
		_, ok := landsOn(rule)
		require.True(t, ok, "%s: %s", preset, rule)
	}
	for _, rule := range []string{"FREQ=WEEKLY;INTERVAL=2;BYDAY=MO", "FREQ=MONTHLY;INTERVAL=3;BYMONTHDAY=-1",
		"FREQ=YEARLY;INTERVAL=4", "FREQ=WEEKLY;BYDAY=FR,MO"} {
		_, ok := landsOn(rule)
		require.True(t, ok, rule)
	}
	for _, rule := range []string{"FREQ=MONTHLY;BYDAY=-1FR", "FREQ=WEEKLY;BYDAY=FR;INTERVAL=2", "FREQ=DAILY;BYDAY=MO",
		"FREQ=WEEKLY;BYMONTHDAY=-1", "RRULE:FREQ=DAILY", "freq=daily", "FREQ=DAILY;INTERVAL=0", "FREQ=DAILY;INTERVAL=01",
		"FREQ=MONTHLY;BYMONTHDAY=15", "FREQ=HOURLY", "", "FREQ=DAILY;", "FREQ=WEEKLY;BYDAY=", "FREQ=WEEKLY;BYDAY=MO,",
		"FREQ=MONTHLY;BYMONTHDAY=-1;BYDAY=MO", "FREQ=DAILY\n"} {
		_, ok := landsOn(rule)
		require.False(t, ok, "%q", rule)
	}
	fr := mustLand(t, "FREQ=WEEKLY;BYDAY=FR,MO")
	require.True(t, fr.on(mustDate("2026-12-04")))
	require.True(t, fr.on(mustDate("2026-12-07")))
	require.False(t, fr.on(mustDate("2026-12-05")))
	require.True(t, fr.namedDays)
	require.False(t, mustLand(t, "FREQ=WEEKLY").namedDays)
}

// TestPlusDigitsAndAUnitIsAlwaysADate: "+", digits and a unit is a
// relative date, never a label, however many digits (design 5.3, row 4;
// migration 0012 keeps labels from being named so).
func TestPlusDigitsAndAUnitIsAlwaysADate(t *testing.T) {
	for _, w := range []string{"+3d", "+10W", "+0y", "+0003m", "+1234567890d", "+" + strings.Repeat("9", 500) + "d"} {
		r := parseWorld(t, "x "+w)
		for _, p := range r.Parts {
			require.NotEqual(t, KindLabel, p.Kind, w)
		}
		for _, n := range r.Notes {
			require.NotContains(t, n.Kind, "label", w)
		}
		if len(r.Parts) == 1 {
			require.Equal(t, KindDate, r.Parts[0].Kind, w)
		} else {
			require.Len(t, r.Notes, 1, w)
			require.Equal(t, NoteNotADate, r.Notes[0].Kind, w)
			require.Equal(t, WhyTooFar, r.Notes[0].Why, w)
		}
	}
	for _, w := range []string{"3d", "+3", "+d", "+3x", "+3dd", "+\U00000663d", "+３d", "+-3d"} {
		require.False(t, isShortcut(strings.ToLower(w)), w)
	}
}

// TestRelativeDateIsTheLabelNameRule: a word is read as a relative date
// exactly when it is a plus and dates.IsShortcutBody, the rule gray and
// the server hold a label's name to (migration 0012), for every word of up
// to five characters of digits, units in both cases, sigils, quotes and
// look-alikes; so a +name word never names a label typed entry would read
// as a date, and a date is never looked up as a label. A plain label word's
// name is never such a body either (a quoted one, +"3d", may be: it names
// the label 3d, which cannot exist, and so is noted as unknown).
func TestRelativeDateIsTheLabelNameRule(t *testing.T) {
	alphabet := []string{"+", "/", "0", "7", "9", "d", "D", "w", "W", "m", "M", "y", "Y", "x", `"`, "\U00000663",
		"\U0000FF44"}
	var each func(prefix string, depth int)
	checked := 0
	each = func(prefix string, depth int) {
		if prefix != "" {
			checked++
			segs := Scan(prefix, nil).segs
			date := len(segs) == 1 && segs[0].kind == KindDate
			want := strings.HasPrefix(prefix, "+") && dates.IsShortcutBody(prefix[1:])
			if date != want {
				require.Equal(t, want, date, "%q is read as a relative date", prefix)
			}
			if len(segs) == 1 && segs[0].kind == KindLabel && !strings.Contains(prefix, `"`) &&
				dates.IsShortcutBody(segs[0].name) {
				require.Fail(t, "a label word names a date shortcut", "%q", prefix)
			}
		}
		if depth == 0 {
			return
		}
		for _, s := range alphabet {
			each(prefix+s, depth-1)
		}
	}
	each("", 5)
	require.Greater(t, checked, 1_000_000)
}

// TestTodayNotKnown: a today the server never gives (zero, or outside its
// range) is not known (design 6): a date relative to it names no day, and
// an implied date cannot be worked out. A full date needs no today.
func TestTodayNotKnown(t *testing.T) {
	for _, today := range []wire.Date{{}, mustDate("1899-12-31"), mustDate("2201-01-01"), mustDate("9999-12-31")} {
		in := worldInput(t, "", -1, givenRow{})
		in.Today = today
		r := Parse("x due tom", nil, in, worldLabels)
		require.Empty(t, r.Parts, "%s", today)
		require.Equal(t, []string{"not-a-date:due tom;text=tom;why=no-today"}, got("x due tom", r).notes, "%s", today)
		r = Parse("x due 9am", nil, in, worldLabels)
		require.Equal(t, "needs-date", refusalString(r.Refusal), "%s", today)
		r = Parse("x every day", nil, in, worldLabels)
		require.Equal(t, "needs-date", refusalString(r.Refusal), "%s", today)
		r = Parse("x due 2027-04-15 9am", nil, in, worldLabels)
		require.Nil(t, r.Refusal, "%s", today)
		require.Equal(t, "2027-04-15", r.DueDate.String())
	}
	in := worldInput(t, "1900-01-01", -1, givenRow{})
	r := Parse("x due today", nil, in, worldLabels)
	require.Equal(t, "1900-01-01", r.DueDate.String(), "the range's first day is a today")
	r = Parse("x due yesterday", nil, in, worldLabels)
	require.Equal(t, []string{"not-a-date:due yesterday;text=yesterday;why=out-of-range"}, got("x due yesterday", r).notes)
}

// TestNowIsHeld: a now outside 0 to 1440 is held to it.
func TestNowIsHeld(t *testing.T) {
	for now, want := range map[int]string{-5: "2026-12-04", -1 << 40: "2026-12-04", 1441: "2026-12-05", 1 << 40: "2026-12-05"} {
		in := worldInput(t, "", -1, givenRow{})
		in.Now = now
		r := Parse("x due 12am", nil, in, worldLabels)
		require.Equal(t, want, r.DueDate.String(), "now %d", now)
	}
}

// TestNoteReasons: a note about a date or a period carries the CLI's
// words for why (design 7.5), and those words agree with the bounds.
func TestNoteReasons(t *testing.T) {
	for text, reason := range map[string]string{
		"Party due feb 30":          "there is no 30 February",
		"Party due 13/1":            "there is no month 13",
		"Party due feb 29 2027":     "2027-02-29 is not a date (February 2027 has 28 days)",
		"Plan due +12345d":          ReasonTooFar,
		"Plan due 1899-12-31":       ReasonOutOfRange,
		"Plan due 0000-01-01":       ReasonOutOfRange,
		"Water plants every 0 days": ReasonInterval,
		"Pay every 1001d":           ReasonInterval,
		"Dentist due tom 25:00":     "",
	} {
		r := parseWorld(t, text)
		require.Len(t, r.Notes, 1, text)
		require.Equal(t, reason, r.Notes[0].Reason, text)
	}
	require.Equal(t, "a task's dates run from "+dates.FirstDate.String()+" to "+dates.LastDate.String(), ReasonOutOfRange)
	require.Equal(t, "the interval must be from 1 to "+strconv.Itoa(dates.MaxInterval), ReasonInterval)
}

// TestRepeatPresets: a typed repeat's preset is what dates.Every makes its
// rule from, written plainly: N without leading zeros, and each weekday of
// a list once, Monday first (design 5.6).
func TestRepeatPresets(t *testing.T) {
	for text, preset := range map[string]string{
		"x every day":                         "day",
		"x every Month-End":                   "month-end",
		"x every 3 days":                      "3d",
		"x every 1 week":                      "1w",
		"x every 007 days":                    "7d",
		"x every 00001000d":                   "1000d",
		"x every 2W":                          "2w",
		"x every monday,FRIDAY":               "mon,fri",
		"x every fri, mon, fri":               "mon,fri",
		"x every weekday":                     "weekday",
		"x every sun,sat,fri,thu,wed,tue,mon": "mon,tue,wed,thu,fri,sat,sun",
	} {
		r := parseWorld(t, text)
		require.Len(t, r.Parts, 1, text)
		require.Equal(t, preset, r.Parts[0].Preset, text)
		rule, _, err := dates.Every(preset)
		require.NoError(t, err, text)
		require.Equal(t, rule, r.Parts[0].Rule, text)
	}
}
