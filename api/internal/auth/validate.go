package auth

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

const (
	// maxTokenBytes bounds a token before any work is done on it. A cookie
	// holds at most 4 KiB; identity's tokens are well under 1 KiB.
	maxTokenBytes = 8 << 10
	// iatAllowance is how far in the future a token's iat may be. Identity
	// writes iat in whole seconds from its own clock, so a token minted a
	// moment ago can read as a fraction of a second ahead of this server's
	// clock, or more with any clock drift; refusing it would fail sign-in
	// at random. Nothing rests on iat: exp alone, with no allowance at all,
	// decides how long a token is good.
	iatAllowance = 60 * time.Second
	// latestTime bounds every time claim: 9999-12-31T23:59:59Z.
	latestTime = 253402300799
)

// errInvalidToken is a verdict on the token: it is not one this server
// accepts on this path. Its text never contains the token.
var errInvalidToken = errors.New("auth: token not accepted")

// tokenError is errInvalidToken with the reason, for the log.
type tokenError struct{ reason string }

func (e *tokenError) Error() string { return errInvalidToken.Error() + ": " + e.reason }
func (e *tokenError) Unwrap() error { return errInvalidToken }

func invalid(reason string) error { return &tokenError{reason: reason} }

// errUnknownKey: the key set was read and no key in it has the token's kid.
var errUnknownKey = invalid("no published key has the token's kid")

// tokenClaims is what a validated token says about its holder.
type tokenClaims struct {
	sub      uuid.UUID
	username string   // "" when absent
	clientID string   // "" when absent; never on the bearer and MCP paths
	scopes   []string // the scope claim split on white space
	exp      time.Time
}

type pathKind int

const (
	sessionPath pathKind = iota
	bearerPath
	// mcpPath is /mcp's (MCP design 6.1): the bearer path's rules with
	// the MCP server's own resource as the audience.
	mcpPath
)

// validateSession checks a token from the token cookie (design 6.2):
// ES256 by one of identity's keys; typ at+jwt; iss equal to IDP_PUBLIC_URL;
// exp required and in the future, with no allowance; nbf, if present, not
// in the future; iat, if present, a number not more than iatAllowance
// ahead; sub a UUID; aud containing IDP_AUDIENCE and not containing
// API_RESOURCE_URL or MCP_RESOURCE_URL, so that a token another client
// holds, possibly a third party's, never becomes a browser session; and
// client_id equal to IDP_CLIENT_ID, Gray's own web client, the only client
// that obtains session tokens.
//
// Its errors are errInvalidToken and errKeysUnreachable.
func (a *Auth) validateSession(ctx context.Context, raw string) (tokenClaims, error) {
	return a.validate(ctx, raw, sessionPath)
}

// validateBearer checks a token from an Authorization header (design 6.3):
// as validateSession, except that exp, iat, sub and client_id must all be
// present and aud must contain API_RESOURCE_URL exactly and must not
// contain MCP_RESOURCE_URL. A session token, or an MCP token, fails for its
// audience.
func (a *Auth) validateBearer(ctx context.Context, raw string) (tokenClaims, error) {
	return a.validate(ctx, raw, bearerPath)
}

// validateMCP checks a token from an Authorization header on /mcp (MCP
// design 6.1): as validateBearer, except that aud must contain the MCP
// server's resource exactly (Config.MCPResource) and none of the other
// paths' audiences, IDP_AUDIENCE and API_RESOURCE_URL. So a token for one
// of Gray's front doors is good at that one only. client_id may be any
// client: the one identity issued the token to, which the person approved.
func (a *Auth) validateMCP(ctx context.Context, raw string) (tokenClaims, error) {
	return a.validate(ctx, raw, mcpPath)
}

func (a *Auth) validate(ctx context.Context, raw string, path pathKind) (tokenClaims, error) {
	if raw == "" || len(raw) > maxTokenBytes {
		return tokenClaims{}, invalid("empty, or too long to be a token")
	}
	// The method allowlist is checked by the parser before the key function
	// runs, so "none" and HS256 signed with the public key are refused
	// whatever the token's alg says, and without a key being fetched.
	// Claims are checked below, by hand, so that each rule is visible.
	parser := jwt.NewParser(
		jwt.WithValidMethods([]string{jwt.SigningMethodES256.Alg()}),
		jwt.WithJSONNumber(),
		jwt.WithStrictDecoding(),
		jwt.WithoutClaimsValidation(),
	)
	claims := jwt.MapClaims{}
	_, err := parser.ParseWithClaims(raw, claims, func(tok *jwt.Token) (any, error) {
		// What the header alone can refuse is refused before any fetch.
		if !isAccessTokenType(tok.Header["typ"]) {
			return nil, invalid(`typ is not "at+jwt"`)
		}
		kid, _ := tok.Header["kid"].(string)
		if kid == "" {
			return nil, invalid("no kid")
		}
		if len(tok.Signature) != 64 {
			return nil, invalid("the signature is not an ES256 signature")
		}
		return a.keys.key(ctx, kid)
	})
	if err != nil {
		return tokenClaims{}, parseError(err)
	}
	return a.checkClaims(claims, path)
}

// parseError turns the parser's error into one of this package's. The
// parser's own text is not passed on: some of it describes the token.
func parseError(err error) error {
	var ke *keysError
	var te *tokenError
	switch {
	case errors.As(err, &ke):
		return ke
	case errors.As(err, &te):
		return te
	case errors.Is(err, jwt.ErrTokenMalformed):
		return invalid("malformed")
	case errors.Is(err, jwt.ErrTokenSignatureInvalid):
		return invalid("the algorithm is not ES256, or the signature does not verify")
	default:
		return invalid("cannot be verified")
	}
}

func (a *Auth) checkClaims(c jwt.MapClaims, path pathKind) (tokenClaims, error) {
	now := a.now()
	var out tokenClaims

	iss, _ := c["iss"].(string)
	if !issuerMatches(a.cfg.IDPPublicURL, iss) {
		return out, invalid("iss is not identity")
	}

	exp, present, ok := timeClaim(c, "exp")
	switch {
	case !present:
		return out, invalid("no exp")
	case !ok:
		return out, invalid("exp is not a time")
	case !now.Before(exp):
		return out, invalid("expired")
	}
	out.exp = exp
	if nbf, present, ok := timeClaim(c, "nbf"); present && (!ok || now.Before(nbf)) {
		return out, invalid("nbf is not a time, or is in the future")
	}
	iat, present, ok := timeClaim(c, "iat")
	switch {
	case !present && path != sessionPath:
		return out, invalid("no iat")
	case present && (!ok || iat.After(now.Add(iatAllowance))):
		return out, invalid("iat is not a time, or is in the future")
	}

	sub, err := parseSub(c["sub"])
	if err != nil {
		return out, err
	}
	out.sub = sub

	auds, ok := audiences(c["aud"])
	if !ok {
		return out, invalid("aud is not a string or a list of strings")
	}
	switch path {
	case sessionPath:
		if a.cfg.IDPAudience == "" || !slices.Contains(auds, a.cfg.IDPAudience) {
			return out, invalid("aud is not this app's session audience")
		}
		if a.cfg.APIResourceURL != "" && slices.Contains(auds, a.cfg.APIResourceURL) {
			return out, invalid("aud is the bearer audience; a bearer token is not a session")
		}
		if a.cfg.MCPResourceURL != "" && slices.Contains(auds, a.cfg.MCPResourceURL) {
			return out, invalid("aud is the MCP server's; an MCP token is not a session")
		}
	case bearerPath:
		if a.cfg.APIResourceURL == "" || !slices.Contains(auds, a.cfg.APIResourceURL) {
			return out, invalid("aud is not this API")
		}
		if a.cfg.MCPResourceURL != "" && slices.Contains(auds, a.cfg.MCPResourceURL) {
			return out, invalid("aud is the MCP server's; an MCP token is not the API's")
		}
	case mcpPath:
		resource, on := a.cfg.MCPResource()
		if !on || !slices.Contains(auds, resource) {
			return out, invalid("aud is not this MCP server")
		}
		if (a.cfg.APIResourceURL != "" && slices.Contains(auds, a.cfg.APIResourceURL)) ||
			(a.cfg.IDPAudience != "" && slices.Contains(auds, a.cfg.IDPAudience)) {
			return out, invalid("aud is another path's as well; an MCP token is for /mcp alone")
		}
	}

	if v, present := c["client_id"]; present {
		s, ok := v.(string)
		if !ok {
			return out, invalid("client_id is not a string")
		}
		out.clientID = s
	}
	switch path {
	case sessionPath:
		// Only Gray's own web client obtains session tokens, through the
		// callback and refresh. A token another client obtained for the
		// same audience is not a Gray session. Without a client id
		// configured there is no browser sign-in, so no session token is
		// good.
		if a.cfg.IDPClientID == "" || out.clientID != a.cfg.IDPClientID {
			return out, invalid("client_id is not this app's web client")
		}
	case bearerPath, mcpPath:
		if out.clientID == "" {
			return out, invalid("no client_id")
		}
	}
	if v, present := c["scope"]; present {
		s, ok := v.(string)
		if !ok {
			return out, invalid("scope is not a string")
		}
		out.scopes = strings.Fields(s)
	}
	out.username, _ = c["username"].(string)
	return out, nil
}

// issuerMatches compares iss with IDP_PUBLIC_URL exactly, after dropping one
// trailing slash from each.
func issuerMatches(configured, iss string) bool {
	if configured == "" || iss == "" {
		return false
	}
	return strings.TrimSuffix(configured, "/") == strings.TrimSuffix(iss, "/")
}

// isAccessTokenType reports whether a typ header names an RFC 9068 access
// token: "at+jwt" or "application/at+jwt", in any case.
func isAccessTokenType(v any) bool {
	s, ok := v.(string)
	if !ok {
		return false
	}
	s = strings.ToLower(s)
	return strings.TrimPrefix(s, "application/") == "at+jwt"
}

// parseSub reads sub: a UUID in its usual 36-character form, as identity
// writes it. The braced, urn and unhyphenated forms uuid.Parse also takes
// are refused.
func parseSub(v any) (uuid.UUID, error) {
	s, ok := v.(string)
	if !ok || s == "" {
		return uuid.Nil, invalid("no sub")
	}
	id, err := uuid.Parse(s)
	if err != nil || len(s) != 36 || id == uuid.Nil {
		return uuid.Nil, invalid("sub is not a UUID")
	}
	return id, nil
}

// audiences reads aud: a string is one audience, a list of strings is
// several. Anything else, a list holding a non-string included, is not an
// audience at all.
func audiences(v any) ([]string, bool) {
	switch aud := v.(type) {
	case string:
		return []string{aud}, true
	case []any:
		out := make([]string, 0, len(aud))
		for _, m := range aud {
			s, ok := m.(string)
			if !ok {
				return nil, false
			}
			out = append(out, s)
		}
		return out, true
	default:
		return nil, false
	}
}

// timeClaim reads a NumericDate claim. present is whether the claim is
// there at all; ok is whether it is a number of seconds from 0 to the year
// 9999.
func timeClaim(c jwt.MapClaims, name string) (t time.Time, present, ok bool) {
	v, present := c[name]
	if !present {
		return time.Time{}, false, false
	}
	t, ok = numericDate(v)
	return t, true, ok
}

func numericDate(v any) (time.Time, bool) {
	var f float64
	switch n := v.(type) {
	case json.Number:
		var err error
		if f, err = n.Float64(); err != nil {
			return time.Time{}, false
		}
	case float64:
		f = n
	default:
		return time.Time{}, false
	}
	if math.IsNaN(f) || f < 0 || f > latestTime {
		return time.Time{}, false
	}
	sec, frac := math.Modf(f)
	return time.Unix(int64(sec), int64(frac*1e9)), true
}

// unverifiedPayload reads a token's claims without checking anything. It
// is used only to decide whether to refresh, never to accept a token.
func unverifiedPayload(token string) (map[string]any, bool) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 || len(token) > maxTokenBytes {
		return nil, false
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, false
	}
	dec := json.NewDecoder(strings.NewReader(string(payload)))
	dec.UseNumber()
	var c map[string]any
	if err := dec.Decode(&c); err != nil || c == nil {
		return nil, false
	}
	return c, true
}

// unverifiedExp reads a token's exp without checking anything else.
func unverifiedExp(token string) (time.Time, bool) {
	c, ok := unverifiedPayload(token)
	if !ok {
		return time.Time{}, false
	}
	return numericDate(c["exp"])
}
