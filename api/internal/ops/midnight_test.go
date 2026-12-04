package ops

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/testdb"
)

// The zone AwayFromMidnight moves UTC users to, and how near midnight a
// test may start before it does so or waits.
const (
	// awayFromMidnightZone is twelve hours behind UTC: in UTC's last hour,
	// the same date, and about eleven in the morning.
	awayFromMidnightZone = "Etc/GMT+12"
	// utcMargin is how near midnight a UTC user's test may start: no test
	// runs for an hour.
	utcMargin = time.Hour
	// otherMargin is how near midnight a test in a zone it chose may start
	// before it waits for midnight to pass. Those tests take seconds.
	otherMargin = time.Minute
)

// AwayFromMidnight keeps a test that asserts dates against user's today
// from running across midnight in user's zone. Such a test reads today
// once, near its start, and the server reads its own today again at every
// action: across midnight the two are a day apart, and the test fails for
// that alone, as one in about every thousand runs of the package would.
//
// When user is in UTC, the zone of the test users most tests make, and
// midnight there is less than utcMargin away, every UTC user of tdb's
// database is moved, as the owner, to awayFromMidnightZone, where it is the
// same date and about eleven in the morning, so that no test reaches the
// next midnight; the users move together, so their todays stay one. A
// user in any other zone is in one its test chose for its date, which
// cannot be moved, so when midnight there is less than otherMargin away the
// test waits for it to pass. At any other time, which is almost always,
// nothing changes. A test that asserts a user's zone is UTC after calling
// it would fail in UTC's last hour; none does.
func AwayFromMidnight(t testing.TB, tdb *testdb.DB, user uuid.UUID) {
	t.Helper()
	ctx := context.Background()
	var zone string
	var seconds float64
	require.NoError(t, tdb.Owner.QueryRow(ctx, `
		SELECT u.timezone, extract(epoch FROM date_trunc('day', now() AT TIME ZONE u.timezone) + interval '1 day'
		                                      - (now() AT TIME ZONE u.timezone))::float8
		FROM gray.users u WHERE u.id = $1`, user).Scan(&zone, &seconds))
	left := time.Duration(seconds * float64(time.Second))
	switch {
	case zone == "UTC" && left < utcMargin:
		t.Logf("midnight in UTC is %v away: moving this database's UTC users to %s", left.Round(time.Second), awayFromMidnightZone)
		_, err := tdb.Owner.Exec(ctx, `UPDATE gray.users SET timezone = $1 WHERE timezone = 'UTC'`, awayFromMidnightZone)
		require.NoError(t, err)
	case zone != "UTC" && left < otherMargin:
		t.Logf("midnight in %s is %v away: waiting for it to pass", zone, left.Round(time.Millisecond))
		time.Sleep(left + time.Second)
	}
}
