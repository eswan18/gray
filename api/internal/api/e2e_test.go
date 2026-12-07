package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/auth"
	"github.com/eswan18/gray/api/internal/auth/idptest"
	"github.com/eswan18/gray/api/wire"
)

var update = flag.Bool("update", false, "rewrite the golden files")

// signIn signs a browser in through /oauth/login, the stub identity and
// /oauth/callback, as a person would, and returns a client holding the
// session cookie the callback set.
func (e *env) signIn(t *testing.T, username, tz string) *client {
	t.Helper()
	sub := idptest.NewSub()
	e.idp.SignInAs(sub, username)
	login := e.anon().do(http.MethodGet, "/oauth/login?"+url.Values{"tz": {tz}, "returnUrl": {"/tasks"}}.Encode(), nil)
	require.Equal(t, http.StatusTemporaryRedirect, login.Code, "%s", login.Body)
	back := e.idp.Authorize(t, login.Header.Get("Location"))
	require.True(t, strings.HasPrefix(back, appBase+"/oauth/callback?"), back)

	req := httptest.NewRequest(http.MethodGet, back, nil)
	for _, c := range login.rec.Result().Cookies() {
		if c.MaxAge >= 0 {
			req.AddCookie(&http.Cookie{Name: c.Name, Value: c.Value})
		}
	}
	cb := e.serve(req)
	require.Equal(t, http.StatusTemporaryRedirect, cb.Code, "%s", cb.Body)
	assert.Equal(t, appBase+"/tasks", cb.Header.Get("Location"))
	names := auth.CookieNames(e.cfg)
	var token, account string
	var refresh bool
	for _, c := range cb.rec.Result().Cookies() {
		switch c.Name {
		case names.Token:
			token = c.Value
		case names.RefreshToken:
			refresh = c.Value != ""
		case names.Account:
			account = c.Value
		}
	}
	require.NotEmpty(t, token, "the callback set no session")
	assert.True(t, refresh, "the callback set no refresh token")
	assert.NotEmpty(t, account, "the callback set no account cookie")
	return &client{e: e, kind: session, sub: sub, token: token, account: account}
}

// path joins segments into an API path.
func path(segments ...string) string { return "/api/v1/" + strings.Join(segments, "/") }

func (c *client) mustDo(t *testing.T, method, target string, body, into any) {
	t.Helper()
	c.do(method, target, body).decode(t, into)
}

func addDays(t *testing.T, d wire.Date, n int) wire.Date {
	t.Helper()
	moved, err := wire.NewDate(d.Time().AddDate(0, 0, n).Date())
	require.NoError(t, err)
	return moved
}

func titles(tasks []wire.Task) []string {
	out := []string{}
	for _, task := range tasks {
		out = append(out, task.Title)
	}
	return out
}

// A person signs in with the browser and uses every part of the API: a
// project, a label, tasks, a list by where and by a saved filter, a
// repeating task completed and reopened, a move, labels set exactly,
// comments by short id, history, edits that tell absent from null, soft
// deletes and signing out. The same person's CLI token reaches the same
// account.
func TestEndToEnd(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.signIn(t, "Ada", "America/Chicago")

	var me wire.User
	ada.mustDo(t, http.MethodGet, path("me"), nil, &me)
	require.NotNil(t, me.DisplayName)
	assert.Equal(t, "Ada", *me.DisplayName)
	assert.Equal(t, "America/Chicago", me.Timezone, "the browser's zone, from the sign-in")
	today := me.Today
	personal := me.PersonalProjectID.String()

	var work wire.Project
	ada.mustDo(t, http.MethodPost, path("projects"), map[string]string{"name": "Work"}, &work)
	var urgent wire.Label
	ada.mustDo(t, http.MethodPost, path("projects", work.ID.String(), "labels"), map[string]string{"name": "urgent"}, &urgent)

	var report, water, someday wire.Task
	ada.mustDo(t, http.MethodPost, path("tasks"), map[string]any{"title": "Write report", "project_id": work.ID,
		"priority": 1, "due_date": addDays(t, today, 1), "label_ids": []uuid.UUID{urgent.ID}}, &report)
	assert.Equal(t, []string{"urgent"}, report.Labels)
	ada.mustDo(t, http.MethodPost, path("tasks"), map[string]any{"title": "Water plants", "due_date": today,
		"rrule": "FREQ=DAILY", "repeat_mode": "schedule"}, &water)
	ada.mustDo(t, http.MethodPost, path("tasks"), map[string]any{"title": "Someday", "description": "d"}, &someday)
	assert.Equal(t, personal, water.ProjectID.String())
	// Each as it is now, all three made: a short id read as its task was
	// made can be shared by a task made after it, which lengthens it, and
	// the one read before then names both.
	for _, task := range []*wire.Task{&report, &water, &someday} {
		ada.mustDo(t, http.MethodGet, path("tasks", task.ID.String()), nil, task)
	}
	assert.Regexp(t, `^[0-9a-f]{4,32}$`, water.ShortID)

	// Lists: by where, by where and project, by a saved filter.
	var tasks []wire.Task
	ada.mustDo(t, http.MethodGet, path("tasks")+"?"+url.Values{"where": {"priority = 1"}}.Encode(), nil, &tasks)
	assert.Equal(t, []string{"Write report"}, titles(tasks))
	ada.mustDo(t, http.MethodGet, path("tasks")+"?"+url.Values{"where": {"true"}, "project_id": {work.ID.String()}}.Encode(), nil, &tasks)
	assert.Equal(t, []string{"Write report"}, titles(tasks))
	ada.mustDo(t, http.MethodGet, path("tasks")+"?"+url.Values{"where": {"true"}, "sort": {"title"}, "limit": {"2"}}.Encode(), nil, &tasks)
	assert.Equal(t, []string{"Someday", "Water plants"}, titles(tasks))
	ada.mustDo(t, http.MethodGet, path("tasks")+"?where=true&limit=0", nil, &tasks)
	assert.Len(t, tasks, 3, "limit=0 is the default page")

	var saved wire.SavedFilter
	ada.mustDo(t, http.MethodPost, path("filters"), map[string]string{"name": "P1", "where": "priority = 1"}, &saved)
	ada.mustDo(t, http.MethodGet, path("tasks")+"?filter_id="+saved.ID.String(), nil, &tasks)
	assert.Equal(t, []string{"Write report"}, titles(tasks))
	var validation wire.FilterValidation
	ada.mustDo(t, http.MethodPost, path("filters", "validate"), map[string]string{"where": "pg_sleep(1) IS NULL"}, &validation)
	assert.False(t, validation.Valid)
	require.NotNil(t, validation.Error)
	ada.mustDo(t, http.MethodPost, path("filters", "validate"), map[string]string{"where": "title ILIKE '%x%'"}, &validation)
	assert.True(t, validation.Valid)

	// A repeating task, completed and reopened, by its short id.
	var got wire.Task
	ada.mustDo(t, http.MethodPost, path("tasks", water.ShortID, "complete"), map[string]any{"occurrence_date": today}, &got)
	assert.Equal(t, addDays(t, today, 1), *got.DueDate)
	assert.Nil(t, got.CompletedAt)
	ada.do(http.MethodPost, path("tasks", water.ShortID, "complete"), map[string]any{"occurrence_date": today}).
		requireError(t, http.StatusBadRequest, "VALIDATION_ERROR")
	ada.mustDo(t, http.MethodPost, path("tasks", water.ShortID, "reopen"), "", &got)
	assert.Equal(t, today, *got.DueDate)
	ada.do(http.MethodPost, path("tasks", water.ShortID, "reopen"), `{}`).requireError(t, http.StatusBadRequest, "VALIDATION_ERROR")
	// A completion followed by an edit cannot be reopened.
	ada.mustDo(t, http.MethodPost, path("tasks", water.ShortID, "complete"), "", &got)
	ada.mustDo(t, http.MethodPatch, path("tasks", water.ShortID), map[string]any{"title": "Water the plants"}, &got)
	ada.do(http.MethodPost, path("tasks", water.ShortID, "reopen"), "").
		requireError(t, http.StatusConflict, "CONFLICT", "This task was edited after it was completed; reopen is no longer possible")

	// History, newest first.
	var events []wire.TaskEvent
	ada.mustDo(t, http.MethodGet, path("tasks", water.ShortID, "events"), nil, &events)
	require.Len(t, events, 3)
	assert.Equal(t, []string{"completed", "reopened", "completed"}, []string{events[0].Kind, events[1].Kind, events[2].Kind})
	assert.Equal(t, me.ID, events[0].ActorID)

	// Moving takes the labels off and says which.
	var moved wire.MoveResult
	ada.mustDo(t, http.MethodPost, path("tasks", report.ShortID, "move"), map[string]string{"project_id": personal}, &moved)
	assert.Equal(t, []string{"urgent"}, moved.RemovedLabels)
	assert.Equal(t, []string{}, moved.Task.Labels)
	assert.Equal(t, personal, moved.Task.ProjectID.String())

	// Labels, set exactly; label_ids is required.
	var home wire.Label
	ada.mustDo(t, http.MethodPost, path("projects", personal, "labels"), map[string]string{"name": "home"}, &home)
	ada.mustDo(t, http.MethodPut, path("tasks", report.ShortID, "labels"), map[string]any{"label_ids": []uuid.UUID{home.ID, home.ID}}, &got)
	assert.Equal(t, []string{"home"}, got.Labels)
	assert.Equal(t, []uuid.UUID{home.ID}, got.LabelIDs)
	for _, body := range []string{`{}`, `{"label_ids":null}`} {
		env := ada.do(http.MethodPut, path("tasks", report.ShortID, "labels"), body).requireError(t, http.StatusBadRequest, "VALIDATION_ERROR")
		assert.Contains(t, env.Error.Fields, "label_ids")
	}
	ada.mustDo(t, http.MethodGet, path("tasks", report.ShortID), nil, &got)
	assert.Equal(t, []string{"home"}, got.Labels, "a refused PUT removed nothing")
	ada.mustDo(t, http.MethodPut, path("tasks", report.ShortID, "labels"), map[string]any{"label_ids": []uuid.UUID{}}, &got)
	assert.Equal(t, []string{}, got.Labels)

	// Comments, by the task's short id.
	var comment wire.Comment
	ada.mustDo(t, http.MethodPost, path("tasks", water.ShortID, "comments"), map[string]string{"body": "watered"}, &comment)
	assert.Equal(t, water.ID, comment.TaskID)
	assert.Equal(t, me.ID, comment.AuthorID)
	var comments []wire.Comment
	ada.mustDo(t, http.MethodGet, path("tasks", water.ShortID, "comments"), nil, &comments)
	require.Len(t, comments, 1)
	ada.mustDo(t, http.MethodPatch, path("comments", comment.ID.String()), map[string]string{"body": "watered twice"}, &comment)
	assert.Equal(t, "watered twice", comment.Body)
	assert.Equal(t, http.StatusNoContent, ada.do(http.MethodDelete, path("comments", comment.ID.String()), nil).Code)
	ada.mustDo(t, http.MethodGet, path("tasks", water.ID.String(), "comments"), nil, &comments)
	assert.Empty(t, comments)

	// PATCH tells an absent member from null.
	ada.mustDo(t, http.MethodPatch, path("tasks", someday.ShortID), map[string]any{"title": "Someday soon"}, &got)
	require.NotNil(t, got.Description)
	assert.Equal(t, "d", *got.Description, "an absent member is unchanged")
	ada.mustDo(t, http.MethodPatch, path("tasks", someday.ShortID), `{"description":null}`, &got)
	assert.Nil(t, got.Description, "null clears")
	assert.Equal(t, "Someday soon", got.Title)
	ada.do(http.MethodPatch, path("tasks", someday.ShortID), `{"title":null}`).requireError(t, http.StatusBadRequest, "VALIDATION_ERROR")

	// Settings.
	ada.mustDo(t, http.MethodPatch, path("me"), map[string]string{"timezone": "Europe/Paris"}, &me)
	assert.Equal(t, "Europe/Paris", me.Timezone)
	env := ada.do(http.MethodPatch, path("me"), map[string]string{"timezone": "EST"}).requireError(t, http.StatusBadRequest, "VALIDATION_ERROR")
	assert.Equal(t, []string{"not a recognised timezone"}, env.Error.Fields["timezone"])

	// Soft deletes: gone from the API, still in the table.
	assert.Equal(t, http.StatusNoContent, ada.do(http.MethodDelete, path("tasks", someday.ShortID), nil).Code)
	env = ada.do(http.MethodGet, path("tasks", someday.ShortID), nil).requireError(t, http.StatusNotFound, "NOT_FOUND")
	assert.Contains(t, env.Error.Message, "deleted")
	var deleted bool
	require.NoError(t, e.tdb.Owner.QueryRow(context.Background(),
		`SELECT deleted_at IS NOT NULL FROM gray.tasks WHERE id = $1`, someday.ID).Scan(&deleted))
	assert.True(t, deleted, "the row is kept, marked deleted")
	assert.Equal(t, http.StatusNoContent, ada.do(http.MethodDelete, path("filters", saved.ID.String()), nil).Code)
	ada.do(http.MethodGet, path("tasks")+"?filter_id="+saved.ID.String(), nil).requireError(t, http.StatusNotFound, "NOT_FOUND")
	assert.Equal(t, http.StatusNoContent, ada.do(http.MethodDelete, path("labels", home.ID.String()), nil).Code)
	assert.Equal(t, http.StatusNoContent, ada.do(http.MethodDelete, path("projects", work.ID.String()), nil).Code)
	ada.do(http.MethodDelete, path("projects", personal), nil).requireError(t, http.StatusBadRequest, "VALIDATION_ERROR")
	var projects []wire.Project
	ada.mustDo(t, http.MethodGet, path("projects"), nil, &projects)
	require.Len(t, projects, 1)
	assert.True(t, projects[0].IsPersonal)

	// The same person's CLI token is the same account.
	cli := ada.as(bearer, "gray:read gray:write")
	var viaCLI wire.User
	cli.mustDo(t, http.MethodGet, path("me"), nil, &viaCLI)
	assert.Equal(t, me.ID, viaCLI.ID)
	cli.mustDo(t, http.MethodGet, path("tasks", water.ShortID), nil, &got)
	assert.Equal(t, water.ID, got.ID)

	// Signing out expires the session's cookies.
	out := ada.do(http.MethodPost, path("logout"), nil)
	require.Equal(t, http.StatusNoContent, out.Code)
	names := auth.CookieNames(e.cfg)
	expired := map[string]bool{}
	for _, c := range out.rec.Result().Cookies() {
		expired[c.Name] = c.MaxAge < 0
	}
	assert.True(t, expired[names.Token])
	assert.True(t, expired[names.RefreshToken])
	assert.True(t, expired[names.Account])
}

// GET /tasks lists a day's tasks in the order of their due times, the
// untimed ones after the timed, and only then by priority and creation: the
// owner's day, added in this order, came by priority and creation alone,
// whatever the times. With order=desc the dates, the times and the later
// terms reverse, and untimed and undated tasks stay last. sort=due_date
// orders by the date and the time alone, ties by id. Each of two users with
// tasks on the same day lists only their own.
func TestTheTaskListOrdersADayByItsDueTimes(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada, bob := e.user(), e.sessionClient()
	var me wire.User
	ada.mustDo(t, http.MethodGet, path("me"), nil, &me)
	day, after := addDays(t, me.Today, 1).String(), addDays(t, me.Today, 2).String()
	create := func(c *client, title string, priority int, due, at string) {
		t.Helper()
		body := map[string]any{"title": title, "priority": priority}
		if due != "" {
			body["due_date"] = due
		}
		if at != "" {
			body["due_time"] = at
		}
		var task wire.Task
		c.mustDo(t, http.MethodPost, path("tasks"), body, &task)
		require.Equal(t, title, task.Title)
	}
	for _, task := range []struct {
		title    string
		priority int
		at       string
	}{
		{"untimed p2", 2, ""}, {"20:00 p3", 3, "20:00"}, {"09:00 p3", 3, "09:00"}, {"07:00", 4, "07:00"},
		{"10:00", 4, "10:00"}, {"09:00 a", 4, "09:00"}, {"untimed a", 4, ""}, {"untimed b", 4, ""},
		{"09:00 b", 4, "09:00"}, {"untimed c", 4, ""}, {"09:00 c", 4, "09:00"},
	} {
		create(ada, task.title, task.priority, day, task.at)
	}
	create(ada, "the day after, untimed p1", 1, after, "")
	create(ada, "undated p1", 1, "", "")
	create(bob, "Bob's untimed p1", 1, day, "")
	create(bob, "Bob's 08:00", 4, day, "08:00")

	list := func(c *client, query string) []wire.Task {
		t.Helper()
		var tasks []wire.Task
		c.mustDo(t, http.MethodGet, path("tasks")+query, nil, &tasks)
		return tasks
	}
	assert.Equal(t, []string{
		"07:00", "09:00 p3", "09:00 a", "09:00 b", "09:00 c", "10:00", "20:00 p3",
		"untimed p2", "untimed a", "untimed b", "untimed c",
		"the day after, untimed p1", "undated p1",
	}, titles(list(ada, "")), "the default order")
	assert.Equal(t, []string{
		"the day after, untimed p1",
		"20:00 p3", "10:00", "09:00 c", "09:00 b", "09:00 a", "09:00 p3", "07:00",
		"untimed c", "untimed b", "untimed a", "untimed p2",
		"undated p1",
	}, titles(list(ada, "?order=desc")), "the default order, descending")
	assert.Equal(t, []string{"Bob's 08:00", "Bob's untimed p1"}, titles(list(bob, "")), "Bob's list")

	// Ties under sort=due_date go by id, which is random here, so only each
	// task's date and time are compared.
	when := func(tasks []wire.Task) []string {
		out := []string{}
		for _, task := range tasks {
			switch {
			case task.DisplayDueDate == nil:
				out = append(out, "undated")
			case task.DueTime == nil:
				out = append(out, task.DisplayDueDate.String()+" untimed")
			default:
				out = append(out, task.DisplayDueDate.String()+" "+task.DueTime.String())
			}
		}
		return out
	}
	at := func(clock string) string { return day + " " + clock }
	assert.Equal(t, []string{
		at("07:00"), at("09:00"), at("09:00"), at("09:00"), at("09:00"), at("10:00"), at("20:00"),
		at("untimed"), at("untimed"), at("untimed"), at("untimed"), after + " untimed", "undated",
	}, when(list(ada, "?sort=due_date")), "sort=due_date")
	assert.Equal(t, []string{
		after + " untimed", at("20:00"), at("10:00"), at("09:00"), at("09:00"), at("09:00"), at("09:00"), at("07:00"),
		at("untimed"), at("untimed"), at("untimed"), at("untimed"), "undated",
	}, when(list(ada, "?sort=due_date&order=desc")), "sort=due_date&order=desc")
}

// goldenPlaceholders replace what differs from run to run.
var goldenPlaceholders = []struct {
	re   *regexp.Regexp
	with string
}{
	{regexp.MustCompile(`"[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9:.]+Z"`), `"<timestamp>"`},
	{regexp.MustCompile(`"[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}"`), `"<uuid>"`},
	{regexp.MustCompile(`"short_id": "[0-9a-f]+"`), `"short_id": "<short id>"`},
}

// One task's JSON, exactly: every member, in order; dates YYYY-MM-DD,
// times of day HH:MM, timestamps RFC 3339 in UTC ending Z, empty lists []
// and absent values null.
func TestTaskJSONMatchesTheGoldenFile(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	u := e.user()
	var created wire.Task
	u.mustDo(t, http.MethodPost, path("tasks"), map[string]any{"title": "Golden", "description": "As golden as it gets",
		"priority": 2, "due_date": "2030-01-15", "due_time": "09:30", "ready_date": "2030-01-10"}, &created)
	resp := u.do(http.MethodGet, path("tasks", created.ID.String()), nil)
	require.Equal(t, http.StatusOK, resp.Code)

	for _, ts := range regexp.MustCompile(`"(created|updated)_at":"([^"]+)"`).FindAllStringSubmatch(string(resp.Body), -1) {
		parsed, err := time.Parse(time.RFC3339Nano, ts[2])
		require.NoError(t, err)
		assert.True(t, strings.HasSuffix(ts[2], "Z"), ts[2])
		assert.Equal(t, time.UTC, parsed.Location())
	}

	var pretty bytes.Buffer
	require.NoError(t, json.Indent(&pretty, resp.Body, "", "  "))
	got := pretty.String()
	for _, p := range goldenPlaceholders {
		got = p.re.ReplaceAllString(got, p.with)
	}
	golden := filepath.Join("testdata", "task.golden.json")
	if *update {
		require.NoError(t, os.MkdirAll("testdata", 0o755))
		require.NoError(t, os.WriteFile(golden, []byte(got), 0o644))
	}
	want, err := os.ReadFile(golden)
	require.NoError(t, err)
	assert.Equal(t, string(want), got)
}

// The display name sign-in takes from a long username is one PATCH /me
// accepts: both stop at 100 characters, so a client can send back the name
// it read.
func TestASignedInDisplayNameRoundTrips(t *testing.T) {
	e := newEnv(t)
	sub := idptest.NewSub()
	long := strings.Repeat("é", 150)
	c := &client{e: e, kind: bearer, sub: sub, token: e.idp.Token(idptest.TokenOptions{Sub: sub, Username: long,
		Aud: []string{e.idp.Resource}, Scope: "gray:read gray:write", ClientID: "gray-cli"})}
	var me wire.User
	c.mustDo(t, http.MethodGet, path("me"), nil, &me)
	require.NotNil(t, me.DisplayName)
	assert.Equal(t, strings.Repeat("é", 100), *me.DisplayName)

	var patched wire.User
	c.mustDo(t, http.MethodPatch, path("me"), map[string]string{"display_name": *me.DisplayName}, &patched)
	assert.Equal(t, me.DisplayName, patched.DisplayName)
	c.do(http.MethodPatch, path("me"), map[string]string{"display_name": *me.DisplayName + "é"}).
		requireError(t, http.StatusBadRequest, "VALIDATION_ERROR")
}

// usernameClient is a CLI user, with both scopes, whose access tokens carry
// the username claim name.
func (e *env) usernameClient(name string) *client {
	sub := idptest.NewSub()
	return &client{e: e, kind: bearer, sub: sub, token: e.idp.Token(idptest.TokenOptions{Sub: sub,
		Aud: []string{e.idp.Resource}, Scope: "gray:read gray:write", ClientID: "gray-cli",
		Claims: map[string]any{"username": name}})}
}

// GET /me answers the identity username sign-in stored, from a bearer
// token or a browser's sign-in, and PATCH /me answers it too; a user whose
// username is unknown gets "".
func TestMeAnswersTheUsername(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var me wire.User
	e.usernameClient("alice_1").mustDo(t, http.MethodGet, path("me"), nil, &me)
	assert.Equal(t, "alice_1", me.Username)

	browser := e.signIn(t, "bob_2", "UTC")
	browser.mustDo(t, http.MethodGet, path("me"), nil, &me)
	assert.Equal(t, "bob_2", me.Username)
	browser.mustDo(t, http.MethodPatch, path("me"), map[string]string{"timezone": "Europe/Paris"}, &me)
	assert.Equal(t, "bob_2", me.Username)

	resp := e.usernameClient(strings.Repeat("x", 101)).do(http.MethodGet, path("me"), nil)
	require.Equal(t, http.StatusOK, resp.Code, "%s", resp.Body)
	var raw map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(resp.Body, &raw))
	assert.JSONEq(t, `""`, string(raw["username"]), "unknown is the empty string, never null")
}

// The username is identity's, not the user's: PATCH /me refuses it as a
// member it does not know, whatever else the body holds, and changes
// nothing.
func TestPatchMeRefusesTheUsername(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	c := e.usernameClient("alice_1")
	var before wire.User
	c.mustDo(t, http.MethodGet, path("me"), nil, &before)
	for _, body := range []string{
		`{"username":"mallory"}`,
		`{"username":null}`,
		`{"display_name":"A","username":"mallory"}`,
		`{"Username":"mallory"}`,
	} {
		c.do(http.MethodPatch, path("me"), body).
			requireError(t, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid request body")
	}
	var after wire.User
	c.mustDo(t, http.MethodGet, path("me"), nil, &after)
	assert.Equal(t, before, after)
	assert.Equal(t, "alice_1", after.Username)
}
