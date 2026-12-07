package migrate_test

import (
	"context"
	"errors"
	"log/slog"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/db"
	"github.com/eswan18/gray/api/internal/migrate"
	"github.com/eswan18/gray/api/internal/testdb"
)

// clock is a db.Retry's clock that sleeps by moving its time on at once,
// calling onSleep with the number of sleeps so far.
type clock struct {
	now     time.Time
	sleeps  int
	onSleep func(n int)
}

func (c *clock) Now() time.Time { return c.now }

func (c *clock) Sleep(ctx context.Context, d time.Duration) error {
	c.now = c.now.Add(d)
	c.sleeps++
	if c.onSleep != nil {
		c.onSleep(c.sleeps)
	}
	return ctx.Err()
}

func (c *clock) retry() db.Retry {
	return db.Retry{Budget: 35 * time.Second, AttemptTimeout: 10 * time.Second,
		FirstWait: 250 * time.Millisecond, MaxWait: 2 * time.Second, Now: c.Now, Sleep: c.Sleep}
}

// reachWith is a migrate.Reach that reaches as retry does.
func reachWith(retry db.Retry) migrate.Reach {
	return func(ctx context.Context, attempt func(context.Context) error) error {
		return retry.Reach(ctx, slog.New(slog.DiscardHandler), attempt)
	}
}

// The migrate Job's pod starts as cold as the server's: a database it
// cannot reach yet is waited out, and then migrated.
func TestUpReachingWaitsOutADatabaseItCannotReachYet(t *testing.T) {
	tdb := testdb.Unmigrated(t)
	host := testdb.NewLateHost(t, tdb.OwnerURL)
	c := &clock{}
	c.onSleep = func(n int) {
		if n == 2 {
			host.Open(t)
		}
	}
	require.NoError(t, migrate.UpReaching(context.Background(), host.URL(tdb.OwnerURL), reachWith(c.retry())))
	assert.Equal(t, 2, c.sleeps, "two attempts refused, the third reached it")
	assert.Equal(t, []record{{migrate.LatestVersion(), false}}, records(t, tdb))
}

// Reaching is the first thing Up does, and the only thing it tries again:
// a failure to reach the database leaves it untouched, and a refusal after
// it, such as an owner that cannot bypass row-level security, is not tried
// again.
func TestUpReachingTriesOnlyItsFirstContactAgain(t *testing.T) {
	tdb := testdb.Unmigrated(t)
	unreached := errors.New("not reached")
	err := migrate.UpReaching(context.Background(), tdb.OwnerURL,
		func(context.Context, func(context.Context) error) error { return unreached })
	assert.ErrorIs(t, err, unreached)
	assert.ErrorContains(t, err, "migrate: reach the database:")
	var exists bool
	require.NoError(t, tdb.Owner.QueryRow(context.Background(),
		`SELECT to_regclass('public.schema_migrations') IS NOT NULL`).Scan(&exists))
	assert.False(t, exists, "nothing was done")

	attempts := 0
	counting := func(ctx context.Context, attempt func(context.Context) error) error {
		attempts++
		return attempt(ctx)
	}
	err = migrate.UpReaching(context.Background(), weakURL(t, tdb), counting)
	assert.ErrorContains(t, err, "bypass")
	assert.Equal(t, 1, attempts)
}

// A refused password is never tried again: a retry would only delay the
// refusal, and could lock the account.
func TestUpReachingDoesNotTryARefusedPasswordAgain(t *testing.T) {
	tdb := testdb.Unmigrated(t)
	u, err := url.Parse(tdb.OwnerURL)
	require.NoError(t, err)
	u.User = url.UserPassword(u.User.Username(), "not-"+randomHex(t, 8))
	c := &clock{}
	c.onSleep = func(int) { t.Error("a refused password was tried again") }
	err = migrate.UpReaching(context.Background(), u.String(), reachWith(c.retry()))
	v, ok := db.AsViolation(err)
	require.True(t, ok, "%v", err)
	assert.Equal(t, db.Other, v.Kind)
	assert.Zero(t, c.sleeps)
}
