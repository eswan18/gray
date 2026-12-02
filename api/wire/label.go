package wire

import (
	"time"

	"github.com/google/uuid"
)

// Label is a label of a project. A label belongs to one project and can be
// put only on that project's tasks.
type Label struct {
	ID        uuid.UUID `json:"id"`
	ProjectID uuid.UUID `json:"project_id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// LabelCreate is POST /projects/{id}/labels.
type LabelCreate struct {
	Name string `json:"name"`
}

// LabelPatch is PATCH /labels/{id}. Name may not be null. A label cannot
// move to another project.
type LabelPatch struct {
	Name Optional[string] `json:"name,omitzero"`
}
