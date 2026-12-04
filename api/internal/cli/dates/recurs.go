package dates

import (
	"strconv"
	"strings"
	"time"

	"github.com/eswan18/gray/api/wire"
)

// FirstDate and LastDate are the first and the last date a task may have:
// the server's bounds on a due date and a ready date (internal/rules),
// which TestTheCLIsBoundsAreTheServers pins.
var (
	FirstDate = fixedDate("1900-01-01")
	LastDate  = fixedDate("2200-12-31")
)

// fixedDate is the date s, written in the source, which must be one.
func fixedDate(s string) wire.Date {
	d, err := wire.ParseDate(s)
	if err != nil {
		panic(err)
	}
	return d
}

// EveryRecurs reports, for an --every preset that Every accepts, whether a
// task due on from would repeat at least once by LastDate: whether the
// preset's rule has an occurrence after from by then. The server accepts a
// longer interval, but such a task would never repeat, so gray does not
// offer it: the error says so. none, and anything Every refuses (Every says
// why), are no error here.
//
// The next occurrence is found as the iCalendar standard, and so the
// server, finds it (TestEveryRecursAgreesWithTheServer): a monthly or
// yearly rule keeps the due date's day, and a month or a year without that
// day is skipped, never moved to another day.
func EveryRecurs(input string, from wire.Date) error {
	rule, none, err := Every(input)
	if err != nil || none || from.IsZero() {
		return nil
	}
	next, ok := nextOccurrence(rule, from.Time())
	if ok && !next.After(LastDate.Time()) {
		return nil
	}
	why := "a task due " + from.String() + " would next be due "
	if ok {
		why += next.Format(time.DateOnly) + ", after "
	} else {
		why += "after "
	}
	return everyError(input, why+LastDate.String()+", the last date a task may have, so it would never repeat")
}

// nextOccurrence is the first occurrence after from of rule, one that Every
// makes, or !ok when there is none before year 10000.
func nextOccurrence(rule string, from time.Time) (time.Time, bool) {
	freq, interval, byDay, lastDay := "", 1, "", false
	for _, part := range strings.Split(rule, ";") {
		key, value, _ := strings.Cut(part, "=")
		switch key {
		case "FREQ":
			freq = value
		case "INTERVAL":
			if n, err := strconv.Atoi(value); err == nil {
				interval = n
			}
		case "BYDAY":
			byDay = value
		case "BYMONTHDAY":
			lastDay = value == "-1"
		}
	}
	end := time.Date(9999, 12, 31, 0, 0, 0, 0, time.UTC)
	switch {
	case freq == "DAILY":
		return from.AddDate(0, 0, interval), true
	case freq == "WEEKLY" && byDay == "":
		return from.AddDate(0, 0, 7*interval), true
	case freq == "WEEKLY":
		// A preset's weekdays have no interval: the next of them.
		for d := from.AddDate(0, 0, 1); d.Sub(from) <= 7*24*time.Hour; d = d.AddDate(0, 0, 1) {
			if strings.Contains(byDay, byDayCodes[(int(d.Weekday())+6)%7]) {
				return d, true
			}
		}
	case freq == "MONTHLY" && lastDay:
		// The last day of from's month, if from is before it, else of the
		// month interval months on, and so on.
		for k := 0; ; k += interval {
			first := time.Date(from.Year(), from.Month()+time.Month(k), 1, 0, 0, 0, 0, time.UTC)
			last := first.AddDate(0, 1, -1)
			switch {
			case last.After(end):
				return time.Time{}, false
			case last.After(from):
				return last, true
			}
		}
	case freq == "MONTHLY" || freq == "YEARLY":
		step := interval
		if freq == "YEARLY" {
			step = 12 * interval
		}
		for k := step; ; k += step {
			first := time.Date(from.Year(), from.Month()+time.Month(k), 1, 0, 0, 0, 0, time.UTC)
			if first.After(end) {
				return time.Time{}, false
			}
			if from.Day() <= first.AddDate(0, 1, -1).Day() {
				return time.Date(first.Year(), first.Month(), from.Day(), 0, 0, 0, 0, time.UTC), true
			}
		}
	}
	return time.Time{}, false
}
