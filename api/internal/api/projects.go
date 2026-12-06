package api

import (
	"net/http"

	"github.com/google/uuid"

	"github.com/eswan18/gray/api/wire"
)

// listProjects is GET /api/v1/projects.
func (s *server) listProjects() http.Handler {
	return s.user(func(w http.ResponseWriter, r *http.Request, user uuid.UUID) error {
		lp, err := listQuery(r)
		if err != nil {
			return err
		}
		projects, err := s.ops.ListProjects(r.Context(), user, lp)
		if err != nil {
			return err
		}
		return list(w, r, projects)
	})
}

// createProject is POST /api/v1/projects.
func (s *server) createProject() http.Handler {
	return s.user(func(w http.ResponseWriter, r *http.Request, user uuid.UUID) error {
		var in wire.ProjectCreate
		if err := noQueryAndBody(r, &in); err != nil {
			return err
		}
		p, err := s.ops.CreateProject(r.Context(), user, in)
		if err != nil {
			return err
		}
		return ok(w, r, p)
	})
}

// getProject is GET /api/v1/projects/{id}.
func (s *server) getProject() http.Handler {
	return s.user(func(w http.ResponseWriter, r *http.Request, user uuid.UUID) error {
		id, err := idAndNoQuery(r)
		if err != nil {
			return err
		}
		p, err := s.ops.GetProject(r.Context(), user, id)
		if err != nil {
			return err
		}
		return ok(w, r, p)
	})
}

// updateProject is PATCH /api/v1/projects/{id}.
func (s *server) updateProject() http.Handler {
	return s.user(func(w http.ResponseWriter, r *http.Request, user uuid.UUID) error {
		id, err := idAndNoQuery(r)
		if err != nil {
			return err
		}
		var patch wire.ProjectPatch
		if err := body(r, &patch); err != nil {
			return err
		}
		p, err := s.ops.UpdateProject(r.Context(), user, id, patch)
		if err != nil {
			return err
		}
		return ok(w, r, p)
	})
}

// deleteProject is DELETE /api/v1/projects/{id}, a soft delete.
func (s *server) deleteProject() http.Handler {
	return s.user(func(w http.ResponseWriter, r *http.Request, user uuid.UUID) error {
		id, err := idAndNoQuery(r)
		if err != nil {
			return err
		}
		if err := noBody(r); err != nil {
			return err
		}
		if _, err := s.ops.DeleteProject(r.Context(), user, id); err != nil {
			return err
		}
		return noContent(w)
	})
}
