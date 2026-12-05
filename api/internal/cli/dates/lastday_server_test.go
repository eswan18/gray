package dates_test

import (
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/dates"
	"github.com/eswan18/gray/api/internal/rules"
	"github.com/eswan18/gray/api/wire"
)

// TestLastDayEveryNMonthsIsTheServers: the rule a monthly warning with an
// interval suggests (FREQ=MONTHLY;INTERVAL=n;BYMONTHDAY=-1), which the web
// app's editor offers as "Every n months" on the last day of the month, is
// one the server accepts, is put into words as "every n months on the last
// day", and the server's dates for it are the last days of the months the
// plain rule lands on: due's own month while due is before its last day,
// then every n months on.
func TestLastDayEveryNMonthsIsTheServers(t *testing.T) {
	checked := 0
	for _, n := range []int{2, 3, 4, 5, 6, 7, 11, 12, 13, 24, 48, 100, 1000} {
		rule := "FREQ=MONTHLY;INTERVAL=" + strconv.Itoa(n) + ";BYMONTHDAY=-1"
		require.NoError(t, rules.ValidateRule(rule))
		for _, d := range []string{"2026-11-29", "2027-01-15", "2027-01-31", "2027-02-28", "2028-02-28", "2028-02-29",
			"2027-04-30", "2099-12-31", "2100-01-31", "1900-01-01"} {
			due, err := wire.ParseDate(d)
			require.NoError(t, err)
			words, ok := dates.Describe(rule, due)
			require.True(t, ok, rule)
			assert.Equal(t, "every "+strconv.Itoa(n)+" months on the last day", words)
			assert.Empty(t, dates.SkipWarning(rule, due), "%s due %s", rule, d)

			got := serverDates(t, rule, due.Time(), 12)
			// The months the plain rule lands on, from due's: its own while
			// due is before the month's last day.
			k := n
			if lastOf(due.Time().Year(), due.Time().Month()).After(due.Time()) {
				k = 0
			}
			var want []time.Time
			for ; len(want) < 12; k += n {
				month := time.Date(due.Year(), due.Month()+time.Month(k), 1, 0, 0, 0, 0, time.UTC)
				last := lastOf(month.Year(), month.Month())
				if last.After(dates.LastDate.Time()) {
					break
				}
				want = append(want, last)
			}
			assert.Equal(t, want, got, "%s due %s", rule, d)
			checked++
		}
	}
	assert.Greater(t, checked, 100)
}

// lastOf is the last day of month in year.
func lastOf(year int, month time.Month) time.Time {
	return time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC)
}
