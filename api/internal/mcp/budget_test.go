package mcp

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The write budget (design 10): 60 at once, then one a second, per person;
// a full bucket's entry is dropped, so idle people cost nothing.
func TestBudget(t *testing.T) {
	clock := &fakeClock{t: time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)}
	b := newBudget(clock.Now)
	alice, bob := uuid.New(), uuid.New()
	for i := range writeBurst {
		require.True(t, b.take(alice), "write %d", i+1)
	}
	assert.False(t, b.take(alice), "the 61st")
	assert.False(t, b.take(alice), "nor one more")
	assert.True(t, b.take(bob), "one person's budget is not another's")

	clock.Advance(writeEvery)
	assert.True(t, b.take(alice), "one more a second later")
	assert.False(t, b.take(alice))
	clock.Advance(writeEvery / 2)
	assert.False(t, b.take(alice), "half a second earns nothing whole")
	clock.Advance(writeEvery / 2)
	assert.True(t, b.take(alice))

	// bob's bucket filled again a second after his one write, and the
	// take after that dropped it; a minute later alice's is full too, and
	// the next take drops it, then makes one for whoever wrote.
	assert.Equal(t, 1, b.people(), "only alice's entry is held")
	clock.Advance(time.Duration(writeBurst) * writeEvery)
	assert.True(t, b.take(bob))
	assert.Equal(t, 1, b.people(), "alice's full entry was dropped; bob's is new")

	// A clock that goes back adds nothing.
	for range writeBurst - 1 {
		b.take(bob)
	}
	clock.Advance(-time.Hour)
	assert.False(t, b.take(bob))
}

// Through the tools: the 61st write in a burst is refused before anything
// runs, the user's lookup included; reads never count against it, and a
// second later a write goes through again.
func TestTheWriteBudgetRefusesARunawayLoop(t *testing.T) {
	w := newWorld(t)
	session := w.connect(legacy, bothScopes)
	for i := range writeBurst {
		res := callTool(t, session, "reopen_task", map[string]any{"task": "aaaa7"})
		require.False(t, res.IsError, "write %d: %s", i+1, textOf(t, res))
	}
	before := len(w.calls())
	assert.Equal(t, msgBudget, toolError(t, callTool(t, session, "reopen_task", map[string]any{"task": "aaaa7"})))
	assert.Empty(t, w.calls()[before:], "nothing ran, not even the user's lookup")
	structured(t, callTool(t, session, "list_projects", nil))
	w.clock.Advance(writeEvery)
	structured(t, callTool(t, session, "reopen_task", map[string]any{"task": "aaaa7"}))
}
