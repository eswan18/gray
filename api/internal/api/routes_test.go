package api_test

import (
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/api"
	"github.com/eswan18/gray/api/internal/auth"
	"github.com/eswan18/gray/api/internal/auth/idptest"
)

// row is a route as the table shows it.
type row struct {
	Method, Path string
	Access       api.Access
	Scope        string
	Op           string
}

// wantRoutes is every route the server answers, classified. A route added
// to the table and not here, or here and not in the table, fails
// TestTheRouteTableIsExactly; so does any change of a route's access or
// scope. The CLI plan is written from this table.
var wantRoutes = []row{
	{"GET", "/api/live", api.Public, "", "liveness: answer without the database"},
	{"GET", "/api/v1/config", api.Public, "", "public sign-in settings"},
	{"GET", "/oauth/login", api.SignIn, "", "auth: start a browser sign-in"},
	{"GET", "/oauth/callback", api.SignIn, "", "auth: finish a browser sign-in"},
	{"POST", "/api/v1/logout", api.SignOut, "", "auth: Logout"},
	{"POST", "/api/internal/session/renew", api.SessionRenewal, "", "auth: renew browser cookies"},
	{"GET", "/api/v1/me", api.User, "gray:read", "Me"},
	{"PATCH", "/api/v1/me", api.User, "gray:write", "UpdateMe"},
	{"GET", "/api/internal/home", api.User, "gray:read", "Home"},
	{"GET", "/api/internal/projects/{id}/home", api.User, "gray:read", "ProjectHome"},
	{"POST", "/api/internal/images", api.User, "gray:write", "UploadImage"},
	{"GET", "/api/internal/images/{id}", api.User, "gray:read", "GetImage"},
	{"POST", "/api/internal/errors", api.User, "gray:write", "report: an error the web app met"},
	{"GET", "/api/internal/access/mine", api.Applicant, "", "auth: OwnStanding"},
	{"POST", "/api/internal/access/mine", api.Applicant, "", "auth: RequestAccess"},
	{"GET", "/api/internal/access", api.Owner, "", "auth: ListAccess"},
	{"POST", "/api/internal/access/{id}/decision", api.Owner, "", "auth: DecideAccess"},
	{"GET", "/api/v1/projects", api.User, "gray:read", "ListProjects"},
	{"POST", "/api/v1/projects", api.User, "gray:write", "CreateProject"},
	{"GET", "/api/v1/projects/{id}", api.User, "gray:read", "GetProject"},
	{"PATCH", "/api/v1/projects/{id}", api.User, "gray:write", "UpdateProject"},
	{"DELETE", "/api/v1/projects/{id}", api.User, "gray:write", "DeleteProject"},
	{"GET", "/api/v1/projects/{id}/labels", api.User, "gray:read", "ListLabels"},
	{"POST", "/api/v1/projects/{id}/labels", api.User, "gray:write", "CreateLabel"},
	{"PATCH", "/api/v1/labels/{id}", api.User, "gray:write", "UpdateLabel"},
	{"DELETE", "/api/v1/labels/{id}", api.User, "gray:write", "DeleteLabel"},
	{"GET", "/api/v1/tasks", api.User, "gray:read", "ListTasks"},
	{"POST", "/api/v1/tasks", api.User, "gray:write", "CreateTask"},
	{"GET", "/api/v1/tasks/{ref}", api.User, "gray:read", "GetTask"},
	{"PATCH", "/api/v1/tasks/{ref}", api.User, "gray:write", "UpdateTask"},
	{"DELETE", "/api/v1/tasks/{ref}", api.User, "gray:write", "DeleteTask"},
	{"POST", "/api/v1/tasks/{ref}/complete", api.User, "gray:write", "CompleteTask"},
	{"POST", "/api/v1/tasks/{ref}/reopen", api.User, "gray:write", "ReopenTask"},
	{"POST", "/api/v1/tasks/{ref}/skip", api.User, "gray:write", "SkipTask"},
	{"POST", "/api/v1/tasks/{ref}/move", api.User, "gray:write", "MoveTask"},
	{"PUT", "/api/v1/tasks/{ref}/labels", api.User, "gray:write", "SetTaskLabels"},
	{"GET", "/api/v1/tasks/{ref}/events", api.User, "gray:read", "ListTaskEvents"},
	{"GET", "/api/v1/tasks/{ref}/record", api.User, "gray:read", "TaskRecord"},
	{"GET", "/api/v1/tasks/{ref}/comments", api.User, "gray:read", "ListComments"},
	{"POST", "/api/v1/tasks/{ref}/comments", api.User, "gray:write", "CreateComment"},
	{"PATCH", "/api/v1/comments/{id}", api.User, "gray:write", "UpdateComment"},
	{"DELETE", "/api/v1/comments/{id}", api.User, "gray:write", "DeleteComment"},
	{"POST", "/api/v1/feedback", api.User, "gray:write", "report: send feedback"},
	{"GET", "/api/v1/filters", api.User, "gray:read", "ListFilters"},
	{"POST", "/api/v1/filters", api.User, "gray:write", "CreateFilter"},
	{"POST", "/api/v1/filters/validate", api.User, "gray:write", "ValidateFilter"},
	{"GET", "/api/v1/filters/{id}", api.User, "gray:read", "GetFilter"},
	{"PATCH", "/api/v1/filters/{id}", api.User, "gray:write", "UpdateFilter"},
	{"DELETE", "/api/v1/filters/{id}", api.User, "gray:write", "DeleteFilter"},
	{"POST", "/mcp", api.MCP, "", "MCP: the tools of internal/mcp"},
	{"GET", "/.well-known/oauth-protected-resource/mcp", api.Public, "", "MCP: protected-resource metadata"},
}

// The public routes, named one by one: anything else needs a caller, or is
// sign-in or sign-out.
var publicRoutes = []string{"GET /api/live", "GET /api/v1/config",
	"GET /.well-known/oauth-protected-resource/mcp"}

func rowsOf(routes []api.Route) []row {
	var out []row
	for _, r := range routes {
		out = append(out, row{r.Method, r.Path, r.Access, r.Scope, r.Op})
	}
	return out
}

func TestTheRouteTableIsExactly(t *testing.T) {
	assert.Equal(t, wantRoutes, rowsOf(api.Routes()))

	var public []string
	for _, r := range api.Routes() {
		assert.NotEqual(t, "unknown", r.Access.String(), "%s %s has no access", r.Method, r.Path)
		switch r.Access {
		case api.Public:
			public = append(public, r.Method+" "+r.Path)
			assert.Equal(t, http.MethodGet, r.Method, "a public route changes nothing")
			assert.Empty(t, r.Scope)
		case api.User:
			// auth.Middleware decides the scope by method; the table must
			// say what it decides.
			want := api.ScopeWrite
			if r.Method == http.MethodGet {
				want = api.ScopeRead
			}
			assert.Equal(t, want, r.Scope, "%s %s", r.Method, r.Path)
			assert.True(t, strings.HasPrefix(r.Path, "/api/v1/") || strings.HasPrefix(r.Path, "/api/internal/"), r.Path)
		case api.SignIn:
			assert.True(t, strings.HasPrefix(r.Path, "/oauth/"), r.Path)
		case api.SignOut:
			assert.Equal(t, "POST /api/v1/logout", r.Method+" "+r.Path)
		case api.SessionRenewal:
			assert.Equal(t, "POST /api/internal/session/renew", r.Method+" "+r.Path)
			assert.Empty(t, r.Scope)
		case api.Applicant, api.Owner:
			// Browser sessions only: no bearer token passes, so no scope
			// is needed.
			assert.True(t, strings.HasPrefix(r.Path, "/api/internal/access"), r.Path)
			assert.Empty(t, r.Scope)
		case api.MCP:
			// Its tools check their own scopes, where they run.
			assert.Equal(t, "POST /mcp", r.Method+" "+r.Path)
			assert.Empty(t, r.Scope)
		}
	}
	assert.Equal(t, publicRoutes, public)

	// The web app's own routes, under /api/internal, only read: its writes
	// go through the public API. The exceptions are the web app's alone:
	// its image uploads, error reports and access, which no other client
	// asks for or decides.
	writes := []string{"POST /api/internal/images", "POST /api/internal/errors", "POST /api/internal/access/mine",
		"POST /api/internal/access/{id}/decision"}
	for _, r := range api.Routes() {
		if strings.HasPrefix(r.Path, "/api/internal/") && r.Access != api.SessionRenewal {
			if !slices.Contains(writes, r.Method+" "+r.Path) {
				assert.Equal(t, http.MethodGet, r.Method, r.Path)
			}
			if !strings.HasPrefix(r.Path, "/api/internal/access") {
				assert.Equal(t, api.User, r.Access, r.Path)
			}
		}
	}

	// Routes returns a copy.
	routes := api.Routes()
	routes[0].Path = "/changed"
	assert.Equal(t, "/api/live", api.Routes()[0].Path)
}

// concrete is a path for pattern, with {id} a UUID and {ref} a task
// reference, neither naming anything.
func concrete(pattern string) string {
	p := strings.ReplaceAll(pattern, "{id}", uuid.NewString())
	return strings.ReplaceAll(p, "{ref}", "0123abcd")
}

// Every route refuses what its access says it must, before its handler
// runs:
//
//   - a User route answers 401 to a request with no credentials, and to a
//     bad bearer token;
//   - a User route that changes anything refuses a browser session that does
//     not show it came from the app (no Origin or Sec-Fetch-Site, another
//     site's, or not JSON);
//   - a User route refuses a bearer token without its scope: gray:read
//     alone on every write, gray:write alone on every read;
//   - an Applicant route answers 401 to a request with no session, and to
//     any bearer token, good or bad; a write refuses a cross-site request;
//   - an Owner route answers 401 to a request with no credentials, 403 to
//     any bearer token and to a session that is not an owner's; a write
//     refuses a cross-site request;
//   - the public routes need nothing, and the sign-in routes ignore every
//     credential (they are outside sign-in), and sign-out needs no caller
//     but is behind the cross-site check.
func TestEveryRouteRefusesWhatItMust(t *testing.T) {
	e := newEnv(t)
	browser := e.sessionClient()
	reader := e.bearerClient("gray:read")
	writer := e.bearerClient("gray:write")
	junk := &client{e: e, kind: bearer, token: "not-a-token"}
	names := auth.CookieNames(e.cfg)

	for _, route := range api.Routes() {
		t.Run(route.Method+" "+route.Path, func(t *testing.T) {
			path := concrete(route.Path)
			switch route.Access {
			case api.User:
				e.anon().do(route.Method, path, nil).
					requireError(t, http.StatusUnauthorized, "UNAUTHORIZED", "Sign-in required")
				resp := junk.do(route.Method, path, nil)
				resp.requireError(t, http.StatusUnauthorized, "UNAUTHORIZED")
				assert.NotEmpty(t, resp.Header.Get("WWW-Authenticate"))

				if route.Method != http.MethodGet {
					for name, edit := range map[string]func(*http.Request){
						"no Origin or Sec-Fetch-Site": func(r *http.Request) { r.Header.Del("Origin") },
						"another site's Origin":       func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") },
						"a cross-site Sec-Fetch-Site": func(r *http.Request) {
							r.Header.Del("Origin")
							r.Header.Set("Sec-Fetch-Site", "cross-site")
						},
						"a form's Content-Type": func(r *http.Request) {
							r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
						},
					} {
						req := browser.newRequest(route.Method, path, `{}`)
						edit(req)
						e.serve(req).requireError(t, http.StatusForbidden, "UNAUTHORIZED", "Cross-site request refused")
						_ = name
					}
					resp := reader.do(route.Method, path, `{}`)
					resp.requireError(t, http.StatusForbidden, "UNAUTHORIZED", "This token does not grant gray:write")
					assert.Contains(t, resp.Header.Get("WWW-Authenticate"), `insufficient_scope`)
				} else {
					writer.do(route.Method, path, nil).
						requireError(t, http.StatusForbidden, "UNAUTHORIZED", "This token does not grant gray:read")
					// HEAD is a read too.
					writer.do(http.MethodHead, path, nil).requireError(t, http.StatusForbidden, "UNAUTHORIZED")
				}

			case api.Applicant, api.Owner:
				e.anon().do(route.Method, path, nil).
					requireError(t, http.StatusUnauthorized, "UNAUTHORIZED", "Sign-in required")
				junk.do(route.Method, path, `{}`).requireError(t, http.StatusUnauthorized, "UNAUTHORIZED")
				for _, c := range []*client{reader, writer} {
					if route.Access == api.Applicant {
						c.do(route.Method, path, `{}`).requireError(t, http.StatusUnauthorized, "UNAUTHORIZED")
					} else {
						// A bearer token of the right scope is still no owner's.
						c.do(route.Method, path, `{}`).requireError(t, http.StatusForbidden, "UNAUTHORIZED")
					}
				}
				if route.Access == api.Owner {
					// No owners: nobody is one.
					browser.do(route.Method, path, map[string]any{"decision": "approve"}).
						requireError(t, http.StatusForbidden, "UNAUTHORIZED")
				}
				if route.Method != http.MethodGet {
					req := browser.newRequest(route.Method, path, `{}`)
					req.Header.Del("Origin")
					e.serve(req).requireError(t, http.StatusForbidden, "UNAUTHORIZED", "Cross-site request refused")
				}

			case api.Public:
				for _, c := range []*client{e.anon(), junk, browser} {
					resp := c.do(route.Method, path, nil)
					assert.Equal(t, http.StatusOK, resp.Code, "%s", resp.Body)
				}

			case api.SignIn:
				// Outside sign-in: neither a bad bearer token nor a session
				// stops a sign-in from starting, or a callback from being
				// judged on its own cookies.
				for _, c := range []*client{e.anon(), junk, reader, browser} {
					resp := c.do(route.Method, path, nil)
					assert.Equal(t, http.StatusTemporaryRedirect, resp.Code, "%s", resp.Body)
				}

			case api.SessionRenewal:
				for _, c := range []*client{e.anon(), reader, junk} {
					c.do(route.Method, path, nil).requireError(t, http.StatusUnauthorized, "UNAUTHORIZED")
				}
				req := browser.newRequest(route.Method, path, nil)
				req.Header.Del("Origin")
				e.serve(req).requireError(t, http.StatusForbidden, "UNAUTHORIZED", "Cross-site request refused")
				req.Header.Set("Authorization", "Bearer ignored")
				resp := e.serve(req)
				resp.requireError(t, http.StatusUnauthorized, "UNAUTHORIZED")
				assert.Empty(t, resp.rec.Result().Cookies())

			case api.SignOut:
				for _, c := range []*client{e.anon(), junk, browser} {
					resp := c.do(route.Method, path, nil)
					require.Equal(t, http.StatusNoContent, resp.Code, "%s", resp.Body)
					cleared := map[string]bool{}
					for _, ck := range resp.rec.Result().Cookies() {
						if ck.MaxAge < 0 {
							cleared[ck.Name] = true
						}
					}
					assert.True(t, cleared[names.Token] && cleared[names.RefreshToken] && cleared[names.Account],
						"the session's cookies are expired")
				}
				req := browser.newRequest(route.Method, path, nil)
				req.Header.Del("Origin")
				resp := e.serve(req)
				resp.requireError(t, http.StatusForbidden, "UNAUTHORIZED", "Cross-site request refused")
				assert.Empty(t, resp.rec.Result().Cookies(), "a refused sign-out clears nothing")

			case api.MCP:
				// Its own sign-in, which reads no cookie: nothing but a
				// token for the MCP server's resource gets past it, and a
				// request no page on another site could send.
				challenge := `Bearer resource_metadata="` + appBase + `/.well-known/oauth-protected-resource/mcp", ` +
					`scope="gray:read gray:write"`
				for _, req := range []*http.Request{mcpRequest("", listTools), browser.newRequest(route.Method, path, listTools)} {
					resp := e.serve(req)
					resp.requireError(t, http.StatusUnauthorized, "UNAUTHORIZED", "Token not accepted")
					assert.Equal(t, challenge, resp.Header.Get("WWW-Authenticate"))
				}
				for _, token := range []string{"not-a-token", reader.token, writer.token, browser.token} {
					resp := e.serve(mcpRequest(token, listTools))
					resp.requireError(t, http.StatusUnauthorized, "UNAUTHORIZED", "Token not accepted")
					assert.True(t, strings.HasPrefix(resp.Header.Get("WWW-Authenticate"), `Bearer error="invalid_token"`))
				}
				good := e.idp.MCPToken(mcpResource, idptest.NewSub(), "gray:read gray:write")
				form := mcpRequest(good, listTools)
				form.Header.Set("Content-Type", "text/plain")
				e.serve(form).requireError(t, http.StatusForbidden, "UNAUTHORIZED", "Cross-site request refused")
				null := mcpRequest(good, listTools)
				null.Header.Set("Origin", "null")
				e.serve(null).requireError(t, http.StatusForbidden, "UNAUTHORIZED")

			default:
				t.Fatalf("route %s %s is not classified", route.Method, route.Path)
			}
		})
	}
}

// unknownPaths name no route. TestServerPathsNeverFallThrough sends them to
// a server that serves the web app too.
var unknownPaths = []string{
	"/", "/favicon.ico", "/api", "/api/", "/api/v1", "/api/v1/", "/api/v1/nope", "/api/v2/tasks",
	"/api/v1/tasks/abc/def", "/api/v1/tasks/", "/api/v1/projects/x/labels/y", "/oauth", "/oauth/nope",
	"/api/v1/me/", "/api/healthz", "/API/v1/me",
	"/api/v1//me", "/api/v1/./me", "/api/v1/tasks/../me", "//api/v1/me", "/api/v1/projects/../../health",
}

// malformedIDPaths name a route's path with an id that is not one.
func malformedIDPaths() []string {
	return []string{
		"/api/v1/projects/not-a-uuid", "/api/v1/projects/0123", "/api/v1/projects/{" + uuid.NewString() + "}",
		"/api/v1/projects/" + strings.ReplaceAll(uuid.NewString(), "-", ""),
		"/api/v1/projects/urn:uuid:" + uuid.NewString(), "/api/v1/filters/x", "/api/v1/projects/x/labels",
	}
}

// A path no route has is NOT_FOUND, as the envelope, whoever asks; a path
// that names something with a malformed id is NOT_FOUND too. This server
// has no WebDist, so it serves no web app, and / is NOT_FOUND like any
// other path no route has (webapp_test.go covers a server with the app).
func TestUnknownPathsAreNotFound(t *testing.T) {
	e := newEnv(t)
	user := e.user()
	for _, path := range unknownPaths {
		for _, c := range []*client{e.anon(), user} {
			c.do(http.MethodGet, path, nil).requireError(t, http.StatusNotFound, "NOT_FOUND", "Not found")
		}
	}
	for _, path := range malformedIDPaths() {
		user.do(http.MethodGet, path, nil).requireError(t, http.StatusNotFound, "NOT_FOUND")
	}
	for _, path := range []string{"/api/v1/labels/x", "/api/v1/comments/x"} {
		user.do(http.MethodPatch, path, `{}`).requireError(t, http.StatusNotFound, "NOT_FOUND")
		user.do(http.MethodDelete, path, nil).requireError(t, http.StatusNotFound, "NOT_FOUND")
	}
}

// A known path called with another method is 405 with Allow, as the
// envelope with code VALIDATION_ERROR, whoever asks and before sign-in.
func TestWrongMethodsAre405(t *testing.T) {
	e := newEnv(t)
	allowed := map[string][]string{}
	matcher := http.NewServeMux()
	for _, r := range api.Routes() {
		allowed[r.Path] = append(allowed[r.Path], r.Method)
		if r.Method == http.MethodGet {
			allowed[r.Path] = append(allowed[r.Path], http.MethodHead)
		}
		matcher.Handle(r.Method+" "+r.Path, http.NotFoundHandler())
	}
	checked := 0
	for pattern, methods := range allowed {
		path := concrete(pattern)
		for _, method := range []string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS", "TRACE"} {
			if slices.Contains(methods, method) {
				continue
			}
			// A method another route answers on this path (GET on
			// /filters/validate is GET /filters/{id}) is not a 405.
			probe, err := http.NewRequest(method, appBase+path, nil)
			require.NoError(t, err)
			if _, p := matcher.Handler(probe); p != "" {
				continue
			}
			for _, c := range []*client{e.anon(), e.user()} {
				resp := c.do(method, path, nil)
				if method == http.MethodHead {
					assert.Equal(t, http.StatusMethodNotAllowed, resp.Code, "HEAD %s", path)
					continue
				}
				resp.requireError(t, http.StatusMethodNotAllowed, "VALIDATION_ERROR", "Method not allowed")
				got := strings.Split(resp.Header.Get("Allow"), ", ")
				want := slices.Clone(methods)
				sort.Strings(got)
				sort.Strings(want)
				assert.Equal(t, want, got, "%s %s", method, path)
				checked++
			}
		}
	}
	assert.Greater(t, checked, 100)
}

// The CLI's sign-in settings, and nothing else, to anyone.
func TestPublicConfig(t *testing.T) {
	e := newEnv(t)
	resp := e.anon().do(http.MethodGet, "/api/v1/config", nil)
	require.Equal(t, http.StatusOK, resp.Code)
	assert.JSONEq(t, `{"environment":"test","idp_public_url":"https://identity.test",
		"cli_client_id":"gray-cli","api_resource_url":"https://gray.test/api","feedback":false}`, string(resp.Body))
	for _, secret := range []string{e.cfg.IDPClientSecret, e.cfg.IDPClientID, e.tdb.AppURL} {
		assert.NotContains(t, string(resp.Body), secret)
	}
	e.anon().do(http.MethodGet, "/api/v1/config?x=1", nil).requireError(t, http.StatusBadRequest, "VALIDATION_ERROR")
}

// GET /api/live answers without credentials, and takes any query string,
// such as an uptime checker's cache-buster.
func TestLive(t *testing.T) {
	e := newEnv(t)
	for _, target := range []string{"/api/live", "/api/live?_=1700000000", "/api/live?a=1&a=2&b", "/api/live?%zz"} {
		resp := e.anon().do(http.MethodGet, target, nil)
		require.Equal(t, http.StatusOK, resp.Code, "%s: %s", target, resp.Body)
		assert.JSONEq(t, `{"status":"ok"}`, string(resp.Body))
		assert.Equal(t, "no-store", resp.Header.Get("Cache-Control"))
	}
	// Every other route keeps the strict rule.
	e.anon().do(http.MethodGet, "/api/v1/config?_=1", nil).requireError(t, http.StatusBadRequest, "VALIDATION_ERROR")
}

// The sign-in routes are outside sign-in: a request that would be refused
// on /api/v1, such as one with a bad bearer token or an expired session,
// still starts a sign-in.
func TestSignInIsOutsideTheAuthMiddleware(t *testing.T) {
	e := newEnv(t)
	req := e.anon().newRequest(http.MethodGet, "/oauth/login?"+url.Values{"returnUrl": {"/x"}}.Encode(), nil)
	req.Header.Set("Authorization", "Bearer junk")
	resp := e.serve(req)
	require.Equal(t, http.StatusTemporaryRedirect, resp.Code, "%s", resp.Body)
	assert.True(t, strings.HasPrefix(resp.Header.Get("Location"), e.idp.Issuer+"/oauth/authorize?"))
}
