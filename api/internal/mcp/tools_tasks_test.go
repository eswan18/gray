package mcp

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/httpx"
	"github.com/eswan18/gray/api/internal/ops"
	"github.com/eswan18/gray/api/wire"
)

func mustDate(t *testing.T, s string) wire.Date {
	t.Helper()
	d, err := wire.ParseDate(s)
	require.NoError(t, err)
	return d
}

// add_task resolves its project and its labels, in the task's project, by
// ops' naming rule, parses its dates and time with wire's parsers, and
// passes the rest as it is.
func TestAddTask(t *testing.T) {
	w := newWorld(t)
	session := w.connect(legacy, "gray:write")
	res := callTool(t, session, "add_task", map[string]any{"title": "Buy milk", "project": "Work", "priority": 2,
		"due_date": "2026-12-10", "due_time": "08:15", "rrule": "FREQ=WEEKLY", "repeat_mode": "after_today",
		"overdue_mode": "bump_next", "ready_lead_days": 2, "description": "two litres", "labels": []any{"errand", "x"}})
	out := structured(t, res)
	assert.Equal(t, w.ops.task.ID.String(), out["task"].(map[string]any)["id"])
	project := w.ops.projects[1].ID
	assert.Equal(t, []any{project, []string{"errand", "x"}}, w.ops.argsOf("ResolveLabels")[1:])
	in := w.ops.argsOf("CreateTask")[1].(wire.TaskCreate)
	due, at := mustDate(t, "2026-12-10"), wire.TimeOfDay{}
	at, err := wire.ParseTimeOfDay("08:15")
	require.NoError(t, err)
	two, lead, rule, repeat, overdue, desc := 2, 2, "FREQ=WEEKLY", "after_today", "bump_next", "two litres"
	assert.Equal(t, wire.TaskCreate{Title: "Buy milk", ProjectID: &project, Priority: &two, DueDate: &due, DueTime: &at,
		ReadyLeadDays: &lead, RRule: &rule, RepeatMode: &repeat, OverdueMode: &overdue, Description: &desc,
		LabelIDs: []uuid.UUID{w.ops.labels[0].ID}}, in)
	summary, _, _ := strings.Cut(textOf(t, res), "\n")
	assert.Equal(t, "Added task aaaa7", summary)

	// Labels with no project are the personal project's, which Me names.
	callTool(t, session, "add_task", map[string]any{"title": "x", "labels": []any{"errand"}})
	assert.Equal(t, w.ops.me.PersonalProjectID, w.ops.argsOf("ResolveLabels")[1])
	assert.Nil(t, w.ops.argsOf("CreateTask")[1].(wire.TaskCreate).ProjectID)

	// A date the pattern lets through and the calendar does not: a tool
	// error naming it, and nothing ran.
	before := len(w.calls())
	assert.Equal(t, "due_date: not a date: give YYYY-MM-DD, a day that exists",
		toolError(t, callTool(t, session, "add_task", map[string]any{"title": "x", "due_date": "2026-02-30"})))
	assert.Equal(t, "due_time: not a time: give HH:MM, from 00:00 to 23:59",
		toolError(t, callTool(t, session, "add_task", map[string]any{"title": "x", "due_time": "24:00"})))
	assert.Equal(t, []string{"user", "user"}, w.calls()[before:], "only the lookups ran")
}

// update_task keeps absent, null and a value apart, member by member, as
// wire.TaskPatch does.
func TestUpdateTaskKeepsAbsentNullAndValueApart(t *testing.T) {
	w := newWorld(t)
	session := w.connect(legacy, "gray:write")
	callTool(t, session, "update_task", map[string]any{"task": "aaaa7", "title": "New title", "description": nil,
		"due_date": "2026-12-24", "due_time": nil, "ready_lead_days": 3, "rrule": nil})
	args := w.ops.argsOf("UpdateTask")
	assert.Equal(t, "aaaa7", args[1])
	assert.Equal(t, wire.TaskPatch{
		Title:         wire.Some("New title"),
		Description:   wire.Null[string](),
		DueDate:       wire.Some(mustDate(t, "2026-12-24")),
		DueTime:       wire.Null[wire.TimeOfDay](),
		ReadyLeadDays: wire.Some(3),
		RRule:         wire.Null[string](),
	}, args[2])

	// What may not be cleared, the schema refuses as null.
	for _, member := range []string{"title", "priority", "overdue_mode"} {
		res, err := session.CallTool(context.Background(), &mcpsdk.CallToolParams{Name: "update_task",
			Arguments: map[string]any{"task": "aaaa7", member: nil}})
		require.NoError(t, err)
		assert.Contains(t, toolError(t, res), member)
	}
}

// complete_task and skip_task always name their occurrence: ops'
// NamedOccurrence goes with every call, and null is null.
func TestCompleteAndSkipNameTheirOccurrence(t *testing.T) {
	w := newWorld(t)
	session := w.connect(legacy, "gray:write")
	for _, tool := range []string{"complete_task", "skip_task"} {
		method := map[string]string{"complete_task": "CompleteTask", "skip_task": "SkipTask"}[tool]
		callTool(t, session, tool, map[string]any{"task": "aaaa7", "occurrence_date": "2026-12-05"})
		args := w.ops.argsOf(method)
		assert.Equal(t, "aaaa7", args[1])
		d := mustDate(t, "2026-12-05")
		assert.Equal(t, wire.CompleteRequest{OccurrenceDate: &d}, args[2])
		// The one option is ops.NamedOccurrence, which a function value
		// cannot show; mcptest's TestCompletingTwiceCompletesOnce holds
		// its effect: null is refused for a task with a due date.
		require.Len(t, args[3].([]ops.ActionOption), 1)

		callTool(t, session, tool, map[string]any{"task": "aaaa7", "occurrence_date": nil})
		assert.Equal(t, wire.CompleteRequest{}, w.ops.argsOf(method)[2])
		assert.Len(t, w.ops.argsOf(method)[3], 1)

		res, err := session.CallTool(context.Background(), &mcpsdk.CallToolParams{Name: tool,
			Arguments: map[string]any{"task": "aaaa7"}})
		require.NoError(t, err)
		assert.Contains(t, toolError(t, res), "occurrence_date", "occurrence_date is required")
	}
	w.ops.fail("CompleteTask", ops.Validation("Invalid request",
		map[string][]string{"occurrence_date": {"this task is due 2026-12-05; give it as occurrence_date"}}))
	assert.Equal(t, "Invalid request\noccurrence_date: this task is due 2026-12-05; give it as occurrence_date",
		toolError(t, callTool(t, session, "complete_task", map[string]any{"task": "aaaa7", "occurrence_date": nil})))
}

// set_task_labels reads the task's project first, resolves the names in
// it, and sets them on the task it read, by its full id; [] resolves
// nothing.
func TestSetTaskLabels(t *testing.T) {
	w := newWorld(t)
	session := w.connect(legacy, bothScopes)
	callTool(t, session, "set_task_labels", map[string]any{"task": "aaaa7", "labels": []any{"errand"}})
	assert.Equal(t, []string{"user", "GetTask", "ResolveLabels", "SetTaskLabels"}, w.calls())
	assert.Equal(t, []any{w.ops.task.ProjectID, []string{"errand"}}, w.ops.argsOf("ResolveLabels")[1:])
	assert.Equal(t, []any{w.ops.task.ID.String(), []uuid.UUID{w.ops.labels[0].ID}}, w.ops.argsOf("SetTaskLabels")[1:])

	before := len(w.calls())
	callTool(t, session, "set_task_labels", map[string]any{"task": "aaaa7", "labels": []any{}})
	assert.Equal(t, []string{"user", "GetTask", "SetTaskLabels"}, w.calls()[before:])
	assert.Equal(t, []uuid.UUID{}, w.ops.argsOf("SetTaskLabels")[2])

	res, err := session.CallTool(context.Background(), &mcpsdk.CallToolParams{Name: "set_task_labels",
		Arguments: map[string]any{"task": "aaaa7"}})
	require.NoError(t, err)
	assert.Contains(t, toolError(t, res), "labels", "labels is required, so that a call cannot forget it")

	many := make([]any, ops.MaxLabelsPerTask+1)
	for i := range many {
		many[i] = "l"
	}
	res, err = session.CallTool(context.Background(), &mcpsdk.CallToolParams{Name: "set_task_labels",
		Arguments: map[string]any{"task": "aaaa7", "labels": many}})
	require.NoError(t, err)
	assert.Contains(t, toolError(t, res), "labels")
}

// move_task resolves the project and reports the labels it took off;
// add_comment returns the comment.
func TestMoveTaskAndAddComment(t *testing.T) {
	w := newWorld(t)
	session := w.connect(legacy, bothScopes)
	w.ops.removed = []string{"errand"}
	res := callTool(t, session, "move_task", map[string]any{"task": "aaaa7", "project": "Home"})
	out := structured(t, res)
	assert.Equal(t, []any{"errand"}, out["removed_labels"])
	assert.Equal(t, []any{"aaaa7", wire.MoveRequest{ProjectID: w.ops.projects[1].ID}}, w.ops.argsOf("MoveTask")[1:])
	summary, _, _ := strings.Cut(textOf(t, res), "\n")
	assert.Equal(t, "Moved task aaaa7: 1 label taken off", summary)

	out = structured(t, callTool(t, session, "add_comment", map[string]any{"task": "aaaa7", "body": "hello"}))
	assert.Equal(t, []any{"aaaa7", wire.CommentCreate{Body: "hello"}}, w.ops.argsOf("CreateComment")[1:])
	assert.Equal(t, "aaaa7", out["task_ref"])
	assert.Equal(t, "COMMENT-SENTINEL", out["comment"].(map[string]any)["body"])

	callTool(t, session, "reopen_task", map[string]any{"task": "aaaa7"})
	assert.Equal(t, []any{"aaaa7"}, w.ops.argsOf("ReopenTask")[1:])
}

// A write that fails in its change may or may not have been made, and
// says how to check; one refused before its change says nothing was done.
func TestAWritesFailures(t *testing.T) {
	w := newWorld(t)
	session := w.connect(legacy, bothScopes)
	for _, err := range []error{opsErr("TIMEOUT", "The request took too long"), opsErr("DATABASE_ERROR", "x"),
		opsErr("UNKNOWN_ERROR", "x"), errors.New("raw")} {
		w.ops.fail("UpdateTask", err)
		assert.Equal(t, msgMayOrMayNot, toolError(t, callTool(t, session, "update_task", map[string]any{"task": "abcd", "priority": 2})))
	}
	w.ops.fail("UpdateTask", opsErr("BUSY", "Busy now"))
	assert.Equal(t, "Busy now\n"+msgNothingDone, toolError(t, callTool(t, session, "update_task", map[string]any{"task": "abcd", "priority": 2})))
	w.ops.fail("UpdateTask", opsErr("CONFLICT", "This task was edited after it was completed; reopen is no longer possible"))
	assert.Equal(t, "This task was edited after it was completed; reopen is no longer possible",
		toolError(t, callTool(t, session, "update_task", map[string]any{"task": "abcd", "priority": 2})))

	// A failure of a read before the change: nothing was changed.
	w.ops.fail("ResolveProject", opsErr("DATABASE_ERROR", "x"))
	assert.Equal(t, msgCouldNotAnswer, toolError(t, callTool(t, session, "move_task",
		map[string]any{"task": "abcd", "project": "Home"})))
	assert.Nil(t, w.ops.argsOf("MoveTask"))

	w.mu.Lock()
	w.userErr = httpx.Busy("Too many sign-ins at once; try again in a moment")
	w.mu.Unlock()
	assert.Equal(t, "Too many sign-ins at once; try again in a moment\n"+msgNothingDone,
		toolError(t, callTool(t, session, "add_task", map[string]any{"title": "x"})))
	assert.Nil(t, w.ops.argsOf("CreateTask"))
}

// An update that names nothing to change is refused, naming what can be
// changed, before the write budget, the user's lookup or any operation: it
// spends nothing, however often it is sent, and it says nothing changed
// rather than "Changed". The same holds for update_filter.
func TestAnEmptyUpdateIsRefusedAndSpendsNothing(t *testing.T) {
	w := newWorld(t)
	session := w.connect(legacy, "gray:write")
	for i := 0; i < writeBurst+10; i++ {
		assert.Equal(t, "Nothing to change: give one or more of title, priority, overdue_mode, description, "+
			"due_date, due_time, ready_date, ready_lead_days, rrule and repeat_mode. Nothing was done",
			toolError(t, callTool(t, session, "update_task", map[string]any{"task": "aaaa7"})))
		assert.Equal(t, "Nothing to change: give name, where or both. Nothing was done",
			toolError(t, callTool(t, session, "update_filter", map[string]any{"id": uuid.NewString()})))
	}
	assert.Empty(t, w.calls(), "no lookup, no operation")
	assert.Zero(t, w.handler.budget.people(), "no budget spent")

	// A null is a change: it clears.
	callTool(t, session, "update_task", map[string]any{"task": "aaaa7", "description": nil})
	assert.Equal(t, wire.TaskPatch{Description: wire.Null[string]()}, w.ops.argsOf("UpdateTask")[2])
}
