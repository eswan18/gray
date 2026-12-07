package mcp

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/ops"
	"github.com/eswan18/gray/api/wire"
)

// list_tasks passes where, q, sort and order through, resolves a saved
// filter and a project by name with ops' naming rule, asks for one row
// more than its limit to know whether there are more, and pages on.
func TestListTasks(t *testing.T) {
	w := newWorld(t)
	session := w.connect(legacy, "gray:read")

	out := structured(t, callTool(t, session, "list_tasks", nil))
	p := w.ops.argsOf("ListTasks")[1].(wire.TaskListParams)
	assert.Equal(t, wire.TaskListParams{ListParams: wire.ListParams{Limit: 26}}, p, "the default list, 25 at a time")
	assert.Len(t, out["tasks"], 3)
	assert.Equal(t, false, out["has_more"])
	assert.Nil(t, out["next_offset"])

	res := callTool(t, session, "list_tasks", map[string]any{"where": "priority = 1", "sort": "priority",
		"order": "desc", "limit": 2, "offset": 4, "project": "Work"})
	out = structured(t, res)
	p = w.ops.argsOf("ListTasks")[1].(wire.TaskListParams)
	where := "priority = 1"
	project := w.ops.projects[1].ID
	assert.Equal(t, wire.TaskListParams{Where: &where, ProjectID: &project,
		ListParams: wire.ListParams{Limit: 3, Offset: 4, Sort: "priority", Order: "desc"}}, p)
	assert.Equal(t, []any{"Work"}, w.ops.argsOf("ResolveProject")[1:])
	assert.Empty(t, out["tasks"], "the fake's three tasks end before offset 4")

	w.ops.tasks = append(w.ops.tasks, sampleTask(3), sampleTask(4))
	res = callTool(t, session, "list_tasks", map[string]any{"filter": "Mine", "limit": 2, "offset": 1})
	out = structured(t, res)
	p = w.ops.argsOf("ListTasks")[1].(wire.TaskListParams)
	assert.Equal(t, &w.ops.filters[0].ID, p.FilterID)
	assert.Equal(t, []any{"Mine"}, w.ops.argsOf("ResolveFilter")[1:])
	require.Len(t, out["tasks"], 2)
	assert.Equal(t, "aaaa1", out["tasks"].([]any)[0].(map[string]any)["ref"])
	assert.Equal(t, true, out["has_more"])
	assert.EqualValues(t, 3, out["next_offset"])
	summary, _, _ := strings.Cut(textOf(t, res), "\n")
	assert.Equal(t, "2 tasks; more from offset 3", summary)

	q := "milk"
	callTool(t, session, "list_tasks", map[string]any{"q": q})
	assert.Equal(t, &q, w.ops.argsOf("ListTasks")[1].(wire.TaskListParams).Q)
}

// ops' refusals reach the model as design 11 says, its field names as the
// tool names them; a refused clause is ops' fixed message and position.
func TestListTasksErrors(t *testing.T) {
	w := newWorld(t)
	session := w.connect(legacy, "gray:read")
	w.ops.fail("ListTasks", &ops.Error{Code: ops.CodeValidation, Message: "Invalid request",
		Fields: map[string][]string{"where": {"give where or filter_id, not both"},
			"filter_id": {"give where or filter_id, not both"}}})
	text := toolError(t, callTool(t, session, "list_tasks", map[string]any{"where": "x", "filter": "y"}))
	assert.Equal(t, "Invalid request\nfilter: give where or filter_id, not both\nwhere: give where or filter_id, not both", text)

	w.ops.fail("ListTasks", &ops.Error{Code: ops.CodeValidation, Message: "Invalid filter",
		Fields: map[string][]string{"where": {"function pg_sleep is not allowed (at position 1)"}}})
	assert.Equal(t, "Invalid filter\nwhere: function pg_sleep is not allowed (at position 1)",
		toolError(t, callTool(t, session, "list_tasks", map[string]any{"where": "pg_sleep(1)"})))

	w.ops.fail("ListTasks", ops.NotFound())
	assert.Equal(t, "No such project or saved filter (or not one you can see)",
		toolError(t, callTool(t, session, "list_tasks", nil)))
	w.ops.fail("ListTasks", ops.Busy("The server is busy running other filters; try again in a moment"))
	assert.Equal(t, "The server is busy running other filters; try again in a moment\n"+msgNothingDone,
		toolError(t, callTool(t, session, "list_tasks", nil)))

	w.ops.fail("ResolveProject", ops.Validation("Invalid request", map[string][]string{"project": {`no project is named "X"`}}))
	before := len(w.calls())
	assert.Equal(t, "Invalid request\nproject: no project is named \"X\"",
		toolError(t, callTool(t, session, "list_tasks", map[string]any{"project": "X"})))
	assert.NotContains(t, w.calls()[before:], "ListTasks", "nothing is listed for a project not found")
}

// get_task reads the task, its most recent comments newest first, one
// more than it shows to know whether there are older ones, and its history
// only when asked; every read after the first names the task by its full
// id.
func TestGetTask(t *testing.T) {
	w := newWorld(t)
	session := w.connect(legacy, "gray:read")
	res := callTool(t, session, "get_task", map[string]any{"task": "aaaa7", "comments": 1})
	out := structured(t, res)
	assert.Equal(t, []any{"aaaa7"}, w.ops.argsOf("GetTask")[1:])
	id := w.ops.task.ID.String()
	assert.Equal(t, []any{id, wire.ListParams{Limit: 2, Sort: "created_at", Order: "desc"}},
		w.ops.argsOf("ListComments")[1:])
	assert.Nil(t, w.ops.argsOf("ListTaskEvents"), "no history unless asked")
	task := out["task"].(map[string]any)
	assert.Equal(t, id, task["id"])
	assert.Equal(t, "DESCRIPTION-SENTINEL", task["description"])
	assert.Equal(t, []any{map[string]any{"id": "33333333-3333-4333-8333-333333333333", "name": "LABEL-SENTINEL"}},
		task["labels"])
	assert.Equal(t, true, out["more_comments"])
	require.Len(t, out["comments"], 1)
	assert.Equal(t, true, out["comments"].([]any)[0].(map[string]any)["by_you"])
	assert.Empty(t, out["history"])
	summary, _, _ := strings.Cut(textOf(t, res), "\n")
	assert.Equal(t, "Task aaaa7, open: 1 comment shown, 0 events", summary)

	out = structured(t, callTool(t, session, "get_task", map[string]any{"task": id, "history": true}))
	assert.Equal(t, []any{id, wire.ListParams{Limit: 20}}, w.ops.argsOf("ListTaskEvents")[1:])
	assert.Equal(t, false, out["more_comments"])
	comments := out["comments"].([]any)
	require.Len(t, comments, 2)
	assert.Equal(t, false, comments[1].(map[string]any)["by_you"], "a comment another member wrote")
	assert.Equal(t, []any{map[string]any{"kind": "completed", "occurrence_date": "2026-12-05",
		"occurred_at": "2026-12-05T10:00:00Z", "by_you": true}}, out["history"])

	w.ops.fail("GetTask", &ops.Error{Code: ops.CodeNotFound, Message: "That task was deleted"})
	assert.Equal(t, "That task was deleted", toolError(t, callTool(t, session, "get_task", map[string]any{"task": "abcd"})))
	w.ops.fail("GetTask", ops.NotFound())
	assert.Equal(t, "No such task (or not one you can see)",
		toolError(t, callTool(t, session, "get_task", map[string]any{"task": "abcd"})))
}

// The lists of projects, labels and saved filters page as list_tasks does:
// 100 at a time unless limit says fewer, one read of ops each, with
// has_more and next_offset, so that no call's answer grows without bound.
func TestTheListsPage(t *testing.T) {
	w := newWorld(t)
	session := w.connect(legacy, "gray:read")
	w.ops.projects = nil
	for i := range maxListLimit + 5 {
		w.ops.projects = append(w.ops.projects, wire.Project{ID: uuid.New(), Name: fmt.Sprint("p", i)})
	}
	res := callTool(t, session, "list_projects", nil)
	out := structured(t, res)
	assert.Len(t, out["projects"], maxListLimit)
	assert.Equal(t, true, out["has_more"])
	assert.Equal(t, float64(maxListLimit), out["next_offset"])
	assert.True(t, strings.HasPrefix(res.Content[0].(*mcpsdk.TextContent).Text, "100 projects; more from offset 100\n"))
	assert.Equal(t, []any{wire.ListParams{Limit: maxListLimit + 1}}, w.ops.argsOf("ListProjects")[1:], "one read")

	out = structured(t, callTool(t, session, "list_projects", map[string]any{"offset": maxListLimit}))
	assert.Len(t, out["projects"], 5)
	assert.Equal(t, false, out["has_more"])
	assert.Nil(t, out["next_offset"])
	assert.Equal(t, []any{wire.ListParams{Limit: maxListLimit + 1, Offset: maxListLimit}}, w.ops.argsOf("ListProjects")[1:])

	out = structured(t, callTool(t, session, "list_projects", map[string]any{"limit": 10, "offset": 5}))
	assert.Equal(t, w.ops.projects[5].ID.String(), out["projects"].([]any)[0].(map[string]any)["id"])
	assert.Len(t, out["projects"], 10)
	assert.Equal(t, float64(15), out["next_offset"])

	out = structured(t, callTool(t, session, "list_labels", map[string]any{"project": "PROJECT-SENTINEL", "limit": 3}))
	assert.Equal(t, map[string]any{"id": w.ops.projects[1].ID.String(), "name": w.ops.projects[1].Name}, out["project"])
	assert.Equal(t, []any{w.ops.projects[1].ID, wire.ListParams{Limit: 4}}, w.ops.argsOf("ListLabels")[1:])
	assert.Len(t, out["labels"], 1)
	assert.Equal(t, false, out["has_more"])

	out = structured(t, callTool(t, session, "list_filters", nil))
	assert.Equal(t, []any{map[string]any{"id": "44444444-4444-4444-8444-444444444444", "name": "FILTER-SENTINEL",
		"where": "WHERE-SENTINEL = 1"}}, out["filters"])
	assert.Equal(t, false, out["has_more"])
	assert.Equal(t, []any{wire.ListParams{Limit: maxListLimit + 1}}, w.ops.argsOf("ListFilters")[1:])
}

// Arguments the schemas refuse are tool errors naming the member, and run
// nothing.
func TestTheReadToolsRefuseBadArguments(t *testing.T) {
	w := newWorld(t)
	session := w.connect(legacy, bothScopes)
	for _, c := range []struct {
		tool, member string
		args         map[string]any
	}{
		{"list_tasks", "limit", map[string]any{"limit": 101}},
		{"list_tasks", "limit", map[string]any{"limit": 0}},
		{"list_tasks", "offset", map[string]any{"offset": -1}},
		{"list_tasks", "sort", map[string]any{"sort": "id"}},
		{"list_tasks", "order", map[string]any{"order": "up"}},
		{"list_tasks", "where", map[string]any{"where": strings.Repeat("x", maxWhere+1)}},
		{"list_tasks", "q", map[string]any{"q": ""}},
		{"list_tasks", "project", map[string]any{"project": strings.Repeat("x", 101)}},
		{"list_tasks", "other", map[string]any{"other": 1}},
		{"get_task", "task", map[string]any{"task": "abc"}},
		{"get_task", "task", map[string]any{}},
		{"get_task", "comments", map[string]any{"task": "abcd", "comments": 51}},
		{"list_labels", "project", map[string]any{}},
		{"list_projects", "x", map[string]any{"x": 1}},
		{"list_filters", "x", map[string]any{"x": 1}},
		{"list_projects", "limit", map[string]any{"limit": 0}},
		{"list_labels", "limit", map[string]any{"project": "Work", "limit": 101}},
		{"list_filters", "offset", map[string]any{"offset": -1}},
	} {
		res, err := session.CallTool(context.Background(), &mcpsdk.CallToolParams{Name: c.tool, Arguments: c.args})
		require.NoError(t, err)
		assert.Contains(t, toolError(t, res), c.member, "%s %v", c.tool, c.args)
	}
	assert.NotContains(t, w.calls(), "ListTasks")
	assert.NotContains(t, w.calls(), "GetTask")
}
