package wire

import (
	"time"

	"github.com/google/uuid"
)

// Comment is a comment on a task. Every member of the task's project may
// read it; only its author may edit or delete it.
type Comment struct {
	ID        uuid.UUID `json:"id"`
	TaskID    uuid.UUID `json:"task_id"`
	AuthorID  uuid.UUID `json:"author_id"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// CommentCreate is POST /tasks/{id}/comments. The author is the caller.
type CommentCreate struct {
	Body string `json:"body"`
}

// CommentPatch is PATCH /comments/{id}. Body may not be null.
type CommentPatch struct {
	Body Optional[string] `json:"body,omitzero"`
}
