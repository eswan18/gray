package wire

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// Task is a task as the API shows it: every column of gray.tasks_computed
// except today (design section 7.3), and ShortID.
type Task struct {
	ID uuid.UUID `json:"id"`
	// ShortID is the shortest prefix of the task's id, written as 32
	// lower-case hex digits without hyphens, that is at least 4 digits long
	// and that no other task the caller can see shares, deleted tasks
	// included. An operation that takes a task accepts it, or any longer
	// prefix of the id, in place of the id. It can grow as tasks are added.
	ShortID        string     `json:"short_id"`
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
// the modes the caller's new-task settings. LabelIDs are labels of the
// task's project to put on it; an id given twice counts once.
//
// Every member but title is optional: nil, or a nil LabelIDs, is left out
// when encoded (omitzero), and the server reads a member that is absent or
// null alike.
type TaskCreate struct {
	Title         string      `json:"title"`
	ProjectID     *uuid.UUID  `json:"project_id,omitzero"`
	Description   *string     `json:"description,omitzero"`
	Priority      *int        `json:"priority,omitzero"`
	DueDate       *Date       `json:"due_date,omitzero"`
	DueTime       *TimeOfDay  `json:"due_time,omitzero"`
	ReadyDate     *Date       `json:"ready_date,omitzero"`
	ReadyLeadDays *int        `json:"ready_lead_days,omitzero"`
	RRule         *string     `json:"rrule,omitzero"`
	RepeatMode    *string     `json:"repeat_mode,omitzero"`
	OverdueMode   *string     `json:"overdue_mode,omitzero"`
	CompletedAt   *time.Time  `json:"completed_at,omitzero"`
	LabelIDs      []uuid.UUID `json:"label_ids,omitzero"`
}

// TaskPatch is PATCH /tasks/{id}: each field absent (unchanged), null
// (cleared) or a value. Title, Priority and OverdueMode may not be null. A
// task's project, completion, author, parent, assignee and position are not
// changed here.
type TaskPatch struct {
	Title         Optional[string]    `json:"title,omitzero"`
	Description   Optional[string]    `json:"description,omitzero"`
	Priority      Optional[int]       `json:"priority,omitzero"`
	DueDate       Optional[Date]      `json:"due_date,omitzero"`
	DueTime       Optional[TimeOfDay] `json:"due_time,omitzero"`
	ReadyDate     Optional[Date]      `json:"ready_date,omitzero"`
	ReadyLeadDays Optional[int]       `json:"ready_lead_days,omitzero"`
	RRule         Optional[string]    `json:"rrule,omitzero"`
	RepeatMode    Optional[string]    `json:"repeat_mode,omitzero"`
	OverdueMode   Optional[string]    `json:"overdue_mode,omitzero"`
}

// TaskListParams is GET /tasks: a list's paging and order, and which tasks
// (design sections 7.3 and 9). Where is a filter expression and FilterID a
// saved filter; at most one may be given. With neither, or with a Where that
// is empty or only white space, the list is the default filter's.
// ProjectID, when given, keeps only that project's tasks. The server reads
// them from the query string; a nil one is left out when encoded.
type TaskListParams struct {
	ListParams
	Where     *string    `json:"where,omitzero"`
	FilterID  *uuid.UUID `json:"filter_id,omitzero"`
	ProjectID *uuid.UUID `json:"project_id,omitzero"`
	// Q, when given, lists the tasks whose title contains it, ignoring
	// case: 1 to 100 characters after trimming, never with Where or
	// FilterID. It replaces the default filter, takes no filter turn, and
	// covers open and completed tasks but not expired ones, as api.tasks
	// does.
	Q *string `json:"q,omitzero"`
}

// CompleteRequest is POST /tasks/{id}/complete and /skip. OccurrenceDate,
// when given, must be the task's current due date, so that a stale request,
// or the same request sent twice, completes nothing more. A nil one is left
// out when encoded; the server reads absent and null alike.
type CompleteRequest struct {
	OccurrenceDate *Date `json:"occurrence_date,omitzero"`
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

// TaskLabelsRequest is PUT /tasks/{id}/labels: the labels the task is to
// have, exactly, each a label of the task's project; an id given twice
// counts once. label_ids must be present and not null, so that a request
// that forgot it cannot remove every label: [] removes them all. A nil
// LabelIDs encodes as null, which the server refuses.
type TaskLabelsRequest struct {
	LabelIDs []uuid.UUID `json:"label_ids"`
}
