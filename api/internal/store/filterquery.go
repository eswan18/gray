package store

import (
	"context"
	"errors"
	"fmt"
	"strconv"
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

// The statements that run a filter, in order, inside a savepoint. JIT
// compilation and sequential scans are off, the statement timeout bounds
// the filter (filterStatementTimeout, passed as its argument),
// CURRENT_DATE and now()::date mean the user's day, every unqualified
// function, operator and type name means pg_catalog's, and the filter runs
// as gray_filter. Each is transaction-local, and rolling back to the
// savepoint undoes all six together.
//
// JIT is off because Postgres compiles a plan whose estimated cost is over
// jit_above_cost before it reads the first row, and nothing interrupts the
// compiler: the statement timeout is checked only once it returns. A user
// with enough tasks takes any filter over that cost, and compiling takes
// time in proportion to the plan: is_overdue's expression alone is 125 to
// 127 nodes. Review measured 10.6 to 18.5 s for a filter of under 2,000
// bytes naming it 160 times, when the expression was 60 nodes and before
// the fence in api.tasks computed each column once a row, against 0.13 s
// with JIT off. Filters run over one user's
// tasks and lose nothing by it. It is set before the role, as a setting of
// the server's, and first, so that the two set_config statements after it
// are never compiled either: SET is not planned, but a SELECT is, and in a
// transaction that compiles everything one took over 2 s on a busy
// machine.
//
// Sequential scans are off, second, so that the filter reaches gray.tasks
// through the index the policies' membership array can be the condition
// of, and reads no other user's row in a plan Postgres would otherwise
// choose (membership design, D6). Every request transaction already turns
// them off (internal/db's firstStatement); the filter does it again so
// that its settings are whole in themselves, as it does JIT's, and because
// the plan tests run setUpFilter in transactions that statement did not
// start. The fence in api.tasks, not this setting, is what keeps the
// filter's expressions off other users' rows.
const (
	filterJITSQL        = `SET LOCAL jit = off`
	filterSeqScanSQL    = `SET LOCAL enable_seqscan = off`
	filterTimeoutSQL    = `SELECT set_config('statement_timeout', $1, true)`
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

// ErrFilterFailed marks a filter that failed in the database for a reason
// that is the server's, not the filter's: a missing privilege, a lost
// connection, a shortage of resources, an internal error, or anything the
// table below does not list. The database's own error is wrapped too, so its
// SQLSTATE can be logged.
var ErrFilterFailed = errors.New("store: the filter failed in the database")

// FilterRunError is a filter that the database refused to run because of
// what it says, such as a date that is not one, a division by zero, or a
// cast its types do not have. Message is the server's own fixed message for
// Code, from filterErrorMessages: Postgres's message is never used, since it
// can quote any amount of the values the filter read.
type FilterRunError struct {
	Code    string
	Message string
}

func (e *FilterRunError) Error() string {
	return "store: the database refused the filter (SQLSTATE " + e.Code + ")"
}

// genericFilterError is the message for the filter's own errors that
// filterErrorMessages does not name.
const genericFilterError = "the filter failed while running"

// filterErrorMessages are the SQLSTATEs a filter that filter.Parse accepted
// can raise because of what it says, each with the message the user gets.
// filterErrorClasses gives the message for the rest of a class that is the
// filter's own: data exceptions (22) and program limits (54). 0A000, a
// feature not supported, is the filter's too, for example date_trunc('week',
// ...) of an interval.
//
// Of class 42, syntax and access rule errors, only the five codes listed
// are the filter's: types that do not fit, which only running the filter
// finds out, each reached by a filter in ops' tests. The rest of class 42 is
// the server's. filter.Parse checks the syntax, the names of columns and
// functions, and refuses COLLATE, so a syntax error (42601), a missing
// table, column or object (42P01, 42703, 42P02, 42704), an indeterminate
// collation (42P22) and the others mean the schema or the parser is not
// what the server expects, as after a broken deploy; and 42501, a missing
// privilege, is the server's too. Every code not listed is the server's.
var (
	filterErrorMessages = map[string]string{
		"22P02": "a value could not be converted to the type it is cast or compared to",
		"22007": "a value could not be read as a date, time or interval",
		"22008": "a date or time is out of range",
		"22003": "a number is out of range",
		"22012": "division by zero",
		"22015": "an interval is out of range",
		"22023": "a function was given a value it does not accept",
		"22011": "a substring position or length is not valid",
		"22021": "a value contains a character that is not valid",
		"2202E": "an array subscript is out of range",
		"42883": "a function or operator does not exist for these types; add a cast",
		"42804": "the types of the values do not match",
		"42846": "a value cannot be cast to that type",
		"42725": "a function or operator call is ambiguous; add a cast",
		"42P18": "the type of a value could not be determined; add a cast",
		"0A000": "the filter uses something the database does not support there",
	}
	filterErrorClasses = map[string]string{
		"22": genericFilterError,
		"54": "the filter is too complex",
	}
)

// filterErrorMessage is the message for SQLSTATE code when it is the
// filter's own error, and false when it is the server's.
func filterErrorMessage(code string) (string, bool) {
	if len(code) != 5 {
		return "", false
	}
	if m, ok := filterErrorMessages[code]; ok {
		return m, true
	}
	m, ok := filterErrorClasses[code[:2]]
	return m, ok
}

// filterStatementTimeout is the filter's statement timeout, which ends it
// in the database. filterQueryTimeout bounds the filter's statements from
// the server's side, a little after the statement timeout ends them in the
// database. Under load either can fire first; a filter ended by either is
// ErrFilterTimeout.
const (
	filterStatementTimeout = 2 * time.Second
	filterQueryTimeout     = 3 * time.Second
)

// TaskIDsMatching runs expr inside tx, the caller's db.WithUser transaction,
// and returns the ids of the tasks in api.tasks it matches (design section
// 9.3). timezone is the user's, an IANA name read from the database.
//
// It opens a savepoint; in it turns JIT and sequential scans off and sets a
// 2-second statement timeout, the time zone, a search path of pg_catalog
// and pg_temp, and the role gray_filter (setUpFilter); runs the filter; and
// always rolls back to the savepoint, whether the filter succeeded or
// failed. That undoes the six settings together and leaves tx usable after
// a failed filter. If the rollback itself fails, the error says so and tx
// must not be used again: the caller's callback must return the error, so
// that db.WithUser rolls the transaction back.
//
// The statements run on a context of their own, detached from ctx with a
// 3-second deadline, so that a request that ends while its filter runs
// does not return before the database has finished with the filter: the
// caller's turn of its filter limiter lasts as long as the work does.
//
// A filter that matches more than MaxFilterMatches tasks is
// ErrTooManyMatches; one that runs out of time is ErrFilterTimeout,
// whether its 2-second statement timeout ended it in the database or the
// 3-second deadline ended it from the server's side, which under load can
// come first; one the database refuses for what it says is a
// *FilterRunError. A failure that is the server's wraps ErrFilterFailed.
func TaskIDsMatching(ctx context.Context, tx pgx.Tx, expr filter.Expr, timezone string) ([]uuid.UUID, error) {
	return taskIDsMatching(ctx, tx, expr, timezone, filterStatementTimeout, filterQueryTimeout)
}

// TaskIDsMatchingWithin is TaskIDsMatching with timeout as both the
// filter's statement timeout and the server's deadline on its statements,
// in place of 2 and 3 seconds. The server never uses it: it is for tests,
// here and in internal/ops, of what is not the filter's timeout (the cap
// on matches, who sees which tasks, the plans), which a busy machine's 2
// seconds could otherwise answer first.
func TaskIDsMatchingWithin(ctx context.Context, tx pgx.Tx, expr filter.Expr, timezone string,
	timeout time.Duration) ([]uuid.UUID, error) {
	return taskIDsMatching(ctx, tx, expr, timezone, timeout, timeout)
}

// taskIDsMatching is TaskIDsMatching with statementTimeout as the filter's
// statement timeout and queryTimeout as the server's own deadline on its
// statements. A test shortens queryTimeout to make it fire before the
// statement timeout, or lengthens both when it tests another limit, such
// as the cap on matches, so that a slow machine's timeout cannot answer
// first.
func taskIDsMatching(ctx context.Context, tx pgx.Tx, expr filter.Expr, timezone string,
	statementTimeout, queryTimeout time.Duration) (ids []uuid.UUID, err error) {
	if expr == (filter.Expr{}) {
		return nil, errors.New("store: TaskIDsMatching needs a filter from filter.Parse")
	}
	if err := ctx.Err(); err != nil {
		return nil, wrap("run a filter", err)
	}
	reqCtx := ctx
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), queryTimeout)
	defer cancel()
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

	if err := setUpFilter(ctx, sp, timezone, statementTimeout); err != nil {
		return nil, err
	}
	rows, err := queryFilter(ctx, sp, expr)
	if err != nil {
		return nil, filterError(reqCtx, ctx, err)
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
		return nil, filterError(reqCtx, ctx, err)
	}
	return ids, nil
}

// setUpFilter runs the statements before a filter, in order, in sp, the
// filter's savepoint, with statementTimeout as its statement timeout. A
// timeout under a millisecond is refused, since Postgres would take 0 for
// no timeout at all. The tests run a filter's EXPLAIN after it, so that
// they see the plan the filter gets.
func setUpFilter(ctx context.Context, sp pgx.Tx, timezone string, statementTimeout time.Duration) error {
	if statementTimeout < time.Millisecond {
		return fmt.Errorf("store: a filter's statement timeout of %v is under a millisecond", statementTimeout)
	}
	if _, err := sp.Exec(ctx, filterJITSQL); err != nil {
		return wrap("turn off JIT for the filter", err)
	}
	if _, err := sp.Exec(ctx, filterSeqScanSQL); err != nil {
		return wrap("turn off sequential scans for the filter", err)
	}
	if _, err := sp.Exec(ctx, filterTimeoutSQL, strconv.FormatInt(statementTimeout.Milliseconds(), 10)+"ms"); err != nil {
		return wrap("set the filter's timeout", err)
	}
	if _, err := sp.Exec(ctx, filterTimezoneSQL, timezone); err != nil {
		return wrap("set the filter's time zone", err)
	}
	if _, err := sp.Exec(ctx, filterSearchPathSQL); err != nil {
		return wrap("set the filter's search path", err)
	}
	if _, err := sp.Exec(ctx, filterRoleSQL); err != nil {
		return wrap("set the filter's role", err)
	}
	return nil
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

// filterError classifies an error from running a filter, on the query's
// context queryCtx for the request's context reqCtx. A request that has
// ended is passed through as it is, so that it is not taken for the
// filter's fault or logged as the server's. A query whose own deadline has
// passed ran out of time, whatever error it returned: the cancel that the
// deadline sent, the statement timeout that fired at the same moment, or a
// connection given up on.
func filterError(reqCtx, queryCtx context.Context, err error) error {
	if reqCtx.Err() != nil {
		return wrap("run a filter", err)
	}
	if errors.Is(queryCtx.Err(), context.DeadlineExceeded) {
		return ErrFilterTimeout
	}
	var pgErr *pgconn.PgError
	if queryCtx.Err() != nil || !errors.As(err, &pgErr) {
		return wrap("run a filter", fmt.Errorf("%w: %w", ErrFilterFailed, err))
	}
	if pgErr.Code == "57014" {
		return ErrFilterTimeout
	}
	if msg, ok := filterErrorMessage(pgErr.Code); ok {
		return &FilterRunError{Code: pgErr.Code, Message: msg}
	}
	return wrap("run a filter", fmt.Errorf("%w: %w", ErrFilterFailed, err))
}
