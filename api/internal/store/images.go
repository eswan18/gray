package store

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const (
	draftLifetime = "interval '24 hours'"

	lockUploaderSQL = `SELECT id FROM gray.users WHERE id = gray.current_user_id() FOR NO KEY UPDATE`

	expireImagesSQL = `UPDATE gray.images SET deleted_at = now()
WHERE created_by = gray.current_user_id() AND task_id IS NULL AND deleted_at IS NULL
  AND created_at <= now() - ` + draftLifetime

	createImageSQL = `INSERT INTO gray.images (created_by, media_type, data, object_size)
SELECT gray.current_user_id(), $1, $2::bytea, $3::integer
WHERE (SELECT coalesce(sum(coalesce(object_size, octet_length(data))), 0) FROM gray.images
       WHERE created_by = gray.current_user_id() AND deleted_at IS NULL)
       + coalesce($3::integer, octet_length($2::bytea)) <= $4::bigint
RETURNING id`

	abortImageSQL = `UPDATE gray.images SET deleted_at = now(),
 purged_at = CASE WHEN $2::boolean THEN now() END
WHERE id = $1 AND task_id IS NULL AND deleted_at IS NULL AND object_size IS NOT NULL`

	pendingImagesSQL = `SELECT id FROM gray.images
WHERE removed_by = gray.current_user_id() AND purged_at IS NULL
  AND deleted_at IS NOT NULL AND object_size IS NOT NULL
ORDER BY deleted_at LIMIT 32`

	purgedImagesSQL = `UPDATE gray.images SET purged_at = now()
WHERE id = ANY($1::uuid[]) AND removed_by = gray.current_user_id()
  AND deleted_at IS NOT NULL AND purged_at IS NULL`

	getImageSQL = `SELECT media_type, data, coalesce(object_size, 0) FROM gray.images i
WHERE i.id = $1 AND i.deleted_at IS NULL AND
CASE WHEN i.task_id IS NULL THEN i.created_at > now() - ` + draftLifetime + `
ELSE (SELECT true FROM gray.tasks_computed t WHERE t.id = i.task_id)
  AND (i.comment_id IS NULL OR (SELECT true FROM gray.comments c
       WHERE c.id = i.comment_id AND c.task_id = i.task_id AND c.deleted_at IS NULL)) END`

	attachImagesSQL = `UPDATE gray.images SET task_id = $1, comment_id = $2
WHERE id = ANY($3::uuid[]) AND deleted_at IS NULL AND
((task_id IS NULL AND created_at > now() - ` + draftLifetime + `)
  OR (task_id = $1 AND comment_id IS NOT DISTINCT FROM $2))`

	removeImagesSQL = `UPDATE gray.images SET deleted_at = now()
WHERE task_id = $1 AND comment_id IS NOT DISTINCT FROM $2::uuid AND deleted_at IS NULL
  AND NOT (id = ANY(coalesce($3::uuid[], '{}')))`

	deleteProjectImagesSQL = `UPDATE gray.images SET deleted_at = now()
WHERE task_id = ANY(ARRAY(SELECT id FROM gray.tasks WHERE project_id = $1)) AND deleted_at IS NULL`

	deleteTaskImagesSQL = `UPDATE gray.images SET deleted_at = now() WHERE task_id = $1 AND deleted_at IS NULL`

	deleteCommentImagesSQL = `UPDATE gray.images SET deleted_at = now() WHERE comment_id = $1 AND deleted_at IS NULL`
)

// CreateImage holds the user's lock across the quota check and insert.
// A fresh statement after the lock sees any concurrent upload that won.
// Only the uploader's live, visible images count. Expired drafts already
// read as missing, and give back their bytes here.
func CreateImage(ctx context.Context, tx pgx.Tx, mediaType string, data []byte, objectSize *int, quota int) (uuid.UUID, error) {
	var id uuid.UUID
	if _, err := tx.Exec(ctx, lockUploaderSQL); err != nil {
		return id, wrap("lock the uploader", err)
	}
	if _, err := tx.Exec(ctx, expireImagesSQL); err != nil {
		return id, wrap("expire image drafts", err)
	}
	err := tx.QueryRow(ctx, createImageSQL, mediaType, data, objectSize, quota).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return id, ErrImageQuota
	}
	return id, wrap("upload an image", err)
}

var ErrImageQuota = errors.New("store: image storage full")

// An upload that failed never returns an ID. Release its quota and
// queue cleanup unless the name already belonged to another object.
func AbortImage(ctx context.Context, tx pgx.Tx, id uuid.UUID, skipDelete bool) error {
	_, err := tx.Exec(ctx, abortImageSQL, id, skipDelete)
	return wrap("retire failed upload", err)
}

func PendingImages(ctx context.Context, tx pgx.Tx) ([]uuid.UUID, error) {
	rows, err := tx.Query(ctx, pendingImagesSQL)
	if err != nil {
		return nil, wrap("find retired images", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	return ids, wrap("list retired images", err)
}

func MarkPurged(ctx context.Context, tx pgx.Tx, ids []uuid.UUID) error {
	_, err := tx.Exec(ctx, purgedImagesSQL, ids)
	return wrap("record image cleanup", err)
}

// Image has either the size of an object named by the image ID, or
// inline bytes for local development, previews and pre-bucket uploads.
type Image struct {
	MediaType  string
	Inline     []byte
	ObjectSize int
}

// GetImage requires a live task and project, and a live comment when
// present. A draft has neither and is private by policy.
func GetImage(ctx context.Context, tx pgx.Tx, id uuid.UUID) (Image, error) {
	var i Image
	err := tx.QueryRow(ctx, getImageSQL, id).Scan(&i.MediaType, &i.Inline, &i.ObjectSize)
	return i, wrap("read an image", noRow(err))
}

// SetImages runs after the parent write, under its lock. Each distinct
// reference must name the caller's unexpired draft or already belong to
// this exact field (including on a retried PATCH). A mismatch rolls the
// whole edit back. Only edits have old references to retire.
func SetImages(ctx context.Context, tx pgx.Tx, taskID uuid.UUID, commentID *uuid.UUID, ids []uuid.UUID, editing bool) error {
	if len(ids) > 0 {
		tag, err := tx.Exec(ctx, attachImagesSQL, taskID, commentID, ids)
		if err != nil {
			return wrap("attach images", err)
		}
		if tag.RowsAffected() != int64(len(ids)) {
			return ErrNotFound
		}
	}
	if editing {
		_, err := tx.Exec(ctx, removeImagesSQL, taskID, commentID, ids)
		return wrap("remove images", err)
	}
	return nil
}

func DeleteTaskImages(ctx context.Context, tx pgx.Tx, taskID uuid.UUID) error {
	_, err := tx.Exec(ctx, deleteTaskImagesSQL, taskID)
	return wrap("remove a task's images", err)
}

func DeleteCommentImages(ctx context.Context, tx pgx.Tx, commentID uuid.UUID) error {
	_, err := tx.Exec(ctx, deleteCommentImagesSQL, commentID)
	return wrap("remove a comment's images", err)
}

func DeleteProjectImages(ctx context.Context, tx pgx.Tx, projectID uuid.UUID) error {
	_, err := tx.Exec(ctx, deleteProjectImagesSQL, projectID)
	return wrap("remove a project's images", err)
}
