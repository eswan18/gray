package store

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/eswan18/gray/api/wire"
)

// A comment is visible to every member of its task's project, and found
// only while it, its task and the task's project are live; gray.tasks_computed
// holds exactly the live tasks of live projects, so a comment's task is
// looked up there. Only a comment's author may edit or delete it. The schema
// does not enforce that on UPDATE, so the two writes say it themselves, in
// SQL: this is the one place a query restricts rows to the current user's,
// and anyone else's comment is simply not found.

const commentColumns = `c.id, c.task_id, c.author_id, c.body, c.created_at, c.updated_at`

// commentTaskIsLive is true when the task of the comment aliased c is live
// and in a live project.
const commentTaskIsLive = `EXISTS (SELECT 1 FROM gray.tasks_computed t WHERE t.id = c.task_id)`

const (
	taskIsLiveSQL = `SELECT EXISTS (SELECT 1 FROM gray.tasks_computed WHERE id = $1)`

	listCommentsSQL = `SELECT ` + commentColumns + `
FROM gray.comments c
WHERE c.task_id = $1 AND c.deleted_at IS NULL AND ` + commentTaskIsLive

	getCommentSQL = `SELECT ` + commentColumns + `
FROM gray.comments c
WHERE c.id = $1 AND c.deleted_at IS NULL AND ` + commentTaskIsLive

	// Inserts nothing, and so returns no row, unless the task is live and
	// the caller can see it. The author is the current user, as the
	// comments_insert policy also requires.
	createCommentSQL = `INSERT INTO gray.comments AS c (task_id, project_id, author_id, body)
SELECT t.id, t.project_id, gray.current_user_id(), $2::text FROM gray.tasks_computed t WHERE t.id = $1
RETURNING ` + commentColumns

	// A live comment the current user wrote: what an edit that changes
	// nothing returns, so that it too is not found for anyone else.
	getOwnCommentSQL = getCommentSQL + ` AND c.author_id = gray.current_user_id()`

	editCommentSQL = `UPDATE gray.comments AS c SET body = $2
WHERE c.id = $1 AND c.deleted_at IS NULL AND c.author_id = gray.current_user_id() AND ` + commentTaskIsLive + `
RETURNING ` + commentColumns

	deleteCommentSQL = `UPDATE gray.comments AS c SET deleted_at = now()
WHERE c.id = $1 AND c.deleted_at IS NULL AND c.author_id = gray.current_user_id() AND ` + commentTaskIsLive
)

var commentList = listQuery{
	query: listCommentsSQL,
	sorts: map[string]string{
		"created_at": "c.created_at",
		"updated_at": "c.updated_at",
	},
	defaultSort: "created_at",
	tiebreak:    "c.id",
	page:        "LIMIT $2 OFFSET $3",
}

func scanComment(row pgx.Row, c *wire.Comment) error {
	if err := row.Scan(&c.ID, &c.TaskID, &c.AuthorID, &c.Body, &c.CreatedAt, &c.UpdatedAt); err != nil {
		return err
	}
	utc(&c.CreatedAt, &c.UpdatedAt)
	return nil
}

// ListComments lists a live task's live comments. A task that is deleted,
// in a deleted project, or that the caller cannot see is ErrNotFound. Sort
// keys: created_at (the default), updated_at.
func ListComments(ctx context.Context, tx pgx.Tx, taskID uuid.UUID, page Page) ([]wire.Comment, error) {
	if err := commentList.checkSort(page); err != nil {
		return nil, wrap("list comments", err)
	}
	var ok bool
	if err := tx.QueryRow(ctx, taskIsLiveSQL, taskID).Scan(&ok); err != nil {
		return nil, wrap("look up a task", err)
	}
	if err := found(ok); err != nil {
		return nil, wrap("list comments", err)
	}
	rows, err := queryList(ctx, tx, commentList, page, taskID)
	if err != nil {
		return nil, wrap("list comments", err)
	}
	list, err := collect(rows, scanComment)
	return list, wrap("list comments", err)
}

// GetComment reads a live comment of a live task.
func GetComment(ctx context.Context, tx pgx.Tx, id uuid.UUID) (wire.Comment, error) {
	var c wire.Comment
	err := noRow(scanComment(tx.QueryRow(ctx, getCommentSQL, id), &c))
	return c, wrap("read a comment", err)
}

// CreateComment adds the current user's comment to a live task the caller
// can see, and is ErrNotFound for any other.
func CreateComment(ctx context.Context, tx pgx.Tx, taskID uuid.UUID, body string) (wire.Comment, error) {
	var c wire.Comment
	err := noRow(scanComment(tx.QueryRow(ctx, createCommentSQL, taskID, body), &c))
	return c, wrap("create a comment", err)
}

// GetOwnComment reads a live comment of a live task that the current user
// wrote; any other comment is ErrNotFound.
func GetOwnComment(ctx context.Context, tx pgx.Tx, id uuid.UUID) (wire.Comment, error) {
	var c wire.Comment
	err := noRow(scanComment(tx.QueryRow(ctx, getOwnCommentSQL, id), &c))
	return c, wrap("read an own comment", err)
}

// EditComment sets the body of a live comment the current user wrote; any
// other comment is ErrNotFound.
func EditComment(ctx context.Context, tx pgx.Tx, id uuid.UUID, body string) (wire.Comment, error) {
	var c wire.Comment
	err := noRow(scanComment(tx.QueryRow(ctx, editCommentSQL, id, body), &c))
	return c, wrap("edit a comment", err)
}

// DeleteComment soft-deletes a live comment the current user wrote; any
// other comment is ErrNotFound.
func DeleteComment(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	tag, err := tx.Exec(ctx, deleteCommentSQL, id)
	if err != nil {
		return wrap("delete a comment", err)
	}
	return wrap("delete a comment", affected(tag.RowsAffected()))
}
