package httpx

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

// The gate lets one line through a second and counts the rest.
func TestLogGate(t *testing.T) {
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	g := &logGate{now: func() time.Time { return now }}
	held, ok := g.allow()
	assert.True(t, ok)
	assert.Zero(t, held)
	for range 5 {
		_, ok = g.allow()
		assert.False(t, ok)
	}
	now = now.Add(999 * time.Millisecond)
	_, ok = g.allow()
	assert.False(t, ok)
	now = now.Add(2 * time.Millisecond)
	held, ok = g.allow()
	assert.True(t, ok)
	assert.Equal(t, 6, held)
}
