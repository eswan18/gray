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
	// H:MM as well, still 24-hour (rough edge).
	for in, want := range map[string]string{"9:05": "09:05", "0:00": "00:00", " 7:30": "07:30"} {
		at, _, err := At(in)
		require.NoError(t, err, "%q", in)
		assert.Equal(t, want, at.String())
	}
}

var atErrors = []struct{ input, why string }{
	{"", ""}, {"0930", ""}, {"9:3", ""}, {"123:00", ""}, {"09:30:00", ""}, {"9am", ""}, {"09.30", ""}, {"noon", ""}, {"09:3", ""},
	{"+09:30", ""}, {"09:30Z", ""}, {"\u0660\u0669:30", ""},
	{"24:00", "there is no hour 24"}, {"25:00", "there is no hour 25"}, {"23:60", "there is no minute 60"},
	{"99:99", "there is no hour 99"},
}

func TestAtRefuses(t *testing.T) {
	for _, tt := range atErrors {
		_, none, err := At(tt.input)
		require.Error(t, err, "%q", tt.input)
		assert.False(t, none)
		var e *Error
		require.True(t, errors.As(err, &e), "%q", tt.input)
		assert.Equal(t, "--at", e.Flag)
		assert.Contains(t, err.Error(), "Use one of: HH:MM or H:MM from 00:00 to 23:59, 24-hour, such as 09:30 or 9:30, none.")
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
