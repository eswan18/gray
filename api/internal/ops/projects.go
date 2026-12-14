package ops

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/eswan18/gray/api/internal/store"
	"github.com/eswan18/gray/api/wire"
)

// ListProjects lists the live projects the caller is a member of. Sort keys
// are name, created_at and updated_at; the default is created_at ascending,
// so the personal project, made at sign-up, comes first.
func (o *Ops) ListProjects(ctx context.Context, userID uuid.UUID, lp wire.ListParams) ([]wire.Project, error) {
	page, err := page(lp)
	if err != nil {
		return nil, err
	}
	var list []wire.Project
	err = o.pool.WithUser(ctx, userID, func(tx pgx.Tx) error {
		var err error
		list, err = store.ListProjects(ctx, tx, page)
		return err
	})
	if err != nil {
		return nil, o.fail(ctx, "list projects", err)
	}
	return list, nil
}

// CreateProject makes a project, through gray.create_project, with the
// caller as its owner. The name is trimmed and must be 1 to 100 characters;
// names need not be unique.
func (o *Ops) CreateProject(ctx context.Context, userID uuid.UUID, in wire.ProjectCreate) (wire.Project, error) {
	errs := fieldErrors{}
	name := normalizeText(errs, "name", in.Name, maxName)
	if err := errs.err(); err != nil {
		return wire.Project{}, err
	}
	var p wire.Project
	err := o.pool.WithUser(ctx, userID, func(tx pgx.Tx) error {
		var err error
		p, err = store.CreateProject(ctx, tx, name)
		return err
	})
	if err != nil {
		return wire.Project{}, o.fail(ctx, "create project", err)
	}
	return p, nil
}

// GetProject returns a live project the caller is a member of.
func (o *Ops) GetProject(ctx context.Context, userID, projectID uuid.UUID) (wire.Project, error) {
	var p wire.Project
	err := o.pool.WithUser(ctx, userID, func(tx pgx.Tx) error {
		var err error
		p, err = store.GetProject(ctx, tx, projectID)
		return err
	})
	if err != nil {
		return wire.Project{}, o.fail(ctx, "get project", err)
	}
	return p, nil
}

// UpdateProject renames a live project the caller is a member of. The name,
// when given, is trimmed and must be 1 to 100 characters; it may not be
// null. An empty patch changes nothing and returns the project.
func (o *Ops) UpdateProject(ctx context.Context, userID, projectID uuid.UUID, patch wire.ProjectPatch) (wire.Project, error) {
	errs := fieldErrors{}
	var name string
	if patch.Name.Set {
		notNull(errs, "name", patch.Name.Null)
		if !patch.Name.Null {
			name = normalizeText(errs, "name", patch.Name.Value, maxName)
		}
	}
	if err := errs.err(); err != nil {
		return wire.Project{}, err
	}
	var p wire.Project
	err := o.pool.WithUser(ctx, userID, func(tx pgx.Tx) error {
		var err error
		if patch.Name.Set {
			p, err = store.RenameProject(ctx, tx, projectID, name)
		} else {
			p, err = store.GetProject(ctx, tx, projectID)
		}
		return err
	})
	if err != nil {
		return wire.Project{}, o.fail(ctx, "update project", err)
	}
	return p, nil
}

// DeletedProject is what DeleteProject deleted, as it was just before: the
// project, and how many of its live tasks were open (expired ones among
// them) and done, and how many live labels it had, all of which are not
// found once it is deleted.
type DeletedProject struct {
	ID                           uuid.UUID
	Name                         string
	OpenTasks, DoneTasks, Labels int
}

// DeleteProject soft-deletes a live project the caller is a member of. The
// caller's personal project cannot be deleted (VALIDATION_ERROR), and is
// refused before anything is counted. The project's images are retired.
// Its labels, tasks and comments then read as missing through the project.
// It returns the project and what it held, read in the delete's own
// transaction.
func (o *Ops) DeleteProject(ctx context.Context, userID, projectID uuid.UUID) (DeletedProject, error) {
	var d DeletedProject
	err := o.pool.WithUser(ctx, userID, func(tx pgx.Tx) error {
		p, err := store.GetProject(ctx, tx, projectID)
		if err != nil {
			return err
		}
		// IsPersonal comes from the database; the store's delete also
		// refuses the personal project, so this only chooses the answer.
		if p.IsPersonal {
			return Validation("The personal project cannot be deleted", nil)
		}
		open, done, labels, err := store.ProjectContents(ctx, tx, projectID)
		if err != nil {
			return err
		}
		if err := store.DeleteProject(ctx, tx, projectID); err != nil {
			return err
		}
		if err := store.DeleteProjectImages(ctx, tx, projectID); err != nil {
			return err
		}
		d = DeletedProject{ID: p.ID, Name: p.Name, OpenTasks: open, DoneTasks: done, Labels: labels}
		return nil
	})
	if err != nil {
		return DeletedProject{}, o.fail(ctx, "delete project", err)
	}
	o.cleanImages(ctx, userID)
	return d, nil
}
