package fakeapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/wire"
)

// bearer is a token for the fake's user routes, made at run time.
func bearer(t *testing.T) string {
	t.Helper()
	b := make([]byte, 16)
	_, err := rand.Read(b)
	require.NoError(t, err)
	return "Bearer tok-" + hex.EncodeToString(b)
}

// send sends one request to s as the client would, with a token unless auth
// is "", and returns the answer's status, headers and body.
func send(t *testing.T, s *Server, method, target, body, auth string) (int, http.Header, []byte) {
	t.Helper()
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req, err := http.NewRequestWithContext(context.Background(), method, s.URL+target, r)
	require.NoError(t, err)
	if method != http.MethodGet {
		req.Header.Set("Content-Type", "application/json")
	}
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	resp, err := LoopbackOnly().Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	got, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, resp.Header, got
}

// readEnvelope reads an error answer.
func readEnvelope(t *testing.T, body []byte) (code, message string, fields map[string][]string) {
	t.Helper()
	var e struct {
		Error struct {
			Code    string              `json:"code"`
			Message string              `json:"message"`
			Fields  map[string][]string `json:"fields"`
		} `json:"error"`
	}
	require.NoError(t, json.Unmarshal(body, &e), "%s", body)
	return e.Error.Code, e.Error.Message, e.Error.Fields
}

func TestFakeAPIRefusesUnknownMembers(t *testing.T) {
	s := NewRecorder()
	defer s.Close()
	s.Reply("POST", "/api/v1/projects", OK(Work))
	tok := bearer(t)

	for _, body := range []string{
		`{"name":"Work","colour":"red"}`, // a member ProjectCreate does not have
		`{"Name":"Work"}`,                // a member matching only ignoring case
		`{"name":"Work","name":"Home"}`,  // a member given twice
		`[]`,                             // not an object
		``,                               // no body where one is required
	} {
		status, _, got := send(t, s, "POST", "/api/v1/projects", body, tok)
		assert.Equal(t, http.StatusBadRequest, status, "%s", body)
		code, msg, _ := readEnvelope(t, got)
		assert.Equal(t, "VALIDATION_ERROR", code)
		assert.Equal(t, "Invalid request body", msg)
	}
	assert.Len(t, s.Violations(), 5)
	assert.Contains(t, s.Violations()[0], "POST /api/v1/projects")

	// A refused request consumes no reply: a good one still gets it.
	status, _, got := send(t, s, "POST", "/api/v1/projects", `{"name":"Work"}`, tok)
	assert.Equal(t, http.StatusOK, status, "%s", got)
	assert.Len(t, s.Violations(), 5)

	// A body where the route takes none, and a GET with a body.
	s.Reply("DELETE", "/api/v1/projects/"+Work.ID.String(), NoContent())
	status, _, _ = send(t, s, "DELETE", "/api/v1/projects/"+Work.ID.String(), `{"x":1}`, tok)
	assert.Equal(t, http.StatusBadRequest, status)
	status, _, _ = send(t, s, "DELETE", "/api/v1/projects/"+Work.ID.String(), `{}`, tok)
	assert.Equal(t, http.StatusNoContent, status, "a route with no body takes {}, as the server does")
	status, _, _ = send(t, s, "GET", "/api/v1/me", `{}`, tok)
	assert.Equal(t, http.StatusBadRequest, status)

	// PUT labels needs label_ids present and not null.
	s.Reply("PUT", "/api/v1/tasks/a3f9/labels", OK(Task()))
	status, _, got = send(t, s, "PUT", "/api/v1/tasks/a3f9/labels", `{"label_ids":null}`, tok)
	assert.Equal(t, http.StatusBadRequest, status, "%s", got)
	status, _, _ = send(t, s, "PUT", "/api/v1/tasks/a3f9/labels", `{"label_ids":[]}`, tok)
	assert.Equal(t, http.StatusOK, status)
}

func TestFakeAPIRefusesUnknownQuery(t *testing.T) {
	s := NewRecorder()
	defer s.Close()
	tok := bearer(t)
	rows := []struct {
		target string
		field  string
		msg    string
	}{
		{"/api/v1/projects?colour=red", "colour", "not a parameter of this request"},
		{"/api/v1/projects?limit=1&limit=2", "limit", "limit was given more than once"},
		{"/api/v1/me?limit=1", "limit", "not a parameter of this request"},
		{"/api/v1/tasks?limit=", "limit", "limit must be a whole number"},
		{"/api/v1/tasks?where=%zz", "query", "the query string is not valid"},
	}
	for _, r := range rows {
		status, _, got := send(t, s, "GET", r.target, "", tok)
		assert.Equal(t, http.StatusBadRequest, status, r.target)
		code, msg, fields := readEnvelope(t, got)
		assert.Equal(t, "VALIDATION_ERROR", code)
		assert.Equal(t, "Invalid request parameters", msg)
		assert.Equal(t, []string{r.msg}, fields[r.field], r.target)
	}
	assert.Len(t, s.Violations(), len(rows))

	s.Reply("GET", "/api/v1/tasks", OK([]wire.Task{}))
	status, _, _ := send(t, s, "GET", "/api/v1/tasks?filter_id="+Work.ID.String()+"&limit=5", "", tok)
	assert.Equal(t, http.StatusOK, status)
	assert.Len(t, s.Violations(), len(rows))
	reqs := s.Requests()
	last := reqs[len(reqs)-1]
	assert.Equal(t, "filter_id="+Work.ID.String()+"&limit=5", last.RawQuery)
	assert.Equal(t, "5", last.Query.Get("limit"))
}

func TestFakeAPIUnqueuedRequestIsAViolation(t *testing.T) {
	s := NewRecorder()
	defer s.Close()
	status, h, got := send(t, s, "GET", "/api/v1/me", "", bearer(t))
	assert.Equal(t, http.StatusInternalServerError, status)
	code, _, _ := readEnvelope(t, got)
	assert.Equal(t, "UNKNOWN_ERROR", code)
	assert.Equal(t, "fake-1", h.Get("X-Request-Id"))
	require.Len(t, s.Violations(), 1)
	assert.Contains(t, s.Violations()[0], "GET /api/v1/me: no reply is queued")

	// New fails its test at cleanup with every violation.
	rec := &recordingTB{TB: t}
	s2 := New(rec)
	send(t, s2, "GET", "/api/v1/me", "", bearer(t))
	send(t, s2, "GET", "/api/v1/nowhere", "", bearer(t))
	rec.runCleanups()
	require.Len(t, rec.errors, 2)
	assert.Contains(t, rec.errors[0], "no reply is queued")
	assert.Contains(t, rec.errors[1], "no route")
}

func TestFakeAPIChecksHeaders(t *testing.T) {
	s := NewRecorder()
	defer s.Close()
	tok := bearer(t)

	// A user route without a token.
	status, _, _ := send(t, s, "GET", "/api/v1/me", "", "")
	assert.Equal(t, http.StatusUnauthorized, status)

	// A write without Content-Type: application/json.
	req, err := http.NewRequestWithContext(context.Background(), "POST", s.URL+"/api/v1/projects", strings.NewReader(`{"name":"x"}`))
	require.NoError(t, err)
	req.Header.Set("Authorization", tok)
	req.Header.Set("Content-Type", "text/plain")
	resp, err := LoopbackOnly().Do(req)
	require.NoError(t, err)
	resp.Body.Close()
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)

	// The public route takes a token and ignores it, as the server's does.
	s.Reply("GET", "/api/v1/config", OK(wire.PublicConfig{Environment: "test"}))
	status, _, _ = send(t, s, "GET", "/api/v1/config", "", tok)
	assert.Equal(t, http.StatusOK, status)

	// A malformed id, and a path that is not clean.
	status, _, _ = send(t, s, "DELETE", "/api/v1/projects/not-a-uuid", "", tok)
	assert.Equal(t, http.StatusNotFound, status)
	status, _, _ = send(t, s, "GET", "/api/v1/tasks/a3f9/../b", "", tok)
	assert.Equal(t, http.StatusNotFound, status)
	assert.Len(t, s.Violations(), 4)
}

func TestFakeAPIAnswersInOrderPerExactPath(t *testing.T) {
	s := NewRecorder()
	defer s.Close()
	tok := bearer(t)
	s.Reply("GET", "/api/v1/tasks/a3f9",
		Err(429, "BUSY", "Too many requests at once; try again in a moment", nil),
		OK(Task(Due("2026-12-02"))))
	s.Reply("GET", "/api/v1/tasks/a%2Fb", OK(Task()))

	status, h, got := send(t, s, "GET", "/api/v1/tasks/a3f9", "", tok)
	assert.Equal(t, http.StatusTooManyRequests, status)
	assert.Equal(t, "1", h.Get("Retry-After"), "BUSY carries Retry-After: 1, as the server's does")
	assert.Equal(t, "application/json; charset=utf-8", h.Get("Content-Type"))
	code, _, _ := readEnvelope(t, got)
	assert.Equal(t, "BUSY", code)

	status, h, got = send(t, s, "GET", "/api/v1/tasks/a3f9", "", tok)
	assert.Equal(t, http.StatusOK, status)
	assert.Equal(t, "fake-2", h.Get("X-Request-Id"))
	assert.Equal(t, "application/json; charset=utf-8", h.Get("Content-Type"))
	var task wire.Task
	require.NoError(t, json.Unmarshal(got, &task))
	assert.Equal(t, "2026-12-02", task.DueDate.String())

	// An escaped slash stays one segment, queued under the path as sent.
	status, _, _ = send(t, s, "GET", "/api/v1/tasks/a%2Fb", "", tok)
	assert.Equal(t, http.StatusOK, status)
	reqs := s.Requests()
	require.Len(t, reqs, 3)
	assert.Equal(t, "/api/v1/tasks/a%2Fb", reqs[2].Path)
	assert.Empty(t, s.Violations())
}

func TestTestEnvRefusesRealHosts(t *testing.T) {
	var dials atomic.Int32
	counting := func(ctx context.Context, network, addr string) (net.Conn, error) {
		dials.Add(1)
		var d net.Dialer
		return d.DialContext(ctx, network, addr)
	}
	c := loopbackOnly(counting)

	for _, target := range []string{
		"https://app.graytasks.com/api/v1/me",
		"http://example.com/",
		"http://127.0.0.1.nip.io/",
		"http://10.0.0.1/",
	} {
		resp, err := c.Get(target)
		if resp != nil {
			resp.Body.Close()
		}
		require.Error(t, err, target)
		assert.ErrorIs(t, err, errNotLoopback, target)
		assert.Zero(t, dials.Load(), "%s: refused before any dial", target)
	}

	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	v4 := httptest.NewServer(ok)
	defer v4.Close()
	resp, err := c.Get(v4.URL)
	require.NoError(t, err)
	resp.Body.Close()
	assert.Equal(t, http.StatusNoContent, resp.StatusCode)

	l, err := net.Listen("tcp", "[::1]:0")
	if err != nil {
		t.Logf("no IPv6 loopback here (%v); the [::1] case is skipped", err)
		return
	}
	v6 := httptest.NewUnstartedServer(ok)
	v6.Listener = l
	v6.Start()
	defer v6.Close()
	resp, err = c.Get(v6.URL)
	require.NoError(t, err)
	resp.Body.Close()
	assert.Equal(t, http.StatusNoContent, resp.StatusCode)
	assert.Equal(t, int32(2), dials.Load())
}

func TestFixtures(t *testing.T) {
	task := Task()
	assert.Equal(t, "a3f9c2e0-0000-4000-8000-000000000001", task.ID.String())
	assert.Equal(t, "a3f9", task.ShortID)
	assert.Equal(t, "Buy milk", task.Title)
	assert.Equal(t, Inbox.ID, task.ProjectID)
	assert.Equal(t, Inbox.Name, task.ProjectName)
	assert.Equal(t, 4, task.Priority)
	assert.True(t, Inbox.IsPersonal)
	assert.False(t, Work.IsPersonal)
	assert.Equal(t, Inbox.ID, Me().PersonalProjectID)
	assert.Equal(t, "2026-12-01", Me().Today.String())
	assert.Equal(t, "America/Chicago", Me().Timezone)
	require.NotNil(t, Me().DisplayName)
	assert.Equal(t, "Ethan", *Me().DisplayName)
	assert.Equal(t, "ethan", Me().Username)

	overdue := Task(Due("2026-11-28"))
	assert.True(t, overdue.IsOverdue)
	assert.False(t, Task(Due("2026-12-01")).IsOverdue)
	rep := Task(Repeating("FREQ=WEEKLY", "schedule"))
	assert.True(t, rep.IsRecurring)
	assert.Equal(t, "FREQ=WEEKLY", *rep.RRule)
	l := Task(Labels("money", "home"))
	assert.Equal(t, []string{"money", "home"}, l.Labels)
	require.Len(t, l.LabelIDs, 2)
	assert.Equal(t, LabelID("money"), l.LabelIDs[0])
	assert.NotEqual(t, l.LabelIDs[0], l.LabelIDs[1])

	// Every fixture encodes.
	for _, v := range []any{Me(), Inbox, Work, task, overdue, rep, l} {
		_, err := json.Marshal(v)
		assert.NoError(t, err)
	}
	// A bad date is caught when the fake encodes it, not hidden.
	s := NewRecorder()
	defer s.Close()
	s.Reply("GET", "/api/v1/tasks/a3f9", OK(Task(Due("2026-02-30"))))
	status, _, _ := send(t, s, "GET", "/api/v1/tasks/a3f9", "", bearer(t))
	assert.Equal(t, http.StatusInternalServerError, status)
	require.Len(t, s.Violations(), 1)
	assert.Contains(t, s.Violations()[0], "cannot be encoded")
}

func TestRoutes(t *testing.T) {
	seen := map[string]bool{}
	for _, r := range Routes() {
		key := r.Method + " " + r.Pattern
		assert.False(t, seen[key], "%s is listed twice", key)
		seen[key] = true
		assert.True(t, strings.HasPrefix(r.Pattern, "/api/v1/"), key)
		if r.Method == http.MethodGet {
			assert.Nil(t, r.Body, "%s: a GET takes no body", key)
		}
		assert.Equal(t, r.Pattern == "/api/v1/config", r.Public, key)
	}
	assert.Len(t, seen, 31)
}

// recordingTB is a testing.TB whose Errorf and Cleanup are recorded, so that
// a test can see what New does to its test at cleanup.
type recordingTB struct {
	testing.TB
	errors   []string
	cleanups []func()
}

func (r *recordingTB) Helper()          {}
func (r *recordingTB) Cleanup(f func()) { r.cleanups = append(r.cleanups, f) }
func (r *recordingTB) Errorf(format string, args ...any) {
	r.errors = append(r.errors, fmt.Sprintf(format, args...))
}

func (r *recordingTB) runCleanups() {
	for i := len(r.cleanups) - 1; i >= 0; i-- {
		r.cleanups[i]()
	}
}
