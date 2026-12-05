package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/api"
	"github.com/eswan18/gray/api/wire"
)

// aliceWorld is what Alice has, for Bob to try to reach.
type aliceWorld struct {
	project, label, comment, filter string
	task                            wire.Task
	personal                        string
}

func (e *env) aliceWorld(t *testing.T, alice *client) aliceWorld {
	t.Helper()
	var me wire.User
	alice.mustDo(t, http.MethodGet, path("me"), nil, &me)
	var p wire.Project
	alice.mustDo(t, http.MethodPost, path("projects"), map[string]string{"name": "Alice's"}, &p)
	var l wire.Label
	alice.mustDo(t, http.MethodPost, path("projects", p.ID.String(), "labels"), map[string]string{"name": "secret"}, &l)
	var task wire.Task
	alice.mustDo(t, http.MethodPost, path("tasks"), map[string]any{"title": "Alice's task", "project_id": p.ID,
		"due_date": me.Today, "rrule": "FREQ=DAILY", "repeat_mode": "schedule", "label_ids": []uuid.UUID{l.ID}}, &task)
	var c wire.Comment
	alice.mustDo(t, http.MethodPost, path("tasks", task.ShortID, "comments"), map[string]string{"body": "private"}, &c)
	var f wire.SavedFilter
	alice.mustDo(t, http.MethodPost, path("filters"), map[string]string{"name": "mine", "where": "true"}, &f)
	return aliceWorld{project: p.ID.String(), label: l.ID.String(), comment: c.ID.String(), filter: f.ID.String(),
		task: task, personal: me.PersonalProjectID.String()}
}

// Two people never see or change each other's rows through any route:
// Bob, through every route that takes an id, a task reference or a filter
// id, gets NOT_FOUND for each of Alice's, by full id, by hex and by short
// id; his lists hold nothing of hers; and her rows are unchanged
// afterwards. A label Bob cannot see is refused as not his project's.
func TestTwoUsersNeverSeeEachOthersData(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	alice, bob := e.user(), e.sessionClient()
	a := e.aliceWorld(t, alice)
	before := e.snapshot(t, alice, a)

	var bobsTask wire.Task
	bob.mustDo(t, http.MethodPost, path("tasks"), map[string]string{"title": "Bob's"}, &bobsTask)

	refs := []string{a.task.ID.String(), a.task.ShortID, strings.ReplaceAll(a.task.ID.String(), "-", ""),
		strings.ToUpper(a.task.ShortID)}
	type call struct {
		method, path string
		body         any
	}
	calls := []call{
		{"GET", path("projects", a.project), nil},
		{"PATCH", path("projects", a.project), map[string]string{"name": "Bob's now"}},
		{"DELETE", path("projects", a.project), nil},
		{"GET", path("projects", a.personal), nil},
		{"DELETE", path("projects", a.personal), nil},
		{"GET", path("projects", a.project, "labels"), nil},
		{"GET", "/api/internal/projects/" + a.project + "/home", nil},
		{"GET", "/api/internal/projects/" + a.personal + "/home", nil},
		{"POST", path("projects", a.project, "labels"), map[string]string{"name": "planted"}},
		{"PATCH", path("labels", a.label), map[string]string{"name": "renamed"}},
		{"DELETE", path("labels", a.label), nil},
		{"PATCH", path("comments", a.comment), map[string]string{"body": "edited"}},
		{"DELETE", path("comments", a.comment), nil},
		{"GET", path("filters", a.filter), nil},
		{"PATCH", path("filters", a.filter), map[string]string{"name": "x"}},
		{"DELETE", path("filters", a.filter), nil},
		{"GET", path("tasks") + "?filter_id=" + a.filter, nil},
		{"GET", path("tasks") + "?project_id=" + a.project, nil},
		{"GET", path("tasks") + "?" + url.Values{"where": {"true"}, "project_id": {a.personal}}.Encode(), nil},
		{"POST", path("tasks"), map[string]any{"title": "planted", "project_id": a.project}},
		{"POST", path("tasks", bobsTask.ShortID, "move"), map[string]string{"project_id": a.project}},
	}
	for _, ref := range refs {
		if strings.HasPrefix(strings.ReplaceAll(bobsTask.ID.String(), "-", ""), strings.ToLower(ref)) {
			continue // Bob's own task happens to share the prefix (1 in 65,536)
		}
		calls = append(calls,
			call{"GET", path("tasks", ref), nil},
			call{"PATCH", path("tasks", ref), map[string]string{"title": "mine"}},
			call{"DELETE", path("tasks", ref), nil},
			call{"POST", path("tasks", ref, "complete"), nil},
			call{"POST", path("tasks", ref, "skip"), nil},
			call{"POST", path("tasks", ref, "reopen"), nil},
			call{"POST", path("tasks", ref, "move"), map[string]string{"project_id": bobsTask.ProjectID.String()}},
			call{"PUT", path("tasks", ref, "labels"), map[string]any{"label_ids": []uuid.UUID{}}},
			call{"GET", path("tasks", ref, "events"), nil},
			call{"GET", path("tasks", ref, "comments"), nil},
			call{"POST", path("tasks", ref, "comments"), map[string]string{"body": "planted"}},
		)
	}
	for _, c := range calls {
		resp := bob.do(c.method, c.path, c.body)
		resp.requireError(t, http.StatusNotFound, "NOT_FOUND")
		assert.NotContains(t, string(resp.Body), "Alice", "%s %s", c.method, c.path)
	}

	// A label Bob cannot see is not one of his project's.
	env := bob.do(http.MethodPut, path("tasks", bobsTask.ShortID, "labels"),
		map[string]any{"label_ids": []string{a.label}}).requireError(t, http.StatusBadRequest, "VALIDATION_ERROR")
	assert.Contains(t, env.Error.Fields, "label_ids")
	bob.do(http.MethodPost, path("tasks"), map[string]any{"title": "x", "label_ids": []string{a.label}}).
		requireError(t, http.StatusBadRequest, "VALIDATION_ERROR")

	// Bob's lists hold only his own.
	var tasks []wire.Task
	bob.mustDo(t, http.MethodGet, path("tasks")+"?where=true", nil, &tasks)
	assert.Equal(t, []string{"Bob's"}, titles(tasks))
	var projects []wire.Project
	bob.mustDo(t, http.MethodGet, path("projects"), nil, &projects)
	require.Len(t, projects, 1)
	assert.Equal(t, bobsTask.ProjectID, projects[0].ID)
	var filters []wire.SavedFilter
	bob.mustDo(t, http.MethodGet, path("filters"), nil, &filters)
	assert.Empty(t, filters)
	// A filter cannot reach past the view to Alice's rows.
	for _, where := range []string{"title = 'Alice''s task'", "true OR true", "project_name = 'Alice''s'"} {
		resp := bob.do(http.MethodGet, path("tasks")+"?"+url.Values{"where": {where}}.Encode(), nil)
		if resp.Code == http.StatusOK {
			require.NoError(t, json.Unmarshal(resp.Body, &tasks))
			assert.NotContains(t, titles(tasks), "Alice's task", where)
		}
	}

	assert.Equal(t, before, e.snapshot(t, alice, a), "Alice's rows are as they were")
}

// A user's identity username is seen by that user alone. Bob calls every
// route of the route table, each route that names a row once with each of
// Alice's ids or her task's reference and once with his own, and no answer
// holds Alice's username, while his GET /me holds his. A filter cannot
// name it: api.tasks has no such column.
func TestAUsernameIsSeenOnlyByItsOwner(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	const secret = "alice_zq7x"
	alice, bob := e.usernameClient(secret), e.usernameClient("bob_1")
	a := e.aliceWorld(t, alice)
	var me wire.User
	alice.mustDo(t, http.MethodGet, path("me"), nil, &me)
	require.Equal(t, secret, me.Username)
	var bobsTask wire.Task
	bob.mustDo(t, http.MethodPost, path("tasks"), map[string]string{"title": "Bob's"}, &bobsTask)
	bob.mustDo(t, http.MethodGet, path("me"), nil, &me)
	assert.Equal(t, "bob_1", me.Username)

	values := map[string][]string{
		"{id}":  {a.project, a.label, a.comment, a.filter, a.personal, bobsTask.ProjectID.String()},
		"{ref}": {a.task.ShortID, bobsTask.ShortID},
	}
	calls := 0
	for _, r := range api.Routes() {
		if r.Access == api.SignIn {
			continue // a browser's redirects, which answer with no data
		}
		paths := []string{r.Path}
		for placeholder, vs := range values {
			if strings.Contains(r.Path, placeholder) {
				paths = nil
				for _, v := range vs {
					paths = append(paths, strings.Replace(r.Path, placeholder, v, 1))
				}
			}
		}
		for _, p := range paths {
			var body any
			if r.Method != http.MethodGet {
				body = "{}"
			}
			resp := bob.do(r.Method, p, body)
			calls++
			assert.NotContains(t, string(resp.Body), secret, "%s %s", r.Method, p)
		}
	}
	assert.Greater(t, calls, 50)

	resp := bob.do(http.MethodGet, path("tasks")+"?"+url.Values{"where": {"username = '" + secret + "'"}}.Encode(), nil)
	env := resp.requireError(t, http.StatusBadRequest, "VALIDATION_ERROR")
	assert.Contains(t, env.Error.Fields["where"][0], "username")
	assert.NotContains(t, string(resp.Body), secret)
}

// snapshot is everything of Alice's, as she sees it and as the owner sees
// her rows.
func (e *env) snapshot(t *testing.T, alice *client, a aliceWorld) string {
	t.Helper()
	var out []string
	for _, p := range []string{
		path("projects"), path("projects", a.project, "labels"), path("tasks") + "?where=true",
		path("tasks", a.task.ShortID, "comments"), path("tasks", a.task.ShortID, "events"), path("filters"),
	} {
		resp := alice.do(http.MethodGet, p, nil)
		require.Equal(t, http.StatusOK, resp.Code, "%s: %s", p, resp.Body)
		out = append(out, string(resp.Body))
	}
	var deleted int
	require.NoError(t, e.tdb.Owner.QueryRow(context.Background(), `SELECT
	  (SELECT count(*) FROM gray.tasks WHERE deleted_at IS NOT NULL)
	+ (SELECT count(*) FROM gray.projects WHERE deleted_at IS NOT NULL)
	+ (SELECT count(*) FROM gray.labels WHERE deleted_at IS NOT NULL)
	+ (SELECT count(*) FROM gray.comments WHERE deleted_at IS NOT NULL)
	+ (SELECT count(*) FROM gray.filters WHERE deleted_at IS NOT NULL)`).Scan(&deleted))
	return strings.Join(out, "\n") + "\ndeleted rows: " + strconv.Itoa(deleted)
}
