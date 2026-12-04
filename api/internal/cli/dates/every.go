package dates

import (
	"strconv"
	"strings"
)

// everyForms are the presets --every takes (design 6.3).
var everyForms = []string{"day", "week", "month", "year", "3d", "2w", "6m", "1y", "weekday", "mon,wed,fri",
	"month-end", "none"}

// maxInterval is the largest INTERVAL the server accepts (internal/rules),
// which TestTheCLIsBoundsAreTheServers pins; MaxInterval is it for typed
// entry's repeats.
const (
	maxInterval = 1000
	MaxInterval = maxInterval
)

// byDayCodes are the weekdays in a rule's order, Monday first.
var byDayCodes = []string{"MO", "TU", "WE", "TH", "FR", "SA", "SU"}

// frequencies are the units of a preset and their FREQ.
var frequencies = map[string]string{"day": "DAILY", "week": "WEEKLY", "month": "MONTHLY", "year": "YEARLY",
	"d": "DAILY", "w": "WEEKLY", "m": "MONTHLY", "y": "YEARLY"}

func everyError(input, why string) *Error {
	return &Error{Flag: "--every", Input: input, Forms: everyForms, Why: why, noun: "a repeat"}
}

// Every turns an --every preset into the repeat rule sent (design 6.3):
//
//   - day, week, month, year: FREQ=DAILY, WEEKLY, MONTHLY or YEARLY;
//   - Nd, Nw, Nm, Ny, N from 1 to 1000: that FREQ with INTERVAL=N, and no
//     INTERVAL for 1;
//   - weekday: FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR;
//   - weekday names joined by commas (mon,wed,fri; whole names too):
//     FREQ=WEEKLY;BYDAY= with each once, Monday first; all seven are
//     FREQ=DAILY;
//   - month-end: FREQ=MONTHLY;BYMONTHDAY=-1;
//   - none: no repeat (none is true).
//
// Case and white space around the value do not matter. Anything else is an
// *Error; a repeat rule given here says to use --rrule.
func Every(input string) (rule string, isNone bool, err error) {
	s, ok := normalize(input)
	switch {
	case !ok:
		return "", false, everyError(input, "")
	case s == "none":
		return "", true, nil
	case s == "weekday":
		return "FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR", false, nil
	case s == "month-end":
		return "FREQ=MONTHLY;BYMONTHDAY=-1", false, nil
	case strings.Contains(s, "=") || strings.HasPrefix(s, "rrule:") || strings.HasPrefix(s, "freq"):
		why := "that is a repeat rule, not a preset; send a rule as it is with --rrule"
		if rule := strings.TrimSpace(input); len(rule) <= maxQuoted {
			why += " " + strconv.Quote(rule)
		}
		return "", false, everyError(input, why)
	}
	if freq, ok := frequencies[s]; ok && len(s) > 1 {
		return "FREQ=" + freq, false, nil
	}
	if len(s) >= 2 {
		if freq, ok := frequencies[s[len(s)-1:]]; ok {
			if n, ok := digits(s[:len(s)-1], 4); ok {
				switch {
				case n < 1:
					return "", false, everyError(input, "the interval must be at least 1")
				case n > maxInterval:
					return "", false, everyError(input, "the interval can be at most "+strconv.Itoa(maxInterval))
				case n == 1:
					return "FREQ=" + freq, false, nil
				}
				return "FREQ=" + freq + ";INTERVAL=" + strconv.Itoa(n), false, nil
			}
		}
	}
	var on [7]bool
	for _, name := range strings.Split(s, ",") {
		wd, ok := weekdays[name]
		if !ok {
			return "", false, everyError(input, "")
		}
		on[(int(wd)+6)%7] = true // Monday first
	}
	var codes []string
	for i, set := range on {
		if set {
			codes = append(codes, byDayCodes[i])
		}
	}
	if len(codes) == len(byDayCodes) {
		// Every day of the week is every day.
		return "FREQ=DAILY", false, nil
	}
	return "FREQ=WEEKLY;BYDAY=" + strings.Join(codes, ","), false, nil
}
