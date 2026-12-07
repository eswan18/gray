package api_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/api"
	"github.com/eswan18/gray/api/internal/auth"
	"github.com/eswan18/gray/api/internal/auth/idptest"
	"github.com/eswan18/gray/api/internal/ops"
	"github.com/eswan18/gray/api/internal/report"
	"github.com/eswan18/gray/api/internal/report/reporttest"
)

// newReportingEnv is newEnv with reporting on, to a fake ingest.
func newReportingEnv(t *testing.T) (*env, *reporttest.Ingest) {
	t.Helper()
	e := newEnvNoServer(t)
	in := reporttest.New(t)
	dsn, err := report.ParseDSN(in.DSN())
	require.NoError(t, err)
	r := report.New(report.Options{DSN: dsn, Version: "apitest", Environment: "test", AppBaseURL: appBase})
	t.Cleanup(func() { r.Close(context.Background()) })
	e.h = api.Handler(ops.New(e.pool), auth.New(e.cfg, e.pool, nil), e.cfg, api.Reports(r))
	return e, in
}

// namedSession is a browser user whose token carries username.
func (e *env) namedSession(username string) *client {
	sub := idptest.NewSub()
	return &client{e: e, kind: session, sub: sub, token: e.idp.Token(idptest.TokenOptions{Sub: sub, Username: username})}
}

func feedbackBody(kind, message string) map[string]any {
	return map[string]any{"kind": kind, "message": message,
		"context": map[string]any{"client": "web", "screen": "/task/:id", "layout": "phone"}}
}

// With no DSN the server runs as before: the config says so, and both
// routes answer that reports are off, sending nothing.
func TestReportsOff(t *testing.T) {
	e := newEnv(t)
	resp := e.anon().do(http.MethodGet, "/api/v1/config", nil)
	assert.Contains(t, string(resp.Body), `"feedback":false`)
	u := e.sessionClient()
	for _, c := range []struct {
		path string
		body any
	}{
		{"/api/v1/feedback", feedbackBody("bug", "It broke.")},
		{"/api/internal/errors", map[string]any{"kind": "error", "name": "Error", "message": "x", "stack": "",
			"screen": "/", "layout": "desktop", "reference": ""}},
	} {
		resp := u.do(http.MethodPost, c.path, c.body)
		resp.requireError(t, http.StatusServiceUnavailable, "UNKNOWN_ERROR", "Reports are turned off on this server.")
		assert.Empty(t, resp.Header.Get("Retry-After"))
	}
}

// A feedback is answered 204 only once the ingest has taken it, and
// carries the writer's username and account tag, never their sub.
func TestFeedbackReachesSentry(t *testing.T) {
	e, in := newReportingEnv(t)
	resp := e.anon().do(http.MethodGet, "/api/v1/config", nil)
	assert.Contains(t, string(resp.Body), `"feedback":true`)

	u := e.namedSession("someone")
	u.do(http.MethodPost, "/api/v1/feedback", feedbackBody("bug", "  The list jumps.  ")).requireStatus(t, http.StatusNoContent)
	got := in.Envelopes()
	require.Len(t, got, 1)
	require.Len(t, got[0].Items, 1)
	assert.Equal(t, "feedback", got[0].Items[0].Type())
	ev := got[0].Items[0].JSON(t)
	assert.Equal(t, map[string]any{"feedback": map[string]any{"message": "The list jumps.", "name": "someone"}}, ev["contexts"])
	tags := ev["tags"].(map[string]any)
	assert.Equal(t, "bug", tags["kind"])
	assert.Equal(t, "/task/:id", tags["screen"])
	user := ev["user"].(map[string]any)
	assert.Equal(t, "someone", user["username"])
	assert.Regexp(t, `^[A-Za-z0-9_-]+$`, user["id"], "the account's tag")
	assert.NotContains(t, string(got[0].Raw), u.sub)
	assert.Equal(t, "gray@apitest", ev["release"])

	// The same from the command line, by bearer token.
	b := e.user()
	b.do(http.MethodPost, "/api/v1/feedback", map[string]any{"kind": "idea", "message": "Dark mode.",
		"context": map[string]any{"client": "cli", "cli_version": "1.2.3"}}).requireStatus(t, http.StatusNoContent)
	ev = in.WaitFor(t, 2)[1].Items[0].JSON(t)
	assert.Equal(t, map[string]any{"kind": "idea", "client": "cli", "cli_version": "1.2.3"}, ev["tags"])
}

// What Sentry does decides the answer: refused, not sent; past the
// writer's budget, BUSY.
func TestFeedbackSaysWhenItWasNotSent(t *testing.T) {
	e, in := newReportingEnv(t)
	u := e.sessionClient()
	in.Answer(http.StatusInternalServerError, nil)
	resp := u.do(http.MethodPost, "/api/v1/feedback", feedbackBody("bug", "One."))
	resp.requireError(t, http.StatusServiceUnavailable, "UNKNOWN_ERROR", "Your report was not sent.")
	in.Answer(http.StatusOK, nil)
	for range 4 {
		u.do(http.MethodPost, "/api/v1/feedback", feedbackBody("bug", "Again.")).requireStatus(t, http.StatusNoContent)
	}
	u.do(http.MethodPost, "/api/v1/feedback", feedbackBody("bug", "Sixth.")).requireError(t, http.StatusTooManyRequests, "BUSY")
	assert.Len(t, in.Envelopes(), 5)
	// Each person has their own budget, kept by their Gray user: a
	// command-line caller, whose account has no tag on its requests, is
	// not held up by the first, nor is another browser.
	e.user().do(http.MethodPost, "/api/v1/feedback", feedbackBody("idea", "Mine.")).requireStatus(t, http.StatusNoContent)
	e.sessionClient().do(http.MethodPost, "/api/v1/feedback", feedbackBody("idea", "Mine.")).requireStatus(t, http.StatusNoContent)
}

func TestFeedbackIsChecked(t *testing.T) {
	e, in := newReportingEnv(t)
	u := e.sessionClient()
	for _, c := range []struct {
		body  any
		field string
	}{
		{feedbackBody("praise", "Hi"), "kind"},
		{feedbackBody("bug", "   "), "message"},
		{feedbackBody("bug", strings.Repeat("é", 4001)), "message"},
	} {
		env := u.do(http.MethodPost, "/api/v1/feedback", c.body).requireError(t, http.StatusBadRequest, "VALIDATION_ERROR")
		assert.Contains(t, env.Error.Fields, c.field)
	}
	u.do(http.MethodPost, "/api/v1/feedback", map[string]any{"kind": "bug", "message": "x", "extra": 1}).
		requireError(t, http.StatusBadRequest, "VALIDATION_ERROR")
	u.do(http.MethodPost, "/api/v1/feedback", map[string]any{"kind": "bug", "message": strings.Repeat("x", 17<<10)}).
		requireError(t, http.StatusBadRequest, "VALIDATION_ERROR", "The report is too large.")
	u.do(http.MethodPost, "/api/v1/feedback", feedbackBody("bug", strings.Repeat("é", 4000))).requireStatus(t, http.StatusNoContent)
	assert.Len(t, in.Envelopes(), 1)
}

// The web app's report of an error is queued, scrubbed, for the ingest.
func TestABrowsersErrorReachesSentry(t *testing.T) {
	e, in := newReportingEnv(t)
	u := e.sessionClient()
	ref := "0123456789abcdef0123456789abcdef"
	u.do(http.MethodPost, "/api/internal/errors", map[string]any{
		"kind": "render", "name": "TypeError", "message": "Cannot read 'x' of https://gray.test/task/abc?q=secret",
		"stack":  "TypeError: x\n    at Ab (" + appBase + "/assets/index-1.js:1:2)",
		"screen": "/task/:id", "layout": "desktop", "reference": ref,
	}).requireStatus(t, http.StatusNoContent)
	got := in.WaitFor(t, 1)
	ev := got[0].Items[0].JSON(t)
	assert.Equal(t, ref, ev["event_id"])
	assert.NotContains(t, string(got[0].Raw), "secret")
	ex := ev["exception"].(map[string]any)["values"].([]any)[0].(map[string]any)
	assert.Equal(t, "Cannot read 'x' of <url>", ex["value"])
	assert.Equal(t, "react-error-boundary", ex["mechanism"].(map[string]any)["type"])

	u.do(http.MethodPost, "/api/internal/errors", map[string]any{"kind": "nonsense", "name": "", "message": "",
		"stack": "", "screen": "", "layout": "", "reference": ""}).requireError(t, http.StatusBadRequest, "VALIDATION_ERROR")
	// Not the CLI's, but a bearer caller with gray:write passes, as on
	// every User route; and an anonymous one is refused.
	e.anon().do(http.MethodPost, "/api/internal/errors", map[string]any{}).requireError(t, http.StatusUnauthorized, "UNAUTHORIZED")
}

// Neither route touches the database: once sign-in's lookup is cached,
// a feedback and an error report open no transaction.
func TestReportsTouchNoDatabase(t *testing.T) {
	e, in := newReportingEnv(t)
	u := e.sessionClient()
	u.do(http.MethodGet, "/api/v1/me", nil).requireStatus(t, http.StatusOK)
	before := e.pool.Transactions()
	u.do(http.MethodPost, "/api/v1/feedback", feedbackBody("idea", "More.")).requireStatus(t, http.StatusNoContent)
	u.do(http.MethodPost, "/api/internal/errors", map[string]any{"kind": "error", "name": "Error", "message": "m",
		"stack": "", "screen": "/", "layout": "phone", "reference": ""}).requireStatus(t, http.StatusNoContent)
	assert.Equal(t, before, e.pool.Transactions())
	in.WaitFor(t, 2)
}

// requireStatus requires r's status to be status.
func (r *response) requireStatus(t *testing.T, status int) {
	t.Helper()
	require.Equal(t, status, r.Code, "%s", r.Body)
}
