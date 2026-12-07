package signin_test

import (
	"context"
	"io"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/auth/idptest"
	"github.com/eswan18/gray/api/internal/cli/signin"
	"github.com/eswan18/gray/api/internal/testlog"
)

// A stranger on this machine who reads the sign-in address from the
// browser opener's arguments can ask for it before the browser does,
// sign in at identity as itself, and send its callback at once: before the
// browser has even started, so before any second request for the address
// exists to be noticed. So Login holds an accepted answer until StartHold
// has passed since the address was first served, and a second request for
// the address before the sign-in is kept ends it. These tests move an
// injected clock; none waits on the real one.

// fakeClock is a clock tests move by hand, with timers that fire when it
// passes them (LoginOptions.Now and After).
type fakeClock struct {
	mu      sync.Mutex
	now     time.Time
	waiters []clockWaiter
}

type clockWaiter struct {
	at time.Time
	ch chan time.Time
}

func newFakeClock(start time.Time) *fakeClock { return &fakeClock{now: start} }

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) After(d time.Duration) <-chan time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	ch := make(chan time.Time, 1)
	if d <= 0 {
		ch <- c.now
		return ch
	}
	c.waiters = append(c.waiters, clockWaiter{at: c.now.Add(d), ch: ch})
	return ch
}

// Advance moves the clock on by d, firing every timer it passes.
func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
	kept := c.waiters[:0]
	for _, w := range c.waiters {
		if w.at.After(c.now) {
			kept = append(kept, w)
			continue
		}
		w.ch <- c.now
	}
	c.waiters = kept
}

// waiting is how many timers have not fired yet.
func (c *fakeClock) waiting() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.waiters)
}

// openRun is a LoginOpen running in the background.
type openRun struct {
	done    chan struct{}
	pending *signin.Pending
	err     error
}

func startLoginOpen(ctx context.Context, o signin.LoginOptions) *openRun {
	r := &openRun{done: make(chan struct{})}
	go func() {
		defer close(r.done)
		r.pending, r.err = signin.LoginOpen(ctx, o)
	}()
	return r
}

func (r *openRun) wait(t testing.TB) (*signin.Pending, error) {
	t.Helper()
	select {
	case <-r.done:
	case <-time.After(deadline):
		t.Fatal("LoginOpen never returned")
	}
	return r.pending, r.err
}

func (r *openRun) running() bool {
	select {
	case <-r.done:
		return false
	default:
		return true
	}
}

// heldLogin is a sign-in on a fake clock whose browser was opened, with
// the address it was given.
func heldLogin(t *testing.T, idp *idptest.IDP, prompt io.Writer) (*openRun, *fakeClock, string) {
	t.Helper()
	clock := newFakeClock(testNow)
	opened := make(chan string, 1)
	o := loginOptions(t, idp, nil, &listenRecorder{}, prompt)
	o.Now, o.After = clock.Now, clock.After
	o.Hold = 0 // StartHold
	o.OpenBrowser = viaPage(t, func(u string) error { opened <- u; return nil })
	run := startLoginOpen(context.Background(), o)
	select {
	case start := <-opened:
		return run, clock, start
	case <-time.After(deadline):
		t.Fatal("the browser was never opened")
		return nil, nil, ""
	}
}

func TestStartHoldIsFiveSeconds(t *testing.T) {
	assert.Equal(t, 5*time.Second, signin.StartHold)
}

func TestTheHoldStopsAStrangerWhoIsFirst(t *testing.T) {
	for _, tt := range []struct {
		name    string
		browser time.Duration // after the stranger, when the real browser asks for the address
	}{
		{"the browser asks 1 s later", time.Second},
		{"the browser asks 4 s later", 4 * time.Second},
		{"the browser asks 10 s later", 10 * time.Second},
	} {
		t.Run(tt.name, func(t *testing.T) {
			idp := newIDP(t)
			run, clock, start := heldLogin(t, idp, io.Discard)

			// The stranger is first, signs in as itself, and sends its
			// callback at once.
			stranger := get(noFollow(), start)
			require.NoError(t, stranger.err)
			require.Equal(t, http.StatusFound, stranger.status)
			idp.SignInAs(idptest.NewSub(), "mallory")
			callback := idp.Authorize(t, stranger.header.Get("Location"))
			strangersPage := make(chan page, 1)
			go func() { strangersPage <- get(noFollow(), callback) }()
			waitFor(t, "the hold", func() bool { return clock.waiting() == 1 })
			assert.Zero(t, idp.TokenCalls(), "nothing is redeemed during the hold")

			clock.Advance(tt.browser)
			if tt.browser < signin.StartHold {
				// Within the hold: the browser's request ends the
				// sign-in, before anything is redeemed, and the browser is
				// told why.
				browser := get(noFollow(), start)
				require.NoError(t, browser.err)
				assert.Contains(t, browser.body, "cancelled for safety")
				assert.Contains(t, browser.body, "gray login")
				assert.NotContains(t, browser.body, queryOf(t, callback).Get("state"))
				_, err := run.wait(t)
				require.ErrorIs(t, err, signin.ErrSignInAddressTaken)
				assert.Zero(t, idp.TokenCalls(), "the stranger's code was never redeemed")
				assert.Contains(t, (<-strangersPage).body, "Sign-in failed")
				return
			}

			// After the hold: the code is redeemed, and the sign-in is
			// handed back with the listener still open. The browser's
			// request, now, means that sign-in is not the person's to
			// keep: Close says so.
			pending, err := run.wait(t)
			require.NoError(t, err)
			assert.Equal(t, 1, idp.CodeCalls())
			require.NoError(t, pending.Taken(), "not taken yet")
			browser := get(noFollow(), start)
			require.NoError(t, browser.err)
			assert.Contains(t, browser.body, "cancelled for safety")
			require.ErrorIs(t, pending.Taken(), signin.ErrSignInAddressTaken, "Taken says so, and keeps listening")
			require.ErrorIs(t, pending.Close(), signin.ErrSignInAddressTaken)
		})
	}
}

func TestAnHonestSignInWaitsOutTheHold(t *testing.T) {
	t.Run("an answer within the hold waits, and says so", func(t *testing.T) {
		idp := newIDP(t)
		prompt := &testlog.Buffer{}
		run, clock, start := heldLogin(t, idp, prompt)
		go func() { _ = get(fakeBrowserClient(), start) }()
		waitFor(t, "the hold", func() bool { return clock.waiting() == 1 })
		assert.Contains(t, prompt.String(), "Finishing the sign-in in 5 seconds")
		assert.True(t, run.running())
		clock.Advance(signin.StartHold)
		pending, err := run.wait(t)
		require.NoError(t, err)
		require.NoError(t, pending.Close())
		assert.NotEmpty(t, pending.Tokens().Refresh.Reveal())
	})

	t.Run("an answer after the hold does not wait", func(t *testing.T) {
		idp := newIDP(t)
		prompt := &testlog.Buffer{}
		run, clock, start := heldLogin(t, idp, prompt)
		p := get(noFollow(), start)
		require.NoError(t, p.err)
		clock.Advance(signin.StartHold + time.Second) // the person took 6 s to sign in
		back := idp.Authorize(t, p.header.Get("Location"))
		go func() { _ = get(noFollow(), back) }()
		pending, err := run.wait(t)
		require.NoError(t, err)
		require.NoError(t, pending.Close())
		assert.NotContains(t, prompt.String(), "Finishing the sign-in")
		assert.Zero(t, clock.waiting())
	})

	t.Run("no hold without a sign-in address", func(t *testing.T) {
		// --no-browser serves no address, so nothing can take it.
		idp := newIDP(t)
		clock := newFakeClock(testNow)
		paste, write := io.Pipe()
		defer func() { _ = write.Close() }()
		prompt := &testlog.Buffer{}
		o := loginOptions(t, idp, nil, &listenRecorder{}, prompt)
		o.Now, o.After, o.Hold, o.Paste = clock.Now, clock.After, 0, paste
		run := startLoginOpen(context.Background(), o)
		back := idp.Authorize(t, waitForAuthorizeURL(t, idp, prompt))
		_, err := io.WriteString(write, back+"\n")
		require.NoError(t, err)
		pending, err := run.wait(t)
		require.NoError(t, err)
		require.NoError(t, pending.Close())
		assert.Zero(t, clock.waiting())
	})
}

// fakeBrowserClient follows redirects, as a browser does.
func fakeBrowserClient() *http.Client { return newBrowser().client }
