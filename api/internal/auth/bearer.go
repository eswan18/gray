package auth

import (
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/eswan18/gray/api/internal/httpx"
)

// The bearer scopes (design 6.3): GET and HEAD need gray:read, every other
// method gray:write.
const (
	scopeRead  = "gray:read"
	scopeWrite = "gray:write"
)

// Wording and headers of the bearer refusals.
const (
	msgTokenRefused        = "Token not accepted"
	msgBearerNotConfigured = "Bearer tokens are not accepted by this server"
	msgIdentityUnreachable = "The sign-in service cannot be reached; retry shortly"
	msgScopePrefix         = "This token does not grant "
	challengeInvalidToken  = `Bearer error="invalid_token"`
	// challengeNoToken answers a request that presented no Bearer token: no
	// error attribute (RFC 6750, section 3.1).
	challengeNoToken  = "Bearer"
	retryAfterSeconds = "30"
)

// bearerHeader matches "Bearer <token>": the scheme in any case, spaces, one
// RFC 6750 token, and nothing after it but spaces.
var bearerHeader = regexp.MustCompile(`^(?i:bearer) +([A-Za-z0-9._~+/-]+=*) *$`)

// bearerToken returns the token from r's one Authorization header.
// presented reports whether the request offered a Bearer credential at
// all: false when the scheme is another or nothing follows it, true when
// there is something after "Bearer", or more than one header.
func bearerToken(r *http.Request) (token string, presented, ok bool) {
	values := r.Header.Values("Authorization")
	if len(values) != 1 {
		return "", true, false
	}
	scheme, rest, _ := strings.Cut(values[0], " ")
	if !strings.EqualFold(scheme, "bearer") || strings.TrimSpace(rest) == "" {
		return "", false, false
	}
	m := bearerHeader.FindStringSubmatch(values[0])
	if m == nil {
		return "", true, false
	}
	return m[1], true, true
}

// serveBearer is Middleware for a request with an Authorization header.
// Every failure is answered here, never downgraded to anonymous: 503 when
// bearer tokens are not configured or identity's keys are unreachable, 401
// for a missing or bad token, 403 for a caller off the allowlist or a token
// without the scope the method needs, and 500 when the database cannot say
// who the caller is (429 BUSY when it has no turn to ask). The request's
// cookies are never read.
func (a *Auth) serveBearer(w http.ResponseWriter, r *http.Request, next http.Handler) {
	ctx := r.Context()
	if a.cfg.APIResourceURL == "" {
		httpx.WriteError(w, r, &httpx.Error{Status: http.StatusServiceUnavailable, Code: httpx.CodeUnknown,
			Message: msgBearerNotConfigured})
		return
	}
	token, presented, ok := bearerToken(r)
	switch {
	case !presented:
		a.refuseToken(w, r, challengeNoToken, "the Authorization header holds no Bearer token")
		return
	case !ok:
		a.refuseToken(w, r, challengeInvalidToken, "the Authorization header is not one Bearer token")
		return
	}
	claims, err := a.validateBearer(ctx, token)
	switch {
	case errors.Is(err, errKeysUnreachable):
		// The failed fetch is logged once, where it happens.
		slog.DebugContext(ctx, "auth: a bearer token could not be checked", "error", err)
		w.Header().Set("Retry-After", retryAfterSeconds)
		httpx.WriteError(w, r, &httpx.Error{Status: http.StatusServiceUnavailable, Code: httpx.CodeUnknown,
			Message: msgIdentityUnreachable})
		return
	case err != nil:
		a.refuseToken(w, r, challengeInvalidToken, err.Error())
		return
	}
	if !a.allowed.allows(claims.sub) {
		a.logs.log(ctx, slog.LevelInfo, "auth: refused a bearer caller not on the allowlist", "sub", claims.sub)
		httpx.WriteError(w, r, notInvited())
		return
	}
	need := scopeWrite
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		need = scopeRead
	}
	if !slices.Contains(claims.scopes, need) {
		w.Header().Set("WWW-Authenticate", `Bearer error="insufficient_scope", scope="`+need+`"`)
		httpx.WriteError(w, r, &httpx.Error{Status: http.StatusForbidden, Code: httpx.CodeUnauthorized,
			Message: msgScopePrefix + need})
		return
	}
	userID, err := a.mapUser(ctx, claims.sub, claims.username, r.Header.Get(headerTimezone))
	if err != nil {
		a.userNotFound(w, r, err, "auth: could not map a bearer caller to a Gray user", claims.sub)
		return
	}
	next.ServeHTTP(w, r.WithContext(withCaller(ctx, Caller{UserID: userID, Sub: claims.sub, Bearer: true})))
}

// refuseToken answers 401 with challenge. reason is logged, at most once a
// second, never sent: it would help someone probing with forged tokens. It
// never holds the token.
func (a *Auth) refuseToken(w http.ResponseWriter, r *http.Request, challenge, reason string) {
	a.logs.log(r.Context(), slog.LevelInfo, "auth: refused a bearer token", "reason", reason)
	w.Header().Set("WWW-Authenticate", challenge)
	httpx.WriteError(w, r, &httpx.Error{Status: http.StatusUnauthorized, Code: httpx.CodeUnauthorized,
		Message: msgTokenRefused})
}

// msgLookupBusy is the BUSY of a request whose user lookup found no turn.
const msgLookupBusy = "Too many sign-ins at once; try again in a moment"

// userNotFound answers a request whose caller mapUser could not map: BUSY,
// with Retry-After, when the lookup found no turn; nothing, or TIMEOUT, as
// WriteError decides, when the request itself ended while it waited; and
// otherwise 500 DATABASE_ERROR, logged as msg, with the error's attributes
// (lookupErrorAttrs).
func (a *Auth) userNotFound(w http.ResponseWriter, r *http.Request, err error, msg string, sub uuid.UUID) {
	ctx := r.Context()
	switch {
	case errors.Is(err, errLookupBusy):
		a.logs.log(ctx, slog.LevelWarn, "auth: a user lookup found no turn")
		w.Header().Set("Retry-After", "1")
		httpx.WriteError(w, r, httpx.Busy(msgLookupBusy))
	case ctx.Err() != nil:
		slog.DebugContext(ctx, "auth: the request ended while its user was looked up", lookupErrorAttrs(err)...)
		httpx.WriteError(w, r, httpx.Database())
	default:
		slog.ErrorContext(ctx, msg, append(lookupErrorAttrs(err), "sub", sub)...)
		httpx.WriteError(w, r, httpx.Database())
	}
}
