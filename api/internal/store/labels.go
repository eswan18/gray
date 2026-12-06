package store

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/eswan18/gray/api/wire"
)

// A label belongs to one project, which it never leaves: gray_app may not
// update labels.project_id. It is visible to the project's members, and
// found only while it and its project are live. Its name is unique among
// the project's live labels ignoring case (migration 0014).

const labelColumns = `l.id, l.project_id, l.name, l.created_at, l.updated_at`

// labelKeyOpen and labelKeyClose, around a name, are its folded key: the
// expression migration 0014's live unique index,
// labels_project_id_folded_name_live_key, compares names by, character for
// character, so that a lookup by it finds exactly the label the index
// would refuse a name for. Such a lookup reads the project's live labels
// through that index by project_id, the folded comparison a filter: under
// row-level security Postgres evaluates no function that is not
// leakproof, as casefold is not, before the policy. It is typed entry's
// Key (internal/cli/typed) in SQL: Unicode's composed form, each run of
// the 25 White_Space characters one space and none around the name, then
// Unicode's simple case folding (casefold, under the builtin C.UTF-8
// locale). TestLabelKeyIsTypedEntrysKey (internal/clitest) compares the
// two, and TestLabelNameIndex (internal/dbtest) holds this text to the
// index's.
const (
	labelKeyOpen  = `casefold(btrim(regexp_replace(normalize(`
	labelKeyClose = `, NFC), '[\t\n\v\f\r \U00000085\U000000a0\U00001680\U00002000\U00002001\U00002002\U00002003\U00002004` +
		`\U00002005\U00002006\U00002007\U00002008\U00002009\U0000200a\U00002028\U00002029\U0000202f\U0000205f\U00003000]+', ` +
		`' ', 'g'), ' '))`
)

// LabelKeySQL is the folded key of the text $1, for tests that hold the
// store's key to the index's and to typed entry's.
const LabelKeySQL = `SELECT ` + labelKeyOpen + `$1::text` + labelKeyClose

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

	// The live label of the live project $1 whose name folds as $2 does: the
	// one the live unique index would refuse $2 for. The index allows at
	// most one.
	createLabelTakenSQL = `SELECT l.name FROM gray.labels l
WHERE l.project_id = $1 AND l.deleted_at IS NULL
  AND ` + labelKeyOpen + `l.name` + labelKeyClose + ` = ` + labelKeyOpen + `$2::text` + labelKeyClose + `
  AND ` + labelProjectIsLive

	// The live label, other than the label $1, of $1's project whose name
	// folds as $2 does, while $1 and its project are live. The project is
	// read by the label's id, in a sub-select of its own, never by a join
	// of labels to labels (api/CLAUDE.md, "A task's labels are looked up
	// one link at a time"), so each read of labels is bounded by its key.
	renameLabelTakenSQL = `SELECT o.name FROM gray.labels o
WHERE o.project_id = (SELECT l.project_id FROM gray.labels l
                      WHERE l.id = $1 AND l.deleted_at IS NULL AND ` + labelProjectIsLive + `)
  AND o.id <> $1 AND o.deleted_at IS NULL
  AND ` + labelKeyOpen + `o.name` + labelKeyClose + ` = ` + labelKeyOpen + `$2::text` + labelKeyClose

	renameLabelSQL = `UPDATE gray.labels AS l SET name = $2
WHERE l.id = $1 AND l.deleted_at IS NULL AND ` + labelProjectIsLive + `
RETURNING ` + labelColumns

	deleteLabelSQL = `UPDATE gray.labels AS l SET deleted_at = now()
WHERE l.id = $1 AND l.deleted_at IS NULL AND ` + labelProjectIsLive

	// Retires every live link to a label. A live task_labels row whose label
	// is deleted is invisible in gray.tasks_computed but still pins its task
	// to the label's project, so deleting a label must do this too.
	//
	// The links are found by their tasks: a live link is in its label's
	// project (the check_task_label_in_project trigger), so its task is one
	// of that project's, and task_id = ANY of those, deleted ones included,
	// is a condition on the leading column of every index on task_labels
	// but the primary key (migration 0011), which any scan of one of them
	// therefore uses. Named by label_id alone, the links could be reached
	// only through a condition on a later column, and Postgres skip scanned
	// the live unique index, or read a whole one in a bitmap scan, reading
	// every user's entries with the policy's array.
	//
	// It answers how many of the links it retired belong to a live task:
	// the tasks the label came off. A deleted task keeps its links, and its
	// link is retired too, but it is no task anyone sees. Those are read as
	// the links are found, the project's live tasks by equality on
	// project_id, and compared by = ANY: no join, and no read of a task by
	// any other key.
	unlinkLabelSQL = `WITH retired AS (
  UPDATE gray.task_labels SET deleted_at = now()
  WHERE label_id = $1 AND deleted_at IS NULL
    AND task_id = ANY (ARRAY(
        SELECT t.id FROM gray.tasks t
        WHERE t.project_id = (SELECT l.project_id FROM gray.labels l WHERE l.id = $1)
    ))
  RETURNING task_id)
SELECT count(*) FROM retired
WHERE task_id = ANY (ARRAY(
    SELECT t.id FROM gray.tasks t
    WHERE t.project_id = (SELECT l.project_id FROM gray.labels l WHERE l.id = $1) AND t.deleted_at IS NULL
))`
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

// LabelNameTakenError is a name another live label of the project has
// already, ignoring case, as the live unique index compares names
// (labelKeyOpen): Existing is that label's name, as it is spelled. The
// name is in the field, never in the error's text.
type LabelNameTakenError struct{ Existing string }

func (e *LabelNameTakenError) Error() string {
	return "another live label of the project has that name, ignoring case"
}

// labelNameTaken is a *LabelNameTakenError for the label's name row reads,
// or nil when it reads none.
func labelNameTaken(row pgx.Row) error {
	var existing string
	err := row.Scan(&existing)
	switch {
	case err == nil:
		return &LabelNameTakenError{Existing: existing}
	case errors.Is(err, pgx.ErrNoRows):
		return nil
	}
	return err
}

// CreateLabel makes a label named name in a live project the caller can
// see, and is ErrNotFound for any other. A name another live label of the
// project has, ignoring case, is a *LabelNameTakenError naming that label,
// read first; the live unique index refuses one that a concurrent request
// gave a label after that read.
func CreateLabel(ctx context.Context, tx pgx.Tx, projectID uuid.UUID, name string) (wire.Label, error) {
	if err := labelNameTaken(tx.QueryRow(ctx, createLabelTakenSQL, projectID, name)); err != nil {
		return wire.Label{}, wrap("create a label", err)
	}
	var l wire.Label
	err := noRow(scanLabel(tx.QueryRow(ctx, createLabelSQL, projectID, name), &l))
	return l, wrap("create a label", err)
}

// RenameLabel sets a live label's name, under CreateLabel's rule; a label
// may take its own name in another case.
func RenameLabel(ctx context.Context, tx pgx.Tx, id uuid.UUID, name string) (wire.Label, error) {
	if err := labelNameTaken(tx.QueryRow(ctx, renameLabelTakenSQL, id, name)); err != nil {
		return wire.Label{}, wrap("rename a label", err)
	}
	var l wire.Label
	err := noRow(scanLabel(tx.QueryRow(ctx, renameLabelSQL, id, name), &l))
	return l, wrap("rename a label", err)
}

// DeleteLabel soft-deletes a live label and every live task_labels row that
// points at it, a deleted task's included, in the caller's transaction, and
// returns how many live tasks it took the label off.
func DeleteLabel(ctx context.Context, tx pgx.Tx, id uuid.UUID) (int, error) {
	tag, err := tx.Exec(ctx, deleteLabelSQL, id)
	if err != nil {
		return 0, wrap("delete a label", err)
	}
	if err := affected(tag.RowsAffected()); err != nil {
		return 0, wrap("delete a label", err)
	}
	var tasks int
	if err := tx.QueryRow(ctx, unlinkLabelSQL, id).Scan(&tasks); err != nil {
		return 0, wrap("remove a deleted label from its tasks", err)
	}
	return tasks, nil
}
