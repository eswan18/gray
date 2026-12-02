package client

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/fakeapi"
	"github.com/eswan18/gray/api/internal/cli/prefs"
	"github.com/eswan18/gray/api/wire"
)

func TestRequestHeaders(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	for _, m := range methods() {
		h.fake.Reply(m.verb, m.path, m.ok)
		require.NoError(t, m.call(ctx, h.c), m.name)
	}
	for i, req := range h.fake.Requests() {
		m := methods()[i]
		assert.Equal(t, "application/json", req.Header.Get("Accept"), m.name)
		assert.Equal(t, testUserAgent, req.Header.Get("User-Agent"), m.name)
		assert.Equal(t, testTimezone, req.Header.Get("Gray-Timezone"), m.name)
		if m.name == "PublicConfig" {
			assert.Empty(t, req.Header.Values("Authorization"), "PublicConfig sends no token")
		} else {
			assert.Equal(t, []string{"Bearer " + h.tokens.token}, req.Header.Values("Authorization"), m.name)
		}
		if m.verb == http.MethodGet {
			assert.Empty(t, req.Header.Values("Content-Type"), m.name)
			assert.Empty(t, req.Body, m.name)
		} else {
			assert.Equal(t, []string{"application/json"}, req.Header.Values("Content-Type"), "%s: even with no body", m.name)
		}
	}
	assert.Equal(t, len(methods())-1, h.tokens.tokenCalls, "every request but PublicConfig asks for a token, once")

	// No time zone, no Gray-Timezone.
	h = newHarness(t, func(o *Options) { o.Timezone = "" })
	h.fake.Reply("GET", "/api/v1/me", fakeapi.OK(fakeapi.Me()))
	_, err := h.c.Me(ctx)
	require.NoError(t, err)
	assert.Empty(t, h.fake.Requests()[0].Header.Values("Gray-Timezone"))

	// PublicConfig works with no token source at all; anything else does not,
	// and sends nothing.
	h = newHarness(t, func(o *Options) { o.Tokens = nil })
	h.fake.Reply("GET", "/api/v1/config", fakeapi.OK(sampleConfig))
	_, err = h.c.PublicConfig(ctx)
	require.NoError(t, err)
	_, err = h.c.Me(ctx)
	assert.ErrorIs(t, err, ErrNoTokenSource)
	assert.Equal(t, 1, h.requests())
}

func TestNoRedirectIsFollowed(t *testing.T) {
	var reached atomic.Int32
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reached.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer elsewhere.Close()
	for _, status := range []int{http.StatusTemporaryRedirect, http.StatusFound, http.StatusPermanentRedirect} {
		var asked atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			asked.Add(1)
			http.Redirect(w, r, elsewhere.URL+r.URL.RequestURI(), status)
		}))
		ts := newTokens(t)
		c := New(testOptions(t, srv.URL, ts, &sleeps{}))
		for _, call := range []func() error{
			func() error { return ignore(c.GetTask(context.Background(), "a3f9")) },
			func() error { return ignore(c.CreateTask(context.Background(), wire.TaskCreate{Title: "x"})) },
		} {
			err := call()
			var re *ResponseError
			require.ErrorAs(t, err, &re)
			assert.Equal(t, status, re.Status)
			assert.Contains(t, err.Error(), "redirect")
		}
		srv.Close()
		assert.Equal(t, int32(2), asked.Load())
	}
	assert.Zero(t, reached.Load(), "the other server received nothing")

	// The client does not change the caller's http.Client.
	hc := fakeapi.LoopbackOnly()
	New(Options{Server: &url.URL{Scheme: "https", Host: "gray.test"}, HTTP: hc})
	assert.Nil(t, hc.CheckRedirect)
}

func TestRawBodyIsKept(t *testing.T) {
	h := newHarness(t)
	raw := []byte("{ \"short_id\" : \"a3f9\",\n  \"title\":\"Buy milk\", \"id\":\"a3f9c2e0-0000-4000-8000-000000000001\" }\n")
	h.fake.Reply("GET", "/api/v1/tasks/a3f9", fakeapi.Reply{Status: 200, Raw: raw})
	res, err := h.c.GetTask(context.Background(), "a3f9")
	require.NoError(t, err)
	assert.Equal(t, raw, res.Raw)
	assert.Equal(t, "Buy milk", res.Value.Title)
	assert.Equal(t, "a3f9", res.Value.ShortID)
	assert.Equal(t, "fake-1", res.RequestID)
}

func TestUnknownResponseMembersAreIgnored(t *testing.T) {
	h := newHarness(t)
	raw := strings.Replace(taskJSON, `{"id"`, `{"from_a_newer_server":{"x":[1,2]},"id"`, 1)
	h.fake.Reply("GET", "/api/v1/tasks/a3f9", fakeapi.Reply{Status: 200, Raw: []byte(raw)})
	res, err := h.c.GetTask(context.Background(), "a3f9")
	require.NoError(t, err)
	assert.Equal(t, "Buy milk", res.Value.Title)
}

func TestVerboseLogHoldsNoSecret(t *testing.T) {
	var log bytes.Buffer
	h := newHarness(t, func(o *Options) {
		o.Log = slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{Level: slog.LevelDebug}))
	})
	ctx := context.Background()
	where := "title = 'secret-where-" + randomHex(t, 8) + "'"
	title := "secret-title-" + randomHex(t, 8)
	task := fakeapi.Task(func(t *wire.Task) { t.Description = ptr("secret-description") })

	h.fake.Reply("GET", "/api/v1/tasks", fakeapi.OK([]wire.Task{task}))
	_, err := h.c.ListTasks(ctx, wire.TaskListParams{Where: &where, ListParams: wire.ListParams{Limit: 5}})
	require.NoError(t, err)

	h.fake.Reply("POST", "/api/v1/tasks",
		fakeapi.Err(401, "UNAUTHORIZED", "Sign-in required", nil),
		fakeapi.Err(429, "BUSY", "Too many requests at once; try again in a moment", nil),
		fakeapi.OK(task))
	_, err = h.c.CreateTask(ctx, wire.TaskCreate{Title: title})
	require.NoError(t, err)

	out := log.String()
	for _, want := range []string{
		"level=DEBUG", "method=GET", "path=/api/v1/tasks ", "status=200", "request_id=fake-1", "attempt=1", "duration=",
		"method=POST", "status=401", "status=429", "attempt=3", "request_id=fake-4",
	} {
		assert.Contains(t, out, want)
	}
	for _, secret := range []string{
		h.tokens.token, h.tokens.renewed, "Bearer",
		where, url.QueryEscape(where), "secret-where", "limit=5", "?",
		testTimezone, testUserAgent, "application/json",
		title, "secret-description", "Buy milk", "Too many requests",
	} {
		assert.NotContains(t, out, secret)
	}
}

func TestNewWithoutRequiredOptionsFailsEachRequest(t *testing.T) {
	ctx := context.Background()
	_, err := New(Options{HTTP: fakeapi.LoopbackOnly(), Tokens: newTokens(t)}).Me(ctx)
	assert.ErrorContains(t, err, "server")
	u, perr := prefs.ParseServer("http://127.0.0.1:9")
	require.NoError(t, perr)
	_, err = New(Options{Server: u, Tokens: newTokens(t)}).Me(ctx)
	assert.ErrorContains(t, err, "HTTP")
}

func TestBadTokensAreNeverSent(t *testing.T) {
	for _, tok := range []string{"", "has space", "line\nbreak", "tok\x00", "\u00e9"} {
		h := newHarness(t)
		h.tokens.token = tok
		_, err := h.c.Me(context.Background())
		require.Error(t, err, "%q", tok)
		if tok != "" {
			assert.NotContains(t, err.Error(), tok, "%q", tok)
		}
		assert.Zero(t, h.requests(), "%q", tok)
	}
	// A token source that fails is returned as it is, with nothing sent.
	h := newHarness(t)
	sentinel := errors.New("not signed in")
	h.tokens.tokenErr = sentinel
	_, err := h.c.GetTask(context.Background(), "a3f9")
	assert.Same(t, sentinel, err)
	assert.Zero(t, h.requests())
}

func TestDefaultsAreTheDocumentedOnes(t *testing.T) {
	c := New(Options{})
	assert.Equal(t, 30*time.Second, c.attemptTimeout)
	assert.Equal(t, int64(32<<20), c.maxBody)
	assert.Equal(t, MaxInFlight, cap(c.slots))
	assert.Equal(t, 4, MaxInFlight)
}
