package api

import (
	"net/http"

	"github.com/google/uuid"

	"github.com/eswan18/gray/api/internal/auth"
	"github.com/eswan18/gray/api/internal/httpx"
	"github.com/eswan18/gray/api/internal/report"
	"github.com/eswan18/gray/api/internal/webwire"
)

// Access: an account without access asking for it, and the owners deciding.
// internal/auth holds the rules and the statements; these handlers decode,
// call it, and encode, and tell the owners of a new request (report).

// isOwner reports whether r's caller is an owner (OWNER_USER_IDS).
func (s *server) isOwner(r *http.Request) bool {
	c, ok := auth.CallerFrom(r.Context())
	return ok && s.auth.IsOwner(c.Sub)
}

// applicant runs h with the request's applicant, which auth.ApplicantGate
// put there.
func (s *server) applicant(h func(w http.ResponseWriter, r *http.Request, who auth.Applicant) error) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		who, ok := auth.ApplicantFrom(r.Context())
		if !ok {
			writeError(w, r, httpx.Unauthorized(false))
			return
		}
		if err := h(w, r, who); err != nil {
			writeError(w, r, err)
		}
	})
}

// ownAccess is GET /api/internal/access/mine.
func (s *server) ownAccess() http.Handler {
	return s.applicant(func(w http.ResponseWriter, r *http.Request, who auth.Applicant) error {
		if err := noQuery(r); err != nil {
			return err
		}
		standing, err := s.auth.OwnStanding(r.Context(), who.Sub)
		if err != nil {
			return err
		}
		return ok(w, r, webwire.OwnAccess{Standing: standing})
	})
}

// requestAccess is POST /api/internal/access/mine: the account asks for
// access, once; a new request is the owners' notice.
func (s *server) requestAccess() http.Handler {
	return s.applicant(func(w http.ResponseWriter, r *http.Request, who auth.Applicant) error {
		var in webwire.AccessRequestCreate
		if err := noQuery(r); err != nil {
			return err
		}
		if err := smallBody(r, &in); err != nil {
			return err
		}
		note := str(in.Note)
		if why := auth.ValidAccessNote(note); why != "" {
			return httpx.Validation("The request is not valid.", map[string][]string{"note": {why}})
		}
		standing, made, err := s.auth.RequestAccess(r.Context(), who, note)
		if err != nil {
			return err
		}
		if made != nil {
			s.reporter.AccessRequest(report.AccessRequest{
				Sub: made.Sub.String(), Username: made.Username, Note: made.Note,
			})
		}
		return ok(w, r, webwire.OwnAccess{Standing: standing})
	})
}

// accessOf is a's wire form.
func accessOf(a auth.AccountAccess) webwire.AccountAccess {
	return webwire.AccountAccess{
		ID: a.ID, Sub: a.Sub, Username: a.Username, Note: a.Note, Standing: a.Standing,
		GrantReason: a.GrantReason, RequestedAt: a.RequestedAt, DecidedAt: a.DecidedAt,
	}
}

// owner runs h with the caller's identity account, which
// auth.RequireOwner has made sure is an owner's.
func (s *server) owner(h func(w http.ResponseWriter, r *http.Request, owner uuid.UUID) error) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, ok := auth.CallerFrom(r.Context())
		if !ok {
			writeError(w, r, httpx.Unauthorized(false))
			return
		}
		if err := h(w, r, c.Sub); err != nil {
			writeError(w, r, err)
		}
	})
}

// listAccess is GET /api/internal/access.
func (s *server) listAccess() http.Handler {
	return s.owner(func(w http.ResponseWriter, r *http.Request, owner uuid.UUID) error {
		if err := noQuery(r); err != nil {
			return err
		}
		all, err := s.auth.ListAccess(r.Context(), owner)
		if err != nil {
			return err
		}
		out := make([]webwire.AccountAccess, 0, len(all))
		for _, a := range all {
			out = append(out, accessOf(a))
		}
		return list(w, r, out)
	})
}

// decideAccess is POST /api/internal/access/{id}/decision.
func (s *server) decideAccess() http.Handler {
	return s.owner(func(w http.ResponseWriter, r *http.Request, owner uuid.UUID) error {
		id, err := pathID(r, "id")
		if err != nil {
			return err
		}
		var in webwire.AccessDecision
		if err := noQueryAndBody(r, &in); err != nil {
			return err
		}
		if !auth.ValidDecision(in.Decision) {
			return httpx.Validation("The decision is not valid.", map[string][]string{
				"decision": {`must be "approve", "decline" or "revoke"`}})
		}
		a, err := s.auth.DecideAccess(r.Context(), owner, id, in.Decision)
		if err != nil {
			return err
		}
		return ok(w, r, accessOf(a))
	})
}
