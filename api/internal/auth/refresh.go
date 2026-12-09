package auth

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	// refreshBefore: a session token this close to its exp is refreshed.
	refreshBefore = 60 * time.Second
	// A rotating grant may already have been spent when its response is lost.
	// Give the independent exchange the same cold-start allowance as sign-in,
	// even if the initiating API request reaches its own deadline sooner.
	refreshTimeout = exchangeTimeout
	// refreshShare is how long a successful refresh is handed to further
	// requests carrying the same refresh token: those a page sent before
	// the browser had the new cookies. Without it they would spend the old
	// token again, and identity would end the sign-in.
	refreshShare = 10 * time.Second
	// refreshFailureMemory is how long a failure without a verdict is
	// handed on, as long as the refresh_backoff cookie lasts: the failure
	// may have been a timeout on a refresh identity completed, so the same
	// token must not be tried again yet.
	refreshFailureMemory = backoffMaxAge * time.Second
	// refreshMaxFlights bounds the refreshes in flight and remembered. When
	// it is reached, a new refresh is not made at all: see refresher.
	refreshMaxFlights = 4096

	// refusalMemory is how long identity's refusal of a refresh token is
	// remembered, so that presenting it again costs no call. A refused
	// token never becomes good again; the bound only keeps the memory small.
	refusalMemory = 60 * time.Second
	// refusalMax bounds the remembered refusals. They are kept apart from
	// the flights, so a flood of bad tokens cannot crowd out a real one.
	refusalMax = 4096

	// tokenResponseMaxBytes bounds a response read from the token endpoint.
	tokenResponseMaxBytes = 64 << 10
)

// identityTokenShape is the form of every refresh token and authorization
// code identity issues: both are 32 random bytes in padded base64url
// (generateRandomString(32), in identity's pkg/httpserver/credentials.go),
// so 43 characters of the URL-safe alphabet and one "=". Anything else
// cannot be one, and is refused without a call.
var identityTokenShape = regexp.MustCompile(`^[A-Za-z0-9_-]{43}=$`)

// errRefreshRejected: identity has decided the grant is over, or the
// refresh cookie cannot be one this server set. It is the one refresh
// failure that ends a session.
var errRefreshRejected = errors.New("auth: identity refused the refresh token")

// errDecidedLocally marks an outcome reached without calling identity: a
// forged or malformed cookie, a remembered refusal, a full table or a spent
// budget. Anyone can cause these at will, so they are logged at debug
// level, or at most once a second, never once a request.
var errDecidedLocally = errors.New("decided without calling identity")

// refusalCode is the one token endpoint error that ends a session:
// identity answers invalid_grant to every dead refresh token (unknown,
// spent, revoked, expired, or issued to another client). Every other code,
// invalid_request, invalid_client, unauthorized_client, server_error,
// temporarily_unavailable or one not yet known, is a failure that backs off
// and keeps the cookies, so that a mistake on Gray's side, such as a wrong
// client secret, cannot sign everyone out.
const refusalCode = "invalid_grant"

// tokenResponse is what is used of a token endpoint answer.
type tokenResponse struct {
	access    string
	refresh   string // "" when identity sent none
	expiresIn int    // seconds; 0 when identity sent none
}

type refreshOutcome int

const (
	// refreshFailed: no verdict. Keep the cookies and back off.
	refreshFailed refreshOutcome = iota
	refreshSucceeded
	// refreshRejected: the sign-in is over.
	refreshRejected
)

type refreshResult struct {
	outcome refreshOutcome
	tokens  tokenResponse
	err     error // for the log; never holds a token
}

// refresher collapses refreshes of one refresh token in this process.
// Identity's refresh tokens are single-use, and spending one twice ends the
// whole sign-in, so the requests of one page that all find the token about
// to expire must share one call.
//
// It is keyed on a SHA-256 of the refresh token, never on the access
// token: the token cookie is usually expired or gone by the time a refresh
// is needed, and a key shared by different people would hand one person's
// new tokens to another.
//
// It never calls identity unless the call can be shared. When the table of
// flights is full, or the budget's refresh share is spent, a refresh is not
// made: the
// request backs off and keeps its cookies, and its refresh token stays
// unspent. Making the call unshared instead would let one page's parallel
// requests spend one token several times, and identity would end the
// sign-in. A live entry is never evicted to make room.
//
// Two server processes can still both spend one token; run one replica.
type refresher struct {
	call func(ctx context.Context, refreshToken string) (tokenResponse, error)
	now  func() time.Time

	// budget is the shared budget for calls to the token endpoint.
	budget *tokenBudget

	// The bounds; tests lower them.
	max        int
	refusalMax int

	// logs limits the "not refreshing" warnings to one a second.
	logs *logLimiter

	mu       sync.Mutex
	flights  map[[sha256.Size]byte]*refreshFlight
	refusals map[[sha256.Size]byte]time.Time // until when each refusal is remembered
}

type refreshFlight struct {
	done    chan struct{}
	result  refreshResult // set before done is closed
	expires time.Time     // zero while in flight
}

func newRefresher(call func(context.Context, string) (tokenResponse, error), now func() time.Time,
	budget *tokenBudget) *refresher {
	return &refresher{
		call: call, now: now, budget: budget, logs: newLogLimiter(now),
		max: refreshMaxFlights, refusalMax: refusalMax,
		flights:  map[[sha256.Size]byte]*refreshFlight{},
		refusals: map[[sha256.Size]byte]time.Time{},
	}
}

// keyHint is the start of a key, for a log line.
func keyHint(key [sha256.Size]byte) string { return hex.EncodeToString(key[:4]) }

// refresh returns the outcome of spending refreshToken: a refusal
// remembered for it, the call in flight or remembered for it, or a new
// call. ok is false when ctx ended first; the call carries on for the
// others.
func (r *refresher) refresh(ctx context.Context, refreshToken string) (refreshResult, bool) {
	if refreshToken == "" {
		return refreshResult{outcome: refreshFailed, err: errors.New("no refresh token")}, true
	}
	key := sha256.Sum256([]byte(refreshToken))

	r.mu.Lock()
	now := r.now()
	if until, ok := r.refusals[key]; ok {
		if now.Before(until) {
			r.mu.Unlock()
			return refreshResult{outcome: refreshRejected,
				err: fmt.Errorf("%w: %w: remembered", errRefreshRejected, errDecidedLocally)}, true
		}
		delete(r.refusals, key)
	}
	f, found := r.flights[key]
	if found && !f.expires.IsZero() && !now.Before(f.expires) {
		delete(r.flights, key)
		found = false
	}
	if !found {
		if len(r.flights) >= r.max {
			r.sweepLocked(now)
		}
		if len(r.flights) >= r.max {
			r.logs.log(ctx, slog.LevelWarn, "auth: too many refreshes at once; backing off without calling identity",
				"key", keyHint(key))
			r.mu.Unlock()
			return refreshResult{outcome: refreshFailed,
				err: fmt.Errorf("%w: too many refreshes at once", errDecidedLocally)}, true
		}
		if !r.budget.take(kindRefresh) {
			r.logs.log(ctx, slog.LevelWarn, "auth: the refresh budget is spent; backing off without calling identity",
				"key", keyHint(key))
			r.mu.Unlock()
			return refreshResult{outcome: refreshFailed,
				err: fmt.Errorf("%w: the refresh budget is spent", errDecidedLocally)}, true
		}
		f = &refreshFlight{done: make(chan struct{})}
		r.flights[key] = f
		// The call does not run on the request's context: that request
		// going away must neither fail the others waiting nor abandon a
		// refresh identity may already have honoured.
		go r.run(key, f, refreshToken)
	}
	r.mu.Unlock()

	select {
	case <-f.done:
		return f.result, true
	case <-ctx.Done():
		return refreshResult{}, false
	}
}

// sweepLocked drops finished flights whose memory has run out.
func (r *refresher) sweepLocked(now time.Time) {
	for k, f := range r.flights {
		if !f.expires.IsZero() && !now.Before(f.expires) {
			delete(r.flights, k)
		}
	}
}

// rememberRefusalLocked records a refusal. Forgetting one costs only a
// call, so when the memory is full after dropping expired entries, an
// arbitrary one makes room.
func (r *refresher) rememberRefusalLocked(key [sha256.Size]byte, now time.Time) {
	if _, present := r.refusals[key]; !present && len(r.refusals) >= r.refusalMax {
		for k, until := range r.refusals {
			if !now.Before(until) {
				delete(r.refusals, k)
			}
		}
		for k := range r.refusals {
			if len(r.refusals) < r.refusalMax {
				break
			}
			delete(r.refusals, k)
		}
	}
	r.refusals[key] = now.Add(refusalMemory)
}

func (r *refresher) run(key [sha256.Size]byte, f *refreshFlight, refreshToken string) {
	result := refreshResult{outcome: refreshFailed, err: errors.New("the refresh did not finish")}
	defer func() {
		if rec := recover(); rec != nil {
			result = refreshResult{outcome: refreshFailed, err: errors.New("the refresh panicked")}
		}
		r.mu.Lock()
		now := r.now()
		f.result = result
		switch result.outcome {
		case refreshSucceeded:
			f.expires = now.Add(refreshShare)
		case refreshFailed:
			f.expires = now.Add(refreshFailureMemory)
		default:
			// A refusal leaves the flights for the refusal memory, which is
			// bounded on its own.
			f.expires = now
			if r.flights[key] == f {
				delete(r.flights, key)
			}
			r.rememberRefusalLocked(key, now)
		}
		r.mu.Unlock()
		close(f.done)
	}()
	tokens, err := r.call(context.Background(), refreshToken)
	switch {
	case err == nil:
		result = refreshResult{outcome: refreshSucceeded, tokens: tokens}
	case errors.Is(err, errRefreshRejected):
		result = refreshResult{outcome: refreshRejected, err: err}
	default:
		result = refreshResult{outcome: refreshFailed, err: err}
	}
}

// callRefresh spends refreshToken at identity's token endpoint, as a
// confidential client (client_secret_post), within refreshTimeout. Its
// error is errRefreshRejected only when identity answered invalid_grant
// with 400, the status RFC 6749 (section 5.2) gives every such error and
// the only one identity sends it with; its integration guide ends a
// session on that pair alone. Everything else, a timeout, a network error,
// a redirect, a 5xx, a 429, any other OAuth error, invalid_grant with any
// other status, which is not identity's answer, an unreadable body, a
// success without an access token, is no verdict.
func (a *Auth) callRefresh(ctx context.Context, refreshToken string) (tokenResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, a.refreshTimeout)
	defer cancel()
	status, body, err := a.postToken(ctx, url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {refreshToken},
		"client_id":     {a.cfg.IDPClientID},
		"client_secret": {a.cfg.IDPClientSecret},
	})
	if err != nil {
		return tokenResponse{}, fmt.Errorf("auth: refresh: %w", err)
	}
	if status < 200 || status > 299 {
		if code, ok := oauthErrorCode(body); ok && code == refusalCode && status == http.StatusBadRequest {
			return tokenResponse{}, fmt.Errorf("%w: %s (%s)", errRefreshRejected, refusalCode, refreshRefusalReason(body))
		}
		return tokenResponse{}, fmt.Errorf("auth: refresh: identity answered %d%s", status, oauthErrorSuffix(body))
	}
	tokens, err := parseTokenResponse(body)
	if err != nil {
		return tokenResponse{}, fmt.Errorf("auth: refresh: %w", err)
	}
	return tokens, nil
}

// Identity supplies descriptions for invalid_grant. Log only known categories:
// an unexpected body may contain credentials and never changes the verdict.
func refreshRefusalReason(body []byte) string {
	var reply struct {
		Description string `json:"error_description"`
	}
	if json.Unmarshal(body, &reply) != nil {
		return "unspecified"
	}
	switch reply.Description {
	case "Refresh token has already been used; every token issued from it has been revoked":
		return "already used"
	case "Refresh token has reached the maximum lifetime of its sign-in":
		return "maximum lifetime"
	case "Refresh token has expired":
		return "expired"
	case "Refresh token has been revoked":
		return "revoked"
	case "Invalid refresh token":
		return "unknown token"
	case "Refresh token was not issued to this client":
		return "wrong client"
	case "Account deactivated":
		return "account deactivated"
	default:
		return "unspecified"
	}
}

// postToken sends form to identity's token endpoint, at IDP_BASE_URL. The
// body read back is capped; a larger one is an error, not cut short.
func (a *Auth) postToken(ctx context.Context, form url.Values) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint(a.cfg.IDPBaseURL, tokenPath),
		strings.NewReader(form.Encode()))
	if err != nil {
		return 0, nil, fmt.Errorf("build the token request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := a.client.Do(req)
	if err != nil {
		// The error names the URL and the cause, never the form.
		return 0, nil, fmt.Errorf("call the token endpoint: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	// The client follows no redirect (New), so the form, which holds the
	// client secret and a code and its verifier or a refresh token, never
	// reaches the redirect's target. Nor is the redirect's answer
	// identity's, whatever its body says: identity answers a token request
	// itself, and a redirect means IDP_BASE_URL, or something in front of
	// identity, sends it elsewhere. It is a failure without a verdict, as a
	// network error is: a refresh backs off and keeps the session, rather
	// than ending every session on a body that says invalid_grant, and a
	// sign-in fails.
	if resp.StatusCode >= 300 && resp.StatusCode <= 399 {
		return 0, nil, fmt.Errorf("the token endpoint answered %d, a redirect, which is not followed: "+
			"IDP_BASE_URL must be identity's own address", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, tokenResponseMaxBytes+1))
	if err != nil {
		return 0, nil, fmt.Errorf("read the token response: %w", err)
	}
	if len(body) > tokenResponseMaxBytes {
		return 0, nil, fmt.Errorf("the token response is over %d bytes", tokenResponseMaxBytes)
	}
	return resp.StatusCode, body, nil
}

// parseTokenResponse reads a successful token response. Its errors never
// quote the body, which holds tokens.
func parseTokenResponse(body []byte) (tokenResponse, error) {
	var raw struct {
		AccessToken  *string     `json:"access_token"`
		RefreshToken *string     `json:"refresh_token"`
		ExpiresIn    json.Number `json:"expires_in"`
	}
	dec := json.NewDecoder(strings.NewReader(string(body)))
	dec.UseNumber()
	if err := dec.Decode(&raw); err != nil {
		return tokenResponse{}, errors.New("the token response is not the expected JSON object")
	}
	if raw.AccessToken == nil || *raw.AccessToken == "" {
		return tokenResponse{}, errors.New("the token response has no access_token")
	}
	out := tokenResponse{access: *raw.AccessToken}
	if raw.RefreshToken != nil {
		out.refresh = *raw.RefreshToken
	}
	if n, err := raw.ExpiresIn.Int64(); err == nil && n > 0 && n <= refreshTokenMaxAge {
		out.expiresIn = int(n)
	}
	return out, nil
}

// oauthErrorCode reads {"error": "<code>"}. Anything else is no code.
func oauthErrorCode(body []byte) (string, bool) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil || raw == nil {
		return "", false
	}
	var code string
	if err := json.Unmarshal(raw["error"], &code); err != nil || code == "" {
		return "", false
	}
	return code, true
}

// oauthErrorSuffix names the OAuth error code for a log line. The body is
// never logged.
func oauthErrorSuffix(body []byte) string {
	if code, ok := oauthErrorCode(body); ok {
		return " (" + safeCode(code) + ")"
	}
	return ""
}

// safeCode keeps an error code from identity short and plain before it
// reaches a log.
func safeCode(code string) string {
	var b strings.Builder
	for _, c := range []byte(code) {
		if b.Len() >= 64 {
			break
		}
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-' {
			b.WriteByte(c)
		}
	}
	return b.String()
}

// tokenMaxAge is the token cookie's Max-Age: the response's expires_in, or,
// without one, the seconds left until the token's exp.
func tokenMaxAge(expiresIn int, exp, now time.Time) int {
	if expiresIn > 0 {
		return expiresIn
	}
	return max(1, int(exp.Sub(now)/time.Second))
}
