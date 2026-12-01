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
	"strings"
	"sync"
	"time"
)

const (
	// refreshBefore: a session token this close to its exp is refreshed.
	refreshBefore = 60 * time.Second
	// refreshTimeout bounds the call to identity. It is on the path of a
	// page load, so it is short.
	refreshTimeout = 3 * time.Second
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
	// refreshMaxFlights bounds the refreshes in flight and remembered.
	refreshMaxFlights = 4096
	// tokenResponseMaxBytes bounds a response read from the token endpoint.
	tokenResponseMaxBytes = 64 << 10
)

// errRefreshRejected: identity has decided the grant is over. It is the one
// refresh failure that ends a session.
var errRefreshRejected = errors.New("auth: identity refused the refresh token")

// retryableOAuthErrors are the token endpoint's error codes that are not a
// verdict on the grant. invalid_client is one: it means this server's own
// credentials are wrong, and ending everyone's session would not mend that.
var retryableOAuthErrors = map[string]bool{
	"server_error":            true,
	"temporarily_unavailable": true,
	"invalid_client":          true,
}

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
// Two server processes can still both spend one token; run one replica
// (design 6.2, known limitation).
type refresher struct {
	call func(ctx context.Context, refreshToken string) (tokenResponse, error)
	now  func() time.Time
	max  int

	mu      sync.Mutex
	flights map[[sha256.Size]byte]*refreshFlight
}

type refreshFlight struct {
	done    chan struct{}
	result  refreshResult // set before done is closed
	expires time.Time     // zero while in flight
}

func newRefresher(call func(context.Context, string) (tokenResponse, error), now func() time.Time) *refresher {
	return &refresher{call: call, now: now, max: refreshMaxFlights, flights: map[[sha256.Size]byte]*refreshFlight{}}
}

// keyHint is the start of a key, for a log line.
func keyHint(key [sha256.Size]byte) string { return hex.EncodeToString(key[:4]) }

// refresh returns the outcome of spending refreshToken: of the call in
// flight for it, of one remembered, or of a new call. ok is false when ctx
// ended first; the call carries on for the others.
func (r *refresher) refresh(ctx context.Context, refreshToken string) (refreshResult, bool) {
	if refreshToken == "" {
		return refreshResult{outcome: refreshFailed, err: errors.New("no refresh token")}, true
	}
	key := sha256.Sum256([]byte(refreshToken))

	r.mu.Lock()
	now := r.now()
	f, found := r.flights[key]
	if found && !f.expires.IsZero() && !now.Before(f.expires) {
		delete(r.flights, key)
		found = false
	}
	if !found {
		f = &refreshFlight{done: make(chan struct{})}
		if len(r.flights) >= r.max {
			r.sweepLocked(now)
		}
		if len(r.flights) < r.max {
			r.flights[key] = f
		} else {
			slog.WarnContext(ctx, "auth: too many refreshes at once; this one is not shared", "key", keyHint(key))
		}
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
			// A refusal is not remembered: a second try is refused again,
			// and remembering refusals would let anyone fill the map with
			// made-up tokens.
			f.expires = now
			if r.flights[key] == f {
				delete(r.flights, key)
			}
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
// error is errRefreshRejected only when identity answered with an OAuth
// error that is a verdict on the grant: a string code other than the three
// retryable ones. Everything else, a timeout, a network error, a 5xx, a 429,
// an unreadable body, a success without an access token, is no verdict.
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
		if code, ok := oauthErrorCode(body); ok && !retryableOAuthErrors[code] {
			return tokenResponse{}, fmt.Errorf("%w: %s", errRefreshRejected, safeCode(code))
		}
		return tokenResponse{}, fmt.Errorf("auth: refresh: identity answered %d%s", status, oauthErrorSuffix(body))
	}
	tokens, err := parseTokenResponse(body)
	if err != nil {
		return tokenResponse{}, fmt.Errorf("auth: refresh: %w", err)
	}
	return tokens, nil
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
