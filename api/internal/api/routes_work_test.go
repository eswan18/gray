package api_test

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/api"
	"github.com/eswan18/gray/api/internal/auth"
	"github.com/eswan18/gray/api/internal/auth/idptest"
	"github.com/eswan18/gray/api/internal/ops"
	"github.com/eswan18/gray/api/internal/webwire"
	"github.com/eswan18/gray/api/wire"
)

// membersOf is the JSON members a value of v's type is encoded with, from
// its fields' tags, sorted. No response type is tagged omitempty or
// omitzero, so every one is always sent.
func membersOf(t *testing.T, v any) []string {
	t.Helper()
	typ := reflect.TypeOf(v)
	require.Equal(t, reflect.Struct, typ.Kind())
	var out []string
	for i := range typ.NumField() {
		f := typ.Field(i)
		if !f.IsExported() {
			continue
		}
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		switch name {
		case "-":
			continue
		case "":
			name = f.Name
		}
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}

// exactly decodes a 200 response as a T, requiring its members to be T's
// own, no more and no fewer: the answer is a T, not a type that shares
// some of its members.
func exactly[T any](t *testing.T, r *response) T {
	t.Helper()
	require.Equal(t, http.StatusOK, r.Code, "%s", r.Body)
	var zero T
	var got map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(r.Body, &got), "%s", r.Body)
	require.Equal(t, membersOf(t, zero), slices.Sorted(maps.Keys(got)), "the answer is not a %T: %s", zero, r.Body)
	var v T
	require.NoError(t, json.Unmarshal(r.Body, &v))
	return v
}

// listOf decodes a 200 response as a list of T, each element exactly a T.
func listOf[T any](t *testing.T, r *response) []T {
	t.Helper()
	require.Equal(t, http.StatusOK, r.Code, "%s", r.Body)
	var zero T
	var got []map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(r.Body, &got), "the answer is not a list: %s", r.Body)
	for _, item := range got {
		require.Equal(t, membersOf(t, zero), slices.Sorted(maps.Keys(item)), "an item is not a %T: %s", zero, r.Body)
	}
	var v []T
	require.NoError(t, json.Unmarshal(r.Body, &v))
	require.NotNil(t, v, "a list is [], never null")
	return v
}

// noContent requires a 204 with no body.
func noContent(t *testing.T, r *response) {
	t.Helper()
	require.Equal(t, http.StatusNoContent, r.Code, "%s", r.Body)
	assert.Empty(t, r.Body)
}

// The things a case needs, each made through its own route.
func (c *client) newProject(t *testing.T, name string) wire.Project {
	t.Helper()
	return exactly[wire.Project](t, c.do(http.MethodPost, path("projects"), map[string]string{"name": name}))
}

func (c *client) newLabel(t *testing.T, project uuid.UUID, name string) wire.Label {
	t.Helper()
	return exactly[wire.Label](t, c.do(http.MethodPost, path("projects", project.String(), "labels"),
		map[string]string{"name": name}))
}

func (c *client) newTask(t *testing.T, body map[string]any) wire.Task {
	t.Helper()
	return exactly[wire.Task](t, c.do(http.MethodPost, path("tasks"), body))
}

func (c *client) newComment(t *testing.T, task wire.Task, body string) wire.Comment {
	t.Helper()
	return exactly[wire.Comment](t, c.do(http.MethodPost, path("tasks", task.ShortID, "comments"),
		map[string]string{"body": body}))
}

func (c *client) newFilter(t *testing.T, name, where string) wire.SavedFilter {
	t.Helper()
	return exactly[wire.SavedFilter](t, c.do(http.MethodPost, path("filters"),
		map[string]string{"name": name, "where": where}))
}

func (c *client) events(t *testing.T, task wire.Task) []wire.TaskEvent {
	t.Helper()
	return listOf[wire.TaskEvent](t, c.do(http.MethodGet, path("tasks", task.ShortID, "events"), nil))
}

func (c *client) task(t *testing.T, task wire.Task) wire.Task {
	t.Helper()
	return exactly[wire.Task](t, c.do(http.MethodGet, path("tasks", task.ID.String()), nil))
}

func (c *client) me(t *testing.T) wire.User {
	t.Helper()
	return exactly[wire.User](t, c.do(http.MethodGet, path("me"), nil))
}

func kinds(events []wire.TaskEvent) []string {
	out := []string{}
	for _, e := range events {
		out = append(out, e.Kind)
	}
	return out
}

// unique is a name no other case uses.
func unique(prefix string) string { return prefix + " " + uuid.NewString()[:8] }

// routeCases are each route's success path, keyed as the route table names
// routes. Each asserts what only that route's handler does: the type of
// its answer, member for member, and its effect, read back through another
// route.
func routeCases(e *env, u *client) map[string]func(t *testing.T) {
	personal := u.me(e.t).PersonalProjectID
	return map[string]func(t *testing.T){
		"GET /api/live": func(t *testing.T) {
			resp := e.anon().do(http.MethodGet, "/api/live", nil)
			require.Equal(t, http.StatusOK, resp.Code, "%s", resp.Body)
			assert.JSONEq(t, `{"status":"ok"}`, string(resp.Body))
		},
		"GET /.well-known/oauth-protected-resource/mcp": func(t *testing.T) {
			resp := e.anon().do(http.MethodGet, "/.well-known/oauth-protected-resource/mcp", nil)
			require.Equal(t, http.StatusOK, resp.Code, "%s", resp.Body)
			assert.JSONEq(t, `{"resource":"`+mcpResource+`","authorization_servers":["`+e.cfg.IDPPublicURL+`"],
				"scopes_supported":["gray:read","gray:write"],"bearer_methods_supported":["header"],
				"resource_name":"Gray Tasks"}`, string(resp.Body))
		},
		"POST /mcp": func(t *testing.T) {
			// A tool call, through the gate and the SDK to ops, as the
			// caller: the overview of a new account, made at this call.
			token := e.idp.MCPToken(mcpResource, idptest.NewSub(), "gray:read")
			resp := e.serve(mcpRequest(token, `{"jsonrpc":"2.0","id":3,"method":"tools/call",
				"params":{"name":"get_overview","arguments":{"per_section":0}}}`))
			require.Equal(t, http.StatusOK, resp.Code, "%s", resp.Body)
			var msg struct {
				ID     int `json:"id"`
				Result struct {
					IsError           bool           `json:"isError"`
					StructuredContent map[string]any `json:"structuredContent"`
				} `json:"result"`
			}
			require.NoError(t, json.Unmarshal(resp.Body, &msg), "%s", resp.Body)
			assert.Equal(t, 3, msg.ID)
			assert.False(t, msg.Result.IsError, "%s", resp.Body)
			assert.Equal(t, "UTC", msg.Result.StructuredContent["timezone"])
			assert.Len(t, msg.Result.StructuredContent["sections"], 4)
		},
		"GET /api/v1/config": func(t *testing.T) {
			cfg := exactly[wire.PublicConfig](t, e.anon().do(http.MethodGet, "/api/v1/config", nil))
			assert.Equal(t, "test", cfg.Environment)
			assert.Equal(t, e.cfg.IDPPublicURL, cfg.IDPPublicURL)
		},
		"GET /oauth/login": func(t *testing.T) {
			resp := e.anon().do(http.MethodGet, "/oauth/login?returnUrl=%2Ftasks", nil)
			require.Equal(t, http.StatusTemporaryRedirect, resp.Code, "%s", resp.Body)
			to, err := url.Parse(resp.Header.Get("Location"))
			require.NoError(t, err)
			assert.Equal(t, e.idp.Issuer+"/oauth/authorize", to.Scheme+"://"+to.Host+to.Path)
			assert.Equal(t, e.cfg.IDPClientID, to.Query().Get("client_id"))
			assert.Equal(t, "S256", to.Query().Get("code_challenge_method"))
			assert.NotEmpty(t, to.Query().Get("state"))
		},
		"GET /oauth/callback": func(t *testing.T) {
			// signIn requires the callback's 307 to the return path and
			// its session cookie.
			b := e.signIn(t, unique("Callback"), "Europe/Paris")
			assert.Equal(t, "Europe/Paris", b.me(t).Timezone)
		},
		"POST /api/internal/session/renew": func(t *testing.T) {
			before := e.idp.RefreshCalls()
			resp := e.sessionClient().do(http.MethodPost, "/api/internal/session/renew", nil)
			noContent(t, resp)
			assert.NotEmpty(t, resp.Header.Get(auth.AccountHeader))
			assert.Empty(t, resp.rec.Result().Cookies(), "a fresh session needs no new cookies")
			assert.Equal(t, before, e.idp.RefreshCalls())
		},
		"POST /api/v1/logout": func(t *testing.T) {
			resp := e.sessionClient().do(http.MethodPost, path("logout"), nil)
			noContent(t, resp)
			names := auth.CookieNames(e.cfg)
			expired := map[string]bool{}
			for _, c := range resp.rec.Result().Cookies() {
				expired[c.Name] = c.MaxAge < 0
			}
			assert.True(t, expired[names.Token], "the token cookie is expired")
			assert.True(t, expired[names.RefreshToken], "the refresh cookie is expired")
			assert.True(t, expired[names.Account], "the account cookie is expired")
		},

		// Access, in a server with an owner, since this one has none.
		"GET /api/internal/access/mine": func(t *testing.T) {
			o, _ := newOwnedEnv(t)
			asker := o.sessionClient()
			assert.Equal(t, webwire.OwnAccess{Standing: "none"},
				exactly[webwire.OwnAccess](t, asker.do(http.MethodGet, "/api/internal/access/mine", nil)))
			asker.do(http.MethodPost, "/api/internal/access/mine", `{}`)
			assert.Equal(t, webwire.OwnAccess{Standing: "pending"},
				exactly[webwire.OwnAccess](t, asker.do(http.MethodGet, "/api/internal/access/mine", nil)))
		},
		"POST /api/internal/access/mine": func(t *testing.T) {
			o, owner := newOwnedEnv(t)
			asker := o.sessionClient()
			assert.Equal(t, webwire.OwnAccess{Standing: "pending"}, exactly[webwire.OwnAccess](t,
				asker.do(http.MethodPost, "/api/internal/access/mine", map[string]string{"note": "hello"})))
			all := listOf[webwire.AccountAccess](t, owner.do(http.MethodGet, "/api/internal/access", nil))
			require.Len(t, all, 1)
			assert.Equal(t, asker.sub, all[0].Sub)
		},
		"GET /api/internal/access": func(t *testing.T) {
			o, owner := newOwnedEnv(t)
			asker := o.namedSession("asker")
			asker.do(http.MethodPost, "/api/internal/access/mine", map[string]string{"note": "it's me"})
			all := listOf[webwire.AccountAccess](t, owner.do(http.MethodGet, "/api/internal/access", nil))
			require.Len(t, all, 1)
			a := all[0]
			assert.Equal(t, asker.sub, a.Sub)
			require.NotNil(t, a.Username)
			assert.Equal(t, "asker", *a.Username)
			require.NotNil(t, a.Note)
			assert.Equal(t, "it's me", *a.Note)
			assert.Equal(t, "pending", a.Standing)
			assert.Nil(t, a.GrantReason)
			assert.Nil(t, a.DecidedAt)
		},
		"POST /api/internal/access/{id}/decision": func(t *testing.T) {
			o, owner := newOwnedEnv(t)
			asker := o.sessionClient()
			asker.do(http.MethodPost, "/api/internal/access/mine", `{}`)
			asker.do(http.MethodGet, path("me"), nil).requireError(t, http.StatusForbidden, "UNAUTHORIZED")
			all := listOf[webwire.AccountAccess](t, owner.do(http.MethodGet, "/api/internal/access", nil))
			require.Len(t, all, 1)
			got := exactly[webwire.AccountAccess](t, owner.do(http.MethodPost,
				"/api/internal/access/"+all[0].ID.String()+"/decision", map[string]string{"decision": "approve"}))
			assert.Equal(t, "granted", got.Standing)
			require.NotNil(t, got.GrantReason)
			assert.Equal(t, "invited", *got.GrantReason)
			assert.NotNil(t, got.DecidedAt)
			assert.Equal(t, http.StatusOK, asker.do(http.MethodGet, path("me"), nil).Code, "let in at once")
		},

		"GET /api/v1/me": func(t *testing.T) {
			me := u.me(t)
			assert.Equal(t, personal, me.PersonalProjectID)
			p := exactly[wire.Project](t, u.do(http.MethodGet, path("projects", me.PersonalProjectID.String()), nil))
			assert.True(t, p.IsPersonal)
		},
		"PATCH /api/v1/me": func(t *testing.T) {
			name := unique("Patched")
			me := exactly[wire.User](t, u.do(http.MethodPatch, path("me"), map[string]string{"display_name": name}))
			require.NotNil(t, me.DisplayName)
			assert.Equal(t, name, *me.DisplayName)
			assert.Equal(t, me, u.me(t))
		},
		"GET /api/internal/home": func(t *testing.T) {
			today := u.me(t).Today
			task := u.newTask(t, map[string]any{"title": unique("Home"), "due_date": today})
			home := exactly[webwire.Home](t, u.do(http.MethodGet, "/api/internal/home", nil))
			assert.Equal(t, today, home.Today)
			require.Len(t, home.Sections, 4)
			due := home.Sections[1]
			require.Equal(t, "today", due.Key)
			var ids []uuid.UUID
			for _, task := range due.Tasks {
				ids = append(ids, task.ID)
			}
			assert.Contains(t, ids, task.ID, "a task due today is in Today")
			assert.Equal(t, len(due.Tasks), due.Count)
			counted := map[uuid.UUID]int{}
			for _, c := range home.OpenCounts {
				counted[c.ProjectID] = c.Count
			}
			assert.Positive(t, counted[personal], "the personal project, with the task, has an open count")
		},
		"GET /api/internal/projects/{id}/home": func(t *testing.T) {
			p := u.newProject(t, unique("Homed"))
			later := u.newTask(t, map[string]any{"title": unique("Later"), "project_id": p.ID,
				"ready_date": addDays(t, u.me(t).Today, 3)})
			home := exactly[webwire.ProjectHome](t, u.do(http.MethodGet, "/api/internal/projects/"+p.ID.String()+"/home", nil))
			assert.Equal(t, p, home.Project)
			require.Len(t, home.Sections, 5)
			assert.Equal(t, "later", home.Sections[4].Key)
			require.Len(t, home.Sections[4].Tasks, 1)
			assert.Equal(t, later.ID, home.Sections[4].Tasks[0].ID, "a task not ready and undated is in Later")
		},

		"GET /api/v1/projects": func(t *testing.T) {
			p := u.newProject(t, unique("Listed"))
			list := listOf[wire.Project](t, u.do(http.MethodGet, path("projects")+"?limit=1000", nil))
			assert.Contains(t, list, p)
		},
		"POST /api/v1/projects": func(t *testing.T) {
			name := unique("Created")
			p := exactly[wire.Project](t, u.do(http.MethodPost, path("projects"), map[string]string{"name": name}))
			assert.Equal(t, name, p.Name)
			assert.False(t, p.IsPersonal)
			assert.Equal(t, p, exactly[wire.Project](t, u.do(http.MethodGet, path("projects", p.ID.String()), nil)))
		},
		"GET /api/v1/projects/{id}": func(t *testing.T) {
			p := u.newProject(t, unique("Got"))
			assert.Equal(t, p, exactly[wire.Project](t, u.do(http.MethodGet, path("projects", p.ID.String()), nil)))
		},
		"PATCH /api/v1/projects/{id}": func(t *testing.T) {
			p := u.newProject(t, unique("Old"))
			name := unique("New")
			got := exactly[wire.Project](t, u.do(http.MethodPatch, path("projects", p.ID.String()), map[string]string{"name": name}))
			assert.Equal(t, p.ID, got.ID)
			assert.Equal(t, name, got.Name)
			assert.Equal(t, name, exactly[wire.Project](t, u.do(http.MethodGet, path("projects", p.ID.String()), nil)).Name)
		},
		"DELETE /api/v1/projects/{id}": func(t *testing.T) {
			p := u.newProject(t, unique("Doomed"))
			noContent(t, u.do(http.MethodDelete, path("projects", p.ID.String()), nil))
			u.do(http.MethodGet, path("projects", p.ID.String()), nil).requireError(t, http.StatusNotFound, "NOT_FOUND")
		},

		"GET /api/v1/projects/{id}/labels": func(t *testing.T) {
			p := u.newProject(t, unique("Labelled"))
			l := u.newLabel(t, p.ID, "listed")
			assert.Equal(t, []wire.Label{l}, listOf[wire.Label](t, u.do(http.MethodGet, path("projects", p.ID.String(), "labels"), nil)))
		},
		"POST /api/v1/projects/{id}/labels": func(t *testing.T) {
			p := u.newProject(t, unique("Labelled"))
			l := exactly[wire.Label](t, u.do(http.MethodPost, path("projects", p.ID.String(), "labels"), map[string]string{"name": "made"}))
			assert.Equal(t, p.ID, l.ProjectID)
			assert.Equal(t, "made", l.Name)
			assert.Equal(t, []wire.Label{l}, listOf[wire.Label](t, u.do(http.MethodGet, path("projects", p.ID.String(), "labels"), nil)))
		},
		"PATCH /api/v1/labels/{id}": func(t *testing.T) {
			p := u.newProject(t, unique("Labelled"))
			l := u.newLabel(t, p.ID, "before")
			got := exactly[wire.Label](t, u.do(http.MethodPatch, path("labels", l.ID.String()), map[string]string{"name": "after"}))
			assert.Equal(t, l.ID, got.ID)
			assert.Equal(t, p.ID, got.ProjectID)
			assert.Equal(t, "after", got.Name)
			assert.Equal(t, []wire.Label{got}, listOf[wire.Label](t, u.do(http.MethodGet, path("projects", p.ID.String(), "labels"), nil)))
			assert.Equal(t, p.Name, exactly[wire.Project](t, u.do(http.MethodGet, path("projects", p.ID.String()), nil)).Name,
				"the label's project is not renamed")
		},
		"DELETE /api/v1/labels/{id}": func(t *testing.T) {
			p := u.newProject(t, unique("Labelled"))
			l := u.newLabel(t, p.ID, "doomed")
			task := u.newTask(t, map[string]any{"title": unique("Labelled"), "project_id": p.ID, "label_ids": []uuid.UUID{l.ID}})
			require.Equal(t, []string{"doomed"}, task.Labels)
			noContent(t, u.do(http.MethodDelete, path("labels", l.ID.String()), nil))
			assert.Empty(t, listOf[wire.Label](t, u.do(http.MethodGet, path("projects", p.ID.String(), "labels"), nil)))
			assert.Equal(t, []string{}, u.task(t, task).Labels, "the label's links are retired too")
		},

		"GET /api/v1/tasks": func(t *testing.T) {
			task := u.newTask(t, map[string]any{"title": unique("Listed")})
			where := "title = '" + task.Title + "'"
			list := listOf[wire.Task](t, u.do(http.MethodGet, path("tasks")+"?"+url.Values{"where": {where}}.Encode(), nil))
			require.Len(t, list, 1)
			assert.Equal(t, task.ID, list[0].ID)
		},
		"POST /api/v1/tasks": func(t *testing.T) {
			title := unique("Created")
			task := exactly[wire.Task](t, u.do(http.MethodPost, path("tasks"), map[string]any{"title": title, "priority": 2}))
			assert.Equal(t, title, task.Title)
			assert.Equal(t, 2, task.Priority)
			assert.Equal(t, personal, task.ProjectID)
			assert.Equal(t, task, u.task(t, task))
		},
		"GET /api/v1/tasks/{ref}": func(t *testing.T) {
			task := u.newTask(t, map[string]any{"title": unique("Got")})
			assert.Equal(t, task, exactly[wire.Task](t, u.do(http.MethodGet, path("tasks", task.ShortID), nil)))
		},
		"PATCH /api/v1/tasks/{ref}": func(t *testing.T) {
			task := u.newTask(t, map[string]any{"title": unique("Before")})
			title := unique("After")
			got := exactly[wire.Task](t, u.do(http.MethodPatch, path("tasks", task.ShortID), map[string]any{"title": title}))
			assert.Equal(t, task.ID, got.ID)
			assert.Equal(t, title, got.Title)
			assert.Equal(t, title, u.task(t, task).Title)
			assert.Empty(t, u.events(t, task), "an edit is no event")
		},
		"DELETE /api/v1/tasks/{ref}": func(t *testing.T) {
			task := u.newTask(t, map[string]any{"title": unique("Doomed")})
			noContent(t, u.do(http.MethodDelete, path("tasks", task.ShortID), nil))
			env := u.do(http.MethodGet, path("tasks", task.ID.String()), nil).requireError(t, http.StatusNotFound, "NOT_FOUND")
			assert.Contains(t, env.Error.Message, "deleted")
		},
		"POST /api/v1/tasks/{ref}/complete": func(t *testing.T) {
			task := u.newTask(t, map[string]any{"title": unique("Done")})
			got := exactly[wire.Task](t, u.do(http.MethodPost, path("tasks", task.ShortID, "complete"), ""))
			assert.NotNil(t, got.CompletedAt)
			assert.Equal(t, []string{"completed"}, kinds(u.events(t, task)))
		},
		"POST /api/v1/tasks/{ref}/reopen": func(t *testing.T) {
			task := u.newTask(t, map[string]any{"title": unique("Reopened")})
			exactly[wire.Task](t, u.do(http.MethodPost, path("tasks", task.ShortID, "complete"), ""))
			got := exactly[wire.Task](t, u.do(http.MethodPost, path("tasks", task.ShortID, "reopen"), ""))
			assert.Nil(t, got.CompletedAt)
			assert.Nil(t, u.task(t, task).CompletedAt)
			assert.Equal(t, []string{"reopened", "completed"}, kinds(u.events(t, task)))
		},
		"POST /api/v1/tasks/{ref}/skip": func(t *testing.T) {
			today := u.me(t).Today
			task := u.newTask(t, map[string]any{"title": unique("Skipped"), "due_date": today, "rrule": "FREQ=DAILY",
				"repeat_mode": "schedule"})
			got := exactly[wire.Task](t, u.do(http.MethodPost, path("tasks", task.ShortID, "skip"), ""))
			require.NotNil(t, got.DueDate)
			assert.Equal(t, addDays(t, today, 1), *got.DueDate)
			assert.Nil(t, got.CompletedAt)
			events := u.events(t, task)
			require.Equal(t, []string{"skipped"}, kinds(events), "a skip is recorded as a skip, never a completion")
			require.NotNil(t, events[0].OccurrenceDate)
			assert.Equal(t, today, *events[0].OccurrenceDate)
		},
		"POST /api/v1/tasks/{ref}/move": func(t *testing.T) {
			to := u.newProject(t, unique("Destination"))
			task := u.newTask(t, map[string]any{"title": unique("Moved")})
			moved := exactly[wire.MoveResult](t, u.do(http.MethodPost, path("tasks", task.ShortID, "move"),
				map[string]string{"project_id": to.ID.String()}))
			assert.Equal(t, to.ID, moved.Task.ProjectID)
			assert.Equal(t, []string{}, moved.RemovedLabels)
			assert.Equal(t, to.ID, u.task(t, task).ProjectID)
		},
		"PUT /api/v1/tasks/{ref}/labels": func(t *testing.T) {
			l := u.newLabel(t, personal, unique("set"))
			task := u.newTask(t, map[string]any{"title": unique("Labelled")})
			got := exactly[wire.Task](t, u.do(http.MethodPut, path("tasks", task.ShortID, "labels"),
				map[string]any{"label_ids": []uuid.UUID{l.ID}}))
			assert.Equal(t, []string{l.Name}, got.Labels)
			assert.Equal(t, []uuid.UUID{l.ID}, got.LabelIDs)
			assert.Equal(t, []string{l.Name}, u.task(t, task).Labels)
		},
		"GET /api/v1/tasks/{ref}/events": func(t *testing.T) {
			task := u.newTask(t, map[string]any{"title": unique("History")})
			exactly[wire.Task](t, u.do(http.MethodPost, path("tasks", task.ShortID, "complete"), ""))
			events := listOf[wire.TaskEvent](t, u.do(http.MethodGet, path("tasks", task.ShortID, "events"), nil))
			require.Len(t, events, 1)
			assert.Equal(t, task.ID, events[0].TaskID)
			assert.Equal(t, "completed", events[0].Kind)
		},
		"GET /api/v1/tasks/{ref}/record": func(t *testing.T) {
			today := u.me(t).Today
			task := u.newTask(t, map[string]any{"title": unique("Counted"), "due_date": today, "rrule": "FREQ=DAILY",
				"repeat_mode": "schedule"})
			exactly[wire.Task](t, u.do(http.MethodPost, path("tasks", task.ShortID, "complete"), ""))
			exactly[wire.Task](t, u.do(http.MethodPost, path("tasks", task.ShortID, "skip"), ""))
			got := exactly[wire.TrackRecord](t, u.do(http.MethodGet, path("tasks", task.ShortID, "record"), nil))
			window := wire.RecordWindow{From: today, Done: 1, Skipped: 1}
			assert.Equal(t, wire.TrackRecord{TaskID: task.ID, Today: today, Since: today, SinceReason: wire.SinceCreated,
				Last30: window, Last365: window, LastDone: &today, Recent: []wire.RecordMark{
					{Date: today, Outcome: wire.OutcomeDone}, {Date: addDays(t, today, 1), Outcome: wire.OutcomeSkipped}}}, got)

			oneOff := u.newTask(t, map[string]any{"title": unique("Once")})
			u.do(http.MethodGet, path("tasks", oneOff.ShortID, "record"), nil).requireError(t, http.StatusBadRequest,
				"VALIDATION_ERROR", "Only a repeating task has a track record")
		},

		"GET /api/v1/tasks/{ref}/comments": func(t *testing.T) {
			task := u.newTask(t, map[string]any{"title": unique("Discussed")})
			c := u.newComment(t, task, "listed")
			assert.Equal(t, []wire.Comment{c}, listOf[wire.Comment](t, u.do(http.MethodGet, path("tasks", task.ShortID, "comments"), nil)))
		},
		"POST /api/v1/tasks/{ref}/comments": func(t *testing.T) {
			task := u.newTask(t, map[string]any{"title": unique("Discussed")})
			c := exactly[wire.Comment](t, u.do(http.MethodPost, path("tasks", task.ShortID, "comments"), map[string]string{"body": "made"}))
			assert.Equal(t, task.ID, c.TaskID)
			assert.Equal(t, "made", c.Body)
			assert.Equal(t, []wire.Comment{c}, listOf[wire.Comment](t, u.do(http.MethodGet, path("tasks", task.ShortID, "comments"), nil)))
		},
		"PATCH /api/v1/comments/{id}": func(t *testing.T) {
			task := u.newTask(t, map[string]any{"title": unique("Discussed")})
			c := u.newComment(t, task, "before")
			got := exactly[wire.Comment](t, u.do(http.MethodPatch, path("comments", c.ID.String()), map[string]string{"body": "after"}))
			assert.Equal(t, c.ID, got.ID)
			assert.Equal(t, "after", got.Body)
			assert.Equal(t, []wire.Comment{got}, listOf[wire.Comment](t, u.do(http.MethodGet, path("tasks", task.ShortID, "comments"), nil)))
		},
		"DELETE /api/v1/comments/{id}": func(t *testing.T) {
			task := u.newTask(t, map[string]any{"title": unique("Discussed")})
			c := u.newComment(t, task, "doomed")
			noContent(t, u.do(http.MethodDelete, path("comments", c.ID.String()), nil))
			assert.Empty(t, listOf[wire.Comment](t, u.do(http.MethodGet, path("tasks", task.ShortID, "comments"), nil)))
		},

		"GET /api/v1/filters": func(t *testing.T) {
			f := u.newFilter(t, unique("Listed"), "priority = 1")
			assert.Contains(t, listOf[wire.SavedFilter](t, u.do(http.MethodGet, path("filters")+"?limit=1000", nil)), f)
		},
		"POST /api/v1/filters": func(t *testing.T) {
			name := unique("Created")
			f := exactly[wire.SavedFilter](t, u.do(http.MethodPost, path("filters"), map[string]string{"name": name, "where": "priority = 1"}))
			assert.Equal(t, name, f.Name)
			assert.Equal(t, "priority = 1", f.Where)
			assert.Equal(t, f, exactly[wire.SavedFilter](t, u.do(http.MethodGet, path("filters", f.ID.String()), nil)))
		},
		"POST /api/v1/filters/validate": func(t *testing.T) {
			ok := exactly[wire.FilterValidation](t, u.do(http.MethodPost, path("filters", "validate"), map[string]string{"where": "title ILIKE '%x%'"}))
			assert.True(t, ok.Valid)
			assert.Nil(t, ok.Error)
			bad := exactly[wire.FilterValidation](t, u.do(http.MethodPost, path("filters", "validate"), map[string]string{"where": "pg_sleep(1) IS NULL"}))
			assert.False(t, bad.Valid)
			require.NotNil(t, bad.Error)
			assert.Equal(t, "not_allowed", bad.Error.Kind)
		},
		// Reporting is off in this server (reports_test.go has it on), so
		// each route shows its own handler by what it refuses first.
		"POST /api/v1/feedback": func(t *testing.T) {
			env := u.do(http.MethodPost, path("feedback"), map[string]string{"kind": "praise", "message": "x"}).
				requireError(t, http.StatusBadRequest, "VALIDATION_ERROR", "The feedback is not valid.")
			assert.Equal(t, map[string][]string{"kind": {`must be "bug" or "idea"`}}, env.Error.Fields)
			u.do(http.MethodPost, path("feedback"), map[string]string{"kind": "bug", "message": "x"}).
				requireError(t, http.StatusServiceUnavailable, "UNKNOWN_ERROR", "Reports are turned off on this server.")
		},
		"POST /api/internal/images": func(t *testing.T) {
			image := u.upload(t)
			assert.NotEqual(t, uuid.Nil, image.ID)
		},
		"GET /api/internal/images/{id}": func(t *testing.T) {
			u.checkImage(t, u.upload(t))
		},
		"POST /api/internal/errors": func(t *testing.T) {
			env := u.do(http.MethodPost, "/api/internal/errors", map[string]string{"kind": "x", "name": "", "message": "",
				"stack": "", "screen": "", "layout": "", "reference": ""}).
				requireError(t, http.StatusBadRequest, "VALIDATION_ERROR", "The report is not valid.")
			assert.Equal(t, map[string][]string{"kind": {`must be "error", "rejection" or "render"`}}, env.Error.Fields)
		},
		"GET /api/v1/filters/{id}": func(t *testing.T) {
			f := u.newFilter(t, unique("Got"), "priority = 2")
			assert.Equal(t, f, exactly[wire.SavedFilter](t, u.do(http.MethodGet, path("filters", f.ID.String()), nil)))
		},
		"PATCH /api/v1/filters/{id}": func(t *testing.T) {
			f := u.newFilter(t, unique("Old"), "priority = 1")
			name := unique("New")
			got := exactly[wire.SavedFilter](t, u.do(http.MethodPatch, path("filters", f.ID.String()),
				map[string]string{"name": name, "where": "priority = 3"}))
			assert.Equal(t, f.ID, got.ID)
			assert.Equal(t, name, got.Name)
			assert.Equal(t, "priority = 3", got.Where)
			assert.Equal(t, got, exactly[wire.SavedFilter](t, u.do(http.MethodGet, path("filters", f.ID.String()), nil)))
		},
		"DELETE /api/v1/filters/{id}": func(t *testing.T) {
			f := u.newFilter(t, unique("Doomed"), "priority = 1")
			noContent(t, u.do(http.MethodDelete, path("filters", f.ID.String()), nil))
			u.do(http.MethodGet, path("filters", f.ID.String()), nil).requireError(t, http.StatusNotFound, "NOT_FOUND")
			u.do(http.MethodGet, path("tasks")+"?filter_id="+f.ID.String(), nil).requireError(t, http.StatusNotFound, "NOT_FOUND")
		},
	}
}

// Every route's success path, over HTTP, through the whole server. Other
// tests hold each route to what stands in front of it; this one holds it
// to its own handler, so that no route can be wired to another route's
// handler unnoticed: each case asserts what only its handler does, the
// type of its answer member for member and its effect read back through
// another route. Wired to another handler, GET /filters/{id} would answer
// 404 for a saved filter, PATCH /labels/{id} could not rename a label, and
// a skip would be recorded as a completion. A route added to the table
// without a case here fails the test.
func TestEveryRouteDoesItsOwnWork(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cases := routeCases(e, e.user())
	for _, r := range api.Routes() {
		key := r.Method + " " + r.Path
		c, ok := cases[key]
		if !assert.True(t, ok, "%s has no case: add one that asserts what only its handler does", key) {
			continue
		}
		t.Run(key, c)
	}
	assert.Len(t, cases, len(api.Routes()), "a case names a route the table does not have")
}

// deadlineRecorder is an http.RoundTripper that records, by path, how long
// each request to identity had left before its context's deadline.
type deadlineRecorder struct {
	mu   sync.Mutex
	left map[string][]time.Duration
}

func (d *deadlineRecorder) RoundTrip(r *http.Request) (*http.Response, error) {
	left := time.Duration(-1)
	if deadline, ok := r.Context().Deadline(); ok {
		left = time.Until(deadline)
	}
	d.mu.Lock()
	d.left[r.URL.Path] = append(d.left[r.URL.Path], left)
	d.mu.Unlock()
	return http.DefaultTransport.RoundTrip(r)
}

// The sign-in routes have a deadline of their own, 30 seconds, longer than
// the 15 auth gives the code exchange; under the API's 10 an exchange that
// took identity 11 seconds would fail the sign-in with 503. The exchange's
// request to identity is where the deadline shows: it has its 15 seconds,
// not the 10 an API route would leave it.
func TestSignInHasItsOwnDeadline(t *testing.T) {
	t.Parallel()
	e := newEnvNoServer(t)
	rec := &deadlineRecorder{left: map[string][]time.Duration{}}
	e.h = api.Handler(ops.New(e.pool), auth.New(e.cfg, e.pool, &http.Client{Transport: rec}), e.cfg)
	e.signIn(t, "Ada", "UTC")
	rec.mu.Lock()
	defer rec.mu.Unlock()
	exchange := rec.left["/oauth/token"]
	require.Len(t, exchange, 1, "one call to the token endpoint, the code exchange: %v", rec.left)
	assert.Greater(t, exchange[0], 12*time.Second, "the code exchange was cut short by the request's deadline")
	assert.LessOrEqual(t, exchange[0], 15*time.Second, "the exchange's own bound")
}

// A where of exactly the parser's 2,000 bytes passes the handler, and the
// filter judges it; one byte more is the handler's refusal, naming the
// limit.
func TestWhereOfExactlyTheLimit(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	u := e.user()
	task := u.newTask(t, map[string]any{"title": "x"})
	where := strings.Repeat(" ", 1996) + "true"
	require.Len(t, where, 2000)
	list := listOf[wire.Task](t, u.do(http.MethodGet, path("tasks")+"?"+url.Values{"where": {where}}.Encode(), nil))
	require.Len(t, list, 1)
	assert.Equal(t, task.ID, list[0].ID)

	env := u.do(http.MethodGet, path("tasks")+"?"+url.Values{"where": {" " + where}}.Encode(), nil).
		requireError(t, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid request parameters")
	assert.Equal(t, []string{"where must be at most 2000 bytes"}, env.Error.Fields["where"])
}
