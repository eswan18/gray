package db

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

// unreachableErrnos are the system's errors for a connection that never
// reached the database: refused, reset, or with no route to the network or
// the host. EPIPE and the rest are not among them: a failure there is not
// known to be the database out of reach, so a command refuses at once.
var unreachableErrnos = []syscall.Errno{syscall.ECONNREFUSED, syscall.ECONNRESET, syscall.ENETUNREACH, syscall.EHOSTUNREACH}

// Unreachable reports whether err is a failure to reach the database at
// all, which a moment later may be gone: a host name that did not resolve
// (any *net.DNSError: in a new pod's first moments the cluster's DNS has
// answered so), a connection refused, reset or with no route
// (unreachableErrnos), or time running out before the database answered
// (TimedOut: a connection not made within its connect timeout, as while
// Neon wakes a suspended compute and its proxy holds the connection). It is
// what start-up waits out (Retry), and nothing else is.
//
// It is false for a cancellation, for any error Postgres or Neon's proxy
// sent (a refused password, a database that does not exist, a compute that
// failed to start: a *pgconn.PgError anywhere in err), for a certificate
// or TLS failure, for a connection closed mid-start, and for every other
// error, about which nothing is certain, so that start-up refuses at once.
// pgx joins one error for each address and mode it tried (sslmode=prefer
// tries two); a joined error is Unreachable only when every one of them is.
func Unreachable(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) {
		return false
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return false
	}
	return everyBranch(err, func(e error) bool {
		var dnsErr *net.DNSError
		if TimedOut(e) || errors.As(e, &dnsErr) {
			return true
		}
		for _, errno := range unreachableErrnos {
			if errors.Is(e, errno) {
				return true
			}
		}
		return false
	})
}

// everyBranch reports whether ok holds of every branch of err: of err
// itself when nothing in its chain joins errors, and otherwise of each error
// joined.
func everyBranch(err error, ok func(error) bool) bool {
	for e := err; e != nil; {
		switch u := e.(type) {
		case interface{ Unwrap() []error }:
			branches := u.Unwrap()
			if len(branches) == 0 {
				return false
			}
			for _, b := range branches {
				if !everyBranch(b, ok) {
					return false
				}
			}
			return true
		case interface{ Unwrap() error }:
			e = u.Unwrap()
		default:
			e = nil
		}
	}
	return ok(err)
}

// Retry is how a command reaches the database as it starts: `gray-server
// serve` before its schema safety check, and `gray-server migrate` before
// its migrations (server design 5.3, "Reaching the database"). An attempt
// that fails to reach it (Unreachable) is tried again, after FirstWait,
// then after twice the wait before, up to MaxWait, for as long as Budget
// allows; any other failure ends at once.
type Retry struct {
	// Budget bounds the attempts together, from the first one's start: an
	// attempt is cut short at it, and none starts whose wait would end past
	// it. It must be positive.
	Budget time.Duration
	// AttemptTimeout bounds each attempt.
	AttemptTimeout time.Duration
	// FirstWait is the wait after the first failed attempt; each wait after
	// it doubles, up to MaxWait.
	FirstWait, MaxWait time.Duration
	// Now and Sleep are the clock: nil is the real one. Sleep waits d or
	// until ctx ends, and returns ctx's error if it ended. A test replaces
	// both, so that nothing sleeps.
	Now   func() time.Time
	Sleep func(ctx context.Context, d time.Duration) error
}

// Reach runs attempt, each time with a context bounded by AttemptTimeout
// and what is left of Budget, until it succeeds, fails with an error that is
// not Unreachable, ctx ends, or Budget is spent.
//
// Each failed attempt that is tried again is logged at WARN, never ERROR
// (the owner's alert reads ERROR), with its number, the wait before the next
// and the attempt's error by LogAttrs: pgx's connection errors name the
// host, the user and the database, never the password. A success after
// failures is logged at INFO with the attempts and how long they took.
// Reach logs no error: a command that then refuses to start does, once.
//
// The error is the last attempt's: as it came when it is not Unreachable,
// prefixed with the attempts made when Budget is spent, and joined with
// ctx's when ctx ended while Reach waited.
func (r Retry) Reach(ctx context.Context, logger *slog.Logger, attempt func(ctx context.Context) error) error {
	now, sleep := r.Now, r.Sleep
	if now == nil {
		now = time.Now
	}
	if sleep == nil {
		sleep = sleepFor
	}
	start := now()
	wait := r.FirstWait
	for n := 1; ; n++ {
		limit := min(r.AttemptTimeout, r.Budget-now().Sub(start))
		attemptCtx, cancel := context.WithTimeout(ctx, limit)
		err := attempt(attemptCtx)
		cancel()
		if err == nil {
			if n > 1 {
				logger.Info("reached the database after retrying", "attempts", n, "waited", now().Sub(start))
			}
			return nil
		}
		if ctx.Err() != nil || !Unreachable(err) {
			return err
		}
		elapsed := now().Sub(start)
		if elapsed+wait >= r.Budget {
			return fmt.Errorf("gave up after %d attempts over %s: %w", n, elapsed, err)
		}
		logger.Warn("cannot reach the database yet; trying again",
			append([]any{"attempt", n, "retry_in", wait, "elapsed", elapsed}, LogAttrs(err)...)...)
		if sleepErr := sleep(ctx, wait); sleepErr != nil {
			return fmt.Errorf("stopped waiting to try again after %d attempts: %w (the last: %w)", n, sleepErr, err)
		}
		wait = min(2*wait, r.MaxWait)
	}
}

// sleepFor waits d, or until ctx ends.
func sleepFor(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
