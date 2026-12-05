package mcp

import (
	"sync"
	"time"

	"github.com/google/uuid"
)

// The write budget (design section 10, the owner's decision 9): each
// person may make writeBurst changes at once through MCP, and then one
// every writeEvery, across every MCP client they connect. A bulk change of
// 60 tasks goes through at once; a runaway loop is stopped within a
// minute, before it has changed much, and a person notices. The request
// slots bound how much one person's calls load the server; this bounds how
// much a loop can change.
const (
	writeBurst = 60
	writeEvery = time.Second
)

// budget is a token bucket per person, keyed by the token's subject: one
// person, so one Gray user. It is in memory and per process, which is
// right while Gray runs one replica. A write is taken after the scope
// check and before the user is looked up, so that a refused write touches
// no database. A person's entry is dropped once their bucket is full
// again, which every take looks for, so it holds nothing for people who
// are idle, and it runs no timer.
type budget struct {
	now func() time.Time

	mu      sync.Mutex
	buckets map[uuid.UUID]bucket
}

// bucket is how many writes a person had left at a moment.
type bucket struct {
	left float64
	at   time.Time
}

func newBudget(now func() time.Time) *budget {
	return &budget{now: now, buckets: map[uuid.UUID]bucket{}}
}

// level is how many writes b holds at now: what it had, and one for every
// writeEvery since, up to writeBurst. A clock that went back adds nothing.
func (b bucket) level(now time.Time) float64 {
	elapsed := max(now.Sub(b.at), 0)
	return min(float64(writeBurst), b.left+float64(elapsed)/float64(writeEvery))
}

// take spends one of sub's writes, and reports false, spending nothing,
// when there is none.
func (b *budget) take(sub uuid.UUID) bool {
	now := b.now()
	b.mu.Lock()
	defer b.mu.Unlock()
	for k, v := range b.buckets {
		if v.level(now) >= writeBurst {
			delete(b.buckets, k)
		}
	}
	v, ok := b.buckets[sub]
	if !ok {
		v = bucket{left: writeBurst, at: now}
	}
	left := v.level(now)
	if left < 1 {
		b.buckets[sub] = bucket{left: left, at: now}
		return false
	}
	b.buckets[sub] = bucket{left: left - 1, at: now}
	return true
}

// people is how many people the budget holds an entry for.
func (b *budget) people() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.buckets)
}
