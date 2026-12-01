package wire

import (
	"time"

	"github.com/google/uuid"
)

// TaskEvent is one entry of a task's history: GET /tasks/{id}/events. Kind
// is completed, skipped or reopened. The operations that write and list
// events belong to a later task of the plan.
type TaskEvent struct {
	ID             uuid.UUID `json:"id"`
	TaskID         uuid.UUID `json:"task_id"`
	ActorID        uuid.UUID `json:"actor_id"`
	Kind           string    `json:"kind"`
	OccurrenceDate *Date     `json:"occurrence_date"`
	OccurredAt     time.Time `json:"occurred_at"`
}
