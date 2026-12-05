package api_test

import (
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/webwire"
	"github.com/eswan18/gray/api/wire"
)

// homePath is the web app's home screen, outside /api/v1: the web app's
// own route, not the public API (web design 8.2).
const homePath = "/api/internal/home"

// GET /api/internal/home is a user route like any other: a browser session
// and a bearer token with gray:read both read it, nobody else does, and it
// takes no query string. serve checks what every answer holds, no-store
// among it.
func TestHomeRoute(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	browser := e.sessionClient()
	keys := func(h webwire.Home) []string {
		var out []string
		for _, s := range h.Sections {
			out = append(out, s.Key)
		}
		return out
	}

	home := exactly[webwire.Home](t, browser.do(http.MethodGet, homePath, nil))
	assert.Equal(t, []string{"overdue", "today", "ready", "coming_up"}, keys(home))
	assert.Equal(t, browser.me(t).Today, home.Today)
	assert.Equal(t, "no-store", browser.do(http.MethodGet, homePath, nil).Header.Get("Cache-Control"))

	reader := e.bearerClient("gray:read")
	home = exactly[webwire.Home](t, reader.do(http.MethodGet, homePath, nil))
	require.Len(t, home.Sections, 4)

	browser.do(http.MethodGet, homePath+"?x=1", nil).requireError(t, http.StatusBadRequest, "VALIDATION_ERROR")
	e.anon().do(http.MethodGet, homePath, nil).requireError(t, http.StatusUnauthorized, "UNAUTHORIZED")
	e.bearerClient("gray:write").do(http.MethodGet, homePath, nil).requireError(t, http.StatusForbidden, "UNAUTHORIZED")
}

// GET /api/internal/projects/{id}/home is a user route like the home: a
// browser session and a bearer token with gray:read both read it, nobody
// else does, and it takes no query string. Its answer has every member,
// the project's and each section's included, and arrays never null. A
// project the caller cannot see, another user's or a deleted one, is 404
// as one that never was, and so is an id that is not a UUID in its usual
// form.
func TestProjectHomeRoute(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	browser := e.sessionClient()
	personal := browser.me(t).PersonalProjectID
	target := "/api/internal/projects/" + personal.String() + "/home"

	resp := browser.do(http.MethodGet, target, nil)
	home := exactly[webwire.ProjectHome](t, resp)
	assert.Equal(t, "no-store", resp.Header.Get("Cache-Control"))
	assert.Equal(t, browser.me(t).Today, home.Today)
	assert.Equal(t, personal, home.Project.ID)
	assert.True(t, home.Project.IsPersonal)
	var raw struct {
		Project  map[string]json.RawMessage   `json:"project"`
		Sections []map[string]json.RawMessage `json:"sections"`
	}
	require.NoError(t, json.Unmarshal(resp.Body, &raw))
	assert.ElementsMatch(t, []string{"id", "name", "is_personal", "created_at", "updated_at"}, slices.Collect(maps.Keys(raw.Project)))
	require.Len(t, raw.Sections, 5)
	for _, s := range raw.Sections {
		assert.ElementsMatch(t, []string{"key", "name", "sql", "count", "limit", "tasks", "hide_when_empty", "group_by_day", "days"},
			slices.Collect(maps.Keys(s)))
		assert.Equal(t, "[]", string(s["tasks"]))
		assert.Equal(t, "[]", string(s["days"]))
	}
	var keys []string
	for _, s := range home.Sections {
		keys = append(keys, s.Key)
	}
	assert.Equal(t, []string{"overdue", "today", "ready", "coming_up", "later"}, keys)

	reader := e.bearerClient("gray:read")
	readersOwn := reader.me(t).PersonalProjectID
	home = exactly[webwire.ProjectHome](t, reader.do(http.MethodGet, "/api/internal/projects/"+readersOwn.String()+"/home", nil))
	require.Len(t, home.Sections, 5)

	// Another user's project, and a deleted one, are not found, as an id
	// that names nothing is.
	reader.do(http.MethodGet, target, nil).requireError(t, http.StatusNotFound, "NOT_FOUND")
	var doomed wire.Project
	browser.mustDo(t, http.MethodPost, path("projects"), map[string]string{"name": "doomed"}, &doomed)
	noContent(t, browser.do(http.MethodDelete, path("projects", doomed.ID.String()), nil))
	browser.do(http.MethodGet, "/api/internal/projects/"+doomed.ID.String()+"/home", nil).
		requireError(t, http.StatusNotFound, "NOT_FOUND")
	for _, id := range append([]string{uuid.NewString(), "x"}, otherForms(personal)...) {
		browser.do(http.MethodGet, "/api/internal/projects/"+id+"/home", nil).requireError(t, http.StatusNotFound, "NOT_FOUND")
	}

	browser.do(http.MethodGet, target+"?x=1", nil).requireError(t, http.StatusBadRequest, "VALIDATION_ERROR")
	e.anon().do(http.MethodGet, target, nil).requireError(t, http.StatusUnauthorized, "UNAUTHORIZED")
	e.bearerClient("gray:write").do(http.MethodGet, target, nil).requireError(t, http.StatusForbidden, "UNAUTHORIZED")
}
