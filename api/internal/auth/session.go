package auth

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/google/uuid"

	"github.com/eswan18/gray/api/internal/httpx"
)

// serveSession is Middleware for a request without an Authorization header:
// the browser's. It refreshes the session first when it should, then
// validates the token cookie.
//
// Require answers anonymous requests. A temporary failure to check a session
// is answered here, before any application operation. A validated caller's
// account tag is included in the response.
func (a *Auth) serveSession(w http.ResponseWriter, r *http.Request, next http.Handler) {
	claims, err := a.browserClaims(w, r)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if claims.sub == uuid.Nil {
		next.ServeHTTP(w, r)
		return
	}
	ctx := r.Context()
	// mapUser refuses an account without access (errNotInvited), which
	// userNotFound answers 403.
	userID, err := a.mapUser(ctx, claims.sub, claims.username, "")
	if err != nil {
		a.userNotFound(w, r, err, "auth: could not map a session to a Gray user", claims.sub)
		return
	}
	next.ServeHTTP(w, r.WithContext(withCaller(ctx, Caller{UserID: userID, Sub: claims.sub, Username: claims.username})))
}

// RenewSession installs any needed rotation without mapping the user, reading
// a profile or deciding access, so it touches no database: a session without
// access is renewed too. A tab that waited for another tab to renew can
// already be current.
func (a *Auth) RenewSession(w http.ResponseWriter, r *http.Request) {
	if httpx.HasAuthorization(r) {
		httpx.WriteError(w, r, httpx.Unauthorized(false))
		return
	}
	claims, err := a.browserClaims(w, r)
	if err != nil {
		httpx.WriteError(w, r, err)
		return
	}
	if claims.sub == uuid.Nil {
		httpx.WriteError(w, r, httpx.Unauthorized(false))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// browserClaims checks the cookies before application work. It does not
// decide whether the account may use Gray: a signed-in account without
// access keeps its session, so that it can ask for access and, once
// approved, carry on without signing in again (Applicant); mapUser decides,
// for every route that needs a Gray user. A zero subject and no error means
// the request is anonymous.
func (a *Auth) browserClaims(w http.ResponseWriter, r *http.Request) (tokenClaims, error) {
	ctx := r.Context()
	token := a.cookieValue(r, cookieToken)
	var claims tokenClaims
	outcome := refreshFailed
	// During backoff the browser may have no access token left. Only a
	// refresh cookie signed by this server can represent a pending renewal.
	pending := false
	if a.hasCookie(r, cookieBackoff) {
		_, pending = a.openRefresh(a.cookieValue(r, cookieRefreshToken))
	}
	if a.shouldRefresh(r, token) {
		if r.Header.Get("Gray-Session") == "defer-renewal" {
			// The browser will renew in a dedicated request shared across tabs.
			// No application handler or token exchange has run.
			w.Header().Set("Gray-Session", "renew")
			return tokenClaims{}, &httpx.Error{Status: http.StatusPreconditionRequired,
				Code: httpx.CodeUnauthorized, Message: "Renew the browser session"}
		}
		token, claims, outcome = a.refreshSession(w, r, token)
		pending = outcome == refreshFailed
	}
	if token == "" && !pending {
		return tokenClaims{}, nil
	}
	if outcome != refreshSucceeded {
		var err error
		claims, err = a.validateSession(ctx, token)
		if err != nil {
			if pending || errors.Is(err, errKeysUnreachable) {
				// No usable access token and no definitive sign-out. The operation
				// has not run, so even a non-repeatable write can retry this refusal.
				w.Header().Set("Gray-Session", "unavailable")
				w.Header().Set("Retry-After", retryAfterSeconds)
				return tokenClaims{}, &httpx.Error{Status: http.StatusServiceUnavailable,
					Code: httpx.CodeTimeout, Message: msgIdentityUnreachable}
			}
			slog.DebugContext(ctx, "auth: session token refused", "reason", err.Error())
			return tokenClaims{}, nil
		}
	}
	tag, _ := a.accountTag(claims.sub)
	if tag != "" {
		w.Header().Set(AccountHeader, tag)
		httpx.NoteAccount(ctx, tag)
	}
	if err := checkPageAccount(r, tag); err != nil {
		return tokenClaims{}, err
	}
	return claims, nil
}

// A page may pin a write to the account it displayed. A tag only limits an
// already authenticated request. Older clients send no precondition.
func checkPageAccount(r *http.Request, tag string) error {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return nil
	}
	if expected := r.Header.Get(AccountHeader); expected != "" && expected != tag {
		return &httpx.Error{Status: http.StatusConflict, Code: httpx.CodeConflict, Message: "The signed-in account changed"}
	}
	return nil
}

// shouldRefresh reports whether to refresh before validating: the token
// cookie is absent, unreadable or within refreshBefore of its exp, a
// refresh_token cookie is present, no refresh_backoff cookie is, and this
// server has client credentials to refresh with.
//
// The token is read here without verifying anything, because this decides
// only whether to spend a call on identity, never whether anyone is signed
// in. A session without access is refreshed like any other: it stays
// signed in, to ask for access and to be let in once approved.
func (a *Auth) shouldRefresh(r *http.Request, token string) bool {
	if a.cfg.IDPClientID == "" || a.cfg.IDPClientSecret == "" {
		return false
	}
	if a.cookieValue(r, cookieRefreshToken) == "" || a.hasCookie(r, cookieBackoff) {
		return false
	}
	payload, readable := unverifiedPayload(token)
	if !readable {
		return true
	}
	exp, ok := numericDate(payload["exp"])
	return !ok || exp.Sub(a.now()) <= refreshBefore
}

// refreshSession spends the refresh token, shared with every other request
// in this process carrying the same one, and sets this response's cookies.
// It returns the outcome and the token the request can use. On success it
// also returns the validated claims.
//
//   - Success: the new refresh token is stored at once, since identity has
//     spent the old one. The new access token is validated as a session
//     token; if it passes it is stored and used, with the account cookie
//     for its sub beside the new refresh token, and if not this is a
//     failed refresh, below, and the token and account cookies keep what
//     they had.
//   - A refusal (identity's invalid_grant, remembered or new, or a cookie
//     that cannot be a refresh token at all): token, refresh_token and
//     account are cleared, and the request is anonymous.
//   - Anything else: refresh_backoff is set for 30 seconds, the cookies are
//     kept, and the request goes on with the token it had.
//   - The request went away while waiting: nothing changes.
func (a *Auth) refreshSession(w http.ResponseWriter, r *http.Request, current string) (string, tokenClaims, refreshOutcome) {
	ctx := r.Context()
	var result refreshResult
	ok := true
	if refreshToken, authentic := a.openRefresh(a.cookieValue(r, cookieRefreshToken)); authentic {
		result, ok = a.refresher.refresh(ctx, refreshToken)
	} else {
		// Not a cookie this server set, or not a token identity could have
		// issued: refused as identity would refuse it, without asking, and
		// without touching the budget or the table.
		result = refreshResult{outcome: refreshRejected, err: fmt.Errorf(
			"%w: %w: the refresh_token cookie is not one this server set", errRefreshRejected, errDecidedLocally)}
	}
	if !ok {
		return current, tokenClaims{}, refreshFailed
	}
	switch result.outcome {
	case refreshSucceeded:
		sealed, refreshSet := a.sealRefresh(result.tokens.refresh)
		if refreshSet {
			a.setCookie(w, cookieRefreshToken, sealed, refreshTokenMaxAge)
		}
		claims, err := a.validateSession(ctx, result.tokens.access)
		if err != nil {
			slog.WarnContext(ctx, "auth: identity refreshed a session with a token this server refuses", "error", err)
			a.setCookie(w, cookieBackoff, "1", backoffMaxAge)
			return current, tokenClaims{}, refreshFailed
		}
		a.setCookie(w, cookieToken, result.tokens.access, tokenMaxAge(result.tokens.expiresIn, claims.exp, a.now()))
		if refreshSet {
			// Only now is the sub known; with the refresh token it
			// was set beside, so the two expire together.
			a.setAccount(w, claims.sub)
		}
		return result.tokens.access, claims, refreshSucceeded
	case refreshRejected:
		logRefresh(ctx, slog.LevelInfo, "auth: refresh refused; ending the session", result.err)
		a.clearCookie(w, cookieToken)
		a.clearCookie(w, cookieRefreshToken)
		a.clearCookie(w, cookieAccount)
		return "", tokenClaims{}, refreshRejected
	default:
		logRefresh(ctx, slog.LevelWarn, "auth: refresh failed; keeping the session and backing off", result.err)
		a.setCookie(w, cookieBackoff, "1", backoffMaxAge)
		return current, tokenClaims{}, refreshFailed
	}
}

// logRefresh logs a refresh's outcome at level, or at debug level when it
// was decided without calling identity: those anyone can cause at will.
func logRefresh(ctx context.Context, level slog.Level, msg string, err error) {
	if errors.Is(err, errDecidedLocally) {
		level = slog.LevelDebug
	}
	slog.Log(ctx, level, msg, "error", err)
}
