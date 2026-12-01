package auth

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/auth/idptest"
)

// syncBuffer is a bytes.Buffer safe for the concurrent writes of a log
// handler.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) lines() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.Split(strings.TrimSpace(b.buf.String()), "\n")
}

func (b *syncBuffer) reset() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf.Reset()
}

// captureLogs sends slog's default logger, at info level and above, to a
// buffer for the rest of the test.
func captureLogs(t *testing.T) *syncBuffer {
	t.Helper()
	var buf syncBuffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

// Requests anyone can send, refused without a call to identity, write at
// most about one log line a second per message, never one a request.
func TestRefusedRequestsDoNotFloodTheLog(t *testing.T) {
	buf := captureLogs(t)
	e := newEnv(t, withAllowed(idptest.NewSub()))

	// Spend the exchange share first, as a flood would: these calls reach
	// identity, are bounded by the budget, and may each be logged.
	for i := range int(callShareBurst) {
		madeUp := strings.Repeat("L", 42) + string(rune('a'+i)) + "="
		e.callback(t, e.login(nil), func(r *http.Request) {
			q := r.URL.Query()
			q.Set("code", madeUp)
			r.URL.RawQuery = q.Encode()
		})
	}
	buf.reset()

	// One free login gives genuine sign-in cookies to replay at any rate.
	login := e.login(nil)
	back, err := url.Parse(e.idp.Authorize(t, login.Header().Get("Location")))
	require.NoError(t, err)
	callback := func(edit func(q url.Values), withCookies bool) {
		q := back.Query()
		edit(q)
		req := httptest.NewRequest(http.MethodGet, e.cfg.AppBaseURL+"/oauth/callback?"+q.Encode(), nil)
		if withCookies {
			for _, c := range browserCookies(login) {
				req.AddCookie(c)
			}
		}
		rec := e.route(req)
		require.Equal(t, e.cfg.AppBaseURL+"/?error=sign_in_failed", rec.Header().Get("Location"))
	}
	kinds := []func(){
		func() { callback(func(url.Values) {}, false) },                                              // no sign-in cookies
		func() { callback(func(q url.Values) { q.Set("state", "x") }, true) },                        // a bad state
		func() { callback(func(q url.Values) { q.Set("code", "short") }, true) },                     // a bad code
		func() { callback(func(q url.Values) { q.Set("error", "access_denied") }, true) },            // error=
		func() { callback(func(q url.Values) { q.Set("code", strings.Repeat("M", 43)+"=") }, true) }, // budget spent
	}
	for i := range 200 {
		kinds[i%len(kinds)]()
	}

	// Bearer refusals: malformed headers, bad tokens, callers off the list.
	for i := range 200 {
		var req *http.Request
		switch i % 3 {
		case 0:
			req = bearerRequest(http.MethodGet, "not-a-token")
		case 1:
			req = httptest.NewRequest(http.MethodGet, testAppBase+"/api/v1/tasks", nil)
			req.Header.Set("Authorization", "Basic eDp5")
		default:
			req = bearerRequest(http.MethodGet, e.idp.BearerToken(idptest.NewSub(), "gray:read"))
		}
		res := e.serve(req)
		require.False(t, res.called)
	}
	// Forged refresh cookies and bad session tokens.
	for i := range 200 {
		forged := strings.Repeat("N", 42) + string(rune('A'+i%26)) + "=." + strings.Repeat("O", 43)
		e.serve(sessionRequest(http.MethodGet, &http.Cookie{Name: e.auth.cookieName(cookieRefreshToken), Value: forged}))
		e.serve(sessionRequest(http.MethodGet, e.tokenCookie("not.a.token")))
	}

	lines := buf.lines()
	var loud []string
	for _, l := range lines {
		if strings.Contains(l, "level=WARN") || strings.Contains(l, "level=ERROR") {
			loud = append(loud, l)
		}
	}
	assert.LessOrEqual(t, len(loud), 1, "at WARN or above: %v", loud)
	assert.LessOrEqual(t, len(lines), 4, "at INFO or above, one line per message: %v", lines)
	assert.Equal(t, int(callShareBurst), e.idp.CodeCalls(), "nothing past the budget reached identity")

	// A second later each message may appear once more, and no more.
	e.clock.Advance(logInterval)
	buf.reset()
	for range 50 {
		e.serve(bearerRequest(http.MethodGet, "not-a-token"))
	}
	assert.Len(t, buf.lines(), 1)
}

func TestLogLimiter(t *testing.T) {
	buf := captureLogs(t)
	clock := newTestClock()
	l := newLogLimiter(clock.Now)
	for range 10 {
		l.log(t.Context(), slog.LevelWarn, "a")
		l.log(t.Context(), slog.LevelWarn, "b")
	}
	assert.Len(t, buf.lines(), 2, "each message once")
	clock.Advance(logInterval - time.Millisecond)
	l.log(t.Context(), slog.LevelWarn, "a")
	assert.Len(t, buf.lines(), 2)
	clock.Advance(time.Millisecond)
	l.log(t.Context(), slog.LevelWarn, "a")
	assert.Len(t, buf.lines(), 3)
}
