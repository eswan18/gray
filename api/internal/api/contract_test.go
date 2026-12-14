package api_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/api"
	"github.com/eswan18/gray/api/internal/webwire"
	"github.com/eswan18/gray/api/wire"
)

// otherForms are spellings of id that uuid.Parse also reads, and that the
// API does not: 32 hex digits, braces, and a URN.
func otherForms(id uuid.UUID) []string {
	s := id.String()
	return []string{strings.ReplaceAll(s, "-", ""), "{" + s + "}", "urn:uuid:" + s}
}

// An id names something only in its usual 36-character form. Every other
// spelling uuid.Parse reads names nothing: in a path it is NOT_FOUND, as a
// well-formed id that names nothing is, and in project_id or filter_id it
// is the caller's mistake on that parameter. So each thing has one URL, and
// what the API answers does not depend on how a client spells an id. The
// objects named here exist and are the caller's own.
func TestOnlyAnIDsUsualFormNamesIt(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	u := e.user()
	var project wire.Project
	u.mustDo(t, http.MethodPost, path("projects"), map[string]string{"name": "p"}, &project)
	var label wire.Label
	u.mustDo(t, http.MethodPost, path("projects", project.ID.String(), "labels"), map[string]string{"name": "l"}, &label)
	var filter wire.SavedFilter
	u.mustDo(t, http.MethodPost, path("filters"), map[string]string{"name": "f", "where": "true"}, &filter)
	var task wire.Task
	u.mustDo(t, http.MethodPost, path("tasks"), map[string]any{"title": "t", "project_id": project.ID}, &task)
	var comment wire.Comment
	u.mustDo(t, http.MethodPost, path("tasks", task.ShortID, "comments"), map[string]string{"body": "c"}, &comment)

	// An account's access, which only an owner names.
	o, owner := newOwnedEnv(t)
	o.sessionClient().do(http.MethodPost, "/api/internal/access/mine", `{}`)
	access := listOf[webwire.AccountAccess](t, owner.do(http.MethodGet, "/api/internal/access", nil))
	require.Len(t, access, 1)

	// Each route with an id in its path, with each other form of the id of
	// the thing it names.
	ids := map[string]uuid.UUID{
		"/api/v1/projects/": project.ID, "/api/v1/labels/": label.ID,
		"/api/v1/filters/": filter.ID, "/api/v1/comments/": comment.ID,
		"/api/internal/images/":   u.upload(t).ID,
		"/api/internal/projects/": project.ID, "/api/internal/access/": access[0].ID,
	}
	bodies := map[string]any{http.MethodPatch: `{}`, http.MethodPost: `{"name":"x"}`}
	checked := 0
	for _, route := range api.Routes() {
		if !strings.Contains(route.Path, "{id}") {
			continue
		}
		var id uuid.UUID
		for prefix, v := range ids {
			if strings.HasPrefix(route.Path, prefix) {
				id = v
			}
		}
		require.NotEqual(t, uuid.Nil, id, "no id for %s", route.Path)
		c, body := u, bodies[route.Method]
		if route.Access == api.Owner {
			c, body = owner, `{"decision":"approve"}`
		}
		for _, form := range otherForms(id) {
			target := strings.ReplaceAll(route.Path, "{id}", form)
			c.do(route.Method, target, body).requireError(t, http.StatusNotFound, "NOT_FOUND")
			checked++
		}
	}
	assert.Equal(t, 15*3, checked, "every route with an id, in each other form")
	assert.Equal(t, access, listOf[webwire.AccountAccess](t, owner.do(http.MethodGet, "/api/internal/access", nil)),
		"no decision was made")

	// Each is still there, unchanged, by its usual form.
	var gotProject wire.Project
	u.mustDo(t, http.MethodGet, path("projects", project.ID.String()), nil, &gotProject)
	assert.Equal(t, project, gotProject)
	var labels []wire.Label
	u.mustDo(t, http.MethodGet, path("projects", project.ID.String(), "labels"), nil, &labels)
	assert.Equal(t, []wire.Label{label}, labels)
	var gotFilter wire.SavedFilter
	u.mustDo(t, http.MethodGet, path("filters", filter.ID.String()), nil, &gotFilter)
	assert.Equal(t, filter, gotFilter)
	var comments []wire.Comment
	u.mustDo(t, http.MethodGet, path("tasks", task.ShortID, "comments"), nil, &comments)
	assert.Equal(t, []wire.Comment{comment}, comments)

	// The ids a task list takes as parameters.
	for name, id := range map[string]uuid.UUID{"project_id": project.ID, "filter_id": filter.ID} {
		var tasks []wire.Task
		u.mustDo(t, http.MethodGet, path("tasks")+"?"+name+"="+id.String(), nil, &tasks)
		assert.Len(t, tasks, 1, name)
		for _, form := range otherForms(id) {
			env := u.do(http.MethodGet, path("tasks")+"?"+name+"="+url.QueryEscape(form), nil).
				requireError(t, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid request parameters")
			assert.Equal(t, map[string][]string{name: {name + " must be a UUID"}}, env.Error.Fields, form)
		}
	}
}

// bodyFor is a body each route accepts, so that a refusal of anything
// else about the request is not its body's.
var bodyFor = map[string]string{
	"PATCH /api/v1/me":                  `{}`,
	"POST /api/v1/projects":             `{"name":"x"}`,
	"PATCH /api/v1/projects/{id}":       `{}`,
	"POST /api/v1/projects/{id}/labels": `{"name":"x"}`,
	"PATCH /api/v1/labels/{id}":         `{}`,
	"POST /api/v1/tasks":                `{"title":"x"}`,
	"PATCH /api/v1/tasks/{ref}":         `{}`,
	"POST /api/v1/tasks/{ref}/complete": `{}`,
	"POST /api/v1/tasks/{ref}/skip":     `{}`,
	"POST /api/v1/tasks/{ref}/move":     `{"project_id":"` + uuid.Nil.String() + `"}`,
	"PUT /api/v1/tasks/{ref}/labels":    `{"label_ids":[]}`,
	"POST /api/v1/tasks/{ref}/comments": `{"body":"x"}`,
	"PATCH /api/v1/comments/{id}":       `{}`,
	"POST /api/v1/filters":              `{"name":"x","where":"true"}`,
	"POST /api/v1/filters/validate":     `{"where":"true"}`,
	"PATCH /api/v1/filters/{id}":        `{}`,
	"POST /api/v1/feedback":             `{"kind":"bug","message":"x"}`,
	"POST /api/internal/images":         `{"data":"x"}`,
	"GET /api/internal/images/{id}":     "",
	"POST /api/internal/errors": `{"kind":"error","name":"","message":"","stack":"","screen":"","layout":"",` +
		`"reference":""}`,
	"POST /api/internal/session/renew":        ``,
	"POST /api/v1/logout":                     ``,
	"DELETE /api/v1/projects/{id}":            ``,
	"DELETE /api/v1/labels/{id}":              ``,
	"DELETE /api/v1/tasks/{ref}":              ``,
	"POST /api/v1/tasks/{ref}/reopen":         ``,
	"DELETE /api/v1/comments/{id}":            ``,
	"DELETE /api/v1/filters/{id}":             ``,
	"GET /api/v1/config":                      ``,
	"GET /api/v1/me":                          ``,
	"GET /api/v1/projects":                    ``,
	"GET /api/v1/projects/{id}":               ``,
	"GET /api/v1/projects/{id}/labels":        ``,
	"GET /api/v1/tasks":                       ``,
	"GET /api/v1/tasks/{ref}":                 ``,
	"GET /api/v1/tasks/{ref}/events":          ``,
	"GET /api/v1/tasks/{ref}/record":          ``,
	"GET /api/v1/tasks/{ref}/comments":        ``,
	"GET /api/v1/filters":                     ``,
	"GET /api/v1/filters/{id}":                ``,
	"GET /api/internal/home":                  ``,
	"GET /api/internal/projects/{id}/home":    ``,
	"GET /api/internal/access/mine":           ``,
	"POST /api/internal/access/mine":          `{"note":"x"}`,
	"GET /api/internal/access":                ``,
	"POST /api/internal/access/{id}/decision": `{"decision":"approve"}`,
}

// Every route refuses a query parameter it does not take, and every route
// that is sent a body refuses a member it does not know, before it does any
// work: with ids that name nothing, it is the 400 that answers, not the
// 404. The probe, which takes any query string, such as an uptime checker's
// cache-buster, and the sign-in routes, which identity and the browser send
// their own parameters to, are left out; so are bodies on reads, which no
// read takes. So are the MCP server's two routes: /mcp reads JSON-RPC,
// whose messages the SDK checks, and its metadata is a public document,
// which any query leaves as it is.
func TestEveryRouteRefusesWhatItDoesNotTake(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	u := e.user()
	// The access routes need a browser session, an owner's for the
	// owners' routes.
	_, owner := newOwnedEnv(t)
	checked := 0
	for _, route := range api.Routes() {
		key := route.Method + " " + route.Path
		if route.Access == api.SignIn || route.Access == api.MCP ||
			route.Path == "/api/live" || route.Path == "/.well-known/oauth-protected-resource/mcp" {
			continue
		}
		t.Run(key, func(t *testing.T) {
			body, known := bodyFor[key]
			require.True(t, known, "bodyFor has no body for %s", key)
			c := u
			switch route.Access {
			case api.User:
			case api.Applicant, api.Owner:
				c = owner
			default:
				c = e.anon()
			}
			send := func(target, body string) *response {
				if body == "" {
					return c.do(route.Method, target, nil)
				}
				return c.do(route.Method, target, body)
			}
			target := concrete(route.Path)

			env := send(target+"?x=1", body).requireError(t, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid request parameters")
			assert.Contains(t, env.Error.Fields, "x")
			checked++
			if route.Method == http.MethodGet {
				return
			}
			unknown := `{"x":1}`
			if strings.HasPrefix(body, "{") && body != `{}` {
				unknown = body[:len(body)-1] + `,"x":1}`
			}
			send(target, unknown).requireError(t, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid request body")
			checked++
		})
	}
	writes := 0
	for key := range bodyFor {
		if !strings.HasPrefix(key, "GET ") {
			writes++
		}
	}
	assert.Equal(t, len(bodyFor)+writes, checked, "every route's query, and every write's body, and no other")
}
