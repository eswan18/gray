package dates

import (
	"fmt"
	"time"

	"github.com/eswan18/gray/api/wire"
)

// dateForms are the forms --due takes (design 6.2).
var dateForms = []string{"today", "tomorrow", "yesterday", "a weekday (mon … sun)", "+3d", "+2w", "+1m", "+1y",
	"2026-12-05", "12-05", "none"}

// maxShortcutDigits is the most digits of N in +Nd, +Nw, +Nm and +Ny.
const maxShortcutDigits = 4

// IsShortcutBody reports whether s, exactly as given, is shaped like what
// follows the plus of +Nd, +Nw, +Nm and +Ny: one or more ASCII digits, of
// any number, not only up to maxShortcutDigits, and then one of d, w, m or
// y, in either case. A plus and such a body is always a date, or a date too
// far to accept, never anything else, so a label may not be named so:
// gray label add and rename refuse it, as the server does
// (rules.IsDateShortcutName, which TestIsShortcutBodyIsTheServersRule holds
// this to).
func IsShortcutBody(s string) bool {
	if len(s) < 2 || !shortcutUnit(s[len(s)-1]) {
		return false
	}
	for i := range len(s) - 1 {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// shortcutUnit reports whether c is the unit of a shortcut, in either case.
func shortcutUnit(c byte) bool {
	switch c {
	case 'd', 'D', 'w', 'W', 'm', 'M', 'y', 'Y':
		return true
	}
	return false
}

// weekdays are the names of the days, three letters and whole.
var weekdays = map[string]time.Weekday{
	"sun": time.Sunday, "sunday": time.Sunday, "mon": time.Monday, "monday": time.Monday,
	"tue": time.Tuesday, "tuesday": time.Tuesday, "wed": time.Wednesday, "wednesday": time.Wednesday,
	"thu": time.Thursday, "thursday": time.Thursday, "fri": time.Friday, "friday": time.Friday,
	"sat": time.Saturday, "saturday": time.Saturday,
}

// shortcut is a date input as read, before today is known.
type shortcut struct {
	kind    shortcutKind
	date    wire.Date    // absolute
	days    int          // relDays: days after today (yesterday is -1)
	months  int          // relMonths: months after today, the day held to the month's length
	weekday time.Weekday // weekday: the next one strictly after today
	month   time.Month   // monthDay: the next such day not before today
	day     int
}

type shortcutKind int

const (
	none shortcutKind = iota
	absolute
	relDays
	relMonths
	weekday
	monthDay
)

// dateError is Parse's error for input, with why ("" for not understood).
func dateError(input, why string) *Error {
	return &Error{Flag: "--due", Input: input, Forms: dateForms, Why: why, noun: "a date"}
}

// read reads input as one of the date forms, without today.
func read(input string) (shortcut, *Error) {
	s, ok := normalize(input)
	if !ok {
		return shortcut{}, dateError(input, "")
	}
	switch s {
	case "none":
		return shortcut{kind: none}, nil
	case "today":
		return shortcut{kind: relDays}, nil
	case "tomorrow":
		return shortcut{kind: relDays, days: 1}, nil
	case "yesterday":
		return shortcut{kind: relDays, days: -1}, nil
	}
	if wd, ok := weekdays[s]; ok {
		return shortcut{kind: weekday, weekday: wd}, nil
	}
	if len(s) >= 3 && s[0] == '+' {
		n, ok := digits(s[1:len(s)-1], maxShortcutDigits)
		if !ok {
			return shortcut{}, dateError(input, "")
		}
		switch s[len(s)-1] {
		case 'd':
			return shortcut{kind: relDays, days: n}, nil
		case 'w':
			return shortcut{kind: relDays, days: 7 * n}, nil
		case 'm':
			return shortcut{kind: relMonths, months: n}, nil
		case 'y':
			return shortcut{kind: relMonths, months: 12 * n}, nil
		}
		return shortcut{}, dateError(input, "")
	}
	if len(s) == len("2006-01-02") && s[4] == '-' && s[7] == '-' {
		y, ok1 := digits(s[:4], 4)
		m, ok2 := digits(s[5:7], 2)
		d, ok3 := digits(s[8:], 2)
		if !ok1 || !ok2 || !ok3 {
			return shortcut{}, dateError(input, "")
		}
		if why := checkMonthDay(m, d, y); why != "" {
			return shortcut{}, dateError(input, why)
		}
		date, err := wire.NewDate(y, time.Month(m), d)
		if err != nil {
			return shortcut{}, dateError(input, "the year must be from 0001 to 9999")
		}
		return shortcut{kind: absolute, date: date}, nil
	}
	if len(s) == len("01-02") && s[2] == '-' {
		m, ok1 := digits(s[:2], 2)
		d, ok2 := digits(s[3:], 2)
		if !ok1 || !ok2 {
			return shortcut{}, dateError(input, "")
		}
		if why := checkMonthDay(m, d, 0); why != "" {
			return shortcut{}, dateError(input, why)
		}
		return shortcut{kind: monthDay, month: time.Month(m), day: d}, nil
	}
	return shortcut{}, dateError(input, "")
}

// checkMonthDay says what is wrong with month m and day d of year y (0:
// any year, so 29 February is a day), or "".
func checkMonthDay(m, d, y int) string {
	switch {
	case m < 1 || m > 12:
		return fmt.Sprintf("there is no month %d", m)
	case d < 1:
		return "there is no day 0"
	case y == 0 && d > daysIn(2000, time.Month(m)): // 2000 was a leap year
		return fmt.Sprintf("there is no %d %s", d, time.Month(m))
	case y != 0 && d > daysIn(y, time.Month(m)):
		return fmt.Sprintf("%04d-%02d-%02d is not a date (%s %04d has %d days)", y, m, d, time.Month(m), y,
			daysIn(y, time.Month(m)))
	}
	return ""
}

// daysIn is the number of days in month of year, on the civil calendar.
func daysIn(year int, month time.Month) int {
	return time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

// Parse reads a --due or (one-off) --ready value against today, the
// account's date from GET /me (design 6.2):
//
//   - today, tomorrow, yesterday;
//   - mon … sun, or the whole names: the next such day strictly after
//     today, so "fri" on a Friday is a week away;
//   - +Nd, +Nw, +Nm, +Ny, with N of 1 to 4 digits: that long after today.
//     Months and years keep the day of the month, held to the month's last
//     day (31 January +1m is 28 or 29 February);
//   - YYYY-MM-DD: that date, which must exist;
//   - MM-DD: the next such date that is not before today, within 8 years,
//     which reaches the next 29 February from any day;
//   - none: no date (none is true).
//
// Case and white space around the value do not matter. Anything else is an
// *Error naming --due (WithFlag names another), as is a date before
// 0001-01-01 or after 9999-12-31, or a shortcut with no today. A date the
// server's range does not hold (1900 to 2200) is the server's to refuse.
func Parse(input string, today wire.Date) (d wire.Date, isNone bool, err error) {
	sc, e := read(input)
	if e != nil {
		return wire.Date{}, false, e
	}
	switch sc.kind {
	case none:
		return wire.Date{}, true, nil
	case absolute:
		return sc.date, false, nil
	}
	if today.IsZero() {
		return wire.Date{}, false, dateError(input, "it is relative to today, which is not known")
	}
	var result wire.Date
	switch sc.kind {
	case relDays:
		result, err = addDays(today, sc.days)
	case relMonths:
		result, err = addMonths(today, sc.months)
	case weekday:
		ahead := (int(sc.weekday) - int(today.Time().Weekday()) + 7) % 7
		if ahead == 0 {
			ahead = 7
		}
		result, err = addDays(today, ahead)
	case monthDay:
		result, err = nextMonthDay(today, sc.month, sc.day)
	}
	if err != nil {
		return wire.Date{}, false, dateError(input, err.Error())
	}
	return result, false, nil
}

// NeedsToday reports whether Parse needs today for input, so that a command
// asks GET /me only then: true for the shortcuts relative to today, and
// false for none, a full date and anything Parse refuses whatever today
// is.
func NeedsToday(input string) bool {
	sc, err := read(input)
	return err == nil && sc.kind != none && sc.kind != absolute
}

// errPast is a result after 9999-12-31 or before 0001-01-01.
type errPast struct{ before bool }

func (e errPast) Error() string {
	if e.before {
		return "that is before 0001-01-01"
	}
	return "that is after 9999-12-31"
}

// addDays is d plus n days, on the civil calendar: midnight UTC, where
// every day has 24 hours.
func addDays(d wire.Date, n int) (wire.Date, error) {
	t := time.Date(d.Year(), d.Month(), d.Day()+n, 0, 0, 0, 0, time.UTC)
	return makeDate(t.Year(), t.Month(), t.Day())
}

// addMonths is d plus n months, its day held to the target month's last.
// (time.AddDate would carry 31 January plus a month into March.)
func addMonths(d wire.Date, n int) (wire.Date, error) {
	total := d.Year()*12 + int(d.Month()) - 1 + n
	y, m := total/12, time.Month(total%12+1)
	if y > 9999 {
		return wire.Date{}, errPast{}
	}
	return makeDate(y, m, min(d.Day(), daysIn(y, m)))
}

// nextMonthDay is the first month-day not before today, trying today's
// year and the 8 after it.
func nextMonthDay(today wire.Date, m time.Month, day int) (wire.Date, error) {
	for y := today.Year(); y <= today.Year()+8 && y <= 9999; y++ {
		if day > daysIn(y, m) {
			continue
		}
		if c := time.Date(y, m, day, 0, 0, 0, 0, time.UTC); !c.Before(today.Time()) {
			return makeDate(y, m, day)
		}
	}
	return wire.Date{}, errPast{}
}

// makeDate is the wire.Date y-m-d, or errPast outside years 1 to 9999.
func makeDate(y int, m time.Month, d int) (wire.Date, error) {
	if y < 1 {
		return wire.Date{}, errPast{before: true}
	}
	if y > 9999 {
		return wire.Date{}, errPast{}
	}
	return wire.NewDate(y, m, d)
}
