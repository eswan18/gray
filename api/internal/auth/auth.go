// Package auth signs requests in (design section 6): it validates
// identity's access tokens, keeps the browser's session in cookies and
// refreshes it, gates bearer requests from the command-line client, applies
// the allowlist, and maps each signed-in person to a Gray user.
//
// There is no session store: the browser's cookies hold identity's own
// tokens, and every request validates its token in full. Two token paths
// exist and neither accepts the other's tokens. A request with an
// Authorization header is a bearer request, whose token must have
// API_RESOURCE_URL in its audience; its cookies are ignored. Any other
// request uses the token cookie, whose audience must be IDP_AUDIENCE and
// must not include API_RESOURCE_URL.
//
// Nothing here logs a token, a cookie, a secret or an email address.
package auth

import (
	"crypto/rand"
	"io"
	"net/http"
	"time"

	"github.com/eswan18/gray/api/internal/config"
	"github.com/eswan18/gray/api/internal/db"
	"github.com/eswan18/gray/api/internal/httpx"
)

// Auth is sign-in for one server. Make one with New and share it: it holds
// the key cache, the refresh collapse and the user cache.
type Auth struct {
	cfg    config.Config
	pool   *db.Pool
	client *http.Client
	keys   *keySet

	allowed   allowlist
	users     *userCache
	budget    *tokenBudget
	refresher *refresher

	// The cookie MAC keys, derived from the client secret; nil without one.
	refreshKey, signInKey []byte

	// The timeouts of calls to identity; tests shorten them.
	refreshTimeout  time.Duration
	exchangeTimeout time.Duration

	// nowFn is the clock; tests replace it.
	nowFn func() time.Time
	// random is the source of OAuth state and PKCE verifiers.
	random io.Reader
}

// New builds an Auth. It makes no network call: identity's keys are fetched
// when the first token arrives. httpClient makes every call to identity;
// nil means a new http.Client. The client is copied and the copy follows no
// redirect, so a token request, which carries the client secret, is never
// sent anywhere but IDP_BASE_URL.
func New(cfg config.Config, pool *db.Pool, httpClient *http.Client) *Auth {
	client := &http.Client{}
	if httpClient != nil {
		c := *httpClient
		client = &c
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	a := &Auth{
		cfg:    cfg,
		pool:   pool,
		client: client,
		nowFn:  time.Now,
		random: rand.Reader,

		refreshTimeout:  refreshTimeout,
		exchangeTimeout: exchangeTimeout,
	}
	a.allowed = newAllowlist(cfg.AllowedUserIDs)
	a.keys = newKeySet(endpoint(cfg.IDPBaseURL, jwksPath), client, a.now)
	a.users = newUserCache(a.now)
	a.budget = newTokenBudget(a.now)
	a.refresher = newRefresher(a.callRefresh, a.now, a.budget)
	a.refreshKey = deriveKey(cfg.IDPClientSecret, keyInfoRefresh)
	a.signInKey = deriveKey(cfg.IDPClientSecret, keyInfoSignIn)
	return a
}

func (a *Auth) now() time.Time { return a.nowFn() }

// Middleware resolves the caller of every request and puts it where
// CallerFrom finds it. Apply it around /api/v1, inside httpx.CrossSite.
//
// A request with an Authorization header is a bearer request (design 6.3):
// its cookies are ignored entirely, and a missing, bad or unscoped token is
// refused here, never downgraded to anonymous. Any other request is signed
// in by its token cookie, refreshed first if it is about to expire (design
// 6.2); without a good one it carries on anonymous. Middleware never
// redirects: Require answers 401 where a caller is needed.
func (a *Auth) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// httpx.HasAuthorization is the very test httpx.CrossSite makes
		// before skipping its origin check. It must stay the one test here:
		// if CrossSite skipped the check for a request whose cookies were
		// then used, a page on another site could act as the signed-in
		// user. TestBearerDetectionAgreesWithCrossSite holds the two
		// together.
		if httpx.HasAuthorization(r) {
			a.serveBearer(w, r, next)
			return
		}
		a.serveSession(w, r, next)
	})
}
