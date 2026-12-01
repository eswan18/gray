package auth

import (
	"sync"
	"time"
)

// The budget for calls to identity's token endpoint.
//
// Identity limits each client IP address to 300 requests a minute (5 a
// second, with a burst of 300), and that one allowance covers its token
// endpoint and its key endpoint together. Every call this server makes
// comes from one address, so Gray's calls must stay well inside it. Once
// identity answers 429, sign-in code exchanges, refreshes and the key fetch
// all fail, and a failed key fetch makes every session anonymous and every
// bearer request 503 for the failure window.
//
// So all calls to the token endpoint, code exchanges and refreshes alike,
// draw on one process-wide budget of tokenEndpointRate a second with a
// burst of tokenEndpointBurst: under half of identity's rate, leaving the
// rest for key fetches and for headroom. Key fetches do not draw on it;
// they are bounded by the key cache (one fetch in ten minutes), the
// cooldown on unknown key ids (one in 30 s) and the failure window (one in
// 5 s), so at most about one every five seconds.
//
// Within the budget, each kind of call may use at most half the rate and
// half the burst, so neither can starve the other. Anyone can obtain signed
// sign-in cookies from /oauth/login and send made-up codes to the callback;
// those exchanges can never take more than their half. Refreshes need a
// refresh cookie this server signed (see sealRefresh), so only real
// sessions reach the budget; capping them at half too means sign-in is
// never starved by refreshes either. Past the burst, more than ten
// sessions refreshing in the same instant back off for 30 s, keeping
// their tokens.
const (
	tokenEndpointRate  = 2.0  // calls a second
	tokenEndpointBurst = 20.0 // calls
	callShareRate      = tokenEndpointRate / 2
	callShareBurst     = tokenEndpointBurst / 2
)

// callKind is what a call to the token endpoint is for.
type callKind int

const (
	callRefresh callKind = iota
	callExchange
)

// bucket is a token bucket. The zero filledAt means it has not been used
// yet, and is full.
type bucket struct {
	rate, burst float64
	tokens      float64
	filledAt    time.Time
}

func newBucket(rate, burst float64) bucket {
	return bucket{rate: rate, burst: burst, tokens: burst}
}

func (b *bucket) refill(now time.Time) {
	if b.filledAt.IsZero() {
		b.filledAt = now
		return
	}
	if now.After(b.filledAt) {
		b.tokens = min(b.burst, b.tokens+now.Sub(b.filledAt).Seconds()*b.rate)
		b.filledAt = now
	}
}

// tokenBudget is the budget for calls to identity's token endpoint: one
// bucket for all calls, and one for each kind's share. A call takes one
// from the overall bucket and one from its kind's.
type tokenBudget struct {
	now func() time.Time

	mu     sync.Mutex
	all    bucket
	shares map[callKind]*bucket
}

func newTokenBudget(now func() time.Time) *tokenBudget {
	return newTokenBudgetWith(now, tokenEndpointRate, tokenEndpointBurst, callShareRate, callShareBurst)
}

// newTokenBudgetWith builds a budget with other limits, for tests.
func newTokenBudgetWith(now func() time.Time, rate, burst, shareRate, shareBurst float64) *tokenBudget {
	refresh, exchange := newBucket(shareRate, shareBurst), newBucket(shareRate, shareBurst)
	return &tokenBudget{
		now:    now,
		all:    newBucket(rate, burst),
		shares: map[callKind]*bucket{callRefresh: &refresh, callExchange: &exchange},
	}
}

// take reports whether a call of kind may be made now, and if so counts
// it.
func (t *tokenBudget) take(kind callKind) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	share := t.shares[kind]
	t.all.refill(now)
	share.refill(now)
	if t.all.tokens < 1 || share.tokens < 1 {
		return false
	}
	t.all.tokens--
	share.tokens--
	return true
}

// left reports what remains of the overall bucket and of kind's share, for
// tests.
func (t *tokenBudget) left(kind callKind) (all, share float64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	t.all.refill(now)
	t.shares[kind].refill(now)
	return t.all.tokens, t.shares[kind].tokens
}
