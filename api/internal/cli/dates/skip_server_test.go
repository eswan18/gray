package dates_test

import (
	"regexp"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/dates"
	"github.com/eswan18/gray/api/internal/rules"
	"github.com/eswan18/gray/api/wire"
)

// The warning that a task will skip months or years states something about
// the task's schedule, so it is checked against the server's own rule
// engine (internal/rules), never against gray's reading of the rule.

// skipRules are rules the server accepts: the plain ones a preset makes,
// and raw ones with every part that can move a repeat off its due date's
// day (BYMONTHDAY, BYDAY, BYMONTH, BYSETPOS) or bound it (UNTIL, WKST).
var skipRules = []string{
	"FREQ=DAILY", "FREQ=WEEKLY", "FREQ=WEEKLY;BYDAY=MO", "FREQ=MONTHLY", "FREQ=MONTHLY;INTERVAL=2", "FREQ=MONTHLY;INTERVAL=3",
	"INTERVAL=2;FREQ=MONTHLY", "FREQ=MONTHLY;INTERVAL=12", "FREQ=MONTHLY;BYMONTHDAY=-1", "FREQ=YEARLY", "FREQ=YEARLY;INTERVAL=2",
	"FREQ=YEARLY;INTERVAL=4",
	"FREQ=MONTHLY;BYMONTHDAY=15", "FREQ=MONTHLY;BYMONTHDAY=1,15", "FREQ=MONTHLY;BYMONTHDAY=-2", "FREQ=MONTHLY;BYMONTHDAY=31",
	"FREQ=MONTHLY;BYMONTHDAY=29,30,31", "FREQ=MONTHLY;BYDAY=-1FR", "FREQ=MONTHLY;BYDAY=2MO", "FREQ=MONTHLY;BYDAY=MO",
	"FREQ=MONTHLY;BYDAY=FR;BYSETPOS=-1", "FREQ=MONTHLY;BYDAY=MO,TU,WE,TH,FR;BYSETPOS=-1", "FREQ=MONTHLY;BYMONTH=1,3,5,7",
	"FREQ=MONTHLY;BYMONTH=2", "FREQ=MONTHLY;BYMONTH=1,3;BYSETPOS=1", "FREQ=MONTHLY;INTERVAL=2;BYMONTHDAY=15",
	"FREQ=MONTHLY;UNTIL=20301231", "FREQ=MONTHLY;WKST=SU", "FREQ=MONTHLY;BYMONTHDAY=-1;BYMONTH=2",
	"FREQ=YEARLY;BYMONTH=3", "FREQ=YEARLY;BYMONTH=2", "FREQ=YEARLY;BYMONTH=2;BYMONTHDAY=28", "FREQ=YEARLY;BYMONTH=2;BYMONTHDAY=-1",
	"FREQ=YEARLY;BYMONTH=2;BYMONTHDAY=29", "FREQ=YEARLY;BYMONTHDAY=29", "FREQ=YEARLY;BYDAY=-1MO;BYMONTH=5", "FREQ=YEARLY;BYDAY=1MO",
	"FREQ=YEARLY;INTERVAL=4;BYMONTH=3", "FREQ=YEARLY;UNTIL=20501231", "FREQ=YEARLY;BYMONTH=1,3",
}

// skipDues are due dates on the 28th to the 31st and on 29 February.
var skipDues = []string{"2027-01-28", "2027-01-29", "2027-01-30", "2027-01-31", "2027-03-31", "2027-04-30", "2027-08-31",
	"2027-12-31", "2028-01-31", "2028-02-29", "2096-02-29", "2027-01-15"}

// serverDates is the first n dates the server gives the task due on due
// with rule, each completed in turn on schedule: rules.NextOnSchedule,
// from each date to the next.
func serverDates(t *testing.T, rule string, due time.Time, n int) []time.Time {
	t.Helper()
	var out []time.Time
	for at := due; len(out) < n; {
		next, ok, err := rules.NextOnSchedule(rule, at)
		require.NoError(t, err, rule)
		if !ok {
			break
		}
		out = append(out, next)
		at = next
	}
	return out
}

var (
	warnedDay  = regexp.MustCompile(`^warning: this task repeats on the (\d+)(?:st|nd|rd|th), `)
	warnedLeap = regexp.MustCompile(`^warning: this task repeats on 29 February, `)
)

// TestSkipWarningNamesTheServersDay: a warning says the task repeats on
// a day (the 31st, 29 February), and the server's dates are all on that
// day, for every rule the server accepts.
func TestSkipWarningNamesTheServersDay(t *testing.T) {
	warned := 0
	for _, rule := range skipRules {
		require.NoError(t, rules.ValidateRule(rule))
		for _, d := range skipDues {
			due, err := wire.ParseDate(d)
			require.NoError(t, err)
			w := dates.SkipWarning(rule, due)
			if w == "" {
				continue
			}
			warned++
			got := serverDates(t, rule, due.Time(), 24)
			require.NotEmpty(t, got, "%s due %s is warned of, but the server gives it no next date", rule, d)
			var on func(time.Time) bool
			switch {
			case warnedDay.MatchString(w):
				day, err := strconv.Atoi(warnedDay.FindStringSubmatch(w)[1])
				require.NoError(t, err)
				on = func(g time.Time) bool { return g.Day() == day }
			case warnedLeap.MatchString(w):
				on = func(g time.Time) bool { return g.Month() == time.February && g.Day() == 29 }
			default:
				t.Errorf("%s due %s: a warning this test cannot read: %q", rule, d, w)
				continue
			}
			for _, g := range got {
				if !on(g) {
					t.Errorf("%s due %s: %q, but the server gives %s", rule, d, w, g.Format(time.DateOnly))
					break
				}
			}
		}
	}
	assert.Greater(t, warned, 10)
}
