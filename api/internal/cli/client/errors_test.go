package client

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/fakeapi"
	"github.com/eswan18/gray/api/wire"
)

func TestEveryEnvelopeCode(t *testing.T) {
	task := fakeapi.OK(fakeapi.Task())
	fields := map[string][]string{"due_date": {"must be a date"}}
	withHeader := func(r fakeapi.Reply, k, v string) fakeapi.Reply {
		r.Header = r.Header.Clone()
		if r.Header == nil {
			r.Header = http.Header{}
		}
		if v == "" {
			r.Header.Del(k)
		} else {
			r.Header.Set(k, v)
		}
		return r
	}
	type want struct {
		ok       bool
		status   int    // of the *APIError
		code     string // of the *APIError
		message  string // when not ""
		requests int
		renews   int
		signIn   bool // a *SignInUnavailableError
		rejected bool // SignInRejected
		applied  bool // MayHaveApplied
		retried  bool
	}
	rows := []struct {
		name    string
		replies []fakeapi.Reply
		get     want // GetTask: repeatable
		create  want // CreateTask: not repeatable
	}{
		{
			name:    "400 VALIDATION_ERROR with fields",
			replies: []fakeapi.Reply{fakeapi.Err(400, "VALIDATION_ERROR", "Invalid request", fields)},
			get:     want{status: 400, code: "VALIDATION_ERROR", message: "Invalid request", requests: 1},
		},
		{
			name: "405 VALIDATION_ERROR",
			replies: []fakeapi.Reply{withHeader(fakeapi.Err(405, "VALIDATION_ERROR", "Method not allowed", nil),
				"Allow", "GET, HEAD")},
			get: want{status: 405, code: "VALIDATION_ERROR", requests: 1},
		},
		{
			name: "401 then 200",
			replies: []fakeapi.Reply{
				fakeapi.Err(401, "UNAUTHORIZED", "Sign-in required", nil), task},
			get: want{ok: true, requests: 2, renews: 1},
		},
		{
			name: "401 then 401",
			replies: []fakeapi.Reply{
				fakeapi.Err(401, "UNAUTHORIZED", "Sign-in required", nil),
				fakeapi.Err(401, "UNAUTHORIZED", "Sign-in required", nil)},
			get: want{status: 401, code: "UNAUTHORIZED", requests: 2, renews: 1, rejected: true},
		},
		{
			name:    "403 not invited",
			replies: []fakeapi.Reply{fakeapi.Err(403, "UNAUTHORIZED", "This account has not been invited to Gray yet", nil)},
			get: want{status: 403, code: "UNAUTHORIZED", message: "This account has not been invited to Gray yet",
				requests: 1},
		},
		{
			name:    "404 deleted",
			replies: []fakeapi.Reply{fakeapi.Err(404, "NOT_FOUND", "That task was deleted", nil)},
			get:     want{status: 404, code: "NOT_FOUND", message: "That task was deleted", requests: 1},
		},
		{
			name:    "409 CONFLICT",
			replies: []fakeapi.Reply{fakeapi.Err(409, "CONFLICT", "The task was edited after it was completed", nil)},
			get:     want{status: 409, code: "CONFLICT", requests: 1},
		},
		{
			name: "429 BUSY then 200",
			replies: []fakeapi.Reply{
				fakeapi.Err(429, "BUSY", "Too many requests at once; try again in a moment", nil), task},
			get: want{ok: true, requests: 2},
		},
		{
			name: "503 TIMEOUT then 200",
			replies: []fakeapi.Reply{
				fakeapi.Err(503, "TIMEOUT", "The request took too long; try again in a moment", nil), spare(task)},
			get:    want{ok: true, requests: 2},
			create: want{status: 503, code: "TIMEOUT", requests: 1, applied: true},
		},
		{
			name:    "500 DATABASE_ERROR",
			replies: []fakeapi.Reply{fakeapi.Err(500, "DATABASE_ERROR", "Database error", nil)},
			get:     want{status: 500, code: "DATABASE_ERROR", requests: 1},
		},
		{
			name:    "500 UNKNOWN_ERROR",
			replies: []fakeapi.Reply{fakeapi.Err(500, "UNKNOWN_ERROR", "Something went wrong", nil)},
			get:     want{status: 500, code: "UNKNOWN_ERROR", requests: 1},
		},
		{
			name: "503 UNKNOWN_ERROR with Retry-After",
			replies: []fakeapi.Reply{withHeader(fakeapi.Err(503, "UNKNOWN_ERROR",
				"Sign-in cannot be checked right now", nil), "Retry-After", "30")},
			get: want{signIn: true, requests: 1},
		},
		{
			name:    "503 UNKNOWN_ERROR without Retry-After",
			replies: []fakeapi.Reply{fakeapi.Err(503, "UNKNOWN_ERROR", "Bearer tokens are not configured", nil)},
			get:     want{status: 503, code: "UNKNOWN_ERROR", requests: 1},
		},
		{
			name:    "418 an unknown code",
			replies: []fakeapi.Reply{fakeapi.Err(418, "TEAPOT", "I'm a teapot", nil)},
			get:     want{status: 418, code: "TEAPOT", requests: 1},
		},
	}
	for _, row := range rows {
		create := row.create
		if create == (want{}) {
			create = row.get
		}
		for _, m := range []struct {
			name, verb, path string
			want             want
			call             func(*Client) error
		}{
			{"GetTask", "GET", "/api/v1/tasks/a3f9", row.get,
				func(c *Client) error { return ignore(c.GetTask(context.Background(), "a3f9")) }},
			{"CreateTask", "POST", "/api/v1/tasks", create,
				func(c *Client) error {
					return ignore(c.CreateTask(context.Background(), wire.TaskCreate{Title: "Buy milk"}))
				}},
		} {
			t.Run(row.name+"/"+m.name, func(t *testing.T) {
				h := newHarness(t)
				h.fake.Reply(m.verb, m.path, row.replies...)
				err := m.call(h.c)
				w := m.want
				assert.Equal(t, w.requests, h.requests())
				assert.Equal(t, w.renews, h.tokens.renewCalls())
				switch {
				case w.ok:
					require.NoError(t, err)
				case w.signIn:
					var se *SignInUnavailableError
					require.ErrorAs(t, err, &se)
					assert.NotEmpty(t, se.RequestID)
					assert.Contains(t, err.Error(), "cannot verify sign-ins right now")
				default:
					var ae *APIError
					require.ErrorAs(t, err, &ae)
					assert.Equal(t, w.status, ae.Status)
					assert.Equal(t, w.code, ae.Code)
					if w.message != "" {
						assert.Equal(t, w.message, ae.Message)
						assert.Equal(t, w.message, ae.Error())
					}
					assert.Equal(t, w.rejected, ae.SignInRejected())
					assert.Equal(t, w.applied, ae.MayHaveApplied)
					assert.Equal(t, w.applied, errors.Is(err, ErrOutcomeUnknown))
					assert.Equal(t, w.retried, ae.Retried)
					assert.Equal(t, "fake-"+strconv.Itoa(w.requests), ae.RequestID)
					if row.name == "400 VALIDATION_ERROR with fields" {
						assert.Equal(t, fields, ae.Fields)
					}
				}
			})
		}
	}
}

func TestMalformedResponses(t *testing.T) {
	const marker = "BODY-MARKER-QX7"
	html := http.Header{"Content-Type": {"text/html; charset=utf-8"}}
	type row struct {
		name   string
		reply  fakeapi.Reply
		call   string // "get", "list", "delete", "create" or "move"
		status int
		reason string
		// unknown: the request is not repeatable and the answer cannot show
		// it was refused, so it may have been applied (ErrOutcomeUnknown).
		unknown bool
	}
	rows := []row{
		{"a 502 HTML page from a proxy", fakeapi.Reply{Status: 502, Header: html,
			Raw: []byte("<html><body>" + marker + " Bad Gateway</body></html>")}, "get", 502, "not JSON", false},
		{"a 500 JSON body without an error member", fakeapi.Reply{Status: 500,
			Raw: []byte(`{"message":"` + marker + `"}`)}, "get", 500, "not Gray's error format", false},
		{"an envelope with an empty code", fakeapi.Reply{Status: 400,
			Raw: []byte(`{"error":{"code":"","message":"` + marker + `"}}`)}, "get", 400, "no code", false},
		{"an envelope without a message", fakeapi.Reply{Status: 400,
			Raw: []byte(`{"error":{"code":"` + marker + `"}}`)}, "get", 400, "no message", false},
		{"an error that is not JSON though it says so", fakeapi.Reply{Status: 500,
			Raw: []byte(marker)}, "get", 500, "not JSON", false},
		{"a 200 with Content-Type text/html", fakeapi.Reply{Status: 200, Header: html,
			Raw: []byte(`{"title":"` + marker + `"}`)}, "get", 200, "not JSON", false},
		{"a 200 with truncated JSON", fakeapi.Reply{Status: 200,
			Raw: []byte(`{"title":"` + marker)}, "get", 200, "cut short", false},
		{"a 200 with JSON followed by more", fakeapi.Reply{Status: 200,
			Raw: []byte(`{"title":"a"} {"title":"` + marker + `"}`)}, "get", 200, "more after", false},
		{"a 200 with JSON followed by garbage", fakeapi.Reply{Status: 200,
			Raw: []byte(`{"title":"a"}` + marker)}, "get", 200, "more after", false},
		{"a 200 null where a list is expected", fakeapi.Reply{Status: 200, Raw: []byte("null\n")},
			"list", 200, "not a list", false},
		{"a 200 object where a list is expected", fakeapi.Reply{Status: 200, Raw: []byte(`{"x":"` + marker + `"}`)},
			"list", 200, "not a list", false},
		{"a 200 null where an object is expected", fakeapi.Reply{Status: 200, Raw: []byte("null")},
			"get", 200, "not an object", false},
		{"a 200 of the wrong shape", fakeapi.Reply{Status: 200, Raw: []byte(`{"priority":"` + marker + `"}`)},
			"get", 200, "shape", false},
		{"a 200 with an empty body", fakeapi.Reply{Status: 200, Raw: []byte{}}, "get", 200, "no body", false},
		{"a 200 body over MaxBody", fakeapi.Reply{Status: 200,
			Raw: []byte(`{"title":"` + strings.Repeat(marker, 100) + `"}`)}, "get", 200, "larger than 1 KiB", false},
		{"an error body over MaxBody", fakeapi.Reply{Status: 500,
			Raw: []byte(`{"error":{"code":"X","message":"` + strings.Repeat(marker, 100) + `"}}`)}, "get", 500, "larger than 1 KiB", false},
		{"a 200 with a body where 204 is expected", fakeapi.Reply{Status: 200,
			Raw: []byte(`{"x":"` + marker + `"}`)}, "delete", 200, "where none was expected", true},
		{"a 204 where a body is expected", fakeapi.NoContent(), "get", 204, "no body", false},
		{"a 201 where 200 is expected", fakeapi.Reply{Status: 201, Raw: []byte(taskJSON)}, "get", 201, "unexpected status", false},
		{"a 200 holding the error envelope", fakeapi.Reply{Status: 200,
			Raw: []byte(`{"error":{"code":"NOT_FOUND","message":"` + marker + `"}}`)}, "get", 200, "error", false},
		{"a 200 empty object", fakeapi.Reply{Status: 200, Raw: []byte(`{}`)}, "get", 200, "no id", false},
		{"a 200 whose id is zero", fakeapi.Reply{Status: 200,
			Raw: []byte(strings.Replace(taskJSON, "a3f9c2e0-0000-4000-8000-000000000001", "00000000-0000-0000-0000-000000000000", 1))},
			"get", 200, "no id", false},
	}
	// A write that is not repeatable, answered with a success that cannot be
	// read, or with a server error that is not Gray's (a gateway's page),
	// may have been applied. A 4xx that is not Gray's is a proxy's or a
	// firewall's refusal before the server: it was not.
	writes := []struct {
		name   string
		reply  fakeapi.Reply
		status int
		reason string
	}{
		{"a 200 cut short", fakeapi.Reply{Status: 200, Raw: []byte(`{"title":"` + marker)}, 200, "cut short"},
		{"a 200 that is not JSON", fakeapi.Reply{Status: 200, Header: html, Raw: []byte("<p>" + marker)}, 200, "not JSON"},
		{"a 200 over MaxBody", fakeapi.Reply{Status: 200,
			Raw: []byte(`{"title":"` + strings.Repeat(marker, 100) + `"}`)}, 200, "larger than 1 KiB"},
		{"a 200 empty object", fakeapi.Reply{Status: 200, Raw: []byte(`{}`)}, 200, "no id"},
		{"a 200 holding the error envelope", fakeapi.Reply{Status: 200,
			Raw: []byte(`{"error":{"code":"VALIDATION_ERROR","message":"` + marker + `"}}`)}, 200, "error"},
		{"a 502 gateway page", fakeapi.Reply{Status: 502, Header: html, Raw: []byte("<h1>" + marker)}, 502, "not JSON"},
		{"a 503 that is not the envelope", fakeapi.Reply{Status: 503, Header: html, Raw: []byte(marker)}, 503, "not JSON"},
		{"a 504 gateway timeout", fakeapi.Reply{Status: 504, Header: html, Raw: []byte(marker)}, 504, "not JSON"},
		{"a 500 JSON that is not the envelope", fakeapi.Reply{Status: 500, Raw: []byte(`{"message":"` + marker + `"}`)}, 500, "not Gray's error format"},
		{"a 500 error body over MaxBody", fakeapi.Reply{Status: 500,
			Raw: []byte(`{"error":{"code":"X","message":"` + strings.Repeat(marker, 100) + `"}}`)}, 500, "larger than 1 KiB"},
	}
	for _, w := range writes {
		for _, call := range []string{"create", "move", "delete"} {
			status, reason := w.status, w.reason
			if call == "delete" && status == 200 {
				// A delete expects 204 and no body: any 200 is wrong.
				reason = ""
			}
			rows = append(rows, row{w.name + " to a " + call, w.reply, call, status, reason, true})
		}
		rows = append(rows, row{w.name + " to a get", w.reply, "get", w.status, w.reason, false})
	}
	for _, refusal := range []struct {
		name   string
		status int
	}{{"a proxy's 403 page", 403}, {"a proxy's 413 page", 413}, {"a 404 page from elsewhere", 404}} {
		reply := fakeapi.Reply{Status: refusal.status, Header: html, Raw: []byte("<p>" + marker)}
		for _, call := range []string{"create", "move", "delete"} {
			rows = append(rows, row{refusal.name + " to a " + call, reply, call, refusal.status, "not JSON", false})
		}
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			h := newHarness(t, func(o *Options) { o.MaxBody = 1 << 10 })
			var err error
			switch row.call {
			case "get":
				h.fake.Reply("GET", "/api/v1/tasks/a3f9", row.reply)
				_, err = h.c.GetTask(context.Background(), "a3f9")
			case "list":
				h.fake.Reply("GET", "/api/v1/tasks", row.reply)
				_, err = h.c.ListTasks(context.Background(), wire.TaskListParams{})
			case "delete":
				h.fake.Reply("DELETE", "/api/v1/tasks/a3f9", row.reply)
				err = h.c.DeleteTask(context.Background(), "a3f9")
			case "create":
				h.fake.Reply("POST", "/api/v1/tasks", row.reply)
				_, err = h.c.CreateTask(context.Background(), wire.TaskCreate{Title: "Buy milk"})
			case "move":
				h.fake.Reply("POST", "/api/v1/tasks/a3f9/move", row.reply)
				_, err = h.c.MoveTask(context.Background(), "a3f9", wire.MoveRequest{ProjectID: fakeapi.Work.ID})
			}
			var re *ResponseError
			require.ErrorAs(t, err, &re)
			assert.Equal(t, row.status, re.Status)
			assert.Equal(t, "fake-1", re.RequestID)
			assert.Contains(t, re.Reason, row.reason)
			assert.Contains(t, err.Error(), strconv.Itoa(row.status))
			assert.Contains(t, err.Error(), row.reason)
			assert.NotContains(t, err.Error(), marker)
			assert.Equal(t, row.unknown, re.MayHaveApplied)
			assert.Equal(t, row.unknown, errors.Is(err, ErrOutcomeUnknown), "outcome unknown")
			assert.Equal(t, 1, h.requests(), "an answer that is not Gray's is never retried")
		})
	}

	t.Run("the connection closed mid-body", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			conn, buf, err := http.NewResponseController(w).Hijack()
			if err != nil {
				return
			}
			fmt.Fprintf(buf, "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: 500\r\n\r\n{\"title\":\"%s", marker)
			_ = buf.Flush()
			_ = conn.Close()
		}))
		defer srv.Close()
		for _, create := range []bool{false, true} {
			c := New(testOptions(t, srv.URL, newTokens(t), &sleeps{}))
			var err error
			if create {
				_, err = c.CreateTask(context.Background(), wire.TaskCreate{Title: "x"})
			} else {
				_, err = c.GetTask(context.Background(), "a3f9")
			}
			var te *TransportError
			require.ErrorAs(t, err, &te)
			assert.False(t, te.Timeout)
			assert.Equal(t, create, te.MayHaveApplied, "the server answered, so a create may have happened")
			assert.NotContains(t, err.Error(), marker)
		}
	})

	t.Run("an endless body is read no further than MaxBody", func(t *testing.T) {
		body := &endless{limit: 1 << 20}
		rt := roundTrip(func(r *http.Request) (*http.Response, error) {
			resp := memAnswer(r, 200, "")
			resp.ContentLength = -1
			resp.Body = io.NopCloser(body)
			return resp, nil
		})
		o := memOptions(t, newTokens(t), rt)
		o.MaxBody = 1 << 10
		_, err := New(o).GetTask(context.Background(), "a3f9")
		var re *ResponseError
		require.ErrorAs(t, err, &re)
		assert.Contains(t, re.Reason, "larger than 1 KiB")
		assert.LessOrEqual(t, body.read, int64(1<<10+512), "the client stops reading once the body is over the cap")
	})

	t.Run("a declared length over MaxBody is refused unread", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Content-Length", strconv.Itoa(64<<20))
			w.WriteHeader(http.StatusOK)
			// The body never comes; the client must not wait for it.
		}))
		defer srv.Close()
		_, err := New(testOptions(t, srv.URL, newTokens(t), &sleeps{})).GetTask(context.Background(), "a3f9")
		var re *ResponseError
		require.ErrorAs(t, err, &re)
		assert.Contains(t, re.Reason, "larger than 32 MiB")
	})
}

func TestNewerClientThanServerIsExplained(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.fake.Reply("GET", "/api/v1/tasks/a3f9",
		fakeapi.Err(400, "VALIDATION_ERROR", "Invalid request body", nil),
		fakeapi.Err(400, "VALIDATION_ERROR", "Invalid request parameters",
			map[string][]string{"sort": {"not a parameter of this request"}}),
		fakeapi.Err(400, "VALIDATION_ERROR", "Invalid request parameters",
			map[string][]string{"sort": {"not a parameter of this request"}, "colour": {"not a parameter of this request"}}),
		fakeapi.Err(400, "VALIDATION_ERROR", "Invalid request", map[string][]string{"due_date": {"must be in the future"}}),
		fakeapi.Err(400, "VALIDATION_ERROR", "Invalid request parameters",
			map[string][]string{"limit": {"limit must be a whole number"}}),
		fakeapi.Err(405, "VALIDATION_ERROR", "Method not allowed", nil),
		fakeapi.Err(404, "NOT_FOUND", "Not found", nil),
	)
	hint := func() string {
		_, err := h.c.GetTask(ctx, "a3f9")
		var ae *APIError
		require.ErrorAs(t, err, &ae)
		return ae.Hint()
	}

	body := hint()
	assert.Contains(t, body, "The server could not read this request.")
	assert.Contains(t, body, "If this gray is newer than the server")
	assert.Contains(t, hint(), "parameter sort.")
	assert.Contains(t, hint(), "parameters colour and sort.")
	assert.Empty(t, hint(), "a rule's refusal is no version skew")
	assert.Empty(t, hint(), "a bad value is no version skew")
	assert.Contains(t, hint(), "If this gray is newer than the server", "405")
	assert.Empty(t, hint())
}

func TestTransportErrorsNameOnlyTheServer(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := l.Addr().String()
	require.NoError(t, l.Close()) // nothing listens there now

	var log bytes.Buffer
	ts := newTokens(t)
	c := New(testOptions(t, "http://"+addr, ts, &sleeps{}, func(o *Options) {
		o.Log = slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{Level: slog.LevelDebug}))
	}))
	where := "title = 'secret-where-" + randomHex(t, 8) + "'"
	for _, create := range []bool{false, true} {
		if create {
			_, err = c.CreateTask(context.Background(), wire.TaskCreate{Title: where})
		} else {
			_, err = c.ListTasks(context.Background(), wire.TaskListParams{Where: &where})
		}
		var te *TransportError
		require.ErrorAs(t, err, &te)
		assert.Equal(t, "http://"+addr, te.Server)
		assert.False(t, te.Timeout)
		assert.False(t, te.MayHaveApplied, "a connection that was never made sent nothing")
		assert.False(t, errors.Is(err, ErrOutcomeUnknown))
		msg := err.Error()
		assert.Contains(t, msg, "http://"+addr)
		assert.NotContains(t, msg, "/api/v1", "the error names the server, not the request")
		for _, secret := range []string{"secret-where", url.QueryEscape(where), "where", "?",
			ts.token, testTimezone, "Bearer"} {
			assert.NotContains(t, msg, secret)
			assert.NotContains(t, log.String(), secret)
		}
		var ue *url.Error
		assert.False(t, errors.As(err, &ue), "the *url.Error, which holds the URL, is not kept")
	}
}

func TestTokenNeverInAnError(t *testing.T) {
	// A server that echoes the token back, in every place an error carries
	// the server's text.
	echo := func(w http.ResponseWriter, r *http.Request) {
		tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		w.Header().Set("X-Request-Id", "id-"+tok)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/tasks/api":
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprintf(w, `{"error":{"code":"VALIDATION_ERROR","message":"bad token %s","fields":{"%s":["%s is not a parameter of this request"],"sort":["not a parameter of this request %s"]}}}`,
				tok, tok, tok, tok)
		case "/api/v1/tasks/response":
			w.WriteHeader(http.StatusBadGateway)
			fmt.Fprintf(w, "<html>%s</html>", tok)
		case "/api/v1/tasks/header":
			// A header line net/http cannot read, which its error quotes.
			conn, buf, err := http.NewResponseController(w).Hijack()
			if err == nil {
				fmt.Fprintf(buf, "HTTP/1.1 200 OK\r\n%s\x1b\r\n\r\n", tok)
				_ = buf.Flush()
				_ = conn.Close()
			}
		case "/api/v1/tasks/renew":
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprintf(w, `{"error":{"code":"UNAUTHORIZED","message":"refused %s"}}`, tok)
		default:
			conn, _, err := http.NewResponseController(w).Hijack()
			if err == nil {
				_ = conn.Close()
			}
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(echo))
	defer srv.Close()
	var log bytes.Buffer
	ts := newTokens(t)
	c := New(testOptions(t, srv.URL, ts, &sleeps{}, func(o *Options) {
		o.Log = slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{Level: slog.LevelDebug}))
	}))
	for _, ref := range []string{"api", "response", "renew", "header", "transport"} {
		_, err := c.GetTask(context.Background(), ref)
		require.Error(t, err, ref)
		var shown []string
		shown = append(shown, err.Error(), fmt.Sprintf("%v", err), fmt.Sprintf("%+v", err), fmt.Sprintf("%#v", err))
		var ae *APIError
		if errors.As(err, &ae) {
			shown = append(shown, ae.Message, ae.Hint(), ae.RequestID, fmt.Sprint(ae.Fields))
			assert.Contains(t, ae.Message, "[redacted]")
		}
		var re *ResponseError
		if errors.As(err, &re) {
			shown = append(shown, re.Reason, re.RequestID)
		}
		var te *TransportError
		if errors.As(err, &te) {
			shown = append(shown, te.Err.Error())
			if ref == "header" {
				assert.Contains(t, te.Err.Error(), "[redacted]", "the quoted line is redacted")
			}
		}
		for _, s := range shown {
			assert.NotContains(t, s, ts.token, ref)
			assert.NotContains(t, s, ts.renewed, ref)
		}
	}
	assert.NotContains(t, log.String(), ts.token)
	assert.NotContains(t, log.String(), ts.renewed)
}

func TestServerTextIsCleaned(t *testing.T) {
	h := newHarness(t)
	evil := "\x1b]0;pwned\x07 \u202eevil\u009b2J\r\nerror: forged\tline"
	h.fake.Reply("GET", "/api/v1/tasks/a3f9", fakeapi.Reply{
		Status: 400,
		Header: http.Header{"X-Request-Id": {"id-\u202e" + strings.Repeat("x", 300)}},
		Body: map[string]any{"error": map[string]any{
			"code": "VALIDATION_\x1bERROR", "message": evil,
			"fields": map[string][]string{
				"task":       {"that reference matches 2 tasks; use more of the id:\na3f9 Buy \x1b[31mmilk\na3f8 " + evil},
				"bad\nfield": {"x"},
			},
		}},
	})
	_, err := h.c.GetTask(context.Background(), "a3f9")
	var ae *APIError
	require.ErrorAs(t, err, &ae)
	for _, s := range []string{ae.Error(), ae.Message, ae.Code, ae.RequestID} {
		assert.NotContains(t, s, "\x1b")
		assert.NotContains(t, s, "\x07")
		assert.NotContains(t, s, "\u009b")
		assert.NotContains(t, s, "\u202e")
		assert.NotContains(t, s, "\n")
		assert.NotContains(t, s, "\r")
		assert.NotContains(t, s, "\t")
	}
	// The CR LF before "error:" is one line break, so one space.
	assert.Equal(t, "\ufffd]0;pwned\ufffd \ufffdevil\ufffd2J error: forged line", ae.Message)
	// A field message keeps its lines, each clean: the candidates of an
	// ambiguous reference are one to a line.
	assert.Equal(t, []string{"that reference matches 2 tasks; use more of the id:\na3f9 Buy \ufffd[31mmilk\na3f8 " +
		"\ufffd]0;pwned\ufffd \ufffdevil\ufffd2J\nerror: forged line"}, ae.Fields["task"])
	assert.Equal(t, []string{"x"}, ae.Fields["bad field"])
	assert.Equal(t, "id-\ufffd"+strings.Repeat("x", 124), ae.RequestID, "cleaned, and cut to 128 characters")
}

// endless is a body that never ends: '{"title":"' and then 'a' for ever, or
// an error once limit bytes have been read, so that a client that reads it
// all fails rather than hangs.
type endless struct {
	read  int64
	limit int64
}

func (e *endless) Read(p []byte) (int, error) {
	if e.read >= e.limit {
		return 0, errors.New("endless: read past the limit")
	}
	for i := range p {
		p[i] = 'a'
	}
	if e.read == 0 && len(p) >= 10 {
		copy(p, `{"title":"`)
	}
	e.read += int64(len(p))
	return len(p), nil
}

func TestServerTextIsCut(t *testing.T) {
	// No string the server sends reaches an error longer than a few KiB, cut
	// between characters, never inside one, and marked as cut.
	h := newHarness(t)
	long := strings.Repeat("é", 50_000) // two bytes each
	h.fake.Reply("GET", "/api/v1/tasks/a3f9", fakeapi.Reply{Status: 400, Raw: []byte(
		`{"error":{"code":"` + strings.Repeat("C", 20_000) + `","message":"` + long + `","fields":{"` +
			strings.Repeat("f", 20_000) + `":["` + long + `"]}}}`)})
	_, err := h.c.GetTask(context.Background(), "a3f9")
	var ae *APIError
	require.ErrorAs(t, err, &ae)
	cut := []string{ae.Code, ae.Message, err.Error()}
	for name, msgs := range ae.Fields {
		cut = append(cut, name)
		cut = append(cut, msgs...)
	}
	require.Len(t, cut, 5)
	for _, s := range cut {
		assert.LessOrEqual(t, len(s), maxServerText+len(cutMarker))
		assert.True(t, utf8.ValidString(s))
		assert.True(t, strings.HasSuffix(s, cutMarker), "%.40q…", s)
	}
	assert.Equal(t, strings.Repeat("é", 10), ae.Message[:20], "the start is kept")
}
