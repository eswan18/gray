package dbtest

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/testdb"
)

// tasksComputedAt returns gray.tasks_computed's own definition, as the
// database holds it, with its clock, now(), replaced by the instant at, so
// that a test can read the view as it would be at any moment. It fails if
// the definition reads the time any other way, which the replacement would
// miss.
func tasksComputedAt(t *testing.T, tdb *testdb.DB, at string) string {
	t.Helper()
	var def string
	require.NoError(t, tdb.Owner.QueryRow(context.Background(),
		`SELECT pg_get_viewdef('gray.tasks_computed'::regclass, true)`).Scan(&def))
	require.Positive(t, strings.Count(def, "now()"), "the view no longer reads now(): %s", def)
	other := regexp.MustCompile(`(?i)\b(clock_timestamp|statement_timestamp|transaction_timestamp|timeofday|current_timestamp|current_time|localtime|localtimestamp|current_date)\b`)
	require.False(t, other.MatchString(def), "the view reads the time some other way: %s", def)
	def = strings.TrimSuffix(strings.TrimSpace(def), ";")
	return strings.ReplaceAll(def, "now()", "'"+at+"'::timestamptz")
}

// KNOWN LIMITATION, pinned so that any change to it is noticed: is_overdue
// is not monotonic across a daylight-saving fall-back.
//
// gray.tasks_computed decides that a task due today is overdue by comparing
// wall-clock times: t.due_time < (now() AT TIME ZONE u.timezone)::time. On
// the day a zone falls back, the hour before the change happens twice, and
// a task due within it is overdue during the first pass, not overdue again
// for up to an hour once the clocks go back, and overdue again when the
// second pass reaches its time. In America/Chicago on 2026-11-01, 02:00 CDT
// becomes 01:00 CST at 07:00Z; a task due at 01:30 is overdue at 06:45Z
// (01:45 CDT), not at 07:15Z (01:15 CST), and again at 07:45Z (01:45 CST).
// Nothing else is affected: dates, and so roll-forward, expiry and
// readiness, are whole days, and a spring-forward gap only moves the
// moment a task becomes overdue to the end of the gap, monotonically.
//
// If this test fails, the view's behaviour changed. If it now compares
// instants, that is the fix this pins the absence of (see the hardening
// report): replace the fall-back expectations with the new, monotonic ones
// rather than deleting the test.
func TestKnownLimitationIsOverdueFlipsBackAfterAFallBack(t *testing.T) {
	tdb := testdb.Fresh(t)
	ctx := context.Background()
	user := tdb.NewUser(t, "America/Chicago")
	project := tdb.PersonalProject(t, user)
	var fallBack, springForward uuid.UUID
	require.NoError(t, tdb.Owner.QueryRow(ctx, `
		INSERT INTO gray.tasks (project_id, title, created_by, overdue_mode, due_date, due_time)
		VALUES ($1, 'due in the repeated hour', $2, 'stay', '2026-11-01', '01:30') RETURNING id`,
		project, user).Scan(&fallBack))
	require.NoError(t, tdb.Owner.QueryRow(ctx, `
		INSERT INTO gray.tasks (project_id, title, created_by, overdue_mode, due_date, due_time)
		VALUES ($1, 'due in the skipped hour', $2, 'stay', '2026-03-08', '02:30') RETURNING id`,
		project, user).Scan(&springForward))

	overdueAt := func(task uuid.UUID, at string) bool {
		t.Helper()
		var overdue bool
		require.NoError(t, tdb.AsUser(t, user, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, `SELECT is_overdue FROM (`+tasksComputedAt(t, tdb, at)+`) v WHERE v.id = $1`,
				task).Scan(&overdue)
		}))
		return overdue
	}
	for _, c := range []struct {
		at, local string
		want      bool
	}{
		{"2026-11-01 06:29:00+00", "01:29 CDT, the first pass", false},
		{"2026-11-01 06:31:00+00", "01:31 CDT, the first pass", true},
		{"2026-11-01 06:59:00+00", "01:59 CDT, the first pass", true},
		// The limitation: overdue again for half an hour.
		{"2026-11-01 07:00:00+00", "01:00 CST, the second pass", false},
		{"2026-11-01 07:15:00+00", "01:15 CST, the second pass", false},
		{"2026-11-01 07:29:00+00", "01:29 CST, the second pass", false},
		{"2026-11-01 07:31:00+00", "01:31 CST, the second pass", true},
		{"2026-11-01 07:45:00+00", "01:45 CST, the second pass", true},
		{"2026-11-02 06:00:00+00", "00:00 CST the next day", true},
	} {
		assert.Equal(t, c.want, overdueAt(fallBack, c.at), "due 2026-11-01 01:30 Chicago, at %s (%s)", c.at, c.local)
	}
	// The gap of a spring-forward moves the moment a task due within it
	// becomes overdue to the end of the gap, and it stays overdue.
	for _, c := range []struct {
		at, local string
		want      bool
	}{
		{"2026-03-08 07:59:00+00", "01:59 CST", false},
		{"2026-03-08 08:00:00+00", "03:00 CDT", true},
		{"2026-03-08 09:00:00+00", "04:00 CDT", true},
	} {
		assert.Equal(t, c.want, overdueAt(springForward, c.at), "due 2026-03-08 02:30 Chicago, at %s (%s)", c.at, c.local)
	}
}
