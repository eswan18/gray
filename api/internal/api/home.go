package api

import (
	"net/http"

	"github.com/google/uuid"
)

// home is GET /api/internal/home: the web app's home screen. It is the web
// app's own route, not the public API (web design 8.2): it may change
// whenever the web app does, and no other client may rely on it.
func (s *server) home() http.Handler {
	return s.user(func(w http.ResponseWriter, r *http.Request, user uuid.UUID) error {
		if err := noQuery(r); err != nil {
			return err
		}
		h, err := s.ops.Home(r.Context(), user)
		if err != nil {
			return err
		}
		return ok(w, r, h)
	})
}

// projectHome is GET /api/internal/projects/{id}/home: a project's home
// screen in the web app (web phase 2 design 10.2), the web app's own route
// as the home is. {id} is a UUID in its usual form, anything else 404, and
// a project the caller cannot see is 404 as one that never was.
func (s *server) projectHome() http.Handler {
	return s.user(func(w http.ResponseWriter, r *http.Request, user uuid.UUID) error {
		id, err := idAndNoQuery(r)
		if err != nil {
			return err
		}
		h, err := s.ops.ProjectHome(r.Context(), user, id)
		if err != nil {
			return err
		}
		return ok(w, r, h)
	})
}
