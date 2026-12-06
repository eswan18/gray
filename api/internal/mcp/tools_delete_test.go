package mcp

import (
	"context"
	"testing"

	"github.com/google/uuid"
	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Each delete takes one full id and nothing else: a ref, a name, a list
// or an id in another form is refused by the schema and deletes nothing;
// its result is ops' report of what it deleted.
func TestTheDeletesTakeOneIDAndReportWhatTheyDeleted(t *testing.T) {
	w := newWorld(t)
	session := w.connect(legacy, "gray:write")
	id := uuid.MustParse("6a1f0f2e-0c6e-4a8a-9d0e-222222222222")
	for _, c := range []struct {
		tool, method string
		want         map[string]any
	}{
		{"delete_task", "DeleteTask", map[string]any{"id": w.ops.task.ID.String(), "title": "TITLE-SENTINEL",
			"project": "PROJECT-SENTINEL"}},
		{"delete_project", "DeleteProject", map[string]any{"id": id.String(), "name": "PROJECT-SENTINEL",
			"open_tasks": float64(3), "done_tasks": float64(2), "labels": float64(1)}},
		{"delete_label", "DeleteLabel", map[string]any{"id": id.String(), "name": "LABEL-SENTINEL",
			"project": "PROJECT-SENTINEL", "tasks": float64(4)}},
		{"delete_filter", "DeleteFilter", map[string]any{"id": id.String(), "name": "FILTER-SENTINEL"}},
	} {
		out := structured(t, callTool(t, session, c.tool, map[string]any{"id": id.String()}))
		assert.Equal(t, map[string]any{"deleted": c.want}, out, c.tool)
		arg := w.ops.argsOf(c.method)[1]
		if c.tool == "delete_task" {
			assert.Equal(t, id.String(), arg, "the id, as ops takes a task")
		} else {
			assert.Equal(t, id, arg)
		}

		before := len(w.calls())
		for _, bad := range []any{"a3f9", "aaaa7", "Work", id.String()[:35], "{" + id.String() + "}",
			"urn:uuid:" + id.String(), []any{id.String()}, nil} {
			res, err := session.CallTool(context.Background(), &mcpsdk.CallToolParams{Name: c.tool,
				Arguments: map[string]any{"id": bad}})
			require.NoError(t, err)
			assert.Contains(t, toolError(t, res), "id", "%s %v", c.tool, bad)
		}
		res, err := session.CallTool(context.Background(), &mcpsdk.CallToolParams{Name: c.tool,
			Arguments: map[string]any{"id": id.String(), "name": "x"}})
		require.NoError(t, err)
		toolError(t, res)
		assert.Empty(t, w.calls()[before:], "%s: nothing ran", c.tool)
	}
}
