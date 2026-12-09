package auth

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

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
			httpx.WriteError(w, r, &httpx.Error{Status: http.StatusPreconditionRequired,
				Code: httpx.CodeUnauthorized, Message: "Renew the browser session"})
			return
		}
		token, claims, outcome = a.refreshSession(w, r, token)
		pending = outcome == refreshFailed
	}
	if token == "" && !pending {
		next.ServeHTTP(w, r)
		return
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
				httpx.WriteError(w, r, &httpx.Error{Status: http.StatusServiceUnavailable,
					Code: httpx.CodeTimeout, Message: msgIdentityUnreachable})
				return
			}
			slog.DebugContext(ctx, "auth: session token refused", "reason", err.Error())
			next.ServeHTTP(w, r)
			return
		}
	}
	if !a.allowed.allows(claims.sub) {
		a.logs.log(ctx, slog.LevelInfo, "auth: refused a session not on the allowlist", "sub", claims.sub)
		httpx.WriteError(w, r, notInvited())
		return
	}
	userID, err := a.mapUser(ctx, claims.sub, claims.username, "")
	if err != nil {
		a.userNotFound(w, r, err, "auth: could not map a session to a Gray user", claims.sub)
		return
	}
	// The caller is known: the response names its account, whatever the
	// handler answers. Nothing downstream removes a header set here.
	if tag, ok := a.accountTag(claims.sub); ok {
		w.Header().Set(AccountHeader, tag)
	}
	a.noteAccount(ctx, claims.sub)
	next.ServeHTTP(w, r.WithContext(withCaller(ctx, Caller{UserID: userID, Sub: claims.sub, Username: claims.username})))
}

// shouldRefresh reports whether to refresh before validating: the token
// cookie is absent, unreadable or within refreshBefore of its exp, a
// refresh_token cookie is present, no refresh_backoff cookie is, and this
// server has client credentials to refresh with.
//
// The token is read here without verifying anything, because this decides
// only whether to spend a call on identity, never whether anyone is signed
// in. That includes one early exit: a readable token whose sub is off the
// allowlist is not refreshed, since the request will be refused whatever
// the refresh brings. The verified allowlist check after validation is the
// one that decides; this one can only save a call.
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
	if sub, err := parseSub(payload["sub"]); err == nil && !a.allowed.allows(sub) {
		return false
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
