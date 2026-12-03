package dates

import (
	"fmt"

	"github.com/eswan18/gray/api/wire"
)

// atForms are the values --at takes.
var atForms = []string{"HH:MM or H:MM from 00:00 to 23:59, 24-hour, such as 09:30 or 9:30", "none"}

func atError(input, why string) *Error {
	return &Error{Flag: "--at", Input: input, Forms: atForms, Why: why, noun: "a time"}
}

// At reads --at: a time of day written HH:MM, or H:MM, from 00:00 to 23:59,
// 24-hour, given to the server as HH:MM (wire.ParseTimeOfDay); or none
// (none is true). White
// space around it does not matter. Anything else is an *Error.
func At(input string) (t wire.TimeOfDay, isNone bool, err error) {
	s, ok := normalize(input)
	switch {
	case !ok:
		return wire.TimeOfDay{}, false, atError(input, "")
	case s == "none":
		return wire.TimeOfDay{}, true, nil
	case len(s) == len("9:04") && s[1] == ':':
		// H:MM is HH:MM with its leading zero left off.
		s = "0" + s
	}
	switch {
	case len(s) != len("15:04") || s[2] != ':':
		return wire.TimeOfDay{}, false, atError(input, "")
	}
	h, ok1 := digits(s[:2], 2)
	m, ok2 := digits(s[3:], 2)
	switch {
	case !ok1 || !ok2:
		return wire.TimeOfDay{}, false, atError(input, "")
	case h > 23:
		return wire.TimeOfDay{}, false, atError(input, fmt.Sprintf("there is no hour %d", h))
	case m > 59:
		return wire.TimeOfDay{}, false, atError(input, fmt.Sprintf("there is no minute %d", m))
	}
	t, err = wire.ParseTimeOfDay(s)
	if err != nil {
		return wire.TimeOfDay{}, false, atError(input, "")
	}
	return t, false, nil
}
