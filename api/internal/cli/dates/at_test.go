package dates

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAt(t *testing.T) {
	for _, s := range []string{"09:30", "00:00", "23:59", " 12:00 ", "07:05"} {
		at, none, err := At(s)
		require.NoError(t, err, "%q", s)
		assert.False(t, none)
		assert.Equal(t, strings.TrimSpace(s), at.String())
	}
	_, none, err := At("None")
	require.NoError(t, err)
	assert.True(t, none)
	// H:MM as well, 24-hour; and the typed forms (typed entry design 5.4
	// and 5.5): 12-hour with am or pm, and noon.
	for in, want := range map[string]string{"9:05": "09:05", "0:00": "00:00", " 7:30": "07:30", "2pm": "14:00",
		"2PM": "14:00", "2:30pm": "14:30", "12am": "00:00", "12:30am": "00:30", "12pm": "12:00", "11pm": "23:00",
		"1am": "01:00", "09am": "09:00", "noon": "12:00", "Noon": "12:00", "12:59PM": "12:59", "11:59pm": "23:59"} {
		at, _, err := At(in)
		require.NoError(t, err, "%q", in)
		assert.Equal(t, want, at.String())
	}
}

var atErrors = []struct{ input, why string }{
	{"", ""}, {"0930", ""}, {"9:3", ""}, {"123:00", ""}, {"09:30:00", ""}, {"09.30", ""}, {"09:3", ""},
	{"+09:30", ""}, {"09:30Z", ""}, {"\u0660\u0669:30", ""},
	{"24:00", "there is no hour 24"}, {"25:00", "there is no hour 25"}, {"23:60", "there is no minute 60"},
	{"99:99", "there is no hour 99"},
	// The typed forms' near misses (typed entry design 5.4).
	{"0am", "from 1 to 12"}, {"13pm", "from 1 to 12"}, {"00:30am", "from 1 to 12"}, {"2:75pm", "there is no minute 75"},
	{"2 pm", ""}, {"midnight", ""}, {"14h", ""}, {"1430", ""}, {"2p", ""}, {"am", ""}, {"2:5pm", ""}, {"123pm", ""},
	{"noon2", ""}, {"14:30pm", "from 1 to 12"},
}

func TestAtRefuses(t *testing.T) {
	for _, tt := range atErrors {
		_, none, err := At(tt.input)
		require.Error(t, err, "%q", tt.input)
		assert.False(t, none)
		var e *Error
		require.True(t, errors.As(err, &e), "%q", tt.input)
		assert.Equal(t, "--at", e.Flag)
		assert.Contains(t, err.Error(), "Use one of: 14:30 or 9:30 (24-hour), 2pm, 2:30pm, 12am, noon, none.")
		if tt.why != "" {
			assert.Contains(t, err.Error(), tt.why, "%q", tt.input)
		} else {
			assert.Contains(t, err.Error(), "is not a time gray understands", "%q", tt.input)
		}
	}
}

func FuzzAt(f *testing.F) {
	for _, e := range atErrors {
		f.Add(e.input)
	}
	f.Add("23:59")
	f.Fuzz(func(t *testing.T, input string) {
		at, none, err := At(input)
		switch {
		case err != nil:
			var e *Error
			if !errors.As(err, &e) || len(err.Error()) > 400 || strings.ContainsAny(err.Error(), "\x00\x1b\n\r") {
				t.Fatalf("At(%q): %q", input, err)
			}
		case none:
		case at.Hour() > 23 || at.Minute() > 59:
			t.Fatalf("At(%q) = %v", input, at)
		}
	})
}

// TestTimeWord: TimeWord reads one word as a time of day by its shape
// (typed entry design 5.4): a time, a word shaped like one that names
// none, or not a time at all.
func TestTimeWord(t *testing.T) {
	for in, want := range map[string]string{"2pm": "14:00", "14:30": "14:30", "9:30": "09:30", "noon": "12:00",
		"NOON": "12:00", "12am": "00:00", "12pm": "12:00", "0:00": "00:00"} {
		got, shape, detail := TimeWord(in)
		require.Equal(t, ATime, shape, "%q", in)
		assert.Equal(t, want, got.String(), "%q", in)
		assert.Empty(t, detail)
	}
	for _, in := range []string{"25:00", "13pm", "9:75", "0am", "00am", "12:60pm", "24:00", "99:99", "14:30pm"} {
		_, shape, detail := TimeWord(in)
		assert.Equal(t, NoSuchTime, shape, "%q", in)
		assert.NotEmpty(t, detail, "%q", in)
	}
	for _, in := range []string{"2", "midnight", "1430", "14h", "2p", "", "at", "2 pm", "\U0000FF12pm", "9:5", "123:00",
		"2pm.", "tom"} {
		_, shape, _ := TimeWord(in)
		assert.Equal(t, NotATime, shape, "%q", in)
	}
}
