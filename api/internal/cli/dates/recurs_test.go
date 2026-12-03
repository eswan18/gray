package dates

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/wire"
)

// A preset whose first repeat would fall after 2200-12-31, the last date a
// task may have, would never repeat: the server accepts it, but gray does
// not offer it (review M5).
func TestEveryRecurs(t *testing.T) {
	on := func(s string) wire.Date {
		d, err := wire.ParseDate(s)
		require.NoError(t, err)
		return d
	}
	for _, tt := range []struct {
		input, from string
		ok          bool
	}{
		{"174y", "2026-12-25", true},  // 2200-12-25
		{"175y", "2026-12-25", false}, // 2201-12-25
		{"175y", "2025-12-31", true},  // 2200-12-31, the last date itself
		{"1000y", "2026-12-01", false},
		{"1000m", "2026-12-01", true}, // 2110
		{"1000m", "2120-01-01", false},
		{"2d", "2200-12-29", true},
		{"2d", "2200-12-30", false},
		{"week", "2200-12-25", false},
		{"week", "2200-12-24", true},
		{"mon,wed", "2200-12-25", true}, // a Thursday: Mon 2200-12-29
		{"month-end", "2200-11-30", true},
		{"year", "2199-12-31", true},
		{"year", "2200-01-01", false},
		{"none", "2200-12-31", true},
		// Months and years without the due date's day are skipped, as the
		// iCalendar standard and the server have it, never moved to another day.
		{"month", "2200-10-31", true},  // 2200-12-31: November has no 31st
		{"month", "2200-11-30", true},  // 2200-12-30
		{"month", "2200-12-31", false}, // nothing after it
		{"2m", "2200-08-31", true},     // 2200-10-31
		{"3m", "2200-09-30", true},     // 2200-12-30
		{"year", "2196-02-29", false},  // 2200 is no leap year: 2204-02-29
		{"year", "2195-02-28", true},
		{"4y", "2192-02-29", true},        // 2196-02-29
		{"12m", "2196-02-29", false},      // February 2200 has no 29th
		{"month-end", "2200-12-15", true}, // 2200-12-31, the same month's last day
		{"mon,wed", "2200-12-26", true},   // a Friday: Mon 2200-12-29
		{"weekday", "2200-12-31", false},
		{"weekday", "2200-12-30", true},
		{"sat", "2200-12-26", true},      // a Friday: Sat 2200-12-27
		{"sat", "2200-12-27", false},     // Sat 2201-01-03
		{"nonsense", "2026-12-01", true}, // Every's own error says what is wrong
	} {
		err := EveryRecurs(tt.input, on(tt.from))
		if tt.ok {
			assert.NoError(t, err, "%s from %s", tt.input, tt.from)
			continue
		}
		var e *Error
		require.True(t, errors.As(err, &e), "%s from %s: %v", tt.input, tt.from, err)
		assert.Equal(t, "--every", e.Flag)
		assert.Contains(t, err.Error(), "2200-12-31")
		assert.Contains(t, err.Error(), "would never repeat")
	}
	assert.EqualError(t, EveryRecurs("175y", on("2026-12-25")), `--every "175y": a task due 2026-12-25 would next be due `+
		`2201-12-25, after 2200-12-31, the last date a task may have, so it would never repeat. Use one of: day, week, `+
		`month, year, 3d, 2w, 6m, 1y, weekday, mon,wed,fri, month-end, none.`)
}
