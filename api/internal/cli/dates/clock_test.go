package dates

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"math/rand/v2"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
	_ "time/tzdata" // the tests load zones whatever the machine has; the binary does not embed them

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/wire"
)

// "Today" is the account's date, which GET /me gives (wire.User.Today):
// the server's clock read in the account's zone. The CLI never computes
// it. These tests check that what Parse makes of it depends on nothing
// else: not the machine's zone, not the instant, not the locale.

// machineZones are zones to give time.Local: the extremes, half and
// quarter hours, and zones whose clocks skip or repeat a midnight.
func machineZones(t *testing.T) []*time.Location {
	t.Helper()
	zones := []*time.Location{time.UTC, time.FixedZone("+14", 14*3600), time.FixedZone("-12", -12*3600),
		time.FixedZone("+05:45", 5*3600+45*60)}
	for _, name := range []string{"America/Sao_Paulo", "America/Santiago", "Asia/Beirut", "America/Havana",
		"Pacific/Apia", "Australia/Lord_Howe", "America/St_Johns", "Europe/London", "America/New_York",
		"Pacific/Chatham", "Australia/Eucla"} {
		zones = append(zones, zone(t, name))
	}
	return zones
}

func zone(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	require.NoError(t, err, name)
	return loc
}

// withLocal runs f with time.Local set to loc, and restores it.
func withLocal(loc *time.Location, f func()) {
	was := time.Local
	time.Local = loc
	defer func() { time.Local = was }()
	f()
}

// TestResultsIgnoreTheMachinesZone runs TestParse's table with time.Local
// set to each machine zone, and LANG and LC_ALL set to Turkish, whose
// case rules differ for i: every row gives the same date. Not parallel.
func TestResultsIgnoreTheMachinesZone(t *testing.T) {
	t.Setenv("LANG", "tr_TR.UTF-8")
	t.Setenv("LC_ALL", "tr_TR.UTF-8")
	t.Setenv("TZ", "Pacific/Kiritimati")
	for _, loc := range machineZones(t) {
		withLocal(loc, func() {
			for _, tt := range parseRows {
				today := planToday
				if tt.today != "" {
					today = mustDate(tt.today)
				}
				d, none, err := Parse(tt.input, today)
				require.NoError(t, err, "%s: %q", loc, tt.input)
				if tt.want == "none" {
					assert.True(t, none)
				} else {
					assert.Equal(t, tt.want, d.String(), "machine zone %s: %q on %s", loc, tt.input, today)
				}
			}
			for _, tt := range everyRows {
				rule, _, err := Every(tt.input)
				require.NoError(t, err)
				assert.Equal(t, tt.rule, rule)
			}
		})
	}
}

// civil is a date in the independent calendar the tests check against:
// days since 1970-01-01, by Howard Hinnant's days_from_civil, with no use
// of package time.
type civil struct{ y, m, d int }

func (c civil) String() string { return fmt.Sprintf("%04d-%02d-%02d", c.y, c.m, c.d) }

func leap(y int) bool { return y%4 == 0 && (y%100 != 0 || y%400 == 0) }

func monthDays(y, m int) int {
	switch m {
	case 2:
		if leap(y) {
			return 29
		}
		return 28
	case 4, 6, 9, 11:
		return 30
	}
	return 31
}

func daysFromCivil(c civil) int {
	y, m, d := c.y, c.m, c.d
	if m <= 2 {
		y--
	}
	era := y / 400
	if y < 0 && y%400 != 0 {
		era--
	}
	yoe := y - era*400
	mp := (m + 9) % 12
	doy := (153*mp+2)/5 + d - 1
	doe := yoe*365 + yoe/4 - yoe/100 + doy
	return era*146097 + doe - 719468
}

func civilFromDays(z int) civil {
	z += 719468
	era := z / 146097
	if z < 0 && z%146097 != 0 {
		era--
	}
	doe := z - era*146097
	yoe := (doe - doe/1460 + doe/36524 - doe/146096) / 365
	y := yoe + era*400
	doy := doe - (365*yoe + yoe/4 - yoe/100)
	mp := (5*doy + 2) / 153
	d := doy - (153*mp+2)/5 + 1
	m := mp + 3
	if m > 12 {
		m -= 12
	}
	if m <= 2 {
		y++
	}
	return civil{y, m, d}
}

func toCivil(d wire.Date) civil { return civil{d.Year(), int(d.Month()), d.Day()} }

// oracle is what input means on today, computed in the independent
// calendar, or "" when it has no answer there.
func oracle(input string, today civil) string {
	n := daysFromCivil(today)
	weekday := ((n % 7) + 7 + 4) % 7 // 0 is Sunday; 1970-01-01 was a Thursday
	names := map[string]int{"sun": 0, "mon": 1, "tue": 2, "wed": 3, "thu": 4, "fri": 5, "sat": 6}
	if m, d, ok := oracleMonthDay(input); ok {
		input = fmt.Sprintf("%02d-%02d", m, d)
	}
	switch {
	case input == "today" || input == "tod":
		return today.String()
	case input == "tomorrow" || input == "tom":
		return civilFromDays(n + 1).String()
	case input == "yesterday":
		return civilFromDays(n - 1).String()
	case len(input) == 3 && names[input] >= 0 && strings.Contains("sunmontuewedthufrisat", input):
		delta := (names[input] - weekday + 7) % 7
		if delta == 0 {
			delta = 7
		}
		return civilFromDays(n + delta).String()
	case strings.HasPrefix(input, "+"):
		k, _ := strconv.Atoi(input[1 : len(input)-1])
		switch input[len(input)-1] {
		case 'd':
			return civilFromDays(n + k).String()
		case 'w':
			return civilFromDays(n + 7*k).String()
		case 'm', 'y':
			months := k
			if input[len(input)-1] == 'y' {
				months = 12 * k
			}
			total := today.y*12 + today.m - 1 + months
			y, m := total/12, total%12+1
			return civil{y, m, min(today.d, monthDays(y, m))}.String()
		}
	case len(input) == 5 && input[2] == '-':
		m, _ := strconv.Atoi(input[:2])
		d, _ := strconv.Atoi(input[3:])
		for y := today.y; y <= today.y+8; y++ {
			if d <= monthDays(y, m) && daysFromCivil(civil{y, m, d}) >= n {
				return civil{y, m, d}.String()
			}
		}
	}
	return ""
}

// oracleMonths are the month names, three letters, in order.
var oracleMonths = []string{"jan", "feb", "mar", "apr", "may", "jun", "jul", "aug", "sep", "oct", "nov", "dec"}

// oracleMonthDay reads the typed month-and-day forms without a year (apr
// 15, 15 apr, 4/15) as a month and a day, which mean what MM-DD means.
func oracleMonthDay(input string) (m, d int, ok bool) {
	if a, b, found := strings.Cut(input, "/"); found {
		m, err1 := strconv.Atoi(a)
		d, err2 := strconv.Atoi(b)
		return m, d, err1 == nil && err2 == nil
	}
	a, b, found := strings.Cut(input, " ")
	if !found {
		return 0, 0, false
	}
	if _, err := strconv.Atoi(a); err == nil {
		a, b = b, a
	}
	for i, name := range oracleMonths {
		if name == a {
			d, err := strconv.Atoi(b)
			return i + 1, d, err == nil
		}
	}
	return 0, 0, false
}

// relativeInputs are the shortcuts the day-boundary tests try.
var relativeInputs = []string{"today", "tomorrow", "yesterday", "mon", "tue", "wed", "thu", "fri", "sat", "sun",
	"+1d", "+6d", "+1w", "+1m", "+13m", "+1y", "+4y", "02-29", "12-31", "01-01", "03-01", "tod", "tom", "feb 29",
	"29 feb", "2/29", "dec 31", "1/1", "jan 1", "mar 1", "12/31"}

// TestTodayAtTheDayBoundaries: for accounts in zones from UTC−12 to UTC+14,
// on half- and quarter-hour offsets and across DST changes both ways
// (Sao Paulo's midnight that did not exist, days of 23 and 25 hours, and
// Samoa's day that never happened), the instants a second before and at
// each local midnight make the account's today as the server reads it
// (the instant in the account's zone). Every shortcut on that today is
// the independent calendar's answer, with the machine's zone set to put
// "today" on another date.
func TestTodayAtTheDayBoundaries(t *testing.T) {
	accounts := []string{"Etc/GMT+12", "Pacific/Kiritimati", "Asia/Kolkata", "Asia/Kathmandu", "Australia/Eucla",
		"Pacific/Chatham", "America/St_Johns", "Australia/Lord_Howe", "America/Sao_Paulo", "America/Santiago",
		"Asia/Beirut", "America/Havana", "America/New_York", "Europe/London", "Pacific/Apia", "UTC"}
	days := []string{"2026-12-01", "2026-12-31", "2027-01-01", "2028-02-28", "2028-02-29", "2028-03-01",
		"2026-02-28", "2026-03-01", "2026-03-08", "2026-03-29", "2026-10-25", "2026-11-01", "2018-11-04",
		"2019-02-16", "2019-02-17", "2011-12-29", "2011-12-31", "2026-04-05", "2026-10-04", "2026-09-06"}
	machines := map[bool]*time.Location{true: time.FixedZone("-12", -12*3600), false: time.FixedZone("+14", 14*3600)}
	differ := 0
	for _, name := range accounts {
		account := zone(t, name)
		for _, day := range days {
			d := mustDate(day)
			// time.Date moves a local midnight that does not exist forward
			// to the first instant of the day.
			midnight := time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, account)
			for _, instant := range []time.Time{midnight.Add(-time.Second), midnight} {
				// What GET /me's today would be: the server's clock in the
				// account's zone.
				y, m, dd := instant.In(account).Date()
				today, err := wire.NewDate(y, m, dd)
				require.NoError(t, err)
				// A machine at the other end of the world.
				machine := machines[instant.In(account).Hour() < 12 && account.String() != "Etc/GMT+12"]
				my, mm, md := instant.In(machine).Date()
				if my != y || mm != m || md != dd {
					differ++
				}
				withLocal(machine, func() {
					for _, in := range relativeInputs {
						want := oracle(in, toCivil(today))
						got, _, err := Parse(in, today)
						require.NoError(t, err, "%s at %s: %q", name, instant.In(account), in)
						assert.Equal(t, want, got.String(), "%s at %s (today %s, the machine's %04d-%02d-%02d): %q",
							name, instant.In(account), today, my, mm, md, in)
					}
				})
			}
		}
	}
	assert.Greater(t, differ, 100, "the machine's date differs from the account's in most cases tried")
}

// TestAgainstAnIndependentCalendar compares every shortcut, on many
// pseudo-random todays from 1900 to 2200 and N up to 9999, with the
// independent calendar. The seed is fixed.
func TestAgainstAnIndependentCalendar(t *testing.T) {
	r := rand.New(rand.NewPCG(2026, 12))
	start, end := daysFromCivil(civil{1900, 1, 1}), daysFromCivil(civil{2200, 12, 31})
	for range 20000 {
		c := civilFromDays(start + r.IntN(end-start+1))
		today, err := wire.NewDate(c.y, time.Month(c.m), c.d)
		require.NoError(t, err)
		var in string
		switch r.IntN(5) {
		case 0:
			in = relativeInputs[r.IntN(len(relativeInputs))]
		case 1:
			in = fmt.Sprintf("+%d%c", r.IntN(10000), "dwmy"[r.IntN(4)])
		case 2:
			in = fmt.Sprintf("+%d%c", r.IntN(40), "dwmy"[r.IntN(4)])
		case 3:
			m := 1 + r.IntN(12)
			d := 1 + r.IntN(monthDays(2000, m))
			in = [3]string{fmt.Sprintf("%s %d", oracleMonths[m-1], d), fmt.Sprintf("%d %s", d, oracleMonths[m-1]),
				fmt.Sprintf("%d/%d", m, d)}[r.IntN(3)]
		default:
			m := 1 + r.IntN(12)
			in = fmt.Sprintf("%02d-%02d", m, 1+r.IntN(monthDays(2000, m)))
		}
		want := oracle(in, c)
		got, _, err := Parse(in, today)
		if len(want) != len("2006-01-02") {
			// No answer, or past 9999: refused, as
			// TestParseRefusesResultsPastTheCalendar checks.
			require.Error(t, err, "%q on %s", in, today)
			continue
		}
		require.NoError(t, err, "%q on %s", in, today)
		require.Equal(t, want, got.String(), "%q on %s", in, today)
	}
}

// TestDatesReadsNoClock: the package is pure. Its non-test files read no
// clock and no zone of the machine's, and import nothing but these.
func TestDatesReadsNoClock(t *testing.T) {
	banned := map[string]bool{"time.Now": true, "time.Local": true, "time.Since": true, "time.Until": true,
		"time.LoadLocation": true, "time.Sleep": true}
	allowed := map[string]bool{"errors": true, "fmt": true, "strconv": true, "strings": true, "time": true,
		"unicode": true, "github.com/eswan18/gray/api/wire": true}
	files, err := filepath.Glob("*.go")
	require.NoError(t, err)
	fset := token.NewFileSet()
	checked := 0
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		require.NoError(t, err)
		checked++
		for _, imp := range f.Imports {
			path, _ := strconv.Unquote(imp.Path.Value)
			assert.True(t, allowed[path], "%s imports %s", name, path)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if sel, ok := n.(*ast.SelectorExpr); ok {
				if id, ok := sel.X.(*ast.Ident); ok && banned[id.Name+"."+sel.Sel.Name] {
					t.Errorf("%s: %s.%s", fset.Position(sel.Pos()), id.Name, sel.Sel.Name)
				}
			}
			return true
		})
	}
	assert.GreaterOrEqual(t, checked, 5)
}

// TestLongInputIsQuick: a megabyte of input is refused at once by each
// parser, without reading it all.
func TestLongInputIsQuick(t *testing.T) {
	for _, s := range []string{strings.Repeat("+", 1<<20), strings.Repeat("mon,", 1<<18), strings.Repeat(" ", 1<<20) + "today",
		"+" + strings.Repeat("9", 1<<20) + "d", strings.Repeat("\u00e9", 1<<19)} {
		_, _, err := Parse(s, planToday)
		assert.Error(t, err)
		_, _, err = Every(s)
		assert.Error(t, err)
		_, _, err = Lead(s)
		assert.Error(t, err)
		_, _, err = At(s)
		assert.Error(t, err)
	}
}
