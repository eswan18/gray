package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/httpx"
)

// The metadata document (design 6.2), exactly, to anyone; and the JSON 404
// while MCP is off.
func TestMetadata(t *testing.T) {
	rec := httptest.NewRecorder()
	Metadata("https://gray.test/mcp", "https://identity.test").ServeHTTP(rec,
		httptest.NewRequest(http.MethodGet, MetadataPath, nil))
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.JSONEq(t, `{"resource":"https://gray.test/mcp",
		"authorization_servers":["https://identity.test"],
		"scopes_supported":["gray:read","gray:write"],
		"bearer_methods_supported":["header"],
		"resource_name":"Gray Tasks"}`, rec.Body.String())
	assert.True(t, strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json"))

	rec = httptest.NewRecorder()
	Metadata("", "https://identity.test").ServeHTTP(rec, httptest.NewRequest(http.MethodGet, MetadataPath, nil))
	assert.Equal(t, http.StatusNotFound, rec.Code)
	assert.JSONEq(t, `{"error":{"code":"NOT_FOUND","message":"Not found"}}`, rec.Body.String())
}

// A JSON array, a batch, is 400 before the SDK sees it, and runs nothing.
func TestABatchIsRefused(t *testing.T) {
	w := newWorld(t)
	call := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_overview","arguments":{}}}`
	for _, version := range []string{"", "2025-03-26", legacy, modern} {
		for _, body := range []string{"[" + call + "]", " \n\t[" + call + "," + call + "]", "[]"} {
			res := w.post(version, bothScopes, body)
			assert.Equal(t, http.StatusBadRequest, res.StatusCode, "%s %s", version, body)
			assert.JSONEq(t, `{"error":{"code":"VALIDATION_ERROR",
				"message":"One JSON-RPC message per request: batches are not accepted"}}`, readAll(t, res))
		}
	}
	assert.Empty(t, w.calls())
}

// subscriptions/listen, which would hold a stream open, is refused at once.
func TestSubscriptionsListenIsRefusedAtOnce(t *testing.T) {
	w := newWorld(t)
	start := time.Now()
	res := w.post(modern, bothScopes, modernBody(7, "subscriptions/listen", nil), "Mcp-Method", "subscriptions/listen")
	body := readAll(t, res)
	assert.Less(t, time.Since(start), 5*time.Second)
	assert.Contains(t, body, `"code":-32601`, body)
	assert.Empty(t, w.calls())
}

// The Origin rule (design 6.6): one well-formed http or https origin, or
// none, passes; anything else is 403 before the gate.
func TestOriginRule(t *testing.T) {
	w := newWorld(t)
	list := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
	for _, c := range []struct {
		origins []string
		want    int
	}{
		{nil, http.StatusOK},
		{[]string{"https://claude.ai"}, http.StatusOK},
		{[]string{"http://localhost:6274"}, http.StatusOK},
		{[]string{"null"}, http.StatusForbidden},
		{[]string{"https://claude.ai", "https://claude.ai"}, http.StatusForbidden},
		{[]string{"claude.ai"}, http.StatusForbidden},
		{[]string{"https://claude.ai/path"}, http.StatusForbidden},
		{[]string{"file://"}, http.StatusForbidden},
		{[]string{""}, http.StatusForbidden},
	} {
		var headers []string
		for _, o := range c.origins {
			headers = append(headers, "Origin", o)
		}
		res := w.post(legacy, bothScopes, list, headers...)
		body := readAll(t, res)
		assert.Equal(t, c.want, res.StatusCode, "%q: %s", c.origins, body)
		if c.want == http.StatusForbidden {
			assert.JSONEq(t, `{"error":{"code":"UNAUTHORIZED",
				"message":"Origin refused: it must be one http or https origin"}}`, body)
		}
	}
}

// tools/list, initialize and ping touch nothing: no user lookup, no slot,
// no operation, whatever the token's scopes. The list is every tool, to
// every token, private and stale at once.
func TestListingToolsTouchesNothing(t *testing.T) {
	gated := httpx.NewRequestLimiter(1, 1, 50*time.Millisecond)
	hold, err := gated.Acquire(context.Background(), testUser.String())
	require.NoError(t, err)
	defer hold()
	w := newWorld(t, func(o *worldOpts) { o.slots = gated })
	for _, version := range []string{legacy, modern} {
		for _, scopes := range []string{bothScopes, "gray:read", "gray:write"} {
			session := w.connect(version, scopes)
			list, err := session.ListTools(context.Background(), nil)
			require.NoError(t, err)
			assert.Len(t, list.Tools, len(tools))
			if version == legacy {
				require.NoError(t, session.Ping(context.Background(), nil))
			}
		}
	}
	assert.Empty(t, w.calls(), "nothing was looked up or called")

	out := w.rpc(bothScopes, "tools/list", nil)
	result := out["result"].(map[string]any)
	if ttl, present := result["ttlMs"]; present {
		assert.EqualValues(t, 0, ttl)
		assert.Equal(t, "private", result["cacheScope"])
	}
	assert.Empty(t, w.calls())
}

// initialize says who the server is, tools and nothing else, with no
// listChanged, and the instructions.
func TestInitialize(t *testing.T) {
	w := newWorld(t)
	session := w.connect(legacy, bothScopes)
	init := session.InitializeResult()
	require.NotNil(t, init)
	assert.Equal(t, "gray", init.ServerInfo.Name)
	assert.Equal(t, "test", init.ServerInfo.Version)
	assert.Equal(t, instructions, init.Instructions)
	caps, err := json.Marshal(init.Capabilities)
	require.NoError(t, err)
	assert.JSONEq(t, `{"tools":{}}`, string(caps))
}

// get_overview calls Me and Home, keeps per_section tasks a section, and
// maps every member of design 7.3 and 7.4. Its text block is a summary
// that holds no text a person wrote, then the result as JSON.
func TestGetOverview(t *testing.T) {
	w := newWorld(t)
	session := w.connect(legacy, "gray:read")
	res := callTool(t, session, "get_overview", map[string]any{"per_section": 3})
	out := structured(t, res)
	assert.Equal(t, []string{"user", "Me", "Home"}, w.calls()[:3])
	assert.Equal(t, "2026-12-05", out["today"])
	assert.Equal(t, "Europe/Paris", out["timezone"])
	assert.Equal(t, "Sam", out["display_name"])
	assert.Equal(t, "schedule", out["new_task_repeat_mode"])
	assert.Equal(t, "stay", out["new_task_overdue_mode"])
	sections := out["sections"].([]any)
	require.Len(t, sections, 4)
	var keys []string
	for i, s := range sections {
		s := s.(map[string]any)
		keys = append(keys, s["key"].(string))
		assert.Equal(t, "sql of "+s["key"].(string), s["sql"])
		assert.EqualValues(t, 13*i, s["count"])
		assert.Len(t, s["tasks"], min(12*i, 3))
		days := s["days"].([]any)
		if s["key"] == "coming_up" {
			assert.Equal(t, []any{map[string]any{"date": "2026-12-06", "count": float64(39)}}, days)
		} else {
			assert.Empty(t, days)
		}
	}
	assert.Equal(t, []string{"overdue", "today", "ready", "coming_up"}, keys)
	row := sections[1].(map[string]any)["tasks"].([]any)[0].(map[string]any)
	assert.Equal(t, map[string]any{
		"ref": "aaaa0", "title": "TITLE-SENTINEL", "project": "PROJECT-SENTINEL", "priority": float64(1),
		"due_date": "2026-12-05", "shown_on": "2026-12-05", "due_time": "09:30", "labels": []any{"LABEL-SENTINEL"},
		"is_recurring": false, "is_ready": true, "is_overdue": false, "completed_at": nil,
	}, row)

	text := textOf(t, res)
	summary, js, found := strings.Cut(text, "\n")
	require.True(t, found)
	assert.Equal(t, "Today is 2026-12-05 (Europe/Paris): overdue 0, today 13, ready 26, coming_up 39", summary)
	assert.NotContains(t, summary, "SENTINEL")
	var fromText map[string]any
	require.NoError(t, json.Unmarshal([]byte(js), &fromText))
	assert.Equal(t, out, fromText)

	// The default is 10 a section.
	out = structured(t, callTool(t, session, "get_overview", nil))
	assert.Len(t, out["sections"].([]any)[3].(map[string]any)["tasks"], 10)
}

// A tool call looks its user up, then takes one slot, then runs, and gives
// the slot back when it ends. A lookup or a slot that is BUSY is a tool
// error that ran nothing.
func TestAToolCallTakesTheUserThenASlot(t *testing.T) {
	slots := httpx.NewRequestLimiter(1, 1, 50*time.Millisecond)
	w := newWorld(t, func(o *worldOpts) { o.slots = slots })
	session := w.connect(legacy, bothScopes)
	structured(t, callTool(t, session, "get_overview", nil))
	assert.Equal(t, []string{"user", "Me", "Home"}, w.calls())
	assert.Zero(t, slots.InUse(), "the slot was given back")

	hold, err := slots.Acquire(context.Background(), testUser.String())
	require.NoError(t, err)
	before := len(w.calls())
	text := toolError(t, callTool(t, session, "get_overview", nil))
	assert.Equal(t, "Too many requests at once; try again in a moment\nNothing was done; try again in a moment", text)
	assert.Equal(t, []string{"user"}, w.calls()[before:], "no operation ran")
	hold()

	w.mu.Lock()
	w.userErr = httpx.Busy("Too many sign-ins at once; try again in a moment")
	w.mu.Unlock()
	before = len(w.calls())
	text = toolError(t, callTool(t, session, "get_overview", nil))
	assert.Equal(t, "Too many sign-ins at once; try again in a moment\nNothing was done; try again in a moment", text)
	assert.Equal(t, []string{"user"}, w.calls()[before:])
	assert.Zero(t, slots.InUse())

	w.mu.Lock()
	w.userErr = httpx.Database()
	w.mu.Unlock()
	assert.Equal(t, msgCouldNotAnswer, toolError(t, callTool(t, session, "get_overview", nil)))
}

// A lookup the database did not answer in time (auth's TIMEOUT, as while
// the database wakes after a quiet spell) ran nothing, a write's change
// included, so the tool error says so and that the same call may be made
// again; it never says the change may have been made.
func TestALookupTheDatabaseDidNotAnswerRanNothing(t *testing.T) {
	w := newWorld(t)
	session := w.connect(legacy, bothScopes)
	w.mu.Lock()
	w.userErr = httpx.Timeout()
	w.mu.Unlock()
	for name, args := range map[string]map[string]any{
		"get_overview": nil,
		"add_task":     {"title": "after a quiet spell"},
	} {
		before := len(w.calls())
		text := toolError(t, callTool(t, session, name, args))
		assert.Equal(t, msgNotAnswered, text, name)
		assert.Contains(t, text, "Nothing was done", name)
		assert.NotContains(t, text, "may or may not", name)
		assert.Equal(t, []string{"user"}, w.calls()[before:], "%s: no operation ran", name)
	}
}

// A read tool's failure in ops is design 11's text for a read.
func TestAReadsFailures(t *testing.T) {
	w := newWorld(t)
	session := w.connect(legacy, bothScopes)
	for _, err := range []error{errors.New("raw text that must not show"), opsErr("DATABASE_ERROR", "Database error"),
		opsErr("TIMEOUT", "The request took too long; try again in a moment"), opsErr("UNKNOWN_ERROR", "x")} {
		w.ops.fail("Home", err)
		assert.Equal(t, msgCouldNotAnswer, toolError(t, callTool(t, session, "get_overview", nil)))
	}
	w.ops.fail("Home", opsErr("BUSY", "The server is busy"))
	assert.Equal(t, "The server is busy\n"+msgNothingDone, toolError(t, callTool(t, session, "get_overview", nil)))
}

// An argument the schema refuses is a tool error naming it, and runs
// nothing.
func TestTheSchemaRefusesBadArguments(t *testing.T) {
	w := newWorld(t)
	session := w.connect(legacy, bothScopes)
	for _, args := range []map[string]any{
		{"per_section": 51}, {"per_section": -1}, {"per_section": 2.5}, {"per_section": "3"}, {"other": 1},
	} {
		res, err := session.CallTool(context.Background(), &mcpsdk.CallToolParams{Name: "get_overview", Arguments: args})
		require.NoError(t, err)
		text := toolError(t, res)
		for name := range args {
			assert.Contains(t, text, name, "%v", args)
		}
	}
	assert.Empty(t, w.calls())
}

// A body over the cap every route has is 413, read no further; a
// notification is 202 with no body; neither runs anything.
func TestABodyOverTheCapAndANotification(t *testing.T) {
	w := newWorld(t)
	big := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"add_task","arguments":{"title":"` +
		strings.Repeat("x", httpx.MaxBodyBytes) + `"}}}`
	res := w.post(legacy, bothScopes, big)
	assert.Equal(t, http.StatusRequestEntityTooLarge, res.StatusCode)

	res = w.post(legacy, bothScopes, `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	assert.Equal(t, http.StatusAccepted, res.StatusCode)
	assert.Empty(t, readAll(t, res))
	assert.Empty(t, w.calls())
}

// noStore sets Cache-Control: no-store as the headers are written, over
// whatever was set, on WriteHeader, a first Write or a first Flush, and
// passes the flush through.
func TestNoStoreOverridesTheSDKsCacheControl(t *testing.T) {
	for name, write := range map[string]func(w http.ResponseWriter){
		"WriteHeader": func(w http.ResponseWriter) { w.WriteHeader(http.StatusAccepted) },
		"Write":       func(w http.ResponseWriter) { _, _ = w.Write([]byte("{}")) },
		"Flush":       func(w http.ResponseWriter) { _ = http.NewResponseController(w).Flush() },
	} {
		rec := httptest.NewRecorder()
		w := &noStore{ResponseWriter: rec}
		w.Header().Set("Cache-Control", "no-cache, no-transform")
		write(w)
		assert.Equal(t, []string{"no-store"}, rec.Result().Header.Values("Cache-Control"), name)
		if name == "Flush" {
			assert.True(t, rec.Flushed)
		}
	}
}
