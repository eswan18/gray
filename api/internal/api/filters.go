package api

import (
	"net/http"

	"github.com/google/uuid"

	"github.com/eswan18/gray/api/wire"
)

// listFilters is GET /api/v1/filters: the caller's saved filters.
func (s *server) listFilters() http.Handler {
	return s.user(func(w http.ResponseWriter, r *http.Request, user uuid.UUID) error {
		lp, err := listQuery(r)
		if err != nil {
			return err
		}
		filters, err := s.ops.ListFilters(r.Context(), user, lp)
		if err != nil {
			return err
		}
		return list(w, r, filters)
	})
}

// createFilter is POST /api/v1/filters.
func (s *server) createFilter() http.Handler {
	return s.user(func(w http.ResponseWriter, r *http.Request, user uuid.UUID) error {
		var in wire.FilterCreate
		if err := noQueryAndBody(r, &in); err != nil {
			return err
		}
		f, err := s.ops.CreateFilter(r.Context(), user, in)
		if err != nil {
			return err
		}
		return ok(w, r, f)
	})
}

// validateFilter is POST /api/v1/filters/validate: it checks an expression
// without saving or running it. Its answer is 200 either way; whether the
// expression is valid is in the body.
func (s *server) validateFilter() http.Handler {
	return s.user(func(w http.ResponseWriter, r *http.Request, user uuid.UUID) error {
		var in wire.FilterValidateRequest
		if err := noQueryAndBody(r, &in); err != nil {
			return err
		}
		return ok(w, r, s.ops.ValidateFilter(r.Context(), user, in.Where))
	})
}

// getFilter is GET /api/v1/filters/{id}.
func (s *server) getFilter() http.Handler {
	return s.user(func(w http.ResponseWriter, r *http.Request, user uuid.UUID) error {
		id, err := idAndNoQuery(r)
		if err != nil {
			return err
		}
		f, err := s.ops.GetFilter(r.Context(), user, id)
		if err != nil {
			return err
		}
		return ok(w, r, f)
	})
}

// updateFilter is PATCH /api/v1/filters/{id}.
func (s *server) updateFilter() http.Handler {
	return s.user(func(w http.ResponseWriter, r *http.Request, user uuid.UUID) error {
		id, err := idAndNoQuery(r)
		if err != nil {
			return err
		}
		var patch wire.FilterPatch
		if err := body(r, &patch); err != nil {
			return err
		}
		f, err := s.ops.UpdateFilter(r.Context(), user, id, patch)
		if err != nil {
			return err
		}
		return ok(w, r, f)
	})
}

// deleteFilter is DELETE /api/v1/filters/{id}, a soft delete.
func (s *server) deleteFilter() http.Handler {
	return s.user(func(w http.ResponseWriter, r *http.Request, user uuid.UUID) error {
		id, err := idAndNoQuery(r)
		if err != nil {
			return err
		}
		if err := noBody(r); err != nil {
			return err
		}
		if _, err := s.ops.DeleteFilter(r.Context(), user, id); err != nil {
			return err
		}
		return noContent(w)
	})
}
