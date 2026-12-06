package api

import (
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strconv"

	"github.com/google/uuid"

	"github.com/eswan18/gray/api/internal/auth"
	"github.com/eswan18/gray/api/internal/config"
	"github.com/eswan18/gray/api/internal/httpx"
	"github.com/eswan18/gray/api/internal/ops"
	"github.com/eswan18/gray/api/wire"
)

// server holds what the handlers share.
type server struct {
	ops  *ops.Ops
	auth *auth.Auth
	// public is GET /api/v1/config's answer, fixed at start-up.
	public      wire.PublicConfig
	healthCheck *healthCheck
	// draining reports whether the server is shutting down; nil is never.
	draining func() bool
	// requests bounds the requests in flight on the User routes, per user
	// and in all, and bodies reads their bodies before they take a slot
	// (limit.go).
	requests *httpx.RequestLimiter
	bodies   *httpx.BodyBuffer
	// mcpHandler is the MCP server; mcpResource and mcpIssuer its metadata's,
	// mcpResource "" while MCP is off; version names the build (mcp.go).
	mcpHandler             http.Handler
	mcpResource, mcpIssuer string
	version                string
}

func newServer(o *ops.Ops, a *auth.Auth, db Pinger, cfg config.Config) *server {
	return &server{ops: o, auth: a, public: publicConfigOf(cfg), healthCheck: newHealthCheck(db),
		requests: httpx.NewRequestLimiter(maxRequestsPerUser, userRequestSlots(cfg), requestWait),
		bodies:   httpx.NewBodyBuffer(maxBodiesPerUser, bodyReadTimeout)}
}

// userHandler is a handler for a User route: it gets the caller's Gray user
// id and returns an error for writeError, or nil once it has answered.
type userHandler func(w http.ResponseWriter, r *http.Request, user uuid.UUID) error

// user adapts h to an http.Handler. auth.Require stands in front of every
// User route, but the caller is checked again here rather than assumed, so
// a route wired without Require answers 401 instead of acting as nobody.
func (s *server) user(h userHandler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, ok := auth.CallerFrom(r.Context())
		if !ok {
			writeError(w, r, httpx.Unauthorized(false))
			return
		}
		if err := h(w, r, c.UserID); err != nil {
			writeError(w, r, err)
		}
	})
}

// ok answers 200 with v.
func ok(w http.ResponseWriter, r *http.Request, v any) error {
	httpx.WriteJSONFor(w, r, http.StatusOK, v)
	return nil
}

// list answers 200 with items, [] when there are none.
func list[T any](w http.ResponseWriter, r *http.Request, items []T) error {
	if items == nil {
		items = []T{}
	}
	return ok(w, r, items)
}

// noContent answers 204.
func noContent(w http.ResponseWriter) error {
	httpx.NoContent(w)
	return nil
}

// Path segments.

// pathID is the path segment name as a UUID in its usual 36-character
// form. Anything else names nothing, so it is NOT_FOUND, as a well-formed
// id that names nothing is.
func pathID(r *http.Request, name string) (uuid.UUID, error) {
	raw := r.PathValue(name)
	id, err := uuid.Parse(raw)
	if err != nil || len(raw) != 36 {
		return uuid.Nil, httpx.NotFound()
	}
	return id, nil
}

// taskRef is the path segment that names a task, passed to ops unchanged:
// a full id, or a prefix of one such as a short id (ops.ResolveTask).
func taskRef(r *http.Request) string { return r.PathValue("ref") }

// Query parameters.

// msgInvalidParams is the message of every refused query string.
const msgInvalidParams = "Invalid request parameters"

// maxWhereBytes is the longest where a task list accepts, the filter
// parser's own limit (pgparse.MaxInputBytes; a test keeps them equal). A
// longer one is refused before anything else is done for the request.
const maxWhereBytes = 2000

// The parameters every list takes.
var listParamNames = []string{"limit", "offset", "sort", "order"}

// query reads r's query string. Every parameter must be one of allowed and
// given at most once, and the string must parse; anything else is 400
// VALIDATION_ERROR "Invalid request parameters", naming each parameter at
// fault.
func query(r *http.Request, allowed ...string) (url.Values, error) {
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return nil, httpx.Validation(msgInvalidParams, map[string][]string{"query": {"the query string is not valid"}})
	}
	fields := map[string][]string{}
	for name, vs := range values {
		key := name
		if len(key) > maxParamName {
			key = "query" // a client's long name is not worth echoing
		}
		switch {
		case !slices.Contains(allowed, name):
			fields[key] = append(fields[key], "not a parameter of this request")
		case len(vs) > 1:
			fields[key] = append(fields[key], name+" was given more than once")
		}
	}
	if len(fields) > 0 {
		return nil, httpx.Validation(msgInvalidParams, fields)
	}
	return values, nil
}

// maxParamName is the longest parameter name a refusal names.
const maxParamName = 64

// listParams reads a list's paging and order from values into lp, adding
// what is wrong to fields: limit and offset must be whole numbers (limit
// absent or 0 means the default), and sort and order are passed on as
// given, for ops to check against the list's allowlist.
func listParams(values url.Values, fields map[string][]string) ops.ListParams {
	whole := func(name string) int {
		raw, present := values[name]
		if !present {
			return 0
		}
		n, err := strconv.Atoi(raw[0])
		if err != nil {
			fields[name] = append(fields[name], name+" must be a whole number")
		}
		return n
	}
	return ops.ListParams{Limit: whole("limit"), Offset: whole("offset"), Sort: values.Get("sort"), Order: values.Get("order")}
}

// listQuery reads the query string of a list that takes only paging and
// order.
func listQuery(r *http.Request) (ops.ListParams, error) {
	values, err := query(r, listParamNames...)
	if err != nil {
		return ops.ListParams{}, err
	}
	fields := map[string][]string{}
	lp := listParams(values, fields)
	if len(fields) > 0 {
		return ops.ListParams{}, httpx.Validation(msgInvalidParams, fields)
	}
	return lp, nil
}

// noQuery refuses any query string at all, for the routes that take none.
func noQuery(r *http.Request) error {
	_, err := query(r)
	return err
}

// noQueryAndBody refuses a query string and decodes the body into dst.
func noQueryAndBody(r *http.Request, dst any) error {
	if err := noQuery(r); err != nil {
		return err
	}
	return body(r, dst)
}

// idAndNoQuery is the path's {id}, for a route that takes no query string.
func idAndNoQuery(r *http.Request) (uuid.UUID, error) {
	id, err := pathID(r, "id")
	if err != nil {
		return uuid.Nil, err
	}
	return id, noQuery(r)
}

// queryID reads the optional UUID parameter name: nil when absent, and 400
// when present but not a UUID in its usual form.
func queryID(values url.Values, name string, fields map[string][]string) *uuid.UUID {
	raw, present := values[name]
	if !present {
		return nil
	}
	id, err := uuid.Parse(raw[0])
	if err != nil || len(raw[0]) != 36 {
		fields[name] = append(fields[name], name+" must be a UUID")
		return nil
	}
	return &id
}

// Bodies.

// body decodes the request's JSON body into dst (httpx.DecodeJSON): one
// object, at most 1 MiB, with no member dst does not have.
func body(r *http.Request, dst any) error { return httpx.DecodeJSON(r, dst) }

// optionalBody is body for a request whose body may be left out entirely.
func optionalBody(r *http.Request, dst any) error { return httpx.DecodeJSONOrEmpty(r, dst) }

// noBody accepts a request with no body, or the empty object {}, and
// refuses any other.
func noBody(r *http.Request) error {
	var none struct{}
	return httpx.DecodeJSONOrEmpty(r, &none)
}

// typeName is err's dynamic type, for a log line that must not hold err's
// text.
func typeName(err error) string {
	if err == nil {
		return "<nil>"
	}
	return reflect.TypeOf(err).String()
}
