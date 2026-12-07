package client

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptrace"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/fakeapi"
	"github.com/eswan18/gray/api/internal/cli/prefs"
	"github.com/eswan18/gray/api/wire"
)

// testNow is the clock every test client reads for Retry-After dates.
var testNow = time.Date(2026, 12, 1, 15, 30, 0, 0, time.UTC)

const (
	testTimezone  = "America/Chicago"
	testUserAgent = "gray/test (testos/testarch)"
)

// randomHex is n random bytes in hex, so that no token-like literal sits in
// the test source, where the secret scanner would flag it.
func randomHex(t testing.TB, n int) string {
	t.Helper()
	b := make([]byte, n)
	_, err := rand.Read(b)
	require.NoError(t, err)
	return hex.EncodeToString(b)
}

// tokens is a TokenSource that records what it is asked.
type tokens struct {
	mu         sync.Mutex
	token      string
	renewed    string
	tokenErr   error
	renewErr   error
	tokenCalls int
	rejected   []string
}

func newTokens(t testing.TB) *tokens {
	return &tokens{token: "tok-" + randomHex(t, 24), renewed: "tok-renewed-" + randomHex(t, 24)}
}

func (s *tokens) Token(context.Context) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tokenCalls++
	return s.token, s.tokenErr
}

func (s *tokens) Renew(_ context.Context, rejected string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rejected = append(s.rejected, rejected)
	if s.renewErr != nil {
		return "", s.renewErr
	}
	return s.renewed, nil
}

func (s *tokens) renewCalls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.rejected)
}

// sleeps is an Options.Sleep that waits for nothing and records each wait.
type sleeps struct {
	mu sync.Mutex
	ds []time.Duration
}

func (s *sleeps) sleep(ctx context.Context, d time.Duration) error {
	s.mu.Lock()
	s.ds = append(s.ds, d)
	s.mu.Unlock()
	return ctx.Err()
}

func (s *sleeps) waits() []time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]time.Duration(nil), s.ds...)
}

// harness is a client talking to a fake API.
type harness struct {
	fake   *fakeapi.Server
	c      *Client
	tokens *tokens
	sleeps *sleeps
}

// newHarness starts a strict fake API and a client for it, with a recording
// token source and sleep. mod may change the options before New.
func newHarness(t *testing.T, mod ...func(*Options)) *harness {
	t.Helper()
	h := &harness{fake: fakeapi.New(t), tokens: newTokens(t), sleeps: &sleeps{}}
	h.c = New(testOptions(t, h.fake.URL, h.tokens, h.sleeps, mod...))
	return h
}

// newRecorderHarness is newHarness with a fake that records violations
// rather than failing the test, for tests that provoke them.
func newRecorderHarness(t *testing.T, mod ...func(*Options)) *harness {
	t.Helper()
	h := &harness{fake: fakeapi.NewRecorder(), tokens: newTokens(t), sleeps: &sleeps{}}
	t.Cleanup(h.fake.Close)
	h.c = New(testOptions(t, h.fake.URL, h.tokens, h.sleeps, mod...))
	return h
}

func testOptions(t *testing.T, server string, ts TokenSource, s *sleeps, mod ...func(*Options)) Options {
	t.Helper()
	u, err := prefs.ParseServer(server)
	require.NoError(t, err)
	o := Options{
		Server:    u,
		Tokens:    ts,
		Timezone:  testTimezone,
		UserAgent: testUserAgent,
		HTTP:      fakeapi.LoopbackOnly(),
		Sleep:     s.sleep,
		Now:       func() time.Time { return testNow },
	}
	for _, f := range mod {
		f(&o)
	}
	return o
}

// spare marks r as a reply the test queues to show that it is never asked
// for, so that the fake does not fail the test for leaving it.
func spare(r fakeapi.Reply) fakeapi.Reply {
	r.Optional = true
	return r
}

// requests is how many requests the fake has seen.
func (h *harness) requests() int { return len(h.fake.Requests()) }

// Sample arguments.
var (
	labelID    = fakeapi.LabelID("home")
	filterID   = uuid.MustParse("f1170000-0000-4000-8000-000000000001")
	occurrence = mustDate("2026-12-01")
)

func mustDate(s string) wire.Date {
	d, err := wire.ParseDate(s)
	if err != nil {
		return wire.Date{}
	}
	return d
}

func ptr[T any](v T) *T { return &v }

var (
	sampleLabel   = wire.Label{ID: labelID, ProjectID: fakeapi.Work.ID, Name: "home", CreatedAt: testNow, UpdatedAt: testNow}
	sampleComment = wire.Comment{ID: uuid.MustParse("c0330000-0000-4000-8000-000000000001"), TaskID: fakeapi.Task().ID,
		AuthorID: fakeapi.Me().ID, Body: "hi", CreatedAt: testNow, UpdatedAt: testNow}
	sampleFilter = wire.SavedFilter{ID: filterID, Name: "soon", Where: "due_date < '2026-12-08'", CreatedAt: testNow, UpdatedAt: testNow}
	sampleConfig = wire.PublicConfig{Environment: "test", IDPPublicURL: "http://127.0.0.1:1"}
)

// method is one Client method, with a call that succeeds against ok.
type method struct {
	name string
	verb string // the HTTP method
	path string // the path as sent
	kind kind
	ok   fakeapi.Reply
	call func(ctx context.Context, c *Client) error
}

// ignore drops a result, keeping its error.
func ignore[T any](_ T, err error) error { return err }

// methods is every Client method, each called with sample arguments. Complete
// and skip appear twice: with an occurrence date, which makes them
// repeatable, and without.
func methods() []method {
	task := fakeapi.Task()
	work := fakeapi.Work.ID.String()
	return []method{
		{"PublicConfig", "GET", "/api/v1/config", read, fakeapi.OK(sampleConfig),
			func(ctx context.Context, c *Client) error { return ignore(c.PublicConfig(ctx)) }},
		{"Me", "GET", "/api/v1/me", read, fakeapi.OK(fakeapi.Me()),
			func(ctx context.Context, c *Client) error { return ignore(c.Me(ctx)) }},
		{"UpdateMe", "PATCH", "/api/v1/me", repeatable, fakeapi.OK(fakeapi.Me()),
			func(ctx context.Context, c *Client) error {
				return ignore(c.UpdateMe(ctx, wire.UserPatch{Timezone: wire.Some("Europe/Paris")}))
			}},
		{"ListProjects", "GET", "/api/v1/projects", read, fakeapi.OK([]wire.Project{fakeapi.Inbox, fakeapi.Work}),
			func(ctx context.Context, c *Client) error { return ignore(c.ListProjects(ctx, wire.ListParams{})) }},
		{"CreateProject", "POST", "/api/v1/projects", once, fakeapi.OK(fakeapi.Work),
			func(ctx context.Context, c *Client) error {
				return ignore(c.CreateProject(ctx, wire.ProjectCreate{Name: "Work"}))
			}},
		{"UpdateProject", "PATCH", "/api/v1/projects/" + work, repeatable, fakeapi.OK(fakeapi.Work),
			func(ctx context.Context, c *Client) error {
				return ignore(c.UpdateProject(ctx, fakeapi.Work.ID, wire.ProjectPatch{Name: wire.Some("Office")}))
			}},
		{"DeleteProject", "DELETE", "/api/v1/projects/" + work, once, fakeapi.NoContent(),
			func(ctx context.Context, c *Client) error { return c.DeleteProject(ctx, fakeapi.Work.ID) }},
		{"ListLabels", "GET", "/api/v1/projects/" + work + "/labels", read, fakeapi.OK([]wire.Label{sampleLabel}),
			func(ctx context.Context, c *Client) error {
				return ignore(c.ListLabels(ctx, fakeapi.Work.ID, wire.ListParams{}))
			}},
		{"CreateLabel", "POST", "/api/v1/projects/" + work + "/labels", once, fakeapi.OK(sampleLabel),
			func(ctx context.Context, c *Client) error {
				return ignore(c.CreateLabel(ctx, fakeapi.Work.ID, wire.LabelCreate{Name: "home"}))
			}},
		{"UpdateLabel", "PATCH", "/api/v1/labels/" + labelID.String(), repeatable, fakeapi.OK(sampleLabel),
			func(ctx context.Context, c *Client) error {
				return ignore(c.UpdateLabel(ctx, labelID, wire.LabelPatch{Name: wire.Some("house")}))
			}},
		{"DeleteLabel", "DELETE", "/api/v1/labels/" + labelID.String(), once, fakeapi.NoContent(),
			func(ctx context.Context, c *Client) error { return c.DeleteLabel(ctx, labelID) }},
		{"ListTasks", "GET", "/api/v1/tasks", read, fakeapi.OK([]wire.Task{task}),
			func(ctx context.Context, c *Client) error { return ignore(c.ListTasks(ctx, wire.TaskListParams{})) }},
		{"CreateTask", "POST", "/api/v1/tasks", once, fakeapi.OK(task),
			func(ctx context.Context, c *Client) error {
				return ignore(c.CreateTask(ctx, wire.TaskCreate{Title: "Buy milk"}))
			}},
		{"GetTask", "GET", "/api/v1/tasks/a3f9", read, fakeapi.OK(task),
			func(ctx context.Context, c *Client) error { return ignore(c.GetTask(ctx, "a3f9")) }},
		{"UpdateTask", "PATCH", "/api/v1/tasks/a3f9", repeatable, fakeapi.OK(task),
			func(ctx context.Context, c *Client) error {
				return ignore(c.UpdateTask(ctx, "a3f9", wire.TaskPatch{Title: wire.Some("Buy oat milk")}))
			}},
		{"DeleteTask", "DELETE", "/api/v1/tasks/a3f9", once, fakeapi.NoContent(),
			func(ctx context.Context, c *Client) error { return c.DeleteTask(ctx, "a3f9") }},
		{"CompleteTask", "POST", "/api/v1/tasks/a3f9/complete", repeatable, fakeapi.OK(task),
			func(ctx context.Context, c *Client) error {
				return ignore(c.CompleteTask(ctx, "a3f9", wire.CompleteRequest{OccurrenceDate: &occurrence}))
			}},
		{"CompleteTask without an occurrence date", "POST", "/api/v1/tasks/a3f9/complete", once, fakeapi.OK(task),
			func(ctx context.Context, c *Client) error {
				return ignore(c.CompleteTask(ctx, "a3f9", wire.CompleteRequest{}))
			}},
		{"SkipTask", "POST", "/api/v1/tasks/a3f9/skip", repeatable, fakeapi.OK(task),
			func(ctx context.Context, c *Client) error {
				return ignore(c.SkipTask(ctx, "a3f9", wire.CompleteRequest{OccurrenceDate: &occurrence}))
			}},
		{"SkipTask without an occurrence date", "POST", "/api/v1/tasks/a3f9/skip", once, fakeapi.OK(task),
			func(ctx context.Context, c *Client) error {
				return ignore(c.SkipTask(ctx, "a3f9", wire.CompleteRequest{}))
			}},
		{"ReopenTask", "POST", "/api/v1/tasks/a3f9/reopen", once, fakeapi.OK(task),
			func(ctx context.Context, c *Client) error { return ignore(c.ReopenTask(ctx, "a3f9")) }},
		{"MoveTask", "POST", "/api/v1/tasks/a3f9/move", once,
			fakeapi.OK(wire.MoveResult{Task: task, RemovedLabels: []string{}}),
			func(ctx context.Context, c *Client) error {
				return ignore(c.MoveTask(ctx, "a3f9", wire.MoveRequest{ProjectID: fakeapi.Work.ID}))
			}},
		{"SetTaskLabels", "PUT", "/api/v1/tasks/a3f9/labels", repeatable, fakeapi.OK(task),
			func(ctx context.Context, c *Client) error {
				return ignore(c.SetTaskLabels(ctx, "a3f9", []uuid.UUID{labelID}))
			}},
		{"ListComments", "GET", "/api/v1/tasks/a3f9/comments", read, fakeapi.OK([]wire.Comment{sampleComment}),
			func(ctx context.Context, c *Client) error {
				return ignore(c.ListComments(ctx, "a3f9", wire.ListParams{}))
			}},
		{"ListTaskEvents", "GET", "/api/v1/tasks/a3f9/events", read, fakeapi.OK([]wire.TaskEvent{}),
			func(ctx context.Context, c *Client) error {
				return ignore(c.ListTaskEvents(ctx, "a3f9", wire.ListParams{Limit: 1}))
			}},
		{"TaskRecord", "GET", "/api/v1/tasks/a3f9/record", read, fakeapi.OK(fakeapi.Record()),
			func(ctx context.Context, c *Client) error { return ignore(c.TaskRecord(ctx, "a3f9")) }},
		{"SendFeedback", "POST", "/api/v1/feedback", once, fakeapi.NoContent(),
			func(ctx context.Context, c *Client) error {
				return c.SendFeedback(ctx, wire.FeedbackCreate{Kind: "bug", Message: "x"})
			}},
		{"CreateComment", "POST", "/api/v1/tasks/a3f9/comments", once, fakeapi.OK(sampleComment),
			func(ctx context.Context, c *Client) error {
				return ignore(c.CreateComment(ctx, "a3f9", wire.CommentCreate{Body: "hi"}))
			}},
		{"ListFilters", "GET", "/api/v1/filters", read, fakeapi.OK([]wire.SavedFilter{sampleFilter}),
			func(ctx context.Context, c *Client) error { return ignore(c.ListFilters(ctx, wire.ListParams{})) }},
		{"CreateFilter", "POST", "/api/v1/filters", once, fakeapi.OK(sampleFilter),
			func(ctx context.Context, c *Client) error {
				return ignore(c.CreateFilter(ctx, wire.FilterCreate{Name: "soon", Where: "true"}))
			}},
		{"GetFilter", "GET", "/api/v1/filters/" + filterID.String(), read, fakeapi.OK(sampleFilter),
			func(ctx context.Context, c *Client) error { return ignore(c.GetFilter(ctx, filterID)) }},
		{"DeleteFilter", "DELETE", "/api/v1/filters/" + filterID.String(), once, fakeapi.NoContent(),
			func(ctx context.Context, c *Client) error { return c.DeleteFilter(ctx, filterID) }},
		{"ValidateFilter", "POST", "/api/v1/filters/validate", repeatable, fakeapi.OK(wire.FilterValidation{Valid: true}),
			func(ctx context.Context, c *Client) error { return ignore(c.ValidateFilter(ctx, "true")) }},
	}
}

// roundTrip is an in-memory http.RoundTripper, for the tests that run in a
// synctest bubble, where a real socket would not count as blocked. Like a
// real transport it reports, through the request's httptrace hooks, that
// the request's headers were written: every request it is given reaches
// its function.
type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) {
	if trace := httptrace.ContextClientTrace(r.Context()); trace != nil && trace.WroteHeaders != nil {
		trace.WroteHeaders()
	}
	return f(r)
}

// memAnswer is an in-memory response of status with body, as JSON.
func memAnswer(r *http.Request, status int, body string, header ...string) *http.Response {
	h := http.Header{"Content-Type": {"application/json; charset=utf-8"}, "X-Request-Id": {"mem"}}
	for i := 0; i+1 < len(header); i += 2 {
		h.Set(header[i], header[i+1])
	}
	return &http.Response{
		StatusCode: status, Header: h, Request: r,
		Body: io.NopCloser(strings.NewReader(body)), ContentLength: int64(len(body)),
	}
}

// memOptions are the options of a client on an in-memory transport.
func memOptions(t *testing.T, ts TokenSource, rt roundTrip) Options {
	t.Helper()
	u, err := prefs.ParseServer("https://gray.test")
	require.NoError(t, err)
	return Options{Server: u, Tokens: ts, UserAgent: testUserAgent, HTTP: &http.Client{Transport: rt}}
}

const (
	taskJSON = `{"id":"a3f9c2e0-0000-4000-8000-000000000001","short_id":"a3f9","project_id":"1b0c0000-0000-4000-8000-000000000001",` +
		`"project_name":"Inbox","title":"Buy milk","description":null,"priority":4,"due_date":null,"display_due_date":null,` +
		`"due_time":null,"ready_date":null,"ready_lead_days":null,"rrule":null,"repeat_mode":null,"overdue_mode":"stay",` +
		`"completed_at":null,"labels":[],"label_ids":[],"is_overdue":false,"is_ready":true,"is_recurring":false,` +
		`"is_expired":false,"parent_task_id":null,"assignee_id":null,"position":null,` +
		`"created_by":"0e7a0000-0000-4000-8000-000000000001","created_at":"2026-11-30T15:04:05Z","updated_at":"2026-11-30T15:04:05Z"}`
	busyJSON    = `{"error":{"code":"BUSY","message":"Too many requests at once; try again in a moment"}}`
	timeoutJSON = `{"error":{"code":"TIMEOUT","message":"The request took too long; try again in a moment"}}`
)
