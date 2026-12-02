package dates

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDescribe(t *testing.T) {
	for _, tt := range []struct{ rule, words string }{
		{"FREQ=DAILY", "every day"},
		{"FREQ=WEEKLY", "every week"},
		{"FREQ=MONTHLY", "every month"},
		{"FREQ=YEARLY", "every year"},
		{"FREQ=DAILY;INTERVAL=1", "every day"},
		{"FREQ=DAILY;INTERVAL=3", "every 3 days"},
		{"FREQ=WEEKLY;INTERVAL=2", "every 2 weeks"},
		{"FREQ=MONTHLY;INTERVAL=6", "every 6 months"},
		{"FREQ=YEARLY;INTERVAL=1000", "every 1000 years"},
		{"INTERVAL=2;FREQ=WEEKLY", "every 2 weeks"},
		{"FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR", "every weekday"},
		{"FREQ=WEEKLY;BYDAY=MO,WE,FR", "every week on Mon, Wed and Fri"},
		{"FREQ=WEEKLY;BYDAY=FR", "every week on Fri"},
		{"FREQ=WEEKLY;BYDAY=SA,SU", "every week on Sat and Sun"},
		{"FREQ=WEEKLY;BYDAY=SU,MO", "every week on Mon and Sun"},
		{"FREQ=WEEKLY;INTERVAL=2;BYDAY=MO,TU,WE,TH,FR", "every 2 weeks on Mon, Tue, Wed, Thu and Fri"},
		{"FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR,SA,SU", "every week on Mon, Tue, Wed, Thu, Fri, Sat and Sun"},
		{"FREQ=MONTHLY;BYMONTHDAY=-1", "every month on its last day"},
		{"FREQ=MONTHLY;INTERVAL=3;BYMONTHDAY=-1", "every 3 months on the last day"},
	} {
		words, ok := Describe(tt.rule)
		assert.True(t, ok, tt.rule)
		assert.Equal(t, tt.words, words, tt.rule)
	}
}

// A rule Describe cannot put exactly into words is not described: gray
// shows it as it is rather than say something it does not mean.
func TestDescribeLeavesOtherRulesAlone(t *testing.T) {
	for _, rule := range []string{
		"", "FREQ=", "FREQ=HOURLY", "FREQ=MINUTELY", "freq=daily", "Freq=Daily", "RRULE:FREQ=DAILY",
		"FREQ=DAILY;COUNT=3", "FREQ=DAILY;UNTIL=20270101", "FREQ=WEEKLY;WKST=SU", "FREQ=MONTHLY;BYDAY=FR;BYSETPOS=-1",
		"FREQ=MONTHLY;BYDAY=-1FR", "FREQ=WEEKLY;BYDAY=1MO", "FREQ=WEEKLY;BYDAY=MO,MO", "FREQ=WEEKLY;BYDAY=",
		"FREQ=WEEKLY;BYDAY=XX", "FREQ=DAILY;BYDAY=MO", "FREQ=MONTHLY;BYDAY=MO", "FREQ=WEEKLY;BYMONTHDAY=-1",
		"FREQ=MONTHLY;BYMONTHDAY=15", "FREQ=MONTHLY;BYMONTHDAY=-2", "FREQ=DAILY;INTERVAL=0", "FREQ=DAILY;INTERVAL=-1",
		"FREQ=DAILY;INTERVAL=+2", "FREQ=DAILY;INTERVAL=x", "FREQ=DAILY;INTERVAL=", "FREQ=DAILY;INTERVAL=12345",
		"FREQ=DAILY;FREQ=DAILY", "FREQ=DAILY;INTERVAL=2;INTERVAL=3", "FREQ=DAILY;", ";FREQ=DAILY", "FREQ=DAILY;;",
		" FREQ=DAILY", "FREQ=DAILY ", "FREQ = DAILY", "FREQ=DAILY\nFREQ=WEEKLY", "INTERVAL=2",
		"FREQ=MONTHLY;BYMONTHDAY=-1;BYMONTHDAY=-1", "FREQ=WEEKLY;BYDAY=MO;BYDAY=TU",
	} {
		words, ok := Describe(rule)
		assert.False(t, ok, "%q: %q", rule, words)
		assert.Empty(t, words, rule)
	}
}

// Every preset --every accepts is put into words, and the words say what
// the preset said.
func TestDescribeEveryPreset(t *testing.T) {
	for _, tt := range []struct{ preset, words string }{
		{"day", "every day"}, {"week", "every week"}, {"month", "every month"}, {"year", "every year"},
		{"3d", "every 3 days"}, {"2w", "every 2 weeks"}, {"6m", "every 6 months"}, {"1y", "every year"},
		{"weekday", "every weekday"}, {"mon,wed,fri", "every week on Mon, Wed and Fri"},
		{"month-end", "every month on its last day"}, {"1000d", "every 1000 days"},
	} {
		rule, none, err := Every(tt.preset)
		require.NoError(t, err)
		require.False(t, none)
		words, ok := Describe(rule)
		assert.True(t, ok, tt.preset)
		assert.Equal(t, tt.words, words, tt.preset)
	}
	for _, input := range everyRows {
		rule, none, err := Every(input.input)
		if err != nil || none {
			continue
		}
		words, ok := Describe(rule)
		assert.True(t, ok, "%s gives %s", input.input, rule)
		assert.True(t, strings.HasPrefix(words, "every "), words)
	}
}

func FuzzDescribe(f *testing.F) {
	for _, r := range everyRows {
		f.Add(r.rule)
	}
	f.Add("FREQ=WEEKLY;INTERVAL=2;BYDAY=MO,WE")
	f.Add("FREQ=MONTHLY;BYMONTHDAY=-1")
	f.Fuzz(func(t *testing.T, rule string) {
		words, ok := Describe(rule)
		switch {
		case !ok && words != "":
			t.Fatalf("Describe(%q) = %q, false", rule, words)
		case ok && (!strings.HasPrefix(words, "every ") || len(words) > 120 ||
			strings.ContainsAny(words, "=;\x00\n\r\x1b")):
			t.Fatalf("Describe(%q) = %q", rule, words)
		case ok && !strings.HasPrefix(rule, "FREQ=") && !strings.HasPrefix(rule, "INTERVAL=") &&
			!strings.HasPrefix(rule, "BYDAY=") && !strings.HasPrefix(rule, "BYMONTHDAY="):
			t.Fatalf("Describe(%q) described a rule that does not start with one of its parts", rule)
		}
	})
}
