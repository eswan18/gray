package api

import (
	"net/http"

	"github.com/google/uuid"

	"github.com/eswan18/gray/api/wire"
)

// listLabels is GET /api/v1/projects/{id}/labels.
func (s *server) listLabels() http.Handler {
	return s.user(func(w http.ResponseWriter, r *http.Request, user uuid.UUID) error {
		project, err := pathID(r, "id")
		if err != nil {
			return err
		}
		lp, err := listQuery(r)
		if err != nil {
			return err
		}
		labels, err := s.ops.ListLabels(r.Context(), user, project, lp)
		if err != nil {
			return err
		}
		return list(w, r, labels)
	})
}

// createLabel is POST /api/v1/projects/{id}/labels.
func (s *server) createLabel() http.Handler {
	return s.user(func(w http.ResponseWriter, r *http.Request, user uuid.UUID) error {
		project, err := idAndNoQuery(r)
		if err != nil {
			return err
		}
		var in wire.LabelCreate
		if err := body(r, &in); err != nil {
			return err
		}
		l, err := s.ops.CreateLabel(r.Context(), user, project, in)
		if err != nil {
			return err
		}
		return ok(w, r, l)
	})
}

// updateLabel is PATCH /api/v1/labels/{id}.
func (s *server) updateLabel() http.Handler {
	return s.user(func(w http.ResponseWriter, r *http.Request, user uuid.UUID) error {
		id, err := idAndNoQuery(r)
		if err != nil {
			return err
		}
		var patch wire.LabelPatch
		if err := body(r, &patch); err != nil {
			return err
		}
		l, err := s.ops.UpdateLabel(r.Context(), user, id, patch)
		if err != nil {
			return err
		}
		return ok(w, r, l)
	})
}

// deleteLabel is DELETE /api/v1/labels/{id}, a soft delete.
func (s *server) deleteLabel() http.Handler {
	return s.user(func(w http.ResponseWriter, r *http.Request, user uuid.UUID) error {
		id, err := idAndNoQuery(r)
		if err != nil {
			return err
		}
		if err := noBody(r); err != nil {
			return err
		}
		if _, err := s.ops.DeleteLabel(r.Context(), user, id); err != nil {
			return err
		}
		return noContent(w)
	})
}
