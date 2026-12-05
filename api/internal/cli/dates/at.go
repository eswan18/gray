package dates

import (
	"fmt"
	"strings"

	"github.com/eswan18/gray/api/wire"
)

// atForms are the values --at takes (typed entry design 7.7): every time
// typed entry's due takes, and none.
var atForms = []string{"14:30 or 9:30 (24-hour)", "2pm", "2:30pm", "12am", "noon", "none"}

func atError(input, why string) *Error {
	return &Error{Flag: "--at", Input: input, Forms: atForms, Why: why, noun: "a time"}
}

// TimeShape says what TimeWord found.
type TimeShape int

const (
	NotATime   TimeShape = iota // the word is not shaped like a time
	ATime                       // it is a time
	NoSuchTime                  // it is shaped like one but names none: 25:00, 13pm
)

// TimeWord reads one word as a time of day (typed entry design 5.4),
// comparing am, pm and noon without regard to ASCII case:
//
//   - H:MM or HH:MM, 24-hour, H from 0 to 23 and MM from 00 to 59;
//   - H or H:MM and am or pm, with no space, H from 1 to 12 (12am is
//     00:MM, 12pm 12:MM);
//   - noon, 12:00.
//
// A word of the shape \d{1,2}:\d{2} or \d{1,2}(:\d{2})?(am|pm) that names no
// time is NoSuchTime, with what is wrong in detail. Anything else, a bare
// number and midnight among them, is NotATime.
func TimeWord(word string) (t wire.TimeOfDay, shape TimeShape, detail string) {
	s, ok := lowerWord(word)
	if !ok {
		return wire.TimeOfDay{}, NotATime, ""
	}
	if s == "noon" {
		t, _ = wire.NewTimeOfDay(12, 0)
		return t, ATime, ""
	}
	clock, half := s, ""
	if strings.HasSuffix(s, "am") || strings.HasSuffix(s, "pm") {
		clock, half = s[:len(s)-2], s[len(s)-2:]
	}
	hh, mm, colon := strings.Cut(clock, ":")
	h, ok1 := digits(hh, 2)
	m, ok2 := 0, true
	if colon {
		m, ok2 = digits(mm, 2)
		ok2 = ok2 && len(mm) == 2
	}
	if !ok1 || !ok2 || (half == "" && !colon) {
		return wire.TimeOfDay{}, NotATime, ""
	}
	switch {
	case half == "" && h > 23:
		return wire.TimeOfDay{}, NoSuchTime, fmt.Sprintf("there is no hour %d", h)
	case half != "" && (h < 1 || h > 12):
		return wire.TimeOfDay{}, NoSuchTime, "a 12-hour time's hour is from 1 to 12"
	case m > 59:
		return wire.TimeOfDay{}, NoSuchTime, fmt.Sprintf("there is no minute %d", m)
	case half == "am" && h == 12:
		h = 0
	case half == "pm" && h != 12:
		h += 12
	}
	t, _ = wire.NewTimeOfDay(h, m)
	return t, ATime, ""
}

// At reads --at: a time of day as TimeWord reads one (14:30, 9:30, 2pm,
// 2:30pm, 12am, noon), given to the server as HH:MM; or none (none is
// true). Case and white space around it do not matter. Anything else is an
// *Error.
func At(input string) (t wire.TimeOfDay, isNone bool, err error) {
	s, ok := normalize(input)
	switch {
	case !ok:
		return wire.TimeOfDay{}, false, atError(input, "")
	case s == "none":
		return wire.TimeOfDay{}, true, nil
	}
	t, shape, detail := TimeWord(s)
	switch shape {
	case NotATime:
		return wire.TimeOfDay{}, false, atError(input, "")
	case NoSuchTime:
		return wire.TimeOfDay{}, false, atError(input, detail)
	}
	return t, false, nil
}
