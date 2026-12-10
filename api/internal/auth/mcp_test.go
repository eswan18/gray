package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/auth/idptest"
	"github.com/eswan18/gray/api/internal/config"
	"github.com/eswan18/gray/api/internal/httpx"
)

// testMCPMetadata is where testEnv's MCP resource's metadata is served.
const testMCPMetadata = testAppBase + "/.well-known/oauth-protected-resource/mcp"

// The challenges of MCPGate, written out in full, so that a change to
// MCPChallenge's wording is a change to these.
const (
	challengeMCPNoToken = `Bearer resource_metadata="` + testMCPMetadata + `", scope="gray:read gray:write"`
	challengeMCPInvalid = `Bearer error="invalid_token", resource_metadata="` + testMCPMetadata +
		`", scope="gray:read gray:write"`
	challengeMCPNoScope = `Bearer error="insufficient_scope", scope="gray:read gray:write", resource_metadata="` +
		testMCPMetadata + `"`
)

// mcpResult is what one request through MCPGate produced.
type mcpResult struct {
	rec    *httptest.ResponseRecorder
	claims *MCPClaims // nil when the request did not reach the handler
}

// serveMCP sends req through MCPGate to a handler that records the claims.
func (e *testEnv) serveMCP(req *http.Request) mcpResult {
	e.t.Helper()
	var res mcpResult
	h := e.auth.MCPGate(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, ok := MCPClaimsFrom(r.Context())
		require.True(e.t, ok, "the gate passed a request without its claims")
		res.claims = &c
		w.WriteHeader(http.StatusNoContent)
	}))
	res.rec = httptest.NewRecorder()
	h.ServeHTTP(res.rec, req)
	return res
}

func mcpRequest(authorization string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, testMCPResource, strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	return req
}

// A token for the MCP server's resource passes the gate, with its claims on
// the context, and the gate does no database work: the pool here reaches
// no database, so any lookup would fail the request.
func TestMCPGateAcceptsAnMCPToken(t *testing.T) {
	e := newEnvNoDB(t)
	sub := idptest.NewSub()
	for _, scope := range []string{"gray:read gray:write", "gray:read", "gray:write", "openid gray:write profile"} {
		res := e.serveMCP(mcpRequest("Bearer " + e.idp.MCPToken(testMCPResource, sub, scope)))
		require.NotNil(t, res.claims, "%s: %d %s", scope, res.rec.Code, res.rec.Body)
		assert.Equal(t, http.StatusNoContent, res.rec.Code)
		assert.Equal(t, uuid.MustParse(sub), res.claims.Sub)
		assert.Equal(t, idptest.MCPClientID, res.claims.ClientID)
		assert.Equal(t, strings.Fields(scope), res.claims.Scopes)
	}
	acquired, _, _ := e.pool.Stats()
	assert.Zero(t, acquired)
}

// Every refusal of MCPGate, with its exact status, body and challenge. None
// reaches the handler, none touches the database, and none echoes the
// token.
func TestMCPGateRefusals(t *testing.T) {
	e := newEnvNoDB(t)
	now := e.clock.Now()
	sub := idptest.NewSub()
	tok := func(o idptest.TokenOptions) string {
		o.Sub, o.Scope, o.ClientID = sub, "gray:read gray:write", idptest.MCPClientID
		if o.Aud == nil {
			o.Aud = []string{testMCPResource}
		}
		return e.idp.Token(o)
	}
	session := e.tokenCookie(e.idp.SessionToken(sub))
	type want struct {
		status    int
		code, msg string
		challenge string
	}
	invalid := want{http.StatusUnauthorized, httpx.CodeUnauthorized, "Token not accepted", challengeMCPInvalid}
	noToken := want{http.StatusUnauthorized, httpx.CodeUnauthorized, "Token not accepted", challengeMCPNoToken}
	for _, c := range []struct {
		name   string
		header string
		cookie bool
		want   want
	}{
		{"no Authorization", "", false, noToken},
		{"no Authorization, a good session cookie", "", true, noToken},
		{"another scheme", "Basic eDp5", false, noToken},
		{"Bearer and nothing", "Bearer", false, noToken},
		{"two tokens", "Bearer " + tok(idptest.TokenOptions{}) + " x", false, invalid},
		{"garbage", "Bearer not-a-token", false, invalid},
		{"a CLI token for /api", "Bearer " + e.idp.BearerToken(sub, "gray:read gray:write"), false, invalid},
		{"a session token", "Bearer " + e.idp.SessionToken(sub), false, invalid},
		{"a session token, with its cookie", "Bearer " + e.idp.SessionToken(sub), true, invalid},
		{"expired", "Bearer " + tok(idptest.TokenOptions{Exp: now.Add(-time.Second)}), false, invalid},
		{"wrong iss", "Bearer " + tok(idptest.TokenOptions{Iss: "https://other.test"}), false, invalid},
		{"wrong typ", "Bearer " + tok(idptest.TokenOptions{Typ: "JWT"}), false, invalid},
		{"no iat", "Bearer " + tok(idptest.TokenOptions{Omit: []string{"iat"}}), false, invalid},
		{"no client_id", "Bearer " + tok(idptest.TokenOptions{Omit: []string{"client_id"}}), false, invalid},
		{"alg none", "Bearer " + tok(idptest.TokenOptions{Alg: "none"}), false, invalid},
		{"another resource", "Bearer " + tok(idptest.TokenOptions{Aud: []string{"https://other.test/mcp"}}), false, invalid},
		{"the MCP and the API audiences", "Bearer " + tok(idptest.TokenOptions{
			Aud: []string{testMCPResource, idptest.DefaultResource}}), false, invalid},
		{"the MCP and the session audiences", "Bearer " + tok(idptest.TokenOptions{
			Aud: []string{testMCPResource, idptest.DefaultAudience}}), false, invalid},
		{"the MCP resource and an unrelated one", "Bearer " + tok(idptest.TokenOptions{
			Aud: []string{testMCPResource, "https://other.test/mcp"}}), false, invalid},
		{"the MCP resource twice", "Bearer " + tok(idptest.TokenOptions{
			Aud: []string{testMCPResource, testMCPResource}}), false, invalid},
		{"an empty aud", "Bearer " + tok(idptest.TokenOptions{Aud: []string{}}), false, invalid},
		{"neither scope", "Bearer " + e.idp.MCPToken(testMCPResource, sub, "openid profile"), false,
			want{http.StatusForbidden, httpx.CodeUnauthorized, "This token does not grant gray:read gray:write",
				challengeMCPNoScope}},
		{"no scope at all", "Bearer " + tok(idptest.TokenOptions{Omit: []string{"scope"}}), false,
			// tok sets a scope; Omit removes it again.
			want{http.StatusForbidden, httpx.CodeUnauthorized, "This token does not grant gray:read gray:write",
				challengeMCPNoScope}},
	} {
		t.Run(c.name, func(t *testing.T) {
			req := mcpRequest(c.header)
			if c.cookie {
				req.AddCookie(session)
			}
			res := e.serveMCP(req)
			assert.Nil(t, res.claims)
			assert.Equal(t, c.want.status, res.rec.Code)
			env := decodeEnvelope(t, res.rec)
			assert.Equal(t, c.want.code, env.Error.Code)
			assert.Equal(t, c.want.msg, env.Error.Message)
			assert.Equal(t, []string{c.want.challenge}, res.rec.Header().Values("WWW-Authenticate"))
			if _, token, found := strings.Cut(c.header, " "); found && len(token) > 20 {
				assertNoSecrets(t, res.rec.Body.String()+res.rec.Header().Get("WWW-Authenticate"), token)
			}
		})
	}
	acquired, _, _ := e.pool.Stats()
	assert.Zero(t, acquired)
}

// The audience is the MCP resource and nothing else: identity mints aud as
// a one-element array, and a token for /mcp is for /mcp alone. As a string,
// or an array of that one value, it passes.
func TestMCPGateTakesTheResourceAsTheOnlyAudience(t *testing.T) {
	e := newEnvNoDB(t)
	sub := idptest.NewSub()
	for name, o := range map[string]idptest.TokenOptions{
		"an array of one": {Aud: []string{testMCPResource}},
		"a string":        {AudString: testMCPResource},
	} {
		o.Sub, o.Scope, o.ClientID = sub, "gray:read", idptest.MCPClientID
		res := e.serveMCP(mcpRequest("Bearer " + e.idp.Token(o)))
		assert.NotNil(t, res.claims, "%s: %d %s", name, res.rec.Code, res.rec.Body)
	}
}

// Off, MCP answers 503 to everything, whatever the request carries, without
// asking identity for its keys: unset, and on another origin than
// APP_BASE_URL's, as a preview's inherited MCP_RESOURCE_URL is.
func TestMCPGateWhileMCPIsOff(t *testing.T) {
	for name, mcp := range map[string]string{"unset": "", "another origin": "https://staging.test/mcp"} {
		t.Run(name, func(t *testing.T) {
			e := newEnvNoDB(t, func(c *config.Config) { c.MCPResourceURL = mcp })
			for _, header := range []string{"", "Basic x", "Bearer " + e.idp.MCPToken(testMCPResource, idptest.NewSub(), "gray:read")} {
				res := e.serveMCP(mcpRequest(header))
				assert.Nil(t, res.claims)
				assert.Equal(t, http.StatusServiceUnavailable, res.rec.Code)
				env := decodeEnvelope(t, res.rec)
				assert.Equal(t, httpx.CodeUnknown, env.Error.Code)
				assert.Equal(t, "This server does not serve MCP", env.Error.Message)
				assert.Empty(t, res.rec.Header().Values("WWW-Authenticate"))
			}
			assert.Zero(t, e.idp.KeysCalls())
		})
	}
}

// A token with the MCP audience the staging server would accept is no good
// here when this server's resource differs, even if it is on: each server
// accepts its own resource only.
func TestMCPGateRefusesAnotherServersResource(t *testing.T) {
	e := newEnvNoDB(t)
	res := e.serveMCP(mcpRequest("Bearer " + e.idp.MCPToken("https://staging.test/mcp", idptest.NewSub(), "gray:read")))
	assert.Equal(t, http.StatusUnauthorized, res.rec.Code)
	assert.Equal(t, challengeMCPInvalid, res.rec.Header().Get("WWW-Authenticate"))
}

func TestMCPGateUnreachableKeysAre503WithRetryAfter(t *testing.T) {
	e := newEnvNoDB(t)
	e.idp.FailKeys(true)
	res := e.serveMCP(mcpRequest("Bearer " + e.idp.MCPToken(testMCPResource, idptest.NewSub(), "gray:read")))
	assert.Nil(t, res.claims)
	assert.Equal(t, http.StatusServiceUnavailable, res.rec.Code)
	assert.Equal(t, "30", res.rec.Header().Get("Retry-After"))
	assert.Equal(t, httpx.CodeUnknown, decodeEnvelope(t, res.rec).Error.Code)
	assert.Empty(t, res.rec.Header().Values("WWW-Authenticate"))
}

// The gate cannot know of an approved account without the database, so
// it leaves access to the tool call's lookup: an account without access
// passes the gate, with no database work, and MCPUser refuses it 403, with
// no user row.
func TestMCPGateLeavesAccessToTheToolCall(t *testing.T) {
	e := newEnv(t, withOwners(idptest.NewSub()))
	sub := idptest.NewSub()
	before := e.pool.Transactions()
	res := e.serveMCP(mcpRequest("Bearer " + e.idp.MCPToken(testMCPResource, sub, "gray:read gray:write")))
	require.NotNil(t, res.claims)
	assert.Equal(t, before, e.pool.Transactions(), "the gate touched the database")
	_, err := e.auth.MCPUser(context.WithValue(context.Background(), mcpClaimsKey{}, *res.claims))
	var he *httpx.Error
	require.ErrorAs(t, err, &he)
	assert.Equal(t, http.StatusForbidden, he.Status)
	assert.Equal(t, httpx.CodeUnauthorized, he.Code)
	assert.Equal(t, "This account has not been invited to Gray yet", he.Message)
	_, found := e.userRow(sub)
	assert.False(t, found)
}

// An MCP token is no good on /api, as a bearer token or as the session
// cookie, and the API's and the session's tokens are no good on /mcp: each
// of Gray's front doors takes its own tokens only.
func TestMCPTokensDoNotCrossPaths(t *testing.T) {
	e := newEnv(t)
	sub := idptest.NewSub()
	mcpToken := e.idp.MCPToken(testMCPResource, sub, "gray:read gray:write")

	res := e.serve(bearerRequest(http.MethodGet, mcpToken))
	assert.False(t, res.called)
	assert.Equal(t, http.StatusUnauthorized, res.rec.Code)
	assert.Equal(t, `Bearer error="invalid_token"`, res.rec.Header().Get("WWW-Authenticate"))

	res = e.serve(sessionRequest(http.MethodGet, e.tokenCookie(mcpToken)))
	assert.True(t, res.called)
	assert.Nil(t, res.caller, "an MCP token in the token cookie is not a session")

	// Nor an MCP token with the web client's id and the session audience
	// beside its own.
	both := e.idp.Token(idptest.TokenOptions{Sub: sub, Aud: []string{idptest.DefaultAudience, testMCPResource}})
	res = e.serve(sessionRequest(http.MethodGet, e.tokenCookie(both)))
	assert.True(t, res.called)
	assert.Nil(t, res.caller)

	// Nor, on /api, a CLI token that names the MCP server too.
	apiAndMCP := e.idp.Token(idptest.TokenOptions{Sub: sub, Aud: []string{idptest.DefaultResource, testMCPResource},
		Scope: "gray:read", ClientID: "gray-cli"})
	res = e.serve(bearerRequest(http.MethodGet, apiAndMCP))
	assert.False(t, res.called)
	assert.Equal(t, http.StatusUnauthorized, res.rec.Code)

	for _, token := range []string{e.idp.BearerToken(sub, "gray:read gray:write"), e.idp.SessionToken(sub), apiAndMCP} {
		r := e.serveMCP(mcpRequest("Bearer " + token))
		assert.Nil(t, r.claims)
		assert.Equal(t, http.StatusUnauthorized, r.rec.Code)
	}
	_, found := e.userRow(sub)
	assert.False(t, found, "no refusal made a user")
}

// /mcp never reads a cookie: for every Authorization header of
// TestBearerDetectionAgreesWithCrossSite's table, a request carrying a good
// session cookie is never let through by it, and the gate's challenge has
// no error attribute exactly when no Bearer token was presented, which,
// with no Authorization header at all as httpx.HasAuthorization decides
// it, is always.
func TestMCPGateNeverSignsInByCookie(t *testing.T) {
	e := newEnvNoDB(t)
	session := e.tokenCookie(e.idp.SessionToken(idptest.NewSub()))
	for name, values := range map[string][]string{
		"absent":               nil,
		"empty":                {""},
		"a space":              {" "},
		"white space":          {" \t "},
		"Bearer":               {"Bearer"},
		"Bearer x":             {"Bearer x"},
		"Basic x":              {"Basic x"},
		"x":                    {"x"},
		"empty then Bearer x":  {"", "Bearer x"},
		"Bearer x then empty":  {"Bearer x", ""},
		"a non-breaking space": {"\U000000A0"},
		"a vertical tab":       {"\v"},
	} {
		t.Run(name, func(t *testing.T) {
			req := mcpRequest("")
			for _, v := range values {
				req.Header.Add("Authorization", v)
			}
			req.AddCookie(session)
			res := e.serveMCP(req)
			assert.Nil(t, res.claims)
			assert.Equal(t, http.StatusUnauthorized, res.rec.Code)
			if !httpx.HasAuthorization(req) {
				assert.Equal(t, challengeMCPNoToken, res.rec.Header().Get("WWW-Authenticate"))
			}
		})
	}
}

// MCPUser looks the caller up as every path does: a new person who may
// use Gray gets a user, in UTC since an MCP client sends no time zone, with
// their personal project; the same id comes from the cache after, with no
// further lookup.
func TestMCPUserCreatesANewUserInUTC(t *testing.T) {
	e := newEnv(t)
	var s slowEnsure
	s.install(e, 0)
	sub := idptest.NewSub()
	res := e.serveMCP(mcpRequest("Bearer " + e.idp.MCPToken(testMCPResource, sub, "gray:read")))
	require.NotNil(t, res.claims)
	_, found := e.userRow(sub)
	assert.False(t, found, "the gate made no user")

	ctx := context.WithValue(context.Background(), mcpClaimsKey{}, *res.claims)
	id, err := e.auth.MCPUser(ctx)
	require.NoError(t, err)
	u, found := e.userRow(sub)
	require.True(t, found)
	assert.Equal(t, u.id, id)
	assert.Equal(t, "UTC", u.timezone)
	var personal int
	require.NoError(t, e.tdb.Owner.QueryRow(context.Background(),
		`SELECT count(*) FROM gray.users u JOIN gray.projects p ON p.id = u.personal_project_id WHERE u.id = $1`, id).
		Scan(&personal))
	assert.Equal(t, 1, personal)

	again, err := e.auth.MCPUser(ctx)
	require.NoError(t, err)
	assert.Equal(t, id, again)
	assert.Equal(t, int32(1), s.calls.Load(), "the second came from the cache")
}

// Concurrent first tool calls of one person make one lookup.
func TestMCPUserLookupsCollapseIntoOne(t *testing.T) {
	e := newEnv(t)
	var s slowEnsure
	s.install(e, 100*time.Millisecond)
	sub := idptest.NewSub()
	ctx := context.WithValue(context.Background(), mcpClaimsKey{}, MCPClaims{Sub: uuid.MustParse(sub)})
	var wg sync.WaitGroup
	ids := make([]uuid.UUID, 20)
	for i := range ids {
		wg.Go(func() {
			id, err := e.auth.MCPUser(ctx)
			assert.NoError(t, err)
			ids[i] = id
		})
	}
	wg.Wait()
	assert.Equal(t, int32(1), s.calls.Load())
	for _, id := range ids {
		assert.Equal(t, ids[0], id)
	}
	assert.Equal(t, 1, e.userCount())
}

// A lookup that finds no turn is BUSY, an *httpx.Error, so the tool that
// asked answers it as busy and runs nothing; a database that cannot answer
// is DATABASE_ERROR; a request MCPGate did not pass has no user. The
// lookups that took the turns are held until every other call has been
// answered, so none of those can find a turn free.
func TestMCPUserErrors(t *testing.T) {
	e := newEnv(t)
	var s slowEnsure
	release := s.installGate(e)
	e.auth.lookupWait = 50 * time.Millisecond
	errs := make(chan error, 6)
	for range 6 {
		ctx := context.WithValue(context.Background(), mcpClaimsKey{}, MCPClaims{Sub: uuid.MustParse(idptest.NewSub())})
		go func() {
			_, err := e.auth.MCPUser(ctx)
			errs <- err
		}()
	}
	codes := map[string]int{}
	answered := func(n int) {
		t.Helper()
		for range n {
			select {
			case err := <-errs:
				code := "ok"
				if err != nil {
					var he *httpx.Error
					require.ErrorAs(t, err, &he)
					code = he.Code
				}
				codes[code]++
			case <-time.After(generousTime):
				t.Fatalf("only %v answered", codes)
			}
		}
	}
	answered(6 - MaxUserLookups)
	release()
	answered(MaxUserLookups)
	assert.Equal(t, map[string]int{"ok": MaxUserLookups, httpx.CodeBusy: 6 - MaxUserLookups}, codes)

	_, err := e.auth.MCPUser(context.Background())
	assert.ErrorIs(t, err, errNoMCPCaller)

	noDB := newEnvNoDB(t)
	_, err = noDB.auth.MCPUser(context.WithValue(context.Background(), mcpClaimsKey{},
		MCPClaims{Sub: uuid.MustParse(idptest.NewSub())}))
	var he *httpx.Error
	require.ErrorAs(t, err, &he)
	assert.Equal(t, httpx.CodeDatabase, he.Code)

	off := newEnv(t, withOwners(idptest.NewSub()))
	_, err = off.auth.MCPUser(context.WithValue(context.Background(), mcpClaimsKey{},
		MCPClaims{Sub: uuid.MustParse(idptest.NewSub())}))
	require.ErrorAs(t, err, &he)
	assert.Equal(t, httpx.CodeUnauthorized, he.Code)
}

// A flood of refused MCP requests writes about one log line a second, and
// none holds the token.
func TestMCPRefusalsDoNotFloodTheLog(t *testing.T) {
	buf := captureLogs(t)
	e := newEnvNoDB(t, withOwners(idptest.NewSub()))
	expired := e.idp.Token(idptest.TokenOptions{Aud: []string{testMCPResource}, Scope: "gray:read",
		Exp: e.clock.Now().Add(-time.Minute)})
	offList := e.idp.MCPToken(testMCPResource, idptest.NewSub(), "openid")
	for i := range 300 {
		header := []string{"Bearer " + expired, "Bearer not-a-token", "Bearer " + offList, "Basic x", ""}[i%5]
		res := e.serveMCP(mcpRequest(header))
		require.Nil(t, res.claims)
	}
	lines := buf.lines()
	assert.LessOrEqual(t, len(lines), 2, "one line per message: %v", lines)
	for _, l := range lines {
		assertNoSecrets(t, l, expired, offList)
	}
	e.clock.Advance(logInterval)
	buf.reset()
	for range 50 {
		e.serveMCP(mcpRequest("Bearer " + expired))
	}
	assert.Len(t, buf.lines(), 1)
}
