package mcp

import (
	"context"
	"testing"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/wire"
)

// The writes of projects, labels and saved filters reach ops as the
// design says; a rename takes an id, never a name.
func TestProjectLabelAndFilterWrites(t *testing.T) {
	w := newWorld(t)
	session := w.connect(legacy, "gray:write")
	id := "6a1f0f2e-0c6e-4a8a-9d0e-111111111111"

	out := structured(t, callTool(t, session, "create_project", map[string]any{"name": "Garden"}))
	assert.Equal(t, []any{wire.ProjectCreate{Name: "Garden"}}, w.ops.argsOf("CreateProject")[1:])
	assert.Equal(t, w.ops.projects[1].Name, out["project"].(map[string]any)["name"])

	callTool(t, session, "rename_project", map[string]any{"id": id, "name": "Yard"})
	args := w.ops.argsOf("UpdateProject")
	assert.Equal(t, id, args[1].(interface{ String() string }).String())
	assert.Equal(t, wire.ProjectPatch{Name: wire.Some("Yard")}, args[2])

	callTool(t, session, "create_label", map[string]any{"project": "Garden", "name": "weeds"})
	assert.Equal(t, []any{"Garden"}, w.ops.argsOf("ResolveProject")[1:])
	assert.Equal(t, []any{w.ops.projects[1].ID, wire.LabelCreate{Name: "weeds"}}, w.ops.argsOf("CreateLabel")[1:])

	callTool(t, session, "rename_label", map[string]any{"id": id, "name": "roses"})
	assert.Equal(t, wire.LabelPatch{Name: wire.Some("roses")}, w.ops.argsOf("UpdateLabel")[2])

	callTool(t, session, "save_filter", map[string]any{"name": "Urgent", "where": "priority = 1"})
	assert.Equal(t, []any{wire.FilterCreate{Name: "Urgent", Where: "priority = 1"}}, w.ops.argsOf("CreateFilter")[1:])

	callTool(t, session, "update_filter", map[string]any{"id": id, "where": "priority <= 2"})
	assert.Equal(t, wire.FilterPatch{Where: wire.Some("priority <= 2")}, w.ops.argsOf("UpdateFilter")[2])
	callTool(t, session, "update_filter", map[string]any{"id": id, "name": "Soon"})
	assert.Equal(t, wire.FilterPatch{Name: wire.Some("Soon")}, w.ops.argsOf("UpdateFilter")[2])

	// A rename takes an id only: a name, a short id or a braced id is
	// refused by the schema, and nothing runs.
	before := len(w.calls())
	for _, bad := range []string{"Garden", "6a1f", "{" + id + "}", "6a1f0f2e0c6e4a8a9d0e111111111111"} {
		for _, tool := range []string{"rename_project", "rename_label", "update_filter"} {
			res, err := session.CallTool(context.Background(), &mcpsdk.CallToolParams{Name: tool,
				Arguments: map[string]any{"id": bad, "name": "x"}})
			require.NoError(t, err)
			assert.Contains(t, toolError(t, res), "id", "%s %s", tool, bad)
		}
	}
	assert.Empty(t, w.calls()[before:])
}
