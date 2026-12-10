// Package auth signs requests in: it validates identity's access tokens,
// keeps the browser's session in cookies and refreshes it, gates bearer
// requests from the command-line client, decides who may use Gray (the
// owners of OWNER_USER_IDS and the accounts approved in the database), and
// maps each signed-in person to a Gray user.
//
// There is no session store: the browser's cookies hold identity's own
// tokens, and every request validates its token in full. Three token
// paths exist and none accepts another's tokens. A request to /api with an
// Authorization header is a bearer request, whose token must have
// API_RESOURCE_URL in its audience; its cookies are ignored. Any other
// request to /api uses the token cookie, whose audience must be
// IDP_AUDIENCE and must not include API_RESOURCE_URL or MCP_RESOURCE_URL.
// A request to /mcp, the MCP server, passes MCPGate (mcp.go): a bearer
// token whose audience is MCP_RESOURCE_URL and no other path's, and never
// a cookie.
//
// Nothing here logs a token, a cookie, a secret or an email address.
package auth

import (
	"context"
	"crypto/rand"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/google/uuid"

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

	owners    owners
	users     *userCache
	budget    *tokenBudget
	refresher *refresher

	// The keys derived from the client secret, nil without one: the
	// cookies' MAC keys, and the account tag's key.
	refreshKey, signInKey, accountKey, tagKey []byte

	// requests bounds the new requests for access (access.go).
	requests *requestBudget

	// logs limits the log lines a request can cause; see logLimiter.
	logs *logLimiter

	// The timeouts of calls to identity; tests shorten them.
	refreshTimeout  time.Duration
	exchangeTimeout time.Duration

	// lookups shares and bounds the database lookups of Gray users
	// (users.go); ensure is the lookup itself, ensureUser unless a test
	// replaces it; lookupWait and lookupTimeout are lookupWait and
	// LookupTimeout unless a test shortens them.
	lookups       *lookups
	ensure        func(ctx context.Context, sub uuid.UUID, username, timezone string) (uuid.UUID, error)
	lookupWait    time.Duration
	lookupTimeout time.Duration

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
	a.owners = newOwners(cfg.OwnerUserIDs)
	a.requests = newRequestBudget(a.now)
	a.keys = newKeySet(endpoint(cfg.IDPBaseURL, jwksPath), client, a.now)
	a.users = newUserCache(a.now)
	a.logs = newLogLimiter(a.now)
	a.budget = newTokenBudget(a.now)
	a.refresher = newRefresher(a.callRefresh, a.now, a.budget)
	a.refresher.logs = a.logs
	a.lookups = newLookups()
	a.ensure = a.ensureUser
	a.lookupWait, a.lookupTimeout = lookupWait, LookupTimeout
	a.refreshKey = deriveKey(cfg.IDPClientSecret, keyInfoRefresh)
	a.signInKey = deriveKey(cfg.IDPClientSecret, keyInfoSignIn)
	a.accountKey = deriveKey(cfg.IDPClientSecret, keyInfoAccountMAC)
	a.tagKey = deriveKey(cfg.IDPClientSecret, keyInfoAccountTag)
	return a
}

func (a *Auth) now() time.Time { return a.nowFn() }

// Middleware resolves the caller of every request and puts it where
// CallerFrom finds it. Apply it around /api/v1, inside httpx.CrossSite.
//
// A request with an Authorization header is a bearer request: its cookies
// are ignored entirely, and a missing, bad or unscoped token is refused
// here, never downgraded to anonymous. Any other request is signed in by
// its token cookie, refreshed first if it is about to expire; without a
// good one it carries on anonymous. Middleware never redirects: Require
// answers 401 where a caller is needed.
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

// logInterval is how often one message may be logged through a
// logLimiter.
const logInterval = time.Second

// logLimiter lets each message through at most once a logInterval. Every
// log line that a request anyone can send may cause, without a call to
// identity that the budget already bounds, is either at debug level or
// goes through here, so no flood of requests becomes a flood of log
// lines. Messages are constants, so the map stays small.
type logLimiter struct {
	now  func() time.Time
	mu   sync.Mutex
	last map[string]time.Time
}

func newLogLimiter(now func() time.Time) *logLimiter {
	return &logLimiter{now: now, last: map[string]time.Time{}}
}

func (l *logLimiter) log(ctx context.Context, level slog.Level, msg string, args ...any) {
	l.mu.Lock()
	now := l.now()
	if t, seen := l.last[msg]; seen && now.Sub(t) < logInterval {
		l.mu.Unlock()
		return
	}
	l.last[msg] = now
	l.mu.Unlock()
	slog.Log(ctx, level, msg, args...)
}
