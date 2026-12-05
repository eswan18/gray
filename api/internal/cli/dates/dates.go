package dates

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/eswan18/gray/api/wire"
)

// dateForms are the forms --due takes (design 6.2), which are the forms
// typed entry's due takes (typed entry design 5.4, 7.7): one date grammar.
var dateForms = []string{"today (tod)", "tomorrow (tom)", "yesterday", "a weekday (mon … sun)",
	"apr 15 or 15 apr (with a year: apr 15 2027)", "4/15 (4/15/2027)", "+3d", "+2w", "+1m", "+1y", "2026-12-05",
	"12-05", "none"}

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

// months are the names of the months, three letters and whole (may is
// both).
var months = map[string]time.Month{
	"jan": time.January, "january": time.January, "feb": time.February, "february": time.February,
	"mar": time.March, "march": time.March, "apr": time.April, "april": time.April, "may": time.May,
	"jun": time.June, "june": time.June, "jul": time.July, "july": time.July, "aug": time.August,
	"august": time.August, "sep": time.September, "september": time.September, "oct": time.October,
	"october": time.October, "nov": time.November, "november": time.November, "dec": time.December,
	"december": time.December,
}

// WeekdayName reads name, three letters or whole, ignoring the case of
// ASCII letters, as a day of the week.
func WeekdayName(name string) (time.Weekday, bool) {
	s, ok := lowerWord(name)
	if !ok {
		return 0, false
	}
	wd, ok := weekdays[s]
	return wd, ok
}

// shortcut is a date as written, before today is known.
type shortcut struct {
	kind             shortcutKind
	year, month, day int          // absolute: the date, its year from 0 to 9999; monthDay: month and day
	days             int          // relDays: days after today (yesterday is -1)
	months           int          // relMonths: months after today, the day held to the month's length
	weekday          time.Weekday // weekday: the next one strictly after today
}

type shortcutKind int

const (
	absolute shortcutKind = iota
	relDays
	relMonths
	weekday
	monthDay // the next such day not before today
)

// DateShape says what DateWords found at the start of some words.
type DateShape int

const (
	NotADate   DateShape = iota // the words do not begin a date
	ADate                       // they begin one: DateRead.Date.On gives it
	NoSuchDate                  // they are shaped like one but name no day: DateRead.Why says why
)

// Why a date's words, shaped like a date, name no day.
const (
	NoSuchDay = "no-such-day" // a month outside 1 to 12, or a day the month lacks
	TooFar    = "too-far"     // a +N of more than 4 digits
)

// Written is a date as written, read without today: a date, or one
// relative to today.
type Written struct{ sc shortcut }

// Relative reports whether w depends on today.
func (w Written) Relative() bool { return w.sc.kind != absolute }

// errNoToday and errYear are On's errors that are not errPast.
var (
	errNoToday = errors.New("it is relative to today, which is not known")
	errYear    = errors.New("the year must be from 0001 to 9999")
)

// On is the date w names when today is today, the account's date: a date
// relative to today needs one, and a result before 0001-01-01 or after
// 9999-12-31, which cannot be written, is an error that says so.
func (w Written) On(today wire.Date) (wire.Date, error) {
	sc := w.sc
	if sc.kind == absolute {
		d, err := wire.NewDate(sc.year, time.Month(sc.month), sc.day)
		if err != nil {
			return wire.Date{}, errYear
		}
		return d, nil
	}
	if today.IsZero() {
		return wire.Date{}, errNoToday
	}
	switch sc.kind {
	case relDays:
		return addDays(today, sc.days)
	case relMonths:
		return addMonths(today, sc.months)
	case weekday:
		ahead := (int(sc.weekday) - int(today.Time().Weekday()) + 7) % 7
		if ahead == 0 {
			ahead = 7
		}
		return addDays(today, ahead)
	}
	return nextMonthDay(today, time.Month(sc.month), sc.day)
}

// DateRead is what DateWords read.
type DateRead struct {
	Shape DateShape
	// Words is how many words the date takes, or would take when it names
	// no day: from 1 to 3, and 0 when the words do not begin a date.
	Words int
	// Date is the date as written, for ADate.
	Date Written
	// Why is NoSuchDay or TooFar, and Detail what is wrong, in words (there
	// is no 30 February), for NoSuchDate.
	Why, Detail string
}

// DateWords reads a date at the start of words (typed entry design 5.4),
// by the shapes of its words alone, needing no today. Letters compare
// without regard to ASCII case, and a word holding anything but printable
// ASCII is no part of a date. The forms, first match taken:
//
//   - MONTH DAY [YEAR] and DAY MONTH [YEAR]: a month's name, three letters
//     or whole; DAY one or two digits; YEAR, when the next word is four
//     digits, taken with it;
//   - one word: today or tod, tomorrow or tom, yesterday; a weekday, three
//     letters or whole; +N and d, w, m or y, N one or more digits;
//     YYYY-MM-DD; MM-DD; M/D or M/D/YYYY, M and D one or two digits.
//
// A form without a year is the first such date on or after today; a
// weekday the first strictly after it. Words shaped so that name no day (a
// month outside 1 to 12, a day the month lacks, which for a form without a
// year means a leap year's month, or a +N of more than 4 digits) are
// NoSuchDate. A date that falls outside the range a caller allows is the
// caller's to check, with On.
func DateWords(words []string) DateRead {
	var lw []string
	for _, w := range words {
		if len(lw) == 3 {
			break
		}
		s, ok := lowerWord(w)
		if !ok {
			break
		}
		lw = append(lw, s)
	}
	if len(lw) == 0 {
		return DateRead{}
	}
	if len(lw) >= 2 {
		if m, ok := months[lw[0]]; ok {
			if d, ok := digits(lw[1], 2); ok {
				return withYear(int(m), d, lw[2:], 2)
			}
		}
		if d, ok := digits(lw[0], 2); ok {
			if m, ok := months[lw[1]]; ok {
				return withYear(int(m), d, lw[2:], 2)
			}
		}
	}
	return oneWord(lw[0])
}

// withYear is month m and day d, read from n words, and the year in the
// next word of rest when it is four digits.
func withYear(m, d int, rest []string, n int) DateRead {
	if len(rest) > 0 && len(rest[0]) == 4 {
		if y, ok := digits(rest[0], 4); ok {
			return dated(shortcut{kind: absolute, year: y, month: m, day: d}, n+1)
		}
	}
	return dated(shortcut{kind: monthDay, month: m, day: d}, n)
}

// dated is sc, a date or a month-day read from n words, checked: a month
// and a day that name no day are NoSuchDate.
func dated(sc shortcut, n int) DateRead {
	y := 0 // any year: a month-day may be 29 February
	if sc.kind == absolute {
		y = sc.year
	}
	if why := checkMonthDay(sc.month, sc.day, y); why != "" {
		return DateRead{Shape: NoSuchDate, Words: n, Why: NoSuchDay, Detail: why}
	}
	return DateRead{Shape: ADate, Words: n, Date: Written{sc}}
}

// oneWord reads s, one lower-case word, as a date's one-word forms.
func oneWord(s string) DateRead {
	relative := func(sc shortcut) DateRead { return DateRead{Shape: ADate, Words: 1, Date: Written{sc}} }
	switch s {
	case "today", "tod":
		return relative(shortcut{kind: relDays})
	case "tomorrow", "tom":
		return relative(shortcut{kind: relDays, days: 1})
	case "yesterday":
		return relative(shortcut{kind: relDays, days: -1})
	}
	if wd, ok := weekdays[s]; ok {
		return relative(shortcut{kind: weekday, weekday: wd})
	}
	// A plus and a shortcut's body, by the one rule a label's name is held
	// to too (IsShortcutBody): always a date, or one too far to accept.
	if s != "" && s[0] == '+' && IsShortcutBody(s[1:]) {
		body := s[1 : len(s)-1]
		if len(body) > maxShortcutDigits {
			return DateRead{Shape: NoSuchDate, Words: 1, Why: TooFar,
				Detail: "a shortcut has at most " + strconv.Itoa(maxShortcutDigits) + " digits"}
		}
		n, _ := digits(body, maxShortcutDigits)
		switch s[len(s)-1] {
		case 'd':
			return relative(shortcut{kind: relDays, days: n})
		case 'w':
			return relative(shortcut{kind: relDays, days: 7 * n})
		case 'm':
			return relative(shortcut{kind: relMonths, months: n})
		}
		return relative(shortcut{kind: relMonths, months: 12 * n})
	}
	if len(s) == len("2006-01-02") && s[4] == '-' && s[7] == '-' {
		y, ok1 := digits(s[:4], 4)
		m, ok2 := digits(s[5:7], 2)
		d, ok3 := digits(s[8:], 2)
		if ok1 && ok2 && ok3 && len(s[5:7]) == 2 && len(s[8:]) == 2 {
			return dated(shortcut{kind: absolute, year: y, month: m, day: d}, 1)
		}
		return DateRead{}
	}
	if len(s) == len("01-02") && s[2] == '-' {
		m, ok1 := digits(s[:2], 2)
		d, ok2 := digits(s[3:], 2)
		if ok1 && ok2 && len(s[:2]) == 2 && len(s[3:]) == 2 {
			return dated(shortcut{kind: monthDay, month: m, day: d}, 1)
		}
		return DateRead{}
	}
	if parts := strings.Split(s, "/"); len(parts) == 2 || len(parts) == 3 {
		m, ok1 := digits(parts[0], 2)
		d, ok2 := digits(parts[1], 2)
		if !ok1 || !ok2 {
			return DateRead{}
		}
		if len(parts) == 2 {
			return dated(shortcut{kind: monthDay, month: m, day: d}, 1)
		}
		if y, ok := digits(parts[2], 4); ok && len(parts[2]) == 4 {
			return dated(shortcut{kind: absolute, year: y, month: m, day: d}, 1)
		}
	}
	return DateRead{}
}

// dateError is Parse's error for input, with why ("" for not understood).
func dateError(input, why string) *Error {
	return &Error{Flag: "--due", Input: input, Forms: dateForms, Why: why, noun: "a date"}
}

// readInput reads input, a flag's value, as a date's words: case and white
// space around and between them do not matter, white space being typed
// entry's (its design 5.1: Unicode's White_Space, as unicode.IsSpace gives
// it), so that --due takes a date as typed due does (its design 7.7). Each
// word must be printable ASCII. isNone is true for none. The words must be
// one date, whole.
func readInput(input string) (dr DateRead, isNone bool, err *Error) {
	if len(input) > maxInput {
		return DateRead{}, false, dateError(input, "")
	}
	words := strings.FieldsFunc(input, unicode.IsSpace)
	if len(words) == 1 {
		if s, ok := lowerWord(words[0]); ok && s == "none" {
			return DateRead{}, true, nil
		}
	}
	dr = DateWords(words)
	switch {
	case dr.Shape == NoSuchDate && dr.Why == TooFar:
		return DateRead{}, false, dateError(input, "")
	case dr.Shape == NoSuchDate:
		return DateRead{}, false, dateError(input, dr.Detail)
	case dr.Shape == NotADate || dr.Words != len(words):
		return DateRead{}, false, dateError(input, "")
	}
	return dr, false, nil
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
// account's date from GET /me (design 6.2), as DateWords reads a typed
// date (typed entry design 7.7), the whole value one date:
//
//   - today or tod, tomorrow or tom, yesterday;
//   - mon … sun, or the whole names: the next such day strictly after
//     today, so "fri" on a Friday is a week away;
//   - apr 15 or 15 apr, the months three letters or whole, and 4/15: the
//     next such date that is not before today; with a year (apr 15 2027,
//     15 apr 2027, 4/15/2027), that date;
//   - +Nd, +Nw, +Nm, +Ny, with N of 1 to 4 digits: that long after today.
//     Months and years keep the day of the month, held to the month's last
//     day (31 January +1m is 28 or 29 February);
//   - YYYY-MM-DD: that date, which must exist;
//   - MM-DD: the next such date that is not before today, within 8 years,
//     which reaches the next 29 February from any day;
//   - none: no date (none is true).
//
// Case and white space around and between the words do not matter.
// Anything else is an *Error naming --due (WithFlag names another), as is a
// date before 0001-01-01 or after 9999-12-31, or a shortcut with no today.
// A date the server's range does not hold (1900 to 2200) is the server's to
// refuse.
func Parse(input string, today wire.Date) (d wire.Date, isNone bool, err error) {
	dr, none, e := readInput(input)
	switch {
	case e != nil:
		return wire.Date{}, false, e
	case none:
		return wire.Date{}, true, nil
	}
	d, err = dr.Date.On(today)
	if err != nil {
		return wire.Date{}, false, dateError(input, err.Error())
	}
	return d, false, nil
}

// NeedsToday reports whether Parse needs today for input, so that a command
// asks GET /me only then: true for the dates relative to today, and false
// for none, a full date and anything Parse refuses whatever today is.
func NeedsToday(input string) bool {
	dr, none, err := readInput(input)
	return err == nil && !none && dr.Date.Relative()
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
