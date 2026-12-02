// Package rules holds the date arithmetic of repeating tasks and the
// validation of a task's fields (spec section 8). It is pure: no I/O, no
// clock, and no other package of this module, so it can be tested
// exhaustively without a database. "Today" is always a parameter.
//
// A date is a time.Time at 00:00:00 UTC; Date builds one. Every function
// that takes a date refuses any other time.Time, including midnight in
// another zone, so a caller holding a local time gets an error rather than
// the day before or after.
//
// A repeat rule is an iCalendar RRULE value without DTSTART; the task's due
// date is its anchor. It is parsed and expanded by
// github.com/teambition/rrule-go, which follows RFC 5545: a monthly rule
// anchored on the 31st skips the months without one, and a yearly rule on
// 29 February recurs only in leap years.
package rules

import (
	"errors"
	"fmt"
	"time"

	rrule "github.com/teambition/rrule-go"
)

// Date returns the date y-m-d as this package represents it: 00:00 UTC.
// Like time.Date, it normalises a day outside the month.
func Date(year int, month time.Month, day int) time.Time {
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}

// The range of dates the database allows for a task (the tasks_due_date_range
// and tasks_ready_date_range constraints). No function here takes or returns
// a date outside it.
var (
	minDate = Date(1900, 1, 1)
	maxDate = Date(2200, 12, 31)
)

// shiftYears is how far the search moves every date it hands the library:
// nineteen whole 400-year cycles of the Gregorian calendar.
//
// The library looks for a rule's next occurrence until it finds one or
// passes the year 9999, and checks UNTIL only against occurrences it finds.
// So for a rule that can never occur, such as FREQ=MONTHLY;BYMONTH=2;
// BYMONTHDAY=31, it walks every day or month up to 9999, which from today
// takes tens of milliseconds and from 1900 more. Shifted, the last date
// allowed, 2200-12-31, falls in 9800, and no search walks more than about
// 500 years.
//
// The calendar repeats exactly every 400 years: 146,097 days, which is
// 20,871 weeks. Weekdays, leap years and the lengths of months, which is
// everything a rule can depend on, are the same after the shift, so the
// occurrences are the same dates shifted. TestShiftIsExact checks this
// against the library run without the shift.
const shiftYears = 19 * 400

// maxYields bounds the occurrences one search reads from the library. A
// rule yields at most one occurrence a day, since sub-daily rules and times
// of day are refused, and every occurrence the search reads lies within the
// range of dates, which holds 109,938 days. The bound is never reached; it
// is there so that a mistake in that reasoning ends in an error, not a hang.
const maxYields = 110_000

// maxRollOccurrences bounds the occurrences one FirstOnOrAfter search reads,
// far below maxYields. Roll-forward makes that search for many tasks in one
// request, and the search reads every occurrence from the due date on, so a
// dense rule with a due date long past reads one occurrence a day for
// decades. 20,000 is about 55 years of a daily rule; a task overdue longer
// than that, by that many occurrences, stays where it is, as a task whose
// rule has ended does. The densest valid rule reads 20,000 in a few
// milliseconds. A rule that never occurs reads none, and its search is
// bounded by the years it walks (shiftYears).
const maxRollOccurrences = 20_000

// errSearchLimit is searchUpTo's answer when it has read its limit of
// occurrences without passing lower.
var errSearchLimit = errors.New("rules: the occurrence search read its limit of occurrences")

// isCivil reports whether t is a date as this package represents it.
func isCivil(t time.Time) bool {
	return t.Location() == time.UTC &&
		t.Hour() == 0 && t.Minute() == 0 && t.Second() == 0 && t.Nanosecond() == 0
}

// inRange reports whether the date t lies within the range the database
// allows.
func inRange(t time.Time) bool {
	return !t.Before(minDate) && !t.After(maxDate)
}

// civilDate checks that the parameter called name is a date within the
// range and returns it.
func civilDate(name string, t time.Time) (time.Time, error) {
	if !isCivil(t) {
		return time.Time{}, fmt.Errorf("rules: %s %s is not a date: it must be 00:00 UTC", name, t)
	}
	if !inRange(t) {
		return time.Time{}, fmt.Errorf("rules: %s %s is outside %s to %s",
			name, t.Format(time.DateOnly), minDate.Format(time.DateOnly), maxDate.Format(time.DateOnly))
	}
	return t, nil
}

// parsedRule is a rule that ValidateRule accepts, ready to search.
type parsedRule struct {
	// opt is the rule as the library parsed it. Each search sets its
	// Dtstart and Until.
	opt rrule.ROption
	// last is the last date a search may return: the calendar date of the
	// rule's UNTIL, which is inclusive, if it has one, else the end of the
	// range of dates.
	last time.Time
	// hasBy is whether the rule has a BY* part, which pins it to calendar
	// days.
	hasBy bool
}

// firstAfter returns the first occurrence of the rule anchored at anchor
// that is strictly after lower, which must not be before anchor.
func (p *parsedRule) firstAfter(anchor, lower time.Time) (time.Time, bool, error) {
	return search(p.opt, anchor, lower, p.last)
}

// search returns the first occurrence, strictly after lower and not after
// end, of the rule opt anchored at anchor. All three are dates, and lower
// is not before anchor. ok is false when there is none.
//
// The library panics on some rules ValidateRule refuses. In case another
// slips through, a panic becomes an error.
func search(opt rrule.ROption, anchor, lower, end time.Time) (next time.Time, ok bool, err error) {
	next, ok, err = searchUpTo(opt, anchor, lower, end, maxYields)
	if errors.Is(err, errSearchLimit) {
		return time.Time{}, false, errors.New("rules: the occurrence search passed its bound")
	}
	return next, ok, err
}

// searchUpTo is search, reading at most limit occurrences; reading that
// many without passing lower is errSearchLimit. It first moves the anchor
// forward by whole periods of the rule (jumpAnchor), which changes no
// answer, so that a rule anchored long before lower is not read occurrence
// by occurrence from its anchor.
func searchUpTo(opt rrule.ROption, anchor, lower, end time.Time, limit int) (next time.Time, ok bool, err error) {
	return walk(opt, jumpAnchor(opt, anchor, lower), lower, end, limit)
}

// jumpAnchor returns the latest date, not after lower and not before
// anchor, from which the rule opt has the same occurrences after lower as
// from anchor. It is anchor moved forward by a whole number of the rule's
// periods, INTERVAL days, weeks, months or years, so that the periods the
// interval selects stay the same; and it keeps what the library takes from
// the anchor when the rule does not say it: the weekday of a weekly rule,
// the day of the month of a monthly one, and the day and month of a yearly
// one. Where the anchor's day does not exist in the period it would land in
// (the 31st, 29 February), it lands in the latest earlier period that has
// it, or stays.
//
// Why the occurrences after lower are the same: the library walks period by
// period from the anchor's, and each period's occurrences depend only on
// the period itself and the BY parts, except that those before the anchor
// are dropped. The new anchor's period is one the old anchor's walk also
// reaches, and every occurrence the new walk drops is before the new
// anchor, so not after lower. BYSETPOS counts within a whole month or year
// before that drop, and is refused in daily and weekly rules
// (ValidateRule), whose first period starts at the anchor itself.
// TestJumpChangesNoAnswer checks this against the plain walk.
func jumpAnchor(opt rrule.ROption, anchor, lower time.Time) time.Time {
	if !lower.After(anchor) {
		return anchor
	}
	n := max(opt.Interval, 1)
	switch opt.Freq {
	case rrule.DAILY, rrule.WEEKLY:
		period := n
		if opt.Freq == rrule.WEEKLY {
			period = 7 * n
		}
		// Whole days by Unix seconds: a time.Duration spans only about 292
		// years, less than the range of dates.
		days := int((lower.Unix() - anchor.Unix()) / 86400)
		return anchor.AddDate(0, 0, days/period*period)
	case rrule.MONTHLY:
		month := func(t time.Time) int { return t.Year()*12 + int(t.Month()) - 1 }
		for k := (month(lower) - month(anchor)) / n; k > 0; k-- {
			m := month(anchor) + k*n
			a := Date(m/12, time.Month(m%12+1), anchor.Day())
			if a.Day() == anchor.Day() && !a.After(lower) {
				return a
			}
		}
	case rrule.YEARLY:
		for k := (lower.Year() - anchor.Year()) / n; k > 0; k-- {
			a := Date(anchor.Year()+k*n, anchor.Month(), anchor.Day())
			if a.Day() == anchor.Day() && !a.After(lower) {
				return a
			}
		}
	}
	return anchor
}

// walk is searchUpTo from anchor as it is, reading every occurrence from
// it.
func walk(opt rrule.ROption, anchor, lower, end time.Time, limit int) (next time.Time, ok bool, err error) {
	if !lower.Before(end) {
		return time.Time{}, false, nil
	}
	defer func() {
		if r := recover(); r != nil {
			next, ok, err = time.Time{}, false, fmt.Errorf("rules: the recurrence library failed: %v", r)
		}
	}()

	opt.Dtstart = anchor.AddDate(shiftYears, 0, 0)
	opt.Until = end.AddDate(shiftYears, 0, 0)
	r, err := rrule.NewRRule(opt)
	if err != nil {
		return time.Time{}, false, fmt.Errorf("rules: %w", err)
	}
	shiftedLower := lower.AddDate(shiftYears, 0, 0)
	occurrence := r.Iterator()
	for range limit {
		v, more := occurrence()
		if !more {
			return time.Time{}, false, nil
		}
		if v.After(shiftedLower) {
			y, m, d := v.AddDate(-shiftYears, 0, 0).Date()
			return Date(y, m, d), true, nil
		}
	}
	return time.Time{}, false, errSearchLimit
}

// ruleForSearch parses a stored rule for one of the functions below.
func ruleForSearch(rule string) (*parsedRule, error) {
	p, err := parseRule(rule)
	if err != nil {
		return nil, fmt.Errorf("rules: invalid repeat rule: %w", err)
	}
	return p, nil
}

// NextOnSchedule is the next occurrence strictly after due (used by skip).
// ok is false when the rule has no further occurrence, which includes one
// after 2200-12-31.
func NextOnSchedule(rule string, due time.Time) (next time.Time, ok bool, err error) {
	p, err := ruleForSearch(rule)
	if err != nil {
		return time.Time{}, false, err
	}
	if due, err = civilDate("due", due); err != nil {
		return time.Time{}, false, err
	}
	return p.firstAfter(due, due)
}

// NextAfterCompletion is the due date after completing the occurrence due on
// due, per spec 8.2. ok is false when the rule has no further occurrence.
//
//   - RepeatSchedule: the next occurrence strictly after due, which may
//     still be before today.
//   - RepeatAfterToday: the first occurrence on due's schedule strictly
//     after the later of today and due, so a task completed early still
//     advances.
//   - RepeatFromCompletion: for a rule with no BY* part, the first
//     occurrence strictly after today of the rule anchored at today, which
//     may be before due; a rule with a BY* part behaves as
//     RepeatAfterToday.
func NextAfterCompletion(rule string, mode RepeatMode, due, today time.Time) (next time.Time, ok bool, err error) {
	p, err := ruleForSearch(rule)
	if err != nil {
		return time.Time{}, false, err
	}
	if due, err = civilDate("due", due); err != nil {
		return time.Time{}, false, err
	}
	if today, err = civilDate("today", today); err != nil {
		return time.Time{}, false, err
	}
	later := due
	if today.After(due) {
		later = today
	}
	switch mode {
	case RepeatSchedule:
		return p.firstAfter(due, due)
	case RepeatAfterToday:
		return p.firstAfter(due, later)
	case RepeatFromCompletion:
		if p.hasBy {
			return p.firstAfter(due, later)
		}
		return p.firstAfter(today, today)
	default:
		return time.Time{}, false, fmt.Errorf("rules: unknown repeat mode %q", mode)
	}
}

// FirstOnOrAfter is where an overdue task's due date moves to when it is
// rolled forward (spec 8.4).
//
// When today is after due, it is the first occurrence of the rule anchored
// at due that is on or after today, within the rule's UNTIL and the range of
// dates; ok is false when there is none, and the task should be left as it
// is. ok is false too when the search reads maxRollOccurrences occurrences
// without reaching today, so that no one search is long.
//
// When today is not after due, the task is not overdue and it returns due
// unchanged, with ok true, without consulting the rule: even when due is
// past the rule's UNTIL or is not itself an occurrence, it is the date the
// task is due, and a task that is not overdue never moves. Roll-forward
// calls it only for a due date before today.
func FirstOnOrAfter(rule string, due, today time.Time) (next time.Time, ok bool, err error) {
	p, err := ruleForSearch(rule)
	if err != nil {
		return time.Time{}, false, err
	}
	if due, err = civilDate("due", due); err != nil {
		return time.Time{}, false, err
	}
	if today, err = civilDate("today", today); err != nil {
		return time.Time{}, false, err
	}
	if !today.After(due) {
		return due, true, nil
	}
	next, ok, err = searchUpTo(p.opt, due, today.AddDate(0, 0, -1), p.last, maxRollOccurrences)
	if errors.Is(err, errSearchLimit) {
		return time.Time{}, false, nil
	}
	return next, ok, err
}
