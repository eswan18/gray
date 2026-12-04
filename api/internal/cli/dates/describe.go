package dates

import (
	"strconv"
	"strings"
	"time"

	"github.com/eswan18/gray/api/wire"
)

// dayWords are the weekdays as Describe names them, in byDayCodes' order.
var dayWords = []string{"Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"}

// unitWords are a FREQ's unit, one and many.
var unitWords = map[string][2]string{
	"DAILY": {"day", "days"}, "WEEKLY": {"week", "weeks"}, "MONTHLY": {"month", "months"}, "YEARLY": {"year", "years"},
}

// maxDescribedInterval is the largest INTERVAL Describe puts into words:
// four digits, as a preset's is.
const maxDescribedInterval = 9999

// Describe says in words what a repeat rule means for a task due on due,
// for a rule that --every could have made or one as plain: a FREQ of
// DAILY, WEEKLY, MONTHLY or YEARLY; at most an INTERVAL; on a weekly rule,
// a BYDAY of plain weekdays, each once; on a monthly one, BYMONTHDAY=-1.
// Each part comes once, written as Every writes it, in capitals, in any
// order. ok is false, and words "", for any other rule, which gray then
// shows as it is: Describe never says what a rule does not mean.
//
// A monthly or yearly rule repeats on its due date's day, and the iCalendar
// standard, which the server follows, skips a month or a year without that
// day rather than move to another: the words say so when a month the rule
// lands on has no such day (firstSkip), which only a due date on the 29th
// to the 31st, or on 29 February, can meet, and not every interval does.
// Without a due date such a rule's words cannot be sure, and it is not
// described.
//
//	FREQ=WEEKLY;INTERVAL=2                   every 2 weeks
//	FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR         every weekday
//	FREQ=WEEKLY;BYDAY=MO,WE,FR               every week on Mon, Wed and Fri
//	FREQ=MONTHLY;BYMONTHDAY=-1               every month on its last day
//	FREQ=MONTHLY, due 2027-01-31             every month on the 31st (months without a 31st are skipped)
//	FREQ=MONTHLY;INTERVAL=12, due 2027-01-31 every 12 months
//	FREQ=YEARLY, due 2028-02-29              every 29 February (leap years only)
func Describe(rule string, due wire.Date) (words string, ok bool) {
	p, ok := parsePlain(rule)
	if !ok {
		return "", false
	}
	if p.interval == 1 && len(p.days) == 5 && p.days[0] == 0 && p.days[4] == 4 {
		return "every weekday", true
	}
	if p.onTheDay() && due.IsZero() {
		return "", false
	}
	_, skips := p.firstSkip(due)
	if skips && p.freq == "YEARLY" {
		if p.interval == 1 {
			return "every 29 February (leap years only)", true
		}
		return "every " + strconv.Itoa(p.interval) + " years on 29 February (years without a 29 February are skipped)", true
	}
	unit := unitWords[p.freq]
	every := "every " + unit[0]
	if p.interval > 1 {
		every = "every " + strconv.Itoa(p.interval) + " " + unit[1]
	}
	switch {
	case len(p.days) > 0:
		names := make([]string, len(p.days))
		for i, d := range p.days {
			names[i] = dayWords[d]
		}
		every += " on " + joinAnd(names)
	case p.lastDay && p.interval == 1:
		every += " on its last day"
	case p.lastDay:
		every += " on the last day"
	case skips:
		nth := Ordinal(due.Day())
		every += " on the " + nth + " (months without a " + nth + " are skipped)"
	}
	return every, true
}

// plainRule is a rule Describe puts into words, read into its parts.
type plainRule struct {
	freq     string // DAILY, WEEKLY, MONTHLY or YEARLY
	interval int    // 1 when the rule has no INTERVAL
	days     []int  // a weekly rule's BYDAY, as indexes of byDayCodes, in order
	lastDay  bool   // a monthly rule's BYMONTHDAY=-1
}

// onTheDay reports whether p repeats on its due date's day of the month: a
// monthly rule without BYMONTHDAY=-1, or a yearly rule, which repeats on
// its due date's day and month. The iCalendar standard takes them from the
// due date because the rule names no day.
func (p plainRule) onTheDay() bool {
	return (p.freq == "MONTHLY" && !p.lastDay) || p.freq == "YEARLY"
}

// firstSkip is the first month after due that p lands on, when p repeats
// on due's day (onTheDay), and that has no such day: a month without the
// 29th to the 31st, or the February of a year that is not a leap year.
// ok is false when every month it lands on has the day, up to LastDate,
// the last date a task may have. The server gives no date after LastDate,
// so no later month is one a task could wait for; up to it, the months
// reach 2100 and 2200, which are not leap years. So every 4 years from a
// leap day skips 2100 when it lands on it, every 16 years from 2028 skips
// nothing, and every 12 months from 31 January lands only on Januaries.
func (p plainRule) firstSkip(due wire.Date) (month time.Time, ok bool) {
	if !p.onTheDay() || due.IsZero() || due.Day() <= 28 {
		return time.Time{}, false
	}
	step := p.interval
	if p.freq == "YEARLY" {
		step *= 12
	}
	last := LastDate.Time()
	for k := step; ; k += step {
		first := time.Date(due.Year(), due.Month()+time.Month(k), 1, 0, 0, 0, 0, time.UTC)
		switch {
		case first.After(last):
			return time.Time{}, false
		case first.AddDate(0, 1, -1).Day() < due.Day():
			return first, true
		}
	}
}

// parsePlain reads rule as Describe takes it (its comment says which rules
// those are): ok is false for any other rule.
func parsePlain(rule string) (p plainRule, ok bool) {
	if rule == "" || len(rule) > maxInput {
		return p, false
	}
	parts := map[string]string{}
	for _, part := range strings.Split(rule, ";") {
		key, value, found := strings.Cut(part, "=")
		if !found || value == "" {
			return p, false
		}
		if _, seen := parts[key]; seen {
			return p, false
		}
		parts[key] = value
	}
	p.freq = parts["FREQ"]
	if _, known := unitWords[p.freq]; !known {
		return p, false
	}
	p.interval = 1
	if v, given := parts["INTERVAL"]; given {
		n, ok := digits(v, 4)
		if !ok || n < 1 || n > maxDescribedInterval {
			return p, false
		}
		p.interval = n
	}
	if v, given := parts["BYDAY"]; given {
		if p.freq != "WEEKLY" {
			return p, false
		}
		var on [7]bool
		for _, code := range strings.Split(v, ",") {
			i := indexOf(byDayCodes, code)
			if i < 0 || on[i] {
				return p, false
			}
			on[i] = true
		}
		for i, set := range on {
			if set {
				p.days = append(p.days, i)
			}
		}
	}
	if v, given := parts["BYMONTHDAY"]; given {
		if p.freq != "MONTHLY" || v != "-1" {
			return p, false
		}
		p.lastDay = true
	}
	for key := range parts {
		switch key {
		case "FREQ", "INTERVAL", "BYDAY", "BYMONTHDAY":
		default:
			return p, false
		}
	}
	return p, true
}

// Ordinal is n as "1st", "2nd", "3rd", "4th", … "29th", "31st".
func Ordinal(n int) string {
	suffix := "th"
	switch {
	case n%100 >= 11 && n%100 <= 13:
	case n%10 == 1:
		suffix = "st"
	case n%10 == 2:
		suffix = "nd"
	case n%10 == 3:
		suffix = "rd"
	}
	return strconv.Itoa(n) + suffix
}

// indexOf is the index of s in list, or -1.
func indexOf(list []string, s string) int {
	for i, v := range list {
		if v == s {
			return i
		}
	}
	return -1
}

// joinAnd is "a", "a and b" or "a, b and c".
func joinAnd(items []string) string {
	if len(items) == 1 {
		return items[0]
	}
	return strings.Join(items[:len(items)-1], ", ") + " and " + items[len(items)-1]
}

// SkipWarning is the warning gray gives when it makes a task due on due
// repeat by rule, from --every or --rrule, and the rule will skip a month or
// a year it lands on that has no such day (firstSkip, as Describe says):
// "" when it skips none, as every 12 months from 31 January does. The task
// is made all the same, as the standard has it; the warning names what is
// skipped, the first month or year skipped, which may be far ahead (2100
// for every 4 years from 29 February 2028), and, for months, the rule that
// gives the last day of the same months instead.
//
// Only a rule Describe puts into words is warned of, since only such a
// rule's day is surely its due date's: a rule with any other part, such as
// BYMONTHDAY=15, BYDAY=-1FR or BYMONTH=3, can repeat on another day, and a
// warning that named the due date's would be false. Such a rule can skip
// months too (BYMONTHDAY=31), but gray does not put it into words, and
// says nothing of it either; show shows it as it is.
func SkipWarning(rule string, due wire.Date) string {
	p, ok := parsePlain(rule)
	if !ok {
		return ""
	}
	first, skips := p.firstSkip(due)
	switch {
	case !skips:
		return ""
	case p.freq == "YEARLY":
		return "warning: this task repeats on 29 February, so it repeats only in leap years (the first year it skips is " +
			strconv.Itoa(first.Year()) + ")"
	}
	nth := Ordinal(due.Day())
	instead := "--every month-end repeats on the last day of every month instead"
	if p.interval > 1 {
		n := strconv.Itoa(p.interval)
		instead = `--rrule "FREQ=MONTHLY;INTERVAL=` + n + `;BYMONTHDAY=-1" repeats every ` + n + " months on the last day instead"
	}
	return "warning: this task repeats on the " + nth + ", so it skips the months that have no " + nth +
		" (the first is " + first.Format("January 2006") + "); " + instead
}
