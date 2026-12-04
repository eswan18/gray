package dates

import (
	"strconv"

	"github.com/eswan18/gray/api/wire"
)

// leadForms are the leads a repeating task's --ready takes.
var leadForms = []string{"2d", "1w", "0d", "none"}

// MaxLeadDays is the largest ready_lead_days the server keeps (the
// tasks_ready_lead_days_check constraint), which
// TestTheCLIsBoundsAreTheServers pins.
const MaxLeadDays = 3660

func leadError(input, why string) *Error {
	return &Error{Flag: "--ready", Input: input, Forms: leadForms, Why: why, noun: "a lead"}
}

// Lead reads a repeating task's --ready: how long before each due date it
// becomes ready, as Nd or Nw (N of 1 to 4 digits), in days, from 0 to
// 3660; or none (none is true). Case and white space around it do not
// matter. Anything else is an *Error.
func Lead(input string) (days int, isNone bool, err error) {
	s, ok := normalize(input)
	switch {
	case !ok || len(s) < 2:
		return 0, false, leadError(input, "")
	case s == "none":
		return 0, true, nil
	}
	n, ok := digits(s[:len(s)-1], 4)
	if !ok {
		return 0, false, leadError(input, "")
	}
	switch s[len(s)-1] {
	case 'd':
	case 'w':
		n *= 7
	default:
		return 0, false, leadError(input, "")
	}
	if n > MaxLeadDays {
		return 0, false, leadError(input, "a lead can be at most "+strconv.Itoa(MaxLeadDays)+" days (about 10 years)")
	}
	return n, false, nil
}

// LeadOf is the lead, in days, that makes a repeating task due on due
// ready on ready: due less ready. ok is false when no lead does: ready is
// after due, or more than MaxLeadDays before it.
func LeadOf(due, ready wire.Date) (days int, ok bool) {
	// Whole days by Unix seconds: a time.Duration spans only about 292
	// years, less than the range of dates.
	days = int((due.Time().Unix() - ready.Time().Unix()) / 86400)
	if days < 0 || days > MaxLeadDays {
		return 0, false
	}
	return days, true
}

// ReadyOn is the date a lead of days makes a task due on due ready: days
// before due. ok is false when that is before FirstDate, the first date a
// task may have.
func ReadyOn(due wire.Date, days int) (wire.Date, bool) {
	t := due.Time().AddDate(0, 0, -days)
	if t.Before(FirstDate.Time()) {
		return wire.Date{}, false
	}
	d, err := wire.NewDate(t.Year(), t.Month(), t.Day())
	return d, err == nil
}
