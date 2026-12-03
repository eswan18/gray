package rules

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// acceptedRules are rules ValidateRule must accept. The fuzz test seeds its
// corpus with them too.
var acceptedRules = []string{
	// The brief's list.
	"FREQ=DAILY",
	"FREQ=WEEKLY;INTERVAL=2",
	"FREQ=WEEKLY;BYDAY=MO,WE,FR",
	"FREQ=MONTHLY;BYMONTHDAY=-1",
	"FREQ=MONTHLY;BYDAY=FR;BYSETPOS=-1",
	"FREQ=YEARLY;BYMONTH=2;BYMONTHDAY=29",
	"FREQ=DAILY;UNTIL=20270101",
	// More of what the design accepts.
	"FREQ=MONTHLY",
	"FREQ=YEARLY",
	"INTERVAL=3;FREQ=DAILY",
	"FREQ=DAILY;INTERVAL=1000",
	"FREQ=DAILY;UNTIL=20270101T120000Z",
	"FREQ=MONTHLY;BYMONTHDAY=1,-1",
	"FREQ=MONTHLY;BYMONTHDAY=-31",
	"FREQ=MONTHLY;BYDAY=MO,TU,WE,TH,FR;BYSETPOS=-2",
	"FREQ=MONTHLY;BYDAY=-1FR",
	"FREQ=MONTHLY;BYDAY=+2MO,-5SU",
	"FREQ=MONTHLY;BYDAY=FR;BYMONTHDAY=13",
	"FREQ=MONTHLY;BYMONTHDAY=31;BYMONTH=2",
	"FREQ=YEARLY;BYDAY=20MO",
	"FREQ=YEARLY;BYDAY=-53SU",
	"FREQ=YEARLY;BYMONTH=11;BYDAY=1TU",
	"FREQ=YEARLY;INTERVAL=4;BYMONTH=11;BYDAY=TU;BYMONTHDAY=2,3,4,5,6,7,8",
	"FREQ=YEARLY;BYMONTH=3;BYSETPOS=1,366,-366",
	"FREQ=WEEKLY;BYMONTH=6,7,8",
	"FREQ=DAILY;BYDAY=MO,TU,WE,TH,FR",
	"FREQ=WEEKLY;INTERVAL=2;BYDAY=TU,SU;WKST=SU",
	"FREQ=WEEKLY;WKST=MO",
	"FREQ=DAILY;UNTIL=19000101",
	"FREQ=DAILY;UNTIL=22001231T235959Z",
	"FREQ=YEARLY;BYDAY=1MO,-1FR",
	"FREQ=YEARLY;BYMONTH=11;BYDAY=4TH",
	"FREQ=YEARLY;BYDAY=MO;BYSETPOS=-1",
	"FREQ=MONTHLY;INTERVAL=2;BYDAY=1SU,-1SU",
	"FREQ=MONTHLY;BYDAY=TU,WE,TH;BYSETPOS=3",
	"FREQ=DAILY;BYMONTH=1;UNTIL=20000131T140000Z",
	"FREQ=MONTHLY;BYMONTHDAY=" + seq(1, 31, ""),
	"FREQ=MONTHLY;BYDAY=MO,TU,WE,TH,FR,SA,SU;BYSETPOS=" + seq(1, 31, ""),
	"FREQ=YEARLY;BYDAY=" + seq(1, 10, "MO"),
	longestRule,
}

// seq lists the numbers from to to, each followed by suffix, separated by
// commas.
func seq(from, to int, suffix string) string {
	var out []string
	for n := from; n <= to; n++ {
		out = append(out, strconv.Itoa(n)+suffix)
	}
	return strings.Join(out, ",")
}

// longestRule is about as long as a valid rule can be: every part, each list
// at its limit, every number padded. The limits on lists keep any valid rule
// under the limit of 500 characters.
var longestRule = "FREQ=YEARLY;INTERVAL=1000;UNTIL=22001231T235959Z;WKST=MO" +
	";BYMONTH=01,02,03,04,05,06,07,08,09,10,11,12" +
	";BYMONTHDAY=-01,-02,-03,-04,-05,-06,-07,-08,-09," + seq(-31, -10, "") +
	";BYDAY=+01MO,+02MO,+03MO,+04MO,+05MO,-01MO,-02MO,-03MO,-04MO,-05MO" +
	";BYSETPOS=+001,+002,+003,+004,+005,+006,+007,+008,+009,+010,+011,+012,+013,+014,+015,+016" +
	",-001,-002,-003,-004,-005,-006,-007,-008,-009,-010,-011,-012,-013,-014,-015"

func TestValidateRuleAccepts(t *testing.T) {
	for _, rule := range acceptedRules {
		assert.NoError(t, ValidateRule(rule), rule)
	}
}

// rejectedRules maps a rule ValidateRule must reject to a piece of the
// message it must give, so each message says what is wrong in plain words.
var rejectedRules = map[string]string{
	// The brief's list.
	"FREQ=HOURLY":                        "at most once a day",
	"FREQ=MINUTELY":                      "at most once a day",
	"FREQ=DAILY;COUNT=5":                 "COUNT is not supported",
	"DTSTART=20261201;FREQ=DAILY":        "DTSTART",
	"DTSTART:20261201\nRRULE:FREQ=DAILY": "DTSTART",
	"FREQ=WEEKLY;INTERVAL=0":             "INTERVAL must be a whole number from 1 to 1000",
	"":                                   "empty",
	"FREQ=SOMETIMES":                     "FREQ must be DAILY, WEEKLY, MONTHLY or YEARLY",
	// The stored form has no prefix.
	"RRULE:FREQ=DAILY": `"RRULE:"`,
	"rrule:FREQ=DAILY": `"RRULE:"`,
	// Form.
	"freq=daily":                       "capital letters",
	"FREQ=daily":                       "capital letters",
	" FREQ=DAILY":                      "not allowed",
	"FREQ=DAILY ":                      "not allowed",
	"FREQ=DAILY;\nINTERVAL=2":          "not allowed",
	"FREQ=DAILY;INTERVAL=2\x00":        "not allowed",
	"FREQ=DAILY;":                      "empty part",
	"FREQ=DAILY;;INTERVAL=2":           "empty part",
	";FREQ=DAILY":                      "empty part",
	"FREQ":                             "a name and a value",
	"=DAILY":                           "a name and a value",
	"FREQ=":                            "FREQ has no value",
	"FREQ=DAILY;INTERVAL=":             "INTERVAL has no value",
	"FREQ=DAILY=WEEKLY":                "FREQ must be",
	"INTERVAL=2":                       "needs a FREQ",
	"FREQ=DAILY;FREQ=WEEKLY":           "FREQ appears more than once",
	"FREQ=DAILY;INTERVAL=2;INTERVAL=3": "INTERVAL appears more than once",
	// Frequencies.
	"FREQ=SECONDLY": "at most once a day",
	// Parts the design does not accept.
	"FREQ=DAILY;BYHOUR=9":               "BYHOUR is not supported",
	"FREQ=DAILY;BYMINUTE=30":            "BYMINUTE is not supported",
	"FREQ=DAILY;BYSECOND=0":             "BYSECOND is not supported",
	"FREQ=YEARLY;BYWEEKNO=20":           "BYWEEKNO is not supported",
	"FREQ=YEARLY;BYYEARDAY=100":         "BYYEARDAY is not supported",
	"FREQ=YEARLY;BYEASTER=0":            "BYEASTER is not a part",
	"FREQ=DAILY;X-NAME=1":               "X-NAME is not a part",
	"FREQ=DAILY;UNTIL=20270101;COUNT=3": "COUNT is not supported",
	// INTERVAL.
	"FREQ=DAILY;INTERVAL=1001":                 "INTERVAL must be",
	"FREQ=DAILY;INTERVAL=-1":                   "INTERVAL must be",
	"FREQ=DAILY;INTERVAL=+2":                   "INTERVAL must be",
	"FREQ=DAILY;INTERVAL=1E3":                  "INTERVAL must be",
	"FREQ=DAILY;INTERVAL=99999999999999999999": "INTERVAL must be",
	// UNTIL.
	"FREQ=DAILY;UNTIL=20270230":         "UNTIL must be",
	"FREQ=DAILY;UNTIL=2027010":          "UNTIL must be",
	"FREQ=DAILY;UNTIL=20270101T000000":  "UNTIL must be",
	"FREQ=DAILY;UNTIL=20270101T250000Z": "UNTIL must be",
	"FREQ=DAILY;UNTIL=2027-1-1":         "UNTIL must be",
	// UNTIL outside the range of dates; 00010101 is the library's zero
	// time, which once read as no UNTIL at all.
	"FREQ=DAILY;UNTIL=00010101":         "UNTIL must be between 19000101 and 22001231",
	"FREQ=DAILY;UNTIL=00010101T000000Z": "UNTIL must be between 19000101 and 22001231",
	"FREQ=DAILY;UNTIL=18991231":         "UNTIL must be between 19000101 and 22001231",
	"FREQ=DAILY;UNTIL=18991231T235959Z": "UNTIL must be between 19000101 and 22001231",
	"FREQ=DAILY;UNTIL=22010101":         "UNTIL must be between 19000101 and 22001231",
	"FREQ=DAILY;UNTIL=99991231":         "UNTIL must be between 19000101 and 22001231",
	// BYMONTH.
	"FREQ=YEARLY;BYMONTH=0":    "BYMONTH must be",
	"FREQ=YEARLY;BYMONTH=13":   "BYMONTH must be",
	"FREQ=YEARLY;BYMONTH=-1":   "BYMONTH must be",
	"FREQ=YEARLY;BYMONTH=1,":   "BYMONTH must be",
	"FREQ=YEARLY;BYMONTH=JAN":  "BYMONTH must be",
	"FREQ=YEARLY;BYMONTH=1,1":  "BYMONTH lists 1 more than once",
	"FREQ=YEARLY;BYMONTH=3,03": "BYMONTH lists 3 more than once",
	// BYMONTHDAY.
	"FREQ=MONTHLY;BYMONTHDAY=0":                         "BYMONTHDAY must be",
	"FREQ=MONTHLY;BYMONTHDAY=32":                        "BYMONTHDAY must be",
	"FREQ=MONTHLY;BYMONTHDAY=-32":                       "BYMONTHDAY must be",
	"FREQ=WEEKLY;BYMONTHDAY=1":                          "BYMONTHDAY cannot be used with FREQ=WEEKLY",
	"FREQ=MONTHLY;BYMONTHDAY=5,+5":                      "BYMONTHDAY lists 5 more than once",
	"FREQ=MONTHLY;BYMONTHDAY=" + seq(1, 31, "") + ",-1": "BYMONTHDAY can list at most 31 days",
	// BYDAY.
	"FREQ=WEEKLY;BYDAY=XX":                  "BYDAY must be",
	"FREQ=WEEKLY;BYDAY=MO,":                 "BYDAY must be",
	"FREQ=WEEKLY;BYDAY=MON":                 "BYDAY must be",
	"FREQ=MONTHLY;BYDAY=0MO":                "BYDAY must be",
	"FREQ=MONTHLY;BYDAY=+MO":                "BYDAY must be",
	"FREQ=WEEKLY;BYDAY=1MO":                 "only in a monthly or yearly rule",
	"FREQ=DAILY;BYDAY=-1FR":                 "only in a monthly or yearly rule",
	"FREQ=MONTHLY;BYDAY=6MO":                "from 1 to 5",
	"FREQ=MONTHLY;BYDAY=-6MO":               "from 1 to 5",
	"FREQ=YEARLY;BYMONTH=1;BYDAY=6MO":       "from 1 to 5",
	"FREQ=YEARLY;BYDAY=54MO":                "from 1 to 53",
	"FREQ=YEARLY;BYDAY=-54MO":               "from 1 to 53",
	"FREQ=WEEKLY;BYDAY=MO,MO":               "BYDAY lists MO more than once",
	"FREQ=MONTHLY;BYDAY=1MO,+1MO":           "BYDAY lists +1MO more than once",
	"FREQ=YEARLY;BYDAY=" + seq(1, 11, "MO"): "BYDAY can list at most 10 numbered weekdays",
	// RFC 5545 makes the values alternatives; the library would require
	// both, so these are refused.
	"FREQ=MONTHLY;BYDAY=SU,-1FR":          "BYDAY cannot mix numbered weekdays such as 2MO with plain ones such as MO",
	"FREQ=YEARLY;BYMONTH=11;BYDAY=4TH,FR": "BYDAY cannot mix numbered weekdays",
	"FREQ=MONTHLY;BYDAY=MO,1MO":           "BYDAY cannot mix numbered weekdays",
	"FREQ=YEARLY;BYDAY=-1SU,SA":           "BYDAY cannot mix numbered weekdays",
	// BYSETPOS.
	"FREQ=MONTHLY;BYDAY=MO;BYSETPOS=0":                 "BYSETPOS must be",
	"FREQ=MONTHLY;BYDAY=MO;BYSETPOS=367":               "BYSETPOS must be",
	"FREQ=MONTHLY;BYDAY=MO;BYSETPOS=-367":              "BYSETPOS must be",
	"FREQ=MONTHLY;BYSETPOS=1":                          "BYSETPOS needs another",
	"FREQ=WEEKLY;BYDAY=MO,WE,FR;BYSETPOS=2":            "only with FREQ=MONTHLY or FREQ=YEARLY",
	"FREQ=DAILY;BYDAY=MO;BYSETPOS=1":                   "only with FREQ=MONTHLY or FREQ=YEARLY",
	"FREQ=MONTHLY;BYDAY=MO;BYSETPOS=1,1":               "BYSETPOS lists 1 more than once",
	"FREQ=MONTHLY;BYDAY=MO;BYSETPOS=-2,-02":            "BYSETPOS lists -2 more than once",
	"FREQ=MONTHLY;BYDAY=MO;BYSETPOS=" + seq(1, 32, ""): "BYSETPOS can list at most 31 positions",
	// WKST.
	"FREQ=WEEKLY;WKST=XX":  "WKST must be",
	"FREQ=WEEKLY;WKST=1MO": "WKST must be",
}

func TestValidateRuleRejects(t *testing.T) {
	for rule, want := range rejectedRules {
		err := ValidateRule(rule)
		if assert.Error(t, err, "%q", rule) {
			assert.Contains(t, err.Error(), want, "%q", rule)
		}
	}
}

func TestValidateRuleLength(t *testing.T) {
	// The longest valid rule is well within the limit.
	require.NoError(t, ValidateRule(longestRule))
	assert.Greater(t, len(longestRule), 450)
	assert.Less(t, len(longestRule), maxRuleLength)

	// 500 bytes is the limit: a rule of 500 is refused for something else,
	// one of 501 for its length, before anything else is read.
	pad := "FREQ=DAILY;X-PAD="
	at500 := pad + strings.Repeat("A", 500-len(pad))
	require.Len(t, at500, 500)
	err := ValidateRule(at500)
	if assert.Error(t, err) {
		assert.Contains(t, err.Error(), "X-PAD is not a part")
	}
	err = ValidateRule(at500 + "A")
	if assert.Error(t, err) {
		assert.Equal(t, "the repeat rule is longer than 500 characters", err.Error())
	}
}

// The message of a rejected rule names the offending part and says what to
// do instead, in words fit to show the user.
func TestValidateRuleMessagesArePlain(t *testing.T) {
	err := ValidateRule("FREQ=DAILY;BYHOUR=9")
	require.Error(t, err)
	assert.Equal(t, "BYHOUR is not supported: a task repeats on days, not at times of day", err.Error())

	err = ValidateRule("FREQ=DAILY;COUNT=5")
	require.Error(t, err)
	assert.Equal(t, "COUNT is not supported: end a repeat with UNTIL and a date instead, such as UNTIL=20271231", err.Error())
}

// validOneOff and validRepeating are tasks ValidateTaskFields accepts; the
// cases below change one thing each.
func validOneOff() TaskFields {
	return TaskFields{
		Title:       "Buy milk",
		Priority:    4,
		OverdueMode: "stay",
	}
}

func validRepeating() TaskFields {
	due := Date(2026, 12, 1)
	rule := "FREQ=WEEKLY"
	mode := "schedule"
	lead := 2
	return TaskFields{
		Title:         "Water the plants",
		Priority:      2,
		DueDate:       &due,
		HasDueTime:    true,
		ReadyLeadDays: &lead,
		RRule:         &rule,
		RepeatMode:    &mode,
		OverdueMode:   "bump_next",
	}
}

func ptr[T any](v T) *T { return &v }

func TestValidateTaskFieldsAcceptsValidTasks(t *testing.T) {
	assert.Empty(t, ValidateTaskFields(validOneOff()))
	assert.Empty(t, ValidateTaskFields(validRepeating()))

	full := validOneOff()
	full.Description = ptr(strings.Repeat("é", 20000))
	full.Title = "  " + strings.Repeat("ü", 500) + "\t"
	full.DueDate = ptr(Date(1900, 1, 1))
	full.HasDueTime = true
	full.ReadyDate = ptr(Date(2200, 12, 31))
	full.Priority = 1
	full.OverdueMode = "expire"
	assert.Empty(t, ValidateTaskFields(full))

	for _, mode := range []string{"stay", "bump_today", "bump_next", "expire"} {
		f := validRepeating()
		f.OverdueMode = mode
		assert.Empty(t, ValidateTaskFields(f), mode)
	}
	for _, mode := range []string{"schedule", "after_today", "from_completion"} {
		f := validRepeating()
		f.RepeatMode = ptr(mode)
		assert.Empty(t, ValidateTaskFields(f), mode)
	}
	for _, lead := range []int{0, 3660} {
		f := validRepeating()
		f.ReadyLeadDays = ptr(lead)
		assert.Empty(t, ValidateTaskFields(f), lead)
	}
}

// The title is checked as it will be stored: trimmed.
func TestNormalizeTitle(t *testing.T) {
	assert.Equal(t, "Buy milk", NormalizeTitle("  Buy milk\t\n"))
	assert.Equal(t, "a  b", NormalizeTitle("\u00a0a  b "))
	assert.Equal(t, "", NormalizeTitle(" \t "))

	f := validOneOff()
	f.Title = " " + strings.Repeat("ü", 500) + "\n"
	require.Empty(t, ValidateTaskFields(f))
	assert.Equal(t, 500, utf8.RuneCountInString(NormalizeTitle(f.Title)))

	f.Title = " " + strings.Repeat("ü", 501) + " "
	assert.Equal(t, FieldErrors{"title": {"title must be at most 500 characters"}}, ValidateTaskFields(f))
}

// fieldCase changes a valid task so that exactly one field is wrong.
type fieldCase struct {
	base   func() TaskFields
	change func(*TaskFields)
	field  string
	msg    string
}

// constraintCases has one case for each CHECK constraint on gray.tasks, so
// the server can refuse what the database would, with a field message. The
// test below fails when a migration adds a constraint without a case here.
var constraintCases = map[string]fieldCase{
	"tasks_priority_check": {
		validOneOff, func(f *TaskFields) { f.Priority = 5 },
		"priority", "priority must be 1, 2, 3 or 4",
	},
	"tasks_ready_lead_days_check": {
		validRepeating, func(f *TaskFields) { f.ReadyLeadDays = ptr(3661) },
		"ready_lead_days", "ready_lead_days must be from 0 to 3660",
	},
	"tasks_repeat_mode_check": {
		validRepeating, func(f *TaskFields) { f.RepeatMode = ptr("sometimes") },
		"repeat_mode", "repeat_mode must be schedule, after_today or from_completion",
	},
	"tasks_overdue_mode_check": {
		validOneOff, func(f *TaskFields) { f.OverdueMode = "later" },
		"overdue_mode", "overdue_mode must be stay, bump_today, bump_next or expire",
	},
	"tasks_repeating_needs_due_date": {
		validRepeating, func(f *TaskFields) { f.DueDate = nil; f.HasDueTime = false },
		"due_date", "a repeating task needs a due date",
	},
	"tasks_repeating_needs_repeat_mode": {
		validRepeating, func(f *TaskFields) { f.RepeatMode = nil },
		"repeat_mode", "a repeating task needs a repeat_mode",
	},
	"tasks_repeat_mode_repeating_only": {
		validOneOff, func(f *TaskFields) { f.RepeatMode = ptr("schedule") },
		"repeat_mode", "only a repeating task has a repeat_mode",
	},
	"tasks_bump_next_repeating_only": {
		validOneOff, func(f *TaskFields) { f.OverdueMode = "bump_next" },
		"overdue_mode", "bump_next is only for a repeating task",
	},
	"tasks_ready_date_one_off_only": {
		validRepeating, func(f *TaskFields) { f.ReadyLeadDays = nil; f.ReadyDate = ptr(Date(2026, 11, 28)) },
		"ready_date", "a repeating task cannot have a ready_date; use ready_lead_days instead",
	},
	"tasks_ready_lead_days_repeating_only": {
		validOneOff, func(f *TaskFields) { f.ReadyLeadDays = ptr(1) },
		"ready_lead_days", "only a repeating task has ready_lead_days; a one-off task uses ready_date instead",
	},
	"tasks_due_date_range": {
		validOneOff, func(f *TaskFields) { f.DueDate = ptr(Date(1899, 12, 31)) },
		"due_date", "due_date must be between 1900-01-01 and 2200-12-31",
	},
	"tasks_completed_at_range": {
		validOneOff, func(f *TaskFields) {
			// 1900-01-01T00:30+01:00 is 1899-12-31T23:30Z: compared in UTC.
			f.CompletedAt = ptr(time.Date(1900, 1, 1, 0, 30, 0, 0, time.FixedZone("+01", 3600)))
		},
		"completed_at", "completed_at must not be before 1900-01-01T00:00:00Z",
	},
	"tasks_ready_date_range": {
		validOneOff, func(f *TaskFields) { f.ReadyDate = ptr(Date(2201, 1, 1)) },
		"ready_date", "ready_date must be between 1900-01-01 and 2200-12-31",
	},
	"tasks_due_time_needs_due_date": {
		validOneOff, func(f *TaskFields) { f.HasDueTime = true },
		"due_time", "a due time needs a due date",
	},
	"tasks_title_length": {
		validOneOff, func(f *TaskFields) { f.Title = strings.Repeat("ü", 501) },
		"title", "title must be at most 500 characters",
	},
	"tasks_description_length": {
		validOneOff, func(f *TaskFields) { f.Description = ptr(strings.Repeat("é", 20001)) },
		"description", "description must be at most 20,000 characters",
	},
}

// otherCases cover the rules that are not database constraints, such as a
// title that is blank or holds NUL, and the repeat rule itself.
var otherCases = map[string]fieldCase{
	"empty title": {
		validOneOff, func(f *TaskFields) { f.Title = "" },
		"title", "title is required",
	},
	"blank title": {
		validOneOff, func(f *TaskFields) { f.Title = " \t\n\U000000A0" },
		"title", "title is required",
	},
	"title with NUL": {
		validOneOff, func(f *TaskFields) { f.Title = "a\x00b" },
		"title", "title must not contain the NUL character",
	},
	"description with NUL": {
		validOneOff, func(f *TaskFields) { f.Description = ptr("a\x00b") },
		"description", "description must not contain the NUL character",
	},
	"priority zero": {
		validOneOff, func(f *TaskFields) { f.Priority = 0 },
		"priority", "priority must be 1, 2, 3 or 4",
	},
	"negative lead": {
		validRepeating, func(f *TaskFields) { f.ReadyLeadDays = ptr(-1) },
		"ready_lead_days", "ready_lead_days must be from 0 to 3660",
	},
	"due date after range": {
		validOneOff, func(f *TaskFields) { f.DueDate = ptr(Date(2201, 1, 1)) },
		"due_date", "due_date must be between 1900-01-01 and 2200-12-31",
	},
	"ready date before range": {
		validOneOff, func(f *TaskFields) { f.ReadyDate = ptr(Date(1899, 12, 31)) },
		"ready_date", "ready_date must be between 1900-01-01 and 2200-12-31",
	},
	"due date with a time of day": {
		validOneOff, func(f *TaskFields) { f.DueDate = ptr(time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)) },
		"due_date", "due_date must be a date without a time of day",
	},
	"ready date in another zone": {
		validOneOff, func(f *TaskFields) {
			f.ReadyDate = ptr(time.Date(2026, 12, 1, 0, 0, 0, 0, time.FixedZone("CST", -6*3600)))
		},
		"ready_date", "ready_date must be a date without a time of day",
	},
	"empty overdue mode": {
		validOneOff, func(f *TaskFields) { f.OverdueMode = "" },
		"overdue_mode", "overdue_mode must be stay, bump_today, bump_next or expire",
	},
	"invalid rule": {
		validRepeating, func(f *TaskFields) { f.RRule = ptr("FREQ=DAILY;COUNT=5") },
		"rrule", "COUNT is not supported: end a repeat with UNTIL and a date instead, such as UNTIL=20271231",
	},
	"empty rule": {
		validRepeating, func(f *TaskFields) { f.RRule = ptr("") },
		"rrule", "the repeat rule is empty",
	},
}

func TestValidateTaskFieldsRejects(t *testing.T) {
	run := func(name string, c fieldCase) {
		f := c.base()
		require.Empty(t, ValidateTaskFields(f), "%s: the base task is valid", name)
		c.change(&f)
		got := ValidateTaskFields(f)
		assert.Equal(t, FieldErrors{c.field: {c.msg}}, got, name)
	}
	for name, c := range constraintCases {
		run(name, c)
	}
	for name, c := range otherCases {
		run(name, c)
	}
}

// Every wrong field is reported, not only the first.
func TestValidateTaskFieldsReportsEveryField(t *testing.T) {
	f := TaskFields{
		Title:         "",
		Priority:      9,
		HasDueTime:    true,
		ReadyLeadDays: ptr(1),
		RepeatMode:    ptr("schedule"),
		OverdueMode:   "bump_next",
	}
	got := ValidateTaskFields(f)
	assert.Equal(t, FieldErrors{
		"title":           {"title is required"},
		"priority":        {"priority must be 1, 2, 3 or 4"},
		"due_time":        {"a due time needs a due date"},
		"ready_lead_days": {"only a repeating task has ready_lead_days; a one-off task uses ready_date instead"},
		"repeat_mode":     {"only a repeating task has a repeat_mode"},
		"overdue_mode":    {"bump_next is only for a repeating task"},
	}, got)

	// One field can carry more than one message.
	f = validRepeating()
	f.DueDate = nil
	f.HasDueTime = false
	f.RRule = ptr("FREQ=HOURLY")
	f.ReadyLeadDays = ptr(4000)
	f.ReadyDate = ptr(Date(3000, 1, 1))
	got = ValidateTaskFields(f)
	assert.Equal(t, FieldErrors{
		"due_date":        {"a repeating task needs a due date"},
		"rrule":           {"FREQ=HOURLY is not supported: a task repeats at most once a day"},
		"ready_lead_days": {"ready_lead_days must be from 0 to 3660"},
		"ready_date": {
			"ready_date must be between 1900-01-01 and 2200-12-31",
			"a repeating task cannot have a ready_date; use ready_lead_days instead",
		},
	}, got)
}

// tasksChecks reads migrations in order and returns the names of the CHECK
// constraints on gray.tasks that the last one leaves in place, and the
// statements that put a CHECK on gray.tasks without a name, which the test
// below could not match to a validation.
//
// It reads only the statements that create or alter gray.tasks, written so,
// after removing comments: it would miss a constraint on the table written
// with quoted names ("gray"."tasks"), or one that comes with a domain type.
func tasksChecks(migrations []string) (names, unnamed []string) {
	comment := regexp.MustCompile(`--[^\n]*`)
	onTasks := regexp.MustCompile(`(?is)^\s*(CREATE\s+TABLE(\s+IF\s+NOT\s+EXISTS)?|ALTER\s+TABLE(\s+IF\s+EXISTS)?(\s+ONLY)?)\s+gray\.tasks\b`)
	constraint := regexp.MustCompile(`(?is)\b(DROP\s+CONSTRAINT(?:\s+IF\s+EXISTS)?|CONSTRAINT)\s+(\w+)(\s+CHECK\b)?`)
	check := regexp.MustCompile(`(?i)\bCHECK\b`)

	live := map[string]bool{}
	for _, sql := range migrations {
		for _, stmt := range strings.Split(comment.ReplaceAllString(sql, ""), ";") {
			if !onTasks.MatchString(stmt) {
				continue
			}
			named := 0
			for _, m := range constraint.FindAllStringSubmatch(stmt, -1) {
				switch {
				case strings.HasPrefix(strings.ToUpper(m[1]), "DROP"):
					delete(live, m[2])
				case m[3] != "":
					live[m[2]] = true
					named++
				}
			}
			if len(check.FindAllString(stmt, -1)) > named {
				unnamed = append(unnamed, strings.TrimSpace(stmt))
			}
		}
	}
	for name := range live {
		names = append(names, name)
	}
	sort.Strings(names)
	return names, unnamed
}

// readMigrations returns the text of every migration, in order.
func readMigrations(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join("..", "..", "migrations", "*.up.sql"))
	require.NoError(t, err)
	require.NotEmpty(t, files, "no migrations found")
	sort.Strings(files)
	var out []string
	for _, file := range files {
		sql, err := os.ReadFile(file)
		require.NoError(t, err)
		out = append(out, string(sql))
	}
	return out
}

func TestEveryTaskCheckConstraintHasAValidation(t *testing.T) {
	names, unnamed := tasksChecks(readMigrations(t))
	t.Logf("CHECK constraints on gray.tasks: %v", names)
	assert.Empty(t, unnamed, "a CHECK on gray.tasks has no name; name it, add a validation to ValidateTaskFields and a case in constraintCases")
	for _, name := range names {
		_, ok := constraintCases[name]
		assert.True(t, ok, "gray.tasks has CHECK constraint %s, but constraintCases has no case for it: "+
			"add a validation to ValidateTaskFields and a case here", name)
	}
	for name := range constraintCases {
		assert.Contains(t, names, name, "constraintCases has a case for %s, which no migration leaves in place", name)
	}
}

// The scanner itself, on made-up migrations.
func TestTasksChecks(t *testing.T) {
	names, unnamed := tasksChecks([]string{
		`CREATE TABLE gray.tasks (
    id uuid PRIMARY KEY,
    priority smallint CHECK (priority > 0), -- an unnamed CHECK
    CONSTRAINT tasks_a CHECK (true),
    CONSTRAINT any_name CHECK (true)
);
CREATE TABLE gray.task_events (kind text CHECK (kind <> ''));
CREATE POLICY p ON gray.tasks FOR INSERT WITH CHECK (true);`,
		`-- This comment says CHECK, and DROP CONSTRAINT tasks_a.
ALTER TABLE gray.tasks DROP CONSTRAINT any_name;
ALTER TABLE gray.tasks ADD CONSTRAINT tasks_b
    CHECK (true), ADD CHECK (false);
ALTER TABLE gray.tasks_other ADD CHECK (true);`,
	})
	assert.Equal(t, []string{"tasks_a", "tasks_b"}, names)
	if assert.Len(t, unnamed, 2) {
		assert.Contains(t, unnamed[0], "priority smallint CHECK")
		assert.Contains(t, unnamed[1], "ADD CHECK (false)")
	}
}
