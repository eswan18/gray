package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/eswan18/gray/api/internal/filter"
)

// A filter is a user's SQL expression over api.tasks (design section 9).
// filter.Parse has checked it against an allowlist and rebuilt it as SQL;
// this file runs that SQL, and nothing else, as the weak role gray_filter,
// which can read only api.tasks, and then puts the transaction back exactly
// as it was. queryFilter is the one place in the server where text that is
// not a constant becomes part of a statement, and the text is always a
// filter.Expr's SQL; TestSQLIsNotBuiltFromInput holds it to that.

// MaxFilterMatches is the most task ids a filter may match.
const MaxFilterMatches = 50_000

// The statements that run a filter, in order, inside a savepoint. The
// statement timeout bounds the filter, CURRENT_DATE and now()::date mean the
// user's day, every unqualified function, operator and type name means
// pg_catalog's, and the filter runs as gray_filter. Each is transaction-local,
// and rolling back to the savepoint undoes all four together.
const (
	filterTimeoutSQL    = `SET LOCAL statement_timeout = '2s'`
	filterTimezoneSQL   = `SELECT set_config('TimeZone', $1, true)`
	filterSearchPathSQL = `SET LOCAL search_path = pg_catalog, pg_temp`
	filterRoleSQL       = `SET LOCAL ROLE gray_filter`
)

// The filter's SQL goes between these two. The newline ends any comment, so
// the parenthesis is always the statement's. One more row than may match is
// fetched, to tell "exactly the limit" from "over it".
const (
	filterSelectSQL = "SELECT id FROM api.tasks WHERE ("
	filterEndSQL    = "\n) LIMIT 50001"
)

// savepointRollbackTimeout bounds rolling back the filter's savepoint, which
// runs even when the request's context is done.
const savepointRollbackTimeout = 5 * time.Second

// ErrTooManyMatches is TaskIDsMatching's answer for a filter that matches
// more than MaxFilterMatches tasks.
var ErrTooManyMatches = errors.New("store: the filter matches too many tasks")

// ErrFilterTimeout is TaskIDsMatching's answer for a filter that ran past
// its statement timeout.
var ErrFilterTimeout = errors.New("store: the filter took too long")

// FilterRunError is a filter that the database refused to run because of
// what it says, such as a date that is not one, a division by zero, or an
// operator its types do not have. Message is Postgres's own message, which
// for these errors is about the filter and the caller's own tasks, and so
// fit to show the user who wrote it, though never to log.
type FilterRunError struct {
	Code    string
	Message string
}

func (e *FilterRunError) Error() string {
	return "store: the database refused the filter (SQLSTATE " + e.Code + ")"
}

// filterUserCodes are the SQLSTATEs, besides class 22 (data exceptions), of
// a filter's own mistake: undefined column, undefined function or
// operator, datatype mismatch, ambiguous function or operator, and
// indeterminate datatype.
var filterUserCodes = []string{"42703", "42883", "42804", "42725", "42P18"}

// TaskIDsMatching runs expr inside tx, the caller's db.WithUser transaction,
// and returns the ids of the tasks in api.tasks it matches (design section
// 9.3). timezone is the user's, an IANA name read from the database.
//
// It opens a savepoint; in it sets a 2-second statement timeout, the time
// zone, a search path of pg_catalog and pg_temp, and the role gray_filter;
// runs the filter; and always rolls back to the savepoint, whether the
// filter succeeded or failed. That undoes the four settings together and
// leaves tx usable after a failed filter. If the rollback itself fails, the
// error says so and tx must not be used again: the caller's callback must
// return the error, so that db.WithUser rolls the transaction back.
//
// A filter that matches more than MaxFilterMatches tasks is
// ErrTooManyMatches; one that times out is ErrFilterTimeout; one the
// database refuses for what it says is a *FilterRunError. Any other error
// is the server's, not the filter's.
func TaskIDsMatching(ctx context.Context, tx pgx.Tx, expr filter.Expr, timezone string) (ids []uuid.UUID, err error) {
	if expr == (filter.Expr{}) {
		return nil, errors.New("store: TaskIDsMatching needs a filter from filter.Parse")
	}
	sp, err := tx.Begin(ctx)
	if err != nil {
		return nil, wrap("open the filter's savepoint", err)
	}
	defer func() {
		rbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), savepointRollbackTimeout)
		defer cancel()
		if rbErr := sp.Rollback(rbCtx); rbErr != nil {
			ids = nil
			if err == nil {
				err = wrap("roll back the filter's savepoint", rbErr)
			} else {
				err = fmt.Errorf("%w (and the filter's savepoint did not roll back: %v)", err, rbErr)
			}
		}
	}()

	if _, err := sp.Exec(ctx, filterTimeoutSQL); err != nil {
		return nil, wrap("set the filter's timeout", err)
	}
	if _, err := sp.Exec(ctx, filterTimezoneSQL, timezone); err != nil {
		return nil, wrap("set the filter's time zone", err)
	}
	if _, err := sp.Exec(ctx, filterSearchPathSQL); err != nil {
		return nil, wrap("set the filter's search path", err)
	}
	if _, err := sp.Exec(ctx, filterRoleSQL); err != nil {
		return nil, wrap("set the filter's role", err)
	}

	rows, err := queryFilter(ctx, sp, expr)
	if err != nil {
		return nil, filterError(ctx, err)
	}
	defer rows.Close()
	ids = []uuid.UUID{}
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, wrap("read a filter's match", err)
		}
		ids = append(ids, id)
		if len(ids) > MaxFilterMatches {
			return nil, ErrTooManyMatches
		}
	}
	if err := rows.Err(); err != nil {
		return nil, filterError(ctx, err)
	}
	return ids, nil
}

// queryFilter runs the filter query for expr. It is the one function that
// joins anything but constants into SQL, and it joins exactly one thing,
// expr.SQL(), between two constants; TestSQLIsNotBuiltFromInput checks this
// function's shape and that nothing else in store or ops calls SQL(). It
// uses Query, never a no-argument Exec, which pgx would send by the simple
// protocol, where one string may hold several statements.
func queryFilter(ctx context.Context, tx pgx.Tx, expr filter.Expr) (pgx.Rows, error) {
	return tx.Query(ctx, filterSelectSQL+expr.SQL()+filterEndSQL)
}

// filterError classifies an error from running a filter. The request's own
// end is passed through: a cancelled request also raises 57014.
func filterError(ctx context.Context, err error) error {
	var pgErr *pgconn.PgError
	if ctx.Err() != nil || !errors.As(err, &pgErr) {
		return wrap("run a filter", err)
	}
	switch {
	case pgErr.Code == "57014":
		return ErrFilterTimeout
	case strings.HasPrefix(pgErr.Code, "22") || slices.Contains(filterUserCodes, pgErr.Code):
		return &FilterRunError{Code: pgErr.Code, Message: pgErr.Message}
	}
	return wrap("run a filter", err)
}
