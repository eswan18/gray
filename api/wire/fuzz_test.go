package wire_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/eswan18/gray/api/wire"
)

// FuzzParseDate holds ParseDate to the standard library's reading of
// "YYYY-MM-DD" (time.DateOnly), an implementation it shares nothing with:
// it accepts exactly what time.Parse accepts, but for the year 0000, which
// is not a date here, and what it accepts is written back as it was read,
// is the same day as time.Parse's, and survives a round trip through JSON.
func FuzzParseDate(f *testing.F) {
	for _, s := range []string{
		"2026-12-01", "2024-02-29", "2000-02-29", "0001-01-01", "9999-12-31", "1900-01-01",
		"", "2026-2-3", "2026-02-30", "2026-02-29", "1900-02-29", "2100-02-29", "2026-13-01", "2026-00-10",
		"2026-01-00", "2026-04-31", "0000-01-01", "+2026-02-03", "-2026-02-03", " 2026-02-03", "2026-02-03 ",
		"2026-02-03T00:00:00Z", "2026/02/03", "20260203", "2026-0a-03", "２０２６-02-03", "2026-02-03\x00",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		d, err := wire.ParseDate(s)
		ref, refErr := time.Parse(time.DateOnly, s)
		if want := refErr == nil && ref.Year() >= 1; (err == nil) != want {
			t.Fatalf("ParseDate(%q): error %v, but time.Parse gives %v, %v", s, err, ref, refErr)
		}
		if err != nil {
			return
		}
		if d.String() != s {
			t.Fatalf("ParseDate(%q) is written back as %q", s, d.String())
		}
		if !d.Time().Equal(ref) {
			t.Fatalf("ParseDate(%q) is %v, time.Parse %v", s, d.Time(), ref)
		}
		data, err := json.Marshal(d)
		if err != nil || string(data) != `"`+s+`"` {
			t.Fatalf("ParseDate(%q) encodes as %s, %v", s, data, err)
		}
		var back wire.Date
		if err := json.Unmarshal(data, &back); err != nil || back != d {
			t.Fatalf("ParseDate(%q) decodes back as %v, %v", s, back, err)
		}
	})
}

// FuzzParseTimeOfDay holds ParseTimeOfDay to time.Parse's reading of
// "15:04": it accepts exactly what time.Parse accepts in five characters
// (time.Parse also reads a one-digit hour, which the wire format does not
// allow), at the same hour and minute, written back as it was read, and
// through JSON.
func FuzzParseTimeOfDay(f *testing.F) {
	for _, s := range []string{
		"00:00", "09:30", "23:59", "12:00",
		"", "9:30", "24:00", "23:60", "12:5", "12:05:00", "12-05", " 12:05", "12:05 ", "1a:05", "１２:05", "-1:05",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		v, err := wire.ParseTimeOfDay(s)
		ref, refErr := time.Parse("15:04", s)
		if want := refErr == nil && len(s) == len("15:04"); (err == nil) != want {
			t.Fatalf("ParseTimeOfDay(%q): error %v, but time.Parse gives %v, %v", s, err, ref, refErr)
		}
		if err != nil {
			return
		}
		if v.String() != s || v.Hour() != ref.Hour() || v.Minute() != ref.Minute() {
			t.Fatalf("ParseTimeOfDay(%q) is %s, %d:%d; time.Parse %v", s, v.String(), v.Hour(), v.Minute(), ref)
		}
		data, err := json.Marshal(v)
		if err != nil || string(data) != `"`+s+`"` {
			t.Fatalf("ParseTimeOfDay(%q) encodes as %s, %v", s, data, err)
		}
		var back wire.TimeOfDay
		if err := json.Unmarshal(data, &back); err != nil || back != v {
			t.Fatalf("ParseTimeOfDay(%q) decodes back as %v, %v", s, back, err)
		}
	})
}
