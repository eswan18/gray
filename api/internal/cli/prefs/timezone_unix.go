//go:build darwin || linux

package prefs

import "os"

// The files that name the machine's time zone on darwin and linux.
const (
	localtimePath = "/etc/localtime"
	timezonePath  = "/etc/timezone"
)

// SystemTZSource returns the real environment and file system.
func SystemTZSource() TZSource {
	return TZSource{Getenv: os.Getenv, Readlink: os.Readlink, ReadFile: os.ReadFile}
}
