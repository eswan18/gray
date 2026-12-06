package cli

import (
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/dates"
	"github.com/eswan18/gray/api/internal/cli/fakeapi"
	"github.com/eswan18/gray/api/internal/rules"
	"github.com/eswan18/gray/api/wire"
)

// gray show never describes a repeat rule in words that contradict what
// the server will do with it: for a few hundred rules the server accepts
// (its own validator is the filter), on due dates that include the 29th to
// the 31st and 29 February, the "Repeats" line's words, read by an oracle
// of this test's own, give the same first three dates after the due date as
// the server's rules.NextOnSchedule. A rule shown as it is makes no claim.
func TestShowDescribesWhatTheServerDoes(t *testing.T) {
	var ruleSet []string
	for _, f := range []string{"DAILY", "WEEKLY", "MONTHLY", "YEARLY"} {
		for _, n := range []int{1, 2, 3, 5, 12} {
			r := "FREQ=" + f
			if n > 1 {
				r += ";INTERVAL=" + strconv.Itoa(n)
			}
			ruleSet = append(ruleSet, r)
		}
	}
	for _, preset := range []string{"weekday", "mon,wed,fri", "sat", "tue,sun", "month-end", "3m", "6m", "2y"} {
		r, _, err := dates.Every(preset)
		require.NoError(t, err)
		ruleSet = append(ruleSet, r)
	}
	ruleSet = append(ruleSet, "FREQ=WEEKLY;INTERVAL=2;BYDAY=MO,TH", "FREQ=MONTHLY;INTERVAL=2;BYMONTHDAY=-1",
		"FREQ=MONTHLY;BYDAY=FR;BYSETPOS=-1", "FREQ=MONTHLY;BYMONTHDAY=15")
	dues := []string{"2027-01-01", "2027-01-15", "2027-01-28", "2027-01-29", "2027-01-30", "2027-01-31", "2027-03-31",
		"2027-04-30", "2027-08-31", "2027-02-28", "2028-02-28", "2028-02-29", "2096-02-29", "2027-12-31", "2028-11-30"}

	s := newAPIEnv(t)
	checked := 0
	for _, rule := range ruleSet {
		if rules.ValidateRule(rule) != nil {
			continue
		}
		for _, d := range dues {
			due := mustDate(t, d)
			server := serverNext(t, rule, due, 3)
			task := fakeapi.Task(fakeapi.Due(d), fakeapi.Repeating(rule, "schedule"))
			s.fake.Reply(http.MethodGet, pathTasks+"/a3f9", fakeapi.OK(task))
			s.fake.Reply(http.MethodGet, pathTasks+"/a3f9c2e0000040008000000000000001/record", fakeapi.OK(fakeapi.Record()))
			s.replyMe()
			r := s.run("show", "a3f9")
			require.Equal(t, ExitOK, r.code, r.stderr)
			m := repeatsLine.FindStringSubmatch(r.stdout)
			require.NotNil(t, m, r.stdout)
			words := m[1]
			if words == rule {
				continue // shown as it is: no claim
			}
			said, ok := oracle(words, due, len(server))
			require.True(t, ok, "the test's oracle cannot read %q (%s due %s)", words, rule, d)
			require.Equal(t, server, said, "%s due %s is shown as %q, which the server's dates contradict", rule, d, words)
			checked++
		}
	}
	require.Greater(t, checked, 300)
}

var repeatsLine = regexp.MustCompile(`(?m)^  Repeats   (.*?) \(schedule\)$`)

// serverNext is the first n occurrences after due, by the server.
func serverNext(t *testing.T, rule string, due wire.Date, n int) []string {
	t.Helper()
	var out []string
	at := due.Time()
	for range n {
		next, ok, err := rules.NextOnSchedule(rule, at)
		require.NoError(t, err, rule)
		if !ok {
			break
		}
		out = append(out, next.Format(time.DateOnly))
		at = next
	}
	return out
}

var (
	everyN     = regexp.MustCompile(`^every (?:(\d+) )?(day|week|month|year)s?$`)
	onDays     = regexp.MustCompile(`^every (?:(\d+) weeks|week) on (.+)$`)
	onTheDay   = regexp.MustCompile(`^every (?:(\d+) months|month) on the (\d+)(?:st|nd|rd|th) \(months without a (\d+)(?:st|nd|rd|th) are skipped\)$`)
	lastDay    = regexp.MustCompile(`^every (?:(\d+) months on the last day|month on its last day)$`)
	leapOnly   = regexp.MustCompile(`^every 29 February \(leap years only\)$`)
	leapEveryN = regexp.MustCompile(`^every (\d+) years on 29 February \(years without a 29 February are skipped\)$`)
	dayNames   = map[string]time.Weekday{"Mon": time.Monday, "Tue": time.Tuesday, "Wed": time.Wednesday,
		"Thu": time.Thursday, "Fri": time.Friday, "Sat": time.Saturday, "Sun": time.Sunday}
)

// oracle reads words as a person would and gives the first n dates after
// due that they say, by plain date arithmetic of its own: ok is false for
// words it does not know.
func oracle(words string, due wire.Date, n int) ([]string, bool) {
	start := due.Time()
	interval := func(s string) int {
		if s == "" {
			return 1
		}
		v, _ := strconv.Atoi(s)
		return v
	}
	var match func(d time.Time) bool
	switch {
	case words == "every weekday":
		match = func(d time.Time) bool { return d.Weekday() != time.Saturday && d.Weekday() != time.Sunday }
	case everyN.MatchString(words):
		m := everyN.FindStringSubmatch(words)
		k := interval(m[1])
		switch m[2] {
		case "day":
			match = func(d time.Time) bool { return int(d.Sub(start).Hours()/24)%k == 0 }
		case "week":
			match = func(d time.Time) bool { return int(d.Sub(start).Hours()/24)%(7*k) == 0 }
		default:
			// "every month" and "every year" say one date in each: a person
			// reads the 31st as the month's last day where it has none.
			months := k
			if m[2] == "year" {
				months = 12 * k
			}
			var out []string
			for i := 1; len(out) < n; i++ {
				first := time.Date(start.Year(), start.Month()+time.Month(i*months), 1, 0, 0, 0, 0, time.UTC)
				last := first.AddDate(0, 1, -1).Day()
				out = append(out, time.Date(first.Year(), first.Month(), min(start.Day(), last), 0, 0, 0, 0, time.UTC).
					Format(time.DateOnly))
			}
			return out, true
		}
	case onDays.MatchString(words):
		m := onDays.FindStringSubmatch(words)
		k := interval(m[1])
		set := map[time.Weekday]bool{}
		for _, name := range strings.FieldsFunc(m[2], func(r rune) bool { return r == ',' || r == ' ' }) {
			if name == "and" {
				continue
			}
			wd, ok := dayNames[name]
			if !ok {
				return nil, false
			}
			set[wd] = true
		}
		monday := start.AddDate(0, 0, -((int(start.Weekday()) + 6) % 7))
		match = func(d time.Time) bool {
			return set[d.Weekday()] && int(d.Sub(monday).Hours()/24)/7%k == 0
		}
	case onTheDay.MatchString(words):
		m := onTheDay.FindStringSubmatch(words)
		k, day := interval(m[1]), interval(m[2])
		if day != start.Day() || m[3] != m[2] {
			return nil, false
		}
		match = func(d time.Time) bool {
			months := (d.Year()-start.Year())*12 + int(d.Month()-start.Month())
			return d.Day() == day && months%k == 0
		}
	case lastDay.MatchString(words):
		k := interval(lastDay.FindStringSubmatch(words)[1])
		match = func(d time.Time) bool {
			months := (d.Year()-start.Year())*12 + int(d.Month()-start.Month())
			return d.AddDate(0, 0, 1).Day() == 1 && months%k == 0
		}
	case leapOnly.MatchString(words), leapEveryN.MatchString(words):
		k := 1
		if m := leapEveryN.FindStringSubmatch(words); m != nil {
			k = interval(m[1])
		}
		match = func(d time.Time) bool {
			return d.Month() == time.February && d.Day() == 29 && (d.Year()-start.Year())%k == 0
		}
	default:
		return nil, false
	}
	var out []string
	last := time.Date(2200, 12, 31, 0, 0, 0, 0, time.UTC)
	for d := start.AddDate(0, 0, 1); len(out) < n && !d.After(last); d = d.AddDate(0, 0, 1) {
		if match(d) {
			out = append(out, d.Format(time.DateOnly))
		}
	}
	return out, true
}

func TestOracleReadsWhatItShould(t *testing.T) {
	due := mustDate(t, "2027-01-31")
	got, ok := oracle("every month on the 31st (months without a 31st are skipped)", due, 3)
	require.True(t, ok)
	require.Equal(t, []string{"2027-03-31", "2027-05-31", "2027-07-31"}, got)
	got, ok = oracle("every 29 February (leap years only)", mustDate(t, "2028-02-29"), 2)
	require.True(t, ok)
	require.Equal(t, []string{"2032-02-29", "2036-02-29"}, got)
	got, ok = oracle("every month", due, 3)
	require.True(t, ok)
	require.Equal(t, []string{"2027-02-28", "2027-03-31", "2027-04-30"}, got, "one date in every month")
	got, ok = oracle("every 2 weeks on Mon and Thu", mustDate(t, "2027-01-06"), 3) // a Wednesday
	require.True(t, ok)
	require.Equal(t, []string{"2027-01-07", "2027-01-18", "2027-01-21"}, got, fmt.Sprint(got))
}
