package mcptest

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/auth"
	"github.com/eswan18/gray/api/internal/auth/idptest"
	"github.com/eswan18/gray/api/internal/config"
)

// Nothing but a tool call opens a transaction: not an unauthenticated
// request, not the metadata, not a refused token, not initialize,
// tools/list or ping in either revision, not GET /mcp. So a client that
// lists its tools while no one is using it does not wake the database. A
// new person's first tool call, and only it, makes their account.
func TestNothingButAToolCallTouchesTheDatabase(t *testing.T) {
	h := New(t)
	p := h.NewPerson("gray:read gray:write")
	start := h.Pool.Transactions()

	res, _ := h.Post(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, "MCP-Protocol-Version", Legacy)
	assert.Equal(t, http.StatusUnauthorized, res.StatusCode)
	res, _ = h.Post(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, "Authorization", "Bearer not-a-token")
	assert.Equal(t, http.StatusUnauthorized, res.StatusCode)
	meta, err := http.Get(h.URL + "/.well-known/oauth-protected-resource/mcp")
	require.NoError(t, err)
	require.NoError(t, meta.Body.Close())
	assert.Equal(t, http.StatusOK, meta.StatusCode)
	get, err := http.Get(h.Resource)
	require.NoError(t, err)
	require.NoError(t, get.Body.Close())
	assert.Equal(t, http.StatusMethodNotAllowed, get.StatusCode)
	assert.Equal(t, "POST", get.Header.Get("Allow"))
	for _, version := range []string{Legacy, Modern} {
		session := p.Connect(version)
		list, err := session.ListTools(context.Background(), nil)
		require.NoError(t, err)
		assert.Len(t, list.Tools, 24)
		if version == Legacy {
			require.NoError(t, session.Ping(context.Background(), nil))
		}
	}
	assert.Equal(t, start, h.Pool.Transactions(), "no transaction was opened")
	_, made := p.UserID()
	assert.False(t, made, "listing the tools made no account")

	Out[map[string]any](t, Call(t, p.Connect(Legacy), "list_projects", nil))
	assert.Greater(t, h.Pool.Transactions(), start)
	_, made = p.UserID()
	assert.True(t, made, "the first tool call made the account")
}

// The sign-in paths, end to end: the metadata document; a token for /api is
// no good on /mcp and an MCP token none on /api/v1; a session cookie on
// /mcp is not read; an account without access lists the tools, which
// touches no database, and every tool it calls fails, with no Gray user
// made.
func TestTheSignInPaths(t *testing.T) {
	sub := idptest.NewSub()
	h := New(t, Owners(sub))
	meta, err := http.Get(h.URL + "/.well-known/oauth-protected-resource/mcp")
	require.NoError(t, err)
	var doc map[string]any
	require.NoError(t, json.NewDecoder(meta.Body).Decode(&doc))
	require.NoError(t, meta.Body.Close())
	assert.Equal(t, map[string]any{"resource": h.Resource, "authorization_servers": []any{h.IDP.Issuer},
		"scopes_supported": []any{"gray:read", "gray:write"}, "bearer_methods_supported": []any{"header"},
		"resource_name": "Gray Tasks"}, doc)

	list := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
	apiToken := h.IDP.BearerToken(sub, "gray:read gray:write")
	res, body := h.Post(list, "Authorization", "Bearer "+apiToken)
	assert.Equal(t, http.StatusUnauthorized, res.StatusCode, body)
	assert.True(t, strings.HasPrefix(res.Header.Get("WWW-Authenticate"), `Bearer error="invalid_token"`))

	mcpToken := h.IDP.MCPToken(h.Resource, sub, "gray:read gray:write")
	req := httptest.NewRequest(http.MethodGet, h.URL+"/api/v1/me", nil)
	req.Header.Set("Authorization", "Bearer "+mcpToken)
	rec := httptest.NewRecorder()
	h.Server.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusUnauthorized, rec.Code, "an MCP token on /api/v1")

	// The harness's APP_BASE_URL is http, so the cookie is not Secure.
	names := auth.CookieNames(config.Config{AppBaseURL: h.URL, Env: "test"})
	cookieReq, err := http.NewRequest(http.MethodPost, h.Resource, strings.NewReader(list))
	require.NoError(t, err)
	cookieReq.Header.Set("Content-Type", "application/json")
	cookieReq.Header.Set("Accept", "application/json, text/event-stream")
	cookieReq.AddCookie(&http.Cookie{Name: names.Token, Value: h.IDP.SessionToken(sub)})
	cookieRes, err := http.DefaultClient.Do(cookieReq)
	require.NoError(t, err)
	require.NoError(t, cookieRes.Body.Close())
	assert.Equal(t, http.StatusUnauthorized, cookieRes.StatusCode, "a session cookie is not read on /mcp")

	stranger := h.NewPerson("gray:read")
	res, body = h.Post(list, "Authorization", "Bearer "+stranger.Token)
	assert.Equal(t, http.StatusOK, res.StatusCode, body)
	session := stranger.Connect(Modern)
	for _, tool := range []string{"get_overview", "list_projects"} {
		assert.Contains(t, Fails(t, Call(t, session, tool, nil)), "This account has not been invited to Gray yet", tool)
	}
	_, made := stranger.UserID()
	assert.False(t, made)

	// An owner may.
	invited := &Person{h: h, Sub: sub, Token: mcpToken}
	Out[map[string]any](t, Call(t, invited.Connect(Modern), "list_projects", nil))
}

// Every tool, given another person's task, project, label or saved filter,
// by id, finds nothing, exactly as if it did not exist, and changes none
// of their rows; the tools that name nothing show nothing of theirs.
func TestEveryToolForAnotherPersonsThings(t *testing.T) {
	h := New(t)
	other := seed(t, h, "gray:read gray:write")
	me := seed(t, h, "gray:read gray:write")
	session := me.Connect(Modern)
	before := snapshot(t, h, other)
	// What only the other person's data holds: full ids, and a project name
	// that carries their identity subject. A short id is not one: four
	// hex digits can occur in any text.
	theirs := []string{other.task.ID.String(), other.done.ID.String(), other.work.ID.String(),
		other.label.ID.String(), other.filter.ID.String(), other.work.Name}

	tid, pid, lid, fid := other.task.ID.String(), other.work.ID.String(), other.label.ID.String(), other.filter.ID.String()
	today := me.today.String()
	refused := map[string][]map[string]any{
		"list_tasks":      {{"project": pid}, {"filter": fid}},
		"get_task":        {{"task": tid}},
		"list_labels":     {{"project": pid}},
		"add_task":        {{"title": "x", "project": pid}, {"title": "x", "labels": []any{lid}}},
		"update_task":     {{"task": tid, "title": "x"}},
		"complete_task":   {{"task": tid, "occurrence_date": today}},
		"skip_task":       {{"task": tid, "occurrence_date": today}},
		"reopen_task":     {{"task": other.done.ID.String()}},
		"move_task":       {{"task": tid, "project": "Personal"}, {"task": me.task.ShortID, "project": pid}},
		"set_task_labels": {{"task": tid, "labels": []any{}}, {"task": me.task.ShortID, "labels": []any{lid}}},
		"add_comment":     {{"task": tid, "body": "x"}},
		"delete_task":     {{"id": tid}},
		"rename_project":  {{"id": pid, "name": "x"}},
		"delete_project":  {{"id": pid}},
		"create_label":    {{"project": pid, "name": "x"}},
		"rename_label":    {{"id": lid, "name": "x"}},
		"delete_label":    {{"id": lid}},
		"update_filter":   {{"id": fid, "name": "x"}},
		"delete_filter":   {{"id": fid}},
	}
	names := map[string][]map[string]any{
		"get_overview": {{}}, "list_projects": {{}}, "list_filters": {{}},
		"create_project": {{"name": "Mine"}}, "save_filter": {{"name": "Mine", "where": "true"}},
	}
	list, err := session.ListTools(context.Background(), nil)
	require.NoError(t, err)
	require.Len(t, list.Tools, 24)
	for _, tool := range list.Tools {
		cases, ok := refused[tool.Name]
		if !ok {
			cases, ok = names[tool.Name]
			require.True(t, ok, "no case for %s", tool.Name)
			for _, args := range cases {
				text := Text(t, Call(t, session, tool.Name, args))
				for _, s := range theirs {
					assert.NotContains(t, text, s, "%s shows another person's %s", tool.Name, s)
				}
			}
			continue
		}
		for _, args := range cases {
			text := Fails(t, Call(t, session, tool.Name, args))
			assert.True(t, strings.Contains(text, "No such") || strings.Contains(text, "no project") ||
				strings.Contains(text, "no label") || strings.Contains(text, "no saved filter"),
				"%s %v: %s", tool.Name, args, text)
		}
	}
	assert.Equal(t, before, snapshot(t, h, other), "none of the other person's rows changed")
}
