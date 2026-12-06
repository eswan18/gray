package store

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/eswan18/gray/api/wire"
)

// A project is visible to its members (row-level security) and live when
// its deleted_at is null. gray_app cannot insert into gray.projects: a
// project is made by gray.create_project, which also makes the caller its
// owner.

// projectColumns are a project's columns as wire.Project has them, for
// gray.projects aliased p. is_personal is true for the current user's own
// personal project; users' row-level security shows only that user's row.
const projectColumns = `p.id, p.name,
    EXISTS (SELECT 1 FROM gray.users u
            WHERE u.id = gray.current_user_id() AND u.personal_project_id = p.id) AS is_personal,
    p.created_at, p.updated_at`

const (
	listProjectsSQL = `SELECT ` + projectColumns + `
FROM gray.projects p
WHERE p.deleted_at IS NULL`

	getProjectSQL = `SELECT ` + projectColumns + `
FROM gray.projects p
WHERE p.id = $1 AND p.deleted_at IS NULL`

	projectIsLiveSQL = `SELECT EXISTS (SELECT 1 FROM gray.projects WHERE id = $1 AND deleted_at IS NULL)`

	createProjectSQL = `SELECT gray.create_project($1::text)`

	renameProjectSQL = `UPDATE gray.projects AS p SET name = $2
WHERE p.id = $1 AND p.deleted_at IS NULL
RETURNING ` + projectColumns

	// The personal-project test is repeated here, so that the guard holds
	// even if a caller skips its own check. It sees only the current
	// user's users row, so it guards only their own personal project.
	deleteProjectSQL = `UPDATE gray.projects AS p SET deleted_at = now()
WHERE p.id = $1 AND p.deleted_at IS NULL
  AND NOT EXISTS (SELECT 1 FROM gray.users u WHERE u.personal_project_id = p.id)`

	// What a project's delete takes with it: its live open tasks, its live
	// done tasks and its live labels, each a scalar sub-select bounded by
	// equality on project_id, the leading column of tasks_project_id_id_idx
	// and of labels_project_id_name_live_key, so that each reads the one
	// project's rows and no other's. It reads gray.tasks, not
	// gray.tasks_computed, since it counts rows rather than returning
	// tasks: an expired task, whose completed_at is null, is open.
	projectContentsSQL = `SELECT
    (SELECT count(*) FROM gray.tasks t
     WHERE t.project_id = $1 AND t.deleted_at IS NULL AND t.completed_at IS NULL),
    (SELECT count(*) FROM gray.tasks t
     WHERE t.project_id = $1 AND t.deleted_at IS NULL AND t.completed_at IS NOT NULL),
    (SELECT count(*) FROM gray.labels l
     WHERE l.project_id = $1 AND l.deleted_at IS NULL)`
)

var projectList = listQuery{
	query: listProjectsSQL,
	sorts: map[string]string{
		"name":       "p.name",
		"created_at": "p.created_at",
		"updated_at": "p.updated_at",
	},
	defaultSort: "created_at",
	tiebreak:    "p.id",
	page:        "LIMIT $1 OFFSET $2",
}

func scanProject(row pgx.Row, p *wire.Project) error {
	if err := row.Scan(&p.ID, &p.Name, &p.IsPersonal, &p.CreatedAt, &p.UpdatedAt); err != nil {
		return err
	}
	utc(&p.CreatedAt, &p.UpdatedAt)
	return nil
}

// ListProjects lists the live projects the caller is a member of. Sort keys:
// name, created_at (the default), updated_at.
func ListProjects(ctx context.Context, tx pgx.Tx, page Page) ([]wire.Project, error) {
	rows, err := queryList(ctx, tx, projectList, page)
	if err != nil {
		return nil, wrap("list projects", err)
	}
	list, err := collect(rows, scanProject)
	return list, wrap("list projects", err)
}

// GetProject reads a live project the caller is a member of.
func GetProject(ctx context.Context, tx pgx.Tx, id uuid.UUID) (wire.Project, error) {
	var p wire.Project
	err := noRow(scanProject(tx.QueryRow(ctx, getProjectSQL, id), &p))
	return p, wrap("read a project", err)
}

// checkProject answers ErrNotFound unless the project is live and the
// caller is a member of it.
func checkProject(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	var ok bool
	if err := tx.QueryRow(ctx, projectIsLiveSQL, id).Scan(&ok); err != nil {
		return wrap("look up a project", err)
	}
	return found(ok)
}

// CreateProject makes a project named name, with the caller as its owner.
func CreateProject(ctx context.Context, tx pgx.Tx, name string) (wire.Project, error) {
	var id uuid.UUID
	if err := tx.QueryRow(ctx, createProjectSQL, name).Scan(&id); err != nil {
		return wire.Project{}, wrap("create a project", err)
	}
	return GetProject(ctx, tx, id)
}

// RenameProject sets a live project's name.
func RenameProject(ctx context.Context, tx pgx.Tx, id uuid.UUID, name string) (wire.Project, error) {
	var p wire.Project
	err := noRow(scanProject(tx.QueryRow(ctx, renameProjectSQL, id, name), &p))
	return p, wrap("rename a project", err)
}

// ProjectContents counts what a project holds: its live tasks that are open
// (completed_at null, expired ones included) and done, and its live labels.
// It counts only what the caller can see, which for a project the caller
// is a member of is all of it; the caller reads the project first.
func ProjectContents(ctx context.Context, tx pgx.Tx, projectID uuid.UUID) (open, done, labels int, err error) {
	if err := tx.QueryRow(ctx, projectContentsSQL, projectID).Scan(&open, &done, &labels); err != nil {
		return 0, 0, 0, wrap("count a project's contents", err)
	}
	return open, done, labels, nil
}

// DeleteProject soft-deletes a live project that is not the caller's
// personal project, and nothing else: its labels, tasks and comments are
// then not found because their project is deleted. The caller checks for
// the personal project first, to say why; here it is simply not found.
func DeleteProject(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	tag, err := tx.Exec(ctx, deleteProjectSQL, id)
	if err != nil {
		return wrap("delete a project", err)
	}
	return wrap("delete a project", affected(tag.RowsAffected()))
}
