// Package fakeapi is a stand-in for the Gray Tasks API, for the command-line
// client's tests only: an httptest server that holds every request to what
// the real server accepts, and answers it with replies the test queues.
//
// It is as strict as the server where the client could go wrong: a body is
// decoded by the server's own httpx.DecodeJSON into the route's wire type, so
// an unknown, repeated or case-variant member is refused; a query parameter
// the route does not take, or one given twice, is refused; a write needs
// Content-Type: application/json, and a route that needs a caller a bearer
// token. Each such problem is a violation, answered as the server would
// answer it; a request with no reply queued for it is one too, answered 500.
// New fails its test at cleanup with every violation.
//
// It is never linked into the gray binary (cmd/gray's dependency guard).
package fakeapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"path"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/eswan18/gray/api/internal/httpx"
)

// Server is the fake API. URL is its address, http://127.0.0.1:<port>.
type Server struct {
	URL string

	srv    *httptest.Server
	mux    *http.ServeMux
	routes map[string]Route // by "METHOD pattern"
	// paths has each path pattern alone, to tell a known path called with
	// another method (405) from an unknown one (404), as the server's
	// router does; allowed is each pattern's methods, for Allow.
	paths   *http.ServeMux
	allowed map[string][]string

	mu         sync.Mutex
	queues     map[string][]Reply // by "METHOD path", the path as sent
	requests   []Request
	violations []string
}

// Request is one request the fake received.
type Request struct {
	Method string
	// Path is the path as sent, escaped: a task reference "a/b" is
	// /api/v1/tasks/a%2Fb.
	Path     string
	Query    url.Values
	RawQuery string // the query string exactly as sent
	Header   http.Header
	Body     []byte
}

// Reply is one queued answer.
type Reply struct {
	Status int    // 0 is 200
	Body   any    // encoded with encoding/json, followed by a newline, as the server writes
	Raw    []byte // sent as it is, instead of Body
	// Header is added to the answer, and may replace the fake's own
	// X-Request-Id and Content-Type.
	Header http.Header
	// Optional marks a reply the test does not require to be asked for.
	// Any other reply still queued when a New fake's test ends fails it:
	// the request it was for was never sent.
	Optional bool
}

// OK is a 200 answer with v.
func OK(v any) Reply { return Reply{Status: http.StatusOK, Body: v} }

// NoContent is a 204 answer.
func NoContent() Reply { return Reply{Status: http.StatusNoContent} }

// Err is an answer with the error envelope. BUSY and TIMEOUT carry
// Retry-After: 1, as the server's do; set Header to send another.
func Err(status int, code, message string, fields map[string][]string) Reply {
	r := Reply{Status: status, Body: envelope{Error: envelopeError{Code: code, Message: message, Fields: fields}}}
	if code == "BUSY" || code == "TIMEOUT" {
		r.Header = http.Header{"Retry-After": {"1"}}
	}
	return r
}

type envelope struct {
	Error envelopeError `json:"error"`
}

type envelopeError struct {
	Code    string              `json:"code"`
	Message string              `json:"message"`
	Fields  map[string][]string `json:"fields,omitempty"`
}

// SignInUnavailable is the server's answer when identity's keys are out of
// its reach: 503 UNKNOWN_ERROR with Retry-After: 30 (auth/bearer.go).
func SignInUnavailable() Reply {
	r := Err(http.StatusServiceUnavailable, "UNKNOWN_ERROR", "The sign-in service cannot be reached; retry shortly", nil)
	r.Header = http.Header{"Retry-After": {"30"}}
	return r
}

// New starts a fake for t, closed at t's cleanup, when every violation it
// recorded, and every reply queued and never asked for that is not
// Optional, fails t.
func New(t testing.TB) *Server {
	t.Helper()
	s := start()
	t.Cleanup(func() {
		s.Close()
		for _, v := range s.Violations() {
			t.Errorf("fakeapi: %s", v)
		}
		for _, u := range s.Unconsumed() {
			t.Errorf("fakeapi: %s", u)
		}
	})
	return s
}

// Unconsumed describes each path with replies queued and not yet asked for,
// leaving out Optional ones, in order of method and path.
func (s *Server) Unconsumed() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for key, q := range s.queues {
		n := 0
		for _, r := range q {
			if !r.Optional {
				n++
			}
		}
		switch {
		case n == 1:
			out = append(out, key+": 1 queued reply was never asked for")
		case n > 1:
			out = append(out, fmt.Sprintf("%s: %d queued replies were never asked for", key, n))
		}
	}
	slices.Sort(out)
	return out
}

// NewRecorder starts a fake that only records its violations, for tests
// that provoke them. The caller closes it.
func NewRecorder() *Server { return start() }

func start() *Server {
	s := &Server{mux: http.NewServeMux(), routes: map[string]Route{}, queues: map[string][]Reply{},
		paths: http.NewServeMux(), allowed: map[string][]string{}}
	for _, r := range routes {
		key := r.Method + " " + r.Pattern
		s.routes[key] = r
		s.mux.Handle(key, s.route(r))
		if _, seen := s.allowed[r.Pattern]; !seen {
			s.paths.Handle(r.Pattern, http.NotFoundHandler())
		}
		s.allowed[r.Pattern] = append(s.allowed[r.Pattern], r.Method)
		if r.Method == http.MethodGet {
			s.allowed[r.Pattern] = append(s.allowed[r.Pattern], http.MethodHead)
		}
	}
	s.srv = httptest.NewServer(http.HandlerFunc(s.serve))
	s.URL = s.srv.URL
	return s
}

// Close stops the fake.
func (s *Server) Close() { s.srv.Close() }

// Reply queues replies for requests of method to path, the path as sent
// (escaped). They are used in order, one per request.
func (s *Server) Reply(method, path string, replies ...Reply) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := method + " " + path
	s.queues[key] = append(s.queues[key], replies...)
}

// Requests returns every request received so far, in order.
func (s *Server) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Request, len(s.requests))
	for i, r := range s.requests {
		r.Header = r.Header.Clone()
		r.Query = cloneValues(r.Query)
		r.Body = slices.Clone(r.Body)
		out[i] = r
	}
	return out
}

// Violations returns every violation recorded so far, in order.
func (s *Server) Violations() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.violations)
}

// serve records the request, gives it its id and sends it to its route.
func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, httpx.MaxBodyBytes+1))
	if err != nil {
		body = nil
	}
	query, _ := url.ParseQuery(r.URL.RawQuery) // a bad one is refused below
	s.mu.Lock()
	s.requests = append(s.requests, Request{
		Method: r.Method, Path: r.URL.EscapedPath(), Query: query, RawQuery: r.URL.RawQuery,
		Header: r.Header.Clone(), Body: slices.Clone(body),
	})
	n := len(s.requests)
	s.mu.Unlock()

	w.Header().Set(httpx.RequestIDHeader, fmt.Sprintf("fake-%d", n))
	w.Header().Set("Cache-Control", "no-store")
	r.Body = io.NopCloser(bytes.NewReader(body))
	r.ContentLength = int64(len(body))

	what := r.Method + " " + r.URL.EscapedPath()
	if err != nil {
		s.refuse(w, r, what+": the body could not be read", httpx.Validation("Invalid request body", nil))
		return
	}
	if p := r.URL.Path; p == "" || path.Clean(p) != p {
		s.refuse(w, r, what+": the path is not in its clean form", httpx.NotFound())
		return
	}
	if _, pattern := s.mux.Handler(r); pattern == "" {
		if _, path := s.paths.Handler(r); path != "" {
			w.Header().Set("Allow", strings.Join(s.allowed[path], ", "))
			s.refuse(w, r, what+": the path takes "+strings.Join(s.allowed[path], ", "),
				&httpx.Error{Status: http.StatusMethodNotAllowed, Code: httpx.CodeValidation, Message: "Method not allowed"})
			return
		}
		s.refuse(w, r, what+": no route", httpx.NotFound())
		return
	}
	s.mux.ServeHTTP(w, r)
}

// route is the handler of one route: it holds the request to the route's
// rules, then answers it with the next reply queued for its path.
func (s *Server) route(rt Route) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		what := r.Method + " " + r.URL.EscapedPath()
		if problem, e, challenge := checkRequest(rt, r); problem != "" {
			if challenge != "" {
				w.Header().Set("WWW-Authenticate", challenge)
			}
			s.refuse(w, r, what+": "+problem, e)
			return
		}
		s.mu.Lock()
		method := r.Method
		if method == http.MethodHead {
			// The server answers HEAD from the GET route's handler, and
			// net/http drops the body; so does the fake, from GET's queue.
			method = http.MethodGet
		}
		key := method + " " + r.URL.EscapedPath()
		q := s.queues[key]
		var rep Reply
		ok := len(q) > 0
		if ok {
			rep, s.queues[key] = q[0], q[1:]
		}
		s.mu.Unlock()
		if !ok {
			s.refuse(w, r, what+": no reply is queued", httpx.Unknown())
			return
		}
		s.write(w, r, what, rep)
	})
}

// checkRequest holds r to rt's rules and returns the first problem, the
// error the server would answer it with, and the WWW-Authenticate challenge
// it would send with it, if any; or "", nil and "".
func checkRequest(rt Route, r *http.Request) (string, *httpx.Error, string) {
	// httpx.CrossSite: a write needs one Content-Type: application/json,
	// and, without an Authorization header, an Origin or Sec-Fetch-Site of
	// the app's own, which a command-line client never sends.
	crossSite := &httpx.Error{Status: http.StatusForbidden, Code: httpx.CodeUnauthorized, Message: "Cross-site request refused"}
	hasAuth := httpx.HasAuthorization(r)
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		cts := r.Header.Values("Content-Type")
		if mt, _, err := mime.ParseMediaType(strings.Join(cts, ",")); len(cts) != 1 || err != nil || mt != "application/json" {
			return "a write must say Content-Type: application/json, once", crossSite, ""
		}
		if !hasAuth {
			return "a write with no Authorization header", crossSite, ""
		}
	}
	// A public route is behind no sign-in: a token there is ignored.
	if !rt.Public {
		if problem, e, challenge := checkBearer(r, hasAuth); problem != "" {
			return problem, e, challenge
		}
	}
	for _, name := range []string{"id", "ref"} {
		if !strings.Contains(rt.Pattern, "{"+name+"}") {
			continue
		}
		v := r.PathValue(name)
		if name == "id" && (len(v) != 36 || uuid.Validate(v) != nil) || v == "" {
			return fmt.Sprintf("{%s} %q is not one", name, v), httpx.NotFound(), ""
		}
	}
	if fields := checkQuery(r.URL.RawQuery, rt.Query); len(fields) > 0 {
		return fmt.Sprintf("the query is refused: %v", fields), httpx.Validation("Invalid request parameters", fields), ""
	}
	if e := checkPage(rt, r.URL.Query()); e != nil {
		return fmt.Sprintf("the page is refused: %v", e.Fields), e, ""
	}
	if problem, e := checkBody(rt, r); problem != "" {
		return problem, e, ""
	}
	return "", nil, ""
}

// bearerHeader is the server's pattern of one bearer token (auth/bearer.go).
var bearerHeader = regexp.MustCompile(`^(?i:bearer) +([A-Za-z0-9._~+/-]+=*) *$`)

// checkBearer holds r's Authorization to the server's sign-in rules (auth's
// Require, serveBearer and refuseToken): none at all is 401 "Sign-in
// required" with no challenge; a scheme other than Bearer, or Bearer and
// nothing, 401 "Token not accepted" with the challenge Bearer; more than one
// header, or a Bearer value that is not one token, the same with
// invalid_token. Any well-formed token is accepted: the fake checks no
// signature. It returns the problem, the error and the challenge.
func checkBearer(r *http.Request, hasAuth bool) (string, *httpx.Error, string) {
	if !hasAuth {
		return "a route that needs a caller was sent no Authorization", httpx.Unauthorized(false), ""
	}
	refused := &httpx.Error{Status: http.StatusUnauthorized, Code: httpx.CodeUnauthorized, Message: "Token not accepted"}
	const invalid = `Bearer error="invalid_token"`
	values := r.Header.Values("Authorization")
	if len(values) != 1 {
		return "more than one Authorization header", refused, invalid
	}
	scheme, rest, _ := strings.Cut(values[0], " ")
	if !strings.EqualFold(scheme, "bearer") || strings.TrimSpace(rest) == "" {
		return "an Authorization header that is not a bearer token", refused, "Bearer"
	}
	if !bearerHeader.MatchString(values[0]) {
		return "a bearer value that is not one token", refused, invalid
	}
	return "", nil, ""
}

// maxParamName is the longest parameter name the server names in a refusal;
// a longer one is reported as "query" (api/params.go).
const maxParamName = 64

// maxWhereBytes is the longest where the server takes (api/tasks.go).
const maxWhereBytes = 2000

// checkQuery returns what is wrong with the query string, by parameter, as
// the server words it (api/params.go and api/tasks.go). First the string
// must parse, and every parameter be the route's and given once, which
// alone is reported if anything is wrong. Then limit and offset must be
// whole numbers, filter_id and project_id UUIDs in their usual form, and
// where at most 2,000 bytes. An empty value is no fault of itself, as at
// the server: an empty where, sort or order is the default.
func checkQuery(raw string, allowed []string) map[string][]string {
	values, err := url.ParseQuery(raw)
	if err != nil {
		return map[string][]string{"query": {"the query string is not valid"}}
	}
	fields := map[string][]string{}
	for name, vs := range values {
		key := name
		if len(key) > maxParamName {
			key = "query"
		}
		switch {
		case !slices.Contains(allowed, name):
			fields[key] = append(fields[key], "not a parameter of this request")
		case len(vs) > 1:
			fields[key] = append(fields[key], name+" was given more than once")
		}
	}
	if len(fields) > 0 {
		return fields
	}
	for _, name := range []string{"limit", "offset"} {
		if v, ok := values[name]; ok {
			if _, err := strconv.Atoi(v[0]); err != nil {
				fields[name] = append(fields[name], name+" must be a whole number")
			}
		}
	}
	if v, ok := values["where"]; ok && len(v[0]) > maxWhereBytes {
		fields["where"] = append(fields["where"], fmt.Sprintf("where must be at most %d bytes", maxWhereBytes))
	}
	for _, name := range []string{"filter_id", "project_id"} {
		if v, ok := values[name]; ok {
			if _, err := uuid.Parse(v[0]); err != nil || len(v[0]) != 36 {
				fields[name] = append(fields[name], name+" must be a UUID")
			}
		}
	}
	return fields
}

// maxLimit is the most rows a list gives (ops.MaxLimit).
const maxLimit = 1000

// checkPage holds a list's paging and sort key to the server's rules
// (internal/ops/ops.go ListParams.page and tasks.go listPage): limit from 0
// to 1,000, offset not negative, order asc or desc, and sort one of the
// list's keys. Each problem is "Invalid request"; an unknown sort key alone
// is "Unknown sort key". checkQuery has already found limit and offset
// whole numbers.
func checkPage(rt Route, values url.Values) *httpx.Error {
	if rt.Sorts == nil {
		return nil
	}
	fields := map[string][]string{}
	if v := values.Get("limit"); v != "" {
		switch n, _ := strconv.Atoi(v); {
		case n < 0:
			fields["limit"] = append(fields["limit"], "limit must not be negative")
		case n > maxLimit:
			fields["limit"] = append(fields["limit"], fmt.Sprintf("limit must be at most %d", maxLimit))
		}
	}
	if n, _ := strconv.Atoi(values.Get("offset")); n < 0 {
		fields["offset"] = append(fields["offset"], "offset must not be negative")
	}
	switch values.Get("order") {
	case "", "asc", "desc":
	default:
		fields["order"] = append(fields["order"], "order must be asc or desc")
	}
	sort := values.Get("sort")
	badSort := sort != "" && !slices.Contains(rt.Sorts, sort)
	if badSort && (rt.SortWithPage || len(fields) == 0) {
		fields["sort"] = []string{"sort must be one of " + strings.Join(rt.Sorts, ", ")}
		if len(fields) == 1 {
			return httpx.Validation("Unknown sort key", fields)
		}
	}
	if len(fields) == 0 {
		return nil
	}
	return httpx.Validation("Invalid request", fields)
}

// checkBody decodes r's body into rt's wire type as the server does.
func checkBody(rt Route, r *http.Request) (string, *httpx.Error) {
	var err error
	var dst any
	switch {
	case r.Method == http.MethodGet:
		if r.ContentLength > 0 {
			return "a GET was sent a body", httpx.Validation("Invalid request body", nil)
		}
		return "", nil
	case rt.Body == nil:
		var none struct{}
		err = httpx.DecodeJSONOrEmpty(r, &none)
	default:
		dst = reflect.New(reflect.TypeOf(rt.Body)).Interface()
		if rt.BodyOptional {
			err = httpx.DecodeJSONOrEmpty(r, dst)
		} else {
			err = httpx.DecodeJSON(r, dst)
		}
	}
	if err != nil {
		var he *httpx.Error
		if !errors.As(err, &he) {
			he = httpx.Unknown()
		}
		return "the body is refused: " + he.Message, he
	}
	if rt.check != nil && dst != nil {
		if field, problem := rt.check(dst); problem != "" {
			return "the body is refused: " + problem, httpx.Validation("Invalid request", map[string][]string{field: {problem}})
		}
	}
	return "", nil
}

// refuse records a violation and answers it as the server would.
func (s *Server) refuse(w http.ResponseWriter, r *http.Request, violation string, e *httpx.Error) {
	s.violate(violation)
	httpx.WriteError(w, r, e)
}

func (s *Server) violate(v string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.violations = append(s.violations, v)
}

// write sends rep.
func (s *Server) write(w http.ResponseWriter, r *http.Request, what string, rep Reply) {
	body := rep.Raw
	if body == nil && rep.Body != nil {
		b, err := json.Marshal(rep.Body)
		if err != nil {
			s.refuse(w, r, fmt.Sprintf("%s: the queued reply cannot be encoded: %v", what, err), httpx.Unknown())
			return
		}
		body = append(b, '\n')
	}
	h := w.Header()
	if body != nil {
		h.Set("Content-Type", "application/json; charset=utf-8")
	}
	for k, vs := range rep.Header {
		h[http.CanonicalHeaderKey(k)] = slices.Clone(vs)
	}
	status := rep.Status
	if status == 0 {
		status = http.StatusOK
	}
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func cloneValues(v url.Values) url.Values {
	if v == nil {
		return nil
	}
	out := make(url.Values, len(v))
	for k, vs := range v {
		out[k] = slices.Clone(vs)
	}
	return out
}

// errNotLoopback is LoopbackOnly's refusal of any other host.
var errNotLoopback = errors.New("tests may reach only a loopback address")

// LoopbackOnly is the HTTP client every test Env uses: its transport fails
// any request to a host that is not a loopback address before it dials, so
// no test can reach the default server or any other real host. It uses no
// proxy.
func LoopbackOnly() *http.Client { return loopbackOnly(nil) }

// loopbackOnly is LoopbackOnly dialing through dial, for its own test.
func loopbackOnly(dial func(ctx context.Context, network, addr string) (net.Conn, error)) *http.Client {
	if dial == nil {
		d := &net.Dialer{Timeout: 10 * time.Second}
		dial = d.DialContext
	}
	tr := &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, fmt.Errorf("fakeapi: %w", err)
			}
			ip, err := loopbackIP(ctx, host)
			if err != nil {
				return nil, err
			}
			return dial(ctx, network, net.JoinHostPort(ip.String(), port))
		},
		MaxIdleConnsPerHost: 8,
		IdleConnTimeout:     30 * time.Second,
	}
	return &http.Client{Transport: loopbackTransport{next: tr}}
}

// loopbackTransport refuses a request to any host that is not a loopback
// address before passing it on.
type loopbackTransport struct{ next http.RoundTripper }

func (t loopbackTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if !isLoopbackHost(r.URL.Hostname()) {
		if r.Body != nil {
			_ = r.Body.Close()
		}
		return nil, fmt.Errorf("fakeapi: %s is not a loopback address: %w", r.URL.Hostname(), errNotLoopback)
	}
	return t.next.RoundTrip(r)
}

// isLoopbackHost reports whether host is localhost or a loopback IP.
func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.Unmap().IsLoopback()
}

// loopbackIP is the address to dial for host: host itself when it is a
// loopback IP, or localhost's first loopback address.
func loopbackIP(ctx context.Context, host string) (netip.Addr, error) {
	if ip, err := netip.ParseAddr(host); err == nil {
		if ip.Unmap().IsLoopback() {
			return ip, nil
		}
		return netip.Addr{}, fmt.Errorf("fakeapi: %s is not a loopback address: %w", host, errNotLoopback)
	}
	if !strings.EqualFold(host, "localhost") {
		return netip.Addr{}, fmt.Errorf("fakeapi: %s is not a loopback address: %w", host, errNotLoopback)
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", "localhost")
	if err != nil {
		return netip.Addr{}, fmt.Errorf("fakeapi: looking up localhost: %w", err)
	}
	for _, ip := range ips {
		if ip.Unmap().IsLoopback() {
			return ip, nil
		}
	}
	return netip.Addr{}, fmt.Errorf("fakeapi: localhost is not a loopback address here: %w", errNotLoopback)
}
