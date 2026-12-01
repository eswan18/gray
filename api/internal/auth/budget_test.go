package auth

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

// identity allows each client IP 5 requests a second, burst 300, shared by
// its token and key endpoints. Gray's token endpoint budget must stay well
// inside that.
func TestTheBudgetIsWellInsideIdentitysLimit(t *testing.T) {
	const identityRate = 5.0
	assert.Equal(t, 2.0, tokenEndpointRate)
	assert.Equal(t, 20.0, tokenEndpointBurst)
	assert.Less(t, tokenEndpointRate, identityRate/2)
	assert.Equal(t, tokenEndpointRate/2, callShareRate)
	assert.Equal(t, tokenEndpointBurst/2, callShareBurst)
}

// Each kind of call may use at most half the budget, so a flood of one
// never starves the other.
func TestNeitherKindOfCallStarvesTheOther(t *testing.T) {
	clock := newTestClock()
	b := newTokenBudget(clock.Now)

	for range int(callShareBurst) {
		assert.True(t, b.take(kindExchange))
	}
	assert.False(t, b.take(kindExchange), "exchanges have used their half")
	all, share := b.left(kindRefresh)
	assert.Equal(t, tokenEndpointBurst-callShareBurst, all)
	assert.Equal(t, callShareBurst, share, "the refresh share is untouched")
	for range int(callShareBurst) {
		assert.True(t, b.take(kindRefresh))
	}
	assert.False(t, b.take(kindRefresh))
	assert.False(t, b.take(kindExchange))

	// Each refills at half the rate.
	clock.Advance(time.Second)
	for range int(callShareRate) {
		assert.True(t, b.take(kindExchange))
		assert.True(t, b.take(kindRefresh))
	}
	assert.False(t, b.take(kindExchange))
	assert.False(t, b.take(kindRefresh))

	// Never above the burst, however long it rests.
	clock.Advance(time.Hour)
	all, share = b.left(kindExchange)
	assert.Equal(t, tokenEndpointBurst, all)
	assert.Equal(t, callShareBurst, share)
}

// A refusal on the overall bucket takes nothing from the share, and the
// reverse.
func TestTheOverallBudgetBindsToo(t *testing.T) {
	clock := newTestClock()
	b := newTokenBudgetWith(clock.Now, 2, 2, 10, 10)
	assert.True(t, b.take(kindRefresh))
	assert.True(t, b.take(kindExchange))
	assert.False(t, b.take(kindRefresh), "the overall bucket is empty")
	_, share := b.left(kindRefresh)
	assert.Equal(t, 9.0, share, "a refused call takes nothing")
}
