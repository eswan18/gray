package prefs_test

import (
	"errors"
	"io/fs"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/eswan18/gray/api/internal/cli/prefs"
)

// fakeTZ is a TZSource over fixed answers: TZ, the target of /etc/localtime,
// and the contents of /etc/timezone. A path it does not know does not exist.
func fakeTZ(tz, localtime, timezone string) prefs.TZSource {
	return prefs.TZSource{
		Getenv: func(k string) string {
			if k == "TZ" {
				return tz
			}
			return ""
		},
		Readlink: func(path string) (string, error) {
			if path == "/etc/localtime" && localtime != "" {
				return localtime, nil
			}
			return "", fs.ErrNotExist
		},
		ReadFile: func(path string) ([]byte, error) {
			if path == "/etc/timezone" && timezone != "" {
				return []byte(timezone), nil
			}
			return nil, fs.ErrNotExist
		},
	}
}

func TestMachineTimezone(t *testing.T) {
	long := "Area/" + strings.Repeat("x", 60) // 65 bytes
	tests := []struct {
		name                    string
		tz, localtime, timezone string
		want                    string
		usesFiles               bool // reads /etc, which only darwin and linux have
	}{
		{name: "TZ", tz: "Europe/Paris", want: "Europe/Paris"},
		{name: "TZ with a leading colon", tz: ":Europe/Paris", want: "Europe/Paris"},
		{name: "TZ naming a zoneinfo file", tz: "/usr/share/zoneinfo/Asia/Tokyo", want: "Asia/Tokyo"},
		{name: "TZ UTC", tz: "UTC", want: "UTC"},
		{name: "TZ with three segments", tz: "America/Argentina/Buenos_Aires", want: "America/Argentina/Buenos_Aires"},
		{name: "TZ with a sign", tz: "Etc/GMT+12", want: "Etc/GMT+12"},
		{name: "TZ wins over /etc/localtime", tz: "Europe/Paris", localtime: "/usr/share/zoneinfo/Asia/Tokyo", want: "Europe/Paris"},
		{
			name: "a POSIX TZ rule falls through to /etc/localtime", tz: "EST5EDT,M3.2.0,M11.1.0",
			localtime: "/usr/share/zoneinfo/America/Chicago", want: "America/Chicago", usesFiles: true,
		},
		{
			name: "macOS's /etc/localtime", localtime: "/var/db/timezone/zoneinfo/America/New_York",
			want: "America/New_York", usesFiles: true,
		},
		{
			name: "a relative /etc/localtime", localtime: "../usr/share/zoneinfo/Etc/UTC",
			want: "Etc/UTC", usesFiles: true,
		},
		{
			name: "the last zoneinfo/ of the link counts", localtime: "/opt/zoneinfo/share/zoneinfo/Europe/Oslo",
			want: "Europe/Oslo", usesFiles: true,
		},
		{
			name: "no link but /etc/timezone", timezone: "Europe/Berlin\n",
			want: "Europe/Berlin", usesFiles: true,
		},
		{
			name: "/etc/timezone's first line only", timezone: "Europe/Berlin\r\nnoise\n",
			want: "Europe/Berlin", usesFiles: true,
		},
		{
			name: "a link without zoneinfo/ falls through to /etc/timezone", localtime: "/etc/zones/Paris",
			timezone: "Europe/Paris\n", want: "Europe/Paris", usesFiles: true,
		},
		{name: "nothing", want: ""},
		{name: "a name with a space", tz: "America/New York", want: ""},
		{name: "a name over 64 bytes", tz: long, want: ""},
		{name: "one segment other than UTC", tz: "EST", want: ""},
		{name: "four segments", tz: "a/b/c/d", want: ""},
		{name: "an empty segment", tz: "Europe//Paris", want: ""},
		{name: "a dot", tz: "../Europe/Paris", want: ""},
		{name: "a bad name in /etc/localtime", localtime: "/usr/share/zoneinfo/Bad Zone/X", want: ""},
		{name: "a bad name in /etc/timezone", timezone: "not a zone\n", want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.usesFiles && runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
				t.Skip("only darwin and linux read the time zone from /etc")
			}
			assert.Equal(t, tt.want, prefs.MachineTimezone(fakeTZ(tt.tz, tt.localtime, tt.timezone)))
		})
	}

	t.Run("a failing source is no time zone", func(t *testing.T) {
		boom := errors.New("boom")
		src := prefs.TZSource{
			Getenv:   func(string) string { return "" },
			Readlink: func(string) (string, error) { return "", boom },
			ReadFile: func(string) ([]byte, error) { return nil, boom },
		}
		assert.Empty(t, prefs.MachineTimezone(src))
	})
}

func TestSystemTZSource(t *testing.T) {
	t.Setenv("TZ", "Europe/Paris")
	assert.Equal(t, "Europe/Paris", prefs.MachineTimezone(prefs.SystemTZSource()))
}
