package mcp

import (
	"encoding/json"
	"os/exec"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/filter/pgparse"
	"github.com/eswan18/gray/api/internal/ops"
)

// annotation is a tool's annotations.
type annotation struct {
	readOnly, destructive, idempotent bool
}

// wantAnnotations is each tool's annotations again, so that the golden file
// cannot drift them unnoticed. Only the four deletes are destructive (the
// owner's decision). A read tool is readOnlyHint true, leaves
// destructiveHint out, and carries idempotentHint true: the SDK writes
// idempotentHint on every tool, and a read changes nothing, so repeating
// one has no further effect.
var wantAnnotations = map[string]annotation{
	"get_overview":    {readOnly: true, idempotent: true},
	"list_tasks":      {readOnly: true, idempotent: true},
	"get_task":        {readOnly: true, idempotent: true},
	"list_projects":   {readOnly: true, idempotent: true},
	"list_labels":     {readOnly: true, idempotent: true},
	"list_filters":    {readOnly: true, idempotent: true},
	"add_task":        {},
	"update_task":     {idempotent: true},
	"complete_task":   {idempotent: true},
	"skip_task":       {idempotent: true},
	"reopen_task":     {},
	"move_task":       {idempotent: true},
	"set_task_labels": {idempotent: true},
	"add_comment":     {},
	"delete_task":     {destructive: true, idempotent: true},
	"create_project":  {},
	"rename_project":  {idempotent: true},
	"delete_project":  {destructive: true, idempotent: true},
	"create_label":    {},
	"rename_label":    {idempotent: true},
	"delete_label":    {destructive: true, idempotent: true},
	"save_filter":     {},
	"update_filter":   {idempotent: true},
	"delete_filter":   {destructive: true, idempotent: true},
}

// listed is the tools/list result as a client receives it.
func listed(t *testing.T) []map[string]any {
	t.Helper()
	w := newWorld(t)
	out := w.rpc(bothScopes, "tools/list", nil)
	b, err := json.Marshal(out["result"].(map[string]any)["tools"])
	require.NoError(t, err)
	var list []map[string]any
	require.NoError(t, json.Unmarshal(b, &list))
	return list
}

func TestAnnotations(t *testing.T) {
	list := listed(t)
	require.Len(t, list, len(wantAnnotations))
	destructive := 0
	for _, tool := range list {
		name := tool["name"].(string)
		want, ok := wantAnnotations[name]
		require.True(t, ok, name)
		a := tool["annotations"].(map[string]any)
		assert.Equal(t, want.readOnly, a["readOnlyHint"], name)
		assert.Equal(t, want.idempotent, a["idempotentHint"], name)
		assert.Equal(t, false, a["openWorldHint"], "%s: its world is the person's Gray data", name)
		assert.Equal(t, tool["title"], a["title"], name)
		assert.NotEmpty(t, tool["title"], name)
		d, set := a["destructiveHint"]
		if want.readOnly {
			assert.False(t, set, "%s: a read leaves destructiveHint out", name)
			continue
		}
		require.True(t, set, "%s: every write sets destructiveHint", name)
		assert.Equal(t, want.destructive, d, name)
		if want.destructive {
			destructive++
			assert.True(t, strings.HasPrefix(name, "delete_"), name)
		}
		assert.Equal(t, scopeWrite, toolNamed(name).scope, name)
	}
	assert.Equal(t, 4, destructive, "the four deletes, and nothing else")
}

// Every input schema refuses a member it does not name, at every level;
// every id is a UUID; every date and time has its pattern; and the limits
// are Gray's own.
func TestSchemas(t *testing.T) {
	limits := map[string]map[string]float64{
		"title":           {"minLength": 1, "maxLength": 500},
		"description":     {"maxLength": 20_000},
		"body":            {"minLength": 1, "maxLength": 20_000},
		"name":            {"minLength": 1, "maxLength": 100},
		"project":         {"minLength": 1, "maxLength": 100},
		"filter":          {"minLength": 1, "maxLength": 100},
		"where":           {"maxLength": pgparse.MaxInputBytes},
		"q":               {"minLength": 1, "maxLength": 100},
		"task":            {"minLength": 4, "maxLength": 36},
		"rrule":           {"maxLength": 500},
		"priority":        {"minimum": 1, "maximum": 4},
		"ready_lead_days": {"minimum": 0, "maximum": 3_660},
		"labels":          {"maxItems": ops.MaxLabelsPerTask},
		"limit":           {"minimum": 1, "maximum": 100},
		"per_section":     {"minimum": 0, "maximum": 50},
		"comments":        {"minimum": 0, "maximum": 50},
	}
	var walk func(tool, path string, s map[string]any)
	walk = func(tool, path string, s map[string]any) {
		if s["type"] == "object" || s["properties"] != nil {
			assert.Equal(t, false, s["additionalProperties"], "%s %s: refuses an unknown member", tool, path)
		}
		props, _ := s["properties"].(map[string]any)
		for name, p := range props {
			p := p.(map[string]any)
			switch {
			case name == "id":
				assert.Equal(t, "uuid", p["format"], "%s.%s", tool, name)
				assert.Equal(t, uuidPattern, p["pattern"], "%s.%s", tool, name)
			case strings.HasSuffix(name, "date"):
				assert.Equal(t, datePattern, p["pattern"], "%s.%s", tool, name)
			case strings.HasSuffix(name, "time"):
				assert.Equal(t, timePattern, p["pattern"], "%s.%s", tool, name)
			}
			for k, v := range limits[name] {
				assert.EqualValues(t, v, p[k], "%s.%s %s", tool, name, k)
			}
			walk(tool, path+"."+name, p)
		}
		if items, ok := s["items"].(map[string]any); ok {
			walk(tool, path+"[]", items)
		}
	}
	for _, tool := range listed(t) {
		name := tool["name"].(string)
		input := tool["inputSchema"].(map[string]any)
		assert.Equal(t, "object", input["type"], name)
		walk(name, "", input)
		if strings.HasPrefix(name, "delete_") || strings.HasPrefix(name, "rename_") || name == "update_filter" {
			assert.Contains(t, input["required"], "id", "%s takes an id", name)
			assert.NotContains(t, input["properties"], "task", name)
			assert.NotContains(t, input["properties"], "project", name)
		}
		_, out := tool["outputSchema"].(map[string]any)
		assert.True(t, out, "%s has an output schema", name)
	}
}

// notInMCP are the exported methods of *ops.Ops that no tool calls, each
// with why.
var notInMCP = map[string]string{
	"UploadImage":    "image uploads belong to the web editor",
	"GetImage":       "the web app reads image bytes, tools read the text references",
	"UpdateComment":  "comments are not edited here, in version 1 (the owner's decision)",
	"DeleteComment":  "comments are not deleted here, in version 1 (the owner's decision)",
	"UpdateMe":       "settings are not changed here, in version 1 (the owner's decision)",
	"ValidateFilter": "list_tasks and save_filter report the same errors",
	"RollOverdue":    "every read runs it",
	"GetProject":     "the lists and the writes' results cover it",
	"GetFilter":      "the lists and the writes' results cover it",
	"ProjectHome":    "the web app's own screen of one project; list_tasks with a project covers it",
	"TaskRecord":     "the track record reaches gray show first; get_task gains it in a later slice",
}

// Every exported method of *ops.Ops is in Operations or in notInMCP, never
// both, and calling every tool once calls every method of Operations.
func TestEveryOperationIsReachable(t *testing.T) {
	opsType, opsIface := reflect.TypeFor[*ops.Ops](), reflect.TypeFor[Operations]()
	var inIface []string
	for i := range opsIface.NumMethod() {
		inIface = append(inIface, opsIface.Method(i).Name)
	}
	for i := range opsType.NumMethod() {
		name := opsType.Method(i).Name
		_, skipped := notInMCP[name]
		assert.True(t, slices.Contains(inIface, name) != skipped,
			"%s: in Operations %t, in notInMCP %t: exactly one", name, slices.Contains(inIface, name), skipped)
	}
	for name, why := range notInMCP {
		_, ok := opsType.MethodByName(name)
		assert.True(t, ok, "notInMCP lists %s, which ops does not have", name)
		assert.NotEmpty(t, why, name)
	}

	w := newWorld(t)
	session := w.connect(legacy, bothScopes)
	for _, name := range toolNames() {
		res := callTool(t, session, name, goodCalls[name])
		require.False(t, res.IsError, "%s: %s", name, textOf(t, res))
	}
	called := w.calls()
	for _, name := range inIface {
		assert.Contains(t, called, name, "no tool calls %s", name)
	}
}

// goodCalls are a call of every tool with good arguments, on the fake's
// things.
var goodCalls = map[string]map[string]any{
	"get_overview":    {},
	"list_tasks":      {"project": "Work", "filter": "Mine"},
	"get_task":        {"task": "aaaa7", "history": true},
	"list_projects":   {},
	"list_labels":     {"project": "Work"},
	"list_filters":    {},
	"add_task":        {"title": "x", "labels": []any{"errand"}},
	"update_task":     {"task": "aaaa7", "title": "x"},
	"complete_task":   {"task": "aaaa7", "occurrence_date": "2026-12-05"},
	"skip_task":       {"task": "aaaa7", "occurrence_date": "2026-12-05"},
	"reopen_task":     {"task": "aaaa7"},
	"move_task":       {"task": "aaaa7", "project": "Home"},
	"set_task_labels": {"task": "aaaa7", "labels": []any{"errand"}},
	"add_comment":     {"task": "aaaa7", "body": "x"},
	"delete_task":     {"id": "aaaaaaaa-0000-4000-8000-000000000007"},
	"create_project":  {"name": "x"},
	"rename_project":  {"id": "22222222-2222-4222-8222-222222222222", "name": "x"},
	"delete_project":  {"id": "22222222-2222-4222-8222-222222222222"},
	"create_label":    {"project": "Work", "name": "x"},
	"rename_label":    {"id": "33333333-3333-4333-8333-333333333333", "name": "x"},
	"delete_label":    {"id": "33333333-3333-4333-8333-333333333333"},
	"save_filter":     {"name": "x", "where": "true"},
	"update_filter":   {"id": "44444444-4444-4444-8444-444444444444", "where": "true"},
	"delete_filter":   {"id": "44444444-4444-4444-8444-444444444444"},
}

func toolNames() []string {
	var out []string
	for _, d := range tools {
		out = append(out, d.name)
	}
	return out
}

// sdkModule is the MCP SDK's module path.
const sdkModule = "github.com/modelcontextprotocol/go-sdk"

// Only internal/mcp imports the SDK, and, of tests, only its own and
// internal/mcptest's: every other package, its tests included, reaches it
// only through internal/mcp, which only internal/api imports, and the CLI
// never (TestCLIDependencyGraph holds the CLI's whole graph).
func TestTheMCPLibraryStaysInMCP(t *testing.T) {
	out, err := exec.Command("go", "list", "-json=ImportPath,Imports,TestImports,XTestImports", "../../...").Output()
	require.NoError(t, err)
	dec := json.NewDecoder(strings.NewReader(string(out)))
	const self = "github.com/eswan18/gray/api/internal/mcp"
	seen := 0
	for dec.More() {
		var p struct {
			ImportPath                         string
			Imports, TestImports, XTestImports []string
		}
		require.NoError(t, dec.Decode(&p))
		seen++
		imports := func(list []string) bool {
			return slices.ContainsFunc(list, func(s string) bool { return strings.HasPrefix(s, sdkModule) })
		}
		switch p.ImportPath {
		case self:
			assert.True(t, imports(p.Imports), "internal/mcp imports the SDK")
		case "github.com/eswan18/gray/api/internal/mcptest":
		default:
			assert.False(t, imports(p.Imports), "%s imports the MCP SDK", p.ImportPath)
			assert.False(t, imports(p.TestImports) || imports(p.XTestImports), "%s's tests import the MCP SDK", p.ImportPath)
			if slices.Contains(p.Imports, self) {
				assert.Equal(t, "github.com/eswan18/gray/api/internal/api", p.ImportPath, "only internal/api imports internal/mcp")
			}
		}
	}
	assert.Greater(t, seen, 30, "go list found the module's packages")
}
