package api_test

import (
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/api"
	"github.com/eswan18/gray/api/internal/auth"
	"github.com/eswan18/gray/api/internal/ops"
	"github.com/eswan18/gray/api/internal/testdb"
)

// The account tag through the whole server (instant-open design 3.3): the
// page carries the tag of a good account cookie, and every response to a
// cookie caller names its account in Gray-Account.

// metaWith is the page's account element holding tag.
func metaWith(tag string) string {
	return `<meta name="gray-account" content="` + tag + `" />`
}

// accountOf is the Gray-Account of resp, requiring there to be one.
func accountOf(t *testing.T, resp *response) string {
	t.Helper()
	values := resp.Header.Values(auth.AccountHeader)
	require.Len(t, values, 1, "%s: %v", auth.AccountHeader, values)
	return values[0]
}

// A browser signed in through the callback opens the page with its
// account's tag in it, the tag every response to it names; a browser
// signed out opens it empty. The tag says nothing of who.
func TestThePageNamesTheSignedInAccount(t *testing.T) {
	e, _ := newAppEnv(t, api.WriteDist(t))
	c := e.signIn(t, unique("Page"), "Europe/Paris")
	me := c.me(t)
	tag := accountOf(t, c.do(http.MethodGet, path("me"), nil))
	require.Regexp(t, `^[A-Za-z0-9_-]{22}$`, tag)

	for _, target := range []string{"/", "/task/0123abcd", "/search"} {
		page := c.do(http.MethodGet, target, nil)
		require.Equal(t, http.StatusOK, page.Code, target)
		want := strings.Replace(api.DistIndex, api.AccountMeta, metaWith(tag), 1)
		assert.Equal(t, want, string(page.Body), target)
		assert.Equal(t, strconv.Itoa(len(want)), page.Header.Get("Content-Length"), target)
		assert.Equal(t, "no-store", page.Header.Get("Cache-Control"), target)
		assert.Equal(t, api.AppPolicy(), page.Header.Get("Content-Security-Policy"), target)

		head := c.do(http.MethodHead, target, nil)
		require.Equal(t, http.StatusOK, head.Code, target)
		assert.Empty(t, head.Body, target)
		assert.Equal(t, strconv.Itoa(len(want)), head.Header.Get("Content-Length"), target)
	}

	// Signed out, or with only a token cookie, as a session from before
	// the account cookie: the empty element, the page as built.
	for name, other := range map[string]*client{
		"signed out":        e.anon(),
		"no account cookie": {e: e, kind: session, sub: c.sub, token: c.token},
		"another's session": e.sessionClient(),
		"a forged account":  {e: e, kind: session, sub: c.sub, token: c.token, account: tag + ".x"},
	} {
		page := other.do(http.MethodGet, "/", nil)
		assert.Equal(t, api.DistIndex, string(page.Body), name)
		assert.Equal(t, strconv.Itoa(len(api.DistIndex)), page.Header.Get("Content-Length"), name)
	}

	// The tag and the cookie say nothing of the Gray user or identity's.
	for _, who := range []string{c.sub, me.ID.String()} {
		for _, form := range []string{who, strings.ReplaceAll(who, "-", ""), strings.ToUpper(who)} {
			assert.NotContains(t, tag, form)
			assert.NotContains(t, c.account, form)
		}
		assert.NotContains(t, who, tag)
	}
	assert.NotEqual(t, me.ID.String(), tag)
	assert.NotEqual(t, c.sub, tag)

	// Another person's tag is another.
	d := e.signIn(t, unique("Other"), "UTC")
	assert.NotEqual(t, tag, accountOf(t, d.do(http.MethodGet, path("me"), nil)))
}

// Every response to a cookie caller names its account, an error the route
// answers included; a bearer caller's, an MCP client's and an anonymous
// one's never do (checkInvariants holds every response of every test to
// the second half).
func TestGrayAccountOnACookieCallersResponses(t *testing.T) {
	e := newEnv(t)
	browser := e.sessionClient()
	tag := accountOf(t, browser.do(http.MethodGet, path("me"), nil))

	missing := browser.do(http.MethodGet, path("tasks", uuid.NewString()), nil)
	missing.requireError(t, http.StatusNotFound, "NOT_FOUND")
	assert.Equal(t, tag, accountOf(t, missing), "a 404")
	invalid := browser.do(http.MethodGet, path("me")+"?nope=1", nil)
	invalid.requireError(t, http.StatusBadRequest, "VALIDATION_ERROR")
	assert.Equal(t, tag, accountOf(t, invalid), "a 400")
	write := browser.do(http.MethodPost, path("projects"), map[string]any{"name": unique("Tagged")})
	require.Equal(t, http.StatusOK, write.Code, "%s", write.Body)
	assert.Equal(t, tag, accountOf(t, write), "a write")

	// The same person through the CLI and MCP: never.
	cli := browser.as(bearer, "gray:read gray:write")
	for _, resp := range []*response{
		cli.do(http.MethodGet, path("me"), nil),
		cli.do(http.MethodGet, path("tasks", uuid.NewString()), nil),
	} {
		assert.Empty(t, resp.Header.Values(auth.AccountHeader))
	}
	mcp := mcpRequest(e.idp.MCPToken(mcpResource, browser.sub, "gray:read gray:write"), listTools)
	mcp.AddCookie(&http.Cookie{Name: auth.CookieNames(e.cfg).Token, Value: browser.token})
	resp := e.serve(mcp)
	require.Equal(t, http.StatusOK, resp.Code, "%s", resp.Body)
	assert.Empty(t, resp.Header.Values(auth.AccountHeader))

	// No caller: a 401, though the request carries a cookie.
	stale := &client{e: e, kind: session, sub: browser.sub, token: "not-a-token"}
	unauth := stale.do(http.MethodGet, path("me"), nil)
	unauth.requireError(t, http.StatusUnauthorized, "UNAUTHORIZED")
	assert.Empty(t, unauth.Header.Values(auth.AccountHeader))
}

// The page names the account while the database sleeps: a cold server,
// its pool empty and its user cache too, answers the page with the tag at
// once, and opens no connection for it. Its API, the control, cannot
// answer without the database.
func TestThePageNamesTheAccountWithoutTheDatabase(t *testing.T) {
	e, _ := newAppEnv(t, api.WriteDist(t))
	c := e.signIn(t, unique("Cold"), "UTC")
	tag := accountOf(t, c.do(http.MethodGet, path("me"), nil))

	pool, proxy := coldPool(t, e, 1)
	h := api.Handler(ops.New(pool), auth.New(e.cfg, pool, nil), pool, e.cfg)
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		page := serveWith(t, h, c.newRequest(method, "/", nil))
		require.Equal(t, http.StatusOK, page.Code, method)
		want := strings.Replace(api.DistIndex, api.AccountMeta, metaWith(tag), 1)
		if method == http.MethodGet {
			assert.Equal(t, want, string(page.Body))
		}
		assert.Equal(t, strconv.Itoa(len(want)), page.Header.Get("Content-Length"), method)
	}
	assert.Equal(t, testdb.ProxyStats{}, proxy.Stats(), "the page touched the database")

	// The control: the API's first request is the database's, and with it
	// asleep, not answered in time.
	serveWith(t, h, c.newRequest(http.MethodGet, path("me"), nil)).requireError(t, http.StatusServiceUnavailable, "TIMEOUT")
	assert.Positive(t, proxy.Stats().Accepted, "the control reached no database")
}
