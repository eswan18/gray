package rules

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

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
}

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
	// BYMONTH.
	"FREQ=YEARLY;BYMONTH=0":   "BYMONTH must be",
	"FREQ=YEARLY;BYMONTH=13":  "BYMONTH must be",
	"FREQ=YEARLY;BYMONTH=-1":  "BYMONTH must be",
	"FREQ=YEARLY;BYMONTH=1,":  "BYMONTH must be",
	"FREQ=YEARLY;BYMONTH=JAN": "BYMONTH must be",
	// BYMONTHDAY.
	"FREQ=MONTHLY;BYMONTHDAY=0":   "BYMONTHDAY must be",
	"FREQ=MONTHLY;BYMONTHDAY=32":  "BYMONTHDAY must be",
	"FREQ=MONTHLY;BYMONTHDAY=-32": "BYMONTHDAY must be",
	"FREQ=WEEKLY;BYMONTHDAY=1":    "BYMONTHDAY cannot be used with FREQ=WEEKLY",
	// BYDAY.
	"FREQ=WEEKLY;BYDAY=XX":            "BYDAY must be",
	"FREQ=WEEKLY;BYDAY=MO,":           "BYDAY must be",
	"FREQ=WEEKLY;BYDAY=MON":           "BYDAY must be",
	"FREQ=MONTHLY;BYDAY=0MO":          "BYDAY must be",
	"FREQ=MONTHLY;BYDAY=+MO":          "BYDAY must be",
	"FREQ=WEEKLY;BYDAY=1MO":           "only in a monthly or yearly rule",
	"FREQ=DAILY;BYDAY=-1FR":           "only in a monthly or yearly rule",
	"FREQ=MONTHLY;BYDAY=6MO":          "from 1 to 5",
	"FREQ=MONTHLY;BYDAY=-6MO":         "from 1 to 5",
	"FREQ=YEARLY;BYMONTH=1;BYDAY=6MO": "from 1 to 5",
	"FREQ=YEARLY;BYDAY=54MO":          "from 1 to 53",
	"FREQ=YEARLY;BYDAY=-54MO":         "from 1 to 53",
	// BYSETPOS.
	"FREQ=MONTHLY;BYDAY=MO;BYSETPOS=0":      "BYSETPOS must be",
	"FREQ=MONTHLY;BYDAY=MO;BYSETPOS=367":    "BYSETPOS must be",
	"FREQ=MONTHLY;BYDAY=MO;BYSETPOS=-367":   "BYSETPOS must be",
	"FREQ=MONTHLY;BYSETPOS=1":               "BYSETPOS needs another",
	"FREQ=WEEKLY;BYDAY=MO,WE,FR;BYSETPOS=2": "only with FREQ=MONTHLY or FREQ=YEARLY",
	"FREQ=DAILY;BYDAY=MO;BYSETPOS=1":        "only with FREQ=MONTHLY or FREQ=YEARLY",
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
	// 500 bytes is the limit: a rule of exactly 500 is fine, 501 is not.
	long := "FREQ=MONTHLY;BYMONTHDAY=10" + strings.Repeat(",1", 237)
	require.Len(t, long, 500)
	assert.NoError(t, ValidateRule(long))

	err := ValidateRule(long + "1") // the last day becomes 11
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
	"tasks_ready_date_range": {
		validOneOff, func(f *TaskFields) { f.ReadyDate = ptr(Date(2201, 1, 1)) },
		"ready_date", "ready_date must be between 1900-01-01 and 2200-12-31",
	},
	"tasks_due_time_needs_due_date": {
		validOneOff, func(f *TaskFields) { f.HasDueTime = true },
		"due_time", "a due time needs a due date",
	},
}

// otherCases cover the rules that are not database constraints: the field
// limits, and the repeat rule itself.
var otherCases = map[string]fieldCase{
	"empty title": {
		validOneOff, func(f *TaskFields) { f.Title = "" },
		"title", "title is required",
	},
	"blank title": {
		validOneOff, func(f *TaskFields) { f.Title = " \t\n " },
		"title", "title is required",
	},
	"long title": {
		validOneOff, func(f *TaskFields) { f.Title = strings.Repeat("ü", 501) },
		"title", "title must be at most 500 characters",
	},
	"title with NUL": {
		validOneOff, func(f *TaskFields) { f.Title = "a\x00b" },
		"title", "title must not contain the NUL character",
	},
	"long description": {
		validOneOff, func(f *TaskFields) { f.Description = ptr(strings.Repeat("é", 20001)) },
		"description", "description must be at most 20,000 characters",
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

// tasksCheckConstraints reads the migrations in order and returns the names
// of the CHECK constraints on gray.tasks that the last one leaves in place.
// Each table's constraints are named after it, so gray.tasks's start with
// "tasks_".
func tasksCheckConstraints(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join("..", "..", "migrations", "*.up.sql"))
	require.NoError(t, err)
	require.NotEmpty(t, files, "no migrations found")
	sort.Strings(files)

	stmt := regexp.MustCompile(`(?is)\b(DROP\s+CONSTRAINT(?:\s+IF\s+EXISTS)?|CONSTRAINT)\s+(tasks_\w+)(\s+CHECK\b)?`)
	live := map[string]bool{}
	for _, file := range files {
		sql, err := os.ReadFile(file)
		require.NoError(t, err)
		for _, m := range stmt.FindAllStringSubmatch(string(sql), -1) {
			switch {
			case strings.HasPrefix(strings.ToUpper(m[1]), "DROP"):
				delete(live, m[2])
			case m[3] != "":
				live[m[2]] = true
			}
		}
	}
	var names []string
	for name := range live {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func TestEveryTaskCheckConstraintHasAValidation(t *testing.T) {
	names := tasksCheckConstraints(t)
	t.Logf("CHECK constraints on gray.tasks: %v", names)
	for _, name := range names {
		_, ok := constraintCases[name]
		assert.True(t, ok, "gray.tasks has CHECK constraint %s, but constraintCases has no case for it: "+
			"add a validation to ValidateTaskFields and a case here", name)
	}
	for name := range constraintCases {
		assert.Contains(t, names, name, "constraintCases has a case for %s, which no migration leaves in place", name)
	}
}
