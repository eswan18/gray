package api

import (
	"net/http"

	"github.com/google/uuid"

	"github.com/eswan18/gray/api/internal/config"
	"github.com/eswan18/gray/api/wire"
)

// publicConfigOf is GET /api/v1/config's answer for cfg: only what a
// client needs to start a sign-in, none of it secret.
func publicConfigOf(cfg config.Config) wire.PublicConfig {
	optional := func(s string) *string {
		if s == "" {
			return nil
		}
		return &s
	}
	return wire.PublicConfig{
		Environment:    cfg.Env,
		IDPPublicURL:   cfg.IDPPublicURL,
		CLIClientID:    optional(cfg.CLIClientID),
		APIResourceURL: optional(cfg.APIResourceURL),
	}
}

// publicConfig is GET /api/v1/config. It needs no caller.
func (s *server) publicConfig() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := noQuery(r); err != nil {
			writeError(w, r, err)
			return
		}
		_ = ok(w, r, s.public)
	})
}

// logout is POST /api/v1/logout: it expires the session's cookies. It is
// behind the cross-site check but needs no caller, so a stale or refused
// session can always sign out.
func (s *server) logout() http.Handler {
	return sessionAction(s.auth.Logout)
}

func (s *server) renewSession() http.Handler {
	return sessionAction(s.auth.RenewSession)
}

// Both cookie operations take no parameters. Refuse malformed requests
// before changing any cookies or contacting Identity.
func sessionAction(action http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := noQuery(r); err != nil {
			writeError(w, r, err)
			return
		}
		if err := noBody(r); err != nil {
			writeError(w, r, err)
			return
		}
		action(w, r)
	})
}

// getMe is GET /api/v1/me.
func (s *server) getMe() http.Handler {
	return s.user(func(w http.ResponseWriter, r *http.Request, user uuid.UUID) error {
		if err := noQuery(r); err != nil {
			return err
		}
		me, err := s.ops.Me(r.Context(), user)
		if err != nil {
			return err
		}
		me.Owner = s.isOwner(r)
		return ok(w, r, me)
	})
}

// updateMe is PATCH /api/v1/me.
func (s *server) updateMe() http.Handler {
	return s.user(func(w http.ResponseWriter, r *http.Request, user uuid.UUID) error {
		var patch wire.UserPatch
		if err := noQueryAndBody(r, &patch); err != nil {
			return err
		}
		me, err := s.ops.UpdateMe(r.Context(), user, patch)
		if err != nil {
			return err
		}
		me.Owner = s.isOwner(r)
		return ok(w, r, me)
	})
}
