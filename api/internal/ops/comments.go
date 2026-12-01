package ops

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/eswan18/gray/api/internal/store"
	"github.com/eswan18/gray/api/wire"
)

// ListComments lists the live comments of the live task ref names (a task
// reference, as ResolveTask takes it) that the caller can see; any other
// task is NOT_FOUND. Sort keys are created_at and updated_at; the default is
// created_at ascending, oldest first.
func (o *Ops) ListComments(ctx context.Context, userID uuid.UUID, ref string, lp ListParams) ([]wire.Comment, error) {
	page, err := lp.page()
	if err != nil {
		return nil, err
	}
	var list []wire.Comment
	err = o.pool.WithUser(ctx, userID, func(tx pgx.Tx) error {
		taskID, err := resolveTask(ctx, tx, ref)
		if err != nil {
			return err
		}
		list, err = store.ListComments(ctx, tx, taskID, page)
		return err
	})
	if err != nil {
		return nil, o.failTask(ctx, "list comments", err)
	}
	return list, nil
}

// CreateComment adds a comment by the caller to the live task ref names
// that the caller can see; any other task is NOT_FOUND. The body is trimmed
// and must be 1 to 20,000 characters.
func (o *Ops) CreateComment(ctx context.Context, userID uuid.UUID, ref string, in wire.CommentCreate) (wire.Comment, error) {
	errs := fieldErrors{}
	body := normalizeText(errs, "body", in.Body, maxCommentBody)
	if err := errs.err(); err != nil {
		return wire.Comment{}, err
	}
	var c wire.Comment
	err := o.pool.WithUser(ctx, userID, func(tx pgx.Tx) error {
		taskID, err := resolveTask(ctx, tx, ref)
		if err != nil {
			return err
		}
		c, err = store.CreateComment(ctx, tx, taskID, body)
		return err
	})
	if err != nil {
		return wire.Comment{}, o.failTask(ctx, "create comment", err)
	}
	return c, nil
}

// GetComment returns a live comment of a live task the caller can see.
func (o *Ops) GetComment(ctx context.Context, userID, commentID uuid.UUID) (wire.Comment, error) {
	var c wire.Comment
	err := o.pool.WithUser(ctx, userID, func(tx pgx.Tx) error {
		var err error
		c, err = store.GetComment(ctx, tx, commentID)
		return err
	})
	if err != nil {
		return wire.Comment{}, o.fail(ctx, "get comment", err)
	}
	return c, nil
}

// UpdateComment edits the body of a comment the caller wrote, under
// CreateComment's rules; the body may not be null. Anyone else's comment is
// NOT_FOUND, even to another member of the project, who can read it. An
// empty patch changes nothing and returns the comment, under the same rule.
func (o *Ops) UpdateComment(ctx context.Context, userID, commentID uuid.UUID, patch wire.CommentPatch) (wire.Comment, error) {
	errs := fieldErrors{}
	var body string
	if patch.Body.Set {
		notNull(errs, "body", patch.Body.Null)
		if !patch.Body.Null {
			body = normalizeText(errs, "body", patch.Body.Value, maxCommentBody)
		}
	}
	if err := errs.err(); err != nil {
		return wire.Comment{}, err
	}
	var c wire.Comment
	err := o.pool.WithUser(ctx, userID, func(tx pgx.Tx) error {
		var err error
		if patch.Body.Set {
			c, err = store.EditComment(ctx, tx, commentID, body)
		} else {
			c, err = store.GetOwnComment(ctx, tx, commentID)
		}
		return err
	})
	if err != nil {
		return wire.Comment{}, o.fail(ctx, "update comment", err)
	}
	return c, nil
}

// DeleteComment soft-deletes a comment the caller wrote. Anyone else's
// comment is NOT_FOUND.
func (o *Ops) DeleteComment(ctx context.Context, userID, commentID uuid.UUID) error {
	err := o.pool.WithUser(ctx, userID, func(tx pgx.Tx) error {
		return store.DeleteComment(ctx, tx, commentID)
	})
	if err != nil {
		return o.fail(ctx, "delete comment", err)
	}
	return nil
}
