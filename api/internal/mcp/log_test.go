package mcp

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/ops"
)

// sentinel marks everything a log line must never hold: what a model
// passed and what ops returned.
const sentinel = "SENTINEL"

// withSentinels is args with every string, in lists too, made to carry a
// sentinel: what passes the schema runs, what does not is refused, and
// either way the call is logged.
func withSentinels(args map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range args {
		switch v := v.(type) {
		case string:
			out[k] = "SENTINEL-" + k
		case []any:
			list := make([]any, len(v))
			for i := range v {
				list[i] = "SENTINEL-" + k
			}
			out[k] = list
		default:
			out[k] = v
		}
	}
	return out
}

// Every tool called with a sentinel in every string argument, once with
// ops answering and once with ops failing, logs one line of its shape, and
// nothing anywhere, the SDK's own lines included, holds an argument, a
// result, a title, a filter's text or an error's own text.
func TestToolCallsLogOnlyTheirShape(t *testing.T) {
	logs := captureLogs(t)
	w := newWorld(t)
	session := w.connect(legacy, bothScopes)
	calls := 0
	for _, failing := range []bool{false, true} {
		if failing {
			for _, name := range []string{"Me", "Home", "ListTasks", "GetTask", "ListComments", "ListTaskEvents",
				"ListProjects", "ListLabels", "ListFilters", "ResolveProject", "ResolveFilter", "ResolveLabels",
				"CreateTask", "UpdateTask", "CompleteTask", "SkipTask", "ReopenTask", "MoveTask", "SetTaskLabels",
				"CreateComment", "CreateProject", "UpdateProject", "CreateLabel", "UpdateLabel", "CreateFilter",
				"UpdateFilter", "DeleteTask", "DeleteProject", "DeleteLabel", "DeleteFilter"} {
				w.ops.fail(name, errors.Join(errors.New("raw SENTINEL text"), &ops.Error{Code: ops.CodeDatabase,
					Message: "Database error"}))
			}
		}
		for _, name := range toolNames() {
			for _, args := range []map[string]any{goodCalls[name], withSentinels(goodCalls[name])} {
				callTool(t, session, name, args)
				calls++
			}
		}
	}
	// A scope refusal is logged too.
	callTool(t, w.connect(legacy, "gray:read"), "add_task", map[string]any{"title": "SENTINEL"})
	calls++

	text := logs.String()
	lines := logs.lines(`msg="mcp: tool call"`)
	assert.Len(t, lines, calls, "one line a call")
	for _, l := range lines {
		for _, field := range []string{" tool=", " client=" + testClient, " outcome=", " duration_ms=", " request_id="} {
			assert.Contains(t, l, field, l)
		}
		assert.True(t, strings.Contains(l, " user="+testUser.String()) || strings.Contains(l, " sub="+testSub.String()), l)
	}
	outcomes := map[string]int{}
	for _, l := range lines {
		_, after, _ := strings.Cut(l, " outcome=")
		outcome, _, _ := strings.Cut(after, " ")
		outcomes[outcome]++
	}
	assert.Positive(t, outcomes["ok"])
	assert.Positive(t, outcomes["invalid"])
	assert.Positive(t, outcomes[ops.CodeDatabase])
	assert.Equal(t, 1, outcomes["scope"])
	require.NotEmpty(t, text)
	assert.NotContains(t, text, sentinel, "a log line holds what was passed or returned")
	assert.NotContains(t, text, "WHERE-SENTINEL")
}
