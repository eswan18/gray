package store

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/eswan18/gray/api/wire"
)

// A saved filter belongs to one user, whom its policies compare with the
// current user, so the caller sees only their own. It is found only while
// it is live. where_clause is the user's text as they wrote it; it is
// parsed again every time it runs, and never run as it is.

const filterColumns = `f.id, f.name, f.where_clause, f.position, f.created_at, f.updated_at`

const (
	listFiltersSQL = `SELECT ` + filterColumns + `
FROM gray.filters f
WHERE f.deleted_at IS NULL`

	getFilterSQL = `SELECT ` + filterColumns + `
FROM gray.filters f
WHERE f.id = $1 AND f.deleted_at IS NULL`

	// The owner is the current user, as the filters_insert policy also
	// requires.
	createFilterSQL = `INSERT INTO gray.filters AS f (user_id, name, where_clause, position)
VALUES (gray.current_user_id(), $1, $2, $3)
RETURNING ` + filterColumns

	// Each field is written only when its flag is true; otherwise the CASE
	// keeps its value.
	updateFilterSQL = `UPDATE gray.filters AS f SET
    name         = CASE WHEN $2::boolean THEN $3::text ELSE f.name END,
    where_clause = CASE WHEN $4::boolean THEN $5::text ELSE f.where_clause END,
    position     = CASE WHEN $6::boolean THEN $7::text ELSE f.position END
WHERE f.id = $1 AND f.deleted_at IS NULL
RETURNING ` + filterColumns

	deleteFilterSQL = `UPDATE gray.filters AS f SET deleted_at = now()
WHERE f.id = $1 AND f.deleted_at IS NULL`
)

var filterList = listQuery{
	query: listFiltersSQL,
	sorts: map[string]string{
		"name":       "f.name",
		"position":   "f.position",
		"created_at": "f.created_at",
		"updated_at": "f.updated_at",
	},
	defaultSort: "name",
	tiebreak:    "f.id",
	page:        "LIMIT $1 OFFSET $2",
}

func scanFilter(row pgx.Row, f *wire.SavedFilter) error {
	if err := row.Scan(&f.ID, &f.Name, &f.Where, &f.Position, &f.CreatedAt, &f.UpdatedAt); err != nil {
		return err
	}
	utc(&f.CreatedAt, &f.UpdatedAt)
	return nil
}

// CheckFilterSort returns an *UnknownSortError unless page's sort key is
// one the list of saved filters has, or empty.
func CheckFilterSort(page Page) error {
	return filterList.checkSort(page)
}

// ListFilters lists the caller's live saved filters. Sort keys: name (the
// default), position, created_at, updated_at.
func ListFilters(ctx context.Context, tx pgx.Tx, page Page) ([]wire.SavedFilter, error) {
	rows, err := queryList(ctx, tx, filterList, page)
	if err != nil {
		return nil, wrap("list filters", err)
	}
	list, err := collect(rows, scanFilter)
	return list, wrap("list filters", err)
}

// GetFilter reads a live saved filter of the caller's.
func GetFilter(ctx context.Context, tx pgx.Tx, id uuid.UUID) (wire.SavedFilter, error) {
	var f wire.SavedFilter
	err := noRow(scanFilter(tx.QueryRow(ctx, getFilterSQL, id), &f))
	return f, wrap("read a filter", err)
}

// CreateFilter saves a filter for the caller. The caller has validated
// every field.
func CreateFilter(ctx context.Context, tx pgx.Tx, name, where string, position *string) (wire.SavedFilter, error) {
	var f wire.SavedFilter
	err := noRow(scanFilter(tx.QueryRow(ctx, createFilterSQL, name, where, position), &f))
	return f, wrap("create a filter", err)
}

// UpdateFilter writes the fields of p that are set, as they are: the
// caller has validated them and refused null where it is not allowed. A
// null Position clears it.
func UpdateFilter(ctx context.Context, tx pgx.Tx, id uuid.UUID, p wire.FilterPatch) (wire.SavedFilter, error) {
	var f wire.SavedFilter
	row := tx.QueryRow(ctx, updateFilterSQL, id, p.Name.Set, text(p.Name), p.Where.Set, text(p.Where),
		p.Position.Set, text(p.Position))
	err := noRow(scanFilter(row, &f))
	return f, wrap("update a filter", err)
}

// DeleteFilter soft-deletes a live saved filter of the caller's.
func DeleteFilter(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	tag, err := tx.Exec(ctx, deleteFilterSQL, id)
	if err != nil {
		return wrap("delete a filter", err)
	}
	return wrap("delete a filter", affected(tag.RowsAffected()))
}
