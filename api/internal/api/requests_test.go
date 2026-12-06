package api_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/api"
	"github.com/eswan18/gray/api/internal/auth"
	"github.com/eswan18/gray/api/internal/httpx"
	"github.com/eswan18/gray/api/internal/ops"
	"github.com/eswan18/gray/api/wire"
)

// projectCount is how many live projects the owner sees, to show a refused
// request wrote nothing.
func (e *env) projectCount(t *testing.T) int {
	t.Helper()
	var n int
	require.NoError(t, e.tdb.Owner.QueryRow(context.Background(),
		`SELECT count(*) FROM gray.projects WHERE deleted_at IS NULL`).Scan(&n))
	return n
}

// A create request's optional members may be left out, as the wire types
// encode them, or sent as null, as they once encoded them: the server
// answers both alike. A member it does not know is still refused.
func TestCreateRequestsTakeAbsentAndNullAlike(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	c := e.user()

	var omitted, nulls wire.Task
	c.mustDo(t, http.MethodPost, path("tasks"), wire.TaskCreate{Title: "t"}, &omitted)
	c.mustDo(t, http.MethodPost, path("tasks"), `{"title":"t","project_id":null,"description":null,
		"priority":null,"due_date":null,"due_time":null,"ready_date":null,"ready_lead_days":null,"rrule":null,
		"repeat_mode":null,"overdue_mode":null,"completed_at":null,"label_ids":null}`, &nulls)
	ids := []string{omitted.ID.String(), nulls.ID.String()}
	for _, task := range []*wire.Task{&omitted, &nulls} {
		task.ID, task.ShortID, task.CreatedAt, task.UpdatedAt = uuid.Nil, "", time.Time{}, time.Time{}
	}
	assert.Equal(t, omitted, nulls)

	var f1, f2 wire.SavedFilter
	c.mustDo(t, http.MethodPost, path("filters"), wire.FilterCreate{Name: "a", Where: "true"}, &f1)
	c.mustDo(t, http.MethodPost, path("filters"), `{"name":"b","where":"true","position":null}`, &f2)
	assert.Nil(t, f1.Position)
	assert.Nil(t, f2.Position)

	for i, body := range []any{wire.CompleteRequest{}, `{"occurrence_date":null}`} {
		var done wire.Task
		c.mustDo(t, http.MethodPost, path("tasks", ids[i], "complete"), body, &done)
		assert.NotNil(t, done.CompletedAt)
	}

	c.do(http.MethodPost, path("tasks"), `{"title":"t","label_id":null}`).
		requireError(t, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid request body")
}

// Every body the API refuses, refused before anything is written, with the
// one message "Invalid request body".
func TestBodiesAreChecked(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	u := e.user()
	u.do(http.MethodGet, path("me"), nil) // the user and their personal project
	before := e.projectCount(t)

	over := `{"name":"` + strings.Repeat("a", httpx.MaxBodyBytes) + `"}`
	for name, body := range map[string]string{
		"over the cap":     over,
		"an unknown field": `{"name":"x","id":"00000000-0000-0000-0000-000000000001"}`,
		"another unknown":  `{"name":"x","is_personal":true}`,
		"trailing data":    `{"name":"x"} {"name":"y"}`,
		"trailing garbage": `{"name":"x"}x`,
		"malformed":        `{"name":`,
		"not an object":    `["x"]`,
		"null":             `null`,
		"empty":            ``,
		"wrong type":       `{"name":1}`,
		"duplicate":        `{"name":"x","name":"y"}`,
		"case variant":     `{"Name":"x"}`,
		"too deep":         `{"name":` + strings.Repeat("[", 40) + strings.Repeat("]", 40) + `}`,
	} {
		t.Run(name, func(t *testing.T) {
			u.do(http.MethodPost, path("projects"), body).
				requireError(t, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid request body")
		})
	}
	assert.Equal(t, before, e.projectCount(t), "nothing was written")

	// Over the cap through a real connection, which the server then closes.
	srv := httptest.NewServer(e.h)
	defer srv.Close()
	req, err := http.NewRequest(http.MethodPost, srv.URL+path("projects"), strings.NewReader(over+strings.Repeat(" ", httpx.MaxBodyBytes)))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+u.token)
	resp, err := srv.Client().Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
	assert.True(t, resp.Close, "the server closed the connection")
	assert.Equal(t, before, e.projectCount(t))

	// A route without a body takes none, or {}.
	var task wire.Task
	u.mustDo(t, http.MethodPost, path("tasks"), map[string]string{"title": "t"}, &task)
	for _, body := range []string{`{"x":1}`, `[]`, `x`} {
		u.do(http.MethodPost, path("tasks", task.ShortID, "reopen"), body).
			requireError(t, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid request body")
		u.do(http.MethodDelete, path("tasks", task.ShortID), body).
			requireError(t, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid request body")
	}
	u.mustDo(t, http.MethodGet, path("tasks", task.ShortID), nil, &task)
	assert.Equal(t, http.StatusNoContent, u.do(http.MethodDelete, path("tasks", task.ShortID), `{}`).Code)
}

// Query strings: only a route's own parameters, each once, well formed.
func TestQueryParametersAreChecked(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	u := e.user()

	for _, c := range []struct {
		query string
		field string
	}{
		{"limit=abc", "limit"},
		{"offset=1.5", "offset"},
		{"limit=99999999999999999999999", "limit"},
		{"limit=1&limit=2", "limit"},
		{"bogus=1", "bogus"},
		{"filter_id=not-a-uuid", "filter_id"},
		{"project_id=" + strings.Repeat("a", 36), "project_id"},
		{"where=" + url.QueryEscape(strings.Repeat("a", 2001)), "where"},
		{strings.Repeat("n", 100) + "=1", "query"},
		{"limit=%zz", "query"},
	} {
		t.Run(c.query[:min(len(c.query), 40)], func(t *testing.T) {
			env := u.do(http.MethodGet, path("tasks")+"?"+c.query, nil).
				requireError(t, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid request parameters")
			assert.Contains(t, env.Error.Fields, c.field)
			assert.NotContains(t, shown(env), strings.Repeat("n", 100), "a long name is not echoed")
		})
	}
	// Exactly the parser's limit passes the handler; the filter judges it.
	resp := u.do(http.MethodGet, path("tasks")+"?where="+url.QueryEscape(strings.Repeat(" ", 1995)+"true"), nil)
	assert.Equal(t, http.StatusOK, resp.Code, "%s", resp.Body)

	// What ops refuses, it names.
	for _, c := range []struct{ query, field string }{
		{"limit=1001", "limit"},
		{"limit=-1", "limit"},
		{"sort=nope", "sort"},
		{"order=up", "order"},
		{"where=true&filter_id=" + "00000000-0000-4000-8000-000000000000", "filter_id"},
		{"where=" + url.QueryEscape("pg_sleep(10) IS NULL"), "where"},
	} {
		env := u.do(http.MethodGet, path("tasks")+"?"+c.query, nil).requireError(t, http.StatusBadRequest, "VALIDATION_ERROR")
		assert.Contains(t, env.Error.Fields, c.field, c.query)
	}

	// Routes that take no parameters refuse any.
	for _, p := range []string{path("me") + "?x=1", path("projects", "00000000-0000-4000-8000-000000000000") + "?limit=1"} {
		u.do(http.MethodGet, p, nil).requireError(t, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid request parameters")
	}
	// Lists take their paging.
	var projects []wire.Project
	u.mustDo(t, http.MethodGet, path("projects")+"?limit=1&offset=0&sort=name&order=desc", nil, &projects)
	assert.Len(t, projects, 1)
}

// shown is everything an error response tells the client.
func shown(env envelope) string {
	out := env.Error.Message
	for name, msgs := range env.Error.Fields {
		out += " " + name + ": " + strings.Join(msgs, "; ")
	}
	return out
}

// A panic in a handler is answered with the fixed 500 body, and nothing of
// it reaches the client. An Ops with no pool panics on its first query.
func TestAPanicInAHandlerIsTheFixed500(t *testing.T) {
	e := newEnvNoServer(t)
	logs := captureLogs(t)
	h := api.Handler(ops.New(nil), auth.New(e.cfg, e.pool, nil), e.pool, e.cfg)
	u := e.user()
	resp := serveWith(t, h, u.newRequest(http.MethodGet, path("me"), nil))
	assert.Equal(t, http.StatusInternalServerError, resp.Code)
	assert.Equal(t, `{"error":{"code":"UNKNOWN_ERROR","message":"Something went wrong"}}`+"\n", string(resp.Body))
	assert.Contains(t, logs.String(), "httpx: panic in handler")
	assert.Contains(t, logs.String(), resp.Header.Get("X-Request-Id"))
}

// What a request carries in its query string, a filter's text or a title
// search above all, is never logged, nor are tokens.
func TestRequestsLogNoFilterTextOrToken(t *testing.T) {
	e := newEnv(t)
	logs := captureLogs(t)
	u := e.user()
	const marker = "zq-secret-marker"
	for _, where := range []string{"title = '" + marker + "'", "title = '" + marker, "pg_sleep(1) = '" + marker + "'"} {
		u.do(http.MethodGet, path("tasks")+"?"+url.Values{"where": {where}}.Encode(), nil)
		u.do(http.MethodGet, path("tasks")+"?"+url.Values{"q": {where}}.Encode(), nil)
		u.do(http.MethodGet, path("tasks")+"?"+url.Values{"q": {where}, "where": {where}}.Encode(), nil)
		u.do(http.MethodPost, path("filters", "validate"), map[string]string{"where": where})
		u.do(http.MethodPost, path("filters"), map[string]string{"name": "n", "where": where})
	}
	u.do(http.MethodGet, path("nope")+"?where="+marker, nil)
	require.NotEmpty(t, logs.String())
	assert.NotContains(t, logs.String(), marker)
	assert.NotContains(t, logs.String(), u.token)
}

// fakePinger counts pings and answers with err.
type fakePinger struct {
	calls atomic.Int32
	err   error
	delay time.Duration
}

func (p *fakePinger) Ping(ctx context.Context) error {
	p.calls.Add(1)
	time.Sleep(p.delay)
	return p.err
}

// GET /api/health is 503, as the envelope, when the database does not
// answer; and anyone may call it as often as they like for at most one ping
// a second.
func TestHealthWhenTheDatabaseIsDown(t *testing.T) {
	e := newEnvNoServer(t)
	down := &fakePinger{err: errors.New("down"), delay: 20 * time.Millisecond}
	h := api.Handler(ops.New(e.pool), auth.New(e.cfg, e.pool, nil), down, e.cfg)
	recs := make([]*httptest.ResponseRecorder, 50)
	reqs := make([]*http.Request, 50)
	var wg sync.WaitGroup
	for i := range recs {
		recs[i], reqs[i] = httptest.NewRecorder(), e.anon().newRequest(http.MethodGet, "/api/health", nil)
		wg.Add(1)
		go func() {
			defer wg.Done()
			h.ServeHTTP(recs[i], reqs[i])
		}()
	}
	wg.Wait()
	for i, rec := range recs {
		resp := &response{Code: rec.Code, Header: rec.Header(), Body: rec.Body.Bytes(), rec: rec}
		checkInvariants(t, reqs[i], resp)
		resp.requireError(t, http.StatusServiceUnavailable, "DATABASE_ERROR")
	}
	assert.Equal(t, int32(1), down.calls.Load(), "fifty callers, one ping")
}
