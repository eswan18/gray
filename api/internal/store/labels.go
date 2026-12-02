package store

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/eswan18/gray/api/wire"
)

// A label belongs to one project, which it never leaves: gray_app may not
// update labels.project_id. It is visible to the project's members, and
// found only while it and its project are live.

const labelColumns = `l.id, l.project_id, l.name, l.created_at, l.updated_at`

// labelProjectIsLive is true when the project of the label aliased l is
// live.
const labelProjectIsLive = `EXISTS (SELECT 1 FROM gray.projects p WHERE p.id = l.project_id AND p.deleted_at IS NULL)`

const (
	listLabelsSQL = `SELECT ` + labelColumns + `
FROM gray.labels l
WHERE l.project_id = $1 AND l.deleted_at IS NULL AND ` + labelProjectIsLive

	getLabelSQL = `SELECT ` + labelColumns + `
FROM gray.labels l
WHERE l.id = $1 AND l.deleted_at IS NULL AND ` + labelProjectIsLive

	// Inserts nothing, and so returns no row, unless the project is live and
	// the caller can see it.
	createLabelSQL = `INSERT INTO gray.labels AS l (project_id, name)
SELECT p.id, $2::text FROM gray.projects p WHERE p.id = $1 AND p.deleted_at IS NULL
RETURNING ` + labelColumns

	renameLabelSQL = `UPDATE gray.labels AS l SET name = $2
WHERE l.id = $1 AND l.deleted_at IS NULL AND ` + labelProjectIsLive + `
RETURNING ` + labelColumns

	deleteLabelSQL = `UPDATE gray.labels AS l SET deleted_at = now()
WHERE l.id = $1 AND l.deleted_at IS NULL AND ` + labelProjectIsLive

	// Retires every live link to a label. A live task_labels row whose label
	// is deleted is invisible in gray.tasks_computed but still pins its task
	// to the label's project, so deleting a label must do this too.
	unlinkLabelSQL = `UPDATE gray.task_labels SET deleted_at = now()
WHERE label_id = $1 AND deleted_at IS NULL`
)

var labelList = listQuery{
	query: listLabelsSQL,
	sorts: map[string]string{
		"name":       "l.name",
		"created_at": "l.created_at",
		"updated_at": "l.updated_at",
	},
	defaultSort: "name",
	tiebreak:    "l.id",
	page:        "LIMIT $2 OFFSET $3",
}

func scanLabel(row pgx.Row, l *wire.Label) error {
	if err := row.Scan(&l.ID, &l.ProjectID, &l.Name, &l.CreatedAt, &l.UpdatedAt); err != nil {
		return err
	}
	utc(&l.CreatedAt, &l.UpdatedAt)
	return nil
}

// ListLabels lists a live project's live labels. A project that is deleted
// or that the caller cannot see is ErrNotFound. Sort keys: name (the
// default), created_at, updated_at.
func ListLabels(ctx context.Context, tx pgx.Tx, projectID uuid.UUID, page Page) ([]wire.Label, error) {
	if err := labelList.checkSort(page); err != nil {
		return nil, wrap("list labels", err)
	}
	if err := checkProject(ctx, tx, projectID); err != nil {
		return nil, wrap("list labels", err)
	}
	rows, err := queryList(ctx, tx, labelList, page, projectID)
	if err != nil {
		return nil, wrap("list labels", err)
	}
	list, err := collect(rows, scanLabel)
	return list, wrap("list labels", err)
}

// GetLabel reads a live label of a live project.
func GetLabel(ctx context.Context, tx pgx.Tx, id uuid.UUID) (wire.Label, error) {
	var l wire.Label
	err := noRow(scanLabel(tx.QueryRow(ctx, getLabelSQL, id), &l))
	return l, wrap("read a label", err)
}

// CreateLabel makes a label named name in a live project the caller can
// see, and is ErrNotFound for any other.
func CreateLabel(ctx context.Context, tx pgx.Tx, projectID uuid.UUID, name string) (wire.Label, error) {
	var l wire.Label
	err := noRow(scanLabel(tx.QueryRow(ctx, createLabelSQL, projectID, name), &l))
	return l, wrap("create a label", err)
}

// RenameLabel sets a live label's name.
func RenameLabel(ctx context.Context, tx pgx.Tx, id uuid.UUID, name string) (wire.Label, error) {
	var l wire.Label
	err := noRow(scanLabel(tx.QueryRow(ctx, renameLabelSQL, id, name), &l))
	return l, wrap("rename a label", err)
}

// DeleteLabel soft-deletes a live label and every live task_labels row that
// points at it, in the caller's transaction.
func DeleteLabel(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	tag, err := tx.Exec(ctx, deleteLabelSQL, id)
	if err != nil {
		return wrap("delete a label", err)
	}
	if err := affected(tag.RowsAffected()); err != nil {
		return wrap("delete a label", err)
	}
	if _, err := tx.Exec(ctx, unlinkLabelSQL, id); err != nil {
		return wrap("remove a deleted label from its tasks", err)
	}
	return nil
}
