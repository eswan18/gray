package mcptest

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/ops"
	"github.com/eswan18/gray/api/wire"
)

type row struct {
	Ref         string   `json:"ref"`
	Title       string   `json:"title"`
	Project     string   `json:"project"`
	DueDate     *string  `json:"due_date"`
	Labels      []string `json:"labels"`
	IsReady     bool     `json:"is_ready"`
	CompletedAt *string  `json:"completed_at"`
}

type taskList struct {
	Tasks      []row `json:"tasks"`
	HasMore    bool  `json:"has_more"`
	NextOffset *int  `json:"next_offset"`
}

type full struct {
	Ref         string  `json:"ref"`
	ID          string  `json:"id"`
	Title       string  `json:"title"`
	Description *string `json:"description"`
	Project     string  `json:"project"`
	ProjectID   string  `json:"project_id"`
	DueDate     *string `json:"due_date"`
	Labels      []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"labels"`
	IsExpired   bool    `json:"is_expired"`
	CompletedAt *string `json:"completed_at"`
}

type taskInFull struct {
	Task     full `json:"task"`
	Comments []struct {
		ByYou bool   `json:"by_you"`
		Body  string `json:"body"`
	} `json:"comments"`
	MoreComments bool `json:"more_comments"`
	History      []struct {
		Kind           string  `json:"kind"`
		OccurrenceDate *string `json:"occurrence_date"`
	} `json:"history"`
}

type named struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	IsPersonal bool   `json:"is_personal"`
	Where      string `json:"where"`
}

// seeded is a person with an account and some of each thing, made through
// ops as them.
type seeded struct {
	*Person
	user      uuid.UUID
	today     wire.Date
	work      wire.Project
	label     wire.Label
	filter    wire.SavedFilter
	task      wire.Task // in Work, labelled, due today
	notReady  wire.Task // ready from a date to come
	done      wire.Task
	expired   wire.Task
	described wire.Task // its description a sentinel
}

const descriptionSentinel = "DESCRIPTION-SENTINEL-4242"

func seed(t *testing.T, h *Harness, scope string) *seeded {
	t.Helper()
	p := h.NewPerson(scope)
	Out[map[string]any](t, Call(t, p.Connect(Legacy), "get_overview", nil)) // makes the account
	ctx := context.Background()
	s := &seeded{Person: p, user: p.MustUserID()}
	me, err := h.Ops.Me(ctx, s.user)
	require.NoError(t, err)
	s.today = me.Today
	// The person's whole identity subject in the name, so that the name
	// can occur nowhere but in their own data.
	s.work, err = h.Ops.CreateProject(ctx, s.user, wire.ProjectCreate{Name: "Work " + p.Sub})
	require.NoError(t, err)
	s.label, err = h.Ops.CreateLabel(ctx, s.user, s.work.ID, wire.LabelCreate{Name: "errand"})
	require.NoError(t, err)
	s.filter, err = h.Ops.CreateFilter(ctx, s.user, wire.FilterCreate{Name: "Urgent", Where: "priority = 1"})
	require.NoError(t, err)
	one := 1
	s.task, err = h.Ops.CreateTask(ctx, s.user, wire.TaskCreate{Title: "Buy milk", ProjectID: &s.work.ID,
		DueDate: &s.today, Priority: &one, LabelIDs: []uuid.UUID{s.label.ID}})
	require.NoError(t, err)
	later := addDays(t, s.today, 30)
	s.notReady, err = h.Ops.CreateTask(ctx, s.user, wire.TaskCreate{Title: "Renew passport", ReadyDate: &later})
	require.NoError(t, err)
	s.done, err = h.Ops.CreateTask(ctx, s.user, wire.TaskCreate{Title: "Old milk run"})
	require.NoError(t, err)
	s.done, err = h.Ops.CompleteTask(ctx, s.user, s.done.ID.String(), wire.CompleteRequest{})
	require.NoError(t, err)
	yesterday := addDays(t, s.today, -1)
	expire := "expire"
	s.expired, err = h.Ops.CreateTask(ctx, s.user, wire.TaskCreate{Title: "Yesterday's sale", DueDate: &yesterday,
		OverdueMode: &expire})
	require.NoError(t, err)
	desc := descriptionSentinel
	s.described, err = h.Ops.CreateTask(ctx, s.user, wire.TaskCreate{Title: "Described", Description: &desc})
	require.NoError(t, err)
	// Each task as it is now, all made: a short id read as its task was
	// made can be shared by a task made after it, which lengthens it, and
	// the one read before then names both. A test that makes another task
	// names these by id, or reads them again.
	for _, task := range []*wire.Task{&s.task, &s.notReady, &s.done, &s.expired, &s.described} {
		*task, err = h.Ops.GetTask(ctx, s.user, task.ID.String())
		require.NoError(t, err)
	}
	return s
}

// refNow is the short id of s's task id as it is now.
func refNow(t *testing.T, h *Harness, s *seeded, id uuid.UUID) string {
	t.Helper()
	task, err := h.Ops.GetTask(context.Background(), s.user, id.String())
	require.NoError(t, err)
	return task.ShortID
}

// sharedByOneOf reports whether one of s's tasks has an id that ref, a
// short id, is a prefix of.
func sharedByOneOf(s *seeded, ref string) bool {
	for _, task := range []wire.Task{s.task, s.notReady, s.done, s.expired, s.described} {
		if strings.HasPrefix(strings.ReplaceAll(task.ID.String(), "-", ""), ref) {
			return true
		}
	}
	return false
}

func addDays(t *testing.T, d wire.Date, n int) wire.Date {
	t.Helper()
	next := d.Time().AddDate(0, 0, n)
	out, err := wire.NewDate(next.Date())
	require.NoError(t, err)
	return out
}

func refsOf(rows []row) []string {
	var out []string
	for _, r := range rows {
		out = append(out, r.Ref)
	}
	return out
}

// Each read tool against the real database, as the person: what it shows
// is what ops shows them.
func TestTheReadTools(t *testing.T) {
	h := New(t)
	s := seed(t, h, "gray:read")
	session := s.Connect(Modern)

	// The default list: open and ready; the not-ready, done and expired
	// tasks left out.
	list := Out[taskList](t, Call(t, session, "list_tasks", nil))
	refs := refsOf(list.Tasks)
	assert.Contains(t, refs, s.task.ShortID)
	assert.Contains(t, refs, s.described.ShortID)
	assert.NotContains(t, refs, s.notReady.ShortID)
	assert.NotContains(t, refs, s.done.ShortID)
	assert.NotContains(t, refs, s.expired.ShortID)
	assert.False(t, list.HasMore)

	// A clause, a saved filter by name, a project by name, and q, which
	// finds done tasks too; expired tasks never.
	list = Out[taskList](t, Call(t, session, "list_tasks", map[string]any{"where": "'errand' = ANY(labels)"}))
	require.Equal(t, []string{s.task.ShortID}, refsOf(list.Tasks))
	assert.Equal(t, []string{"errand"}, list.Tasks[0].Labels)
	assert.Equal(t, s.work.Name, list.Tasks[0].Project)
	list = Out[taskList](t, Call(t, session, "list_tasks", map[string]any{"filter": "urgent"}))
	assert.Equal(t, []string{s.task.ShortID}, refsOf(list.Tasks), "the saved filter by its name, ignoring case")
	list = Out[taskList](t, Call(t, session, "list_tasks", map[string]any{"project": strings.ToUpper(s.work.Name)}))
	assert.Equal(t, []string{s.task.ShortID}, refsOf(list.Tasks))
	list = Out[taskList](t, Call(t, session, "list_tasks", map[string]any{"q": "MILK"}))
	assert.ElementsMatch(t, []string{s.task.ShortID, s.done.ShortID}, refsOf(list.Tasks))
	list = Out[taskList](t, Call(t, session, "list_tasks", map[string]any{"where": "true"}))
	assert.NotContains(t, refsOf(list.Tasks), s.expired.ShortID, "expired tasks are never listed")

	// Paging: one at a time.
	list = Out[taskList](t, Call(t, session, "list_tasks", map[string]any{"where": "true", "limit": 1, "sort": "title"}))
	require.Len(t, list.Tasks, 1)
	assert.True(t, list.HasMore)
	require.NotNil(t, list.NextOffset)
	assert.Equal(t, 1, *list.NextOffset)

	// get_task: the task in full, its comments, and its history when asked.
	ctx := context.Background()
	_, err := h.Ops.CreateComment(ctx, s.user, s.task.ShortID, wire.CommentCreate{Body: "first"})
	require.NoError(t, err)
	_, err = h.Ops.CreateComment(ctx, s.user, s.task.ShortID, wire.CommentCreate{Body: "second"})
	require.NoError(t, err)
	got := Out[taskInFull](t, Call(t, session, "get_task", map[string]any{"task": s.task.ShortID, "comments": 1}))
	assert.Equal(t, s.task.ID.String(), got.Task.ID)
	assert.Equal(t, s.work.ID.String(), got.Task.ProjectID)
	require.Len(t, got.Task.Labels, 1)
	assert.Equal(t, s.label.ID.String(), got.Task.Labels[0].ID)
	require.Len(t, got.Comments, 1)
	assert.Equal(t, "second", got.Comments[0].Body, "newest first")
	assert.True(t, got.Comments[0].ByYou)
	assert.True(t, got.MoreComments)
	assert.Empty(t, got.History)
	got = Out[taskInFull](t, Call(t, session, "get_task", map[string]any{"task": s.done.ID.String(), "history": true}))
	require.Len(t, got.History, 1)
	assert.Equal(t, "completed", got.History[0].Kind)
	assert.NotNil(t, got.Task.CompletedAt)
	got = Out[taskInFull](t, Call(t, session, "get_task", map[string]any{"task": s.expired.ShortID}))
	assert.True(t, got.Task.IsExpired, "an expired task is found here")

	// The projects, the labels of one by name, the saved filters.
	projects := Out[struct{ Projects []named }](t, Call(t, session, "list_projects", nil)).Projects
	require.Len(t, projects, 2)
	assert.True(t, projects[0].IsPersonal, "the personal project first, made first")
	assert.Equal(t, s.work.Name, projects[1].Name)
	labels := Out[struct {
		Project named
		Labels  []named
	}](t, Call(t, session, "list_labels", map[string]any{"project": s.work.Name}))
	assert.Equal(t, s.work.ID.String(), labels.Project.ID)
	assert.Equal(t, []named{{ID: s.label.ID.String(), Name: "errand"}}, labels.Labels)
	filters := Out[struct{ Filters []named }](t, Call(t, session, "list_filters", nil)).Filters
	assert.Equal(t, []named{{ID: s.filter.ID.String(), Name: "Urgent", Where: "priority = 1"}}, filters)
}

// A refused clause is a tool error in the server's own words, with where
// it is wrong, and never Postgres's text or the data it read.
func TestARefusedClauseIsTheServersMessage(t *testing.T) {
	h := New(t)
	s := seed(t, h, "gray:read")
	session := s.Connect(Legacy)
	for _, where := range []string{"pg_sleep(1) IS NULL", "title ~ 'milk'", "(SELECT 1) = 1", "nonsense = 1"} {
		text := Fails(t, Call(t, session, "list_tasks", map[string]any{"where": where}))
		assert.True(t, strings.HasPrefix(text, "Invalid filter\nwhere: "), "%s: %s", where, text)
		assert.Contains(t, text, "(at position", where)
	}
	text := Fails(t, Call(t, session, "list_tasks", map[string]any{"where": strings.Repeat("x", 2001)}))
	assert.Contains(t, text, "where")

	// A cast the parser accepts and that fails on a row, on the task whose
	// description is the sentinel: Postgres's own message would quote the
	// value it read, and the tool error is the server's fixed message,
	// with no position, since the parser found nothing wrong.
	text = Fails(t, Call(t, session, "list_tasks", map[string]any{"where": "description::int > 0"}))
	assert.Equal(t, "Invalid filter\nwhere: "+castFails, text)
	assert.NotContains(t, text, descriptionSentinel)
	assert.NotContains(t, text, "invalid input syntax")
	assert.NotContains(t, text, "(at position", "it reached the database: the parser refused nothing")
}

// Another person's task, project, label and saved filter are not found to
// every read tool that takes one, by id or by name, exactly as if they did
// not exist; and their names never match.
func TestAnotherPersonsThingsAreNotFoundToTheReadTools(t *testing.T) {
	h := New(t)
	other := seed(t, h, "gray:read gray:write")
	me := seed(t, h, "gray:read")
	session := me.Connect(Modern)

	refs := []string{other.task.ID.String(), strings.ReplaceAll(other.task.ID.String(), "-", "")}
	// The other's short id too, unless a task of mine shares its digits (one
	// time in 65,536 for each of my tasks), when it is a reference to mine.
	if !sharedByOneOf(me, other.task.ShortID) {
		refs = append(refs, other.task.ShortID)
	}
	for _, ref := range refs {
		text := Fails(t, Call(t, session, "get_task", map[string]any{"task": ref}))
		assert.Equal(t, "No such task (or not one you can see)", text, ref)
	}
	text := Fails(t, Call(t, session, "list_tasks", map[string]any{"project": other.work.ID.String()}))
	assert.Equal(t, "Invalid request\nproject: no project has the id "+other.work.ID.String(), text)
	text = Fails(t, Call(t, session, "list_tasks", map[string]any{"project": other.work.Name}))
	assert.Equal(t, "Invalid request\nproject: no project is named \""+other.work.Name+"\"", text)
	text = Fails(t, Call(t, session, "list_tasks", map[string]any{"filter": other.filter.ID.String()}))
	assert.Equal(t, "Invalid request\nfilter: no saved filter has the id "+other.filter.ID.String(), text)
	text = Fails(t, Call(t, session, "list_labels", map[string]any{"project": other.work.ID.String()}))
	assert.Equal(t, "Invalid request\nproject: no project has the id "+other.work.ID.String(), text)

	// Both have a saved filter named Urgent: mine is the one found.
	list := Out[taskList](t, Call(t, session, "list_tasks", map[string]any{"filter": "Urgent"}))
	assert.Equal(t, []string{me.task.ShortID}, refsOf(list.Tasks))
	// No clause reaches another's tasks.
	list = Out[taskList](t, Call(t, session, "list_tasks", map[string]any{"where": "true", "limit": 100}))
	for _, r := range list.Tasks {
		if !sharedByOneOf(me, other.task.ShortID) {
			assert.NotEqual(t, other.task.ShortID, r.Ref)
		}
		assert.NotContains(t, r.Title, "Described"+other.Sub)
	}
	var mine int
	require.NoError(t, h.DB.Owner.QueryRow(context.Background(), `SELECT count(*) FROM gray.tasks t
		JOIN gray.project_members m ON m.project_id = t.project_id WHERE m.user_id = $1 AND t.deleted_at IS NULL`,
		me.user).Scan(&mine))
	assert.Len(t, list.Tasks, mine-1, "every task of mine but the expired one, and none of the other's")
}

// castFails is the server's fixed message for SQLSTATE 22P02, a value that
// cannot be cast (internal/store's filterErrorMessages).
const castFails = "a value could not be converted to the type it is cast or compared to"

// pageOut is a page of projects, labels or saved filters.
type pageOut struct {
	Projects   []named `json:"projects"`
	Labels     []named `json:"labels"`
	Filters    []named `json:"filters"`
	HasMore    bool    `json:"has_more"`
	NextOffset *int    `json:"next_offset"`
}

// The lists of projects, labels and saved filters page against the
// database: each page in order, has_more until the last.
func TestTheListsPageEndToEnd(t *testing.T) {
	h := New(t)
	s := seed(t, h, "gray:read gray:write")
	ctx := context.Background()
	for _, n := range []string{"b", "c", "d"} {
		_, err := h.Ops.CreateProject(ctx, s.user, wire.ProjectCreate{Name: n})
		require.NoError(t, err)
		_, err = h.Ops.CreateLabel(ctx, s.user, s.work.ID, wire.LabelCreate{Name: n})
		require.NoError(t, err)
		_, err = h.Ops.CreateFilter(ctx, s.user, wire.FilterCreate{Name: n, Where: "true"})
		require.NoError(t, err)
	}
	session := s.Connect(Modern)
	for _, c := range []struct {
		tool string
		args map[string]any
		of   func(pageOut) []named
	}{
		{"list_projects", map[string]any{}, func(p pageOut) []named { return p.Projects }},
		{"list_labels", map[string]any{"project": s.work.ID.String()}, func(p pageOut) []named { return p.Labels }},
		{"list_filters", map[string]any{}, func(p pageOut) []named { return p.Filters }},
	} {
		all := c.of(Out[pageOut](t, Call(t, session, c.tool, c.args)))
		require.GreaterOrEqual(t, len(all), 4, c.tool)
		var paged []named
		offset := 0
		for pages := 0; ; pages++ {
			require.Less(t, pages, len(all), "%s: has_more never ends", c.tool)
			args := map[string]any{"limit": 3, "offset": offset}
			for k, v := range c.args {
				args[k] = v
			}
			page := Out[pageOut](t, Call(t, session, c.tool, args))
			paged = append(paged, c.of(page)...)
			if !page.HasMore {
				assert.Nil(t, page.NextOffset)
				break
			}
			require.NotNil(t, page.NextOffset)
			assert.Equal(t, offset+3, *page.NextOffset)
			offset = *page.NextOffset
		}
		assert.Equal(t, all, paged, c.tool)
	}
}

// A read with gray:read alone rolls an overdue bump_next task forward, as
// every read of the list does (MCP design 7.2): the task's due date moves
// to today and one skip is recorded. The design keeps this, and says so.
func TestAReadOnlyReadRollsForward(t *testing.T) {
	h := New(t)
	s := seed(t, h, "gray:read")
	ctx := context.Background()
	weekAgo, err := wire.NewDate(s.today.Time().AddDate(0, 0, -7).Date())
	require.NoError(t, err)
	bump, rule := "bump_next", "FREQ=DAILY"
	task, err := h.Ops.CreateTask(ctx, s.user, wire.TaskCreate{Title: "daily", DueDate: &weekAgo, RRule: &rule,
		OverdueMode: &bump})
	require.NoError(t, err)
	Out[map[string]any](t, Call(t, s.Connect(Legacy), "get_overview", nil))
	got, err := h.Ops.GetTask(ctx, s.user, task.ID.String())
	require.NoError(t, err)
	require.NotNil(t, got.DueDate)
	assert.Equal(t, s.today, *got.DueDate)
	events, err := h.Ops.ListTaskEvents(ctx, s.user, task.ID.String(), ops.ListParams{})
	require.NoError(t, err)
	var skips int
	for _, e := range events {
		if e.Kind == "skipped" {
			skips++
		}
	}
	assert.Equal(t, 1, skips)
}
