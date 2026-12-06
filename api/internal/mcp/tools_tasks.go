package mcp

import (
	"fmt"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/google/uuid"

	"github.com/eswan18/gray/api/internal/ops"
	"github.com/eswan18/gray/api/wire"
)

// The task writes (design 7.4): add_task, update_task, complete_task,
// skip_task, reopen_task, move_task, set_task_labels and add_comment. Each
// changes what it says and returns the task as it now is; ops checks every
// rule.

// The values of a task's modes, as ops and the database take them.
var (
	repeatModes  = []string{"schedule", "after_today", "from_completion"}
	overdueModes = []string{"stay", "bump_today", "bump_next", "expire"}
)

// The members of a task's fields, shared by add_task and update_task.
func titleSchema() *jsonschema.Schema { return text("the title, 1 to 500 characters", 1, maxTitle) }

func descriptionSchema() *jsonschema.Schema {
	return text("the description, at most 20,000 characters", 0, maxDescription)
}

func prioritySchema() *jsonschema.Schema { return integer("1 (highest), 2, 3 or 4 (none)", 1, 4) }

func dueDateSchema() *jsonschema.Schema {
	return date("the due date, YYYY-MM-DD on the account's calendar; a repeating task's first occurrence")
}

func dueTimeSchema() *jsonschema.Schema {
	return timeOfDay("the due time, HH:MM on the account's clock; needs a due_date")
}

func readyDateSchema() *jsonschema.Schema {
	return date("a one-off task's ready date: from it the task is ready")
}

func leadSchema() *jsonschema.Schema {
	return integer("a repeating task's ready lead: ready that many days before each due date", 0, maxLeadDays)
}

func rruleSchema() *jsonschema.Schema {
	return text("an iCalendar RRULE without the RRULE: prefix, such as FREQ=WEEKLY;BYDAY=MO", 1, maxRRule)
}

func repeatModeSchema() *jsonschema.Schema {
	return enum("where completing moves a repeating task", repeatModes...)
}

func overdueModeSchema() *jsonschema.Schema {
	return enum("what an overdue task does", overdueModes...)
}

func labelsSchema(description string) *jsonschema.Schema {
	return list(description, nameOrID("a label's name or id"), ops.MaxLabelsPerTask)
}

// taskResult is what every task write but move_task returns.
type taskResult struct {
	Task fullTask `json:"task"`
}

// add_task

type addTaskIn struct {
	Title         string   `json:"title"`
	Project       *string  `json:"project"`
	Description   *string  `json:"description"`
	Priority      *int     `json:"priority"`
	DueDate       *string  `json:"due_date"`
	DueTime       *string  `json:"due_time"`
	ReadyDate     *string  `json:"ready_date"`
	ReadyLeadDays *int     `json:"ready_lead_days"`
	RRule         *string  `json:"rrule"`
	RepeatMode    *string  `json:"repeat_mode"`
	OverdueMode   *string  `json:"overdue_mode"`
	Labels        []string `json:"labels"`
}

func addTask() toolDef {
	return define(toolDef{
		name: "add_task", title: "Add a task", description: describeAddTask, scope: scopeWrite,
		destructive: false, idempotent: false,
		input: object(
			required("title", titleSchema()),
			optional("project", nameOrID("the project's name or id; without it, the personal project")),
			optional("description", descriptionSchema()),
			optional("priority", prioritySchema()),
			optional("due_date", dueDateSchema()),
			optional("due_time", dueTimeSchema()),
			optional("ready_date", readyDateSchema()),
			optional("ready_lead_days", leadSchema()),
			optional("rrule", rruleSchema()),
			optional("repeat_mode", repeatModeSchema()),
			optional("overdue_mode", overdueModeSchema()),
			optional("labels", labelsSchema("names or ids of labels of the task's project, at most 50")),
		),
	}, func(c *call, in addTaskIn) (taskResult, string, error) {
		create := wire.TaskCreate{Title: in.Title, Description: in.Description, Priority: in.Priority,
			ReadyLeadDays: in.ReadyLeadDays, RRule: in.RRule, RepeatMode: in.RepeatMode, OverdueMode: in.OverdueMode}
		var err error
		if create.DueDate, err = optDate("due_date", in.DueDate); err != nil {
			return taskResult{}, "", err
		}
		if create.DueTime, err = optTime("due_time", in.DueTime); err != nil {
			return taskResult{}, "", err
		}
		if create.ReadyDate, err = optDate("ready_date", in.ReadyDate); err != nil {
			return taskResult{}, "", err
		}
		var projectID uuid.UUID
		if in.Project != nil {
			p, err := c.ops.ResolveProject(c.ctx, c.user, *in.Project)
			if err != nil {
				return taskResult{}, "", read("project", err)
			}
			projectID = p.ID
			create.ProjectID = &projectID
		}
		if len(in.Labels) > 0 {
			if create.ProjectID == nil {
				// The labels of the project the task will go to: the
				// personal one.
				me, err := c.ops.Me(c.ctx, c.user)
				if err != nil {
					return taskResult{}, "", read("project", err)
				}
				projectID = me.PersonalProjectID
			}
			labels, err := c.ops.ResolveLabels(c.ctx, c.user, projectID, in.Labels)
			if err != nil {
				return taskResult{}, "", read("project", err)
			}
			for _, l := range labels {
				create.LabelIDs = append(create.LabelIDs, l.ID)
			}
		}
		t, err := c.ops.CreateTask(c.ctx, c.user, create)
		if err != nil {
			return taskResult{}, "", change("project", err)
		}
		return taskResult{Task: fullOf(t)}, "Added task " + t.ShortID, nil
	})
}

// update_task

type updateTaskIn struct {
	Task          string                `json:"task"`
	Title         wire.Optional[string] `json:"title"`
	Priority      wire.Optional[int]    `json:"priority"`
	OverdueMode   wire.Optional[string] `json:"overdue_mode"`
	Description   wire.Optional[string] `json:"description"`
	DueDate       wire.Optional[string] `json:"due_date"`
	DueTime       wire.Optional[string] `json:"due_time"`
	ReadyDate     wire.Optional[string] `json:"ready_date"`
	ReadyLeadDays wire.Optional[int]    `json:"ready_lead_days"`
	RRule         wire.Optional[string] `json:"rrule"`
	RepeatMode    wire.Optional[string] `json:"repeat_mode"`
}

// check refuses an update that names nothing to change: it would change
// nothing, and say "Changed".
func (in updateTaskIn) check() error {
	for _, set := range []bool{in.Title.Set, in.Priority.Set, in.OverdueMode.Set, in.Description.Set, in.DueDate.Set,
		in.DueTime.Set, in.ReadyDate.Set, in.ReadyLeadDays.Set, in.RRule.Set, in.RepeatMode.Set} {
		if set {
			return nil
		}
	}
	return &argError{message: "Nothing to change: give one or more of title, priority, overdue_mode, description, " +
		"due_date, due_time, ready_date, ready_lead_days, rrule and repeat_mode. Nothing was done"}
}

func updateTask() toolDef {
	return define(toolDef{
		name: "update_task", title: "Change a task", description: describeUpdateTask, scope: scopeWrite,
		destructive: false, idempotent: true,
		input: object(
			required("task", ref("the task's ref or id")),
			optional("title", titleSchema()),
			optional("priority", prioritySchema()),
			optional("overdue_mode", overdueModeSchema()),
			optional("description", nullable(descriptionSchema())),
			optional("due_date", nullable(dueDateSchema())),
			optional("due_time", nullable(dueTimeSchema())),
			optional("ready_date", nullable(readyDateSchema())),
			optional("ready_lead_days", nullable(leadSchema())),
			optional("rrule", nullable(rruleSchema())),
			optional("repeat_mode", nullable(repeatModeSchema())),
		),
	}, func(c *call, in updateTaskIn) (taskResult, string, error) {
		patch := wire.TaskPatch{Title: in.Title, Priority: in.Priority, OverdueMode: in.OverdueMode,
			Description: in.Description, ReadyLeadDays: in.ReadyLeadDays, RRule: in.RRule, RepeatMode: in.RepeatMode}
		var err error
		if patch.DueDate, err = patchOf("due_date", in.DueDate, parseDate); err != nil {
			return taskResult{}, "", err
		}
		if patch.DueTime, err = patchOf("due_time", in.DueTime, parseTime); err != nil {
			return taskResult{}, "", err
		}
		if patch.ReadyDate, err = patchOf("ready_date", in.ReadyDate, parseDate); err != nil {
			return taskResult{}, "", err
		}
		t, err := c.ops.UpdateTask(c.ctx, c.user, in.Task, patch)
		if err != nil {
			return taskResult{}, "", change("task", err)
		}
		return taskResult{Task: fullOf(t)}, "Changed task " + t.ShortID, nil
	})
}

// complete_task and skip_task

type occurrenceIn struct {
	Task           string                `json:"task"`
	OccurrenceDate wire.Optional[string] `json:"occurrence_date"`
}

func occurrenceInput() *jsonschema.Schema {
	return object(
		required("task", ref("the task's ref or id")),
		required("occurrence_date", nullable(date("the due_date the task has now, or null for a task with none"))),
	)
}

// occurrence is the CompleteRequest of in: the date named, or none for
// null. ops refuses null for a task that has a due date, since every call
// passes ops.NamedOccurrence (design 9).
func occurrence(in occurrenceIn) (wire.CompleteRequest, error) {
	if !in.OccurrenceDate.Set || in.OccurrenceDate.Null {
		return wire.CompleteRequest{}, nil
	}
	d, err := parseDate("occurrence_date", in.OccurrenceDate.Value)
	if err != nil {
		return wire.CompleteRequest{}, err
	}
	return wire.CompleteRequest{OccurrenceDate: &d}, nil
}

func completeTask() toolDef {
	return define(toolDef{
		name: "complete_task", title: "Complete a task", description: describeCompleteTask, scope: scopeWrite,
		destructive: false, idempotent: true, input: occurrenceInput(),
	}, func(c *call, in occurrenceIn) (taskResult, string, error) {
		req, err := occurrence(in)
		if err != nil {
			return taskResult{}, "", err
		}
		t, err := c.ops.CompleteTask(c.ctx, c.user, in.Task, req, ops.NamedOccurrence())
		if err != nil {
			return taskResult{}, "", change("task", err)
		}
		summary := "Completed task " + t.ShortID + ": done"
		if t.CompletedAt == nil && t.DueDate != nil {
			summary = fmt.Sprintf("Completed task %s's occurrence: next due %s", t.ShortID, t.DueDate)
		}
		return taskResult{Task: fullOf(t)}, summary, nil
	})
}

func skipTask() toolDef {
	return define(toolDef{
		name: "skip_task", title: "Skip an occurrence", description: describeSkipTask, scope: scopeWrite,
		destructive: false, idempotent: true, input: occurrenceInput(),
	}, func(c *call, in occurrenceIn) (taskResult, string, error) {
		req, err := occurrence(in)
		if err != nil {
			return taskResult{}, "", err
		}
		t, err := c.ops.SkipTask(c.ctx, c.user, in.Task, req, ops.NamedOccurrence())
		if err != nil {
			return taskResult{}, "", change("task", err)
		}
		summary := "Skipped task " + t.ShortID + "'s occurrence"
		if t.DueDate != nil {
			summary += ": next due " + t.DueDate.String()
		}
		return taskResult{Task: fullOf(t)}, summary, nil
	})
}

// reopen_task

type taskIn struct {
	Task string `json:"task"`
}

func reopenTask() toolDef {
	return define(toolDef{
		name: "reopen_task", title: "Reopen a task", description: describeReopenTask, scope: scopeWrite,
		destructive: false, idempotent: false,
		input: object(required("task", ref("the task's ref or id"))),
	}, func(c *call, in taskIn) (taskResult, string, error) {
		t, err := c.ops.ReopenTask(c.ctx, c.user, in.Task)
		if err != nil {
			return taskResult{}, "", change("task", err)
		}
		return taskResult{Task: fullOf(t)}, "Reopened task " + t.ShortID, nil
	})
}

// move_task

type moveTaskIn struct {
	Task    string `json:"task"`
	Project string `json:"project"`
}

type moveResult struct {
	Task          fullTask `json:"task"`
	RemovedLabels []string `json:"removed_labels" jsonschema:"the names of the labels the move took off the task"`
}

func moveTask() toolDef {
	return define(toolDef{
		name: "move_task", title: "Move a task to another project", description: describeMoveTask, scope: scopeWrite,
		destructive: false, idempotent: true,
		input: object(
			required("task", ref("the task's ref or id")),
			required("project", nameOrID("the project to move it to, by name or id")),
		),
	}, func(c *call, in moveTaskIn) (moveResult, string, error) {
		p, err := c.ops.ResolveProject(c.ctx, c.user, in.Project)
		if err != nil {
			return moveResult{}, "", read("project", err)
		}
		res, err := c.ops.MoveTask(c.ctx, c.user, in.Task, wire.MoveRequest{ProjectID: p.ID})
		if err != nil {
			return moveResult{}, "", change("task or project", err)
		}
		removed := res.RemovedLabels
		if removed == nil {
			removed = []string{}
		}
		return moveResult{Task: fullOf(res.Task), RemovedLabels: removed},
			fmt.Sprintf("Moved task %s: %s taken off", res.Task.ShortID, plural(len(removed), "label")), nil
	})
}

// set_task_labels

type setLabelsIn struct {
	Task   string   `json:"task"`
	Labels []string `json:"labels"`
}

func setTaskLabels() toolDef {
	return define(toolDef{
		name: "set_task_labels", title: "Set a task's labels", description: describeSetTaskLabels, scope: scopeWrite,
		destructive: false, idempotent: true,
		input: object(
			required("task", ref("the task's ref or id")),
			required("labels", labelsSchema("the task's labels, exactly: names or ids of labels of its project; [] for none")),
		),
	}, func(c *call, in setLabelsIn) (taskResult, string, error) {
		t, err := c.ops.GetTask(c.ctx, c.user, in.Task)
		if err != nil {
			return taskResult{}, "", read("task", err)
		}
		ids := []uuid.UUID{}
		if len(in.Labels) > 0 {
			labels, err := c.ops.ResolveLabels(c.ctx, c.user, t.ProjectID, in.Labels)
			if err != nil {
				return taskResult{}, "", read("project", err)
			}
			for _, l := range labels {
				ids = append(ids, l.ID)
			}
		}
		// By its full id: the task just read. ops checks every label
		// against its project again under the task's lock, so a move in
		// between is refused, never applied to the wrong project.
		t, err = c.ops.SetTaskLabels(c.ctx, c.user, t.ID.String(), ids)
		if err != nil {
			return taskResult{}, "", change("task", err)
		}
		return taskResult{Task: fullOf(t)}, fmt.Sprintf("Task %s has %s", t.ShortID, plural(len(t.Labels), "label")), nil
	})
}

// add_comment

type addCommentIn struct {
	Task string `json:"task"`
	Body string `json:"body"`
}

type commentResult struct {
	Comment comment `json:"comment"`
	TaskRef string  `json:"task_ref" jsonschema:"the task commented on, as it was named"`
}

func addComment() toolDef {
	return define(toolDef{
		name: "add_comment", title: "Comment on a task", description: describeAddComment, scope: scopeWrite,
		destructive: false, idempotent: false,
		input: object(
			required("task", ref("the task's ref or id")),
			required("body", text("the comment, 1 to 20,000 characters", 1, maxCommentBody)),
		),
	}, func(c *call, in addCommentIn) (commentResult, string, error) {
		cm, err := c.ops.CreateComment(c.ctx, c.user, in.Task, wire.CommentCreate{Body: in.Body})
		if err != nil {
			return commentResult{}, "", change("task", err)
		}
		return commentResult{Comment: commentOf(cm, c.user), TaskRef: in.Task}, "Added a comment", nil
	})
}
