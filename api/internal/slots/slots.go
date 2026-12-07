// Package slots is the two-level limiter the server bounds its work with:
// at most perKey holders at once for one key and total at once for every
// key together, a caller that finds no free slot waiting at most a fixed
// time. internal/httpx's RequestLimiter bounds requests per signed-in user
// with it, and internal/ops' filter limiter the filters that run per user.
// It imports nothing of the module, so that both may use it.
package slots

import (
	"context"
	"errors"
	"sync"
	"time"
)

// ErrNoSlot is Acquire's answer when the wait runs out.
var ErrNoSlot = errors.New("slots: no free slot")

// Limiter hands out slots: one of the key's own perKey slots, and one of
// total's. A key's slots exist only while someone holds or waits for one,
// so the map does not grow with every key the process has seen. Its zero
// value is not usable; make one with New.
type Limiter[K comparable] struct {
	wait   time.Duration
	perKey int
	total  chan struct{}

	mu   sync.Mutex
	keys map[K]*keySlots
}

// keySlots are one key's slots.
type keySlots struct {
	slots chan struct{}
	refs  int // holders and waiters
}

// New makes a limiter of perKey slots per key and total in all, each
// caller waiting at most wait. A size under one counts as one, so a
// limiter always lets a caller through eventually.
func New[K comparable](perKey, total int, wait time.Duration) *Limiter[K] {
	return &Limiter[K]{
		wait:   wait,
		perKey: max(perKey, 1),
		total:  make(chan struct{}, max(total, 1)),
		keys:   map[K]*keySlots{},
	}
}

// Acquire waits for one of key's slots and then one of the total, at most
// the limiter's wait for both, and returns the function that gives them
// back, which may be called more than once. It fails with ErrNoSlot when
// the wait runs out, and with ctx's error when ctx ends first; a ctx that
// has already ended takes nothing, not even a free slot. A caller that
// stops waiting gives back what it took.
//
// The key's own slot is taken first, so that one key's waiting callers hold
// none of the total while they wait. A free slot is taken at once, before
// the wait is looked at: when a slot and the timer are both ready, select
// picks either, so a caller delayed past its wait before it got here, as
// on a starved CPU, would otherwise be refused a slot nobody holds.
func (l *Limiter[K]) Acquire(ctx context.Context, key K) (release func(), err error) {
	timer := time.NewTimer(l.wait)
	defer timer.Stop()

	l.mu.Lock()
	u := l.keys[key]
	if u == nil {
		u = &keySlots{slots: make(chan struct{}, l.perKey)}
		l.keys[key] = u
	}
	u.refs++
	l.mu.Unlock()
	leave := func() {
		l.mu.Lock()
		u.refs--
		if u.refs == 0 {
			delete(l.keys, key)
		}
		l.mu.Unlock()
	}

	if err := ctx.Err(); err != nil {
		leave()
		return nil, err
	}
	select {
	case u.slots <- struct{}{}:
	default:
		select {
		case u.slots <- struct{}{}:
		case <-timer.C:
			leave()
			return nil, ErrNoSlot
		case <-ctx.Done():
			leave()
			return nil, ctx.Err()
		}
	}
	select {
	case l.total <- struct{}{}:
	default:
		select {
		case l.total <- struct{}{}:
		case <-timer.C:
			<-u.slots
			leave()
			return nil, ErrNoSlot
		case <-ctx.Done():
			<-u.slots
			leave()
			return nil, ctx.Err()
		}
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			<-l.total
			<-u.slots
			leave()
		})
	}, nil
}

// Limits are the limiter's sizes and wait, as New made them.
func (l *Limiter[K]) Limits() (perKey, total int, wait time.Duration) {
	return l.perKey, cap(l.total), l.wait
}

// InUse is how many slots of the total are held now.
func (l *Limiter[K]) InUse() int { return len(l.total) }

// Keys is how many keys hold or wait for a slot now.
func (l *Limiter[K]) Keys() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.keys)
}

// HeldBy is how many of key's own slots are taken now, by callers holding
// both slots and by callers that took their own and wait for one of the
// total.
func (l *Limiter[K]) HeldBy(key K) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	if u := l.keys[key]; u != nil {
		return len(u.slots)
	}
	return 0
}

// Waiting is how many callers wait for one of key's own slots now.
func (l *Limiter[K]) Waiting(key K) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	if u := l.keys[key]; u != nil {
		return u.refs - len(u.slots)
	}
	return 0
}
