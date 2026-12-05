package dates

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/wire"
)

// anyDue is a due date on which no rule Describe puts into words skips an
// occurrence: the 15th.
var anyDue = mustParse("2026-12-15")

func mustParse(s string) wire.Date {
	d, err := wire.ParseDate(s)
	if err != nil {
		panic(err)
	}
	return d
}

// describeRows are TestDescribe's: a rule and its words, due on anyDue.
var describeRows = []struct{ rule, words string }{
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
}

func TestDescribe(t *testing.T) {
	for _, tt := range describeRows {
		words, ok := Describe(tt.rule, anyDue)
		assert.True(t, ok, tt.rule)
		assert.Equal(t, tt.words, words, tt.rule)
	}
}

// otherRules are TestDescribeLeavesOtherRulesAlone's: rules Describe does
// not put into words.
var otherRules = []string{
	"", "FREQ=", "FREQ=HOURLY", "FREQ=MINUTELY", "freq=daily", "Freq=Daily", "RRULE:FREQ=DAILY",
	"FREQ=DAILY;COUNT=3", "FREQ=DAILY;UNTIL=20270101", "FREQ=WEEKLY;WKST=SU", "FREQ=MONTHLY;BYDAY=FR;BYSETPOS=-1",
	"FREQ=MONTHLY;BYDAY=-1FR", "FREQ=WEEKLY;BYDAY=1MO", "FREQ=WEEKLY;BYDAY=MO,MO", "FREQ=WEEKLY;BYDAY=",
	"FREQ=WEEKLY;BYDAY=XX", "FREQ=DAILY;BYDAY=MO", "FREQ=MONTHLY;BYDAY=MO", "FREQ=WEEKLY;BYMONTHDAY=-1",
	"FREQ=MONTHLY;BYMONTHDAY=15", "FREQ=MONTHLY;BYMONTHDAY=-2", "FREQ=DAILY;INTERVAL=0", "FREQ=DAILY;INTERVAL=-1",
	"FREQ=DAILY;INTERVAL=+2", "FREQ=DAILY;INTERVAL=x", "FREQ=DAILY;INTERVAL=", "FREQ=DAILY;INTERVAL=12345",
	"FREQ=DAILY;FREQ=DAILY", "FREQ=DAILY;INTERVAL=2;INTERVAL=3", "FREQ=DAILY;", ";FREQ=DAILY", "FREQ=DAILY;;",
	" FREQ=DAILY", "FREQ=DAILY ", "FREQ = DAILY", "FREQ=DAILY\nFREQ=WEEKLY", "INTERVAL=2",
	"FREQ=MONTHLY;BYMONTHDAY=-1;BYMONTHDAY=-1", "FREQ=WEEKLY;BYDAY=MO;BYDAY=TU",
}

// A rule Describe cannot put exactly into words is not described: gray
// shows it as it is rather than say something it does not mean.
func TestDescribeLeavesOtherRulesAlone(t *testing.T) {
	for _, rule := range otherRules {
		words, ok := Describe(rule, anyDue)
		assert.False(t, ok, "%q: %q", rule, words)
		assert.Empty(t, words, rule)
	}
}

// presetWords are TestDescribeEveryPreset's: an --every preset and the
// words of its rule, due on anyDue.
var presetWords = []struct{ preset, words string }{
	{"day", "every day"}, {"week", "every week"}, {"month", "every month"}, {"year", "every year"},
	{"3d", "every 3 days"}, {"2w", "every 2 weeks"}, {"6m", "every 6 months"}, {"1y", "every year"},
	{"weekday", "every weekday"}, {"mon,wed,fri", "every week on Mon, Wed and Fri"},
	{"month-end", "every month on its last day"}, {"1000d", "every 1000 days"},
}

// Every preset --every accepts is put into words, and the words say what
// the preset said.
func TestDescribeEveryPreset(t *testing.T) {
	for _, tt := range presetWords {
		rule, none, err := Every(tt.preset)
		require.NoError(t, err)
		require.False(t, none)
		words, ok := Describe(rule, anyDue)
		assert.True(t, ok, tt.preset)
		assert.Equal(t, tt.words, words, tt.preset)
	}
	for _, input := range everyRows {
		rule, none, err := Every(input.input)
		if err != nil || none {
			continue
		}
		words, ok := Describe(rule, anyDue)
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
		words, ok := Describe(rule, anyDue)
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

// skippedRows are TestDescribeSaysWhatIsSkipped's: a rule, its due date
// and its words.
var skippedRows = []struct{ rule, due, words string }{
	{"FREQ=MONTHLY", "2027-01-31", "every month on the 31st (months without a 31st are skipped)"},
	{"FREQ=MONTHLY", "2027-01-30", "every month on the 30th (months without a 30th are skipped)"},
	{"FREQ=MONTHLY", "2027-01-29", "every month on the 29th (months without a 29th are skipped)"},
	{"FREQ=MONTHLY", "2027-01-28", "every month"},
	{"FREQ=MONTHLY", "2027-04-30", "every month on the 30th (months without a 30th are skipped)"},
	{"FREQ=MONTHLY;INTERVAL=2", "2027-01-31", "every 2 months on the 31st (months without a 31st are skipped)"},
	{"FREQ=MONTHLY;INTERVAL=12", "2028-02-29", "every 12 months on the 29th (months without a 29th are skipped)"},
	{"FREQ=MONTHLY;BYMONTHDAY=-1", "2027-01-31", "every month on its last day"},
	{"FREQ=YEARLY", "2028-02-29", "every 29 February (leap years only)"},
	{"FREQ=YEARLY;INTERVAL=3", "2028-02-29", "every 3 years on 29 February (years without a 29 February are skipped)"},
	{"FREQ=YEARLY", "2027-01-31", "every year"},
	{"FREQ=YEARLY", "2027-02-28", "every year"},
	{"FREQ=DAILY", "2027-01-31", "every day"},
	{"FREQ=WEEKLY;BYDAY=MO", "2027-01-31", "every week on Mon"},
	// Only when a month or a year the rule lands on has no such day, up
	// to 2200-12-31, the last date a task may have.
	{"FREQ=MONTHLY;INTERVAL=12", "2027-01-31", "every 12 months"},                                                      // only Januaries
	{"FREQ=MONTHLY;INTERVAL=2", "2027-01-30", "every 2 months"},                                                        // never a February
	{"FREQ=MONTHLY;INTERVAL=3", "2027-01-29", "every 3 months"},                                                        // January, April, July, October
	{"FREQ=MONTHLY;INTERVAL=6", "2027-01-31", "every 6 months"},                                                        // January and July
	{"FREQ=MONTHLY;INTERVAL=6", "2027-03-31", "every 6 months on the 31st (months without a 31st are skipped)"},        // September
	{"FREQ=MONTHLY;INTERVAL=3", "2026-11-29", "every 3 months on the 29th (months without a 29th are skipped)"},        // February 2027
	{"FREQ=MONTHLY;INTERVAL=48", "2028-02-29", "every 48 months on the 29th (months without a 29th are skipped)"},      // February 2100
	{"FREQ=MONTHLY;INTERVAL=192", "2028-02-29", "every 192 months"},                                                    // 2044 to 2188, all leap years
	{"FREQ=MONTHLY", "2200-10-31", "every month on the 31st (months without a 31st are skipped)"},                      // November 2200
	{"FREQ=MONTHLY", "2200-12-31", "every month"},                                                                      // no month after it
	{"FREQ=YEARLY;INTERVAL=4", "2028-02-29", "every 4 years on 29 February (years without a 29 February are skipped)"}, // 2100
	{"FREQ=YEARLY;INTERVAL=4", "2196-02-29", "every 4 years on 29 February (years without a 29 February are skipped)"}, // 2200
	{"FREQ=YEARLY;INTERVAL=16", "2028-02-29", "every 16 years"},                                                        // 2044 to 2188
	{"FREQ=YEARLY;INTERVAL=8", "2108-02-29", "every 8 years"},                                                          // 2116 to 2196
	{"FREQ=YEARLY;INTERVAL=400", "2000-02-29", "every 400 years"},
}

// undatedUnsure are rules whose words depend on a due date, so that
// without one they are not described; undatedSure are rules whose words
// do not.
var (
	undatedUnsure = []string{"FREQ=MONTHLY", "FREQ=YEARLY", "FREQ=MONTHLY;INTERVAL=2"}
	undatedSure   = []string{"FREQ=DAILY", "FREQ=WEEKLY;BYDAY=MO", "FREQ=MONTHLY;BYMONTHDAY=-1"}
)

// A monthly rule due on a day some months do not have skips those months,
// and a yearly one due on 29 February repeats only in leap years, as the
// iCalendar standard has it and the server does: the words say so. With no
// due date, a monthly or yearly rule's words cannot be sure, and it is not
// described.
func TestDescribeSaysWhatIsSkipped(t *testing.T) {
	for _, tt := range skippedRows {
		words, ok := Describe(tt.rule, mustParse(tt.due))
		assert.True(t, ok, "%s due %s", tt.rule, tt.due)
		assert.Equal(t, tt.words, words, "%s due %s", tt.rule, tt.due)
	}
	for _, rule := range undatedUnsure {
		words, ok := Describe(rule, wire.Date{})
		assert.False(t, ok, rule)
		assert.Empty(t, words)
	}
	for _, rule := range undatedSure {
		_, ok := Describe(rule, wire.Date{})
		assert.True(t, ok, "%s does not depend on its due date", rule)
	}
}

// skipWarningRows are TestSkipWarning's: a rule, its due date and the
// warning.
var skipWarningRows = []struct{ rule, due, warning string }{
	{"FREQ=MONTHLY", "2027-01-31", "warning: this task repeats on the 31st, so it skips the months that have no 31st " +
		"(the first is February 2027); --every month-end repeats on the last day of every month instead"},
	{"FREQ=MONTHLY;INTERVAL=3", "2026-11-29", "warning: this task repeats on the 29th, so it skips the months that have no 29th " +
		`(the first is February 2027); --rrule "FREQ=MONTHLY;INTERVAL=3;BYMONTHDAY=-1" repeats every 3 months on the last day instead`},
	{"FREQ=YEARLY", "2028-02-29", "warning: this task repeats on 29 February, so it repeats only in leap years " +
		"(the first year it skips is 2029)"},
	{"FREQ=YEARLY;INTERVAL=2", "2028-02-29", "warning: this task repeats on 29 February, so it repeats only in leap years " +
		"(the first year it skips is 2030)"},
	// Only when a month or a year the rule lands on has no such day, up to
	// 2200-12-31: every 4 years from a leap day skips only 2100 and 2200.
	{"FREQ=YEARLY;INTERVAL=4", "2028-02-29", "warning: this task repeats on 29 February, so it repeats only in leap years " +
		"(the first year it skips is 2100)"},
	{"FREQ=MONTHLY;INTERVAL=48", "2028-02-29", "warning: this task repeats on the 29th, so it skips the months that have no 29th " +
		`(the first is February 2100); --rrule "FREQ=MONTHLY;INTERVAL=48;BYMONTHDAY=-1" repeats every 48 months on the last day instead`},
	{"FREQ=MONTHLY;INTERVAL=12", "2027-01-31", ""},
	{"FREQ=MONTHLY;INTERVAL=2", "2027-01-30", ""},
	{"FREQ=MONTHLY;INTERVAL=3", "2027-01-29", ""},
	{"FREQ=MONTHLY;INTERVAL=192", "2028-02-29", ""},
	{"FREQ=YEARLY;INTERVAL=16", "2028-02-29", ""},
	{"FREQ=MONTHLY", "2200-12-31", ""},
	{"FREQ=MONTHLY", "2027-01-28", ""},
	{"FREQ=MONTHLY;BYMONTHDAY=-1", "2027-01-31", ""},
	{"FREQ=YEARLY", "2027-01-31", ""},
	{"FREQ=DAILY", "2027-01-31", ""},
	{"FREQ=WEEKLY;BYDAY=MO", "2027-01-31", ""},
	// A rule given to --rrule is warned of as a preset's is when gray puts
	// it into words (Describe): its day is then its due date's.
	{"INTERVAL=3;FREQ=MONTHLY", "2026-11-29", "warning: this task repeats on the 29th, so it skips the months that have no 29th " +
		`(the first is February 2027); --rrule "FREQ=MONTHLY;INTERVAL=3;BYMONTHDAY=-1" repeats every 3 months on the last day instead`},
	// Any other rule is not: its parts can put it on another day than its
	// due date's, and gray says nothing it cannot be sure of.
	{"FREQ=MONTHLY;BYMONTHDAY=15", "2027-01-31", ""},   // the 15th of every month
	{"FREQ=MONTHLY;BYDAY=-1FR", "2027-01-31", ""},      // the last Friday of every month
	{"FREQ=YEARLY;BYMONTH=3", "2028-02-29", ""},        // 29 March every year
	{"FREQ=MONTHLY;BYMONTHDAY=1,15", "2027-01-30", ""}, // the 1st and the 15th
	{"FREQ=MONTHLY;BYMONTHDAY=-2", "2027-01-30", ""},   // the day before the last
	{"FREQ=MONTHLY;BYDAY=2MO", "2027-01-31", ""},
	{"FREQ=MONTHLY;BYDAY=MO", "2027-01-31", ""},
	{"FREQ=MONTHLY;BYDAY=FR;BYSETPOS=-1", "2027-01-29", ""},
	{"FREQ=MONTHLY;BYDAY=MO,TU,WE,TH,FR;BYSETPOS=-1", "2027-01-29", ""},
	{"FREQ=MONTHLY;BYMONTH=1,3,5,7", "2027-01-31", ""},
	{"FREQ=YEARLY;BYMONTH=2;BYMONTHDAY=-1", "2028-02-29", ""},
	{"FREQ=YEARLY;BYMONTH=2;BYMONTHDAY=28", "2028-02-29", ""},
	{"FREQ=YEARLY;BYDAY=-1MO;BYMONTH=5", "2028-02-29", ""},
	{"FREQ=YEARLY;BYMONTHDAY=29", "2028-02-29", ""},
	// Such a rule may skip months too, but gray does not put it into words,
	// so it does not warn of it either: show shows it as it is.
	{"FREQ=MONTHLY;BYMONTHDAY=31", "2027-01-31", ""},
	{"FREQ=MONTHLY;UNTIL=20271231", "2027-01-31", ""},
	{"FREQ=MONTHLY;WKST=SU", "2027-01-31", ""},
	{"FREQ=YEARLY;BYMONTH=2", "2028-02-29", ""},
	{"FREQ=MONTHLY;BYMONTHDAY=-1;BYMONTH=2", "2027-01-31", ""},
	{"RRULE:FREQ=MONTHLY", "2027-01-31", ""},
	{"freq=monthly", "2027-01-31", ""},
}

// A preset that will skip months or years says so when it is given: the
// task is made as asked, since that is the standard's behaviour, with a
// warning naming what is skipped, the first month or year skipped, and,
// for months, the rule that gives the last day of the same months.
func TestSkipWarning(t *testing.T) {
	for _, tt := range skipWarningRows {
		assert.Equal(t, tt.warning, SkipWarning(tt.rule, mustParse(tt.due)), "%s due %s", tt.rule, tt.due)
	}
	assert.Empty(t, SkipWarning("FREQ=MONTHLY", wire.Date{}))
}

// A warning is given only for a rule Describe puts into words, and its
// words say the same: that months or years are skipped.
func TestSkipWarningOnlyForDescribedRules(t *testing.T) {
	for _, rule := range []string{"FREQ=MONTHLY", "FREQ=MONTHLY;INTERVAL=2", "FREQ=YEARLY", "FREQ=MONTHLY;BYMONTHDAY=31",
		"FREQ=MONTHLY;BYMONTHDAY=15", "FREQ=MONTHLY;BYDAY=-1FR", "FREQ=YEARLY;BYMONTH=3", "FREQ=YEARLY;BYMONTH=2;BYMONTHDAY=29"} {
		for _, due := range []string{"2027-01-31", "2027-01-30", "2028-02-29", "2027-03-31"} {
			w := SkipWarning(rule, mustParse(due))
			if w == "" {
				continue
			}
			words, ok := Describe(rule, mustParse(due))
			assert.True(t, ok, "%s due %s is warned of but not described", rule, due)
			assert.True(t, strings.Contains(words, "skipped") || strings.Contains(words, "leap years only"),
				"%s due %s is warned of, but described as %q", rule, due, words)
		}
	}
}
