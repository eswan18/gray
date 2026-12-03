package dates

import (
	"strconv"
	"strings"

	"github.com/eswan18/gray/api/wire"
)

// LastDate is the last date a task may have: the server's bound on a due
// date and a ready date (internal/rules), which
// TestTheCLIsBoundsAreTheServers pins.
var LastDate = func() wire.Date {
	d, err := wire.ParseDate("2200-12-31")
	if err != nil {
		panic(err)
	}
	return d
}()

// EveryRecurs reports, for an --every preset that Every accepts, whether a
// task due on from would repeat at least once by LastDate: its first
// repeat is from plus the preset's interval (a week, for weekdays). The
// server accepts a longer interval, but such a task would never repeat, so
// gray does not offer it: the error says so. none, and anything Every
// refuses (Every says why), are no error here.
func EveryRecurs(input string, from wire.Date) error {
	rule, none, err := Every(input)
	if err != nil || none || from.IsZero() {
		return nil
	}
	freq, interval := "", 1
	for _, part := range strings.Split(rule, ";") {
		key, value, _ := strings.Cut(part, "=")
		switch key {
		case "FREQ":
			freq = value
		case "INTERVAL":
			if n, err := strconv.Atoi(value); err == nil {
				interval = n
			}
		}
	}
	var next wire.Date
	switch freq {
	case "DAILY":
		next, err = addDays(from, interval)
	case "WEEKLY":
		next, err = addDays(from, 7*interval)
	case "MONTHLY":
		next, err = addMonths(from, interval)
	case "YEARLY":
		next, err = addMonths(from, 12*interval)
	default:
		return nil
	}
	if err == nil && !next.Time().After(LastDate.Time()) {
		return nil
	}
	why := "a task due " + from.String() + " would next be due "
	if err == nil {
		why += next.String() + ", after "
	} else {
		why += "after "
	}
	return everyError(input, why+LastDate.String()+", the last date a task may have, so it would never repeat")
}
