package dates

import "strconv"

// leadForms are the leads a repeating task's --ready takes.
var leadForms = []string{"2d", "1w", "0d", "none"}

// maxLeadDays is the largest ready_lead_days the server keeps (the
// tasks_ready_lead_days_check constraint), which
// TestTheCLIsBoundsAreTheServers pins.
const maxLeadDays = 3660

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
	if n > maxLeadDays {
		return 0, false, leadError(input, "a lead can be at most "+strconv.Itoa(maxLeadDays)+" days (about 10 years)")
	}
	return n, false, nil
}
