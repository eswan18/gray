package mcp

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/httpx"
	"github.com/eswan18/gray/api/wire"
)

// panicky is the fake with a bug: a read and a write that panic, with a
// sentinel in the panic's value, which no log line may hold.
type panicky struct{ *fakeOps }

func (p panicky) Me(_ context.Context, userID uuid.UUID) (wire.User, error) {
	p.w.note("Me")
	panic("a bug in ops: SENTINEL-PANIC")
}

func (p panicky) CreateTask(_ context.Context, userID uuid.UUID, in wire.TaskCreate) (wire.Task, error) {
	p.w.note("CreateTask")
	panic(struct{ Value string }{"SENTINEL-PANIC"})
}

// A panic in a tool's work runs in a goroutine the SDK starts, outside
// httpx.Recover, where it would end the whole process: the web app and the
// API with it. It is recovered where the tool runs: the process goes on,
// the call is a tool error (a write's says it may or may not have been
// made), the request slot is given back, the next call works, and the log
// says which tool panicked, with its stack, and nothing of what it was
// given.
func TestAPanicInAToolIsRecovered(t *testing.T) {
	logs := captureLogs(t)
	slots := httpx.NewRequestLimiter(1, 1, 50*time.Millisecond)
	w := newWorld(t, func(o *worldOpts) {
		o.slots = slots
		o.wrap = func(f *fakeOps) Operations { return panicky{f} }
	})
	session := w.connect(legacy, bothScopes)

	assert.Equal(t, msgCouldNotAnswer, toolError(t, callTool(t, session, "get_overview", nil)))
	assert.Zero(t, slots.InUse(), "the slot was given back")
	assert.Equal(t, msgMayOrMayNot, toolError(t, callTool(t, session, "add_task", map[string]any{"title": "SENTINEL-ARG"})))
	assert.Zero(t, slots.InUse())

	// The process lives, and the next call works.
	structured(t, callTool(t, session, "list_projects", nil))

	text := logs.String()
	panics := logs.lines(`msg="mcp: panic in a tool call"`)
	require.Len(t, panics, 2, text)
	assert.Contains(t, panics[0], "tool=get_overview")
	assert.Contains(t, panics[1], "tool=add_task")
	for _, l := range panics {
		assert.Contains(t, l, "stack=")
		assert.Contains(t, l, "level=ERROR")
	}
	assert.Len(t, logs.lines("outcome=panic"), 2)
	assert.NotContains(t, text, "SENTINEL", "a log line holds the panic's value or an argument")
	assert.True(t, strings.Contains(text, "panic_type=string"), text)
}

// The server's middleware is the net beneath every message: a panic in the
// SDK's work on a tool call, past the tool's own recovery, is the tool
// error and a logged line, and one on any other message a JSON-RPC
// internal error.
func TestAPanicBeneathTheMiddlewareIsRecovered(t *testing.T) {
	logs := captureLogs(t)
	w := newWorld(t)
	st := &requestState{ctx: context.Background(), claims: Claims{Sub: testSub, Scopes: []string{scopeRead, scopeWrite}}}
	panicking := func(context.Context, string, mcpsdk.Request) (mcpsdk.Result, error) { panic("SENTINEL-PANIC") }
	handle := w.handler.receive(st)(panicking)

	res, err := handle(context.Background(), "tools/call",
		&mcpsdk.CallToolRequest{Params: &mcpsdk.CallToolParamsRaw{Name: "add_task"}})
	require.NoError(t, err)
	assert.Equal(t, msgMayOrMayNot, textOfResult(t, res))
	res, err = handle(context.Background(), "tools/call",
		&mcpsdk.CallToolRequest{Params: &mcpsdk.CallToolParamsRaw{Name: "list_tasks"}})
	require.NoError(t, err)
	assert.Equal(t, msgCouldNotAnswer, textOfResult(t, res))
	_, err = handle(context.Background(), "tools/list", &mcpsdk.ListToolsRequest{})
	var rpc *jsonrpc.Error
	require.ErrorAs(t, err, &rpc)
	assert.Equal(t, int64(jsonrpc.CodeInternalError), rpc.Code)

	assert.Len(t, logs.lines(`msg="mcp: panic in a tool call"`), 3)
	assert.Len(t, logs.lines("outcome=panic"), 2)
	assert.NotContains(t, logs.String(), "SENTINEL")
}

func textOfResult(t *testing.T, res mcpsdk.Result) string {
	t.Helper()
	r, ok := res.(*mcpsdk.CallToolResult)
	require.True(t, ok, "%T", res)
	require.True(t, r.IsError)
	return r.Content[0].(*mcpsdk.TextContent).Text
}
