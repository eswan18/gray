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
	"slices"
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

// New starts a fake for t, closed at t's cleanup, when every violation it
// recorded fails t.
func New(t testing.TB) *Server {
	t.Helper()
	s := start()
	t.Cleanup(func() {
		s.Close()
		for _, v := range s.Violations() {
			t.Errorf("fakeapi: %s", v)
		}
	})
	return s
}

// NewRecorder starts a fake that only records its violations, for tests
// that provoke them. The caller closes it.
func NewRecorder() *Server { return start() }

func start() *Server {
	s := &Server{mux: http.NewServeMux(), routes: map[string]Route{}, queues: map[string][]Reply{}}
	for _, r := range routes {
		key := r.Method + " " + r.Pattern
		s.routes[key] = r
		s.mux.Handle(key, s.route(r))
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
		if problem, e := checkRequest(rt, r); problem != "" {
			s.refuse(w, r, what+": "+problem, e)
			return
		}
		s.mu.Lock()
		key := r.Method + " " + r.URL.EscapedPath()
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

// checkRequest holds r to rt's rules and returns the first problem, and the
// error the server would answer it with, or "" and nil.
func checkRequest(rt Route, r *http.Request) (string, *httpx.Error) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		cts := r.Header.Values("Content-Type")
		if mt, _, err := mime.ParseMediaType(strings.Join(cts, ",")); len(cts) != 1 || err != nil || mt != "application/json" {
			return "a write must say Content-Type: application/json, once", &httpx.Error{
				Status: http.StatusForbidden, Code: httpx.CodeUnauthorized, Message: "Cross-site request refused"}
		}
	}
	auth := r.Header.Values("Authorization")
	switch {
	case rt.Public && len(auth) > 0:
		return "a public route was sent a token", httpx.Validation("fakeapi: a public route takes no token", nil)
	case !rt.Public && (len(auth) != 1 || !strings.HasPrefix(auth[0], "Bearer ") || strings.TrimSpace(auth[0][len("Bearer "):]) == ""):
		return "a route that needs a caller was sent no bearer token", httpx.Unauthorized(false)
	}
	for _, name := range []string{"id", "ref"} {
		if !strings.Contains(rt.Pattern, "{"+name+"}") {
			continue
		}
		v := r.PathValue(name)
		if name == "id" && (len(v) != 36 || uuid.Validate(v) != nil) || v == "" {
			return fmt.Sprintf("{%s} %q is not one", name, v), httpx.NotFound()
		}
	}
	if fields := checkQuery(r.URL.RawQuery, rt.Query); len(fields) > 0 {
		return fmt.Sprintf("the query is refused: %v", fields), httpx.Validation("Invalid request parameters", fields)
	}
	if problem, e := checkBody(rt, r); problem != "" {
		return problem, e
	}
	return "", nil
}

// checkQuery returns what is wrong with the query string, as the server's
// query function words it, by parameter: one the route does not take, one
// given twice, a string that does not parse. It also refuses an empty value,
// which the client never sends.
func checkQuery(raw string, allowed []string) map[string][]string {
	values, err := url.ParseQuery(raw)
	if err != nil {
		return map[string][]string{"query": {"the query string is not valid"}}
	}
	fields := map[string][]string{}
	for name, vs := range values {
		switch {
		case !slices.Contains(allowed, name):
			fields[name] = append(fields[name], "not a parameter of this request")
		case len(vs) > 1:
			fields[name] = append(fields[name], name+" was given more than once")
		case vs[0] == "":
			fields[name] = append(fields[name], name+" is empty")
		}
	}
	return fields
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
