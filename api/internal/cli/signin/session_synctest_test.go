package signin_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptrace"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/prefs"
	"github.com/eswan18/gray/api/internal/cli/signin"
	"github.com/eswan18/gray/api/internal/cli/store"
	"github.com/eswan18/gray/api/internal/cli/store/storetest"
)

// These tests run a Session in a synctest bubble, where the clock moves
// only when every goroutine waits, against an in-memory token endpoint, so
// that a 15-second or 60-second timeout takes no real time.

// fakeTokens is an in-memory token endpoint: a transport answering every
// refresh with new tokens, or holding it until its context ends.
type fakeTokens struct {
	mu    sync.Mutex
	calls int
	hold  bool
	t     testing.TB
}

func (f *fakeTokens) RoundTrip(r *http.Request) (*http.Response, error) {
	f.mu.Lock()
	f.calls++
	hold := f.hold
	f.mu.Unlock()
	_, _ = io.Copy(io.Discard, r.Body)
	// A real transport tells the trace it has written the request.
	if trace := httptrace.ContextClientTrace(r.Context()); trace != nil && trace.WroteHeaders != nil {
		trace.WroteHeaders()
	}
	if hold {
		<-r.Context().Done()
		return nil, r.Context().Err()
	}
	body, _ := json.Marshal(map[string]any{
		"access_token": "acc-" + randomHex(f.t, 16), "refresh_token": "ref-" + randomHex(f.t, 16),
		"token_type": "Bearer", "expires_in": 3600, "scope": "gray:read gray:write",
	})
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}},
		Body: io.NopCloser(strings.NewReader(string(body))), ContentLength: int64(len(body)), Request: r}, nil
}

func (f *fakeTokens) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

// stallingKeychain is a keychain whose chosen operations wait until the
// test ends.
type stallingKeychain struct {
	*storetest.MemoryKeychain
	mu    sync.Mutex
	stall map[string]bool
	stop  chan struct{}
}

func (k *stallingKeychain) stalls(op string) bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.stall[op]
}

func (k *stallingKeychain) set(op string, stall bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.stall[op] = stall
}

func (k *stallingKeychain) Get(service, account string) (string, error) {
	if k.stalls("get") {
		<-k.stop
		return "", errors.New("stopped")
	}
	return k.MemoryKeychain.Get(service, account)
}

func (k *stallingKeychain) Set(service, account, secret string) error {
	if k.stalls("set") {
		<-k.stop
		return errors.New("stopped")
	}
	return k.MemoryKeychain.Set(service, account, secret)
}

// bubbleSession is a stored sign-in in the keychain, near its expiry, and a
// Session over it, made inside a bubble.
type bubbleSession struct {
	kc      *stallingKeychain
	st      *store.Store
	seed    store.Tokens
	tokens  *fakeTokens
	lock    string
	notices *notices
	session *signin.Session
}

func newBubbleSession(t *testing.T) *bubbleSession {
	t.Helper()
	server := mustServer(t, testServer)
	dir := prefs.ServerDir(filepath.Join(t.TempDir(), "config"), server)
	b := &bubbleSession{
		kc:      &stallingKeychain{MemoryKeychain: storetest.NewMemoryKeychain(), stall: map[string]bool{}, stop: make(chan struct{})},
		tokens:  &fakeTokens{t: t},
		lock:    filepath.Join(dir, "lock"),
		notices: &notices{},
	}
	t.Cleanup(func() { close(b.kc.stop) })
	b.st = store.Open(store.Options{ConfigDir: configOf(dir), Dir: dir, Account: prefs.ServerKey(server), Keychain: b.kc})
	id := identityAt(t, "http://127.0.0.1:7")
	b.seed = store.Tokens{Access: store.NewSecret("acc-" + randomHex(t, 16)), Refresh: store.NewSecret("ref-" + randomHex(t, 16)),
		ExpiresAt: time.Now().Add(30 * time.Second), Scope: "gray:read gray:write", ClientID: id.ClientID,
		TokenURL: id.TokenEndpoint()}
	require.NoError(t, b.st.Save(b.seed))
	b.session = signin.NewSession(signin.SessionOptions{
		Store:    b.st,
		Identity: func(context.Context) (signin.Identity, error) { return id, nil },
		Locker:   signin.FileLocker(),
		LockPath: b.lock,
		HTTP:     &http.Client{Transport: b.tokens},
		Notice:   b.notices.add,
	})
	return b
}

// lockIsFree reports whether the lock can be taken at once.
func (b *bubbleSession) lockIsFree(t *testing.T) bool {
	t.Helper()
	unlock, err := signin.FileLocker().Lock(context.Background(), b.lock, time.Millisecond)
	if err != nil {
		return false
	}
	require.NoError(t, unlock())
	return true
}

// The refresh request has a timeout of its own, 15 seconds by default.
func TestRefreshTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBubbleSession(t)
		b.tokens.hold = true
		start := time.Now()
		_, err := b.session.Token(context.Background())
		var re *signin.RefreshError
		require.ErrorAs(t, err, &re)
		assert.Equal(t, signin.DefaultRefreshTimeout, time.Since(start))
		assert.True(t, re.Unknown, "a request sent and not answered may have been applied")
		var na *signin.NoAnswerError
		require.ErrorAs(t, err, &na)
		assert.True(t, na.Timeout)
		stored, _, err := b.st.Load()
		require.NoError(t, err)
		sameTokens(t, b.seed, stored)
		assert.True(t, b.lockIsFree(t))
	})
}

// The command's cancellation does not cut the refresh short; its own
// timeout still bounds it.
func TestRefreshIgnoresTheCommandsCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBubbleSession(t)
		b.tokens.hold = true
		ctx, cancel := context.WithCancel(context.Background())
		go func() {
			time.Sleep(time.Second)
			cancel()
		}()
		start := time.Now()
		_, err := b.session.Token(ctx)
		require.Error(t, err)
		assert.Equal(t, signin.DefaultRefreshTimeout, time.Since(start))
	})
}

// A keychain that does not answer while the lock is held (an unlock prompt
// nobody answers) is given StoreTimeout; then the lock is released with a
// clear error. Reading, nothing is refreshed; writing the renewed sign-in,
// the command goes on with it in memory.
func TestStoreTimeoutUnderTheLock(t *testing.T) {
	t.Run("reading", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			b := newBubbleSession(t)
			// Token's first read works; the read under the lock stalls.
			calls := 0
			stallSecond := &countingKeychain{stallingKeychain: b.kc, stallAfter: 1, calls: &calls}
			b.session = signin.NewSession(signin.SessionOptions{
				Store: store.Open(store.Options{ConfigDir: configOf(filepath.Dir(b.lock)), Dir: filepath.Dir(b.lock),
					Account: prefs.ServerKey(mustServer(t, testServer)), Keychain: stallSecond}),
				Identity: func(context.Context) (signin.Identity, error) { return identityAt(t, "http://127.0.0.1:7"), nil },
				Locker:   signin.FileLocker(), LockPath: b.lock, HTTP: &http.Client{Transport: b.tokens},
			})
			start := time.Now()
			_, err := b.session.Token(context.Background())
			require.ErrorIs(t, err, store.ErrKeychainTimedOut, "the store's own bound on each keychain call")
			assert.Equal(t, store.KeychainTimeout, time.Since(start))
			assert.Contains(t, err.Error(), "unlock")
			assert.Equal(t, 0, b.tokens.count(), "a refresh was sent")
			assert.True(t, b.lockIsFree(t), "the lock was kept")
		})
	})
	t.Run("writing the renewed sign-in", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			b := newBubbleSession(t)
			b.kc.set("set", true)
			start := time.Now()
			got, err := b.session.Token(context.Background())
			require.NoError(t, err, "the renewed sign-in is used for this command")
			assert.Equal(t, store.KeychainTimeout, time.Since(start))
			differentToken(t, b.seed.Access.Reveal(), got, "access token")
			require.Len(t, b.notices.all(), 1)
			assert.Contains(t, b.notices.all()[0], "did not answer in time")
			assert.Contains(t, b.notices.all()[0], "gray login")
			assert.True(t, b.lockIsFree(t), "the lock was kept")
			again, err := b.session.Token(context.Background())
			require.NoError(t, err)
			sameToken(t, got, again, "access token")
			assert.Equal(t, 1, b.tokens.count())
		})
	})
	t.Run("the Session's own backstop", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			b := newBubbleSession(t)
			calls := 0
			stallSecond := &countingKeychain{stallingKeychain: b.kc, stallAfter: 1, calls: &calls}
			b.session = signin.NewSession(signin.SessionOptions{
				Store: store.Open(store.Options{ConfigDir: configOf(filepath.Dir(b.lock)), Dir: filepath.Dir(b.lock),
					Account: prefs.ServerKey(mustServer(t, testServer)), Keychain: stallSecond, KeychainTimeout: time.Hour}),
				Identity: func(context.Context) (signin.Identity, error) { return identityAt(t, "http://127.0.0.1:7"), nil },
				Locker:   signin.FileLocker(), LockPath: b.lock, HTTP: &http.Client{Transport: b.tokens},
			})
			start := time.Now()
			_, err := b.session.Token(context.Background())
			require.ErrorIs(t, err, signin.ErrStoreTimedOut)
			assert.Equal(t, signin.StoreTimeout, time.Since(start))
			assert.True(t, b.lockIsFree(t), "the lock was kept")
		})
	})
}

// countingKeychain stalls every Get after the first stallAfter.
type countingKeychain struct {
	*stallingKeychain
	stallAfter int
	calls      *int
	mu         sync.Mutex
}

func (k *countingKeychain) Get(service, account string) (string, error) {
	k.mu.Lock()
	*k.calls++
	n := *k.calls
	k.mu.Unlock()
	if n > k.stallAfter {
		<-k.stop
		return "", errors.New("stopped")
	}
	return k.MemoryKeychain.Get(service, account)
}
