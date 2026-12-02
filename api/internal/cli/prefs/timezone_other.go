//go:build !darwin && !linux

package prefs

import (
	"errors"
	"os"
)

// No file names the machine's time zone on this operating system yet, so
// MachineTimezone reads only TZ here.
const (
	localtimePath = ""
	timezonePath  = ""
)

var errTZUnsupported = errors.New("finding the machine's time zone is not supported on this operating system yet")

// SystemTZSource returns the real environment; reading a time zone file is
// not supported on this operating system yet.
func SystemTZSource() TZSource {
	return TZSource{
		Getenv:   os.Getenv,
		Readlink: func(string) (string, error) { return "", errTZUnsupported },
		ReadFile: func(string) ([]byte, error) { return nil, errTZUnsupported },
	}
}
