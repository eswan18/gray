package clitest

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/api"
	"github.com/eswan18/gray/api/internal/auth/idptest"
	"github.com/eswan18/gray/api/internal/cli/client"
	"github.com/eswan18/gray/api/internal/cli/fakeapi"
	"github.com/eswan18/gray/api/internal/cli/prefs"
	"github.com/eswan18/gray/api/wire"
)

// cliCalls is every route of the server's route table that the command-line
// client calls: its client has one method for each (client's
// TestEveryRouteIsOneTheFakeKnows), and fakeapi stands in for each.
var cliCalls = []string{
	"GET /api/v1/config",
	"GET /api/v1/me",
	"PATCH /api/v1/me",
	"GET /api/v1/projects",
	"POST /api/v1/projects",
	"PATCH /api/v1/projects/{id}",
	"DELETE /api/v1/projects/{id}",
	"GET /api/v1/projects/{id}/labels",
	"POST /api/v1/projects/{id}/labels",
	"PATCH /api/v1/labels/{id}",
	"DELETE /api/v1/labels/{id}",
	"GET /api/v1/tasks",
	"POST /api/v1/tasks",
	"GET /api/v1/tasks/{ref}",
	"PATCH /api/v1/tasks/{ref}",
	"DELETE /api/v1/tasks/{ref}",
	"POST /api/v1/tasks/{ref}/complete",
	"POST /api/v1/tasks/{ref}/reopen",
	"POST /api/v1/tasks/{ref}/skip",
	"POST /api/v1/tasks/{ref}/move",
	"PUT /api/v1/tasks/{ref}/labels",
	"GET /api/v1/tasks/{ref}/comments",
	"POST /api/v1/tasks/{ref}/comments",
	"GET /api/v1/filters",
	"POST /api/v1/filters",
	"POST /api/v1/filters/validate",
	"GET /api/v1/filters/{id}",
	"DELETE /api/v1/filters/{id}",
}

// notCalled is every other route of the server's, and why the CLI does not
// call it. A route the server gains fails TestFakeAPIRoutesExistOnTheServer
// until it is put in one list or the other.
var notCalled = map[string]string{
	"GET /api/health":                "the platform's readiness probe",
	"GET /api/live":                  "the platform's liveness probe",
	"GET /oauth/login":               "the browser's sign-in, with cookies",
	"GET /oauth/callback":            "the browser's sign-in, with cookies",
	"POST /api/v1/logout":            "the browser's sign-out, of cookies; gray logout is local (the owner's ruling)",
	"GET /api/v1/projects/{id}":      "projects are named from the list (design 6.1)",
	"GET /api/v1/tasks/{ref}/events": "no command shows a task's history yet",
	"PATCH /api/v1/comments/{id}":    "comments are not edited from the command line",
	"DELETE /api/v1/comments/{id}":   "comments are not deleted from the command line",
	"PATCH /api/v1/filters/{id}":     "a filter is replaced by saving it again",
}

func TestFakeAPIRoutesExistOnTheServer(t *testing.T) {
	server := map[string]api.Route{}
	for _, r := range api.Routes() {
		server[r.Method+" "+r.Path] = r
	}
	fake := map[string]fakeapi.Route{}
	for _, r := range fakeapi.Routes() {
		fake[r.Method+" "+r.Pattern] = r
	}

	// Every route the fake answers is the server's, behind the same access:
	// public for /config, which gets no token, and otherwise a signed-in
	// user with the scope the method needs.
	for key, fr := range fake {
		sr, ok := server[key]
		if !assert.True(t, ok, "the fake answers %s, which the server does not", key) {
			continue
		}
		if fr.Public {
			assert.Equal(t, api.Public, sr.Access, key)
			continue
		}
		assert.Equal(t, api.User, sr.Access, key)
		want := api.ScopeWrite
		if fr.Method == http.MethodGet {
			want = api.ScopeRead
		}
		assert.Equal(t, want, sr.Scope, key)
	}

	// The routes the CLI calls are exactly the fake's, and each is the
	// server's.
	keys := make([]string, 0, len(fake))
	for k := range fake {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	calls := slices.Clone(cliCalls)
	sort.Strings(calls)
	assert.Equal(t, calls, keys, "cliCalls and fakeapi.Routes differ")

	// Every server route is either called or listed as not called, never
	// both, and every route listed as not called exists.
	for key := range server {
		_, called := fake[key]
		_, skipped := notCalled[key]
		assert.True(t, called != skipped, "%s: called %v, listed as not called %v", key, called, skipped)
	}
	for key := range notCalled {
		_, ok := server[key]
		assert.True(t, ok, "notCalled lists %s, which the server does not have", key)
	}
}

// TestClientCallsEveryRouteOfTheServer drives the CLI's own client, with
// its encoders, every query parameter its lists take and a body for every
// route that has one, through every route of the fake's table against the
// real server, as a signed-in user: each answers success. So the fake's
// table, which the CLI's tests run against, is what the server answers.
func TestClientCallsEveryRouteOfTheServer(t *testing.T) {
	h := New(t)
	server, err := prefs.ParseServer(h.ServerURL)
	require.NoError(t, err)
	token := h.IDP.BearerToken(idptest.NewSub(), "gray:read gray:write")
	c := client.New(client.Options{Server: server, Tokens: staticTokens(token), Timezone: "UTC", HTTP: h.HTTP()})
	ctx := context.Background()
	ok := func(err error, what string) {
		t.Helper()
		require.NoError(t, err, what)
	}
	page := wire.ListParams{Limit: 50, Offset: 0, Order: "asc"}
	sorted := func(key string) wire.ListParams { p := page; p.Sort = key; return p }
	ptr := func(s string) *string { return &s }

	_, err = c.PublicConfig(ctx)
	ok(err, "PublicConfig")
	me, err := c.Me(ctx)
	ok(err, "Me")
	_, err = c.UpdateMe(ctx, wire.UserPatch{DisplayName: wire.Some("Drift")})
	ok(err, "UpdateMe")
	today := me.Value.Today

	_, err = c.ListProjects(ctx, sorted("name"))
	ok(err, "ListProjects")
	project, err := c.CreateProject(ctx, wire.ProjectCreate{Name: "Drift"})
	ok(err, "CreateProject")
	_, err = c.UpdateProject(ctx, project.Value.ID, wire.ProjectPatch{Name: wire.Some("Drift 2")})
	ok(err, "UpdateProject")
	_, err = c.ListLabels(ctx, project.Value.ID, sorted("name"))
	ok(err, "ListLabels")
	label, err := c.CreateLabel(ctx, project.Value.ID, wire.LabelCreate{Name: "errand"})
	ok(err, "CreateLabel")
	_, err = c.UpdateLabel(ctx, label.Value.ID, wire.LabelPatch{Name: wire.Some("errands")})
	ok(err, "UpdateLabel")

	task, err := c.CreateTask(ctx, wire.TaskCreate{Title: "Drift", ProjectID: &project.Value.ID, DueDate: &today,
		LabelIDs: []uuid.UUID{label.Value.ID}})
	ok(err, "CreateTask")
	ref := task.Value.ShortID
	_, err = c.ListTasks(ctx, wire.TaskListParams{ListParams: sorted("due_date"), Where: ptr("title ILIKE '%drift%'"),
		ProjectID: &project.Value.ID})
	ok(err, "ListTasks")
	_, err = c.GetTask(ctx, ref)
	ok(err, "GetTask")
	_, err = c.UpdateTask(ctx, ref, wire.TaskPatch{Title: wire.Some("Drift 2")})
	ok(err, "UpdateTask")
	_, err = c.SetTaskLabels(ctx, ref, []uuid.UUID{label.Value.ID})
	ok(err, "SetTaskLabels")
	_, err = c.CreateComment(ctx, ref, wire.CommentCreate{Body: "a comment"})
	ok(err, "CreateComment")
	_, err = c.ListComments(ctx, ref, sorted("created_at"))
	ok(err, "ListComments")
	_, err = c.CompleteTask(ctx, ref, wire.CompleteRequest{OccurrenceDate: &today})
	ok(err, "CompleteTask")
	_, err = c.ReopenTask(ctx, ref)
	ok(err, "ReopenTask")

	repeating, err := c.CreateTask(ctx, wire.TaskCreate{Title: "Water plants", DueDate: &today, RRule: ptr("FREQ=DAILY")})
	ok(err, "CreateTask (repeating)")
	_, err = c.SkipTask(ctx, repeating.Value.ID.String(), wire.CompleteRequest{OccurrenceDate: &today})
	ok(err, "SkipTask")
	_, err = c.MoveTask(ctx, repeating.Value.ID.String(), wire.MoveRequest{ProjectID: project.Value.ID})
	ok(err, "MoveTask")

	filter, err := c.CreateFilter(ctx, wire.FilterCreate{Name: "everything", Where: "true"})
	ok(err, "CreateFilter")
	_, err = c.ListFilters(ctx, sorted("position"))
	ok(err, "ListFilters")
	_, err = c.GetFilter(ctx, filter.Value.ID)
	ok(err, "GetFilter")
	_, err = c.ValidateFilter(ctx, "due_date < today")
	ok(err, "ValidateFilter")
	_, err = c.ListTasks(ctx, wire.TaskListParams{ListParams: sorted("title"), FilterID: &filter.Value.ID})
	ok(err, "ListTasks (filter_id)")
	ok(c.DeleteFilter(ctx, filter.Value.ID), "DeleteFilter")

	ok(c.DeleteTask(ctx, ref), "DeleteTask")
	ok(c.DeleteTask(ctx, repeating.Value.ID.String()), "DeleteTask (repeating)")
	ok(c.DeleteLabel(ctx, label.Value.ID), "DeleteLabel")
	ok(c.DeleteProject(ctx, project.Value.ID), "DeleteProject")

	// Every route of the fake's table was called, so each is known to work
	// against the server as the client sends it.
	mux := http.NewServeMux()
	for _, r := range fakeapi.Routes() {
		mux.Handle(r.Method+" "+r.Pattern, http.NotFoundHandler())
	}
	seen := map[string]bool{}
	for _, line := range h.Requests() {
		method, path, _ := cut(line, " ")
		req := &http.Request{Method: method, URL: &url.URL{Path: path}, Host: "x"}
		if _, pattern := mux.Handler(req); pattern != "" {
			seen[pattern] = true
		}
	}
	for _, r := range fakeapi.Routes() {
		assert.True(t, seen[r.Method+" "+r.Pattern], "%s %s was never called", r.Method, r.Pattern)
	}
}

// TestFakeAPIAgreesWithTheServer sends every fakeapi.Probes request to the
// real handler and holds its answer to the probe: the status, the envelope
// and the headers named. fakeapi's own test holds the fake to the same
// table, so the fake answers these requests as the server does.
func TestFakeAPIAgreesWithTheServer(t *testing.T) {
	h := New(t)
	token := h.IDP.BearerToken(idptest.NewSub(), "gray:read gray:write")

	for _, p := range fakeapi.Probes() {
		t.Run(p.Name, func(t *testing.T) {
			status, header, got := h.Send(t, p.Method, p.Target, p.Body, p.HeaderWith(token))
			assert.Equal(t, p.Status, status, "%s: %s", p.Source, got)
			for k, v := range p.Headers {
				assert.Equal(t, v, header.Get(k), "%s (%s)", k, p.Source)
			}
			if p.Code == "" {
				return
			}
			e := decodeEnvelope(t, got)
			assert.Equal(t, p.Code, e.Code, p.Source)
			assert.Equal(t, p.Message, e.Message, p.Source)
			assert.Equal(t, p.Fields, e.Fields, p.Source)
		})
	}
}
