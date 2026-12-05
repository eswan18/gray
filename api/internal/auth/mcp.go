package auth

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"

	"github.com/google/uuid"

	"github.com/eswan18/gray/api/internal/httpx"
)

// The sign-in of /mcp, the MCP server (MCP design, section 6). An MCP
// client presents a bearer token whose audience is MCP_RESOURCE_URL, the
// MCP server's own resource, never /api's; cookies are never read. MCPGate
// checks the token and the allowlist with no database work, so that
// listing the tools touches no database; a tool call looks its Gray user
// up with MCPUser, when it runs.

// The MCP scopes: the same two the API's bearer tokens carry, neither
// implying the other.
const (
	MCPScopeRead  = scopeRead
	MCPScopeWrite = scopeWrite
)

// mcpScopes are both scopes, as a challenge names them: what a client
// asks for when it signs in.
const mcpScopes = MCPScopeRead + " " + MCPScopeWrite

// msgMCPOff answers /mcp while MCP is off (Config.MCPResource).
const msgMCPOff = "This server does not serve MCP"

// mcpMetadataPrefix is the well-known prefix RFC 9728 inserts before a
// resource's path to find its protected-resource metadata.
const mcpMetadataPrefix = "/.well-known/oauth-protected-resource"

// MCPMetadataURL is where the protected-resource metadata of the MCP
// server's resource is served, given APP_BASE_URL: RFC 9728's well-known
// prefix inserted between the resource's origin and its path. MCP is
// served only when the resource is APP_BASE_URL followed by /mcp
// (Config.MCPResource), so this is
// APP_BASE_URL/.well-known/oauth-protected-resource/mcp.
func MCPMetadataURL(appBaseURL string) string {
	return appBaseURL + mcpMetadataPrefix + "/mcp"
}

// MCPChallenge is the WWW-Authenticate value of a refusal on /mcp: Bearer,
// then error when there is one, then the scope a client should ask for and
// where the resource's metadata is, in the order MCP design 6.3 gives for
// each. An insufficient_scope challenge names the scope before the
// metadata; the others, the metadata first.
func MCPChallenge(oauthError, scope, metadataURL string) string {
	switch oauthError {
	case "":
		return `Bearer resource_metadata="` + metadataURL + `", scope="` + scope + `"`
	case "insufficient_scope":
		return `Bearer error="insufficient_scope", scope="` + scope + `", resource_metadata="` + metadataURL + `"`
	default:
		return `Bearer error="` + oauthError + `", resource_metadata="` + metadataURL + `", scope="` + scope + `"`
	}
}

// MCPClaims are what a token MCPGate accepted says about its holder. None
// of it is secret, and none of it is the token.
type MCPClaims struct {
	// Sub is identity's user id, the token's sub.
	Sub uuid.UUID
	// ClientID is the client identity issued the token to: for claude.ai, a
	// URL naming it.
	ClientID string
	// Scopes are the token's scopes.
	Scopes []string
	// username is the token's username claim, for a new user's display
	// name and username (mapUser).
	username string
}

// HasScope reports whether the token grants scope.
func (c MCPClaims) HasScope(scope string) bool { return slices.Contains(c.Scopes, scope) }

type mcpClaimsKey struct{}

// MCPClaimsFrom returns the claims MCPGate put on the request, and false
// for a request that did not pass it.
func MCPClaimsFrom(ctx context.Context) (MCPClaims, bool) {
	c, ok := ctx.Value(mcpClaimsKey{}).(MCPClaims)
	return c, ok
}

// MCPGate is /mcp's sign-in (MCP design 6.3). It answers every refusal
// itself, with the error envelope, and passes a request on only with a
// token for the MCP server's resource, from a caller on the allowlist,
// with gray:read or gray:write, its claims in the context for
// MCPClaimsFrom. It never reads a cookie, never refreshes anything, and
// does no database work: the Gray user is looked up by MCPUser when a tool
// runs.
//
//   - MCP off (Config.MCPResource): 503 UNKNOWN_ERROR.
//   - No Bearer token (no Authorization header, as httpx.HasAuthorization
//     decides it, or one of another scheme, or "Bearer" and nothing): 401
//     with a challenge that names the metadata and both scopes, which is
//     what makes a client start sign-in.
//   - A token refused: 401 with error="invalid_token"; the reason is
//     logged, at most once a second, never sent.
//   - Identity's keys unreachable: 503 with Retry-After: 30.
//   - A sub off the allowlist: 403 "This account has not been invited to
//     Gray yet", with no challenge, since signing in again would not help.
//   - Neither scope: 403 with error="insufficient_scope" naming both.
func (a *Auth) MCPGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		if _, on := a.cfg.MCPResource(); !on {
			httpx.WriteError(w, r, &httpx.Error{Status: http.StatusServiceUnavailable, Code: httpx.CodeUnknown,
				Message: msgMCPOff})
			return
		}
		metadata := MCPMetadataURL(a.cfg.AppBaseURL)
		if !httpx.HasAuthorization(r) {
			a.refuseMCP(w, r, MCPChallenge("", mcpScopes, metadata), "")
			return
		}
		token, presented, ok := bearerToken(r)
		switch {
		case !presented:
			a.refuseMCP(w, r, MCPChallenge("", mcpScopes, metadata), "")
			return
		case !ok:
			a.refuseMCP(w, r, MCPChallenge("invalid_token", mcpScopes, metadata),
				"the Authorization header is not one Bearer token")
			return
		}
		claims, err := a.validateMCP(ctx, token)
		switch {
		case errors.Is(err, errKeysUnreachable):
			// The failed fetch is logged once, where it happens.
			slog.DebugContext(ctx, "auth: an MCP token could not be checked", "error", err)
			w.Header().Set("Retry-After", retryAfterSeconds)
			httpx.WriteError(w, r, &httpx.Error{Status: http.StatusServiceUnavailable, Code: httpx.CodeUnknown,
				Message: msgIdentityUnreachable})
			return
		case err != nil:
			a.refuseMCP(w, r, MCPChallenge("invalid_token", mcpScopes, metadata), err.Error())
			return
		}
		if !a.allowed.allows(claims.sub) {
			a.logs.log(ctx, slog.LevelInfo, "auth: refused an MCP caller not on the allowlist", "sub", claims.sub)
			httpx.WriteError(w, r, notInvited())
			return
		}
		if !slices.Contains(claims.scopes, MCPScopeRead) && !slices.Contains(claims.scopes, MCPScopeWrite) {
			w.Header().Set("WWW-Authenticate", MCPChallenge("insufficient_scope", mcpScopes, metadata))
			httpx.WriteError(w, r, &httpx.Error{Status: http.StatusForbidden, Code: httpx.CodeUnauthorized,
				Message: msgScopePrefix + mcpScopes})
			return
		}
		c := MCPClaims{Sub: claims.sub, ClientID: claims.clientID, Scopes: claims.scopes, username: claims.username}
		next.ServeHTTP(w, r.WithContext(context.WithValue(ctx, mcpClaimsKey{}, c)))
	})
}

// refuseMCP answers 401 with challenge. reason, when there is one, is
// logged at most once a second (logLimiter), never sent, and never holds
// the token.
func (a *Auth) refuseMCP(w http.ResponseWriter, r *http.Request, challenge, reason string) {
	if reason != "" {
		a.logs.log(r.Context(), slog.LevelInfo, "auth: refused an MCP token", "reason", reason)
	}
	w.Header().Set("WWW-Authenticate", challenge)
	httpx.WriteError(w, r, &httpx.Error{Status: http.StatusUnauthorized, Code: httpx.CodeUnauthorized,
		Message: msgTokenRefused})
}

// errNoMCPCaller is MCPUser asked for the user of a request MCPGate did not
// pass: the server's bug.
var errNoMCPCaller = errors.New("auth: no MCP caller on the request")

// MCPUser is the Gray user of the request's MCP caller, which MCPGate put
// on the context: found, or created with their personal project on first
// sight, by the same cached, single-flight, bounded lookup every other
// path uses (mapUser). An MCP client sends no time zone, so a user first
// seen here is in UTC (MCP design 6.5). The allowlist is checked again
// here, as every path checks it before any lookup.
//
// Its errors are *httpx.Error: BUSY when the lookup found no turn, logged
// at most once a second; UNAUTHORIZED for a caller off the allowlist; and
// DATABASE_ERROR otherwise, logged by the error's identifiers, never its
// message, unless the request itself ended first. A request that did not
// pass MCPGate is errNoMCPCaller.
func (a *Auth) MCPUser(ctx context.Context) (uuid.UUID, error) {
	c, ok := MCPClaimsFrom(ctx)
	if !ok {
		return uuid.Nil, errNoMCPCaller
	}
	if !a.allowed.allows(c.Sub) {
		return uuid.Nil, notInvited()
	}
	id, err := a.mapUser(ctx, c.Sub, c.username, "")
	switch {
	case err == nil:
		return id, nil
	case errors.Is(err, errLookupBusy):
		a.logs.log(ctx, slog.LevelWarn, "auth: a user lookup found no turn")
		return uuid.Nil, httpx.Busy(msgLookupBusy)
	case ctx.Err() != nil:
		slog.DebugContext(ctx, "auth: the request ended while its user was looked up", lookupErrorAttrs(err)...)
		return uuid.Nil, httpx.Database()
	default:
		slog.ErrorContext(ctx, "auth: could not map an MCP caller to a Gray user", append(lookupErrorAttrs(err), "sub", c.Sub)...)
		return uuid.Nil, httpx.Database()
	}
}
