package rules

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	rrule "github.com/teambition/rrule-go"
)

// Limits on a repeat rule (my calls). maxInterval keeps the next
// occurrence of every accepted rule near enough to compute.
const (
	maxRuleLength = 500
	maxInterval   = 1000
)

// Limits on a task's fields. The title and description limits are the
// plan's; the lead's is the tasks_ready_lead_days_check constraint's.
const (
	maxTitle         = 500
	maxDescription   = 20_000
	maxReadyLeadDays = 3660
)

// supportedParts are the rule parts a task's rule may use (spec 8.1), plus
// WKST, which RFC 5545 defines and the library honours.
var supportedParts = []string{"FREQ", "INTERVAL", "UNTIL", "BYDAY", "BYMONTHDAY", "BYMONTH", "BYSETPOS", "WKST"}

// unsupportedParts are the other parts RFC 5545 defines, each with the
// message that refuses it.
var unsupportedParts = map[string]string{
	"COUNT":     "COUNT is not supported: end a repeat with UNTIL and a date instead, such as UNTIL=20271231",
	"BYHOUR":    "BYHOUR is not supported: a task repeats on days, not at times of day",
	"BYMINUTE":  "BYMINUTE is not supported: a task repeats on days, not at times of day",
	"BYSECOND":  "BYSECOND is not supported: a task repeats on days, not at times of day",
	"BYWEEKNO":  "BYWEEKNO is not supported: use BYMONTH, BYMONTHDAY, BYDAY or BYSETPOS",
	"BYYEARDAY": "BYYEARDAY is not supported: use BYMONTH, BYMONTHDAY, BYDAY or BYSETPOS",
}

var weekdayCodes = []string{"MO", "TU", "WE", "TH", "FR", "SA", "SU"}

// ValidateRule accepts an RRULE value without DTSTART (spec 8.1). Its error
// says what is wrong in words fit to show the user.
//
// Accepted: FREQ of DAILY, WEEKLY, MONTHLY or YEARLY, with INTERVAL (1 to
// 1000), UNTIL (a date such as 20271231, or a UTC date-time such as
// 20271231T235959Z, inclusive of its calendar date), BYDAY, BYMONTHDAY,
// BYMONTH, BYSETPOS and WKST, each at most once, in capitals, in at most
// 500 characters. Refused besides: the "RRULE:" prefix and DTSTART, which
// the stored form leaves out; COUNT, because the anchor moves on every
// completion, so a count would restart; sub-daily frequencies and the
// parts that select times or week and year numbers; and what RFC 5545
// forbids, such as BYMONTHDAY in a weekly rule. Two further limits are this
// package's: a numbered weekday within a month (in a monthly rule, or a
// yearly rule with BYMONTH) must be from 1 to 5 or -5 to -1, since no month
// has more and the library fails on larger numbers; and BYSETPOS is used
// only in monthly and yearly rules, since in a daily or weekly rule it adds
// nothing BYDAY cannot say, and the library counts a weekly rule's first
// week from its anchor rather than from the week's start, which RFC 5545
// does not.
//
// A rule can be valid and yet never occur, such as the 31st of February;
// the functions that find occurrences then report none.
func ValidateRule(rule string) error {
	_, err := parseRule(rule)
	return err
}

// parseRule checks a rule as ValidateRule describes, then has the library
// parse it.
func parseRule(rule string) (*parsedRule, error) {
	parts, err := splitRule(rule)
	if err != nil {
		return nil, err
	}
	if err := checkParts(parts); err != nil {
		return nil, err
	}

	// The checks above admit only what the library parses, so these two
	// errors are not expected.
	opt, err := rrule.StrToROption(rule)
	if err != nil {
		return nil, fmt.Errorf("the repeat rule could not be read: %w", err)
	}
	// The library's own bounds checks. A fixed Dtstart keeps it from
	// reading the clock.
	check := *opt
	check.Dtstart = minDate
	if _, err := rrule.NewRRule(check); err != nil {
		return nil, fmt.Errorf("the repeat rule could not be read: %w", err)
	}

	p := &parsedRule{opt: *opt}
	if !opt.Until.IsZero() {
		y, m, d := opt.Until.UTC().Date()
		p.until = Date(y, m, d)
	}
	for _, name := range []string{"BYDAY", "BYMONTHDAY", "BYMONTH", "BYSETPOS"} {
		if _, ok := parts[name]; ok {
			p.hasBy = true
		}
	}
	return p, nil
}

// splitRule checks the rule's form and returns its parts by name.
func splitRule(rule string) (map[string]string, error) {
	if rule == "" {
		return nil, errors.New("the repeat rule is empty")
	}
	if len(rule) > maxRuleLength {
		return nil, fmt.Errorf("the repeat rule is longer than %d characters", maxRuleLength)
	}
	upper := strings.ToUpper(rule)
	if strings.Contains(upper, "DTSTART") {
		return nil, errors.New("the repeat rule must not contain DTSTART: a repeating task starts from its due date")
	}
	if strings.HasPrefix(upper, "RRULE:") {
		return nil, errors.New(`leave out the "RRULE:" prefix and give only the rule, such as FREQ=WEEKLY`)
	}
	for _, r := range rule {
		switch {
		case r >= 'A' && r <= 'Z', r >= '0' && r <= '9', strings.ContainsRune("=;,+-", r):
		case r >= 'a' && r <= 'z':
			return nil, errors.New("write the repeat rule in capital letters, such as FREQ=WEEKLY")
		default:
			return nil, fmt.Errorf("the repeat rule contains %q, which is not allowed: use only capital letters, digits and = ; , + -", r)
		}
	}

	parts := map[string]string{}
	for _, part := range strings.Split(rule, ";") {
		if part == "" {
			return nil, errors.New("the repeat rule has an empty part: check for a doubled or trailing semicolon")
		}
		name, value, found := strings.Cut(part, "=")
		if !found || name == "" {
			return nil, fmt.Errorf("each part of the repeat rule must be a name and a value, such as INTERVAL=2, but %q is not", part)
		}
		if msg, ok := unsupportedParts[name]; ok {
			return nil, errors.New(msg)
		}
		if !slices.Contains(supportedParts, name) {
			return nil, fmt.Errorf("%s is not a part of a repeat rule that can be used here; the parts are %s",
				name, strings.Join(supportedParts, ", "))
		}
		if _, dup := parts[name]; dup {
			return nil, fmt.Errorf("%s appears more than once in the repeat rule", name)
		}
		if value == "" {
			return nil, fmt.Errorf("%s has no value", name)
		}
		parts[name] = value
	}
	return parts, nil
}

// checkParts checks each part's value, and the combinations of parts.
func checkParts(parts map[string]string) error {
	freq := parts["FREQ"]
	switch freq {
	case "DAILY", "WEEKLY", "MONTHLY", "YEARLY":
	case "":
		return errors.New("the repeat rule needs a FREQ, such as FREQ=WEEKLY")
	case "HOURLY", "MINUTELY", "SECONDLY":
		return fmt.Errorf("FREQ=%s is not supported: a task repeats at most once a day", freq)
	default:
		return errors.New("FREQ must be DAILY, WEEKLY, MONTHLY or YEARLY")
	}
	monthlyOrYearly := freq == "MONTHLY" || freq == "YEARLY"

	if v, ok := parts["INTERVAL"]; ok {
		if n, ok := parseInt(v, false, 4); !ok || n < 1 || n > maxInterval {
			return fmt.Errorf("INTERVAL must be a whole number from 1 to %d", maxInterval)
		}
	}

	if v, ok := parts["UNTIL"]; ok {
		if !validUntil(v) {
			return errors.New("UNTIL must be a date such as 20271231, or a UTC date and time such as 20271231T235959Z")
		}
	}

	if v, ok := parts["BYMONTH"]; ok {
		if !eachItem(v, func(s string) bool {
			n, ok := parseInt(s, false, 2)
			return ok && n >= 1 && n <= 12
		}) {
			return errors.New("BYMONTH must be months from 1 to 12, separated by commas")
		}
	}

	if v, ok := parts["BYMONTHDAY"]; ok {
		if !eachItem(v, func(s string) bool {
			n, ok := parseInt(s, true, 2)
			return ok && n != 0 && n >= -31 && n <= 31
		}) {
			return errors.New("BYMONTHDAY must be days from 1 to 31 or from -31 to -1, separated by commas")
		}
		if freq == "WEEKLY" {
			return errors.New("BYMONTHDAY cannot be used with FREQ=WEEKLY")
		}
	}

	if v, ok := parts["BYDAY"]; ok {
		if err := checkByDay(v, freq, parts); err != nil {
			return err
		}
	}

	if v, ok := parts["BYSETPOS"]; ok {
		if !eachItem(v, func(s string) bool {
			n, ok := parseInt(s, true, 3)
			return ok && n != 0 && n >= -366 && n <= 366
		}) {
			return errors.New("BYSETPOS must be positions from 1 to 366 or from -366 to -1, separated by commas")
		}
		if !monthlyOrYearly {
			return errors.New("BYSETPOS can be used only with FREQ=MONTHLY or FREQ=YEARLY")
		}
		_, byDay := parts["BYDAY"]
		_, byMonthDay := parts["BYMONTHDAY"]
		_, byMonth := parts["BYMONTH"]
		if !byDay && !byMonthDay && !byMonth {
			return errors.New("BYSETPOS needs another BY part, such as BYDAY, to choose from")
		}
	}

	if v, ok := parts["WKST"]; ok {
		if !slices.Contains(weekdayCodes, v) {
			return errors.New("WKST must be one of MO, TU, WE, TH, FR, SA or SU")
		}
	}
	return nil
}

// checkByDay checks a BYDAY value: weekdays, each with an optional number
// such as 2MO (the second Monday) or -1FR (the last Friday).
func checkByDay(v, freq string, parts map[string]string) error {
	_, byMonth := parts["BYMONTH"]
	// Within a month, in a monthly rule or a yearly rule with BYMONTH, a
	// number counts that weekday in the month; otherwise in the year.
	withinMonth := freq == "MONTHLY" || freq == "YEARLY" && byMonth

	for _, item := range strings.Split(v, ",") {
		if len(item) < 2 || !slices.Contains(weekdayCodes, item[len(item)-2:]) {
			return errBadByDay
		}
		number := item[:len(item)-2]
		if number == "" {
			continue
		}
		n, ok := parseInt(number, true, 2)
		if !ok || n == 0 {
			return errBadByDay
		}
		switch {
		case freq != "MONTHLY" && freq != "YEARLY":
			return errors.New("a numbered weekday such as 2MO can be used only in a monthly or yearly rule")
		case withinMonth && (n < -5 || n > 5):
			return errors.New("in a monthly rule, or a yearly rule with BYMONTH, a numbered weekday must be numbered from 1 to 5 or from -5 to -1")
		case n < -53 || n > 53:
			return errors.New("in a yearly rule, a numbered weekday must be numbered from 1 to 53 or from -53 to -1")
		}
	}
	return nil
}

var errBadByDay = errors.New("BYDAY must be weekdays such as MO,WE,FR, each with an optional number such as 2MO or -1FR, separated by commas")

// validUntil reports whether v is a date (20271231) or a UTC date-time
// (20271231T235959Z) on the calendar.
func validUntil(v string) bool {
	var err error
	switch len(v) {
	case len("20060102"):
		_, err = time.Parse("20060102", v)
	case len("20060102T150405Z"):
		_, err = time.Parse("20060102T150405Z", v)
	default:
		return false
	}
	return err == nil
}

// eachItem reports whether every comma-separated item of v is valid.
func eachItem(v string, valid func(string) bool) bool {
	for _, item := range strings.Split(v, ",") {
		if !valid(item) {
			return false
		}
	}
	return true
}

// parseInt reads a decimal integer of 1 to maxDigits digits, with a leading
// + or - if signed.
func parseInt(s string, signed bool, maxDigits int) (int, bool) {
	negative := false
	if signed && s != "" && (s[0] == '+' || s[0] == '-') {
		negative = s[0] == '-'
		s = s[1:]
	}
	if s == "" || len(s) > maxDigits {
		return 0, false
	}
	n := 0
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
		n = n*10 + int(s[i]-'0')
	}
	if negative {
		n = -n
	}
	return n, true
}

// TaskFields are the fields of a task that ValidateTaskFields checks, as a
// request would set them once the defaults are applied. A nil pointer is a
// field with no value (null in the database).
type TaskFields struct {
	Title         string
	Description   *string
	Priority      int
	DueDate       *time.Time
	HasDueTime    bool
	ReadyDate     *time.Time
	ReadyLeadDays *int
	RRule         *string
	RepeatMode    *string
	OverdueMode   string
}

// FieldErrors maps a field's name on the wire to what is wrong with it.
type FieldErrors map[string][]string

func (e FieldErrors) add(field, msg string) {
	e[field] = append(e[field], msg)
}

// ValidateTaskFields checks a task's fields: the title and description
// limits, and every CHECK constraint on gray.tasks, so that the server can
// refuse a bad task with a message for each wrong field rather than a raw
// constraint name. It reports every problem, keyed by the wire's field
// names, and returns nil when there is none. A task repeats when it has a
// rule.
func ValidateTaskFields(f TaskFields) FieldErrors {
	errs := FieldErrors{}
	repeating := f.RRule != nil

	title := strings.TrimSpace(f.Title)
	switch {
	case title == "":
		errs.add("title", "title is required")
	case utf8.RuneCountInString(title) > maxTitle:
		errs.add("title", fmt.Sprintf("title must be at most %d characters", maxTitle))
	}
	if strings.ContainsRune(f.Title, 0) {
		errs.add("title", "title must not contain the NUL character")
	}

	if f.Description != nil {
		if utf8.RuneCountInString(*f.Description) > maxDescription {
			errs.add("description", "description must be at most 20,000 characters")
		}
		if strings.ContainsRune(*f.Description, 0) {
			errs.add("description", "description must not contain the NUL character")
		}
	}

	// tasks_priority_check
	if f.Priority < 1 || f.Priority > 4 {
		errs.add("priority", "priority must be 1, 2, 3 or 4")
	}

	// tasks_due_date_range, tasks_ready_date_range
	checkDateField(errs, "due_date", f.DueDate)
	checkDateField(errs, "ready_date", f.ReadyDate)

	// tasks_due_time_needs_due_date
	if f.HasDueTime && f.DueDate == nil {
		errs.add("due_time", "a due time needs a due date")
	}

	if repeating {
		// tasks_repeating_needs_due_date
		if f.DueDate == nil {
			errs.add("due_date", "a repeating task needs a due date")
		}
		if err := ValidateRule(*f.RRule); err != nil {
			errs.add("rrule", err.Error())
		}
		// tasks_repeating_needs_repeat_mode
		if f.RepeatMode == nil {
			errs.add("repeat_mode", "a repeating task needs a repeat_mode")
		}
		// tasks_ready_date_one_off_only
		if f.ReadyDate != nil {
			errs.add("ready_date", "a repeating task cannot have a ready_date; use ready_lead_days instead")
		}
	} else {
		// tasks_repeat_mode_repeating_only
		if f.RepeatMode != nil {
			errs.add("repeat_mode", "only a repeating task has a repeat_mode")
		}
		// tasks_ready_lead_days_repeating_only
		if f.ReadyLeadDays != nil {
			errs.add("ready_lead_days", "only a repeating task has ready_lead_days; a one-off task uses ready_date instead")
		}
		// tasks_bump_next_repeating_only
		if f.OverdueMode == OverdueBumpNext {
			errs.add("overdue_mode", "bump_next is only for a repeating task")
		}
	}

	// tasks_ready_lead_days_check
	if f.ReadyLeadDays != nil && (*f.ReadyLeadDays < 0 || *f.ReadyLeadDays > maxReadyLeadDays) {
		errs.add("ready_lead_days", fmt.Sprintf("ready_lead_days must be from 0 to %d", maxReadyLeadDays))
	}
	// tasks_repeat_mode_check
	if f.RepeatMode != nil && !slices.Contains(repeatModes, *f.RepeatMode) {
		errs.add("repeat_mode", "repeat_mode must be schedule, after_today or from_completion")
	}
	// tasks_overdue_mode_check
	if !slices.Contains(overdueModes, f.OverdueMode) {
		errs.add("overdue_mode", "overdue_mode must be stay, bump_today, bump_next or expire")
	}

	if len(errs) == 0 {
		return nil
	}
	return errs
}

// checkDateField checks that a date field, if set, is a date within the
// range the database allows.
func checkDateField(errs FieldErrors, field string, d *time.Time) {
	switch {
	case d == nil:
	case !isCivil(*d):
		errs.add(field, field+" must be a date without a time of day")
	case !inRange(*d):
		errs.add(field, fmt.Sprintf("%s must be between %s and %s",
			field, minDate.Format(time.DateOnly), maxDate.Format(time.DateOnly)))
	}
}
