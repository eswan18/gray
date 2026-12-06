package render

import (
	"bytes"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/termtext"
	"github.com/eswan18/gray/api/wire"
)

// Each mark of the strip is one column on every terminal, so that the
// strip, padded by Width as every column is, is as wide everywhere: ○, of
// East Asian ambiguous width, is two columns on a terminal set for East
// Asian text, which is why a missed occurrence is ◦.
func TestRecordMarksAreOneColumn(t *testing.T) {
	for _, m := range []string{RecordDone, RecordSkipped, RecordMissed} {
		assert.Equal(t, 1, termtext.Width(m), "%q", m)
		assert.Equal(t, 1, termtext.MaxWidth(m), "%q", m)
	}
	assert.Equal(t, 2, termtext.MaxWidth("○"), "○ would draw two columns wide on some terminals")
}

// recordOf is a record of n settled occurrences, done but every fifth
// skipped and every seventh missed, the count begun on since for reason.
func recordOf(n int, since, reason string) wire.TrackRecord {
	r := wire.TrackRecord{Today: today, Since: mustDate(since), SinceReason: reason,
		Last30:  wire.RecordWindow{From: mustDate("2026-11-02"), Done: 1234, Skipped: 5, Missed: 67},
		Last365: wire.RecordWindow{From: mustDate("2025-12-02"), Done: 12345, Skipped: 56, Missed: 789},
		Recent:  []wire.RecordMark{}, LastDone: datePtr("2026-11-28")}
	for _, w := range []*wire.RecordWindow{&r.Last30, &r.Last365} {
		if w.From.Time().Before(r.Since.Time()) {
			w.From = r.Since
		}
	}
	for i := range n {
		outcome := wire.OutcomeDone
		switch {
		case i%7 == 6:
			outcome = wire.OutcomeMissed
		case i%5 == 4:
			outcome = wire.OutcomeSkipped
		}
		d, err := wire.NewDate(today.Time().AddDate(0, 0, i-n).Date())
		if err != nil {
			panic(err)
		}
		r.Recent = append(r.Recent, wire.RecordMark{Date: d, Outcome: outcome})
	}
	return r
}

// On a terminal of any width from the record's heading's up, every line of
// the record is at most that wide on every terminal (MaxWidth), the
// strip's marks included, whatever the record holds: so the terminal never
// wraps a line of gray's. The counts are never cut: a table too wide is
// written a line a window, wrapped. Off a terminal nothing is cut or
// wrapped.
func TestTrackRecordFitsTheWidth(t *testing.T) {
	// A rule whose words are long: "every 2 months on the 31st (months
	// without a 31st are skipped) (from-completion)".
	long := task("a3f9", "Water plants", func(t *wire.Task) {
		t.RRule, t.RepeatMode = new(string), new(string)
		*t.RRule, *t.RepeatMode = "FREQ=MONTHLY;INTERVAL=2", "from_completion"
		t.DueDate = datePtr("2027-01-31")
	})
	records := []wire.TrackRecord{
		recordOf(14, "2024-11-30", wire.SinceCreated),
		recordOf(3, "2026-11-20", wire.SinceRepeatChanged),
		recordOf(0, "2026-12-01", wire.SinceRepeatChanged),
		recordOf(14, "2025-06-30", wire.SinceCreated),
	}
	heading := len("  Track record")
	for _, r := range records {
		for w := heading; w <= 120; w++ {
			var b bytes.Buffer
			require.NoError(t, TrackRecord(&b, long, r, opts(w)))
			for _, line := range strings.Split(strings.TrimSuffix(b.String(), "\n"), "\n") {
				require.LessOrEqual(t, termtext.MaxWidth(line), w, "width %d: %q\n%s", w, line, b.String())
			}
			counts := []string{"1234", "67"}
			if r.Last365.From != r.Last30.From {
				counts = append(counts, "12345", "789")
			}
			for _, n := range counts {
				if len(r.Recent) > 0 {
					assert.Contains(t, b.String(), n, "width %d: a count is never cut", w)
				}
			}
		}
		var b bytes.Buffer
		require.NoError(t, TrackRecord(&b, long, r, opts(0)))
		assert.NotContains(t, b.String(), "…", "piped, nothing is cut")
		if len(r.Recent) > 0 {
			assert.Contains(t, b.String(), recordStrip(r), "piped, the whole strip")
		}
	}
}

// recordStrip is r's strip without colour, every mark.
func recordStrip(r wire.TrackRecord) string {
	var marks []string
	for _, m := range r.Recent {
		marks = append(marks, recordMark(m.Outcome, Options{}))
	}
	return strings.Join(marks, " ")
}

// A narrow terminal keeps the newest marks that fit; the strip is oldest
// first, so they are its end.
func TestTrackRecordStripKeepsTheNewest(t *testing.T) {
	r := recordOf(14, "2024-11-30", wire.SinceCreated)
	r.Recent[13].Outcome = wire.OutcomeMissed
	r.Recent[0].Outcome = wire.OutcomeSkipped
	var b bytes.Buffer
	require.NoError(t, TrackRecord(&b, task("a3f9", "x", due("2026-12-01")), r, opts(16)))
	var strip string
	for _, line := range strings.Split(b.String(), "\n") {
		if strings.HasPrefix(line, "    "+RecordDone) || strings.HasPrefix(line, "    "+RecordMissed) ||
			strings.HasPrefix(line, "    "+RecordSkipped) {
			if !strings.Contains(line, "done") {
				strip = line
			}
		}
	}
	assert.Equal(t, 6, len(strings.Fields(strip)), "(16 - 4 + 1) / 2 marks: %q", strip)
	assert.True(t, strings.HasSuffix(strip, RecordMissed), "the newest last: %q", strip)
}

// An outcome gray does not know is a question mark, never the server's
// word.
func TestRecordMarkOfAnUnknownOutcome(t *testing.T) {
	assert.Equal(t, "?", recordMark("forgotten\x1b[2J", Options{Color: true}))
}
