package fakeapi

import (
	"time"

	"github.com/google/uuid"

	"github.com/eswan18/gray/api/wire"
)

// The fixtures. Today, for every one of them, is 2026-12-01, a Tuesday.

// today is the fixtures' date: Me().Today, and what Due compares with.
var today = date("2026-12-01")

// created is the fixtures' creation time.
var created = time.Date(2026, 11, 30, 15, 4, 5, 0, time.UTC)

var meID = uuid.MustParse("0e7a0000-0000-4000-8000-000000000001")

// Inbox is the signed-in user's personal project; Work is another project.
var (
	Inbox = wire.Project{ID: uuid.MustParse("1b0c0000-0000-4000-8000-000000000001"), Name: "Inbox",
		IsPersonal: true, CreatedAt: created, UpdatedAt: created}
	Work = wire.Project{ID: uuid.MustParse("3c0a0000-0000-4000-8000-000000000002"), Name: "Work",
		CreatedAt: created, UpdatedAt: created}
)

// Me is the signed-in user, as GET /me answers: username "ethan", display
// name "Ethan", time zone America/Chicago, today 2026-12-01.
func Me() wire.User {
	name := "Ethan"
	return wire.User{
		ID:                 meID,
		Username:           "ethan",
		DisplayName:        &name,
		Timezone:           "America/Chicago",
		PersonalProjectID:  Inbox.ID,
		NewTaskRepeatMode:  "schedule",
		NewTaskOverdueMode: "stay",
		Today:              today,
	}
}

// Task is the task "Buy milk", id a3f9c2e0-0000-4000-8000-000000000001 and
// short id a3f9, in Inbox at priority 4, with each of opts applied.
func Task(opts ...func(*wire.Task)) wire.Task {
	t := wire.Task{
		ID:          uuid.MustParse("a3f9c2e0-0000-4000-8000-000000000001"),
		ShortID:     "a3f9",
		ProjectID:   Inbox.ID,
		ProjectName: Inbox.Name,
		Title:       "Buy milk",
		Priority:    4,
		OverdueMode: "stay",
		Labels:      []string{},
		LabelIDs:    []uuid.UUID{},
		IsReady:     true,
		CreatedBy:   meID,
		CreatedAt:   created,
		UpdatedAt:   created,
	}
	for _, o := range opts {
		o(&t)
	}
	return t
}

// Due makes a task due on d, written YYYY-MM-DD, and overdue when d is before
// 2026-12-01. A d that is not a date gives the zero Date, which cannot be
// encoded: the fake reports it rather than answering with it.
func Due(d string) func(*wire.Task) {
	return func(t *wire.Task) {
		due := date(d)
		t.DueDate, t.DisplayDueDate = &due, &due
		t.IsOverdue = !due.IsZero() && due.Time().Before(today.Time())
	}
}

// Repeating makes a task repeat by rule, with repeat mode mode.
func Repeating(rule, mode string) func(*wire.Task) {
	return func(t *wire.Task) {
		t.RRule, t.RepeatMode = &rule, &mode
		t.IsRecurring = true
	}
}

// Labels puts the labels names on a task, with the ids LabelID gives them.
func Labels(names ...string) func(*wire.Task) {
	return func(t *wire.Task) {
		t.Labels = append([]string{}, names...)
		t.LabelIDs = make([]uuid.UUID, len(names))
		for i, n := range names {
			t.LabelIDs[i] = LabelID(n)
		}
	}
}

// labelSpace is the namespace of the fixtures' label ids.
var labelSpace = uuid.MustParse("1abe1000-0000-4000-8000-000000000000")

// LabelID is the fixed id of the fixtures' label named name.
func LabelID(name string) uuid.UUID {
	return uuid.NewSHA1(labelSpace, []byte(name))
}

// date reads s, written YYYY-MM-DD; anything else gives the zero Date.
func date(s string) wire.Date {
	d, err := wire.ParseDate(s)
	if err != nil {
		return wire.Date{}
	}
	return d
}
