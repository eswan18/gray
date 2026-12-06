package rules

import (
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	rrule "github.com/teambition/rrule-go"
)

func TestDate(t *testing.T) {
	assert.Equal(t, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), Date(2026, 12, 1))
	assert.Equal(t, time.UTC, Date(2026, 12, 1).Location())
}

// The brief's table, with the exact dates.
func TestNextAfterCompletion(t *testing.T) {
	cases := []struct {
		rule       string
		mode       RepeatMode
		due, today time.Time
		want       time.Time // zero for ok == false
		note       string
	}{
		{"FREQ=WEEKLY;INTERVAL=2", RepeatSchedule, Date(2026, 12, 1), Date(2026, 12, 1), Date(2026, 12, 15), ""},
		{"FREQ=WEEKLY;INTERVAL=2", RepeatSchedule, Date(2026, 11, 1), Date(2026, 12, 10), Date(2026, 11, 15), "may stay in the past"},
		{"FREQ=WEEKLY;INTERVAL=2", RepeatAfterToday, Date(2026, 11, 1), Date(2026, 12, 10), Date(2026, 12, 13), ""},
		{"FREQ=WEEKLY", RepeatAfterToday, Date(2026, 12, 4), Date(2026, 12, 2), Date(2026, 12, 11), "completed early still advances"},
		{"FREQ=DAILY;INTERVAL=14", RepeatFromCompletion, Date(2026, 12, 20), Date(2026, 12, 1), Date(2026, 12, 15), "may move earlier"},
		{"FREQ=DAILY;INTERVAL=14", RepeatFromCompletion, Date(2026, 11, 1), Date(2026, 12, 1), Date(2026, 12, 15), ""},
		{"FREQ=WEEKLY;BYDAY=FR", RepeatFromCompletion, Date(2026, 12, 4), Date(2026, 12, 2), Date(2026, 12, 11), "a BY* rule behaves as after_today"},
		{"FREQ=MONTHLY", RepeatSchedule, Date(2027, 1, 31), Date(2027, 1, 31), Date(2027, 3, 31), "iCalendar skips February"},
		{"FREQ=MONTHLY;BYMONTHDAY=-1", RepeatSchedule, Date(2027, 1, 31), Date(2027, 1, 31), Date(2027, 2, 28), ""},
		{"FREQ=YEARLY", RepeatSchedule, Date(2028, 2, 29), Date(2028, 2, 29), Date(2032, 2, 29), ""},
		{"FREQ=DAILY;UNTIL=20261205", RepeatSchedule, Date(2026, 12, 5), Date(2026, 12, 5), time.Time{}, "no further occurrence"},

		// More: after_today when today is before the due date is schedule.
		{"FREQ=WEEKLY;INTERVAL=2", RepeatAfterToday, Date(2026, 12, 1), Date(2026, 11, 20), Date(2026, 12, 15), ""},
		// after_today when today is itself an occurrence moves past it.
		{"FREQ=WEEKLY;INTERVAL=2", RepeatAfterToday, Date(2026, 11, 1), Date(2026, 11, 29), Date(2026, 12, 13), ""},
		// from_completion re-anchors a plain monthly rule at today, which
		// then skips a month without that day, as iCalendar does.
		{"FREQ=MONTHLY", RepeatFromCompletion, Date(2027, 1, 15), Date(2027, 1, 31), Date(2027, 3, 31), ""},
		// WKST and UNTIL are not BY* parts, so the rule is still a plain
		// interval.
		{"FREQ=WEEKLY;INTERVAL=2;WKST=SU", RepeatFromCompletion, Date(2026, 11, 2), Date(2026, 12, 2), Date(2026, 12, 16), ""},
		{"FREQ=DAILY;INTERVAL=14;UNTIL=20261231", RepeatFromCompletion, Date(2026, 11, 1), Date(2026, 12, 1), Date(2026, 12, 15), ""},
		// ...and UNTIL still ends it.
		{"FREQ=DAILY;INTERVAL=14;UNTIL=20261214", RepeatFromCompletion, Date(2026, 11, 1), Date(2026, 12, 1), time.Time{}, ""},
		// A BY* rule under from_completion stays on its calendar days.
		{"FREQ=MONTHLY;BYMONTHDAY=1", RepeatFromCompletion, Date(2026, 11, 1), Date(2026, 12, 10), Date(2027, 1, 1), ""},
		{"FREQ=MONTHLY;BYMONTHDAY=1", RepeatFromCompletion, Date(2026, 12, 1), Date(2026, 11, 20), Date(2027, 1, 1), ""},
		// BYMONTH alone is a BY* part too: the rule keeps the anchor's day
		// of the month, rather than taking today's (2027-03-03).
		{"FREQ=YEARLY;BYMONTH=3", RepeatFromCompletion, Date(2026, 3, 10), Date(2026, 12, 3), Date(2027, 3, 10), ""},
		{"FREQ=MONTHLY;BYMONTH=3,9", RepeatFromCompletion, Date(2026, 9, 10), Date(2026, 9, 20), Date(2027, 3, 10), ""},
		// A due date that is not itself an occurrence is still the anchor.
		{"FREQ=WEEKLY;BYDAY=FR", RepeatSchedule, Date(2026, 12, 2), Date(2026, 12, 2), Date(2026, 12, 4), ""},
	}
	for _, c := range cases {
		name := c.rule + " " + string(c.mode) + " due " + c.due.Format(time.DateOnly) + " today " + c.today.Format(time.DateOnly)
		got, ok, err := NextAfterCompletion(c.rule, c.mode, c.due, c.today)
		require.NoError(t, err, name)
		if c.want.IsZero() {
			assert.False(t, ok, name)
			assert.True(t, got.IsZero(), name)
			continue
		}
		if assert.True(t, ok, name) {
			assert.Equal(t, c.want, got, "%s (%s)", name, c.note)
		}
	}
}

func TestNextAfterCompletionScheduleIsNextOnSchedule(t *testing.T) {
	for _, rule := range acceptedRules {
		for _, due := range []time.Time{Date(2026, 12, 1), Date(2028, 2, 29), Date(1999, 12, 31)} {
			a, aok, aerr := NextAfterCompletion(rule, RepeatSchedule, due, Date(2026, 6, 1))
			b, bok, berr := NextOnSchedule(rule, due)
			require.NoError(t, aerr, rule)
			require.NoError(t, berr, rule)
			assert.Equal(t, bok, aok, rule)
			assert.Equal(t, b, a, rule)
		}
	}
}

func TestNextAfterCompletionRejectsUnknownMode(t *testing.T) {
	_, ok, err := NextAfterCompletion("FREQ=DAILY", RepeatMode("whenever"), Date(2026, 12, 1), Date(2026, 12, 1))
	assert.Error(t, err)
	assert.False(t, ok)
}

// chain follows NextOnSchedule from first, as completing a task on schedule
// again and again would, and returns the dates it visits.
func chain(t *testing.T, rule string, first time.Time, n int) []time.Time {
	t.Helper()
	got := []time.Time{first}
	for len(got) < n {
		next, ok, err := NextOnSchedule(rule, got[len(got)-1])
		require.NoError(t, err, rule)
		if !ok {
			break
		}
		got = append(got, next)
	}
	return got
}

// Examples from RFC 5545 section 3.8.5.3, with the times of day dropped,
// followed one completion at a time. Each one re-anchors the rule at the
// date it reached, which is how a task moves, so these also show that
// re-anchoring keeps an interval's phase.
func TestNextOnScheduleFollowsRFC5545Examples(t *testing.T) {
	d := Date
	cases := []struct {
		name  string
		rule  string
		first time.Time
		want  []time.Time
	}{
		{
			"WKST=MO: every other week on Tuesday and Sunday",
			"FREQ=WEEKLY;INTERVAL=2;BYDAY=TU,SU;WKST=MO", d(1997, 8, 5),
			[]time.Time{d(1997, 8, 5), d(1997, 8, 10), d(1997, 8, 19), d(1997, 8, 24)},
		},
		{
			"WKST=SU changes the weeks and so the dates",
			"FREQ=WEEKLY;INTERVAL=2;BYDAY=TU,SU;WKST=SU", d(1997, 8, 5),
			[]time.Time{d(1997, 8, 5), d(1997, 8, 17), d(1997, 8, 19), d(1997, 8, 31)},
		},
		{
			"every other week on Monday, Wednesday and Friday until a date",
			"FREQ=WEEKLY;INTERVAL=2;UNTIL=19971222;WKST=SU;BYDAY=MO,WE,FR", d(1997, 9, 1),
			[]time.Time{
				d(1997, 9, 1), d(1997, 9, 3), d(1997, 9, 5), d(1997, 9, 15), d(1997, 9, 17), d(1997, 9, 19),
				d(1997, 9, 29), d(1997, 10, 1), d(1997, 10, 3), d(1997, 10, 13), d(1997, 10, 15), d(1997, 10, 17),
				d(1997, 10, 27), d(1997, 10, 29), d(1997, 10, 31), d(1997, 11, 10), d(1997, 11, 12), d(1997, 11, 14),
				d(1997, 11, 24), d(1997, 11, 26), d(1997, 11, 28), d(1997, 12, 8), d(1997, 12, 10), d(1997, 12, 12),
				d(1997, 12, 22),
			},
		},
		{
			"the second-to-last weekday of the month (BYSETPOS=-2)",
			"FREQ=MONTHLY;BYDAY=MO,TU,WE,TH,FR;BYSETPOS=-2", d(1997, 9, 29),
			[]time.Time{d(1997, 9, 29), d(1997, 10, 30), d(1997, 11, 27), d(1997, 12, 30), d(1998, 1, 29), d(1998, 2, 26), d(1998, 3, 30)},
		},
		{
			"the third-to-last day of the month (BYMONTHDAY=-3)",
			"FREQ=MONTHLY;BYMONTHDAY=-3", d(1997, 9, 28),
			[]time.Time{d(1997, 9, 28), d(1997, 10, 29), d(1997, 11, 28), d(1997, 12, 29), d(1998, 1, 29), d(1998, 2, 26)},
		},
		{
			"the first and last day of the month",
			"FREQ=MONTHLY;BYMONTHDAY=1,-1", d(1997, 9, 30),
			[]time.Time{d(1997, 9, 30), d(1997, 10, 1), d(1997, 10, 31), d(1997, 11, 1), d(1997, 11, 30), d(1997, 12, 1), d(1997, 12, 31), d(1998, 1, 1), d(1998, 1, 31), d(1998, 2, 1)},
		},
		{
			"the second-to-last Monday of the month",
			"FREQ=MONTHLY;BYDAY=-2MO", d(1997, 9, 22),
			[]time.Time{d(1997, 9, 22), d(1997, 10, 20), d(1997, 11, 17), d(1997, 12, 22), d(1998, 1, 19), d(1998, 2, 16)},
		},
		{
			"every Friday the 13th",
			"FREQ=MONTHLY;BYDAY=FR;BYMONTHDAY=13", d(1997, 9, 2),
			[]time.Time{d(1997, 9, 2), d(1998, 2, 13), d(1998, 3, 13), d(1998, 11, 13), d(1999, 8, 13), d(2000, 10, 13)},
		},
		{
			"US election day, every four years",
			"FREQ=YEARLY;INTERVAL=4;BYMONTH=11;BYDAY=TU;BYMONTHDAY=2,3,4,5,6,7,8", d(1996, 11, 5),
			[]time.Time{d(1996, 11, 5), d(2000, 11, 7), d(2004, 11, 2)},
		},
		{
			"yearly in June and July",
			"FREQ=YEARLY;BYMONTH=6,7", d(1997, 6, 10),
			[]time.Time{d(1997, 6, 10), d(1997, 7, 10), d(1998, 6, 10), d(1998, 7, 10), d(1999, 6, 10), d(1999, 7, 10)},
		},
		{
			"every other month on the first and last Sunday",
			"FREQ=MONTHLY;INTERVAL=2;BYDAY=1SU,-1SU", d(1997, 9, 7),
			[]time.Time{d(1997, 9, 7), d(1997, 9, 28), d(1997, 11, 2), d(1997, 11, 30), d(1998, 1, 4), d(1998, 1, 25), d(1998, 3, 1), d(1998, 3, 29)},
		},
		{
			"monthly on the first Friday",
			"FREQ=MONTHLY;BYDAY=1FR", d(1997, 9, 5),
			[]time.Time{d(1997, 9, 5), d(1997, 10, 3), d(1997, 11, 7), d(1997, 12, 5), d(1998, 1, 2), d(1998, 2, 6), d(1998, 3, 6)},
		},
		{
			"the third of the month's Tuesdays, Wednesdays and Thursdays",
			"FREQ=MONTHLY;BYDAY=TU,WE,TH;BYSETPOS=3", d(1997, 9, 4),
			[]time.Time{d(1997, 9, 4), d(1997, 10, 7), d(1997, 11, 6)},
		},
		{
			"monthly on the 2nd and 15th",
			"FREQ=MONTHLY;BYMONTHDAY=2,15", d(1997, 9, 2),
			[]time.Time{d(1997, 9, 2), d(1997, 9, 15), d(1997, 10, 2), d(1997, 10, 15), d(1997, 11, 2), d(1997, 11, 15)},
		},
		{
			"every Tuesday, every other month",
			"FREQ=MONTHLY;INTERVAL=2;BYDAY=TU", d(1997, 9, 2),
			[]time.Time{
				d(1997, 9, 2), d(1997, 9, 9), d(1997, 9, 16), d(1997, 9, 23), d(1997, 9, 30),
				d(1997, 11, 4), d(1997, 11, 11), d(1997, 11, 18), d(1997, 11, 25),
				d(1998, 1, 6), d(1998, 1, 13), d(1998, 1, 20), d(1998, 1, 27), d(1998, 3, 3),
			},
		},
		{
			"every other year in January, February and March",
			"FREQ=YEARLY;INTERVAL=2;BYMONTH=1,2,3", d(1997, 3, 10),
			[]time.Time{d(1997, 3, 10), d(1999, 1, 10), d(1999, 2, 10), d(1999, 3, 10), d(2001, 1, 10), d(2001, 2, 10), d(2001, 3, 10), d(2003, 1, 10)},
		},
		{
			"every 20th Monday of the year",
			"FREQ=YEARLY;BYDAY=20MO", d(1997, 5, 19),
			[]time.Time{d(1997, 5, 19), d(1998, 5, 18), d(1999, 5, 17)},
		},
		{
			"every Thursday in March",
			"FREQ=YEARLY;BYMONTH=3;BYDAY=TH", d(1997, 3, 13),
			[]time.Time{d(1997, 3, 13), d(1997, 3, 20), d(1997, 3, 27), d(1998, 3, 5), d(1998, 3, 12), d(1998, 3, 19), d(1998, 3, 26), d(1999, 3, 4)},
		},
		{
			"every Thursday in June, July and August",
			"FREQ=YEARLY;BYDAY=TH;BYMONTH=6,7,8", d(1997, 6, 5),
			[]time.Time{
				d(1997, 6, 5), d(1997, 6, 12), d(1997, 6, 19), d(1997, 6, 26), d(1997, 7, 3), d(1997, 7, 10),
				d(1997, 7, 17), d(1997, 7, 24), d(1997, 7, 31), d(1997, 8, 7), d(1997, 8, 14), d(1997, 8, 21),
				d(1997, 8, 28), d(1998, 6, 4),
			},
		},
		{
			"the first Saturday after the first Sunday of the month",
			"FREQ=MONTHLY;BYDAY=SA;BYMONTHDAY=7,8,9,10,11,12,13", d(1997, 9, 13),
			[]time.Time{d(1997, 9, 13), d(1997, 10, 11), d(1997, 11, 8), d(1997, 12, 13), d(1998, 1, 10), d(1998, 2, 7), d(1998, 3, 7), d(1998, 4, 11), d(1998, 5, 9), d(1998, 6, 13)},
		},
	}
	for _, c := range cases {
		n := len(c.want)
		if strings.Contains(c.rule, "UNTIL") {
			n++ // ask for one more, to show the rule ends
		}
		assert.Equal(t, c.want, chain(t, c.rule, c.first, n), c.name)
	}
}

// The owner's decisions on dates that do not exist, and negative positions.
func TestNextOnScheduleMonthEnds(t *testing.T) {
	d := Date
	cases := []struct {
		rule  string
		first time.Time
		want  []time.Time
	}{
		// The 31st skips the months without one.
		{"FREQ=MONTHLY", d(2027, 1, 31), []time.Time{d(2027, 1, 31), d(2027, 3, 31), d(2027, 5, 31), d(2027, 7, 31), d(2027, 8, 31)}},
		// The last day of every month.
		{"FREQ=MONTHLY;BYMONTHDAY=-1", d(2027, 1, 31), []time.Time{d(2027, 1, 31), d(2027, 2, 28), d(2027, 3, 31), d(2027, 4, 30)}},
		{"FREQ=MONTHLY;BYMONTHDAY=-1", d(2028, 1, 31), []time.Time{d(2028, 1, 31), d(2028, 2, 29), d(2028, 3, 31)}},
		// The second-to-last day.
		{"FREQ=MONTHLY;BYMONTHDAY=-2", d(2027, 1, 30), []time.Time{d(2027, 1, 30), d(2027, 2, 27), d(2027, 3, 30), d(2027, 4, 29)}},
		// 29 February recurs every four years, and not in 2100.
		{"FREQ=YEARLY", d(2028, 2, 29), []time.Time{d(2028, 2, 29), d(2032, 2, 29), d(2036, 2, 29)}},
		{"FREQ=YEARLY", d(2096, 2, 29), []time.Time{d(2096, 2, 29), d(2104, 2, 29)}},
		{"FREQ=YEARLY;BYMONTH=2;BYMONTHDAY=29", d(2027, 1, 1), []time.Time{d(2027, 1, 1), d(2028, 2, 29), d(2032, 2, 29)}},
		// The last Friday of the month, two ways.
		{"FREQ=MONTHLY;BYDAY=FR;BYSETPOS=-1", d(2026, 12, 1), []time.Time{d(2026, 12, 1), d(2026, 12, 25), d(2027, 1, 29), d(2027, 2, 26), d(2027, 3, 26)}},
		{"FREQ=MONTHLY;BYDAY=-1FR", d(2026, 12, 1), []time.Time{d(2026, 12, 1), d(2026, 12, 25), d(2027, 1, 29), d(2027, 2, 26), d(2027, 3, 26)}},
		// The last weekday of the month.
		{"FREQ=MONTHLY;BYDAY=MO,TU,WE,TH,FR;BYSETPOS=-1", d(2026, 12, 1), []time.Time{d(2026, 12, 1), d(2026, 12, 31), d(2027, 1, 29), d(2027, 2, 26), d(2027, 3, 31)}},
	}
	for _, c := range cases {
		assert.Equal(t, c.want, chain(t, c.rule, c.first, len(c.want)), c.rule)
	}
}

// Combinations of parts that take different paths through the library,
// against dates worked out by hand from RFC 5545.
func TestNextOnScheduleCombinations(t *testing.T) {
	d := Date
	cases := []struct {
		name  string
		rule  string
		first time.Time
		want  []time.Time
	}{
		// A numbered weekday in a yearly rule counts in the year without
		// BYMONTH, and in the month with it.
		{"the last Sunday of the year", "FREQ=YEARLY;BYDAY=-1SU", d(2026, 1, 1),
			[]time.Time{d(2026, 1, 1), d(2026, 12, 27), d(2027, 12, 26)}},
		{"the fourth Thursday of the year", "FREQ=YEARLY;BYDAY=4TH", d(2026, 12, 1),
			[]time.Time{d(2026, 12, 1), d(2027, 1, 28), d(2028, 1, 27)}},
		{"the fourth Thursday of November", "FREQ=YEARLY;BYMONTH=11;BYDAY=4TH", d(2026, 1, 1),
			[]time.Time{d(2026, 1, 1), d(2026, 11, 26), d(2027, 11, 25), d(2028, 11, 23)}},
		// BYMONTHDAY with BYDAY: both must match.
		{"Friday the 13th, yearly", "FREQ=YEARLY;BYMONTHDAY=13;BYDAY=FR", d(2026, 1, 1),
			[]time.Time{d(2026, 1, 1), d(2026, 2, 13), d(2026, 3, 13), d(2026, 11, 13), d(2027, 8, 13)}},
		// BYDAY with BYSETPOS in a yearly rule picks from the whole year.
		{"the last Monday of the year", "FREQ=YEARLY;BYDAY=MO;BYSETPOS=-1", d(2026, 1, 1),
			[]time.Time{d(2026, 1, 1), d(2026, 12, 28), d(2027, 12, 27), d(2028, 12, 25)}},
		{"the first Monday of January or July", "FREQ=YEARLY;BYMONTH=1,7;BYDAY=MO;BYSETPOS=1", d(2026, 12, 1),
			[]time.Time{d(2026, 12, 1), d(2027, 1, 4), d(2028, 1, 3)}},
		{"the last Monday of January or July", "FREQ=YEARLY;BYMONTH=1,7;BYDAY=MO;BYSETPOS=-1", d(2026, 12, 1),
			[]time.Time{d(2026, 12, 1), d(2027, 7, 26), d(2028, 7, 31)}},
		// BYMONTH in a weekly rule keeps the days of the week in the month,
		// including in a week that straddles two months.
		{"Tuesdays in January", "FREQ=WEEKLY;BYMONTH=1;BYDAY=TU", d(2026, 12, 1),
			[]time.Time{d(2026, 12, 1), d(2027, 1, 5), d(2027, 1, 12), d(2027, 1, 19), d(2027, 1, 26), d(2028, 1, 4)}},
		{"Tuesdays and Thursdays in March", "FREQ=WEEKLY;BYMONTH=3;BYDAY=TU,TH", d(2027, 3, 25),
			[]time.Time{d(2027, 3, 25), d(2027, 3, 30), d(2028, 3, 2)}},
		{"every other week in March", "FREQ=WEEKLY;INTERVAL=2;BYMONTH=3;BYDAY=MO,SU;WKST=MO", d(2027, 2, 22),
			[]time.Time{d(2027, 2, 22), d(2027, 3, 8), d(2027, 3, 14), d(2027, 3, 22), d(2027, 3, 28), d(2028, 3, 6), d(2028, 3, 12)}},
	}
	for _, c := range cases {
		assert.Equal(t, c.want, chain(t, c.rule, c.first, len(c.want)), c.name)
	}

	// BYMONTH in a daily rule: every day in January for three years, from
	// RFC 5545, both ways it gives.
	for _, rule := range []string{
		"FREQ=DAILY;UNTIL=20000131T140000Z;BYMONTH=1",
		"FREQ=YEARLY;UNTIL=20000131T140000Z;BYMONTH=1;BYDAY=SU,MO,TU,WE,TH,FR,SA",
	} {
		got := chain(t, rule, d(1998, 1, 1), 100)
		if assert.Len(t, got, 93, rule) {
			assert.Equal(t, d(1998, 1, 31), got[30], rule)
			assert.Equal(t, d(1999, 1, 1), got[31], rule)
			assert.Equal(t, d(2000, 1, 31), got[92], rule)
		}
	}
}

// UNTIL is inclusive of its calendar date, written as a date or as a UTC
// date-time.
func TestUntilIsInclusive(t *testing.T) {
	cases := []struct {
		rule string
		due  time.Time
		ok   bool
	}{
		{"FREQ=DAILY;UNTIL=20261205", Date(2026, 12, 4), true},
		{"FREQ=DAILY;UNTIL=20261205", Date(2026, 12, 5), false},
		{"FREQ=DAILY;UNTIL=20261205T000000Z", Date(2026, 12, 4), true},
		{"FREQ=DAILY;UNTIL=20261205T000000Z", Date(2026, 12, 5), false},
		{"FREQ=DAILY;UNTIL=20261205T235959Z", Date(2026, 12, 4), true},
		{"FREQ=DAILY;UNTIL=20261205T235959Z", Date(2026, 12, 5), false},
		{"FREQ=DAILY;UNTIL=20261204T235959Z", Date(2026, 12, 4), false},
		// An UNTIL before the due date leaves nothing.
		{"FREQ=DAILY;UNTIL=20261101", Date(2026, 12, 4), false},
		// UNTIL at the ends of the range of dates.
		{"FREQ=DAILY;UNTIL=22001231", Date(2200, 12, 30), true},
		{"FREQ=DAILY;UNTIL=22001231T000000Z", Date(2200, 12, 30), true},
		{"FREQ=DAILY;UNTIL=19000101", Date(1900, 1, 1), false},
	}
	for _, c := range cases {
		got, ok, err := NextOnSchedule(c.rule, c.due)
		require.NoError(t, err, c.rule)
		assert.Equal(t, c.ok, ok, "%s due %s", c.rule, c.due.Format(time.DateOnly))
		if c.ok {
			assert.Equal(t, c.due.AddDate(0, 0, 1), got, c.rule)
		}
	}
}

func TestFirstOnOrAfter(t *testing.T) {
	cases := []struct {
		name       string
		rule       string
		due, today time.Time
		want       time.Time // zero for ok == false
	}{
		// The brief's rows.
		{"weekly, today a Tuesday", "FREQ=WEEKLY", Date(2026, 11, 2), Date(2026, 12, 1), Date(2026, 12, 7)},
		{"today is itself an occurrence", "FREQ=WEEKLY", Date(2026, 11, 2), Date(2026, 11, 30), Date(2026, 11, 30)},
		{"past UNTIL", "FREQ=WEEKLY;UNTIL=20261120", Date(2026, 11, 2), Date(2026, 12, 1), time.Time{}},
		// More.
		{"UNTIL on the occurrence today allows it", "FREQ=WEEKLY;UNTIL=20261130", Date(2026, 11, 2), Date(2026, 11, 30), Date(2026, 11, 30)},
		{"UNTIL before the occurrence after today", "FREQ=WEEKLY;UNTIL=20261206", Date(2026, 11, 2), Date(2026, 12, 1), time.Time{}},
		{"interval keeps its phase", "FREQ=WEEKLY;INTERVAL=2", Date(2026, 11, 1), Date(2026, 12, 10), Date(2026, 12, 13)},
		{"month end", "FREQ=MONTHLY;BYMONTHDAY=-1", Date(2026, 10, 31), Date(2027, 2, 3), Date(2027, 2, 28)},
		{"the due date stands when today is the due date", "FREQ=WEEKLY", Date(2026, 12, 1), Date(2026, 12, 1), Date(2026, 12, 1)},
		{"the due date stands when today is before it", "FREQ=WEEKLY;BYDAY=FR", Date(2026, 12, 2), Date(2026, 11, 20), Date(2026, 12, 2)},
		{"a due date long past", "FREQ=DAILY", Date(1900, 1, 1), Date(2200, 12, 31), Date(2200, 12, 31)},
		// A task that is not overdue keeps its due date, even one past its
		// rule's UNTIL; once it is overdue, nothing on or after today is.
		{"due past UNTIL, today before it", "FREQ=WEEKLY;UNTIL=20261120", Date(2026, 12, 1), Date(2026, 11, 25), Date(2026, 12, 1)},
		{"due past UNTIL, today on it", "FREQ=WEEKLY;UNTIL=20261120", Date(2026, 12, 1), Date(2026, 12, 1), Date(2026, 12, 1)},
		{"due past UNTIL, today after it", "FREQ=WEEKLY;UNTIL=20261120", Date(2026, 12, 1), Date(2026, 12, 2), time.Time{}},
		{"due not on the rule, today before it", "FREQ=MONTHLY;BYMONTHDAY=1", Date(2026, 12, 15), Date(2026, 12, 3), Date(2026, 12, 15)},
	}
	for _, c := range cases {
		got, ok, err := FirstOnOrAfter(c.rule, c.due, c.today)
		require.NoError(t, err, c.name)
		if c.want.IsZero() {
			assert.False(t, ok, c.name)
			assert.True(t, got.IsZero(), c.name)
			continue
		}
		if assert.True(t, ok, c.name) {
			assert.Equal(t, c.want, got, c.name)
		}
	}
}

// Nothing is returned beyond 2200-12-31, the last date the database allows.
func TestOccurrencesStayInTheDateRange(t *testing.T) {
	got, ok, err := NextOnSchedule("FREQ=DAILY", Date(2200, 12, 30))
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, Date(2200, 12, 31), got)

	for _, c := range []struct {
		rule string
		due  time.Time
	}{
		{"FREQ=DAILY", Date(2200, 12, 31)},
		{"FREQ=YEARLY", Date(2200, 6, 1)},
		{"FREQ=MONTHLY;INTERVAL=1000", Date(2190, 1, 1)},
		{"FREQ=DAILY;INTERVAL=1000", Date(2199, 1, 1)},
		{"FREQ=WEEKLY;INTERVAL=1000", Date(2190, 1, 1)},
		{"FREQ=YEARLY;INTERVAL=1000", Date(1900, 1, 1)},
	} {
		_, ok, err := NextOnSchedule(c.rule, c.due)
		require.NoError(t, err, c.rule)
		assert.False(t, ok, c.rule)
		if tomorrow := c.due.AddDate(0, 0, 1); !tomorrow.After(maxDate) {
			_, ok, err = FirstOnOrAfter(c.rule, c.due, tomorrow)
			require.NoError(t, err, c.rule)
			assert.False(t, ok, c.rule)
		}
		_, ok, err = NextAfterCompletion(c.rule, RepeatFromCompletion, c.due, c.due)
		require.NoError(t, err, c.rule)
		assert.False(t, ok, c.rule)
	}
	// Without a range of its own, 1900-01-01 plus 290 years would be the
	// library's default end; the range's end applies instead.
	got, ok, err = FirstOnOrAfter("FREQ=DAILY", Date(1900, 1, 1), Date(2195, 1, 1))
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, Date(2195, 1, 1), got)
}

// Every function refuses a time.Time that is not 00:00 UTC, so a caller
// with a local time cannot get the day before or after, and refuses a date
// outside the range the database allows.
func TestDatesMustBeCivilAndInRange(t *testing.T) {
	chicago := time.FixedZone("CST", -6*3600)
	bad := []time.Time{
		time.Date(2026, 12, 1, 0, 0, 0, 0, chicago),
		time.Date(2026, 12, 1, 0, 0, 0, 1, time.UTC),
		time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC),
		time.Date(2026, 12, 1, 0, 0, 0, 0, time.FixedZone("UTC", 0)),
		Date(1899, 12, 31),
		Date(2201, 1, 1),
		{},
	}
	good := Date(2026, 12, 1)
	for _, b := range bad {
		calls := map[string]func() (time.Time, bool, error){
			"NextOnSchedule":            func() (time.Time, bool, error) { return NextOnSchedule("FREQ=DAILY", b) },
			"FirstOnOrAfter due":        func() (time.Time, bool, error) { return FirstOnOrAfter("FREQ=DAILY", b, good) },
			"FirstOnOrAfter today":      func() (time.Time, bool, error) { return FirstOnOrAfter("FREQ=DAILY", good, b) },
			"NextAfterCompletion due":   func() (time.Time, bool, error) { return NextAfterCompletion("FREQ=DAILY", RepeatAfterToday, b, good) },
			"NextAfterCompletion today": func() (time.Time, bool, error) { return NextAfterCompletion("FREQ=DAILY", RepeatAfterToday, good, b) },
			"NextAfterCompletion fc today": func() (time.Time, bool, error) {
				return NextAfterCompletion("FREQ=DAILY", RepeatFromCompletion, good, b)
			},
		}
		for name, call := range calls {
			got, ok, err := call()
			assert.Error(t, err, "%s %v", name, b)
			assert.False(t, ok, "%s %v", name, b)
			assert.True(t, got.IsZero(), "%s %v", name, b)
		}
	}
}

func TestInvalidRulesAreErrors(t *testing.T) {
	for rule := range rejectedRules {
		_, ok, err := NextOnSchedule(rule, Date(2026, 12, 1))
		assert.Error(t, err, "%q", rule)
		assert.False(t, ok, "%q", rule)
		_, ok, err = FirstOnOrAfter(rule, Date(2026, 12, 1), Date(2026, 12, 3))
		assert.Error(t, err, "%q", rule)
		assert.False(t, ok, "%q", rule)
		for _, mode := range []RepeatMode{RepeatSchedule, RepeatAfterToday, RepeatFromCompletion} {
			_, ok, err = NextAfterCompletion(rule, mode, Date(2026, 12, 1), Date(2026, 12, 3))
			assert.Error(t, err, "%q", rule)
			assert.False(t, ok, "%q", rule)
		}
	}
}

// neverRules are valid rules with no occurrence from the anchors used with
// them. Without a bound the library would look for one until the year 9999.
var neverRules = []struct {
	rule   string
	anchor time.Time
}{
	{"FREQ=MONTHLY;BYMONTHDAY=31;BYMONTH=2", Date(1900, 1, 1)},
	{"FREQ=MONTHLY;BYMONTHDAY=-31;BYMONTH=4,6,9,11", Date(1900, 1, 1)},
	{"FREQ=DAILY;BYMONTH=2;BYMONTHDAY=30", Date(1900, 1, 1)},
	{"FREQ=DAILY;BYMONTH=2;BYMONTHDAY=30,31;BYDAY=MO,TU,WE,TH,FR,SA,SU", Date(1900, 1, 1)},
	{"FREQ=DAILY;INTERVAL=7;BYDAY=MO", Date(1900, 1, 2)}, // a Tuesday
	{"FREQ=YEARLY;INTERVAL=4;BYMONTH=2;BYMONTHDAY=29", Date(1901, 1, 1)},
	{"FREQ=MONTHLY;BYMONTHDAY=1,2;BYSETPOS=3", Date(1900, 1, 1)},
	{"FREQ=YEARLY;BYMONTH=2;BYMONTHDAY=30;BYSETPOS=" + seq(-31, -1, ""), Date(1900, 1, 1)},
	{"FREQ=MONTHLY;BYMONTH=2;BYDAY=MO,TU,WE,TH,FR,SA,SU;BYMONTHDAY=30,31;BYSETPOS=" + seq(1, 31, ""), Date(1900, 1, 1)},
	{"FREQ=WEEKLY;BYMONTH=2;BYDAY=MO;UNTIL=19000131", Date(1900, 1, 1)},
}

// fastest returns the shortest of runs timings of f, so that a pause of the
// machine's does not count.
func fastest(runs int, f func()) time.Duration {
	best := time.Duration(math.MaxInt64)
	for range runs {
		start := time.Now()
		f()
		best = min(best, time.Since(start))
	}
	return best
}

// A rule that never occurs returns no occurrence, and promptly. How long is
// promptly depends on the machine, so the test compares the bounded search
// with the library's own unbounded one in the same run. The bounded search
// walks at most 500 years and the unbounded one up to 8,100, so it should
// be about ten to twenty times quicker; it must be at least four times.
// (Measured on an Apple M-series laptop: about 14ms against 230ms in all.)
func TestNeverOccurringRulesReturnPromptly(t *testing.T) {
	assert.LessOrEqual(t, rrule.MAXYEAR-(minDate.Year()+shiftYears), 500,
		"a search must walk at most 500 years before the library stops")

	runs := 3
	if raceSlowdown > 1 {
		runs = 1
	}
	today := Date(2026, 11, 30)
	var bounded, unbounded time.Duration
	for _, c := range neverRules {
		p, err := parseRule(c.rule)
		require.NoError(t, err, c.rule)
		bounded += fastest(runs, func() {
			_, ok, err := search(p.opt, c.anchor, c.anchor, p.last)
			require.NoError(t, err, c.rule)
			require.False(t, ok, c.rule)
		})
		unbounded += fastest(min(runs, 2), func() {
			opt := p.opt
			opt.Dtstart = c.anchor
			opt.Until = p.last
			r, err := rrule.NewRRule(opt)
			require.NoError(t, err, c.rule)
			require.True(t, r.After(c.anchor, false).IsZero(), c.rule)
		})

		calls := map[string]func() (time.Time, bool, error){
			"NextOnSchedule": func() (time.Time, bool, error) { return NextOnSchedule(c.rule, c.anchor) },
			"FirstOnOrAfter": func() (time.Time, bool, error) { return FirstOnOrAfter(c.rule, c.anchor, today) },
			"schedule": func() (time.Time, bool, error) {
				return NextAfterCompletion(c.rule, RepeatSchedule, c.anchor, today)
			},
			"after_today": func() (time.Time, bool, error) {
				return NextAfterCompletion(c.rule, RepeatAfterToday, c.anchor, today)
			},
			"from_completion": func() (time.Time, bool, error) {
				return NextAfterCompletion(c.rule, RepeatFromCompletion, c.anchor, today)
			},
		}
		for name, call := range calls {
			got, ok, err := call()
			require.NoError(t, err, "%s %s", name, c.rule)
			assert.False(t, ok, "%s %s", name, c.rule)
			assert.True(t, got.IsZero(), "%s %s", name, c.rule)
		}
	}
	t.Logf("bounded %v, unbounded %v", bounded, unbounded)
	assert.Greater(t, unbounded, 4*bounded, "the bounded search is not much quicker than the library's own")
}

// The search shifts every date by whole 400-year Gregorian cycles. These
// check that the shift changes nothing, against the library run on the
// unshifted dates.
func TestShiftIsExact(t *testing.T) {
	assert.Zero(t, shiftYears%400, "the shift must be whole Gregorian cycles")
	assert.LessOrEqual(t, maxDate.Year()+shiftYears, rrule.MAXYEAR, "the shifted range must end before the library stops")
	days := dayNumber(maxDate) - dayNumber(minDate) + 1
	assert.Equal(t, 109_938, days)
	assert.Greater(t, maxYields, days, "the search must allow one occurrence for every day in the range")

	anchors := []time.Time{
		Date(1900, 1, 1), Date(1900, 2, 28), Date(1999, 12, 31), Date(2000, 2, 29),
		Date(2026, 11, 30), Date(2100, 2, 28), Date(2100, 3, 1), Date(2199, 3, 1),
	}
	for _, rule := range acceptedRules {
		p, err := parseRule(rule)
		require.NoError(t, err, rule)
		for _, anchor := range anchors {
			end := p.last
			for _, lower := range []time.Time{anchor, anchor.AddDate(0, 0, 40), anchor.AddDate(3, 1, 0)} {
				got, ok, err := search(p.opt, anchor, lower, end)
				require.NoError(t, err, rule)

				// The same search, unshifted, straight from the library.
				opt := p.opt
				opt.Dtstart = anchor
				opt.Until = end
				r, err := rrule.NewRRule(opt)
				require.NoError(t, err, rule)
				want := r.After(lower, false)
				if !lower.Before(end) {
					want = time.Time{}
				}
				assert.Equal(t, !want.IsZero(), ok, "%s anchor %s lower %s", rule, anchor.Format(time.DateOnly), lower.Format(time.DateOnly))
				assert.Equal(t, want, got, "%s anchor %s lower %s", rule, anchor.Format(time.DateOnly), lower.Format(time.DateOnly))
			}
		}
	}
}

// ValidateRule refuses BYSETPOS in a weekly rule because the library counts
// the positions in the anchor's week from the anchor, not from the week's
// start. Here 2026-12-02, a Wednesday, is the second of Monday, Wednesday
// and Friday in its week, so it is an occurrence of BYSETPOS=2, and by RFC
// 5545 the next is Wednesday 2026-12-09; the library gives Friday
// 2026-12-04. If an upgrade of the library fixes this, this test fails and
// the restriction can go.
func TestLibraryMiscountsWeeklyBySetPos(t *testing.T) {
	opt, err := rrule.StrToROption("FREQ=WEEKLY;BYDAY=MO,WE,FR;BYSETPOS=2")
	require.NoError(t, err)
	opt.Dtstart = Date(2026, 12, 2)
	r, err := rrule.NewRRule(*opt)
	require.NoError(t, err)
	assert.Equal(t, Date(2026, 12, 4), r.After(Date(2026, 12, 2), false), "RFC 5545 gives 2026-12-09")
}

// ValidateRule refuses a BYDAY that mixes plain and numbered weekdays in a
// monthly or yearly rule, because the library requires a day to match both
// kinds where RFC 5545 makes them alternatives. FREQ=MONTHLY;BYDAY=MO,1MO
// is every Monday by RFC 5545, but the library gives only first Mondays. If
// an upgrade of the library fixes this, this test fails and the restriction
// can go.
func TestLibraryIntersectsPlainAndNumberedWeekdays(t *testing.T) {
	opt, err := rrule.StrToROption("FREQ=MONTHLY;BYDAY=MO,1MO")
	require.NoError(t, err)
	opt.Dtstart = Date(2026, 12, 1)
	r, err := rrule.NewRRule(*opt)
	require.NoError(t, err)
	assert.Equal(t, Date(2027, 1, 4), r.After(Date(2026, 12, 7), false), "RFC 5545 gives 2026-12-14")
	got, ok := newNaiveEval("FREQ=MONTHLY;BYDAY=MO,1MO", Date(2026, 12, 1)).next(Date(2026, 12, 7), maxDate)
	assert.True(t, ok)
	assert.Equal(t, Date(2026, 12, 14), got, "the naive evaluator follows RFC 5545")
}

// The server calls these functions from many requests at once.
func TestConcurrentSearches(t *testing.T) {
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			for j, rule := range acceptedRules {
				due := Date(2026, 1, 1).AddDate(0, 0, 37*i+j)
				_, _, err := NextAfterCompletion(rule, RepeatAfterToday, due, Date(2026, 12, 1))
				assert.NoError(t, err, rule)
				_, _, err = FirstOnOrAfter(rule, due, Date(2026, 12, 1))
				assert.NoError(t, err, rule)
			}
		})
	}
	wg.Wait()
}

// The library panics on some inputs, such as an ordinal weekday beyond the
// fifth in a monthly rule. ValidateRule refuses those, and the search turns
// any panic it meets into an error.
func TestSearchRecoversFromALibraryPanic(t *testing.T) {
	opt := rrule.ROption{Freq: rrule.MONTHLY, Byweekday: []rrule.Weekday{rrule.MO.Nth(53)}}
	var err error
	assert.NotPanics(t, func() {
		_, _, err = search(opt, Date(2026, 12, 1), Date(2026, 12, 1), maxDate)
	})
	assert.ErrorContains(t, err, "recurrence library failed")
}

// FuzzRepeatRule checks that no input string panics, and that for any rule
// ValidateRule accepts, each function returns in bounded time and, when it
// finds an occurrence, one strictly after its lower bound and within the
// date range, and the one the reference (reference_test.go) finds within
// fuzzReferenceWindow days; and that a track record's dates passed over by
// a late completion and by a roll are the reference's
// (record_reference_test.go), within the same window. For a rule
// ValidateRule refuses, each returns an error.
func FuzzRepeatRule(f *testing.F) {
	for _, rule := range acceptedRules {
		f.Add(rule, uint32(46000), uint32(46400))
	}
	for rule := range rejectedRules {
		f.Add(rule, uint32(1), uint32(2))
	}
	for _, c := range neverRules {
		f.Add(c.rule, uint32(0), uint32(109000))
	}
	f.Add("FREQ=MONTHLY;BYDAY=5FR;BYMONTH=2", uint32(0), uint32(0))
	f.Add("FREQ=YEARLY;BYDAY=53MO", uint32(109000), uint32(1))

	days := uint32(dayNumber(maxDate)-dayNumber(minDate)) + 1
	f.Fuzz(func(t *testing.T, rule string, dueOffset, todayOffset uint32) {
		verr := ValidateRule(rule) // must not panic
		due := minDate.AddDate(0, 0, int(dueOffset%days))
		today := minDate.AddDate(0, 0, int(todayOffset%days))
		later := due
		if today.After(later) {
			later = today
		}
		hasBy := false
		if verr == nil {
			p, err := parseRule(rule)
			require.NoError(t, err)
			hasBy = p.hasBy
		}

		type call struct {
			name string
			run  func() (time.Time, bool, error)
			// check reports whether next is acceptable for this call.
			check func(next time.Time) bool
			// refAnchor and refLower are the anchor and lower bound of the
			// reference's search for the same answer (reference_test.go).
			refAnchor, refLower time.Time
		}
		// from_completion re-anchors at today a rule with no BY part, by
		// the reference's own reading of the rule.
		fcAnchor, fcLower := today, today
		if refHasBy(rule) {
			fcAnchor, fcLower = due, later
		}
		after := func(lower time.Time) func(time.Time) bool {
			return func(next time.Time) bool { return next.After(lower) }
		}
		calls := []call{
			{"NextOnSchedule", func() (time.Time, bool, error) { return NextOnSchedule(rule, due) }, after(due), due, due},
			{"schedule", func() (time.Time, bool, error) { return NextAfterCompletion(rule, RepeatSchedule, due, today) }, after(due), due, due},
			{"after_today", func() (time.Time, bool, error) { return NextAfterCompletion(rule, RepeatAfterToday, due, today) }, after(later), due, later},
			{"from_completion", func() (time.Time, bool, error) {
				return NextAfterCompletion(rule, RepeatFromCompletion, due, today)
			}, func(next time.Time) bool {
				if hasBy {
					return next.After(later)
				}
				return next.After(today)
			}, fcAnchor, fcLower},
			{"FirstOnOrAfter", func() (time.Time, bool, error) { return FirstOnOrAfter(rule, due, today) }, func(next time.Time) bool {
				if !today.After(due) {
					return next.Equal(due)
				}
				return !next.Before(today)
			}, due, today.AddDate(0, 0, -1)},
		}
		for _, c := range calls {
			start := time.Now()
			next, ok, err := c.run()
			elapsed := time.Since(start)
			if verr != nil {
				if err == nil {
					t.Fatalf("%s(%q): ValidateRule refused the rule (%v) but the call did not", c.name, rule, verr)
				}
				continue
			}
			if err != nil {
				t.Fatalf("%s(%q, due %s, today %s): %v", c.name, rule, due.Format(time.DateOnly), today.Format(time.DateOnly), err)
			}
			if elapsed > fuzzBound {
				t.Fatalf("%s(%q, due %s, today %s) took %v", c.name, rule, due.Format(time.DateOnly), today.Format(time.DateOnly), elapsed)
			}
			// The answer agrees with the reference's, within the window the
			// reference walks: what it finds there must be the answer, and
			// when it finds nothing, so must the call, or a later date.
			if c.name != "FirstOnOrAfter" || today.After(due) {
				end := c.refLower.AddDate(0, 0, fuzzReferenceWindow)
				want, found := newRefEval(rule, c.refAnchor).afterUpTo(c.refLower, end)
				if found && (!ok || !next.Equal(want)) || !found && ok && !next.After(end) {
					t.Fatalf("%s(%q, due %s, today %s) = %s %v, the reference gives %s %v up to %s", c.name, rule,
						due.Format(time.DateOnly), today.Format(time.DateOnly), next.Format(time.DateOnly), ok,
						want.Format(time.DateOnly), found, end.Format(time.DateOnly))
				}
			}
			if !ok {
				if !next.IsZero() {
					t.Fatalf("%s(%q): not ok but returned %v", c.name, rule, next)
				}
				continue
			}
			if _, err := civilDate("next", next); err != nil {
				t.Fatalf("%s(%q, due %s, today %s) returned %v: %v", c.name, rule, due.Format(time.DateOnly), today.Format(time.DateOnly), next, err)
			}
			if !c.check(next) {
				t.Fatalf("%s(%q, due %s, today %s) returned %s, not after its lower bound", c.name, rule, due.Format(time.DateOnly), today.Format(time.DateOnly), next.Format(time.DateOnly))
			}
		}
		if verr != nil {
			return
		}

		// A track record's passes over the rule (record.go): the dates a
		// completion done on today for due jumped, after today, and those
		// a roll of due on today passed, each as the reference finds
		// them, within the window it walks.
		since := due
		if earliest := today.AddDate(0, 0, -fuzzReferenceWindow); earliest.After(since) {
			since = earliest
		}
		rolled := true
		for _, h := range []struct {
			task  RecordTask
			event RecordEvent
		}{
			{RecordTask{Rule: rule, Mode: RepeatAfterToday, OverdueMode: OverdueStay, Due: due, Since: since, Today: today},
				RecordEvent{Kind: EventCompleted, On: due, Day: today, Current: true}},
			{RecordTask{Rule: rule, Mode: RepeatSchedule, OverdueMode: OverdueBumpNext, Due: due, Since: since, Today: today},
				RecordEvent{Kind: EventSkipped, On: due, Day: today, Current: true, Rolled: &rolled}},
		} {
			start := time.Now()
			err := compareRecord(h.task, []RecordEvent{h.event})
			if err != nil {
				t.Fatal(err)
			}
			if elapsed := time.Since(start); elapsed > fuzzBound {
				t.Fatalf("the record of %q, due %s, today %s, took %v", rule, due.Format(time.DateOnly), today.Format(time.DateOnly), elapsed)
			}
		}
	})
}

// fuzzReferenceWindow is how many days past its lower bound the fuzzer
// asks the reference to look, so that its walk stays short.
const fuzzReferenceWindow = 400

// fuzzBound is generous: the fuzzer runs a worker per CPU, each slowed by
// coverage instrumentation.
const fuzzBound = 2 * time.Second
