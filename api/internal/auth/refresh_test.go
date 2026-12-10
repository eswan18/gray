package auth

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/auth/idptest"
)

// subOf reads a token's sub without checking it.
func subOf(t *testing.T, token string) string {
	t.Helper()
	parts := strings.Split(token, ".")
	require.Len(t, parts, 3)
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	require.NoError(t, err)
	var c struct {
		Sub string `json:"sub"`
	}
	require.NoError(t, json.Unmarshal(raw, &c))
	return c.Sub
}

func maxAge(t *testing.T, c *http.Cookie) int {
	t.Helper()
	require.NotNil(t, c)
	return c.MaxAge
}

// expiring is a sign-in whose access token has left seconds to live.
func (e *testEnv) expiring(sub string, left time.Duration) idptest.Tokens {
	return e.idp.Grant(idptest.GrantOptions{Sub: sub, AccessExp: e.clock.Now().Add(left)})
}

func TestATokenNearExpiryIsRefreshed(t *testing.T) {
	e := newEnv(t)
	sub := idptest.NewSub()
	g := e.expiring(sub, 30*time.Second)
	res := e.serve(sessionRequest(http.MethodGet, e.tokenCookie(g.Access), e.refreshCookie(g.Refresh)))

	require.NotNil(t, res.caller)
	assert.Equal(t, uuid.MustParse(sub), res.caller.Sub)
	assert.Equal(t, 1, e.idp.RefreshCalls())

	tok, ref := res.cookie(cookieToken), res.cookie(cookieRefreshToken)
	require.NotNil(t, tok)
	require.NotNil(t, ref)
	assert.NotEqual(t, g.Access, tok.Value)
	assert.NotEqual(t, g.Refresh, ref.Value)
	assert.Equal(t, 3600, maxAge(t, tok), "Max-Age is the response's expires_in")
	assert.Equal(t, 30*24*60*60, maxAge(t, ref))
	assert.Nil(t, res.cookie(cookieBackoff))
	_, err := e.auth.validateSession(context.Background(), tok.Value)
	assert.NoError(t, err)

	// The request to identity: the refresh grant, client_secret_post.
	reqs := e.idp.TokenRequests()
	require.Len(t, reqs, 1)
	assert.Equal(t, "refresh_token", reqs[0].Get("grant_type"))
	assert.Equal(t, g.Refresh, reqs[0].Get("refresh_token"))
	assert.Equal(t, e.cfg.IDPClientID, reqs[0].Get("client_id"))
	assert.Equal(t, e.cfg.IDPClientSecret, reqs[0].Get("client_secret"))
	assert.Empty(t, reqs[0].Get("resource"))
}

func TestATokenWithMoreThanAMinuteLeftIsNotRefreshed(t *testing.T) {
	e := newEnv(t)
	g := e.expiring(idptest.NewSub(), refreshBefore+time.Second)
	res := e.serve(sessionRequest(http.MethodGet, e.tokenCookie(g.Access), e.refreshCookie(g.Refresh)))
	require.NotNil(t, res.caller)
	assert.Equal(t, 0, e.idp.RefreshCalls())
	assert.Empty(t, res.rec.Header().Values("Set-Cookie"))
}

func TestAnAbsentExpiredOrUnreadableTokenIsRefreshed(t *testing.T) {
	e := newEnv(t)
	for name, access := range map[string]func(g idptest.Tokens) *http.Cookie{
		"absent":     func(idptest.Tokens) *http.Cookie { return nil },
		"expired":    func(idptest.Tokens) *http.Cookie { return nil },
		"unreadable": func(idptest.Tokens) *http.Cookie { return e.tokenCookie("not.a.token") },
	} {
		t.Run(name, func(t *testing.T) {
			sub := idptest.NewSub()
			g := e.expiring(sub, -time.Minute)
			cookies := []*http.Cookie{e.refreshCookie(g.Refresh)}
			if c := access(g); c != nil {
				cookies = append(cookies, c)
			}
			if name == "expired" {
				cookies = append(cookies, e.tokenCookie(g.Access))
			}
			res := e.serve(sessionRequest(http.MethodGet, cookies...))
			require.NotNil(t, res.caller)
			assert.Equal(t, uuid.MustParse(sub), res.caller.Sub)
			require.NotNil(t, res.cookie(cookieToken))
			assert.Equal(t, sub, subOf(t, res.cookie(cookieToken).Value))
		})
	}
	assert.Equal(t, 3, e.idp.RefreshCalls())
}

func TestNoRefreshWithoutARefreshCookie(t *testing.T) {
	e := newEnv(t)
	g := e.expiring(idptest.NewSub(), 30*time.Second)
	res := e.serve(sessionRequest(http.MethodGet, e.tokenCookie(g.Access)))
	assert.NotNil(t, res.caller, "the token is still good for 30 s")
	g = e.expiring(idptest.NewSub(), -time.Second)
	res = e.serve(sessionRequest(http.MethodGet, e.tokenCookie(g.Access)))
	assert.Nil(t, res.caller)
	assert.Equal(t, 0, e.idp.RefreshCalls())
}

func TestNoRefreshWhileBackingOff(t *testing.T) {
	e := newEnv(t)
	g := e.expiring(idptest.NewSub(), 30*time.Second)
	res := e.serve(sessionRequest(http.MethodGet, e.tokenCookie(g.Access), e.refreshCookie(g.Refresh),
		&http.Cookie{Name: e.auth.cookieName(cookieBackoff), Value: "1"}))
	assert.NotNil(t, res.caller, "the current token is used as it is")
	assert.Equal(t, 0, e.idp.RefreshCalls())
	assert.Empty(t, res.rec.Header().Values("Set-Cookie"))
}

func TestNoRefreshWithoutClientCredentials(t *testing.T) {
	e := newEnv(t, func(c *configT) { c.IDPClientSecret = "" })
	g := e.expiring(idptest.NewSub(), 30*time.Second)
	res := e.serve(sessionRequest(http.MethodGet, e.tokenCookie(g.Access),
		&http.Cookie{Name: e.auth.cookieName(cookieRefreshToken), Value: g.Refresh}))
	assert.NotNil(t, res.caller)
	assert.Equal(t, 0, e.idp.RefreshCalls())
}

func TestDeferredRenewalPrecedesAnyOperation(t *testing.T) {
	e := newEnv(t)
	g := e.expiring(idptest.NewSub(), -time.Minute)
	request := func() *http.Request {
		r := sessionRequest(http.MethodPost, e.refreshCookie(g.Refresh))
		r.Header.Set("Gray-Session", "defer-renewal")
		return r
	}
	res := e.serve(request())
	assert.False(t, res.called)
	assert.Equal(t, http.StatusPreconditionRequired, res.rec.Code)
	assert.Equal(t, "renew", res.rec.Header().Get("Gray-Session"))
	assert.Empty(t, res.rec.Header().Values("Set-Cookie"))
	assert.Zero(t, e.idp.RefreshCalls())

	// The independent browser check is the only request that spends the grant.
	renewed := httptest.NewRecorder()
	e.auth.RenewSession(renewed, sessionRequest(http.MethodPost, e.refreshCookie(g.Refresh)))
	require.Equal(t, http.StatusNoContent, renewed.Code)
	assert.Zero(t, e.userCount(), "renewal did not look up or provision the user")
	r := sessionRequest(http.MethodPost, browserCookies(renewed)...)
	r.Header.Set("Gray-Session", "defer-renewal")
	assert.NotNil(t, e.serve(r).caller)
	assert.Equal(t, 1, e.idp.RefreshCalls())
}

func TestExpiredAccessDuringAnIdentityOutageRecovers(t *testing.T) {
	e := newEnv(t)
	g := e.expiring(idptest.NewSub(), -time.Minute)
	e.idp.FailToken(http.StatusInternalServerError, "server_error")
	for _, access := range []string{"", g.Access} {
		req := func() *http.Request {
			return sessionRequest(http.MethodPost, e.tokenCookie(access), e.refreshCookie(g.Refresh))
		}
		res := e.serve(req())
		require.NotNil(t, res.cookie(cookieBackoff))
		r := req()
		r.AddCookie(res.cookie(cookieBackoff))
		for _, failure := range []result{res, e.serve(r)} {
			assert.False(t, failure.called)
			assert.Equal(t, http.StatusServiceUnavailable, failure.rec.Code)
			assert.Equal(t, "unavailable", failure.rec.Header().Get("Gray-Session"))
			assert.Equal(t, "30", failure.rec.Header().Get("Retry-After"))
			assert.Nil(t, failure.cookie(cookieRefreshToken))
			assert.Nil(t, failure.cookie(cookieAccount))
		}
	}
	assert.Equal(t, 1, e.idp.RefreshCalls())
	e.idp.FailToken(0, "")
	e.clock.Advance(refreshFailureMemory)
	res := e.serve(sessionRequest(http.MethodGet, e.refreshCookie(g.Refresh)))
	require.NotNil(t, res.caller)
	assert.Equal(t, 2, e.idp.RefreshCalls())
}

func TestTwentyConcurrentRefreshesMakeOneCall(t *testing.T) {
	for _, withToken := range []bool{true, false} {
		t.Run(fmt.Sprintf("token cookie %t", withToken), func(t *testing.T) {
			e := newEnv(t)
			sub := idptest.NewSub()
			g := e.expiring(sub, 30*time.Second)
			e.idp.DelayToken(300 * time.Millisecond)

			results := make([]result, 20)
			var wg sync.WaitGroup
			for i := range results {
				cookies := []*http.Cookie{e.refreshCookie(g.Refresh)}
				if withToken {
					cookies = append(cookies, e.tokenCookie(g.Access))
				}
				req := sessionRequest(http.MethodGet, cookies...)
				wg.Go(func() { results[i] = e.serve(req) })
			}
			wg.Wait()

			assert.Equal(t, 1, e.idp.RefreshCalls())
			first := results[0].cookie(cookieToken)
			require.NotNil(t, first)
			for _, r := range results {
				require.NotNil(t, r.caller)
				assert.Equal(t, uuid.MustParse(sub), r.caller.Sub)
				assert.Equal(t, first.Value, r.cookie(cookieToken).Value)
				assert.Equal(t, results[0].cookie(cookieRefreshToken).Value, r.cookie(cookieRefreshToken).Value)
			}
			assert.False(t, e.idp.Revoked(e.unseal(results[0].cookie(cookieRefreshToken).Value)))
		})
	}
}

// Two people refreshing at the same moment, neither with a token cookie,
// each get their own tokens: the collapse is keyed on the refresh token.
// Every step that waits on identity or the database has generousTime, not
// the server's limits, so that load cannot leave a request with no caller
// for a limit this test is not about.
func TestTwoUsersRefreshingConcurrentlyGetTheirOwnTokens(t *testing.T) {
	e := newEnv(t)
	subs := []string{idptest.NewSub(), idptest.NewSub()}
	grants := []idptest.Tokens{e.expiring(subs[0], -time.Minute), e.expiring(subs[1], -time.Minute)}
	e.idp.DelayToken(300 * time.Millisecond)

	type outcome struct {
		user int
		res  result
	}
	outcomes := make([]outcome, 10)
	var wg sync.WaitGroup
	for i := range outcomes {
		u := i % 2
		req := sessionRequest(http.MethodGet, e.refreshCookie(grants[u].Refresh))
		wg.Go(func() { outcomes[i] = outcome{user: u, res: e.serve(req)} })
	}
	wg.Wait()

	assert.Equal(t, 2, e.idp.RefreshCalls())
	refreshes := map[int]string{}
	for _, o := range outcomes {
		require.NotNil(t, o.res.caller, "user %d: %s", o.user, o.res.why())
		assert.Equal(t, uuid.MustParse(subs[o.user]), o.res.caller.Sub)
		tok := o.res.cookie(cookieToken)
		require.NotNil(t, tok)
		assert.Equal(t, subs[o.user], subOf(t, tok.Value), "user %d got someone else's token", o.user)
		require.NotNil(t, o.res.cookie(cookieRefreshToken))
		ref := o.res.cookie(cookieRefreshToken).Value
		if prev, ok := refreshes[o.user]; ok {
			assert.Equal(t, prev, ref)
		}
		refreshes[o.user] = ref
	}
	assert.NotEqual(t, refreshes[0], refreshes[1])
}

// A request sent before the browser had the new cookies, arriving just
// after the refresh, gets the same new tokens and spends nothing. After ten
// seconds it is no longer shared: identity sees the spent token, refuses it
// and ends the sign-in.
func TestASuccessIsSharedForTenSeconds(t *testing.T) {
	e := newEnv(t)
	g := e.expiring(idptest.NewSub(), 50*time.Second)
	old := func() *http.Request {
		return sessionRequest(http.MethodGet, e.tokenCookie(g.Access), e.refreshCookie(g.Refresh))
	}
	first := e.serve(old())
	require.NotNil(t, first.caller)
	newRefresh := e.unseal(first.cookie(cookieRefreshToken).Value)

	e.clock.Advance(refreshShare - time.Second)
	second := e.serve(old())
	require.NotNil(t, second.caller)
	assert.Equal(t, 1, e.idp.RefreshCalls())
	assert.Equal(t, first.cookie(cookieToken).Value, second.cookie(cookieToken).Value)
	assert.Equal(t, newRefresh, e.unseal(second.cookie(cookieRefreshToken).Value))

	e.clock.Advance(time.Second)
	third := e.serve(old())
	assert.Equal(t, 2, e.idp.RefreshCalls())
	assert.Nil(t, third.caller)
	assert.Equal(t, -1, maxAge(t, third.cookie(cookieToken)))
	assert.True(t, e.idp.Revoked(newRefresh), "reuse revoked the sign-in")
}

func TestRefreshRefusalLogsOnlyKnownCategories(t *testing.T) {
	e := newEnvNoDB(t)
	for description, reason := range map[string]string{
		"Refresh token has already been used; every token issued from it has been revoked": "already used",
		"Refresh token has expired": "expired",
		"private provider detail":   "unspecified",
	} {
		body, err := json.Marshal(map[string]string{"error": "invalid_grant", "error_description": description})
		require.NoError(t, err)
		e.idp.SetTokenResponse(http.StatusBadRequest, "application/json", body)
		_, err = e.auth.callRefresh(context.Background(), "unused")
		require.ErrorIs(t, err, errRefreshRejected)
		assert.Contains(t, err.Error(), "("+reason+")")
		assert.NotContains(t, err.Error(), description)
	}
}

// Only invalid_grant ends a session.
func TestADefiniteRefusalClearsTheSession(t *testing.T) {
	for _, code := range []string{"invalid_grant"} {
		t.Run(code, func(t *testing.T) {
			e := newEnv(t)
			e.idp.FailToken(http.StatusBadRequest, code)
			g := e.expiring(idptest.NewSub(), 30*time.Second)
			res := e.serve(sessionRequest(http.MethodGet, e.tokenCookie(g.Access), e.refreshCookie(g.Refresh)))
			assert.True(t, res.called)
			assert.Nil(t, res.caller, "the sign-in is over, though the token has 30 s left")
			assert.Equal(t, -1, maxAge(t, res.cookie(cookieToken)))
			assert.Equal(t, -1, maxAge(t, res.cookie(cookieRefreshToken)))
			assert.Nil(t, res.cookie(cookieBackoff))
		})
	}
	t.Run("a spent refresh token", func(t *testing.T) {
		e := newEnv(t)
		g := e.expiring(idptest.NewSub(), 30*time.Second)
		// Spend g's refresh token elsewhere first, as another server process
		// or a copied cookie would.
		_, err := e.another(e.cfg).callRefresh(context.Background(), g.Refresh)
		require.NoError(t, err)

		res := e.serve(sessionRequest(http.MethodGet, e.tokenCookie(g.Access), e.refreshCookie(g.Refresh)))
		assert.Nil(t, res.caller)
		assert.Equal(t, -1, maxAge(t, res.cookie(cookieRefreshToken)))
	})
}

func TestOtherRefreshFailuresBackOffAndKeepTheSession(t *testing.T) {
	cases := map[string]func(e *testEnv){
		"500":                     func(e *testEnv) { e.idp.FailToken(http.StatusInternalServerError, "") },
		"server_error":            func(e *testEnv) { e.idp.FailToken(http.StatusInternalServerError, "server_error") },
		"temporarily_unavailable": func(e *testEnv) { e.idp.FailToken(http.StatusServiceUnavailable, "temporarily_unavailable") },
		"invalid_client":          func(e *testEnv) { e.idp.FailToken(http.StatusUnauthorized, "invalid_client") },
		"invalid_request":         func(e *testEnv) { e.idp.FailToken(http.StatusBadRequest, "invalid_request") },
		"unauthorized_client":     func(e *testEnv) { e.idp.FailToken(http.StatusBadRequest, "unauthorized_client") },
		"invalid_scope":           func(e *testEnv) { e.idp.FailToken(http.StatusBadRequest, "invalid_scope") },
		"an unknown code":         func(e *testEnv) { e.idp.FailToken(http.StatusBadRequest, "something_new") },
		"429 with no body":        func(e *testEnv) { e.idp.FailToken(http.StatusTooManyRequests, "") },
		"400 with no body":        func(e *testEnv) { e.idp.FailToken(http.StatusBadRequest, "") },
		// A success that is no token response, as a proxy's error page sent
		// with 200 is, is no verdict: it signs no one out.
		"200 with no body": func(e *testEnv) { e.idp.FailToken(http.StatusOK, "") },
		"200 with an HTML page": func(e *testEnv) {
			e.idp.SetTokenResponse(http.StatusOK, "text/html", []byte("<html><body>Service unavailable</body></html>"))
		},
		"200 saying invalid_grant": func(e *testEnv) { e.idp.FailToken(http.StatusOK, "invalid_grant") },
		// Identity answers invalid_grant with 400, as RFC 6749 section 5.2
		// has it, and its integration guide ends a session on that pair
		// only: the same code with any other status is something else's
		// answer, such as a proxy's or a bug's, and no verdict on the grant.
		"401 saying invalid_grant": func(e *testEnv) { e.idp.FailToken(http.StatusUnauthorized, "invalid_grant") },
		"403 saying invalid_grant": func(e *testEnv) { e.idp.FailToken(http.StatusForbidden, "invalid_grant") },
		"500 saying invalid_grant": func(e *testEnv) { e.idp.FailToken(http.StatusInternalServerError, "invalid_grant") },
		"503 saying invalid_grant": func(e *testEnv) { e.idp.FailToken(http.StatusServiceUnavailable, "invalid_grant") },
		// Nor is a redirect, which is not followed, whatever its body says.
		"a redirect saying invalid_grant": func(e *testEnv) {
			e.idp.SetTokenResponse(http.StatusTemporaryRedirect, "application/json", []byte(`{"error":"invalid_grant"}`))
		},
		"a timeout": func(e *testEnv) {
			e.auth.refreshTimeout = 100 * time.Millisecond
			e.idp.HoldToken(e.t)
		},
		"identity down": func(e *testEnv) { e.auth.cfg.IDPBaseURL = "http://127.0.0.1:1" },
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			sub := idptest.NewSub()
			g := e.expiring(sub, 30*time.Second)
			setup(e)
			res := e.serve(sessionRequest(http.MethodGet, e.tokenCookie(g.Access), e.refreshCookie(g.Refresh)))
			require.NotNil(t, res.caller, "the current token is still good")
			assert.Equal(t, uuid.MustParse(sub), res.caller.Sub)
			backoff := res.cookie(cookieBackoff)
			require.NotNil(t, backoff)
			assert.Equal(t, 30, backoff.MaxAge)
			assert.Nil(t, res.cookie(cookieToken), "the token cookie is kept")
			assert.Nil(t, res.cookie(cookieRefreshToken), "the refresh cookie is kept")
		})
	}
}

// A failure is remembered as long as the backoff cookie lasts, so a request
// sent before the browser had that cookie does not try the same refresh
// token again: the failure may have been a timeout on a refresh identity
// completed, and a second try would spend the token twice.
func TestAFailureIsRememberedForTheBackoff(t *testing.T) {
	e := newEnv(t)
	g := e.expiring(idptest.NewSub(), 50*time.Second)
	req := func() *http.Request {
		return sessionRequest(http.MethodGet, e.tokenCookie(g.Access), e.refreshCookie(g.Refresh))
	}
	e.idp.FailToken(http.StatusInternalServerError, "")
	require.NotNil(t, e.serve(req()).cookie(cookieBackoff))
	e.idp.FailToken(0, "")

	e.clock.Advance(time.Second)
	res := e.serve(req())
	assert.Equal(t, 1, e.idp.RefreshCalls())
	assert.NotNil(t, res.cookie(cookieBackoff))

	e.clock.Advance(refreshFailureMemory)
	res = e.serve(req())
	assert.Equal(t, 2, e.idp.RefreshCalls())
	require.NotNil(t, res.caller)
	assert.NotNil(t, res.cookie(cookieToken))
}

// A refreshed token that fails validation is a failed refresh: backoff, no
// caller from it, and it is not put in the token cookie. The new refresh
// token is kept, because identity has spent the old one.
func TestARefreshedTokenThatFailsValidationIsAFailedRefresh(t *testing.T) {
	e := newEnv(t)
	// A sign-in whose tokens carry the bearer audience: as a session, each
	// refreshed token is refused.
	g := e.idp.Grant(idptest.GrantOptions{Resource: idptest.DefaultResource})
	res := e.serve(sessionRequest(http.MethodGet, e.refreshCookie(g.Refresh)))
	assert.Equal(t, 1, e.idp.RefreshCalls())
	assert.False(t, res.called)
	assert.Equal(t, http.StatusServiceUnavailable, res.rec.Code)
	assert.Nil(t, res.caller)
	assert.Nil(t, res.cookie(cookieToken))
	require.NotNil(t, res.cookie(cookieBackoff))
	ref := res.cookie(cookieRefreshToken)
	require.NotNil(t, ref)
	assert.NotEqual(t, g.Refresh, ref.Value)
	assert.Equal(t, 0, e.userCount())
}

func TestRefreshCollapseIsKeyedOnTheRefreshToken(t *testing.T) {
	clock := newTestClock()
	var calls atomic.Int32
	release := make(chan struct{})
	r := newRefresher(func(_ context.Context, refresh string) (tokenResponse, error) {
		calls.Add(1)
		<-release
		return tokenResponse{access: "access-for-" + refresh, refresh: "next-" + refresh, expiresIn: 60}, nil
	}, clock.Now, newTokenBudget(clock.Now))

	var wg sync.WaitGroup
	got := make([]refreshResult, 6)
	for i := range got {
		token := "refresh-" + strconv.Itoa(i%3)
		wg.Go(func() {
			res, ok := r.refresh(context.Background(), token)
			assert.True(t, ok)
			got[i] = res
		})
	}
	require.Eventually(t, func() bool { return calls.Load() == 3 }, generousTime, 5*time.Millisecond)
	close(release)
	wg.Wait()
	assert.EqualValues(t, 3, calls.Load())
	for i, res := range got {
		assert.Equal(t, refreshSucceeded, res.outcome)
		assert.Equal(t, "access-for-refresh-"+strconv.Itoa(i%3), res.tokens.access)
	}
	// The map holds digests, never a token.
	r.mu.Lock()
	for k := range r.flights {
		assert.NotContains(t, string(k[:]), "refresh-")
	}
	r.mu.Unlock()
}

func TestRefreshCollapseIsBounded(t *testing.T) {
	clock := newTestClock()
	r := newRefresher(func(context.Context, string) (tokenResponse, error) {
		return tokenResponse{access: "a", expiresIn: 60}, nil
	}, clock.Now, newTokenBudget(clock.Now))
	r.max = 8
	for i := range 20 {
		_, ok := r.refresh(context.Background(), "t"+strconv.Itoa(i))
		require.True(t, ok)
	}
	r.mu.Lock()
	n := len(r.flights)
	r.mu.Unlock()
	assert.LessOrEqual(t, n, 8)

	// Expired results are swept first.
	clock.Advance(refreshShare)
	_, _ = r.refresh(context.Background(), "late")
	r.mu.Lock()
	n = len(r.flights)
	r.mu.Unlock()
	assert.Equal(t, 1, n)
}

// A refusal is remembered, apart from the flights and bounded on its own:
// repeats cost no call, and a flood of refused tokens neither grows the
// memory past its bound nor crowds a real token out of the flights.
func TestARefusalIsRememberedApartFromTheFlights(t *testing.T) {
	clock := newTestClock()
	var calls atomic.Int32
	r := newRefresher(func(_ context.Context, token string) (tokenResponse, error) {
		calls.Add(1)
		if strings.HasPrefix(token, "real") {
			time.Sleep(50 * time.Millisecond)
			return tokenResponse{access: "a", expiresIn: 60}, nil
		}
		return tokenResponse{}, fmt.Errorf("%w: invalid_grant", errRefreshRejected)
	}, clock.Now, newTokenBudgetWith(clock.Now, 1e9, 1e9, 1e9, 1e9))
	r.refusalMax, r.max = 16, 4

	for range 3 {
		res, _ := r.refresh(context.Background(), "x")
		assert.Equal(t, refreshRejected, res.outcome)
	}
	assert.EqualValues(t, 1, calls.Load(), "repeats are answered from memory")

	for i := range 100 {
		res, _ := r.refresh(context.Background(), "bad-"+strconv.Itoa(i))
		assert.Equal(t, refreshRejected, res.outcome)
	}
	r.mu.Lock()
	assert.LessOrEqual(t, len(r.refusals), 16)
	assert.Empty(t, r.flights, "refusals take no room among the flights")
	r.mu.Unlock()

	before := calls.Load()
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			res, ok := r.refresh(context.Background(), "real-token")
			assert.True(t, ok)
			assert.Equal(t, refreshSucceeded, res.outcome)
		})
	}
	wg.Wait()
	assert.Equal(t, before+1, calls.Load(), "the real token's refresh is still one shared call")

	clock.Advance(refusalMemory)
	_, _ = r.refresh(context.Background(), "x")
	assert.Equal(t, before+2, calls.Load(), "after the memory, identity is asked again")
}

// With the table of flights full, a refresh is not made at all: no call,
// and the outcome is a failure, which backs off and keeps the cookies.
// Only the first two calls block, and the third request has a deadline, so
// a regression fails this test at once rather than hanging it.
func TestAFullFlightTableMakesNoCall(t *testing.T) {
	clock := newTestClock()
	var calls atomic.Int32
	release := make(chan struct{})
	r := newRefresher(func(_ context.Context, token string) (tokenResponse, error) {
		calls.Add(1)
		if token != "three" {
			<-release
		}
		return tokenResponse{access: "a", expiresIn: 60}, nil
	}, clock.Now, newTokenBudget(clock.Now))
	r.max = 2
	var wg sync.WaitGroup
	defer func() { close(release); wg.Wait() }()
	for _, token := range []string{"one", "two"} {
		wg.Go(func() { _, _ = r.refresh(context.Background(), token) })
	}
	require.Eventually(t, func() bool { return calls.Load() == 2 }, generousTime, 5*time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	res, ok := r.refresh(ctx, "three")
	require.True(t, ok, "the third request returned at once")
	assert.Equal(t, refreshFailed, res.outcome)
	assert.EqualValues(t, 2, calls.Load())
	r.mu.Lock()
	assert.Len(t, r.flights, 2, "no live entry was evicted")
	r.mu.Unlock()
}

// Refreshes draw on the token endpoint budget, and may use at most their
// half of it.
func TestRefreshesDrawOnTheBudget(t *testing.T) {
	clock := newTestClock()
	var calls atomic.Int32
	r := newRefresher(func(context.Context, string) (tokenResponse, error) {
		calls.Add(1)
		return tokenResponse{access: "a", expiresIn: 60}, nil
	}, clock.Now, newTokenBudget(clock.Now))
	refresh := func(i int) refreshOutcome {
		res, _ := r.refresh(context.Background(), "t"+strconv.Itoa(i))
		return res.outcome
	}
	n := 0
	for range int(callShareBurst) {
		assert.Equal(t, refreshSucceeded, refresh(n))
		n++
	}
	assert.Equal(t, refreshFailed, refresh(n), "the refresh share is spent")
	n++
	assert.EqualValues(t, callShareBurst, calls.Load())

	clock.Advance(time.Second)
	for range int(callShareRate) {
		assert.Equal(t, refreshSucceeded, refresh(n))
		n++
	}
	assert.Equal(t, refreshFailed, refresh(n))
	assert.EqualValues(t, callShareBurst+callShareRate, calls.Load())

	// A request joining a refresh in flight, or one remembered, takes
	// nothing from the budget.
	res, _ := r.refresh(context.Background(), "t0")
	assert.Equal(t, refreshSucceeded, res.outcome)
	assert.EqualValues(t, callShareBurst+callShareRate, calls.Load())
}

func TestAWaiterThatGoesAwayChangesNothing(t *testing.T) {
	e := newEnv(t)
	g := e.expiring(idptest.NewSub(), 30*time.Second)
	e.idp.DelayToken(300 * time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	req := sessionRequest(http.MethodGet, e.tokenCookie(g.Access), e.refreshCookie(g.Refresh)).WithContext(ctx)
	res := e.serve(req)
	assert.Nil(t, res.cookie(cookieBackoff))
	assert.Nil(t, res.cookie(cookieRefreshToken))

	// The refresh it started finished anyway, and its result is shared.
	require.Eventually(t, func() bool { return e.idp.RefreshCalls() == 1 }, generousTime, 5*time.Millisecond)
	res = e.serve(sessionRequest(http.MethodGet, e.tokenCookie(g.Access), e.refreshCookie(g.Refresh)))
	require.NotNil(t, res.caller)
	assert.NotNil(t, res.cookie(cookieToken))
	assert.Equal(t, 1, e.idp.RefreshCalls())
}

func TestOAuthErrorClassification(t *testing.T) {
	for body, rejected := range map[string]bool{
		`{"error":"invalid_grant"}`:           true,
		`{"error":"invalid_scope"}`:           false,
		`{"error":"invalid_request"}`:         false,
		`{"error":"unauthorized_client"}`:     false,
		`{"error":"something_new"}`:           false,
		`{"error":"server_error"}`:            false,
		`{"error":"temporarily_unavailable"}`: false,
		`{"error":"invalid_client"}`:          false,
		`{"error":7}`:                         false,
		`{"error":""}`:                        false,
		`not json`:                            false,
		``:                                    false,
		`[]`:                                  false,
	} {
		code, ok := oauthErrorCode([]byte(body))
		assert.Equal(t, rejected, ok && code == refusalCode, body)
	}
}

// No token, refresh token or client secret reaches the log, whatever
// happens.
func TestNothingSecretIsLogged(t *testing.T) {
	var buf bytes.Buffer
	keepLoggers(t)
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))

	e := newEnv(t, withOwners(idptest.NewSub()))
	var secrets []string
	add := func(s ...string) { secrets = append(secrets, s...) }
	add(e.cfg.IDPClientSecret)

	// Refresh: refused, failed, and a refreshed token refused.
	for _, fail := range []struct {
		status int
		code   string
	}{{400, "invalid_grant"}, {500, ""}, {0, ""}} {
		e.idp.FailToken(fail.status, fail.code)
		g := e.expiring(idptest.NewSub(), 30*time.Second)
		add(g.Access, g.Refresh)
		res := e.serve(sessionRequest(http.MethodGet, e.tokenCookie(g.Access), e.refreshCookie(g.Refresh)))
		if c := res.cookie(cookieToken); c != nil {
			add(c.Value)
		}
		if c := res.cookie(cookieRefreshToken); c != nil {
			add(c.Value)
		}
	}
	// Bearer and session refusals, of an account without access and of bad
	// tokens.
	bad := e.idp.Token(idptest.TokenOptions{Alg: "HS256"})
	stranger := e.idp.BearerToken(idptest.NewSub(), "gray:read")
	add(bad, stranger)
	e.serve(bearerRequest(http.MethodGet, bad))
	e.serve(bearerRequest(http.MethodGet, stranger))
	e.serve(sessionRequest(http.MethodGet, e.tokenCookie(bad)))
	e.idp.FailKeys(true)
	e.auth.keys.mu.Lock()
	e.auth.keys.fetchedAt = time.Time{}
	e.auth.keys.mu.Unlock()
	e.serve(bearerRequest(http.MethodGet, stranger))

	require.NotEmpty(t, buf.String(), "the test must have logged something")
	for _, s := range secrets {
		for _, part := range strings.Split(s, ".") {
			if len(part) >= 16 {
				assert.NotContains(t, buf.String(), part)
			}
		}
	}
}

// A full table of flights must not turn the collapse off: a page whose
// parallel requests find the token about to expire then makes no call at
// all, keeps its cookies and backs off, and its refresh token stays good.
func TestAFullRefreshTableBacksOffWithoutCallingIdentity(t *testing.T) {
	e := newEnv(t)
	e.auth.refresher.max = 3
	// Fill the table with remembered failures, as made-up or slow refreshes
	// while identity sheds load would.
	e.idp.FailToken(http.StatusServiceUnavailable, "temporarily_unavailable")
	for range 3 {
		g := e.expiring(idptest.NewSub(), 30*time.Second)
		e.serve(sessionRequest(http.MethodGet, e.tokenCookie(g.Access), e.refreshCookie(g.Refresh)))
	}
	e.idp.FailToken(0, "")
	require.Equal(t, 3, e.idp.RefreshCalls())

	victim := idptest.NewSub()
	g := e.expiring(victim, 30*time.Second)
	results := make([]result, 5)
	var wg sync.WaitGroup
	for i := range results {
		req := sessionRequest(http.MethodGet, e.tokenCookie(g.Access), e.refreshCookie(g.Refresh))
		wg.Go(func() { results[i] = e.serve(req) })
	}
	wg.Wait()

	assert.Equal(t, 3, e.idp.RefreshCalls(), "no call to identity")
	for _, r := range results {
		require.NotNil(t, r.caller, "the current token is still good")
		assert.Equal(t, uuid.MustParse(victim), r.caller.Sub)
		require.NotNil(t, r.cookie(cookieBackoff))
		assert.Equal(t, 30, r.cookie(cookieBackoff).MaxAge)
		assert.Nil(t, r.cookie(cookieToken), "the token cookie is kept")
		assert.Nil(t, r.cookie(cookieRefreshToken), "the refresh cookie is kept")
	}
	assert.False(t, e.idp.Revoked(g.Refresh))

	// Once the remembered failures run out, the victim's refresh works.
	e.clock.Advance(refreshFailureMemory)
	res := e.serve(sessionRequest(http.MethodGet, e.refreshCookie(g.Refresh)))
	require.NotNil(t, res.caller)
	assert.NotNil(t, res.cookie(cookieToken))
	assert.Equal(t, 4, e.idp.RefreshCalls())
}

// A refresh_token cookie that cannot be one of identity's refresh tokens is
// refused without a call, as identity would refuse it.
func TestAMalformedRefreshCookieIsRefusedWithoutACall(t *testing.T) {
	e := newEnv(t)
	g := e.expiring(idptest.NewSub(), 30*time.Second)
	for _, bad := range []string{
		"x", "made-up", strings.Repeat("A", 44), strings.Repeat("A", 43) + "==", strings.Repeat("A", 42) + "=",
		strings.Repeat("A", 43) + "=" + "A", strings.Repeat("+", 43) + "=", strings.Repeat("A", 4096),
	} {
		res := e.serve(sessionRequest(http.MethodGet, e.tokenCookie(g.Access), e.refreshCookie(bad)))
		assert.True(t, res.called)
		assert.Nil(t, res.caller, "%q: a refusal ends the session", bad)
		assert.Equal(t, -1, maxAge(t, res.cookie(cookieRefreshToken)), bad)
		assert.Equal(t, -1, maxAge(t, res.cookie(cookieToken)), bad)
	}
	assert.Equal(t, 0, e.idp.RefreshCalls())
	assert.Regexp(t, identityTokenShape, g.Refresh, "identity's real tokens pass")
}

// identity's refusal of a refresh token is remembered: presenting it again
// clears the session without another call.
func TestARefusalIsRememberedWithoutCallingIdentity(t *testing.T) {
	e := newEnv(t)
	madeUp := strings.Repeat("Q", 43) + "="
	for range 5 {
		res := e.serve(sessionRequest(http.MethodGet, e.refreshCookie(madeUp)))
		assert.Nil(t, res.caller)
		assert.Equal(t, -1, maxAge(t, res.cookie(cookieRefreshToken)))
	}
	assert.Equal(t, 1, e.idp.RefreshCalls())
	e.clock.Advance(refusalMemory)
	e.serve(sessionRequest(http.MethodGet, e.refreshCookie(madeUp)))
	assert.Equal(t, 2, e.idp.RefreshCalls())
}

// Refresh calls to identity draw on the process-wide budget: past the
// refresh share, a refresh is not made, and the browser backs off with its
// cookies kept.
func TestRefreshCallsToIdentityAreBudgeted(t *testing.T) {
	e := newEnv(t)
	share := int(callShareBurst)
	for range share {
		g := e.expiring(idptest.NewSub(), 30*time.Second)
		res := e.serve(sessionRequest(http.MethodGet, e.tokenCookie(g.Access), e.refreshCookie(g.Refresh)))
		require.NotNil(t, res.cookie(cookieToken))
	}
	assert.Equal(t, share, e.idp.RefreshCalls())

	g := e.expiring(idptest.NewSub(), 30*time.Second)
	res := e.serve(sessionRequest(http.MethodGet, e.tokenCookie(g.Access), e.refreshCookie(g.Refresh)))
	assert.Equal(t, share, e.idp.RefreshCalls(), "no call past the share")
	require.NotNil(t, res.caller)
	require.NotNil(t, res.cookie(cookieBackoff))
	assert.Nil(t, res.cookie(cookieToken))
	assert.Nil(t, res.cookie(cookieRefreshToken))
	assert.False(t, e.idp.Revoked(g.Refresh))

	e.clock.Advance(time.Second)
	res = e.serve(sessionRequest(http.MethodGet, e.tokenCookie(g.Access), e.refreshCookie(g.Refresh)))
	assert.NotNil(t, res.cookie(cookieToken), "the budget refills")
	assert.Equal(t, share+1, e.idp.RefreshCalls())
}

// forgedRefreshCookies are refresh_token cookies this server never set.
func forgedRefreshCookies(t *testing.T, e *testEnv, token string) map[string]string {
	t.Helper()
	other := New(func() configT { c := e.cfg; c.IDPClientSecret = "another-secret"; return c }(), e.pool, nil)
	otherSealed, ok := other.sealRefresh(token)
	require.True(t, ok)
	sealedOther, ok := e.auth.sealRefresh(strings.Repeat("B", 43) + "=")
	require.True(t, ok)
	_, otherCode, _ := strings.Cut(sealedOther, ".")
	return map[string]string{
		"no code":                    token,
		"an empty code":              token + ".",
		"a short code":               token + ".AAAA",
		"a code from another secret": otherSealed,
		"another token's code":       token + "." + otherCode,
		"a padded code":              token + "." + otherCode + "=",
		"made up":                    strings.Repeat("C", 43) + "=." + strings.Repeat("D", 43),
	}
}

// A refresh cookie this server did not set is refused locally: no call to
// identity, nothing taken from the budget, no entry in either table, and
// the session is over.
func TestForgedRefreshCookiesAreRefusedLocally(t *testing.T) {
	e := newEnv(t)
	g := e.expiring(idptest.NewSub(), 30*time.Second)
	for name, value := range forgedRefreshCookies(t, e, g.Refresh) {
		t.Run(name, func(t *testing.T) {
			res := e.serve(sessionRequest(http.MethodGet, e.tokenCookie(g.Access),
				&http.Cookie{Name: e.auth.cookieName(cookieRefreshToken), Value: value}))
			assert.True(t, res.called)
			assert.Nil(t, res.caller)
			assert.Equal(t, -1, maxAge(t, res.cookie(cookieRefreshToken)))
			assert.Equal(t, -1, maxAge(t, res.cookie(cookieToken)))
		})
	}

	// At volume, too.
	var wg sync.WaitGroup
	for i := range 2000 {
		value := strings.Repeat("E", 39) + fmt.Sprintf("%04d", i) + "=." + strings.Repeat("F", 43)
		req := sessionRequest(http.MethodGet, &http.Cookie{Name: e.auth.cookieName(cookieRefreshToken), Value: value})
		wg.Go(func() { e.serve(req) })
	}
	wg.Wait()

	assert.Equal(t, 0, e.idp.TokenCalls())
	all, share := e.auth.budget.left(kindRefresh)
	assert.Equal(t, tokenEndpointBurst, all, "no budget spent")
	assert.Equal(t, callShareBurst, share)
	e.auth.refresher.mu.Lock()
	assert.Empty(t, e.auth.refresher.flights)
	assert.Empty(t, e.auth.refresher.refusals)
	e.auth.refresher.mu.Unlock()
	assert.False(t, e.idp.Revoked(g.Refresh), "the real token was never presented")
}

// The refresh cookie this server sets round-trips: the next refresh uses
// it.
func TestTheRefreshCookieRoundTrips(t *testing.T) {
	e := newEnv(t)
	sub := idptest.NewSub()
	g := e.expiring(sub, 30*time.Second)
	first := e.serve(sessionRequest(http.MethodGet, e.tokenCookie(g.Access), e.refreshCookie(g.Refresh)))
	tok, ref := first.cookie(cookieToken), first.cookie(cookieRefreshToken)
	require.NotNil(t, tok)
	require.NotNil(t, ref)
	token, code, found := strings.Cut(ref.Value, ".")
	require.True(t, found, "the cookie carries a code")
	assert.Regexp(t, identityTokenShape, token)
	assert.NotEmpty(t, code)

	e.clock.Advance(time.Hour - 30*time.Second)
	second := e.serve(sessionRequest(http.MethodGet, e.tokenCookie(tok.Value),
		&http.Cookie{Name: e.auth.cookieName(cookieRefreshToken), Value: ref.Value}))
	require.NotNil(t, second.caller)
	assert.Equal(t, uuid.MustParse(sub), second.caller.Sub)
	assert.NotNil(t, second.cookie(cookieToken))
	assert.Equal(t, 2, e.idp.RefreshCalls())
}

// The cookie keys come from the client secret through HKDF, one per
// purpose; neither is the secret. Without a secret no refresh cookie is
// sealed or accepted, and a changed secret refuses the old cookies.
func TestCookieKeys(t *testing.T) {
	e := newEnvNoDB(t)
	require.Len(t, e.auth.refreshKey, 32)
	require.Len(t, e.auth.signInKey, 32)
	assert.NotEqual(t, e.auth.refreshKey, e.auth.signInKey)
	assert.NotContains(t, string(e.auth.refreshKey), e.cfg.IDPClientSecret)

	token := strings.Repeat("G", 43) + "="
	sealed, ok := e.auth.sealRefresh(token)
	require.True(t, ok)
	got, ok := e.auth.openRefresh(sealed)
	assert.True(t, ok)
	assert.Equal(t, token, got)

	rotated := New(func() configT { c := e.cfg; c.IDPClientSecret = "rotated"; return c }(), e.pool, nil)
	_, ok = rotated.openRefresh(sealed)
	assert.False(t, ok, "rotating the secret refuses the old cookies")

	none := New(func() configT { c := e.cfg; c.IDPClientSecret = ""; return c }(), e.pool, nil)
	_, ok = none.sealRefresh(token)
	assert.False(t, ok)
	_, ok = none.openRefresh(sealed)
	assert.False(t, ok)

	// The token part is still shape-checked.
	bad, ok := e.auth.sealRefresh("not-a-refresh-token")
	require.True(t, ok)
	_, ok = e.auth.openRefresh(bad)
	assert.False(t, ok)
}

// The starvation scenario: a flood of forged refresh cookies interleaved
// with real refreshes leaves every real refresh successful.
func TestForgedRefreshCookiesDoNotStarveRealOnes(t *testing.T) {
	e := newEnv(t)
	const real = 8
	subs := make([]string, real)
	grants := make([]idptest.Tokens, real)
	for i := range grants {
		subs[i] = idptest.NewSub()
		grants[i] = e.expiring(subs[i], 30*time.Second)
	}
	e.idp.DelayToken(20 * time.Millisecond)

	results := make([]result, real)
	var wg sync.WaitGroup
	for i := range 50 * real {
		if i%50 == 0 {
			n := i / 50
			req := sessionRequest(http.MethodGet, e.tokenCookie(grants[n].Access), e.refreshCookie(grants[n].Refresh))
			wg.Go(func() { results[n] = e.serve(req) })
			continue
		}
		forged := strings.Repeat("H", 39) + fmt.Sprintf("%04d", i) + "=." + strings.Repeat("I", 43)
		req := sessionRequest(http.MethodGet, &http.Cookie{Name: e.auth.cookieName(cookieRefreshToken), Value: forged})
		wg.Go(func() { e.serve(req) })
	}
	wg.Wait()

	for i, r := range results {
		require.NotNil(t, r.caller, "real refresh %d", i)
		assert.Equal(t, uuid.MustParse(subs[i]), r.caller.Sub)
		require.NotNil(t, r.cookie(cookieToken), "real refresh %d got new tokens", i)
		assert.Nil(t, r.cookie(cookieBackoff))
	}
	assert.Equal(t, real, e.idp.RefreshCalls())
}
