package dates

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// everyRows are TestEvery's: an --every preset and the rule it sends.
var everyRows = []struct{ input, rule string }{
	{"day", "FREQ=DAILY"},
	{"week", "FREQ=WEEKLY"},
	{"month", "FREQ=MONTHLY"},
	{"year", "FREQ=YEARLY"},
	{"Day", "FREQ=DAILY"},
	{"1d", "FREQ=DAILY"}, // no INTERVAL=1
	{"1w", "FREQ=WEEKLY"},
	{"1m", "FREQ=MONTHLY"},
	{"1y", "FREQ=YEARLY"},
	{"01d", "FREQ=DAILY"},
	{"3d", "FREQ=DAILY;INTERVAL=3"},
	{"2w", "FREQ=WEEKLY;INTERVAL=2"},
	{"6m", "FREQ=MONTHLY;INTERVAL=6"},
	{"6M", "FREQ=MONTHLY;INTERVAL=6"},
	{"2y", "FREQ=YEARLY;INTERVAL=2"},
	{"999d", "FREQ=DAILY;INTERVAL=999"},
	{"1000d", "FREQ=DAILY;INTERVAL=1000"}, // the server's largest INTERVAL
	{"1000y", "FREQ=YEARLY;INTERVAL=1000"},
	{"weekday", "FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR"},
	{"Weekday", "FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR"},
	{"mon,wed,fri", "FREQ=WEEKLY;BYDAY=MO,WE,FR"},
	{"fri,mon", "FREQ=WEEKLY;BYDAY=MO,FR"},
	{"Monday,FRIDAY", "FREQ=WEEKLY;BYDAY=MO,FR"},
	{"fri", "FREQ=WEEKLY;BYDAY=FR"},
	{"sunday", "FREQ=WEEKLY;BYDAY=SU"},
	{"mon,mon", "FREQ=WEEKLY;BYDAY=MO"},
	{"sun,sat,fri,thu,wed,tue,mon", "FREQ=DAILY"}, // every day of the week is every day (review M5)
	{"mon,tue,wed,thu,fri,sat,sun,mon", "FREQ=DAILY"},
	{"month-end", "FREQ=MONTHLY;BYMONTHDAY=-1"},
	{"Month-End", "FREQ=MONTHLY;BYMONTHDAY=-1"},
	{" week ", "FREQ=WEEKLY"},
}

func TestEvery(t *testing.T) {
	for _, tt := range everyRows {
		rule, none, err := Every(tt.input)
		require.NoError(t, err, "%q", tt.input)
		assert.False(t, none)
		assert.Equal(t, tt.rule, rule, "%q", tt.input)
		assert.NotContains(t, rule, "INTERVAL=1;", "presets are minimal")
		assert.False(t, strings.HasSuffix(rule, "INTERVAL=1"), "presets are minimal")
	}
	rule, none, err := Every("none")
	require.NoError(t, err)
	assert.True(t, none)
	assert.Empty(t, rule)
	_, none, err = Every("NONE")
	require.NoError(t, err)
	assert.True(t, none)
}

var everyErrors = []struct{ input, why string }{
	{"", ""},
	{"weekly", ""},
	{"daily", ""},
	{"every week", ""},
	{"weekdays", ""},
	{"0d", "at least 1"},
	{"0w", "at least 1"},
	{"-1d", ""},
	{"+1d", ""},
	{"1001d", "at most 1000"},
	{"9999w", "at most 1000"},
	{"10000d", ""},
	{"3h", ""},
	{"3", ""},
	{"d", ""},
	{"2", ""},
	{"1.5d", ""},
	{"mon,", ""},
	{",mon", ""},
	{"mon,,wed", ""},
	{"mon;wed", ""},
	{"mon, wed", ""},
	{"mon wed", ""},
	{"tues", ""},
	{"weekday,sat", ""},
	{"month-start", ""},
	{"monthend", ""},
	{"\u017Fun", ""},
	{"FREQ=DAILY", "--rrule"},
	{"freq=weekly;byday=mo", "--rrule"},
	{"RRULE:FREQ=DAILY", "--rrule"},
	{"INTERVAL=2", "--rrule"},
	{"FREQ=MONTHLY;BYDAY=FR;BYSETPOS=-1", "--rrule"},
}

func TestEveryRefuses(t *testing.T) {
	for _, tt := range everyErrors {
		_, none, err := Every(tt.input)
		require.Error(t, err, "%q", tt.input)
		assert.False(t, none)
		var e *Error
		require.True(t, errors.As(err, &e), "%q", tt.input)
		assert.Equal(t, "--every", e.Flag)
		assert.Equal(t, everyForms, e.Forms)
		assert.Contains(t, err.Error(), "Use one of: day, week, month, year, 3d, 2w, 6m, 1y, weekday, mon,wed,fri, month-end, none.")
		if tt.why != "" {
			assert.Contains(t, err.Error(), tt.why, "%q", tt.input)
		} else {
			assert.Contains(t, err.Error(), "is not a repeat gray understands", "%q", tt.input)
		}
	}
	_, _, err := Every("FREQ=DAILY")
	assert.EqualError(t, err, `--every "FREQ=DAILY": that is a repeat rule, not a preset; send a rule as it is with --rrule "FREQ=DAILY". `+
		`Use one of: day, week, month, year, 3d, 2w, 6m, 1y, weekday, mon,wed,fri, month-end, none.`)
}

func FuzzEvery(f *testing.F) {
	for _, r := range everyRows {
		f.Add(r.input)
	}
	for _, e := range everyErrors {
		f.Add(e.input)
	}
	f.Add(strings.Repeat("mon,", 10000) + "mon")
	f.Add("=" + strings.Repeat(`"`, 40) + "0" + strings.Repeat(`"`, 30)) // a long rule is not echoed whole
	f.Fuzz(func(t *testing.T, input string) {
		rule, none, err := Every(input)
		switch {
		case err != nil:
			var e *Error
			if !errors.As(err, &e) || len(err.Error()) > 400 || strings.ContainsAny(err.Error(), "\x00\x1b\n\r") {
				t.Fatalf("Every(%q): %q", input, err)
			}
		case none:
			if rule != "" {
				t.Fatalf("Every(%q) = none and %q", input, rule)
			}
		default:
			if problem := checkRuleShape(rule); problem != "" {
				t.Fatalf("Every(%q) = %q: %s", input, rule, problem)
			}
		}
	})
}

// checkRuleShape is what every preset's rule must be, stated plainly: a
// FREQ first, upper case, no INTERVAL=1, nothing the server refuses
// outright. TestEveryAgreesWithTheServer checks the server's own
// validator on top.
func checkRuleShape(rule string) string {
	switch {
	case !strings.HasPrefix(rule, "FREQ=DAILY") && !strings.HasPrefix(rule, "FREQ=WEEKLY") &&
		!strings.HasPrefix(rule, "FREQ=MONTHLY") && !strings.HasPrefix(rule, "FREQ=YEARLY"):
		return "no FREQ of a day or more"
	case strings.Contains(rule, "INTERVAL=1;") || strings.HasSuffix(rule, "INTERVAL=1"):
		return "INTERVAL=1"
	case strings.ContainsAny(rule, "abcdefghijklmnopqrstuvwxyz :"):
		return "not the stored form"
	case strings.Contains(rule, "COUNT"), strings.Contains(rule, "DTSTART"):
		return "a part the server refuses"
	}
	return ""
}
