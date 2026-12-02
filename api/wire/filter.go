package wire

import (
	"time"

	"github.com/google/uuid"
)

// SavedFilter is one of the caller's saved filters (design section 9.5).
// Where is the filter expression, a SQL WHERE clause over api.tasks, exactly
// as the user wrote it. Position is the client's to order filters by.
type SavedFilter struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	Where     string    `json:"where"`
	Position  *string   `json:"position"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// FilterCreate is POST /filters. Name and Where are required; Position is
// optional: a nil one is left out when encoded, and the server reads absent
// and null alike.
type FilterCreate struct {
	Name     string  `json:"name"`
	Where    string  `json:"where"`
	Position *string `json:"position,omitzero"`
}

// FilterPatch is PATCH /filters/{id}. Name and Where may not be null;
// Position may, which clears it.
type FilterPatch struct {
	Name     Optional[string] `json:"name,omitzero"`
	Where    Optional[string] `json:"where,omitzero"`
	Position Optional[string] `json:"position,omitzero"`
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

// FilterValidateRequest is POST /filters/validate: the filter expression to
// check, as a saved filter's Where.
type FilterValidateRequest struct {
	Where string `json:"where"`
}
