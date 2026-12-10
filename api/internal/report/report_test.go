package report

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/httpx"
	"github.com/eswan18/gray/api/internal/report/reporttest"
	"github.com/eswan18/gray/api/internal/testlog"
)

// clock is a test's clock, moved by hand.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func newClock() *clock { return &clock{now: time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)} }

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) Add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

const appBase = "https://app.example.test"

// newReporter is a Reporter sending to a fake ingest, on c.
func newReporter(t *testing.T, in *reporttest.Ingest, c *clock) *Reporter {
	t.Helper()
	dsn, err := ParseDSN(in.DSN())
	require.NoError(t, err)
	r := New(Options{DSN: dsn, Version: "abc1234", Environment: "test", AppBaseURL: appBase, Now: c.Now})
	t.Cleanup(func() { r.Close(context.Background()) })
	return r
}

// drain closes r and waits for its queue to be sent.
func drain(t *testing.T, r *Reporter) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	r.Close(ctx)
	select {
	case <-r.stopped:
	default:
		t.Fatal("the queue did not drain within a minute")
	}
}

// payload is the one item of env, decoded.
func payload(t *testing.T, env reporttest.Envelope) map[string]any {
	t.Helper()
	require.Len(t, env.Items, 1)
	return env.Items[0].JSON(t)
}

func TestParseDSN(t *testing.T) {
	for _, c := range []struct {
		raw, endpoint string
	}{
		{"https://k3y@o1.ingest.example.io/12", "https://o1.ingest.example.io/api/12/envelope/"},
		{"https://k3y:old@sentry.example.com/prefix/7/", "https://sentry.example.com/prefix/api/7/envelope/"},
		{"https://k3y@Sentry.Example.com:8443/9", "https://sentry.example.com:8443/api/9/envelope/"},
		{"http://k3y@127.0.0.1:5000/42", "http://127.0.0.1:5000/api/42/envelope/"},
		{"http://k3y@localhost/42", "http://localhost/api/42/envelope/"},
	} {
		d, err := ParseDSN(c.raw)
		require.NoError(t, err, c.raw)
		assert.Equal(t, c.endpoint, d.Endpoint())
		assert.Equal(t, "Sentry sentry_version=7, sentry_client=x/1, sentry_key=k3y", d.auth("x/1"))
	}
	for _, raw := range []string{
		"", "nonsense", "https://sentry.example.com/1", "https://@sentry.example.com/1",
		"http://k3y@sentry.example.com/1", "ftp://k3y@sentry.example.com/1", "https://k3y@sentry.example.com/",
		"https://k3y@sentry.example.com/abc", "https://k3y@sentry.example.com/0", "https://k3y@sentry.example.com/1?x=y",
		"https://k%20y@sentry.example.com/1", "https://k3y@:443/1", "https://k3y@sentry.example.com:0/1",
	} {
		_, err := ParseDSN(raw)
		require.Error(t, err, raw)
		if strings.Contains(raw, "k3y") {
			assert.NotContains(t, err.Error(), "k3y")
		}
	}
}

// A DSN prints, logs and encodes without its key, by any verb.
func TestADSNNeverShowsItsKey(t *testing.T) {
	d, err := ParseDSN("https://SECRETKEY0@sentry.example.com/5")
	require.NoError(t, err)
	var outs []string
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%d"} {
		outs = append(outs, fmt.Sprintf(verb, d), fmt.Sprintf(verb, &d), fmt.Sprintf(verb, struct{ D DSN }{d}))
	}
	var js bytes.Buffer
	slog.New(slog.NewJSONHandler(&js, nil)).Info("x", "dsn", d)
	b, err := json.Marshal(struct{ D DSN }{d})
	require.NoError(t, err)
	outs = append(outs, js.String(), string(b))
	for _, o := range outs {
		assert.NotContains(t, o, "SECRETKEY0", o)
	}
	assert.Contains(t, d.String(), "sentry.example.com")
}

// An envelope is a header line, an item's header line with the payload's
// length, and the payload, as Sentry's developer documentation gives it.
func TestEnvelopeShape(t *testing.T) {
	in, c := reporttest.New(t), newClock()
	r := newReporter(t, in, c)
	r.serverError(context.Background(), "ops: database error", nil)
	drain(t, r)
	got := in.WaitFor(t, 1)
	require.Len(t, got, 1)
	env := got[0]
	assert.Equal(t, "application/x-sentry-envelope", env.ContentType)
	lines := strings.SplitN(string(env.Raw), "\n", 3)
	require.Len(t, lines, 3)
	var header map[string]any
	require.NoError(t, json.Unmarshal([]byte(lines[0]), &header))
	assert.Equal(t, "2026-12-07T12:00:00.000Z", header["sent_at"])
	assert.Equal(t, map[string]any{"name": "gray.server", "version": "abc1234"}, header["sdk"])
	assert.NotContains(t, lines[0], in.Key(), "the key goes in the header, not the body")
	assert.Regexp(t, `^\{"type":"event","length":\d+\}$`, lines[1])
	ev := payload(t, env)
	assert.Equal(t, header["event_id"], ev["event_id"])
	assert.Regexp(t, `^[0-9a-f]{32}$`, ev["event_id"])
	assert.Equal(t, "gray@abc1234", ev["release"])
	assert.Equal(t, "test", ev["environment"])
	assert.Equal(t, "go", ev["platform"])
	assert.Equal(t, "error", ev["level"])
	assert.Equal(t, map[string]any{"formatted": "ops: database error"}, ev["message"])
	assert.Equal(t, "unmatched", ev["transaction"])
}

// The sentinels: things that must never leave, each unlike anything an
// event holds.
var sentinels = []string{
	"TITLE-SENTINEL", "DESCRIPTION-SENTINEL", "FILTER-SENTINEL", "SQLTEXT-SENTINEL",
	"sentinel.person@example.org", "TOKEN-SENTINEL", "COOKIE-SENTINEL", "QUERY-SENTINEL",
	"PATH-SENTINEL", "PGMESSAGE-SENTINEL", "ERRTEXT-SENTINEL", "PANICVALUE-SENTINEL",
	"CAUSE-SENTINEL", "SUB-SENTINEL", "HEADER-SENTINEL", "pageaddress.example",
	"0b7e2f44-91c1-4b8a-8a51-3c2d9e6f7a20", "WHO-SENTINEL",
}

type sentinelError struct{ cause error }

func (e sentinelError) Error() string { return "ERRTEXT-SENTINEL TITLE-SENTINEL: " + e.cause.Error() }
func (e sentinelError) Unwrap() error { return e.cause }

// Nothing a test stuffs into a log record, a browser's report or a feedback
// but the feedback's own message reaches the ingest's bytes, and every tag
// is a named one.
func TestNothingForbiddenLeaves(t *testing.T) {
	in, c := reporttest.New(t), newClock()
	r := newReporter(t, in, c)

	// A server record, inside a request, with every attribute the logs
	// may carry and some they must not.
	h := httpx.Recover(httpx.RequestID(httpx.Logging(httpx.Routed("POST /api/v1/tasks/{ref}/complete",
		http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			httpx.NoteAccount(req.Context(), "acct-tag")
			r.serverError(req.Context(), "ops: database error", []slog.Attr{
				slog.String("op", "complete task"), slog.String("sqlstate", "23514"),
				slog.String("constraint", "tasks_title_length"), slog.String("table", "tasks"),
				slog.String("path", "/api/v1/tasks/PATH-SENTINEL/complete?q=QUERY-SENTINEL"),
				slog.Any("error", sentinelError{errors.New("CAUSE-SENTINEL PGMESSAGE-SENTINEL")}),
				slog.String("panic", "PANICVALUE-SENTINEL"), slog.String("sub", "SUB-SENTINEL"),
				slog.String("task_id", "0b7e2f44-91c1-4b8a-8a51-3c2d9e6f7a20"),
				slog.String("filter", "title = 'FILTER-SENTINEL'"), slog.String("sql", "SELECT SQLTEXT-SENTINEL"),
				slog.String("email", "sentinel.person@example.org"), slog.String("token", "TOKEN-SENTINEL"),
				slog.String("cookie", "COOKIE-SENTINEL"), slog.String("header", "HEADER-SENTINEL"),
				slog.String("code", "free text TITLE-SENTINEL that is not a tag's shape!"),
			})
			w.WriteHeader(http.StatusNoContent)
		})))))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("POST", "/api/v1/tasks/PATH-SENTINEL/complete?q=QUERY-SENTINEL", nil))

	// A browser's report built from a title, with a stack through the page.
	_, sent := r.Browser(context.Background(), BrowserError{
		Kind: "error", Name: "TypeError TITLE-SENTINEL",
		Message: `Cannot read "TITLE-SENTINEL DESCRIPTION-SENTINEL and more words" at https://pageaddress.example/?q=QUERY-SENTINEL ` +
			"for sentinel.person@example.org id 0b7e2f44-91c1-4b8a-8a51-3c2d9e6f7a20\nCAUSE-SENTINEL on the next line",
		Stack: "TypeError: TITLE-SENTINEL\n    at TITLE-SENTINEL (" + appBase + "/assets/index-abc.js?q=QUERY-SENTINEL:1:200)\n" +
			"    at ok (https://pageaddress.example/PATH-SENTINEL.js:3:4)\n    at chrome-extension://abc/TOKEN-SENTINEL.js:1:1",
		Screen: "/task/PATH-SENTINEL", Layout: "COOKIE-SENTINEL", Reference: "not-an-id-SENTINEL",
		UserAgent: "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) HEADER-SENTINEL Chrome/131.0.0.0 Safari/537.36",
	}, "WHO-SENTINEL", "acct-tag")
	require.True(t, sent)

	// A feedback whose context says too much; its message is the writer's
	// own, and is sent.
	err := r.SendFeedback(context.Background(), Feedback{
		Kind: "bug", Message: "The list jumps when I tick a task.", Client: "web",
		Screen: "/projects/PATH-SENTINEL", Layout: "phone", Reference: "SUB-SENTINEL",
		UserAgent: "HEADER-SENTINEL Firefox/133.0", Who: "WHO-SENTINEL", Account: "acct-tag", Username: "someone",
	})
	require.NoError(t, err)

	drain(t, r)
	got := in.Envelopes()
	require.Len(t, got, 3)
	for _, env := range got {
		for _, s := range sentinels {
			assert.NotContains(t, string(env.Raw), s)
		}
		ev := payload(t, env)
		for name := range ev["tags"].(map[string]any) {
			assert.True(t, tagNames[name], "the tag %q is not named", name)
		}
		for key := range ev {
			assert.Contains(t, []string{"event_id", "timestamp", "platform", "level", "logger", "release",
				"environment", "transaction", "message", "exception", "tags", "fingerprint", "user", "contexts", "sdk"}, key)
		}
	}

	byKind := map[string]reporttest.Envelope{}
	for _, env := range got {
		ev := payload(t, env)
		byKind[env.Items[0].Type()+"/"+ev["platform"].(string)] = env
	}
	require.Len(t, byKind, 3)
	server := payload(t, byKind["event/go"])
	assert.Equal(t, map[string]any{"route": "POST /api/v1/tasks/{ref}/complete", "op": "complete task",
		"sqlstate": "23514", "constraint": "tasks_title_length", "table": "tasks",
		"error_type": "*errors.errorString", "request_id": server["tags"].(map[string]any)["request_id"]}, server["tags"])
	assert.Equal(t, map[string]any{"id": "acct-tag"}, server["user"])

	browser := payload(t, byKind["event/javascript"])
	ex := browser["exception"].(map[string]any)["values"].([]any)[0].(map[string]any)
	assert.Equal(t, "Error", ex["type"])
	assert.Equal(t, `Cannot read "<text>" at <url> for <email> id <id>`, ex["value"])
	frames := ex["stacktrace"].(map[string]any)["frames"].([]any)
	require.Len(t, frames, 3)
	assert.Equal(t, map[string]any{"filename": "<other>", "in_app": false}, frames[0])
	assert.Equal(t, map[string]any{"filename": "/assets/index-abc.js", "abs_path": "app:///assets/index-abc.js",
		"lineno": float64(1), "colno": float64(200), "in_app": true}, frames[2], "a name that is not a plain name is dropped")
	assert.Equal(t, map[string]any{"screen": "other", "mechanism": "onerror", "browser": "Chrome 131", "os": "macOS"},
		browser["tags"])

	feedback := payload(t, byKind["feedback/other"])
	assert.Equal(t, map[string]any{"feedback": map[string]any{"message": "The list jumps when I tick a task.", "name": "someone"}},
		feedback["contexts"])
	assert.Equal(t, map[string]any{"kind": "bug", "client": "web", "screen": "other", "layout": "phone",
		"browser": "Firefox 133", "os": "other"}, feedback["tags"])
	assert.Equal(t, map[string]any{"id": "acct-tag", "username": "someone"}, feedback["user"])
}

// Only records at ERROR or above become events: not the request line,
// nor the reporter's own lines, nor a warning.
func TestLogHandlerChoosesItsRecords(t *testing.T) {
	in, c := reporttest.New(t), newClock()
	r := newReporter(t, in, c)
	var buf bytes.Buffer
	logger := slog.New(httpx.RequestIDHandler(LogHandler(slog.NewJSONHandler(&buf, nil), r)))
	logger.Error("http request", "status", 500)
	logger.Error("report: something of its own")
	logger.Warn("ops: a statement ran out of time")
	logger.Info("starting")
	logger.With("op", "list tasks").WithGroup("g").Error("ops: the filter parser failed", "sqlstate", "XX000")
	drain(t, r)
	got := in.Envelopes()
	require.Len(t, got, 1)
	ev := payload(t, got[0])
	assert.Equal(t, map[string]any{"formatted": "ops: the filter parser failed"}, ev["message"])
	assert.Equal(t, map[string]any{"route": "unmatched", "op": "list tasks"}, ev["tags"], "an attribute in a group is not read")
	assert.Equal(t, 5, strings.Count(buf.String(), "\n"), "every line still reaches the log")

	// Off, the handler is the one it was given.
	inner := slog.NewJSONHandler(&buf, nil)
	assert.Same(t, inner, LogHandler(inner, nil))
}

// A panic's event carries its type and its stack's frames, oldest first,
// with the arguments' words dropped; never the panic's value.
func TestAPanicsStackBecomesFrames(t *testing.T) {
	stack := "goroutine 7 [running]:\n" +
		"runtime/debug.Stack()\n\t/usr/local/go/src/runtime/debug/stack.go:26 +0x5e\n" +
		"github.com/eswan18/gray/api/internal/httpx.Recover.func1.1()\n\t/build/api/internal/httpx/middleware.go:191 +0x2a5\n" +
		"panic({0x1031e1f20?, 0x14000188120?})\n\t/usr/local/go/src/runtime/panic.go:860 +0x12c\n" +
		"github.com/eswan18/gray/api/internal/ops.(*Ops).CreateTask(0x14000a1c000, {0x1032, 0x140})\n" +
		"\tgithub.com/eswan18/gray/api/internal/ops/tasks.go:88 +0x44\n" +
		"created by net/http.(*Server).Serve in goroutine 1\n\t/usr/local/go/src/net/http/server.go:3454 +0x3d8\n"
	frames := goFrames(stack)
	require.Len(t, frames, 5)
	assert.Equal(t, frame{Function: "net/http.(*Server).Serve", Filename: "net/http/server.go", Lineno: 3454}, frames[0])
	assert.Equal(t, frame{Function: "github.com/eswan18/gray/api/internal/ops.(*Ops).CreateTask",
		Filename: "github.com/eswan18/gray/api/internal/ops/tasks.go", Lineno: 88, InApp: true}, frames[1])
	assert.Equal(t, frame{Function: "panic", Filename: "runtime/panic.go", Lineno: 860}, frames[2])
	assert.Equal(t, "middleware.go", frames[3].Filename, "a path outside the module and Go's own is its base name")
	assert.Equal(t, "runtime/debug.Stack", frames[4].Function)

	in, c := reporttest.New(t), newClock()
	r := newReporter(t, in, c)
	r.serverError(context.Background(), "httpx: panic in handler", []slog.Attr{
		slog.String("panic_type", "runtime.boundsError"), slog.String("panic", "PANICVALUE-SENTINEL"),
		slog.String("stack", stack)})
	drain(t, r)
	got := in.Envelopes()
	require.Len(t, got, 1)
	assert.NotContains(t, string(got[0].Raw), "PANICVALUE-SENTINEL")
	assert.NotContains(t, string(got[0].Raw), "0x14000a1c000")
	ex := payload(t, got[0])["exception"].(map[string]any)["values"].([]any)[0].(map[string]any)
	assert.Equal(t, "runtime.boundsError", ex["type"])
	assert.Len(t, ex["stacktrace"].(map[string]any)["frames"], 5)
}

func TestScrubMessage(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"Cannot read properties of undefined (reading 'title')", "Cannot read properties of undefined (reading 'title')"},
		{"Failed to fetch https://app.example/api/v1/tasks?where=x", "Failed to fetch <url>"},
		{"mail me at someone@example.com now", "mail me at <email> now"},
		{"task 1b4e28ba-2fa1-41d2-883f-0016d3cca427 gone", "task <id> gone"},
		{"hash deadbeefdeadbeef01 and 1234567 and 12345", "hash <hex> and <number> and 12345"},
		{`Bad "a quoted text that is longer than thirty chars" here`, `Bad "<text>" here`},
		{"line one\nline two", "line one"},
		{"bell\U00000007and\U0000200Bzero", "bellandzero"},
		{strings.Repeat("x", 500), strings.Repeat("x", 200)},
		{"", ""},
	} {
		assert.Equal(t, c.want, ScrubMessage(c.in), c.in)
	}
}

func TestBrowserFrames(t *testing.T) {
	r := &Reporter{appBase: appBase}
	chrome := "TypeError: x\n    at n (" + appBase + "/assets/index-3f9a.js:1:48213)\n" +
		"    at async Object.ok (" + appBase + "/assets/chunk-1.js:2:3)\n    at " + appBase + "/assets/index-3f9a.js:4:5\n" +
		"    at <anonymous>:1:1"
	got := r.browserFrames(chrome)
	require.Len(t, got, 4)
	assert.Equal(t, frame{Function: "n", Filename: "/assets/index-3f9a.js", AbsPath: "app:///assets/index-3f9a.js",
		Lineno: 1, Colno: 48213, InApp: true}, got[3])
	assert.Equal(t, "Object.ok", got[2].Function)
	assert.Equal(t, "", got[1].Function)
	assert.Equal(t, frame{Filename: "<other>"}, got[0])

	firefox := "n@" + appBase + "/assets/index-3f9a.js:1:48213\n@" + appBase + "/assets/index-3f9a.js#x:9:9\n"
	got = r.browserFrames(firefox)
	require.Len(t, got, 2)
	assert.Equal(t, "n", got[1].Function)
	assert.Equal(t, "/assets/index-3f9a.js", got[0].Filename)

	// An asset of another origin, or a path that climbs, is not this
	// app's.
	got = r.browserFrames("at f (https://elsewhere.example/assets/x.js:1:1)\nat g (" + appBase + "/assets/../secret.js:1:1)")
	require.Len(t, got, 2)
	for _, f := range got {
		assert.Equal(t, "<other>", f.Filename)
	}
}

func TestUserAgent(t *testing.T) {
	for _, c := range []struct{ ua, browser, os string }{
		{"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36", "Chrome 131", "macOS"},
		{"Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Mobile/15E148 Safari/604.1", "Safari 18", "iOS"},
		{"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36 Edg/131.0.0.0", "Edge 131", "Windows"},
		{"Mozilla/5.0 (X11; Linux x86_64; rv:133.0) Gecko/20100101 Firefox/133.0", "Firefox 133", "Linux"},
		{"Mozilla/5.0 (Linux; Android 14) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Mobile Safari/537.36", "Chrome 131", "Android"},
		{"gray/1.2.3", "other", "other"},
		{"", "other", "other"},
	} {
		b, o := userAgent(c.ua)
		assert.Equal(t, c.browser, b, c.ua)
		assert.Equal(t, c.os, o, c.ua)
	}
}

// A full queue drops what it cannot hold, never waiting; what it held is
// sent once the ingest answers; nothing is sent twice.
func TestTheQueueIsBoundedAndNeverRetries(t *testing.T) {
	in, c := reporttest.New(t), newClock()
	in.Hold()
	r := newReporter(t, in, c)
	r.enqueue(r.base("go", "error"), false)
	in.WaitFor(t, 1) // the goroutine holds the first, unanswered
	for range queueSize + 10 {
		r.enqueue(r.base("go", "error"), false)
	}
	assert.EqualValues(t, 10, r.Dropped())
	in.Release()
	drain(t, r)
	assert.Len(t, in.Envelopes(), queueSize+1)

	// A refusal is not sent again.
	in2 := reporttest.New(t)
	in2.Answer(http.StatusInternalServerError, nil)
	r2 := newReporter(t, in2, c)
	r2.enqueue(r2.base("go", "error"), false)
	drain(t, r2)
	assert.Len(t, in2.Envelopes(), 1)
}

// A 429 stops background sending for its Retry-After; what comes meanwhile
// is dropped, not held.
func TestA429Pauses(t *testing.T) {
	in, c := reporttest.New(t), newClock()
	in.Answer(http.StatusTooManyRequests, http.Header{"Retry-After": {"120"}})
	r := newReporter(t, in, c)
	r.enqueue(r.base("go", "error"), false)
	in.WaitFor(t, 1)
	waitUntil(t, func() bool { r.mu.Lock(); defer r.mu.Unlock(); return !r.pausedUntil.IsZero() })
	in.Answer(http.StatusOK, nil)
	r.enqueue(r.base("go", "error"), false)
	c.Add(119 * time.Second)
	r.enqueue(r.base("go", "error"), false)
	c.Add(2 * time.Second)
	r.enqueue(r.base("go", "error"), false)
	drain(t, r)
	assert.Len(t, in.Envelopes(), 2, "the first, refused, and the last, after the pause")

	r3 := &Reporter{now: c.Now}
	r3.pause(http.Header{"X-Sentry-Rate-Limits": {"60:error:organization, 3600::key"}})
	assert.Equal(t, c.Now().Add(time.Minute), r3.pausedUntil)
	r4 := &Reporter{now: c.Now}
	r4.pause(http.Header{"Retry-After": {"99999"}})
	assert.Equal(t, c.Now().Add(maxPause), r4.pausedUntil)
}

func waitUntil(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(time.Minute)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("the condition did not hold within a minute")
		}
		time.Sleep(time.Millisecond)
	}
}

// The caps (budget.go): the same server failure once an hour, 60 an hour
// and 70 a day in all; a person's browser errors 10 an hour and 20 a day,
// 30 a day in all.
func TestTheCaps(t *testing.T) {
	in, c := reporttest.New(t), newClock()
	r := newReporter(t, in, c)
	ctx := context.Background()
	attr := func(i int) []slog.Attr { return []slog.Attr{slog.String("sqlstate", fmt.Sprintf("X%04d", i))} }
	r.serverError(ctx, "ops: database error", attr(0))
	r.serverError(ctx, "ops: database error", attr(0))
	assert.EqualValues(t, 1, r.Capped(), "the same fingerprint again within the hour")
	for i := 1; i < 70; i++ {
		r.serverError(ctx, "ops: database error", attr(i))
	}
	assert.EqualValues(t, 1+10, r.Capped(), "60 an hour")
	c.Add(time.Hour)
	for i := 70; i < 90; i++ {
		r.serverError(ctx, "ops: database error", attr(i))
	}
	assert.EqualValues(t, 11+10, r.Capped(), "70 a day")

	before := r.Capped()
	for i := range 12 {
		_, ok := r.Browser(ctx, BrowserError{Kind: "error"}, "a", "")
		assert.Equal(t, i < 10, ok, "10 an hour for a person: %d", i)
	}
	c.Add(time.Hour)
	for i := range 12 {
		_, ok := r.Browser(ctx, BrowserError{Kind: "error"}, "a", "")
		assert.Equal(t, i < 10, ok, "20 a day for a person: %d", i)
	}
	for i := range 12 {
		_, ok := r.Browser(ctx, BrowserError{Kind: "error"}, "b", "")
		assert.Equal(t, i < 10, ok, "30 a day in all: %d", i)
	}
	assert.Equal(t, before+2+2+2, r.Capped())
	c.Add(24 * time.Hour)
	_, ok := r.Browser(ctx, BrowserError{Kind: "error"}, "a", "")
	assert.True(t, ok, "a new day")
	r.serverError(ctx, "ops: database error", attr(0))
	drain(t, r)
	// Every event the caps let through was sent, or lost to the full
	// queue: a burst of them at once outruns one sender.
	assert.EqualValues(t, 70+30+1+1, int64(len(in.Envelopes()))+r.Dropped())
}

// No amount of the browser's reports stops a server error being sent:
// their budgets are apart, and the browser's may not fill the queue's last
// serverReserve places.
func TestTheBrowserCannotSilenceTheServer(t *testing.T) {
	in, c := reporttest.New(t), newClock()
	in.Hold()
	r := newReporter(t, in, c)
	ctx := context.Background()
	// Every browser budget spent, by many people, while the queue is
	// stalled behind an unanswered send.
	r.serverError(ctx, "ops: database error", []slog.Attr{slog.String("sqlstate", "first")})
	in.WaitFor(t, 1)
	sentByBrowser := 0
	for i := range 200 {
		if _, ok := r.Browser(ctx, BrowserError{Kind: "error"}, fmt.Sprintf("p%d", i), ""); ok {
			sentByBrowser++
		}
	}
	assert.Equal(t, browserPerDay, sentByBrowser)
	assert.LessOrEqual(t, len(r.queue), queueSize-serverReserve, "the browser's leave the reserve free")
	for i := range serverReserve {
		r.serverError(ctx, "ops: database error", []slog.Attr{slog.String("sqlstate", fmt.Sprintf("S%d", i))})
	}
	in.Release()
	drain(t, r)
	server := 0
	for _, env := range in.Envelopes() {
		if payload(t, env)["platform"] == "go" {
			server++
		}
	}
	assert.Equal(t, 1+serverReserve, server, "every server error was sent")
}

// People are kept apart by their Gray user id, which every signed-in
// caller has, whether or not their account has a tag: two with no tag do
// not share a budget, one at its cap does not stop another, and a report
// with no one behind it is refused.
func TestEachPersonHasTheirOwnBudget(t *testing.T) {
	in, c := reporttest.New(t), newClock()
	r := newReporter(t, in, c)
	ctx := context.Background()
	for range browserPerPersonHour {
		_, ok := r.Browser(ctx, BrowserError{Kind: "error"}, "user-1", "")
		require.True(t, ok)
	}
	_, ok := r.Browser(ctx, BrowserError{Kind: "error"}, "user-1", "")
	assert.False(t, ok, "user-1 is at its cap")
	_, ok = r.Browser(ctx, BrowserError{Kind: "error"}, "user-2", "")
	assert.True(t, ok, "user-2, also without a tag, is not")
	_, ok = r.Browser(ctx, BrowserError{Kind: "error"}, "", "acct")
	assert.False(t, ok, "no one behind it")

	f := Feedback{Kind: "bug", Message: "x", Client: "cli"}
	for range feedbackPerPersonHr {
		f.Who = "cli-user"
		require.NoError(t, r.SendFeedback(ctx, f))
	}
	assert.ErrorIs(t, r.SendFeedback(ctx, f), ErrBusy, "the command line's caller is limited as itself")
	f.Who = "web-user"
	require.NoError(t, r.SendFeedback(ctx, f), "and another is not held up by it")
	f.Who = ""
	assert.ErrorIs(t, r.SendFeedback(ctx, f), ErrBusy, "no one behind it")

	// A person's day is well below the day's in all.
	c.Add(time.Hour)
	f.Who = "cli-user"
	for range feedbackPerPersonDay - feedbackPerPersonHr {
		require.NoError(t, r.SendFeedback(ctx, f))
	}
	c.Add(time.Hour)
	assert.ErrorIs(t, r.SendFeedback(ctx, f), ErrBusy, "10 a day for a person")
	f.Who = "web-user"
	require.NoError(t, r.SendFeedback(ctx, f), "the day's 20 are not spent by one")
	drain(t, r)
}

// Each map of keys is bounded: once full, windows that have ended are
// pruned, and a new key is refused only while every one is still running.
func TestTheMapsAreBounded(t *testing.T) {
	c := newClock()
	ws := newWindows(1, time.Hour)
	for i := range maxKeys {
		require.NotNil(t, ws.get(fmt.Sprint(i), c.Now()))
		ws.get(fmt.Sprint(i), c.Now()).take(c.Now())
	}
	assert.Nil(t, ws.get("one more", c.Now()), "full of running windows")
	c.Add(time.Hour)
	assert.NotNil(t, ws.get("one more", c.Now()), "the ended ones were pruned")
	assert.Len(t, ws.byKey, 1)
}

// A feedback is sent at once and says what became of it: taken, refused,
// unanswered, or over its budget.
func TestFeedbackTellsTheTruth(t *testing.T) {
	in, c := reporttest.New(t), newClock()
	r := newReporter(t, in, c)
	ctx := context.Background()
	f := Feedback{Kind: "idea", Message: "  Dark mode on the phone, please.\U0000202E  ", Client: "cli", CLIVersion: "1.4.0", Who: "u1", Account: "acct"}
	require.NoError(t, r.SendFeedback(ctx, f))
	ev := payload(t, in.Envelopes()[0])
	assert.Equal(t, "Dark mode on the phone, please.", ev["contexts"].(map[string]any)["feedback"].(map[string]any)["message"])
	assert.Equal(t, map[string]any{"kind": "idea", "client": "cli", "cli_version": "1.4.0"}, ev["tags"])
	assert.Equal(t, "info", ev["level"])

	in.Answer(http.StatusTooManyRequests, http.Header{"Retry-After": {"1"}})
	assert.ErrorIs(t, r.SendFeedback(ctx, f), ErrNotSent)
	in.Answer(http.StatusBadRequest, nil)
	assert.ErrorIs(t, r.SendFeedback(ctx, f), ErrNotSent)

	in.Answer(http.StatusOK, nil)
	in.Hold()
	short, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	assert.ErrorIs(t, r.SendFeedback(short, f), ErrNoAnswer, "sent, and no answer came")
	cancel()
	in.Release()

	require.NoError(t, r.SendFeedback(ctx, f), "the fifth this hour")
	assert.ErrorIs(t, r.SendFeedback(ctx, f), ErrBusy, "5 an hour for one account, refused and unanswered ones counted")
	c.Add(time.Hour)
	require.NoError(t, r.SendFeedback(ctx, f))

	// Nothing listening: not sent.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := l.Addr().String()
	require.NoError(t, l.Close())
	dsn, err := ParseDSN("http://k@" + addr + "/1")
	require.NoError(t, err)
	gone := New(Options{DSN: dsn, Now: c.Now})
	defer gone.Close(ctx)
	assert.ErrorIs(t, gone.SendFeedback(ctx, f), ErrNotSent)

	var off *Reporter
	assert.ErrorIs(t, off.SendFeedback(ctx, f), ErrOff)
	assert.False(t, off.On())
	_, sent := off.Browser(ctx, BrowserError{}, "u1", "")
	assert.False(t, sent)
	off.Close(ctx)
}

// With feedbackInFlight sends waiting on Sentry, another is BUSY at once.
func TestFeedbacksInFlightAreBounded(t *testing.T) {
	in, c := reporttest.New(t), newClock()
	r := newReporter(t, in, c)
	in.Hold()
	var wg sync.WaitGroup
	for i := range feedbackInFlight {
		wg.Go(func() {
			_ = r.SendFeedback(context.Background(), Feedback{Kind: "bug", Message: "x", Who: fmt.Sprint(i)})
		})
	}
	in.WaitFor(t, feedbackInFlight)
	assert.ErrorIs(t, r.SendFeedback(context.Background(), Feedback{Kind: "bug", Message: "x", Who: "z"}), ErrBusy)
	in.Release()
	wg.Wait()
}

// Close sends what is queued, then takes nothing more.
func TestCloseDrainsAndStops(t *testing.T) {
	in, c := reporttest.New(t), newClock()
	r := newReporter(t, in, c)
	for range 3 {
		r.enqueue(r.base("go", "error"), false)
	}
	drain(t, r)
	assert.Len(t, in.Envelopes(), 3)
	r.enqueue(r.base("go", "error"), false)
	r.Close(context.Background())
	assert.Len(t, in.Envelopes(), 3)
}

// A panic in a handler, recovered by httpx.Recover as the server's chain
// has it, reaches the ingest with its route, its type and its frames, the
// account's tag, and nothing of the panic's value or the request's path.
func TestARecoveredPanicIsReported(t *testing.T) {
	testlog.Keep(t)
	in, c := reporttest.New(t), newClock()
	r := newReporter(t, in, c)
	var buf testlog.Buffer
	slog.SetDefault(slog.New(httpx.RequestIDHandler(LogHandler(slog.NewJSONHandler(&buf, nil), r))))
	h := httpx.Recover(httpx.RequestID(httpx.Logging(httpx.Routed("GET /api/v1/tasks/{ref}",
		http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			httpx.NoteAccount(req.Context(), "acct-tag")
			panic("PANICVALUE-SENTINEL")
		})))))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/tasks/PATH-SENTINEL?q=QUERY-SENTINEL", nil))
	require.Equal(t, http.StatusInternalServerError, rec.Code)
	drain(t, r)
	got := in.Envelopes()
	require.Len(t, got, 1, "the panic's line, and not the request line")
	for _, s := range []string{"PANICVALUE-SENTINEL", "PATH-SENTINEL", "QUERY-SENTINEL"} {
		assert.NotContains(t, string(got[0].Raw), s)
	}
	ev := payload(t, got[0])
	assert.Equal(t, "GET /api/v1/tasks/{ref}", ev["transaction"])
	assert.Equal(t, map[string]any{"id": "acct-tag"}, ev["user"])
	tags := ev["tags"].(map[string]any)
	assert.Equal(t, "string", tags["panic_type"])
	assert.Equal(t, rec.Header().Get(httpx.RequestIDHeader), tags["request_id"])
	ex := ev["exception"].(map[string]any)["values"].([]any)[0].(map[string]any)
	frames := ex["stacktrace"].(map[string]any)["frames"].([]any)
	require.NotEmpty(t, frames)
	found := false
	for _, f := range frames {
		if fn, _ := f.(map[string]any)["function"].(string); strings.Contains(fn, "TestARecoveredPanicIsReported") {
			found = true
		}
	}
	assert.True(t, found, "the handler's own frame is among them")
}

// An owner's notice of a request for access carries the account's sub,
// username and note, and nothing else; it is user feedback, so it arrives
// as a person's feedback does.
func TestAnAccessNoticeCarriesOnlyTheAccount(t *testing.T) {
	in, c := reporttest.New(t), newClock()
	r := newReporter(t, in, c)
	sub := "5d1f9c2e-3b4a-4c6d-8e7f-a1b2c3d4e5f6"
	r.AccessRequest(AccessRequest{Sub: sub, Username: "newcomer", Note: "  Hi, it's Sam from the climbing gym.\n"})
	r.AccessRequest(AccessRequest{Sub: sub, Username: "", Note: ""})
	drain(t, r)
	got := in.Envelopes()
	require.Len(t, got, 2)
	for _, env := range got {
		assert.Equal(t, "feedback", env.Items[0].Type())
		ev := payload(t, env)
		for key := range ev {
			assert.Contains(t, []string{"event_id", "timestamp", "platform", "level", "logger", "release",
				"environment", "contexts", "tags", "user", "sdk"}, key)
		}
		assert.Equal(t, "gray-access", ev["logger"])
		assert.Equal(t, map[string]any{"kind": "access_request"}, ev["tags"])
	}
	first, second := payload(t, got[0]), payload(t, got[1])
	assert.Equal(t, map[string]any{"feedback": map[string]any{
		"message": "Request for access to Gray from newcomer (identity user id " + sub + ").\n\n" +
			"Hi, it's Sam from the climbing gym.",
		"name": "newcomer"}}, first["contexts"])
	assert.Equal(t, map[string]any{"id": sub, "username": "newcomer"}, first["user"])
	assert.Equal(t, map[string]any{"feedback": map[string]any{
		"message": "Request for access to Gray from an account with no username (identity user id " + sub + ")."}},
		second["contexts"])
	assert.Equal(t, map[string]any{"id": sub}, second["user"])
}

// The notices are bounded in a day, and an off reporter sends none and
// does not fail.
func TestAccessNoticesAreBounded(t *testing.T) {
	in, c := reporttest.New(t), newClock()
	r := newReporter(t, in, c)
	for range accessPerDay + 3 {
		r.AccessRequest(AccessRequest{Sub: "5d1f9c2e-3b4a-4c6d-8e7f-a1b2c3d4e5f6"})
	}
	assert.EqualValues(t, 3, r.Capped())
	c.Add(24 * time.Hour)
	r.AccessRequest(AccessRequest{Sub: "5d1f9c2e-3b4a-4c6d-8e7f-a1b2c3d4e5f6"})
	assert.EqualValues(t, 3, r.Capped(), "a new day")
	drain(t, r)
	assert.EqualValues(t, accessPerDay+1, int64(len(in.Envelopes()))+r.Dropped())

	var off *Reporter
	off.AccessRequest(AccessRequest{Sub: "5d1f9c2e-3b4a-4c6d-8e7f-a1b2c3d4e5f6"})
}
