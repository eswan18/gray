package typed

import (
	"testing"
	"time"

	"github.com/eswan18/gray/api/wire"
)

// FuzzTyped holds the parser to design 10's properties on any text, any
// today, any now and each of the caller's values in variants: it never
// panics, it is deterministic, every span lies within the text, in order
// and without overlap, a text with no marker gives itself, trimmed, a
// quoted word is never read and is kept as typed, the title is the text
// less its parts, and keeping every part reads nothing.
//
//	go test -count=1 -run '^$' -fuzz '^FuzzTyped$' -fuzztime 30s ./internal/cli/typed/
func FuzzTyped(f *testing.F) {
	for i, row := range caseRows {
		f.Add(row.text, uint8(i), int32(0), int16(-1))
	}
	for i, text := range randomTexts(1, 200) {
		f.Add(text, uint8(i), int32(i*37-3000), int16(i*7-20))
	}
	f.Fuzz(func(t *testing.T, text string, which uint8, days int32, now int16) {
		v := variants[int(which)%len(variants)]
		in := worldInput(t, "", -1, v.given)
		// Any today, a day of the calendar or none (outside 0001 to 9999):
		// not known when outside the server's range (design 6).
		in.Today = wire.Date{}
		d := worldToday.Time().AddDate(0, 0, int(days))
		if day, err := wire.NewDate(d.Year(), d.Month(), d.Day()); err == nil && d.Year() > 0 && d.Before(time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)) {
			in.Today = day
		}
		in.Now = int(now) // below 0 and above 1440 are held to them
		checkPropertiesIn(t, text, in)
	})
}
