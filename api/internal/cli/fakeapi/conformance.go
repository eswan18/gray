package fakeapi

import (
	"net/http"
	"strings"

	"github.com/eswan18/gray/api/wire"
)

// TokenPlaceholder stands in a Probe's Authorization header for a bearer
// token good at the server under test; Header replaces it.
const TokenPlaceholder = "{token}"

// A Probe is a request and the Gray server's answer to it, from the
// server's code (Source). The fake's own test sends each to the fake, and
// clitest's drift test to the real handler, so the fake is never more
// lenient than the server, nor stricter, where these requests reach.
type Probe struct {
	Name                 string
	Method, Target, Body string
	// Header is sent as it is, but for TokenPlaceholder in a value.
	Header http.Header
	// Status, Code, Message and Fields are the answer; Code is "" for a
	// success.
	Status        int
	Code, Message string
	Fields        map[string][]string
	// Headers are answer headers to compare, "" meaning absent.
	Headers map[string]string
	// Reply is what the fake is given to answer a request the server
	// accepts; nil for one it refuses.
	Reply *Reply
	// Source is where the server decides the answer.
	Source string
}

// HeaderWith is p.Header with TokenPlaceholder replaced by token.
func (p Probe) HeaderWith(token string) http.Header {
	out := http.Header{}
	for k, vs := range p.Header {
		for _, v := range vs {
			out[k] = append(out[k], strings.ReplaceAll(v, TokenPlaceholder, token))
		}
	}
	return out
}

// Probes returns the conformance table.
func Probes() []Probe {
	bearer := "Bearer " + TokenPlaceholder
	auth := func(extra ...string) http.Header {
		h := http.Header{"Authorization": {bearer}}
		for i := 0; i+1 < len(extra); i += 2 {
			h.Add(extra[i], extra[i+1])
		}
		return h
	}
	const params = "Invalid request parameters"
	reply := func(r Reply) *Reply { return &r }
	return []Probe{
		{Name: "a wrong method on /me", Method: "PUT", Target: "/api/v1/me", Body: `{}`,
			Header: auth("Content-Type", "application/json"),
			Status: 405, Code: "VALIDATION_ERROR", Message: "Method not allowed",
			Headers: map[string]string{"Allow": "GET, HEAD, PATCH"},
			Source:  "internal/api/routes.go router.ServeHTTP; internal/httpx/errors.go MethodNotAllowed"},
		{Name: "a wrong method on a task", Method: "POST", Target: "/api/v1/tasks/a3f9", Body: `{}`,
			Header: auth("Content-Type", "application/json"),
			Status: 405, Code: "VALIDATION_ERROR", Message: "Method not allowed",
			Headers: map[string]string{"Allow": "GET, HEAD, PATCH, DELETE"},
			Source:  "internal/api/routes.go router.handle (a GET route also answers HEAD)"},
		{Name: "an unknown path", Method: "GET", Target: "/api/v1/nowhere", Header: auth(),
			Status: 404, Code: "NOT_FOUND", Message: "Not found",
			Source: "internal/api/routes.go router.ServeHTTP"},
		{Name: "no Authorization", Method: "GET", Target: "/api/v1/me",
			Status: 401, Code: "UNAUTHORIZED", Message: "Sign-in required",
			Headers: map[string]string{"WWW-Authenticate": ""},
			Source:  "internal/auth/caller.go Require (no challenge without an Authorization header)"},
		{Name: "another scheme", Method: "GET", Target: "/api/v1/me",
			Header: http.Header{"Authorization": {"Basic dXNlcjpwYXNz"}},
			Status: 401, Code: "UNAUTHORIZED", Message: "Token not accepted",
			Headers: map[string]string{"WWW-Authenticate": "Bearer"},
			Source:  "internal/auth/bearer.go serveBearer (not presented) and refuseToken"},
		{Name: "a malformed bearer token", Method: "GET", Target: "/api/v1/me",
			Header: http.Header{"Authorization": {"Bearer a b"}},
			Status: 401, Code: "UNAUTHORIZED", Message: "Token not accepted",
			Headers: map[string]string{"WWW-Authenticate": `Bearer error="invalid_token"`},
			Source:  "internal/auth/bearer.go bearerToken and serveBearer"},
		{Name: "two Authorization headers", Method: "GET", Target: "/api/v1/me",
			Header: http.Header{"Authorization": {bearer, bearer}},
			Status: 401, Code: "UNAUTHORIZED", Message: "Token not accepted",
			Headers: map[string]string{"WWW-Authenticate": `Bearer error="invalid_token"`},
			Source:  "internal/auth/bearer.go bearerToken (len(values) != 1)"},
		{Name: "a write with no Authorization", Method: "POST", Target: "/api/v1/projects", Body: `{"name":"x"}`,
			Header: http.Header{"Content-Type": {"application/json"}},
			Status: 403, Code: "UNAUTHORIZED", Message: "Cross-site request refused",
			Source: "internal/httpx/crosssite.go sameOriginRequest (no Origin or Sec-Fetch-Site)"},
		{Name: "a write without Content-Type", Method: "POST", Target: "/api/v1/projects", Body: `{"name":"x"}`,
			Header: auth("Content-Type", "text/plain"),
			Status: 403, Code: "UNAUTHORIZED", Message: "Cross-site request refused",
			Source: "internal/httpx/crosssite.go sameOriginRequest"},
		{Name: "where over 2,000 bytes", Method: "GET", Target: "/api/v1/tasks?where=" + strings.Repeat("x", 2001), Header: auth(),
			Status: 400, Code: "VALIDATION_ERROR", Message: params,
			Fields: map[string][]string{"where": {"where must be at most 2000 bytes"}},
			Source: "internal/api/tasks.go listTasks (maxWhereBytes)"},
		{Name: "limit and offset not whole numbers", Method: "GET", Target: "/api/v1/tasks?limit=x&offset=", Header: auth(),
			Status: 400, Code: "VALIDATION_ERROR", Message: params,
			Fields: map[string][]string{"limit": {"limit must be a whole number"}, "offset": {"offset must be a whole number"}},
			Source: "internal/api/params.go listParams"},
		{Name: "malformed filter_id and project_id", Method: "GET", Target: "/api/v1/tasks?filter_id=nope&project_id=", Header: auth(),
			Status: 400, Code: "VALIDATION_ERROR", Message: params,
			Fields: map[string][]string{"filter_id": {"filter_id must be a UUID"}, "project_id": {"project_id must be a UUID"}},
			Source: "internal/api/params.go queryID"},
		{Name: "an unknown and a repeated parameter", Method: "GET", Target: "/api/v1/projects?colour=red&sort=name&sort=name", Header: auth(),
			Status: 400, Code: "VALIDATION_ERROR", Message: params,
			Fields: map[string][]string{"colour": {"not a parameter of this request"}, "sort": {"sort was given more than once"}},
			Source: "internal/api/params.go query"},
		{Name: "an over-long parameter name", Method: "GET", Target: "/api/v1/projects?" + strings.Repeat("n", 65) + "=1", Header: auth(),
			Status: 400, Code: "VALIDATION_ERROR", Message: params,
			Fields: map[string][]string{"query": {"not a parameter of this request"}},
			Source: "internal/api/params.go query (maxParamName)"},
		{Name: "a query string that does not parse", Method: "GET", Target: "/api/v1/tasks?where=%zz", Header: auth(),
			Status: 400, Code: "VALIDATION_ERROR", Message: params,
			Fields: map[string][]string{"query": {"the query string is not valid"}},
			Source: "internal/api/params.go query"},
		{Name: "a token sent to /config", Method: "GET", Target: "/api/v1/config", Header: auth(),
			Status: 200, Reply: reply(OK(wire.PublicConfig{Environment: "test"})),
			Source: "internal/api/routes.go (Public: behind no sign-in) and internal/api/me.go publicConfig"},
		{Name: "empty where, sort and order", Method: "GET", Target: "/api/v1/tasks?where=&sort=&order=", Header: auth(),
			Status: 200, Reply: reply(OK([]wire.Task{})),
			Source: "internal/api/tasks.go listTasks; internal/ops/ops.go ListParams.page; internal/ops/tasks.go ListTasks"},
		{Name: "a negative limit", Method: "GET", Target: "/api/v1/projects?limit=-1", Header: auth(),
			Status: 400, Code: "VALIDATION_ERROR", Message: "Invalid request",
			Fields: map[string][]string{"limit": {"limit must not be negative"}},
			Source: "internal/ops/ops.go ListParams.page"},
		{Name: "a limit over 1,000", Method: "GET", Target: "/api/v1/projects?limit=1000000", Header: auth(),
			Status: 400, Code: "VALIDATION_ERROR", Message: "Invalid request",
			Fields: map[string][]string{"limit": {"limit must be at most 1000"}},
			Source: "internal/ops/ops.go ListParams.page (MaxLimit)"},
		{Name: "a negative offset", Method: "GET", Target: "/api/v1/tasks?offset=-1", Header: auth(),
			Status: 400, Code: "VALIDATION_ERROR", Message: "Invalid request",
			Fields: map[string][]string{"offset": {"offset must not be negative"}},
			Source: "internal/ops/ops.go ListParams.page; internal/ops/tasks.go listPage"},
		{Name: "an unknown order", Method: "GET", Target: "/api/v1/projects?order=sideways", Header: auth(),
			Status: 400, Code: "VALIDATION_ERROR", Message: "Invalid request",
			Fields: map[string][]string{"order": {"order must be asc or desc"}},
			Source: "internal/ops/ops.go ListParams.page"},
		{Name: "an unknown sort key", Method: "GET", Target: "/api/v1/projects?sort=bogus", Header: auth(),
			Status: 400, Code: "VALIDATION_ERROR", Message: "Unknown sort key",
			Fields: map[string][]string{"sort": {"sort must be one of created_at, name, updated_at"}},
			Source: "internal/store/projects.go (sorts); internal/store/store.go checkSort; internal/ops/errors.go"},
		{Name: "an unknown sort key and a bad limit, on projects", Method: "GET", Target: "/api/v1/projects?sort=bogus&limit=-1",
			Header: auth(), Status: 400, Code: "VALIDATION_ERROR", Message: "Invalid request",
			Fields: map[string][]string{"limit": {"limit must not be negative"}},
			Source: "internal/ops/projects.go (the page is checked before the store sees the sort key)"},
		{Name: "an unknown sort key on tasks", Method: "GET", Target: "/api/v1/tasks?sort=bogus", Header: auth(),
			Status: 400, Code: "VALIDATION_ERROR", Message: "Unknown sort key",
			Fields: map[string][]string{"sort": {"sort must be one of completed_at, created_at, due_date, priority, title, updated_at"}},
			Source: "internal/store/tasks.go taskSortKeys; internal/ops/tasks.go listPage"},
		{Name: "an unknown sort key and order on tasks", Method: "GET", Target: "/api/v1/tasks?sort=bogus&order=sideways",
			Header: auth(), Status: 400, Code: "VALIDATION_ERROR", Message: "Invalid request",
			Fields: map[string][]string{
				"sort":  {"sort must be one of completed_at, created_at, due_date, priority, title, updated_at"},
				"order": {"order must be asc or desc"},
			},
			Source: "internal/ops/tasks.go listPage (both together)"},
		{Name: "an unknown sort key on filters", Method: "GET", Target: "/api/v1/filters?sort=bogus", Header: auth(),
			Status: 400, Code: "VALIDATION_ERROR", Message: "Unknown sort key",
			Fields: map[string][]string{"sort": {"sort must be one of created_at, name, position, updated_at"}},
			Source: "internal/store/filters.go (sorts); internal/ops/filters.go listPage"},
		{Name: "HEAD on a GET route", Method: "HEAD", Target: "/api/v1/me", Header: auth(),
			Status: 200, Headers: map[string]string{"Content-Type": "application/json; charset=utf-8"}, Reply: reply(OK(Me())),
			Source: "internal/api/routes.go Route (a GET route also answers HEAD)"},
	}
}
