package api_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/eswan18/gray/api/wire"
)

// GET /api/v1/tasks takes q, a title search: each user finds their own
// tasks only, q is checked like any parameter, and it cannot be given
// twice or with where or filter_id.
func TestTaskListTakesQ(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	a, b := e.user(), e.sessionClient()
	var task wire.Task
	a.mustDo(t, http.MethodPost, path("tasks"), map[string]string{"title": "Pay 50% deposit"}, &task)
	b.mustDo(t, http.MethodPost, path("tasks"), map[string]string{"title": "B pays 50% too"}, &task)
	a.mustDo(t, http.MethodPost, path("tasks"), map[string]string{"title": "Pay 50 dollars"}, &task)

	titles := func(c *client, q string) []string {
		t.Helper()
		var list []wire.Task
		c.mustDo(t, http.MethodGet, path("tasks")+"?"+url.Values{"q": {q}}.Encode(), nil, &list)
		out := []string{}
		for _, task := range list {
			out = append(out, task.Title)
		}
		return out
	}
	assert.Equal(t, []string{"Pay 50% deposit"}, titles(a, "50%"))
	assert.Equal(t, []string{"B pays 50% too"}, titles(b, "50%"))
	assert.ElementsMatch(t, []string{"Pay 50% deposit", "Pay 50 dollars"}, titles(a, "pay"))
	assert.Empty(t, titles(a, "too"))

	for target, fields := range map[string][]string{
		"?q=":                                {"q"},
		"?q=%20%20":                          {"q"},
		"?q=" + strings.Repeat("x", 101):     {"q"},
		"?q=a%00b":                           {"q"},
		"?q=a&q=b":                           {"q"},
		"?q=a&where=true":                    {"q", "where"},
		"?q=a&where=":                        {"q", "where"},
		"?q=a&filter_id=" + task.ID.String(): {"q", "filter_id"},
	} {
		env := a.do(http.MethodGet, path("tasks")+target, nil).requireError(t, http.StatusBadRequest, "VALIDATION_ERROR")
		got := []string{}
		for field := range env.Error.Fields {
			got = append(got, field)
		}
		assert.ElementsMatch(t, fields, got, target)
	}
}

// The search narrowed to a project (web phase 2 design 6.7) is the task
// list's project_id beside q or where: each keeps only that project's
// tasks, and a project the caller cannot see, another user's or one that
// never was, is 404 for both, as a project's home is.
func TestTaskListScopesQAndWhereToAProject(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	a, b := e.user(), e.sessionClient()
	work := a.newProject(t, "Work")
	a.newTask(t, map[string]any{"title": "Pay rent"})
	a.newTask(t, map[string]any{"title": "Pay invoice", "project_id": work.ID})
	b.newTask(t, map[string]any{"title": "Pay B's"})

	titles := func(c *client, params url.Values) []string {
		t.Helper()
		var list []wire.Task
		c.mustDo(t, http.MethodGet, path("tasks")+"?"+params.Encode(), nil, &list)
		out := []string{}
		for _, task := range list {
			out = append(out, task.Title)
		}
		return out
	}
	scoped := work.ID.String()
	assert.ElementsMatch(t, []string{"Pay rent", "Pay invoice"}, titles(a, url.Values{"q": {"pay"}}))
	assert.Equal(t, []string{"Pay invoice"}, titles(a, url.Values{"q": {"pay"}, "project_id": {scoped}}))
	assert.Equal(t, []string{"Pay invoice"},
		titles(a, url.Values{"where": {"completed_at IS NULL"}, "project_id": {scoped}}))

	for _, params := range []url.Values{{"q": {"pay"}}, {"where": {"true"}}} {
		params.Set("project_id", scoped)
		b.do(http.MethodGet, path("tasks")+"?"+params.Encode(), nil).requireError(t, http.StatusNotFound, "NOT_FOUND")
		params.Set("project_id", b.me(t).PersonalProjectID.String())
		a.do(http.MethodGet, path("tasks")+"?"+params.Encode(), nil).requireError(t, http.StatusNotFound, "NOT_FOUND")
	}
}
