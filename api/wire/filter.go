package wire

import (
	"time"

	"github.com/google/uuid"
)

// SavedFilter is one of the caller's saved filters (design section 9.5).
// Where is the filter expression, a SQL WHERE clause over api.tasks. The
// operations on saved filters belong to a later task of the plan.
type SavedFilter struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	Where     string    `json:"where"`
	Position  *string   `json:"position"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// FilterValidation is POST /filters/validate's answer: Valid, or the Error
// that makes the expression invalid.
type FilterValidation struct {
	Valid bool         `json:"valid"`
	Error *FilterError `json:"error"`
}

// FilterError says what is wrong with a filter expression (design section
// 9.4). Position, when known, is where in the expression the problem is.
type FilterError struct {
	Kind     string `json:"kind"`
	Message  string `json:"message"`
	Position *int   `json:"position"`
}
