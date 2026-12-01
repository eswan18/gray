package wire

import (
	"time"

	"github.com/google/uuid"
)

// Project is a project the caller is a member of.
type Project struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
	// IsPersonal is true for the caller's own personal project, the one
	// made at sign-up, which cannot be deleted.
	IsPersonal bool      `json:"is_personal"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// ProjectCreate is POST /projects.
type ProjectCreate struct {
	Name string `json:"name"`
}

// ProjectPatch is PATCH /projects/{id}. Name may not be null.
type ProjectPatch struct {
	Name Optional[string] `json:"name,omitzero"`
}
