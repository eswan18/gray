package api

import (
	"net/http"

	"github.com/google/uuid"

	"github.com/eswan18/gray/api/wire"
)

// listComments is GET /api/v1/tasks/{ref}/comments. ref names the task as
// every task route does: a full id or a prefix of one.
func (s *server) listComments() http.Handler {
	return s.user(func(w http.ResponseWriter, r *http.Request, user uuid.UUID) error {
		lp, err := listQuery(r)
		if err != nil {
			return err
		}
		comments, err := s.ops.ListComments(r.Context(), user, taskRef(r), lp)
		if err != nil {
			return err
		}
		return list(w, r, comments)
	})
}

// createComment is POST /api/v1/tasks/{ref}/comments.
func (s *server) createComment() http.Handler {
	return s.user(func(w http.ResponseWriter, r *http.Request, user uuid.UUID) error {
		var in wire.CommentCreate
		if err := noQueryAndBody(r, &in); err != nil {
			return err
		}
		c, err := s.ops.CreateComment(r.Context(), user, taskRef(r), in)
		if err != nil {
			return err
		}
		return ok(w, r, c)
	})
}

// updateComment is PATCH /api/v1/comments/{id}. Only its author may.
func (s *server) updateComment() http.Handler {
	return s.user(func(w http.ResponseWriter, r *http.Request, user uuid.UUID) error {
		id, err := idAndNoQuery(r)
		if err != nil {
			return err
		}
		var patch wire.CommentPatch
		if err := body(r, &patch); err != nil {
			return err
		}
		c, err := s.ops.UpdateComment(r.Context(), user, id, patch)
		if err != nil {
			return err
		}
		return ok(w, r, c)
	})
}

// deleteComment is DELETE /api/v1/comments/{id}, a soft delete. Only its
// author may.
func (s *server) deleteComment() http.Handler {
	return s.user(func(w http.ResponseWriter, r *http.Request, user uuid.UUID) error {
		id, err := idAndNoQuery(r)
		if err != nil {
			return err
		}
		if err := noBody(r); err != nil {
			return err
		}
		if err := s.ops.DeleteComment(r.Context(), user, id); err != nil {
			return err
		}
		return noContent(w)
	})
}
