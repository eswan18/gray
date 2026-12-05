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
