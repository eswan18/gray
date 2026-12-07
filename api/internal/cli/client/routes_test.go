package client

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/fakeapi"
	"github.com/eswan18/gray/api/wire"
)

func TestEveryMethodSendsTheDocumentedRequest(t *testing.T) {
	task := fakeapi.Task()
	work := fakeapi.Work.ID.String()
	label := labelID.String()
	filter := filterID.String()
	where := "due_date < '2026-12-08' AND title LIKE '%milk%'"
	completedAt := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	full := wire.TaskCreate{
		Title: "Buy milk", ProjectID: &fakeapi.Work.ID, Description: ptr("2%"), Priority: ptr(1),
		DueDate: ptr(mustDate("2026-12-02")), DueTime: ptr(mustTime("09:30")), ReadyDate: ptr(mustDate("2026-12-01")),
		ReadyLeadDays: ptr(1), RRule: ptr("FREQ=WEEKLY"), RepeatMode: ptr("schedule"), OverdueMode: ptr("stay"),
		CompletedAt: &completedAt, LabelIDs: []uuid.UUID{labelID},
	}
	rows := []struct {
		name  string
		verb  string
		path  string
		query string
		body  string // "" for none
		reply fakeapi.Reply
		call  func(context.Context, *Client) error
	}{
		{"PublicConfig", "GET", "/api/v1/config", "", "", fakeapi.OK(sampleConfig),
			func(ctx context.Context, c *Client) error { return ignore(c.PublicConfig(ctx)) }},
		{"Me", "GET", "/api/v1/me", "", "", fakeapi.OK(fakeapi.Me()),
			func(ctx context.Context, c *Client) error { return ignore(c.Me(ctx)) }},
		{"UpdateMe", "PATCH", "/api/v1/me", "", `{"display_name":null,"timezone":"Europe/Paris"}`, fakeapi.OK(fakeapi.Me()),
			func(ctx context.Context, c *Client) error {
				return ignore(c.UpdateMe(ctx, wire.UserPatch{DisplayName: wire.Null[string](), Timezone: wire.Some("Europe/Paris")}))
			}},
		{"ListProjects", "GET", "/api/v1/projects", "limit=10&offset=20&order=asc&sort=name", "", fakeapi.OK([]wire.Project{}),
			func(ctx context.Context, c *Client) error {
				return ignore(c.ListProjects(ctx, wire.ListParams{Limit: 10, Offset: 20, Sort: "name", Order: "asc"}))
			}},
		{"ListProjects, negatives left out", "GET", "/api/v1/projects", "", "", fakeapi.OK([]wire.Project{}),
			func(ctx context.Context, c *Client) error {
				return ignore(c.ListProjects(ctx, wire.ListParams{Limit: -1, Offset: -5}))
			}},
		{"CreateProject", "POST", "/api/v1/projects", "", `{"name":"Work"}`, fakeapi.OK(fakeapi.Work),
			func(ctx context.Context, c *Client) error {
				return ignore(c.CreateProject(ctx, wire.ProjectCreate{Name: "Work"}))
			}},
		{"UpdateProject", "PATCH", "/api/v1/projects/" + work, "", `{"name":"Office"}`, fakeapi.OK(fakeapi.Work),
			func(ctx context.Context, c *Client) error {
				return ignore(c.UpdateProject(ctx, fakeapi.Work.ID, wire.ProjectPatch{Name: wire.Some("Office")}))
			}},
		{"DeleteProject", "DELETE", "/api/v1/projects/" + work, "", "", fakeapi.NoContent(),
			func(ctx context.Context, c *Client) error { return c.DeleteProject(ctx, fakeapi.Work.ID) }},
		{"ListLabels", "GET", "/api/v1/projects/" + work + "/labels", "sort=name", "", fakeapi.OK([]wire.Label{}),
			func(ctx context.Context, c *Client) error {
				return ignore(c.ListLabels(ctx, fakeapi.Work.ID, wire.ListParams{Sort: "name"}))
			}},
		{"CreateLabel", "POST", "/api/v1/projects/" + work + "/labels", "", `{"name":"home"}`, fakeapi.OK(sampleLabel),
			func(ctx context.Context, c *Client) error {
				return ignore(c.CreateLabel(ctx, fakeapi.Work.ID, wire.LabelCreate{Name: "home"}))
			}},
		{"UpdateLabel", "PATCH", "/api/v1/labels/" + label, "", `{"name":"house"}`, fakeapi.OK(sampleLabel),
			func(ctx context.Context, c *Client) error {
				return ignore(c.UpdateLabel(ctx, labelID, wire.LabelPatch{Name: wire.Some("house")}))
			}},
		{"DeleteLabel", "DELETE", "/api/v1/labels/" + label, "", "", fakeapi.NoContent(),
			func(ctx context.Context, c *Client) error { return c.DeleteLabel(ctx, labelID) }},
		{"ListTasks", "GET", "/api/v1/tasks", "limit=5&order=desc&sort=due_date&where=true", "", fakeapi.OK([]wire.Task{}),
			func(ctx context.Context, c *Client) error {
				return ignore(c.ListTasks(ctx, wire.TaskListParams{
					ListParams: wire.ListParams{Limit: 5, Sort: "due_date", Order: "desc"}, Where: ptr("true")}))
			}},
		{"ListTasks of the zero value", "GET", "/api/v1/tasks", "", "", fakeapi.OK([]wire.Task{}),
			func(ctx context.Context, c *Client) error { return ignore(c.ListTasks(ctx, wire.TaskListParams{})) }},
		{"ListTasks with an empty where", "GET", "/api/v1/tasks", "", "", fakeapi.OK([]wire.Task{}),
			func(ctx context.Context, c *Client) error {
				return ignore(c.ListTasks(ctx, wire.TaskListParams{Where: ptr("")}))
			}},
		{"ListTasks with a filter and a project", "GET", "/api/v1/tasks",
			"filter_id=" + filter + "&offset=3&project_id=" + work, "", fakeapi.OK([]wire.Task{}),
			func(ctx context.Context, c *Client) error {
				return ignore(c.ListTasks(ctx, wire.TaskListParams{ListParams: wire.ListParams{Offset: 3},
					FilterID: &filterID, ProjectID: &fakeapi.Work.ID}))
			}},
		{"ListTasks with a where that needs escaping", "GET", "/api/v1/tasks",
			"where=due_date+%3C+%272026-12-08%27+AND+title+LIKE+%27%25milk%25%27", "", fakeapi.OK([]wire.Task{}),
			func(ctx context.Context, c *Client) error {
				return ignore(c.ListTasks(ctx, wire.TaskListParams{Where: &where}))
			}},
		{"CreateTask", "POST", "/api/v1/tasks", "", `{"title":"x"}`, fakeapi.OK(task),
			func(ctx context.Context, c *Client) error {
				return ignore(c.CreateTask(ctx, wire.TaskCreate{Title: "x"}))
			}},
		{"CreateTask with every member", "POST", "/api/v1/tasks", "",
			`{"title":"Buy milk","project_id":"` + work + `","description":"2%","priority":1,"due_date":"2026-12-02",` +
				`"due_time":"09:30","ready_date":"2026-12-01","ready_lead_days":1,"rrule":"FREQ=WEEKLY",` +
				`"repeat_mode":"schedule","overdue_mode":"stay","completed_at":"2026-11-30T10:00:00Z","label_ids":["` + label + `"]}`,
			fakeapi.OK(task),
			func(ctx context.Context, c *Client) error { return ignore(c.CreateTask(ctx, full)) }},
		{"CreateTask with a filter-like title", "POST", "/api/v1/tasks", "", `{"title":"a < b & c > d"}`, fakeapi.OK(task),
			func(ctx context.Context, c *Client) error {
				return ignore(c.CreateTask(ctx, wire.TaskCreate{Title: "a < b & c > d"}))
			}},
		{"GetTask", "GET", "/api/v1/tasks/a3f9", "", "", fakeapi.OK(task),
			func(ctx context.Context, c *Client) error { return ignore(c.GetTask(ctx, "a3f9")) }},
		{"UpdateTask", "PATCH", "/api/v1/tasks/a3f9", "", `{"due_date":null}`, fakeapi.OK(task),
			func(ctx context.Context, c *Client) error {
				return ignore(c.UpdateTask(ctx, "a3f9", wire.TaskPatch{DueDate: wire.Null[wire.Date]()}))
			}},
		{"DeleteTask", "DELETE", "/api/v1/tasks/a3f9", "", "", fakeapi.NoContent(),
			func(ctx context.Context, c *Client) error { return c.DeleteTask(ctx, "a3f9") }},
		{"CompleteTask", "POST", "/api/v1/tasks/a3f9/complete", "", `{"occurrence_date":"2026-12-01"}`, fakeapi.OK(task),
			func(ctx context.Context, c *Client) error {
				return ignore(c.CompleteTask(ctx, "a3f9", wire.CompleteRequest{OccurrenceDate: &occurrence}))
			}},
		{"CompleteTask without an occurrence date", "POST", "/api/v1/tasks/a3f9/complete", "", `{}`, fakeapi.OK(task),
			func(ctx context.Context, c *Client) error {
				return ignore(c.CompleteTask(ctx, "a3f9", wire.CompleteRequest{}))
			}},
		{"SkipTask", "POST", "/api/v1/tasks/a3f9/skip", "", `{"occurrence_date":"2026-12-01"}`, fakeapi.OK(task),
			func(ctx context.Context, c *Client) error {
				return ignore(c.SkipTask(ctx, "a3f9", wire.CompleteRequest{OccurrenceDate: &occurrence}))
			}},
		{"ReopenTask", "POST", "/api/v1/tasks/a3f9/reopen", "", "", fakeapi.OK(task),
			func(ctx context.Context, c *Client) error { return ignore(c.ReopenTask(ctx, "a3f9")) }},
		{"MoveTask", "POST", "/api/v1/tasks/a3f9/move", "", `{"project_id":"` + work + `"}`,
			fakeapi.OK(wire.MoveResult{Task: task, RemovedLabels: []string{"home"}}),
			func(ctx context.Context, c *Client) error {
				return ignore(c.MoveTask(ctx, "a3f9", wire.MoveRequest{ProjectID: fakeapi.Work.ID}))
			}},
		{"SetTaskLabels", "PUT", "/api/v1/tasks/a3f9/labels", "", `{"label_ids":["` + label + `"]}`, fakeapi.OK(task),
			func(ctx context.Context, c *Client) error {
				return ignore(c.SetTaskLabels(ctx, "a3f9", []uuid.UUID{labelID}))
			}},
		{"SetTaskLabels(nil)", "PUT", "/api/v1/tasks/a3f9/labels", "", `{"label_ids":[]}`, fakeapi.OK(task),
			func(ctx context.Context, c *Client) error { return ignore(c.SetTaskLabels(ctx, "a3f9", nil)) }},
		{"ListComments", "GET", "/api/v1/tasks/a3f9/comments", "limit=1000", "", fakeapi.OK([]wire.Comment{}),
			func(ctx context.Context, c *Client) error {
				return ignore(c.ListComments(ctx, "a3f9", wire.ListParams{Limit: 1000}))
			}},
		{"ListTaskEvents", "GET", "/api/v1/tasks/a3f9/events", "limit=1", "", fakeapi.OK([]wire.TaskEvent{}),
			func(ctx context.Context, c *Client) error {
				return ignore(c.ListTaskEvents(ctx, "a3f9", wire.ListParams{Limit: 1}))
			}},
		{"TaskRecord", "GET", "/api/v1/tasks/a3f9/record", "", "", fakeapi.OK(fakeapi.Record()),
			func(ctx context.Context, c *Client) error { return ignore(c.TaskRecord(ctx, "a3f9")) }},
		{"SendFeedback", "POST", "/api/v1/feedback", "", `{"kind":"idea","message":"Dark mode","context":{"client":"cli","cli_version":"1.2.3"}}`,
			fakeapi.NoContent(),
			func(ctx context.Context, c *Client) error {
				return c.SendFeedback(ctx, wire.FeedbackCreate{Kind: "idea", Message: "Dark mode",
					Context: &wire.FeedbackContext{Client: ptr("cli"), CLIVersion: ptr("1.2.3")}})
			}},
		{"SendFeedback without a context", "POST", "/api/v1/feedback", "", `{"kind":"bug","message":"x"}`, fakeapi.NoContent(),
			func(ctx context.Context, c *Client) error {
				return c.SendFeedback(ctx, wire.FeedbackCreate{Kind: "bug", Message: "x"})
			}},
		{"CreateComment", "POST", "/api/v1/tasks/a3f9/comments", "", `{"body":"hi"}`, fakeapi.OK(sampleComment),
			func(ctx context.Context, c *Client) error {
				return ignore(c.CreateComment(ctx, "a3f9", wire.CommentCreate{Body: "hi"}))
			}},
		{"ListFilters", "GET", "/api/v1/filters", "", "", fakeapi.OK([]wire.SavedFilter{}),
			func(ctx context.Context, c *Client) error { return ignore(c.ListFilters(ctx, wire.ListParams{})) }},
		{"CreateFilter without Position", "POST", "/api/v1/filters", "", `{"name":"soon","where":"due_date < '2026-12-08'"}`,
			fakeapi.OK(sampleFilter),
			func(ctx context.Context, c *Client) error {
				return ignore(c.CreateFilter(ctx, wire.FilterCreate{Name: "soon", Where: "due_date < '2026-12-08'"}))
			}},
		{"CreateFilter with Position", "POST", "/api/v1/filters", "", `{"name":"soon","where":"true","position":"a"}`,
			fakeapi.OK(sampleFilter),
			func(ctx context.Context, c *Client) error {
				return ignore(c.CreateFilter(ctx, wire.FilterCreate{Name: "soon", Where: "true", Position: ptr("a")}))
			}},
		{"GetFilter", "GET", "/api/v1/filters/" + filter, "", "", fakeapi.OK(sampleFilter),
			func(ctx context.Context, c *Client) error { return ignore(c.GetFilter(ctx, filterID)) }},
		{"DeleteFilter", "DELETE", "/api/v1/filters/" + filter, "", "", fakeapi.NoContent(),
			func(ctx context.Context, c *Client) error { return c.DeleteFilter(ctx, filterID) }},
		{"ValidateFilter", "POST", "/api/v1/filters/validate", "", `{"where":"due_date <"}`,
			fakeapi.OK(wire.FilterValidation{Valid: false, Error: &wire.FilterError{Kind: "syntax", Message: "x", Position: ptr(11)}}),
			func(ctx context.Context, c *Client) error { return ignore(c.ValidateFilter(ctx, "due_date <")) }},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			h := newHarness(t)
			h.fake.Reply(row.verb, row.path, row.reply)
			require.NoError(t, row.call(context.Background(), h.c))
			reqs := h.fake.Requests()
			require.Len(t, reqs, 1)
			assert.Equal(t, row.verb, reqs[0].Method)
			assert.Equal(t, row.path, reqs[0].Path)
			assert.Equal(t, row.query, reqs[0].RawQuery)
			assert.Equal(t, row.body, string(reqs[0].Body))
		})
	}
}

func TestEveryMethodDecodesItsAnswer(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.fake.Reply("POST", "/api/v1/tasks/a3f9/move",
		fakeapi.OK(wire.MoveResult{Task: fakeapi.Task(), RemovedLabels: []string{"home"}}))
	moved, err := h.c.MoveTask(ctx, "a3f9", wire.MoveRequest{ProjectID: fakeapi.Work.ID})
	require.NoError(t, err)
	assert.Equal(t, []string{"home"}, moved.Value.RemovedLabels)
	assert.Equal(t, "Buy milk", moved.Value.Task.Title)

	h.fake.Reply("GET", "/api/v1/projects", fakeapi.OK([]wire.Project{fakeapi.Inbox, fakeapi.Work}))
	ps, err := h.c.ListProjects(ctx, wire.ListParams{})
	require.NoError(t, err)
	assert.Equal(t, []wire.Project{fakeapi.Inbox, fakeapi.Work}, ps.Value)

	h.fake.Reply("GET", "/api/v1/me", fakeapi.OK(fakeapi.Me()))
	me, err := h.c.Me(ctx)
	require.NoError(t, err)
	assert.Equal(t, fakeapi.Me(), me.Value)
	var raw wire.User
	require.NoError(t, json.Unmarshal(me.Raw, &raw))
	assert.Equal(t, fakeapi.Me(), raw)
}

func TestTaskReferenceIsEscaped(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.fake.Reply("GET", "/api/v1/tasks/a%2Fb", fakeapi.OK(fakeapi.Task()))
	_, err := h.c.GetTask(ctx, "a/b")
	require.NoError(t, err)
	h.fake.Reply("GET", "/api/v1/tasks/x%3Fwhere=1%23f", fakeapi.OK(fakeapi.Task()))
	_, err = h.c.GetTask(ctx, "x?where=1#f")
	require.NoError(t, err)
	reqs := h.fake.Requests()
	require.Len(t, reqs, 2)
	assert.Equal(t, "/api/v1/tasks/a%2Fb", reqs[0].Path)
	assert.Equal(t, "/api/v1/tasks/x%3Fwhere=1%23f", reqs[1].Path)
	assert.Empty(t, reqs[1].RawQuery)

	// A reference that would be no path segment at all is refused unsent.
	for _, ref := range []string{"", ".", ".."} {
		err := h.c.DeleteTask(ctx, ref)
		assert.ErrorContains(t, err, "not a task reference", "%q", ref)
	}
	assert.Len(t, h.fake.Requests(), 2)
}

func TestRequestBodiesHoldNoNull(t *testing.T) {
	// The client sends what the wire types encode. The create types and
	// CompleteRequest leave an absent optional member out (omitzero); this
	// fails if one ever encodes null again, which an older server, or one
	// that does not know the member, would refuse.
	for _, v := range []any{
		wire.TaskCreate{Title: "x"}, wire.FilterCreate{Name: "n", Where: "true"}, wire.CompleteRequest{},
		wire.ProjectCreate{Name: "n"}, wire.LabelCreate{Name: "n"}, wire.CommentCreate{Body: "b"},
		wire.MoveRequest{}, wire.FilterValidateRequest{}, wire.TaskLabelsRequest{LabelIDs: []uuid.UUID{}},
		wire.TaskPatch{}, wire.UserPatch{}, wire.ProjectPatch{}, wire.LabelPatch{},
	} {
		body, err := jsonBody(v)
		require.NoError(t, err)
		assert.NotContains(t, string(body), "null", "%T", v)
		// And every member a create type has is one the request type has,
		// so the strict server accepts it.
		var m map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(body, &m))
		for name := range m {
			assert.True(t, hasMember(reflect.TypeOf(v), name), "%T.%s", v, name)
		}
	}
}

func hasMember(t reflect.Type, name string) bool {
	for i := range t.NumField() {
		tag, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
		if tag == name {
			return true
		}
	}
	return false
}

func TestEveryRouteIsOneTheFakeKnows(t *testing.T) {
	// The fake's table is exactly the routes the client calls, so that
	// Task 5's check of it against the server's covers the client.
	known := map[string]bool{}
	for _, r := range fakeapi.Routes() {
		known[r.Method+" "+r.Pattern] = true
	}
	used := map[string]bool{}
	for _, m := range methods() {
		used[m.verb+" "+pattern(m.path)] = true
	}
	assert.Equal(t, known, used)
}

// pattern turns a path as sent into its route pattern.
func pattern(path string) string {
	segs := strings.Split(path, "/")
	for i, s := range segs {
		switch {
		case i > 0 && segs[i-1] == "tasks" && s != "":
			segs[i] = "{ref}"
		case uuid.Validate(s) == nil:
			segs[i] = "{id}"
		}
	}
	return strings.Join(segs, "/")
}

func mustTime(s string) wire.TimeOfDay {
	t, err := wire.ParseTimeOfDay(s)
	if err != nil {
		return wire.TimeOfDay{}
	}
	return t
}
