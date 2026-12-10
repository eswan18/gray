// Package db is the connection pool and the only four ways the server runs
// a query: WithUser, WithNobody, WithAccount and WithOwner.
//
// Authorization is the database's. Every policy reads who is asking through
// gray.current_user_id(), which reads the transaction-local setting
// app.current_user_id and is NULL when it is missing or not a uuid, or, for
// gray.account_access alone, through gray.current_account() and
// gray.current_account_is_owner(), which read app.current_account and
// app.account_owner. Each of the four opens a READ COMMITTED transaction
// whose first statement sets all three settings for the transaction only,
// runs fn inside it, and commits, or rolls back on an error or a panic.
// Pool has no other way to reach the database: no Query, no Exec, no access
// to the pgx pool. So no query can run as someone left over from someone
// else's request, or as anyone by accident.
//
// Pool connects as gray_app, never as the owner, and every statement is sent
// in pgx's QueryExecModeExec: one round trip, no prepared statements,
// because production connects through Neon's pooler in transaction mode,
// which may hand the server connection to another client between
// transactions. In that mode pgx sends every parameter as text with no
// type, and Postgres infers its type from the statement; see Open.
//
// No database work outlives its request. The first statement of every
// transaction also sets a statement timeout (statementTimeout) and a lock
// timeout (lockTimeout), for the transaction only, so Postgres itself ends
// a statement that runs or waits too long; and when a request's context
// ends during a statement, the pool sends Postgres a cancel request for it
// at once and keeps the connection (cancelOnContextEnd).
package db

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgconn/ctxwatch"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Pool is the server's connection pool. Its only methods are WithUser,
// WithNobody, WithAccount, WithOwner, Ping, Stats, Transactions and Close.
type Pool struct {
	pool *pgxpool.Pool
	// begun counts the transactions begin has begun (Transactions).
	begun atomic.Int64
}

const (
	// connectTimeout bounds opening one connection, when the connection
	// string sets no connect_timeout. Without it a database that stops
	// answering holds every request for the operating system's TCP timeout.
	// It is as long as auth's lookup of a Gray user, which opens the first
	// connection after a quiet spell: the database platform (Neon) suspends
	// an idle compute, and its proxy holds a new connection while it wakes
	// the compute, which production has seen take from 1 to over 5
	// seconds. pgxpool opens a connection in a goroutine of its own that
	// the caller's context does not end, so one that its caller stopped
	// waiting for still ends here, and, made in time, is kept for the next
	// caller.
	connectTimeout = 8 * time.Second
	// rollbackTimeout bounds the rollback after a failure. The rollback
	// runs even when the request's context is already done, which may be
	// why it is rolling back.
	rollbackTimeout = 5 * time.Second
	// cancelDeadlineDelay is how long after a statement's context ends the
	// pool gives up on the connection's socket, closing it, when the cancel
	// request it sends at once has not ended the statement by then: the
	// database or the network is not answering.
	cancelDeadlineDelay = 3 * time.Second
	// maxConnIdleTime is how long a connection may sit unused before the
	// pool closes it. The database platform (Neon) suspends a compute after
	// 5 minutes of inactivity and may count an open idle connection as
	// activity, so the pool must let its idle connections go inside that
	// window; pgxpool's default, 30 minutes, could hold a compute awake for
	// half an hour after the last request. pgxpool checks once a minute, so
	// a connection is closed after 4 to 5 minutes unused. MinConns and
	// MinIdleConns stay 0, so nothing is reopened at idle.
	maxConnIdleTime = 4 * time.Minute
)

// DefaultMaxConns is the pool's size when nothing else sets it: the
// default of DATABASE_MAX_CONNS.
const DefaultMaxConns = 12

// Options are how the server sizes its pool.
type Options struct {
	// MaxConns is the most connections the pool opens; 0 means
	// DefaultMaxConns. It is always set explicitly, never left to pgxpool,
	// whose default depends on the machine's CPUs, and a pool_max_conns in
	// the connection string is overridden.
	MaxConns int
}

// Open is OpenWith with the default Options.
func Open(ctx context.Context, databaseURL string) (*Pool, error) {
	return OpenWith(ctx, databaseURL, Options{})
}

// OpenWith creates the pool for databaseURL, the gray_app connection
// string, sized by opts. It does not connect; the first query or Ping does.
//
// Every query runs in QueryExecModeExec, whatever the connection string
// says. pgx then encodes each argument by its Go type and sends it as text
// with no Postgres type, and Postgres infers the type from the statement.
// So, in SQL written for this pool:
//
//   - Send a date as a "YYYY-MM-DD" string or a pgtype.Date, never a
//     time.Time: a time.Time goes as a UTC timestamp, and Postgres takes its
//     UTC date, which may not be the date meant.
//   - Cast a parameter wherever Postgres cannot infer its type: an argument
//     of a polymorphic function such as unnest($1::uuid[]), and a parameter
//     used only in $1 IS NULL. Otherwise the statement fails with 42725 or
//     42P18.
//   - uuid.UUID, []uuid.UUID (registered by registerTypes), string,
//     []string, int, []int64, bool and time.Time (for timestamptz) work as
//     arguments. A slice of any other named type needs registering too.
//   - Results come back as text and scan into the same Go types, and into
//     time.Time or pgtype.Date for a date.
//
// The error never quotes the connection string: pgx's parse errors can
// carry it, password and all, so they are not wrapped.
func OpenWith(ctx context.Context, databaseURL string, opts Options) (*Pool, error) {
	maxConns := opts.MaxConns
	if maxConns == 0 {
		maxConns = DefaultMaxConns
	}
	if maxConns < 1 || maxConns > math.MaxInt32 {
		return nil, fmt.Errorf("db: the pool's size must be at least 1, not %d", maxConns)
	}
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, errors.New("db: DATABASE_URL is not a valid Postgres connection string")
	}
	cfg.MaxConns = int32(maxConns)
	// Idle connections go before the database platform would suspend an
	// idle compute, and none are kept or reopened at idle, whatever the
	// connection string says (maxConnIdleTime).
	cfg.MaxConnIdleTime = maxConnIdleTime
	cfg.MinConns = 0
	cfg.MinIdleConns = 0
	cfg.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeExec
	if cfg.ConnConfig.ConnectTimeout == 0 {
		cfg.ConnConfig.ConnectTimeout = connectTimeout
	}
	cfg.AfterConnect = registerTypes
	cfg.ConnConfig.BuildContextWatcherHandler = cancelOnContextEnd
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("db: create pool: %w", err)
	}
	return &Pool{pool: pool}, nil
}

// cancelOnContextEnd is how a connection reacts when the context of the
// statement it is running ends: it sends Postgres a cancel request at once,
// which ends the statement in the database and leaves the connection
// usable, and, if the statement has still not ended cancelDeadlineDelay
// later, gives up on the socket, which closes the connection. pgx's default
// gives up on the socket at once: it closes the connection, sending a
// cancel request as it closes (pgconn's asyncClose), so every request that
// runs out of time costs the pool a connection and a new one to replace it,
// and the cancel is only as good as that close.
func cancelOnContextEnd(conn *pgconn.PgConn) ctxwatch.Handler {
	return &pgconn.CancelRequestContextWatcherHandler{Conn: conn, DeadlineDelay: cancelDeadlineDelay}
}

// registerTypes tells a new connection's type map which Postgres type a Go
// type is, for the types pgx cannot work out alone. In QueryExecModeExec pgx
// knows no parameter's Postgres type, so it encodes each argument by its Go
// type. A uuid.UUID encodes as a uuid through its underlying [16]byte, but a
// []uuid.UUID, a slice of a named type, matches nothing and is refused
// ("cannot find encode plan"). It touches only the client side: no
// statement is sent, so it is safe through a pooler.
func registerTypes(_ context.Context, conn *pgx.Conn) error {
	conn.TypeMap().RegisterDefaultPgType(uuid.UUID{}, "uuid")
	conn.TypeMap().RegisterDefaultPgType([]uuid.UUID{}, "_uuid")
	return nil
}

// FromPgxPool wraps an existing pool, for tests that get one from testdb.
// It works in any exec mode, but only Open guarantees QueryExecModeExec.
// Closing the Pool closes p.
func FromPgxPool(p *pgxpool.Pool) *Pool {
	return &Pool{pool: p}
}

// Ping checks that a connection can be made and used.
func (p *Pool) Ping(ctx context.Context) error {
	if err := p.pool.Ping(ctx); err != nil {
		return fmt.Errorf("db: ping: %w", err)
	}
	return nil
}

// Stats is how many of the pool's connections are in use now, how many
// are open and idle, and how many it may open at most: what a log line
// needs to say whether the pool was full.
func (p *Pool) Stats() (acquired, idle, max int32) {
	s := p.pool.Stat()
	return s.AcquiredConns(), s.IdleConns(), s.MaxConns()
}

// Transactions is how many transactions WithUser and WithNobody have set
// out to begin on the pool since it opened, each counted before it asks
// for a connection: what a test reads to show that a path, such as the MCP
// server's listing of its tools, opens none, and so cannot keep the
// database awake.
func (p *Pool) Transactions() int64 { return p.begun.Load() }

// Close closes every connection. Call it once, at shutdown.
func (p *Pool) Close() { p.pool.Close() }

// WithUser runs fn in a transaction acting as userID. The first statement
// sets app.current_user_id to userID, resets the role to gray_app's, sets
// the statement and lock timeouts, and turns JIT and sequential scans off,
// all local to the transaction, so they end with it and cannot reach the
// next user of the connection (see firstStatement).
//
// If fn returns nil, the transaction commits and a commit error is
// returned. If fn returns an error, the transaction rolls back and that
// error is returned unchanged in its chain; a failed rollback is described
// alongside it, but errors.Is, errors.As and AsViolation still find fn's
// error. If fn panics, the transaction rolls back and the panic carries on.
//
// The rules for fn:
//
//   - Do all its work through tx, and none after it returns: never keep tx,
//     its connection, or rows from it past the callback.
//   - Never end the transaction: no tx.Commit, no tx.Rollback, and no COMMIT
//     or ROLLBACK statement. tx.Commit and tx.Rollback fail, and WithUser
//     then rolls back and returns an error saying the callback must not end
//     the transaction, even if fn ignored that failure. A COMMIT or ROLLBACK
//     statement is noticed afterwards and reported the same way, but what
//     fn did before it is already committed or rolled back.
//   - Savepoints, through tx.Begin, are fine.
//   - Change settings only for the transaction: SET LOCAL, or
//     set_config(..., true). Never a session-level SET, which would outlive
//     the transaction on a pooled connection that another request gets
//     next. (The first statement of every transaction sets the current
//     user, the role, the statement and lock timeouts, JIT and sequential
//     scans; any other setting a session-level SET changed would carry
//     over.)
//
// The nil UUID is refused: no user has it, and passing it is a bug.
func (p *Pool) WithUser(ctx context.Context, userID uuid.UUID, fn func(tx pgx.Tx) error) error {
	if userID == uuid.Nil {
		return errors.New("db: WithUser called with the nil UUID")
	}
	return p.begin(ctx, asking{user: userID.String()}, fn)
}

// WithNobody is WithUser with no current user, for the few things done
// before anyone is known: signing a user up and the start-up schema check.
// Row-level security shows it nothing and lets it write nothing.
//
// It sets app.current_user_id to the empty string, transaction-locally,
// rather than leaving it alone. gray.current_user_id() is NULL for the
// empty string, as for a missing setting, so the policies fail closed
// either way; but leaving it alone would inherit any value set on the
// session, which the server never does but which, through a pooler that
// shares a session among clients, could be someone else's. Setting it is
// also the same first statement WithUser sends.
func (p *Pool) WithNobody(ctx context.Context, fn func(tx pgx.Tx) error) error {
	return p.begin(ctx, asking{}, fn)
}

// WithAccount is WithNobody acting as the identity account sub, which may
// have no Gray user: app.current_account is sub, and the current user is
// none. Only gray.account_access's policies read the account, and they let
// it see and ask for its own access and nothing else. sub must be the
// verified subject of the caller's token. The nil UUID is refused.
func (p *Pool) WithAccount(ctx context.Context, sub uuid.UUID, fn func(tx pgx.Tx) error) error {
	if sub == uuid.Nil {
		return errors.New("db: WithAccount called with the nil UUID")
	}
	return p.begin(ctx, asking{account: sub.String()}, fn)
}

// WithOwner is WithAccount for an owner, one of OWNER_USER_IDS, which only
// the caller can know: app.account_owner is set, and gray.account_access's
// policies let it see and decide every account's access. Nothing else
// reads it. sub must be the verified subject of an owner's token: the
// caller decides that, and nothing but the routes of the owners' access
// page calls this. The nil UUID is refused.
func (p *Pool) WithOwner(ctx context.Context, sub uuid.UUID, fn func(tx pgx.Tx) error) error {
	if sub == uuid.Nil {
		return errors.New("db: WithOwner called with the nil UUID")
	}
	return p.begin(ctx, asking{account: sub.String(), owner: "on"}, fn)
}

// asking is who a transaction acts as: the three settings of its first
// statement, each "" for none.
type asking struct {
	user, account, owner string
}

// begin is WithUser, WithNobody, WithAccount and WithOwner. It is the one
// place the pgx pool starts a transaction; TestOnlyBeginTouchesThePool
// keeps it so.
func (p *Pool) begin(ctx context.Context, as asking, fn func(tx pgx.Tx) error) (err error) {
	p.begun.Add(1)
	// READ COMMITTED is named rather than assumed, so a different
	// default_transaction_isolation on the role or database changes
	// nothing.
	tx, err := p.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return fmt.Errorf("db: begin transaction: %w", err)
	}

	finished := false
	defer func() {
		if finished {
			return
		}
		// An error or a panic: roll back. A panic carries on unwinding after
		// this; it is not recovered.
		rbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rollbackTimeout)
		defer cancel()
		rbErr := tx.Rollback(rbCtx)
		switch {
		case rbErr == nil:
		case err != nil:
			// %v, not %w: the rollback's error must not become the one
			// errors.As or AsViolation finds.
			err = fmt.Errorf("%w (and the transaction did not roll back: %v)", err, rbErr)
		default:
			// fn panicked, so there is no error to report this with. pgx
			// closes a connection whose rollback failed, so nothing leaks.
			slog.ErrorContext(ctx, "db: rollback after a panic failed", "error", rbErr)
		}
	}()

	if _, err = tx.Exec(ctx, firstStatement, as.user, as.account, as.owner); err != nil {
		return fmt.Errorf("db: set the current user: %w", err)
	}
	guarded := &callbackTx{Tx: tx}
	if err = fn(guarded); err != nil {
		return err
	}
	if guarded.ended != "" {
		return fmt.Errorf("%w (it called %s)", errEndedByCallback, guarded.ended)
	}
	// 'I' is idle: no transaction open, so fn sent COMMIT or ROLLBACK
	// itself. What it did before that is already committed or gone; the
	// deferred rollback is then harmless.
	if tx.Conn().PgConn().TxStatus() == 'I' {
		return fmt.Errorf("%w (it sent COMMIT or ROLLBACK)", errEndedByCallback)
	}
	// Commit ends the transaction whether or not it succeeds, so there is
	// nothing left to roll back after it.
	finished = true
	if err = tx.Commit(ctx); err != nil {
		if errors.Is(err, pgx.ErrTxClosed) {
			return fmt.Errorf("%w: %w", errEndedByCallback, err)
		}
		return fmt.Errorf("db: commit: %w", err)
	}
	return nil
}

// firstStatement starts every transaction, in one round trip. Each of its
// settings is for the transaction only (set_config's third argument):
//
//   - It sets the current user, the current identity account and whether
//     that account is an owner's, each "" for none: all three, every
//     time, so that none is inherited from a session a pooler shares.
//   - It resets the role to gray_app's own: a session-level SET ROLE that
//     buggy code once left on the connection would otherwise carry into
//     every later transaction on it. 'none' is the value SET ROLE NONE
//     gives the role setting.
//   - It bounds every later statement of the transaction at
//     statementTimeout, so that no statement runs on after its request's
//     10-second deadline. A filter sets its own shorter timeout inside a
//     savepoint, which rolling the savepoint back undoes, back to this one.
//   - It bounds every wait for a lock at lockTimeout, so that a request
//     queued behind another's row lock gives up well within its deadline.
//   - It turns JIT off. Postgres compiles a plan whose estimated cost is
//     over jit_above_cost before it reads the first row, and the statement
//     timeout does not interrupt the compiler; no request's plan gained
//     from it where it was measured. A filter turns it off again in its
//     savepoint (internal/store).
//   - It turns sequential scans off, so that a statement reaches
//     gray.tasks through an index, where the policies' membership array is
//     the index condition, and reads none of another user's rows: without
//     it the list's short ids, its page and roll-forward read every user's
//     tasks in a database with few projects. It only steers: a statement
//     no index can serve still scans.
//
// A statement or lock timeout ends the statement with SQLSTATE 57014 or
// 55P03, both db.Timeout.
const firstStatement = `SELECT set_config('app.current_user_id', $1, true), ` +
	`set_config('app.current_account', $2, true), set_config('app.account_owner', $3, true), ` +
	`set_config('role', 'none', true), ` +
	`set_config('statement_timeout', '` + statementTimeout + `', true), ` +
	`set_config('lock_timeout', '` + lockTimeout + `', true), ` +
	`set_config('jit', 'off', true), set_config('enable_seqscan', 'off', true)`

// The statement and lock timeouts of every transaction, as Postgres reads
// a duration. The statement timeout ends a statement a second before the
// request's own deadline (internal/api's apiTimeout); the lock timeout is
// shorter, so a request that waited on a lock still has time to answer.
const (
	statementTimeout = "9s"
	lockTimeout      = "5s"
)

// errEndedByCallback is the error of a callback that ended its transaction.
var errEndedByCallback = errors.New("db: the callback must not end the transaction")

// callbackTx is the pgx.Tx a callback gets: the transaction itself, except
// that Commit and Rollback do not end it. They fail, and the failure is
// remembered, so WithUser rolls back and reports it even if the callback
// ignores it. A savepoint from Begin is pgx's own and commits or rolls back
// as usual.
type callbackTx struct {
	pgx.Tx
	ended string // "Commit" or "Rollback" once the callback has tried
}

func (t *callbackTx) Commit(context.Context) error {
	t.ended = "Commit"
	return fmt.Errorf("%w (it called Commit)", errEndedByCallback)
}

func (t *callbackTx) Rollback(context.Context) error {
	t.ended = "Rollback"
	return fmt.Errorf("%w (it called Rollback)", errEndedByCallback)
}
