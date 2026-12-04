package dates_test

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/dates"
	"github.com/eswan18/gray/api/internal/rules"
	"github.com/eswan18/gray/api/wire"
)

// The server's own rule validator decides which rules a task may have
// (internal/rules, which is pure Go: no cgo, no database). The CLI's binary
// may not import it; its tests may. Every rule a preset makes must be one
// the server accepts, and the CLI's bounds must be the server's.

var weekdayNames = [][2]string{{"mon", "monday"}, {"tue", "tuesday"}, {"wed", "wednesday"}, {"thu", "thursday"},
	{"fri", "friday"}, {"sat", "saturday"}, {"sun", "sunday"}}

// presetInputs is a broad table of presets: every word, every interval of
// every unit with and without leading zeros, and every set of weekdays in
// a shuffled order, with mixed names and case.
func presetInputs() []string {
	in := []string{"day", "week", "month", "year", "weekday", "month-end", "DAY", "Month-End", "WeekDay"}
	for n := 1; n <= 1000; n++ {
		for _, u := range "dwmyDWMY" {
			in = append(in, fmt.Sprintf("%d%c", n, u))
		}
	}
	for _, n := range []int{1, 7, 42, 999, 1000} {
		in = append(in, fmt.Sprintf("%04dd", n)) // at most four digits, leading zeros allowed
	}
	for _, n := range []int{1, 7, 42, 999} {
		in = append(in, fmt.Sprintf("0%dw", n))
	}
	r := rand.New(rand.NewPCG(7, 1))
	for set := 1; set < 1<<7; set++ {
		var names []string
		for i, n := range weekdayNames {
			if set&(1<<i) != 0 {
				name := n[r.IntN(2)]
				if r.IntN(3) == 0 {
					name = strings.ToUpper(name)
				}
				names = append(names, name)
			}
		}
		r.Shuffle(len(names), func(i, j int) { names[i], names[j] = names[j], names[i] })
		if r.IntN(4) == 0 {
			names = append(names, names[0]) // a repeat counts once
		}
		in = append(in, strings.Join(names, ","))
	}
	return in
}

func TestEveryAgreesWithTheServer(t *testing.T) {
	inputs := presetInputs()
	require.Greater(t, len(inputs), 8000)
	for _, in := range inputs {
		rule, none, err := dates.Every(in)
		require.NoError(t, err, "%q", in)
		require.False(t, none)
		assert.NoError(t, rules.ValidateRule(rule), "the server refuses %q's rule %q", in, rule)
		assert.NotRegexp(t, `INTERVAL=1(;|$)`, rule, "%q: INTERVAL=1 is left out", in)
	}
}

// TestTheCLIsBoundsAreTheServers: the largest interval and lead the CLI
// takes are the largest the server takes.
func TestTheCLIsBoundsAreTheServers(t *testing.T) {
	assert.NoError(t, rules.ValidateRule("FREQ=DAILY;INTERVAL=1000"))
	assert.Error(t, rules.ValidateRule("FREQ=DAILY;INTERVAL=1001"))
	_, _, err := dates.Every("1000d")
	assert.NoError(t, err)
	_, _, err = dates.Every("1001d")
	assert.Error(t, err)

	lead := func(days int) rules.FieldErrors {
		due := mustTime(t)
		rule, mode := "FREQ=DAILY", "schedule"
		return rules.ValidateTaskFields(rules.TaskFields{Title: "x", Priority: 4, DueDate: &due, RRule: &rule,
			RepeatMode: &mode, OverdueMode: "stay", ReadyLeadDays: &days})
	}
	assert.Empty(t, lead(3660))
	assert.NotEmpty(t, lead(3661)["ready_lead_days"])
	days, _, err := dates.Lead("3660d")
	assert.NoError(t, err)
	assert.Equal(t, 3660, days)
	_, _, err = dates.Lead("3661d")
	assert.Error(t, err)

	// The last date a task may have is the CLI's and the server's: a preset
	// that would first repeat after it is refused (EveryRecurs).
	dueOn := func(s string) rules.FieldErrors {
		d, err := time.Parse(time.DateOnly, s)
		require.NoError(t, err)
		return rules.ValidateTaskFields(rules.TaskFields{Title: "x", Priority: 4, DueDate: &d, OverdueMode: "stay"})
	}
	assert.Empty(t, dueOn(dates.LastDate.String()))
	assert.NotEmpty(t, dueOn(dates.LastDate.Time().AddDate(0, 0, 1).Format(time.DateOnly))["due_date"])
	// And the first, before which a lead is not turned into a ready date
	// (gray edit --every none, ReadyOn).
	assert.Empty(t, dueOn(dates.FirstDate.String()))
	assert.NotEmpty(t, dueOn(dates.FirstDate.Time().AddDate(0, 0, -1).Format(time.DateOnly))["due_date"])
}

// FuzzEveryAgainstTheServer: whatever the input, a rule Every gives is one
// the server accepts.
func FuzzEveryAgainstTheServer(f *testing.F) {
	for _, in := range presetInputs()[:200] {
		f.Add(in)
	}
	f.Add("mon,tue,wed,thu,fri,sat,sun,mon")
	f.Fuzz(func(t *testing.T, in string) {
		rule, none, err := dates.Every(in)
		if err != nil || none {
			return
		}
		if verr := rules.ValidateRule(rule); verr != nil {
			t.Fatalf("Every(%q) = %q, which the server refuses: %v", in, rule, verr)
		}
	})
}

func mustTime(t *testing.T) time.Time {
	t.Helper()
	return time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
}

// EveryRecurs refuses a preset exactly when the server finds no occurrence
// after the due date by 2200-12-31: months and years without the due
// date's day skipped, as the server skips them, and weekdays counted to the
// day. Due dates near the bound, on the 28th to the 31st and on 29
// February, for presets of every unit.
func TestEveryRecursAgreesWithTheServer(t *testing.T) {
	presets := []string{"day", "2d", "week", "2w", "month", "2m", "3m", "6m", "12m", "year", "2y", "4y", "weekday", "mon",
		"sat", "mon,wed", "fri,sun", "month-end", "100m", "1000d", "174y", "175y"}
	var dues []time.Time
	for _, d := range []string{"2200-12-31", "2200-12-30", "2200-12-29", "2200-12-25", "2200-11-30", "2200-10-31",
		"2200-08-31", "2200-02-28", "2196-02-29", "2192-02-29", "2199-12-31", "2026-12-25", "2025-12-31", "2028-02-29",
		"2026-01-31", "2120-01-01"} {
		due, err := time.Parse(time.DateOnly, d)
		require.NoError(t, err)
		dues = append(dues, due)
	}
	for day := 1; day <= 40; day++ {
		dues = append(dues, time.Date(2200, 11, 20, 0, 0, 0, 0, time.UTC).AddDate(0, 0, day))
	}
	checked := 0
	for _, preset := range presets {
		rule, _, err := dates.Every(preset)
		require.NoError(t, err)
		for _, due := range dues {
			if due.After(time.Date(2200, 12, 31, 0, 0, 0, 0, time.UTC)) {
				continue
			}
			_, ok, err := rules.NextOnSchedule(rule, due)
			require.NoError(t, err)
			d, err := wire.ParseDate(due.Format(time.DateOnly))
			require.NoError(t, err)
			got := dates.EveryRecurs(preset, d)
			assert.Equal(t, ok, got == nil, "%s (%s) due %s: the server finds a next date: %v; gray: %v",
				preset, rule, due.Format(time.DateOnly), ok, got)
			checked++
		}
	}
	assert.Greater(t, checked, 1000)
}
