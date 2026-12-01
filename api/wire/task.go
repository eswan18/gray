package wire

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// Task is a task as the API shows it: every column of gray.tasks_computed
// except today (design section 7.3). The operations that read and write
// tasks, and TaskPatch, belong to a later task of the plan; this is the shape
// they produce.
type Task struct {
	ID             uuid.UUID  `json:"id"`
	ProjectID      uuid.UUID  `json:"project_id"`
	ProjectName    string     `json:"project_name"`
	Title          string     `json:"title"`
	Description    *string    `json:"description"`
	Priority       int        `json:"priority"`
	DueDate        *Date      `json:"due_date"`
	DisplayDueDate *Date      `json:"display_due_date"`
	DueTime        *TimeOfDay `json:"due_time"`
	ReadyDate      *Date      `json:"ready_date"`
	ReadyLeadDays  *int       `json:"ready_lead_days"`
	RRule          *string    `json:"rrule"`
	RepeatMode     *string    `json:"repeat_mode"`
	OverdueMode    string     `json:"overdue_mode"`
	CompletedAt    *time.Time `json:"completed_at"`
	// Labels are the names of the task's live labels, and LabelIDs their
	// ids, in the same order. Both encode as [] when empty, never null.
	Labels       []string    `json:"labels"`
	LabelIDs     []uuid.UUID `json:"label_ids"`
	IsOverdue    bool        `json:"is_overdue"`
	IsReady      bool        `json:"is_ready"`
	IsRecurring  bool        `json:"is_recurring"`
	IsExpired    bool        `json:"is_expired"`
	ParentTaskID *uuid.UUID  `json:"parent_task_id"`
	AssigneeID   *uuid.UUID  `json:"assignee_id"`
	Position     *string     `json:"position"`
	CreatedBy    uuid.UUID   `json:"created_by"`
	CreatedAt    time.Time   `json:"created_at"`
	UpdatedAt    time.Time   `json:"updated_at"`
}

// MarshalJSON encodes t with a nil Labels or LabelIDs as [].
func (t Task) MarshalJSON() ([]byte, error) {
	type plain Task // without this method, so Marshal does not recurse
	p := plain(t)
	if p.Labels == nil {
		p.Labels = []string{}
	}
	if p.LabelIDs == nil {
		p.LabelIDs = []uuid.UUID{}
	}
	return json.Marshal(p)
}

// TaskCreate is POST /tasks. Title is required. A field left out takes its
// default (design section 7.3): ProjectID the caller's personal project, and
// the modes the caller's new-task settings.
type TaskCreate struct {
	Title         string     `json:"title"`
	ProjectID     *uuid.UUID `json:"project_id"`
	Description   *string    `json:"description"`
	Priority      *int       `json:"priority"`
	DueDate       *Date      `json:"due_date"`
	DueTime       *TimeOfDay `json:"due_time"`
	ReadyDate     *Date      `json:"ready_date"`
	ReadyLeadDays *int       `json:"ready_lead_days"`
	RRule         *string    `json:"rrule"`
	RepeatMode    *string    `json:"repeat_mode"`
	OverdueMode   *string    `json:"overdue_mode"`
	CompletedAt   *time.Time `json:"completed_at"`
}

// CompleteRequest is POST /tasks/{id}/complete and /skip. OccurrenceDate,
// when given, must be the task's current due date, so that a stale request
// completes nothing.
type CompleteRequest struct {
	OccurrenceDate *Date `json:"occurrence_date"`
}

// MoveRequest is POST /tasks/{id}/move.
type MoveRequest struct {
	ProjectID uuid.UUID `json:"project_id"`
}

// MoveResult is the moved task and the names of the labels the move took
// off it, since labels belong to a project.
type MoveResult struct {
	Task          Task     `json:"task"`
	RemovedLabels []string `json:"removed_labels"`
}

// MarshalJSON encodes r with a nil RemovedLabels as [].
func (r MoveResult) MarshalJSON() ([]byte, error) {
	type plain MoveResult
	p := plain(r)
	if p.RemovedLabels == nil {
		p.RemovedLabels = []string{}
	}
	return json.Marshal(p)
}
