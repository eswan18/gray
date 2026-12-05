package mcp

import (
	"context"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/eswan18/gray/api/internal/ops"
	"github.com/eswan18/gray/api/internal/webwire"
	"github.com/eswan18/gray/api/wire"
)

// fakeOps is Operations that records every call, with its arguments, and
// answers with what the test set, or the error the test set for the
// method.
type fakeOps struct {
	w *world

	mu   sync.Mutex
	args map[string][]any // each method's last call's arguments, after ctx
	errs map[string]error

	me       wire.User
	home     webwire.Home
	tasks    []wire.Task // what ListTasks pages through
	task     wire.Task   // what every task read and write returns
	comments []wire.Comment
	events   []wire.TaskEvent
	projects []wire.Project
	labels   []wire.Label
	filters  []wire.SavedFilter
	removed  []string // MoveTask's removed labels
}

func newFakeOps(w *world) *fakeOps {
	today, _ := wire.NewDate(2026, 12, 5)
	name := "Sam"
	return &fakeOps{
		w:    w,
		args: map[string][]any{},
		errs: map[string]error{},
		me: wire.User{ID: testUser, Username: "sam", DisplayName: &name, Timezone: "Europe/Paris",
			PersonalProjectID: uuid.MustParse("11111111-1111-4111-8111-111111111111"),
			NewTaskRepeatMode: "schedule", NewTaskOverdueMode: "stay", Today: today},
		home:     sampleHome(today),
		tasks:    []wire.Task{sampleTask(0), sampleTask(1), sampleTask(2)},
		task:     sampleTask(7),
		comments: []wire.Comment{sampleComment(1, testUser), sampleComment(2, otherUser)},
		events: []wire.TaskEvent{{ID: uuid.New(), Kind: "completed", OccurrenceDate: &today,
			OccurredAt: time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC), ActorID: testUser}},
		projects: []wire.Project{
			{ID: uuid.MustParse("11111111-1111-4111-8111-111111111111"), Name: "PERSONAL-SENTINEL", IsPersonal: true},
			{ID: uuid.MustParse("22222222-2222-4222-8222-222222222222"), Name: "PROJECT-SENTINEL"},
		},
		labels: []wire.Label{{ID: uuid.MustParse("33333333-3333-4333-8333-333333333333"),
			ProjectID: uuid.MustParse("22222222-2222-4222-8222-222222222222"), Name: "LABEL-SENTINEL"}},
		filters: []wire.SavedFilter{{ID: uuid.MustParse("44444444-4444-4444-8444-444444444444"),
			Name: "FILTER-SENTINEL", Where: "WHERE-SENTINEL = 1"}},
	}
}

// otherUser is another member of a project, whose comments by_you is
// false for.
var otherUser = uuid.MustParse("55555555-5555-4555-8555-555555555555")

func sampleComment(n int, author uuid.UUID) wire.Comment {
	at := time.Date(2026, 12, 1, n, 0, 0, 0, time.UTC)
	return wire.Comment{ID: uuid.New(), AuthorID: author, Body: "COMMENT-SENTINEL", CreatedAt: at, UpdatedAt: at}
}

// window is a page of all, as ops pages a list.
func window[T any](all []T, lp ops.ListParams) []T {
	limit := lp.Limit
	if limit == 0 {
		limit = ops.DefaultLimit
	}
	start := min(lp.Offset, len(all))
	return all[start:min(start+limit, len(all))]
}

func (f *fakeOps) ListTasks(_ context.Context, userID uuid.UUID, p wire.TaskListParams) ([]wire.Task, error) {
	err := f.record("ListTasks", userID, p)
	return window(f.tasks, ops.ListParams(p.ListParams)), err
}

func (f *fakeOps) GetTask(_ context.Context, userID uuid.UUID, ref string) (wire.Task, error) {
	return f.task, f.record("GetTask", userID, ref)
}

func (f *fakeOps) ListComments(_ context.Context, userID uuid.UUID, ref string, lp ops.ListParams) ([]wire.Comment, error) {
	err := f.record("ListComments", userID, ref, lp)
	return window(f.comments, lp), err
}

func (f *fakeOps) ListTaskEvents(_ context.Context, userID uuid.UUID, ref string, lp ops.ListParams) ([]wire.TaskEvent, error) {
	err := f.record("ListTaskEvents", userID, ref, lp)
	return window(f.events, lp), err
}

func (f *fakeOps) ListProjects(_ context.Context, userID uuid.UUID, lp ops.ListParams) ([]wire.Project, error) {
	err := f.record("ListProjects", userID, lp)
	return window(f.projects, lp), err
}

func (f *fakeOps) ListLabels(_ context.Context, userID, projectID uuid.UUID, lp ops.ListParams) ([]wire.Label, error) {
	err := f.record("ListLabels", userID, projectID, lp)
	return window(f.labels, lp), err
}

func (f *fakeOps) ListFilters(_ context.Context, userID uuid.UUID, lp ops.ListParams) ([]wire.SavedFilter, error) {
	err := f.record("ListFilters", userID, lp)
	return window(f.filters, lp), err
}

func (f *fakeOps) ResolveProject(_ context.Context, userID uuid.UUID, nameOrID string) (wire.Project, error) {
	return f.projects[1], f.record("ResolveProject", userID, nameOrID)
}

func (f *fakeOps) ResolveFilter(_ context.Context, userID uuid.UUID, nameOrID string) (wire.SavedFilter, error) {
	return f.filters[0], f.record("ResolveFilter", userID, nameOrID)
}

// record notes a call of method, and returns the error the test set for
// it.
func (f *fakeOps) record(method string, args ...any) error {
	f.w.note(method)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.args[method] = args
	return f.errs[method]
}

// fail makes method answer err from now on.
func (f *fakeOps) fail(method string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.errs[method] = err
}

// argsOf is method's last call's arguments, after ctx.
func (f *fakeOps) argsOf(method string) []any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.args[method]
}

func (f *fakeOps) Me(_ context.Context, userID uuid.UUID) (wire.User, error) {
	return f.me, f.record("Me", userID)
}

func (f *fakeOps) Home(_ context.Context, userID uuid.UUID) (webwire.Home, error) {
	return f.home, f.record("Home", userID)
}

// sampleTask is a task as ops returns one, its title and description
// sentinels that no summary or log line may hold.
func sampleTask(n int) wire.Task {
	due, _ := wire.NewDate(2026, 12, 5+n%3)
	at, _ := wire.NewTimeOfDay(9, 30)
	created := time.Date(2026, 11, 30, 8, 0, 0, 0, time.UTC)
	desc := "DESCRIPTION-SENTINEL"
	return wire.Task{
		ID:             uuid.MustParse("aaaaaaaa-0000-4000-8000-00000000000" + string(rune('0'+n%10))),
		ShortID:        "aaaa" + string(rune('0'+n%10)),
		ProjectID:      uuid.MustParse("22222222-2222-4222-8222-222222222222"),
		ProjectName:    "PROJECT-SENTINEL",
		Title:          "TITLE-SENTINEL",
		Description:    &desc,
		Priority:       1 + n%4,
		DueDate:        &due,
		DisplayDueDate: &due,
		DueTime:        &at,
		OverdueMode:    "stay",
		Labels:         []string{"LABEL-SENTINEL"},
		LabelIDs:       []uuid.UUID{uuid.MustParse("33333333-3333-4333-8333-333333333333")},
		IsReady:        true,
		CreatedBy:      testUser,
		CreatedAt:      created,
		UpdatedAt:      created,
	}
}

func sampleHome(today wire.Date) webwire.Home {
	tomorrow, _ := wire.NewDate(2026, 12, 6)
	h := webwire.Home{Today: today}
	for i, key := range []string{"overdue", "today", "ready", "coming_up"} {
		s := webwire.HomeSection{Key: key, Name: "Section " + key, SQL: "sql of " + key, Limit: 50,
			Tasks: []wire.Task{}, Days: []webwire.HomeDay{}}
		for n := range 12 * i {
			s.Tasks = append(s.Tasks, sampleTask(n))
		}
		s.Count = len(s.Tasks) + i
		if key == "coming_up" {
			s.GroupByDay = true
			s.Days = []webwire.HomeDay{{Date: tomorrow, Count: s.Count}}
		}
		h.Sections = append(h.Sections, s)
	}
	return h
}

// opsErr is an *ops.Error with code and message.
func opsErr(code, message string) error { return &ops.Error{Code: code, Message: message} }

func (f *fakeOps) ResolveLabels(_ context.Context, userID, projectID uuid.UUID, namesOrIDs []string) ([]wire.Label, error) {
	return f.labels, f.record("ResolveLabels", userID, projectID, namesOrIDs)
}

func (f *fakeOps) CreateTask(_ context.Context, userID uuid.UUID, in wire.TaskCreate) (wire.Task, error) {
	return f.task, f.record("CreateTask", userID, in)
}

func (f *fakeOps) UpdateTask(_ context.Context, userID uuid.UUID, ref string, patch wire.TaskPatch) (wire.Task, error) {
	return f.task, f.record("UpdateTask", userID, ref, patch)
}

func (f *fakeOps) CompleteTask(_ context.Context, userID uuid.UUID, ref string, in wire.CompleteRequest,
	opts ...ops.ActionOption) (wire.Task, error) {
	return f.task, f.record("CompleteTask", userID, ref, in, opts)
}

func (f *fakeOps) SkipTask(_ context.Context, userID uuid.UUID, ref string, in wire.CompleteRequest,
	opts ...ops.ActionOption) (wire.Task, error) {
	return f.task, f.record("SkipTask", userID, ref, in, opts)
}

func (f *fakeOps) ReopenTask(_ context.Context, userID uuid.UUID, ref string) (wire.Task, error) {
	return f.task, f.record("ReopenTask", userID, ref)
}

func (f *fakeOps) MoveTask(_ context.Context, userID uuid.UUID, ref string, in wire.MoveRequest) (wire.MoveResult, error) {
	return wire.MoveResult{Task: f.task, RemovedLabels: f.removed}, f.record("MoveTask", userID, ref, in)
}

func (f *fakeOps) SetTaskLabels(_ context.Context, userID uuid.UUID, ref string, labelIDs []uuid.UUID) (wire.Task, error) {
	return f.task, f.record("SetTaskLabels", userID, ref, labelIDs)
}

func (f *fakeOps) CreateComment(_ context.Context, userID uuid.UUID, ref string, in wire.CommentCreate) (wire.Comment, error) {
	return f.comments[0], f.record("CreateComment", userID, ref, in)
}

func (f *fakeOps) CreateProject(_ context.Context, userID uuid.UUID, in wire.ProjectCreate) (wire.Project, error) {
	return f.projects[1], f.record("CreateProject", userID, in)
}

func (f *fakeOps) UpdateProject(_ context.Context, userID, projectID uuid.UUID, patch wire.ProjectPatch) (wire.Project, error) {
	return f.projects[1], f.record("UpdateProject", userID, projectID, patch)
}

func (f *fakeOps) CreateLabel(_ context.Context, userID, projectID uuid.UUID, in wire.LabelCreate) (wire.Label, error) {
	return f.labels[0], f.record("CreateLabel", userID, projectID, in)
}

func (f *fakeOps) UpdateLabel(_ context.Context, userID, labelID uuid.UUID, patch wire.LabelPatch) (wire.Label, error) {
	return f.labels[0], f.record("UpdateLabel", userID, labelID, patch)
}

func (f *fakeOps) CreateFilter(_ context.Context, userID uuid.UUID, in wire.FilterCreate) (wire.SavedFilter, error) {
	return f.filters[0], f.record("CreateFilter", userID, in)
}

func (f *fakeOps) UpdateFilter(_ context.Context, userID, filterID uuid.UUID, patch wire.FilterPatch) (wire.SavedFilter, error) {
	return f.filters[0], f.record("UpdateFilter", userID, filterID, patch)
}

func (f *fakeOps) DeleteTask(_ context.Context, userID uuid.UUID, ref string) (ops.DeletedTask, error) {
	return ops.DeletedTask{ID: f.task.ID, Title: f.task.Title, Project: f.task.ProjectName},
		f.record("DeleteTask", userID, ref)
}

func (f *fakeOps) DeleteProject(_ context.Context, userID, projectID uuid.UUID) (ops.DeletedProject, error) {
	return ops.DeletedProject{ID: projectID, Name: "PROJECT-SENTINEL", OpenTasks: 3, DoneTasks: 2, Labels: 1},
		f.record("DeleteProject", userID, projectID)
}

func (f *fakeOps) DeleteLabel(_ context.Context, userID, labelID uuid.UUID) (ops.DeletedLabel, error) {
	return ops.DeletedLabel{ID: labelID, Name: "LABEL-SENTINEL", Project: "PROJECT-SENTINEL", Tasks: 4},
		f.record("DeleteLabel", userID, labelID)
}

func (f *fakeOps) DeleteFilter(_ context.Context, userID, filterID uuid.UUID) (ops.DeletedFilter, error) {
	return ops.DeletedFilter{ID: filterID, Name: "FILTER-SENTINEL"}, f.record("DeleteFilter", userID, filterID)
}
