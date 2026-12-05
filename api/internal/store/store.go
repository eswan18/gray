// Package store is the server's SQL: one file per table or view, plain pgx
// with parameters, each function taking the pgx.Tx of the caller's
// db.WithUser transaction (design section 5.2). It decides nothing about
// who may see or change a row: row-level security does, and a row the
// caller may not see is simply not there. What the queries add themselves
// is the soft delete: no policy mentions deleted_at, so every query here
// leaves out a row whose deleted_at is set, and a row whose parent's is.
//
// Rows are scanned straight into the wire types, so there is one shape for
// a row and the API never sees a column the query did not pick.
//
// The pool runs every statement in QueryExecModeExec, where each parameter
// is sent as text with no type and Postgres infers it from the statement.
// So a parameter whose type Postgres cannot infer, such as one used only in
// a CASE, is cast; dates and times of day go as wire.Date and
// wire.TimeOfDay, which send themselves as text; and every timestamp read
// back is converted to UTC, since pgx hands it back in the server's local
// zone.
//
// SQL is never built from input: every statement is a constant, except the
// ORDER BY of a list, which queryList takes from a fixed map of sort keys.
// TestSQLIsNotBuiltFromInput holds this package and ops to that.
package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
)

// ErrNotFound is the error of a read or write that matched no row: the row
// does not exist, is soft-deleted, has a soft-deleted parent, or is one
// row-level security hides from the caller. They are not told apart.
var ErrNotFound = errors.New("store: not found")

// Page is one page of a list: at most Limit rows after skipping Offset,
// ordered by the sort key Sort (the list's default when empty), descending
// when Desc. The caller has checked Limit and Offset.
type Page struct {
	Limit, Offset int
	Sort          string
	Desc          bool
}

// UnknownSortError is a list's answer to a sort key it does not have. Keys
// are the ones it has, sorted.
type UnknownSortError struct {
	Keys []string
}

func (e *UnknownSortError) Error() string {
	return "store: unknown sort key"
}

// listQuery is a list's SQL. Every field is a constant, set in a
// package-level variable. query selects the rows, up to but not including
// ORDER BY; sorts maps each sort key a request may give to the column it
// orders by; defaultSort is the key used when the request gives none;
// tiebreak is the row's id, the last ordering term, in the key's direction,
// so that rows with the same sort key come in the same order on every page
// (internal/ops' TestListPagingIsStable); page is the LIMIT and OFFSET
// clause, with the parameter numbers that follow the query's own.
type listQuery struct {
	query       string
	sorts       map[string]string
	defaultSort string
	tiebreak    string
	page        string
}

// checkSort returns an *UnknownSortError unless q has p's sort key. A list
// calls it before anything else, so that a bad key is reported before
// whether the list's parent exists.
func (q listQuery) checkSort(p Page) error {
	if _, ok := q.sorts[p.Sort]; ok || p.Sort == "" {
		return nil
	}
	keys := make([]string, 0, len(q.sorts))
	for k := range q.sorts {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return &UnknownSortError{Keys: keys}
}

// queryList runs q for page p, with args for the query's own parameters
// followed by the limit and offset. It is the one place SQL is assembled at
// run time, and only from q's constant fields and the column q's sorts map
// gives for p.Sort; a key the map does not have is an *UnknownSortError.
func queryList(ctx context.Context, tx pgx.Tx, q listQuery, p Page, args ...any) (pgx.Rows, error) {
	if err := q.checkSort(p); err != nil {
		return nil, err
	}
	key := p.Sort
	if key == "" {
		key = q.defaultSort
	}
	column, ok := q.sorts[key]
	if !ok {
		// Only if a listQuery's defaultSort is not one of its keys.
		return nil, errors.New("store: a list's default sort key is not one of its keys")
	}
	direction := " ASC"
	if p.Desc {
		direction = " DESC"
	}
	sql := q.query + " ORDER BY " + column + direction + ", " + q.tiebreak + direction + " " + q.page
	return tx.Query(ctx, sql, append(args, p.Limit, p.Offset)...)
}

// collect scans every row of rows with scan into a list, which is empty
// rather than nil when there are none, so that it encodes as [].
func collect[T any](rows pgx.Rows, scan func(pgx.Row, *T) error) ([]T, error) {
	defer rows.Close()
	out := []T{}
	for rows.Next() {
		var v T
		if err := scan(rows, &v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// noRow turns pgx's error for a single-row query that found no row into
// ErrNotFound.
func noRow(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

// found answers ErrNotFound when a SELECT EXISTS (...) was false.
func found(ok bool) error {
	if !ok {
		return ErrNotFound
	}
	return nil
}

// affected answers ErrNotFound for a write that changed no row.
func affected(n int64) error {
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// wrap adds what the store was doing to err, keeping ErrNotFound and the
// Postgres error findable.
func wrap(what string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("store: %s: %w", what, err)
}

// utc converts the timestamps a row was scanned with to UTC.
func utc(ts ...*time.Time) {
	for _, t := range ts {
		*t = t.UTC()
	}
}
