package ops

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/eswan18/gray/api/internal/store"
	"github.com/eswan18/gray/api/wire"
)

// ListLabels lists the live labels of a live project the caller is a member
// of; any other project is NOT_FOUND. Sort keys are name, created_at and
// updated_at; the default is name ascending.
func (o *Ops) ListLabels(ctx context.Context, userID, projectID uuid.UUID, lp ListParams) ([]wire.Label, error) {
	page, err := lp.page()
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
// characters, and must not be the name of another live label of the
// project.
func (o *Ops) CreateLabel(ctx context.Context, userID, projectID uuid.UUID, in wire.LabelCreate) (wire.Label, error) {
	errs := fieldErrors{}
	name := normalizeText(errs, "name", in.Name, maxName)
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

// GetLabel returns a live label of a live project the caller is a member
// of.
func (o *Ops) GetLabel(ctx context.Context, userID, labelID uuid.UUID) (wire.Label, error) {
	var l wire.Label
	err := o.pool.WithUser(ctx, userID, func(tx pgx.Tx) error {
		var err error
		l, err = store.GetLabel(ctx, tx, labelID)
		return err
	})
	if err != nil {
		return wire.Label{}, o.fail(ctx, "get label", err)
	}
	return l, nil
}

// UpdateLabel renames a label, under CreateLabel's rules for the name, which
// may not be null. A label never changes project. An empty patch changes
// nothing and returns the label.
func (o *Ops) UpdateLabel(ctx context.Context, userID, labelID uuid.UUID, patch wire.LabelPatch) (wire.Label, error) {
	errs := fieldErrors{}
	var name string
	if patch.Name.Set {
		notNull(errs, "name", patch.Name.Null)
		if !patch.Name.Null {
			name = normalizeText(errs, "name", patch.Name.Value, maxName)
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

// DeleteLabel soft-deletes a label and, in the same transaction, takes it
// off every task it is on, so that no live link to it is left to pin a task
// to its project.
func (o *Ops) DeleteLabel(ctx context.Context, userID, labelID uuid.UUID) error {
	err := o.pool.WithUser(ctx, userID, func(tx pgx.Tx) error {
		return store.DeleteLabel(ctx, tx, labelID)
	})
	if err != nil {
		return o.fail(ctx, "delete label", err)
	}
	return nil
}
