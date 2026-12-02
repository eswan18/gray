package wire

import (
	"time"

	"github.com/google/uuid"
)

// TaskEvent is one entry of a task's history: GET /tasks/{id}/events. Kind
// is completed, skipped or reopened; ActorID is who acted; OccurrenceDate
// is the occurrence acted on (for a reopen, the due date restored), null
// for an undated one-off; OccurredAt is when, by the database's clock.
// Completing, skipping, reopening and roll-forward write events; nothing
// changes or removes one.
type TaskEvent struct {
	ID             uuid.UUID `json:"id"`
	TaskID         uuid.UUID `json:"task_id"`
	ActorID        uuid.UUID `json:"actor_id"`
	Kind           string    `json:"kind"`
	OccurrenceDate *Date     `json:"occurrence_date"`
	OccurredAt     time.Time `json:"occurred_at"`
}
