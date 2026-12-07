package ops

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/eswan18/gray/api/internal/rules"
	"github.com/eswan18/gray/api/internal/store"
	"github.com/eswan18/gray/api/wire"
)

// ListLabels lists the live labels of a live project the caller is a member
// of; any other project is NOT_FOUND. Sort keys are name, created_at and
// updated_at; the default is name ascending.
func (o *Ops) ListLabels(ctx context.Context, userID, projectID uuid.UUID, lp wire.ListParams) ([]wire.Label, error) {
	page, err := page(lp)
	if err != nil {
		return nil, err
	}
	var list []wire.Label
	err = o.pool.WithUser(ctx, userID, func(tx pgx.Tx) error {
		var err error
		list, err = store.ListLabels(ctx, tx, projectID, page)
		return err
	})
	if err != nil {
		return nil, o.fail(ctx, "list labels", err)
	}
	return list, nil
}

// CreateLabel makes a label in a live project the caller is a member of;
// any other project is NOT_FOUND. The name is trimmed, must be 1 to 100
// characters, must not look like a date shortcut's body, such as 3d
// (labelName), and must not be the name of another live label of the
// project, ignoring case (migration 0014): one that is is refused on the
// field name, naming that label as it is spelled (labelNameTaken).
func (o *Ops) CreateLabel(ctx context.Context, userID, projectID uuid.UUID, in wire.LabelCreate) (wire.Label, error) {
	errs := fieldErrors{}
	name := labelName(errs, in.Name)
	if err := errs.err(); err != nil {
		return wire.Label{}, err
	}
	var l wire.Label
	err := o.pool.WithUser(ctx, userID, func(tx pgx.Tx) error {
		var err error
		l, err = store.CreateLabel(ctx, tx, projectID, name)
		return err
	})
	if err != nil {
		return wire.Label{}, o.fail(ctx, "create label", err)
	}
	return l, nil
}

// labelName is normalizeText for a label's name, which also must not be
// shaped like the body of a relative date shortcut, such as 3d, 10W or 1m
// (rules.IsDateShortcutName): in typed task entry, a plus and then such a
// name is a date. The database refuses a live label so named too
// (migration 0012, labels_name_not_a_date_shortcut).
func labelName(errs fieldErrors, s string) string {
	name := normalizeText(errs, "name", s, maxName)
	if rules.IsDateShortcutName(name) {
		errs.add("name", rules.DateShortcutNameMessage)
	}
	return name
}

// UpdateLabel renames a label, under CreateLabel's rules for the name, which
// may not be null; a label may take its own name in another case. A label
// never changes project. An empty patch changes nothing and returns the
// label.
func (o *Ops) UpdateLabel(ctx context.Context, userID, labelID uuid.UUID, patch wire.LabelPatch) (wire.Label, error) {
	errs := fieldErrors{}
	var name string
	if patch.Name.Set {
		notNull(errs, "name", patch.Name.Null)
		if !patch.Name.Null {
			name = labelName(errs, patch.Name.Value)
		}
	}
	if err := errs.err(); err != nil {
		return wire.Label{}, err
	}
	var l wire.Label
	err := o.pool.WithUser(ctx, userID, func(tx pgx.Tx) error {
		var err error
		if patch.Name.Set {
			l, err = store.RenameLabel(ctx, tx, labelID, name)
		} else {
			l, err = store.GetLabel(ctx, tx, labelID)
		}
		return err
	})
	if err != nil {
		return wire.Label{}, o.fail(ctx, "update label", err)
	}
	return l, nil
}

// DeletedLabel is what DeleteLabel deleted, as it was just before.
type DeletedLabel struct {
	ID   uuid.UUID
	Name string
	// Project is the name of the label's project.
	Project string
	// Tasks is how many live tasks it was taken off; a deleted task, whose
	// link is retired too, is not counted.
	Tasks int
}

// DeleteLabel soft-deletes a label and, in the same transaction, takes it
// off every task it is on, so that no live link to it is left to pin a task
// to its project. It returns the label, its project's name and how many
// tasks it came off, read in the delete's own transaction.
func (o *Ops) DeleteLabel(ctx context.Context, userID, labelID uuid.UUID) (DeletedLabel, error) {
	var d DeletedLabel
	err := o.pool.WithUser(ctx, userID, func(tx pgx.Tx) error {
		l, err := store.GetLabel(ctx, tx, labelID)
		if err != nil {
			return err
		}
		p, err := store.GetProject(ctx, tx, l.ProjectID)
		if err != nil {
			return err
		}
		tasks, err := store.DeleteLabel(ctx, tx, labelID)
		if err != nil {
			return err
		}
		d = DeletedLabel{ID: l.ID, Name: l.Name, Project: p.Name, Tasks: tasks}
		return nil
	})
	if err != nil {
		return DeletedLabel{}, o.fail(ctx, "delete label", err)
	}
	return d, nil
}
