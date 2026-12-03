package prefs

import "strings"

// TZSource is what MachineTimezone reads: the environment, the target of a
// symbolic link and a file's contents. SystemTZSource gives the real ones.
type TZSource struct {
	Getenv   func(string) string
	Readlink func(string) (string, error)
	ReadFile func(string) ([]byte, error)
}

// maxZoneName is the longest time zone name MachineTimezone returns.
const maxZoneName = 64

// MachineTimezone returns the machine's IANA time zone name, or "" when none
// is found. It tries, in order:
//
//  1. TZ, without a leading ":", and keeping only what follows "zoneinfo/"
//     when it names a zoneinfo file;
//  2. the target of /etc/localtime, after its last "zoneinfo/";
//  3. the first line of /etc/timezone.
//
// The first name of the right shape wins: UTC, or two or three "/"-separated
// segments of [A-Za-z0-9_+-], at most 64 bytes. Whether the zone exists is
// the server's to decide; it falls back to UTC. Steps 2 and 3 apply only on
// systems that have those files (localtimePath and timezonePath are "" on
// the others).
func MachineTimezone(src TZSource) string {
	if src.Getenv != nil {
		tz := strings.TrimPrefix(src.Getenv("TZ"), ":")
		if name := afterZoneinfo(tz); zoneNameShape(name) {
			return name
		}
	}
	if localtimePath != "" && src.Readlink != nil {
		if target, err := src.Readlink(localtimePath); err == nil {
			if i := strings.LastIndex(target, "zoneinfo/"); i >= 0 {
				if name := target[i+len("zoneinfo/"):]; zoneNameShape(name) {
					return name
				}
			}
		}
	}
	if timezonePath != "" && src.ReadFile != nil {
		if data, err := src.ReadFile(timezonePath); err == nil {
			line, _, _ := strings.Cut(string(data), "\n")
			if name := strings.TrimSpace(line); zoneNameShape(name) {
				return name
			}
		}
	}
	return ""
}

// afterZoneinfo returns what follows the last "zoneinfo/" in s, or s.
func afterZoneinfo(s string) string {
	if i := strings.LastIndex(s, "zoneinfo/"); i >= 0 {
		return s[i+len("zoneinfo/"):]
	}
	return s
}

// zoneNameShape reports whether name looks like an IANA time zone name: UTC,
// or two or three segments of [A-Za-z0-9_+-], at most maxZoneName bytes.
func zoneNameShape(name string) bool {
	if name == "UTC" {
		return true
	}
	if len(name) > maxZoneName {
		return false
	}
	segments := strings.Split(name, "/")
	if len(segments) < 2 || len(segments) > 3 {
		return false
	}
	for _, seg := range segments {
		if seg == "" {
			return false
		}
		for _, r := range seg {
			ok := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '+' || r == '-'
			if !ok {
				return false
			}
		}
	}
	return true
}
