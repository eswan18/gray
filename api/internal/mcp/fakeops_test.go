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

	me   wire.User
	home webwire.Home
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
		home: sampleHome(today),
	}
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
