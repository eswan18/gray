package mcptest

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A realistic session through the real server, as an assistant would hold
// one: connect (initialize, or the newest revision's discovery), list the
// tools, then call every one of the 24, in an order in which each has
// something to act on, as one person. Run with -v, it logs the whole
// exchange: each call's arguments and the text block the model reads.
func TestARealisticSessionCallsEveryTool(t *testing.T) {
	for _, version := range []string{Modern, Legacy} {
		t.Run(version, func(t *testing.T) { realisticSession(t, version) })
	}
}

func realisticSession(t *testing.T, version string) {
	h := New(t)
	p := h.NewPerson("gray:read gray:write")
	session := p.Connect(version)
	if init := session.InitializeResult(); init != nil {
		t.Logf("initialize: protocol %s, server %s %s, capabilities %s", init.ProtocolVersion, init.ServerInfo.Name,
			init.ServerInfo.Version, mustJSON(t, init.Capabilities))
	}
	list, err := session.ListTools(context.Background(), nil)
	require.NoError(t, err)
	var names []string
	for _, tool := range list.Tools {
		names = append(names, tool.Name)
	}
	t.Logf("tools/list: %d tools: %s", len(names), strings.Join(names, ", "))
	require.Len(t, names, 24)

	called := map[string]bool{}
	call := func(name string, args map[string]any) map[string]any {
		t.Helper()
		res := Call(t, session, name, args)
		text := Text(t, res)
		summary, _, _ := strings.Cut(text, "\n")
		if res.IsError {
			summary = "ERROR " + strings.ReplaceAll(text, "\n", " | ")
		}
		t.Logf("%s %s\n    -> %s", name, mustJSON(t, args), summary)
		require.False(t, res.IsError, "%s: %s", name, text)
		called[name] = true
		return Out[map[string]any](t, res)
	}
	str := func(m map[string]any, path ...string) string {
		var v any = m
		for _, k := range path {
			v = v.(map[string]any)[k]
		}
		return v.(string)
	}

	overview := call("get_overview", map[string]any{"per_section": 3})
	today := str(overview, "today")
	call("list_projects", nil)
	project := call("create_project", map[string]any{"name": "Home renovation"})
	projectID := str(project, "project", "id")
	label := call("create_label", map[string]any{"project": "home renovation", "name": "hardware"})
	labelID := str(label, "label", "id")
	call("list_labels", map[string]any{"project": "Home renovation"})
	paint := call("add_task", map[string]any{"title": "Buy paint", "project": "Home renovation", "due_date": today,
		"priority": 2, "labels": []any{"hardware"}})
	paintRef, paintID := str(paint, "task", "ref"), str(paint, "task", "id")
	review := call("add_task", map[string]any{"title": "Weekly review", "due_date": today, "rrule": "FREQ=WEEKLY",
		"overdue_mode": "bump_next"})
	reviewRef, reviewID := str(review, "task", "ref"), str(review, "task", "id")
	call("list_tasks", map[string]any{"project": "Home renovation"})
	// Buy paint's reference again, as the answer gives it: Weekly review,
	// added since, may share its first digits and lengthen it.
	paintRef = str(call("get_task", map[string]any{"task": paintID}), "task", "ref")
	call("update_task", map[string]any{"task": paintRef, "due_time": "09:00", "description": "Two litres, matt white"})
	call("add_comment", map[string]any{"task": paintRef, "body": "The hardware shop opens at nine."})
	call("set_task_labels", map[string]any{"task": paintRef, "labels": []any{}})
	call("set_task_labels", map[string]any{"task": paintRef, "labels": []any{"Hardware"}})
	call("complete_task", map[string]any{"task": paintRef, "occurrence_date": today})
	call("reopen_task", map[string]any{"task": paintRef})
	call("skip_task", map[string]any{"task": reviewRef, "occurrence_date": today})
	moved := call("move_task", map[string]any{"task": paintRef, "project": "Personal"})
	assert.Equal(t, []any{"hardware"}, moved["removed_labels"])
	filter := call("save_filter", map[string]any{"name": "Soon",
		"where": "due_date <= CURRENT_DATE + 7 AND completed_at IS NULL"})
	filterID := str(filter, "filter", "id")
	call("list_filters", nil)
	call("list_tasks", map[string]any{"filter": "soon"})
	call("update_filter", map[string]any{"id": filterID, "where": "priority <= 2 AND completed_at IS NULL"})
	call("rename_label", map[string]any{"id": labelID, "name": "tools"})
	call("rename_project", map[string]any{"id": projectID, "name": "Renovation"})
	call("get_task", map[string]any{"task": paintRef, "history": true})
	call("delete_filter", map[string]any{"id": filterID})
	call("delete_label", map[string]any{"id": labelID})
	call("delete_task", map[string]any{"id": paintID})
	call("delete_task", map[string]any{"id": reviewID})
	call("delete_project", map[string]any{"id": projectID})
	call("get_overview", nil)

	for _, name := range names {
		assert.True(t, called[name], "%s was not called", name)
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	if v == nil {
		return "{}"
	}
	b, err := json.Marshal(v)
	require.NoError(t, err)
	return string(b)
}
