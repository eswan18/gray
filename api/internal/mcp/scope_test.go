package mcp

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	needsWrite = "This needs the gray:write scope: reconnect Gray in your assistant and allow changes"
	needsRead  = "This needs the gray:read scope: reconnect Gray in your assistant and allow reading"
)

// A 2026-07-28 tools/call whose Mcp-Name names a tool the token lacks the
// scope for is HTTP 403 insufficient_scope naming that scope, the step-up
// challenge (design 6.3), before anything runs; a name written as base64,
// as the specification writes one that is not safe in a header, is read
// so.
func TestTheStepUpChallenge(t *testing.T) {
	w := newWorld(t)
	for _, c := range []struct {
		scopes, tool, header, scope string
	}{
		{"gray:read", "add_task", "add_task", "gray:write"},
		{"gray:read", "delete_task", "delete_task", "gray:write"},
		{"gray:write", "list_tasks", "list_tasks", "gray:read"},
		{"gray:read", "add_task", "=?base64?" + base64.StdEncoding.EncodeToString([]byte("add_task")) + "?=", "gray:write"},
	} {
		res := w.modernCall(c.scopes, c.tool, c.header, map[string]any{"title": "x"})
		body := readAll(t, res)
		assert.Equal(t, http.StatusForbidden, res.StatusCode, "%s %s: %s", c.scopes, c.tool, body)
		assert.Equal(t, `Bearer error="insufficient_scope", scope="gray:read gray:write"`, res.Header.Get("WWW-Authenticate"),
			"the scope needed and the one the token has")
		assert.JSONEq(t, `{"error":{"code":"UNAUTHORIZED","message":"This token does not grant `+c.scope+`"}}`, body)
	}
	assert.Empty(t, w.calls(), "nothing was looked up or ran")

	// With the scope, the same call goes through.
	res := w.modernCall(bothScopes, "add_task", "add_task", map[string]any{"title": "x"})
	assert.Equal(t, http.StatusOK, res.StatusCode, readAll(t, res))
	assert.Contains(t, w.calls(), "CreateTask")
}

// The challenge is a courtesy, not the authority: an older request, which
// carries no headers to read, meets the tool's own check, a tool error
// that ran nothing, before its arguments are looked at; and a write-only
// token's read is refused alike.
func TestEveryToolChecksItsOwnScope(t *testing.T) {
	w := newWorld(t)
	reader := w.connect(legacy, "gray:read")
	writer := w.connect(legacy, "gray:write")
	for _, d := range tools {
		if d.write() {
			assert.Equal(t, needsWrite, toolError(t, callTool(t, reader, d.name, nil)), d.name)
		} else {
			assert.Equal(t, needsRead, toolError(t, callTool(t, writer, d.name, nil)), d.name)
		}
	}
	// Bad arguments too: the scope comes first.
	assert.Equal(t, needsWrite, toolError(t, callTool(t, reader, "delete_task", map[string]any{"id": "not one"})))
	assert.Empty(t, w.calls(), "no lookup, no operation")
}

// tools/list is never challenged, whatever the token's scopes, in either
// revision.
func TestListingToolsIsNeverChallenged(t *testing.T) {
	w := newWorld(t)
	for _, scopes := range []string{"gray:read", "gray:write", bothScopes} {
		res := w.post(modern, scopes, modernBody(1, "tools/list", nil), "Mcp-Method", "tools/list")
		assert.Equal(t, http.StatusOK, res.StatusCode, readAll(t, res))
		var out struct {
			Result struct {
				Tools []json.RawMessage `json:"tools"`
			} `json:"result"`
		}
		require.NoError(t, json.Unmarshal([]byte(readAll(t, res)), &out))
		assert.Len(t, out.Result.Tools, len(tools))
	}
}

// A header that names a read tool while the body calls a write tool passes
// the challenge, and is refused by the SDK, which holds the header to the
// body, or else by the tool; never run.
func TestAHeaderThatDisagreesWithTheBodyRunsNothing(t *testing.T) {
	w := newWorld(t)
	res := w.modernCall("gray:read", "add_task", "list_projects", map[string]any{"title": "x"})
	body := readAll(t, res)
	refused := res.StatusCode == http.StatusBadRequest && strings.Contains(body, "Mcp-Name")
	toolErr := res.StatusCode == http.StatusOK && strings.Contains(body, needsWrite)
	assert.True(t, refused || toolErr, "%d %s", res.StatusCode, body)
	assert.NotContains(t, w.calls(), "CreateTask")
	assert.NotContains(t, w.calls(), "user")
}

// A scope is matched whole: a token whose scopes merely contain Gray's, or
// are contained in them, grants nothing, and no tool runs.
func TestScopesAreMatchedWhole(t *testing.T) {
	w := newWorld(t)
	for _, scopes := range []string{"gray:readx xgray:write", "gray:rea gray:writ", "gray:read:all gray:write:all",
		"GRAY:READ GRAY:WRITE", "gray"} {
		session := w.connect(legacy, scopes)
		for _, d := range tools {
			want := needsRead
			if d.write() {
				want = needsWrite
			}
			assert.Equal(t, want, toolError(t, callTool(t, session, d.name, nil)), "%s with %q", d.name, scopes)
		}
	}
	assert.Empty(t, w.calls(), "no lookup, no operation")
}
