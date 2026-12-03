package dates

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLead(t *testing.T) {
	for _, tt := range []struct {
		input string
		days  int
	}{
		{"0d", 0}, {"2d", 2}, {"2D", 2}, {"1w", 7}, {"52w", 364}, {"522w", 3654}, {"3660d", 3660}, {" 3d ", 3}, {"0w", 0}, {"007d", 7},
	} {
		days, none, err := Lead(tt.input)
		require.NoError(t, err, "%q", tt.input)
		assert.False(t, none)
		assert.Equal(t, tt.days, days, "%q", tt.input)
	}
	days, none, err := Lead("none")
	require.NoError(t, err)
	assert.True(t, none)
	assert.Zero(t, days)
}

var leadErrors = []struct{ input, why string }{
	{"", ""}, {"2", ""}, {"d", ""}, {"-1d", ""}, {"+2d", ""}, {"2m", ""}, {"1y", ""}, {"1.5d", ""}, {"2 d", ""},
	{"10000d", ""}, {"fri", ""}, {"2026-12-05", ""},
	// The server keeps a lead from 0 to 3660 days.
	{"3661d", "at most 3660 days"}, {"9999d", "at most 3660 days"}, {"523w", "at most 3660 days"},
	{"9999w", "at most 3660 days"},
}

func TestLeadRefuses(t *testing.T) {
	for _, tt := range leadErrors {
		_, none, err := Lead(tt.input)
		require.Error(t, err, "%q", tt.input)
		assert.False(t, none)
		var e *Error
		require.True(t, errors.As(err, &e), "%q", tt.input)
		assert.Equal(t, "--ready", e.Flag)
		assert.Contains(t, err.Error(), "Use one of: 2d, 1w, 0d, none.")
		if tt.why != "" {
			assert.Contains(t, err.Error(), tt.why, "%q", tt.input)
		} else {
			assert.Contains(t, err.Error(), "is not a lead gray understands", "%q", tt.input)
		}
	}
}

func FuzzLead(f *testing.F) {
	for _, e := range leadErrors {
		f.Add(e.input)
	}
	f.Add("3660d")
	f.Fuzz(func(t *testing.T, input string) {
		days, none, err := Lead(input)
		switch {
		case err != nil:
			var e *Error
			if !errors.As(err, &e) || len(err.Error()) > 400 || strings.ContainsAny(err.Error(), "\x00\x1b\n\r") {
				t.Fatalf("Lead(%q): %q", input, err)
			}
		case none:
			if days != 0 {
				t.Fatalf("Lead(%q) = none and %d", input, days)
			}
		case days < 0 || days > 3660:
			t.Fatalf("Lead(%q) = %d, which the server refuses", input, days)
		}
	})
}
