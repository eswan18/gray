// Package client is gray's client of the Gray Tasks API: one method per route
// the command-line client uses, taking and returning wire types, with the
// error model and the retry policy of the plan's Global Constraints.
//
// Every request goes to the configured server's origin and nowhere else:
// redirects are not followed, so the access token is never sent elsewhere.
// A request is sent at most three times: the first try, once more after a
// renewed token on 401, and once more after Retry-After on BUSY, or on
// TIMEOUT when it is safe to repeat. At most MaxInFlight attempts are in
// flight at once per Client, retries included. No error, log line or
// message the client builds holds a token, a query string or a body.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/url"
	"reflect"
	"time"

	"github.com/eswan18/gray/api/internal/cli/prefs"
)

// TokenSource gives the client the access token it sends.
type TokenSource interface {
	// Token returns an access token valid for at least a minute, refreshing first if needed.
	Token(ctx context.Context) (string, error)
	// Renew is called after a 401 for rejected. It returns the stored token if another
	// process has already replaced it, and otherwise refreshes.
	Renew(ctx context.Context, rejected string) (string, error)
}

// Options configure a Client.
type Options struct {
	Server         *url.URL                                         // required; already passed prefs.ParseServer
	Tokens         TokenSource                                      // nil: only PublicConfig may be called
	Timezone       string                                           // sent as Gray-Timezone when not empty
	UserAgent      string                                           // "gray/<version> (<os>/<arch>)"
	HTTP           *http.Client                                     // required; copied, with CheckRedirect = http.ErrUseLastResponse and no cookie jar
	AttemptTimeout time.Duration                                    // 0: 30 s
	MaxBody        int64                                            // 0: 32 MiB
	Sleep          func(ctx context.Context, d time.Duration) error // nil: a timer honouring ctx
	Now            func() time.Time                                 // for Retry-After dates; nil: time.Now
	Log            *slog.Logger                                     // nil: nothing logged
}

// MaxInFlight is the most requests one Client has in flight at once: the server's
// per-user cap, beyond which it answers BUSY.
const MaxInFlight = 4

// The defaults of Options.AttemptTimeout and Options.MaxBody.
const (
	defaultAttemptTimeout = 30 * time.Second
	defaultMaxBody        = 32 << 20
)

// Client calls the API. It is safe for concurrent use; one invocation of gray
// shares one, so that MaxInFlight holds for the whole command.
type Client struct {
	server         *url.URL
	serverKey      string
	tokens         TokenSource
	timezone       string
	userAgent      string
	http           *http.Client
	attemptTimeout time.Duration
	maxBody        int64
	sleep          func(ctx context.Context, d time.Duration) error
	now            func() time.Time
	log            *slog.Logger
	// slots are the in-flight slots: each attempt holds one from before it
	// is sent until its body is read and closed.
	slots chan struct{}
	// broken is set when a required option is missing; every request
	// fails with it, and nothing is sent.
	broken error
}

// New returns a Client. A missing Server or HTTP is not a panic: every
// request then fails, sending nothing.
func New(o Options) *Client {
	c := &Client{
		tokens:         o.Tokens,
		timezone:       o.Timezone,
		userAgent:      o.UserAgent,
		attemptTimeout: o.AttemptTimeout,
		maxBody:        o.MaxBody,
		sleep:          o.Sleep,
		now:            o.Now,
		log:            o.Log,
		slots:          make(chan struct{}, MaxInFlight),
	}
	if c.attemptTimeout <= 0 {
		c.attemptTimeout = defaultAttemptTimeout
	}
	if c.maxBody <= 0 {
		c.maxBody = defaultMaxBody
	}
	if c.sleep == nil {
		c.sleep = sleep
	}
	if c.now == nil {
		c.now = time.Now
	}
	if c.log == nil {
		c.log = slog.New(slog.DiscardHandler)
	}
	switch {
	case o.Server == nil || o.Server.Scheme == "" || o.Server.Host == "":
		c.broken = errors.New("client: no server is configured")
	case o.HTTP == nil:
		c.broken = errors.New("client: no HTTP client is configured")
	default:
		c.server = &url.URL{Scheme: o.Server.Scheme, Host: o.Server.Host}
		c.serverKey = prefs.ServerKey(c.server)
		hc := *o.HTTP
		hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		hc.Jar = nil
		c.http = &hc
	}
	return c
}

// Result is a decoded answer.
type Result[T any] struct {
	Value     T
	Raw       []byte // the response body exactly as sent
	RequestID string
}

// call is one request as a route method describes it.
type call struct {
	method string
	path   string     // escaped, from /api/v1
	query  url.Values // nil or empty: no query string
	body   []byte     // nil: no body
	kind   kind
	public bool // sent with no token: GET /api/v1/config
	empty  bool // answered 204 with no body: the deletes
}

// answer is one attempt's answer, read whole.
type answer struct {
	status    int
	header    http.Header
	body      []byte
	requestID string
}

// state is what a request's attempts have done so far.
type state struct {
	tokens  []string // every token sent, for redaction
	renewed bool
	retried bool
}

// do sends c and decodes its 200 answer into a T.
func do[T any](ctx context.Context, cl *Client, c call) (Result[T], error) {
	ans, err := cl.send(ctx, c)
	if err != nil {
		return Result[T]{}, err
	}
	var v T
	if reason := decodeValue(ans.body, &v); reason != "" {
		return Result[T]{}, &ResponseError{Status: ans.status, RequestID: ans.requestID, Reason: reason}
	}
	return Result[T]{Value: v, Raw: ans.body, RequestID: ans.requestID}, nil
}

// send sends c under the retry policy and returns its successful answer,
// or the error that ends it.
func (cl *Client) send(ctx context.Context, c call) (*answer, error) {
	if cl.broken != nil {
		return nil, cl.broken
	}
	var st state
	var token string
	if !c.public {
		if cl.tokens == nil {
			return nil, ErrNoTokenSource
		}
		tok, err := cl.tokens.Token(ctx)
		if err != nil {
			return nil, err
		}
		if err := checkToken(tok); err != nil {
			return nil, err
		}
		token = tok
		st.tokens = append(st.tokens, tok)
	}
	for attempt := 1; ; attempt++ {
		ans, err := cl.attempt(ctx, c, token, attempt, st.tokens)
		if err != nil {
			return nil, err
		}
		code := ""
		if ans.status >= 400 {
			if env, reason := readEnvelope(ans); reason == "" {
				code = *env.Code
			}
		}
		switch {
		case ans.status == http.StatusUnauthorized && !c.public && !st.renewed:
			st.renewed = true
			cl.log.LogAttrs(ctx, slog.LevelDebug, "renewing the sign-in after 401", slog.String("path", c.path))
			tok, err := cl.tokens.Renew(ctx, token)
			if err != nil {
				return nil, err
			}
			if err := checkToken(tok); err != nil {
				return nil, err
			}
			token = tok
			st.tokens = append(st.tokens, tok)
			continue
		case !st.retried && shouldRetry(ans.status, code, c.kind):
			st.retried = true
			wait := retryAfter(ans.header.Get("Retry-After"), cl.now())
			cl.log.LogAttrs(ctx, slog.LevelDebug, "waiting to send again",
				slog.String("path", c.path), slog.String("code", code), slog.Duration("wait", wait))
			if err := cl.sleep(ctx, wait); err != nil {
				return nil, err
			}
			continue
		}
		return ans, cl.check(ans, c, st)
	}
}

// attempt sends c once, holding an in-flight slot until its answer is read.
func (cl *Client) attempt(ctx context.Context, c call, token string, n int, tokens []string) (*answer, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	select {
	case cl.slots <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-cl.slots }()

	actx, cancel := context.WithTimeout(ctx, cl.attemptTimeout)
	defer cancel()
	req, err := cl.request(actx, c, token)
	if err != nil {
		return nil, err
	}
	start := time.Now()
	resp, err := cl.http.Do(req)
	if err != nil {
		return nil, cl.transportError(ctx, actx, c, n, start, err, tokens)
	}
	defer resp.Body.Close()
	ans := &answer{status: resp.StatusCode, header: resp.Header, requestID: requestID(resp.Header, tokens)}
	if resp.ContentLength > cl.maxBody {
		cl.logAttempt(ctx, c, n, start, ans)
		return nil, &ResponseError{Status: ans.status, RequestID: ans.requestID, Reason: tooLarge(cl.maxBody)}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, cl.maxBody+1))
	if err != nil {
		return nil, cl.transportError(ctx, actx, c, n, start, err, tokens)
	}
	cl.logAttempt(ctx, c, n, start, ans)
	if int64(len(body)) > cl.maxBody {
		return nil, &ResponseError{Status: ans.status, RequestID: ans.requestID, Reason: tooLarge(cl.maxBody)}
	}
	ans.body = body
	return ans, nil
}

// request builds c's HTTP request: the server's origin and c's path and
// query, and the headers every request carries.
func (cl *Client) request(ctx context.Context, c call, token string) (*http.Request, error) {
	target := cl.server.Scheme + "://" + cl.server.Host + c.path
	if len(c.query) > 0 {
		target += "?" + c.query.Encode()
	}
	var body io.Reader
	if c.body != nil {
		body = bytes.NewReader(c.body)
	}
	req, err := http.NewRequestWithContext(ctx, c.method, target, body)
	if err != nil {
		// The URL is built from a checked server and escaped segments, so
		// this is the client's bug; the URL is not repeated, since its query
		// may hold a filter.
		return nil, fmt.Errorf("client: building the %s request for %s failed", c.method, cl.serverKey)
	}
	h := req.Header
	h.Set("Accept", "application/json")
	if c.method != http.MethodGet {
		// Every other method needs it, even with no body (server design 6.4).
		h.Set("Content-Type", "application/json")
	}
	if cl.userAgent != "" {
		h.Set("User-Agent", cl.userAgent)
	}
	if cl.timezone != "" {
		h.Set("Gray-Timezone", cl.timezone)
	}
	if !c.public {
		h.Set("Authorization", "Bearer "+token)
	}
	return req, nil
}

// transportError is the error of an attempt that got no complete answer. It
// keeps only the cause beneath net/http's *url.Error, which holds the URL.
func (cl *Client) transportError(ctx, actx context.Context, c call, n int, start time.Time, err error, tokens []string) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		err = ue.Err
	}
	unsent := neverSent(err)
	if ctxErr := actx.Err(); ctxErr != nil {
		// The attempt's timeout, or the caller's context, ended it; say so
		// plainly, whatever net/http called it.
		err = ctxErr
	} else {
		err = &causeError{msg: clean(redact(err.Error(), tokens)), err: err}
	}
	te := &TransportError{
		Server:         cl.serverKey,
		Err:            err,
		Timeout:        errors.Is(actx.Err(), context.DeadlineExceeded),
		MayHaveApplied: c.kind == once && !unsent,
	}
	cl.log.LogAttrs(ctx, slog.LevelDebug, "request failed",
		slog.String("method", c.method), slog.String("path", c.path), slog.Duration("duration", time.Since(start)),
		slog.Int("attempt", n), slog.String("error", te.Error()))
	return te
}

// neverSent reports whether err shows that the request never left: the
// connection could not be made.
func neverSent(err error) bool {
	var oe *net.OpError
	return errors.As(err, &oe) && oe.Op == "dial"
}

// logAttempt logs one answered attempt: never a header, a query or a body.
func (cl *Client) logAttempt(ctx context.Context, c call, n int, start time.Time, ans *answer) {
	cl.log.LogAttrs(ctx, slog.LevelDebug, "request",
		slog.String("method", c.method), slog.String("path", c.path), slog.Int("status", ans.status),
		slog.Duration("duration", time.Since(start)), slog.String("request_id", ans.requestID), slog.Int("attempt", n))
}

// check turns an answer that ends the request into nil, for the success the
// call expects, or its error.
func (cl *Client) check(ans *answer, c call, st state) error {
	bad := func(reason string) error {
		return &ResponseError{Status: ans.status, RequestID: ans.requestID, Reason: reason}
	}
	switch s := ans.status; {
	case s >= 400:
		return cl.errorAnswer(ans, c, st)
	case s >= 300:
		return bad("it redirects elsewhere, and gray does not follow redirects")
	case s < 200:
		return bad("an unexpected status")
	case c.empty:
		switch {
		case len(ans.body) > 0:
			return bad("a body where none was expected")
		case s != http.StatusNoContent:
			return bad("an unexpected status")
		}
		return nil
	case s == http.StatusNoContent || len(ans.body) == 0:
		return bad(reasonNoBody)
	case s != http.StatusOK:
		return bad("an unexpected status")
	case !isJSON(ans.header):
		return bad(reasonNotJSON)
	}
	return nil
}

// errorAnswer is the error of a 4xx or 5xx answer.
func (cl *Client) errorAnswer(ans *answer, c call, st state) error {
	env, reason := readEnvelope(ans)
	if reason != "" {
		return &ResponseError{Status: ans.status, RequestID: ans.requestID, Reason: reason}
	}
	code := clean(redact(*env.Code, st.tokens))
	if ans.status == http.StatusServiceUnavailable && *env.Code == CodeUnknown && ans.header.Get("Retry-After") != "" {
		return &SignInUnavailableError{RequestID: ans.requestID}
	}
	var fields map[string][]string
	if len(env.Fields) > 0 {
		fields = make(map[string][]string, len(env.Fields))
		for name, msgs := range env.Fields {
			key := clean(redact(name, st.tokens))
			for _, m := range msgs {
				fields[key] = append(fields[key], cleanLines(redact(m, st.tokens)))
			}
		}
	}
	return &APIError{
		Status:         ans.status,
		Code:           code,
		Message:        clean(redact(*env.Message, st.tokens)),
		Fields:         fields,
		RequestID:      ans.requestID,
		Retried:        st.retried,
		MayHaveApplied: ans.status == http.StatusServiceUnavailable && *env.Code == CodeTimeout && c.kind == once,
		renewed:        st.renewed,
	}
}

// envelope is the error envelope, read leniently: members it does not know
// are ignored, so a newer server's additions do not break it.
type envelope struct {
	Code    *string             `json:"code"`
	Message *string             `json:"message"`
	Fields  map[string][]string `json:"fields"`
}

// readEnvelope reads an error answer's envelope, or says why it is not one.
func readEnvelope(ans *answer) (*envelope, string) {
	if !isJSON(ans.header) {
		return nil, "the body is not JSON"
	}
	var doc struct {
		Error *envelope `json:"error"`
	}
	if reason := decodeValue(ans.body, &doc); reason != "" {
		if reason == reasonShape || reason == reasonNotObject {
			return nil, "the body is not Gray's error format"
		}
		return nil, reason
	}
	switch {
	case doc.Error == nil:
		return nil, "the body is not Gray's error format"
	case doc.Error.Code == nil || *doc.Error.Code == "":
		return nil, "the error has no code"
	case doc.Error.Message == nil:
		return nil, "the error has no message"
	}
	return doc.Error, ""
}

// isJSON reports whether h's Content-Type is application/json.
func isJSON(h http.Header) bool {
	mt, _, err := mime.ParseMediaType(h.Get("Content-Type"))
	return err == nil && mt == "application/json"
}

// The reasons decodeValue gives.
const (
	reasonNoBody    = "no body where one was expected"
	reasonNotJSON   = "the body is not JSON"
	reasonCutShort  = "the body is cut short"
	reasonTrailing  = "there is more after the JSON"
	reasonShape     = "the JSON does not have the expected shape"
	reasonNotList   = "the body is not a list"
	reasonNotObject = "the body is not an object"
)

// decodeValue decodes body, one JSON value followed only by white space,
// into v, a pointer to a struct or a slice, ignoring members it does not
// know. It returns why it cannot, never quoting the body, or "".
func decodeValue(body []byte, v any) string {
	trimmed := bytes.TrimLeft(body, " \t\r\n")
	if len(trimmed) == 0 {
		return reasonNoBody
	}
	switch reflect.TypeOf(v).Elem().Kind() {
	case reflect.Slice:
		if trimmed[0] != '[' {
			return reasonNotList
		}
	case reflect.Struct:
		if trimmed[0] != '{' {
			if !json.Valid(body) {
				return reasonNotJSON
			}
			return reasonNotObject
		}
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	if err := dec.Decode(v); err != nil {
		var se *json.SyntaxError
		switch {
		case errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, io.EOF):
			return reasonCutShort
		case errors.As(err, &se):
			return reasonNotJSON
		}
		return reasonShape
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return reasonTrailing
	}
	return ""
}

// tooLarge is the reason of a body over max bytes.
func tooLarge(max int64) string {
	switch {
	case max%(1<<20) == 0:
		return fmt.Sprintf("the body is larger than %d MiB", max>>20)
	case max%(1<<10) == 0:
		return fmt.Sprintf("the body is larger than %d KiB", max>>10)
	}
	return fmt.Sprintf("the body is larger than %d bytes", max)
}

// checkToken refuses a token that cannot be sent as a bearer token (RFC 6750's
// b64token), rather than send a malformed header. It never repeats the token.
func checkToken(tok string) error {
	if tok == "" {
		return errors.New("client: the sign-in gave an empty token")
	}
	i := 0
	for i < len(tok) {
		c := tok[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
			c == '-' || c == '.' || c == '_' || c == '~' || c == '+' || c == '/' {
			i++
			continue
		}
		break
	}
	for i < len(tok) && tok[i] == '=' {
		i++
	}
	if i == 0 || i != len(tok) {
		return errors.New("client: the sign-in gave a token that is not a valid bearer token")
	}
	return nil
}
