package render

import (
	"time"

	"github.com/eswan18/gray/api/wire"
)

// DueLabel is how a due date is shown beside today, the account's date:
// "today", "tomorrow" and "yesterday" by name; two to six days ahead, the
// short weekday ("Thu"); otherwise, in today's year, the month and day
// ("Dec 8"); otherwise the date ("2027-04-15"). Dates are civil, so a day
// is a day whatever a time zone's clocks did. With no today, the date.
func DueLabel(due, today wire.Date) string {
	if due.IsZero() || today.IsZero() {
		return due.String()
	}
	switch n := dayNumber(due) - dayNumber(today); {
	case n == 0:
		return "today"
	case n == 1:
		return "tomorrow"
	case n == -1:
		return "yesterday"
	case n >= 2 && n <= 6:
		return due.Time().Weekday().String()[:3]
	case due.Year() == today.Year():
		return due.Time().Format("Jan 2")
	}
	return due.String()
}

// dayNumber counts days from 1970-01-01 to d. Date.Time is midnight UTC,
// where every day has 86,400 seconds.
func dayNumber(d wire.Date) int64 { return d.Time().Unix() / 86400 }

// Timestamp is t as gray shows it: "2006-01-02 15:04" in the account's
// zone, or in UTC with " UTC" after it when the zone is not known (nil).
func Timestamp(t time.Time, loc *time.Location) string {
	if loc == nil {
		return t.UTC().Format("2006-01-02 15:04") + " UTC"
	}
	return t.In(loc).Format("2006-01-02 15:04")
}
