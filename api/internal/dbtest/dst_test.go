package dbtest

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/migrate"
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

// dstTask is a task in a zone that changes its clocks, and whether it is
// overdue at each instant that tells one reading of its due time from
// another.
type dstTask struct {
	name   string
	zone   string
	due    string // due_date
	time   string // due_time, or "" for none
	mode   string // overdue_mode, or "" for stay
	checks []dstCheck
}

// dstCheck is an instant, in UTC, what the user's clock shows then, and
// whether the task is overdue.
type dstCheck struct {
	at, local string
	want      bool
}

// A timed task is overdue once its due moment has passed, the first instant
// the user's clock shows its due date and time, and stays overdue
// (migration 0013): not at that instant itself, and from a microsecond
// later. On the day a zone falls back, a due time in the repeated hour is
// overdue once its first occurrence has passed, and through the second
// pass, which once made it not overdue again (America/Chicago at 07:00Z,
// 07:15Z and 07:29Z); on the day it springs forward, a due time the clock
// skips is overdue from the moment the clock jumps past it, the end of the
// gap, that moment included. A due time of 24:00 is overdue at the next
// midnight itself, when its date is past, as an untimed task is. The
// microsecond checks pin each comparison's strictness, and so the instant
// a task turns overdue: at a time the clock shows once, either comparison
// made inclusive would make it overdue at the instant itself. A due time
// just after the repeated hour, read with the offset before the change,
// would come an hour early: it does not. An untimed task is overdue once the user's date
// is past its due date, so a second pass through the evening before
// midnight (America/Santiago) does not make it overdue. Lord Howe's changes
// are half an hour and Troll's two hours, so that the reading rests on no
// change being an hour.
//
// Each instant is read under two session time zones, UTC and the user's
// own, which a filter's savepoint sets: an instant plus a day is a day of
// the session's calendar, so the view adds hours.
func TestIsOverdueAcrossDaylightSaving(t *testing.T) {
	tdb := testdb.Fresh(t)
	ctx := context.Background()
	tasks := []dstTask{
		// America/Chicago falls back on 2026-11-01: 02:00 CDT becomes 01:00
		// CST at 07:00Z, so 01:00 to 01:59 comes twice.
		{name: "due in the repeated hour", zone: "America/Chicago", due: "2026-11-01", time: "01:30",
			checks: []dstCheck{
				{"2026-11-01 06:29:00+00", "01:29 CDT, the first pass", false},
				{"2026-11-01 06:30:00+00", "01:30 CDT exactly, its first occurrence", false},
				{"2026-11-01 06:30:00.000001+00", "a microsecond after its first occurrence", true},
				{"2026-11-01 06:31:00+00", "01:31 CDT, the first pass", true},
				{"2026-11-01 06:59:00+00", "01:59 CDT, the first pass", true},
				{"2026-11-01 07:00:00+00", "01:00 CST, the second pass", true},
				{"2026-11-01 07:15:00+00", "01:15 CST, the second pass", true},
				{"2026-11-01 07:29:00+00", "01:29 CST, the second pass", true},
				{"2026-11-01 07:30:00+00", "01:30 CST exactly, its second occurrence", true},
				{"2026-11-01 07:31:00+00", "01:31 CST, the second pass", true},
				{"2026-11-02 06:00:00+00", "00:00 CST the next day", true},
			}},
		{name: "bumped to today, due in the repeated hour", zone: "America/Chicago", due: "2026-10-30",
			time: "01:30", mode: "bump_today",
			checks: []dstCheck{
				{"2026-11-01 06:29:00+00", "01:29 CDT, the first pass", false},
				{"2026-11-01 06:31:00+00", "01:31 CDT, the first pass", true},
				{"2026-11-01 07:15:00+00", "01:15 CST, the second pass", true},
			}},
		{name: "due just after the repeated hour", zone: "America/Chicago", due: "2026-11-01", time: "02:30",
			checks: []dstCheck{
				{"2026-11-01 07:45:00+00", "01:45 CST, the second pass", false},
				{"2026-11-01 08:29:00+00", "02:29 CST", false},
				{"2026-11-01 08:31:00+00", "02:31 CST", true},
			}},
		{name: "due before the repeated hour", zone: "America/Chicago", due: "2026-11-01", time: "00:30",
			checks: []dstCheck{
				{"2026-11-01 05:29:59.999999+00", "a microsecond before 00:30 CDT", false},
				{"2026-11-01 05:30:00+00", "00:30 CDT exactly", false},
				{"2026-11-01 05:30:00.000001+00", "a microsecond after 00:30 CDT", true},
				{"2026-11-01 07:15:00+00", "01:15 CST, the second pass", true},
			}},
		{name: "untimed, due the day before", zone: "America/Chicago", due: "2026-10-31",
			checks: []dstCheck{
				{"2026-11-01 04:59:59.999999+00", "a microsecond before midnight", false},
				{"2026-11-01 05:00:00+00", "00:00 CDT the next day, exactly", true},
				{"2026-11-01 07:15:00+00", "01:15 CST, the second pass", true},
			}},
		{name: "untimed, due on the day", zone: "America/Chicago", due: "2026-11-01",
			checks: []dstCheck{
				{"2026-11-01 07:15:00+00", "01:15 CST, the second pass", false},
				{"2026-11-02 05:59:00+00", "23:59 CST on the due date", false},
				{"2026-11-02 06:00:00+00", "00:00 CST the next day", true},
			}},
		{name: "due at 24:00", zone: "America/Chicago", due: "2026-11-01", time: "24:00",
			checks: []dstCheck{
				{"2026-11-02 05:59:59.999999+00", "a microsecond before midnight", false},
				{"2026-11-02 06:00:00+00", "00:00 CST the next day, exactly, the date past", true},
			}},
		// America/Chicago springs forward on 2026-03-08: 02:00 CST becomes
		// 03:00 CDT at 08:00Z, so 02:00 to 02:59 never comes.
		{name: "due in the skipped hour", zone: "America/Chicago", due: "2026-03-08", time: "02:30",
			checks: []dstCheck{
				{"2026-03-08 07:59:59.999999+00", "a microsecond before the clock jumps", false},
				{"2026-03-08 08:00:00+00", "03:00 CDT exactly, the clock past 02:30", true},
				{"2026-03-08 08:29:00+00", "03:29 CDT", true},
				{"2026-03-08 09:00:00+00", "04:00 CDT", true},
			}},
		{name: "due before the skipped hour", zone: "America/Chicago", due: "2026-03-08", time: "01:30",
			checks: []dstCheck{
				{"2026-03-08 07:29:00+00", "01:29 CST", false},
				{"2026-03-08 07:31:00+00", "01:31 CST", true},
			}},
		{name: "due after the skipped hour", zone: "America/Chicago", due: "2026-03-08", time: "03:30",
			checks: []dstCheck{
				{"2026-03-08 08:29:00+00", "03:29 CDT", false},
				{"2026-03-08 08:30:00+00", "03:30 CDT exactly", false},
				{"2026-03-08 08:30:00.000001+00", "a microsecond after 03:30 CDT", true},
			}},
		// Australia/Lord_Howe moves by half an hour: on 2026-04-05, 02:00
		// +11 becomes 01:30 +1030 at 15:00Z on the 4th; on 2026-10-04,
		// 02:00 +1030 becomes 02:30 +11 at 15:30Z on the 3rd.
		{name: "Lord Howe, due in the repeated half hour", zone: "Australia/Lord_Howe", due: "2026-04-05", time: "01:45",
			checks: []dstCheck{
				{"2026-04-04 14:44:00+00", "01:44 +11, the first pass", false},
				{"2026-04-04 14:46:00+00", "01:46 +11, the first pass", true},
				{"2026-04-04 15:00:00+00", "01:30 +1030, the second pass", true},
				{"2026-04-04 15:14:00+00", "01:44 +1030, the second pass", true},
			}},
		{name: "Lord Howe, due in the skipped half hour", zone: "Australia/Lord_Howe", due: "2026-10-04", time: "02:15",
			checks: []dstCheck{
				{"2026-10-03 15:29:00+00", "01:59 +1030", false},
				{"2026-10-03 15:30:00+00", "02:30 +11, the clock past 02:15", true},
				{"2026-10-03 15:44:00+00", "02:44 +11", true},
			}},
		// Antarctica/Troll moves by two hours, at 01:00Z: on 2026-10-25,
		// 03:00 +02 becomes 01:00 +00; on 2026-03-29, 01:00 +00 becomes 03:00
		// +02.
		{name: "Troll, due in the repeated two hours", zone: "Antarctica/Troll", due: "2026-10-25", time: "02:30",
			checks: []dstCheck{
				{"2026-10-25 00:29:00+00", "02:29 +02, the first pass", false},
				{"2026-10-25 00:31:00+00", "02:31 +02, the first pass", true},
				{"2026-10-25 01:00:00+00", "01:00 +00, the second pass", true},
				{"2026-10-25 02:29:00+00", "02:29 +00, the second pass", true},
			}},
		{name: "Troll, due in the skipped two hours", zone: "Antarctica/Troll", due: "2026-03-29", time: "02:30",
			checks: []dstCheck{
				{"2026-03-29 00:59:00+00", "00:59 +00", false},
				{"2026-03-29 01:00:00+00", "03:00 +02, the clock past 02:30", true},
				{"2026-03-29 02:29:00+00", "04:29 +02", true},
			}},
		// America/Santiago changes at midnight: on 2026-04-05 at 03:00Z,
		// 24:00 -03 on the 4th becomes 23:00 -04, so 23:00 to 23:59 on the
		// 4th comes twice; on 2026-09-06 at 04:00Z, 00:00 -04 becomes 01:00
		// -03, so 00:00 to 00:59 on the 6th never comes.
		{name: "Santiago, untimed, due on the evening that repeats", zone: "America/Santiago", due: "2026-04-04",
			checks: []dstCheck{
				{"2026-04-05 03:15:00+00", "23:15 -04 on the 4th, the second pass", false},
				{"2026-04-05 03:59:00+00", "23:59 -04 on the 4th", false},
				{"2026-04-05 04:00:00+00", "00:00 -04 on the 5th", true},
			}},
		{name: "Santiago, due in the repeated hour before midnight", zone: "America/Santiago", due: "2026-04-04", time: "23:30",
			checks: []dstCheck{
				{"2026-04-05 02:29:00+00", "23:29 -03 on the 4th, the first pass", false},
				{"2026-04-05 02:31:00+00", "23:31 -03 on the 4th, the first pass", true},
				{"2026-04-05 03:15:00+00", "23:15 -04 on the 4th, the second pass", true},
			}},
		{name: "Santiago, due in the skipped hour after midnight", zone: "America/Santiago", due: "2026-09-06", time: "00:30",
			checks: []dstCheck{
				{"2026-09-06 03:59:00+00", "23:59 -04 on the 5th", false},
				{"2026-09-06 04:00:00+00", "01:00 -03 on the 6th, the clock past 00:30", true},
			}},
		{name: "Santiago, untimed, due the day whose first hour is skipped", zone: "America/Santiago", due: "2026-09-05",
			checks: []dstCheck{
				{"2026-09-06 03:59:00+00", "23:59 -04 on the 5th", false},
				{"2026-09-06 04:00:00+00", "01:00 -03 on the 6th", true},
			}},
	}

	users := map[string]uuid.UUID{}
	ids := make([]uuid.UUID, len(tasks))
	for i, task := range tasks {
		user, ok := users[task.zone]
		if !ok {
			user = tdb.NewUser(t, task.zone)
			users[task.zone] = user
		}
		mode := task.mode
		if mode == "" {
			mode = "stay"
		}
		var dueTime *string
		if task.time != "" {
			dueTime = &task.time
		}
		require.NoError(t, tdb.Owner.QueryRow(ctx, `
			INSERT INTO gray.tasks (project_id, title, created_by, overdue_mode, due_date, due_time)
			SELECT personal_project_id, $2, id, $3, $4::date, $5::time FROM gray.users WHERE id = $1
			RETURNING id`, user, task.name, mode, task.due, dueTime).Scan(&ids[i]), task.name)
	}

	for i, task := range tasks {
		t.Run(task.name, func(t *testing.T) {
			for _, session := range []string{"UTC", task.zone} {
				for _, c := range task.checks {
					var overdue *bool
					require.NoError(t, tdb.AsUser(t, users[task.zone], func(tx pgx.Tx) error {
						if _, err := tx.Exec(ctx, `SELECT set_config('TimeZone', $1, true)`, session); err != nil {
							return err
						}
						return tx.QueryRow(ctx, `SELECT is_overdue FROM (`+tasksComputedAt(t, tdb, c.at)+`) v
							WHERE v.id = $1`, ids[i]).Scan(&overdue)
					}))
					if assert.NotNil(t, overdue, "is_overdue is NULL") {
						assert.Equal(t, c.want, *overdue, "due %s %s %s, at %s (%s), the session in %s",
							task.due, task.time, task.zone, c.at, c.local, session)
					}
				}
			}
		})
	}
}

// Postgres's own reading of a local time the clock skips or repeats, which
// the view does not take: the Postgres 18 documentation, Appendix B.2
// ("Handling of Invalid or Ambiguous Timestamps"), says that a time in a
// spring-forward gap takes the UTC offset in force just before the change,
// and one in a fall-back overlap the offset in force just after it. Either
// way it is the later of the two instants the time could name: a skipped
// 02:30 is 03:30 on the new clock, and a repeated 01:30 is its second
// occurrence, an hour after the clock first showed it. The view's due
// moment is the earliest instant the clock shows the time, or for a
// skipped time the end of the gap (TestIsOverdueAcrossDaylightSaving), an
// hour sooner in each case here.
// AT TIME ZONE resolves the offset as the documentation's literal input
// does; this pins it, so that a change in Postgres is noticed.
func TestPostgresReadsASkippedOrRepeatedTimeAsTheLaterInstant(t *testing.T) {
	tdb := testdb.Fresh(t)
	for _, c := range []struct {
		local, zone, want, why string
	}{
		{"2026-03-08 02:30", "America/Chicago", "2026-03-08 08:30:00Z", "skipped: 02:30 CST, 03:30 CDT"},
		{"2026-11-01 01:30", "America/Chicago", "2026-11-01 07:30:00Z", "repeated: 01:30 CST, the second"},
		{"2026-10-04 02:15", "Australia/Lord_Howe", "2026-10-03 15:45:00Z", "skipped: 02:15 +1030, 02:45 +11"},
		{"2026-04-05 01:45", "Australia/Lord_Howe", "2026-04-04 15:15:00Z", "repeated: 01:45 +1030, the second"},
		{"2026-03-29 02:30", "Antarctica/Troll", "2026-03-29 02:30:00Z", "skipped: 02:30 +00, 04:30 +02"},
		{"2026-10-25 02:30", "Antarctica/Troll", "2026-10-25 02:30:00Z", "repeated: 02:30 +00, the second"},
		{"2026-09-06 00:30", "America/Santiago", "2026-09-06 04:30:00Z", "skipped: 00:30 -04, 01:30 -03"},
		{"2026-04-04 23:30", "America/Santiago", "2026-04-05 03:30:00Z", "repeated: 23:30 -04, the second"},
	} {
		var got time.Time
		require.NoError(t, tdb.Owner.QueryRow(context.Background(),
			`SELECT $1::timestamp AT TIME ZONE $2`, c.local, c.zone).Scan(&got))
		assert.Equal(t, c.want, got.UTC().Format("2006-01-02 15:04:05Z"), "%s in %s (%s)", c.local, c.zone, c.why)
	}
}

// is_overdue's arithmetic cannot fail for any row the table allows, in any
// zone a user may have, nor with no zone at all: due dates at both ends of
// their range (1900-01-01 and 2200-12-31), due times at both ends of a day
// (00:00, and 24:00, which the time type allows), untimed tasks, and a
// bumped task, read with the clock at now and at both ends of the range of
// dates, in every zone check_iana_timezone accepts. One row whose
// arithmetic failed would make every read of the view fail. A task due in
// 1900 is overdue now and one due in 2200 is not, wherever the user is; no
// flag is NULL, and with a NULL zone is_overdue is false.
func TestIsOverdueIsDefinedForEveryRowAndZone(t *testing.T) {
	tdb := testdb.Fresh(t)
	ctx := context.Background()
	user := tdb.NewUser(t, "UTC")
	type edge struct {
		name, due, time, mode string
		overdueNow            *bool // at now(), in every zone; nil when it depends on the zone or the hour
	}
	yes, no := true, false
	edges := []edge{
		{"1900, untimed", "1900-01-01", "", "stay", &yes},
		{"1900 at 00:00", "1900-01-01", "00:00", "stay", &yes},
		{"1900 at 24:00", "1900-01-01", "24:00", "stay", &yes},
		{"1900 at 00:00, expiring", "1900-01-01", "00:00", "expire", &yes},
		{"1900 at 23:59, bumped to today", "1900-01-01", "23:59:59.999999", "bump_today", nil},
		{"2200, untimed", "2200-12-31", "", "stay", &no},
		{"2200 at 00:00", "2200-12-31", "00:00", "stay", &no},
		{"2200 at 24:00", "2200-12-31", "24:00", "stay", &no},
		{"2200 at 24:00, bumped", "2200-12-31", "24:00", "bump_today", &no},
	}
	ids := map[uuid.UUID]edge{}
	for _, e := range edges {
		var dueTime *string
		if e.time != "" {
			dueTime = &e.time
		}
		var id uuid.UUID
		require.NoError(t, tdb.Owner.QueryRow(ctx, `
			INSERT INTO gray.tasks (project_id, title, created_by, overdue_mode, due_date, due_time)
			SELECT personal_project_id, $2, id, $3, $4::date, $5::time FROM gray.users WHERE id = $1
			RETURNING id`, user, e.name, e.mode, e.due, dueTime).Scan(&id), e.name)
		ids[id] = e
	}

	var zones []string
	rows, err := tdb.Owner.Query(ctx, `
		SELECT name FROM pg_catalog.pg_timezone_names
		WHERE (name = 'UTC' OR name LIKE '%/%') AND name NOT LIKE 'posix/%' AND name NOT LIKE 'right/%'
		ORDER BY name`)
	require.NoError(t, err)
	zones, err = pgx.CollectRows(rows, pgx.RowTo[string])
	require.NoError(t, err)
	require.Greater(t, len(zones), 300, "the zones check_iana_timezone accepts")

	// Each instant's view, under its own name.
	instants := map[string]string{
		"now":                    "",
		"1900-01-01 00:00:00+00": "1900-01-01 00:00:00+00",
		"2200-12-31 23:59:59+00": "2200-12-31 23:59:59.999999+00",
		"2200-12-31 23:59:59-12": "2200-12-31 23:59:59.999999-12",
		"1900-01-01 00:00:00+14": "1900-01-01 00:00:00+14",
	}
	var views []string
	for name, at := range instants {
		def := `SELECT id, is_overdue FROM gray.tasks_computed`
		if at != "" {
			def = `SELECT id, is_overdue FROM (` + tasksComputedAt(t, tdb, at) + `) v`
		}
		views = append(views, fmt.Sprintf(`SELECT '%s' AS instant, q.* FROM (%s) q`, name, def))
	}
	read := strings.Join(views, " UNION ALL ")

	type reading struct {
		Instant   string
		ID        uuid.UUID
		IsOverdue *bool
	}
	var failures []string
	err = tdb.AsUser(t, user, func(tx pgx.Tx) error {
		for _, zone := range zones {
			if _, err := tx.Exec(ctx, `UPDATE gray.users SET timezone = $1 WHERE id = $2`, zone, user); err != nil {
				return fmt.Errorf("set the zone %s: %w", zone, err)
			}
			rows, err := tx.Query(ctx, read)
			if err != nil {
				return fmt.Errorf("read in %s: %w", zone, err)
			}
			got, err := pgx.CollectRows(rows, pgx.RowToStructByPos[reading])
			if err != nil {
				return fmt.Errorf("read in %s: %w", zone, err)
			}
			if len(got) != len(edges)*len(instants) {
				failures = append(failures, fmt.Sprintf("%s: %d rows, not %d", zone, len(got), len(edges)*len(instants)))
			}
			for _, r := range got {
				e := ids[r.ID]
				switch {
				case r.IsOverdue == nil:
					failures = append(failures, fmt.Sprintf("%s, at %s, %s: is_overdue is NULL", zone, r.Instant, e.name))
				case r.Instant == "now" && e.overdueNow != nil && *r.IsOverdue != *e.overdueNow:
					failures = append(failures, fmt.Sprintf("%s, now, %s: is_overdue is %t", zone, e.name, *r.IsOverdue))
				}
			}
		}
		return errRollback
	})
	require.ErrorIs(t, err, errRollback)
	assert.Empty(t, failures)

	t.Run("with no zone", func(t *testing.T) {
		def := strings.ReplaceAll(tasksComputedAt(t, tdb, "2026-11-01 07:15:00+00"), "u.timezone", "(NULL::text)")
		require.NotEqual(t, tasksComputedAt(t, tdb, "2026-11-01 07:15:00+00"), def, "the view reads u.timezone")
		var n, overdue int
		require.NoError(t, tdb.AsUser(t, user, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE is_overdue IS NOT false)
				FROM (`+def+`) v`).Scan(&n, &overdue)
		}))
		assert.Equal(t, len(edges), n, "rows")
		assert.Zero(t, overdue, "rows whose is_overdue is not false")
	})
}

// Migration 0013 replaces gray.tasks_computed and locks no table, so it has
// no lock loop: the migrating role cannot lock a view gray_views owns, and
// LOCK on a view locks every table the view reads too. So it queues for
// the view, behind any request reading it, for at most the 5-second lock
// timeout it sets, and a request that arrives meanwhile queues behind it.
// Nothing it holds while it waits, ACCESS SHARE on the tables the view
// reads, conflicts with a request's locks, so a request cannot deadlock
// with it: the request reading the view writes a task and reads the view
// again while the migration waits, and both complete, the request behind
// them too. A request that holds the view past the lock timeout makes the
// migration give up with 55P03, even on a connection whose own statement
// timeout is shorter, which the migration's SET LOCAL statement_timeout
// overrides (a 57014 would be left recorded as dirty); nothing of it is
// applied, version 12 is recorded again, not dirty, and the retry
// completes.
func TestOverdueMigrationQueuesForTheView(t *testing.T) {
	ctx := context.Background()
	waitingForTheView := func(t *testing.T, tdb *testdb.DB, n int) {
		t.Helper()
		deadline := time.Now().Add(20 * time.Second)
		for {
			var waiting int
			require.NoError(t, tdb.Owner.QueryRow(ctx, `
				SELECT count(*) FROM pg_catalog.pg_locks
				WHERE relation = 'gray.tasks_computed'::regclass AND NOT granted`).Scan(&waiting))
			if waiting >= n {
				return
			}
			require.True(t, time.Now().Before(deadline), "%d sessions waiting for gray.tasks_computed, not %d", waiting, n)
			time.Sleep(20 * time.Millisecond)
		}
	}

	t.Run("it waits out a request, and one behind it completes", func(t *testing.T) {
		tdb := testdb.AtVersion(t, 12)
		a := newAccount(t, tdb)
		holder := beginRequest(t, tdb, a.user)
		_, err := holder.Exec(ctx, `SELECT count(*) FROM gray.tasks_computed`)
		require.NoError(t, err)

		done := make(chan error, 1)
		go func() { done <- migrate.Up(ctx, tdb.OwnerURL) }()
		waitForMigration(t, tdb, done, `wait_event_type = 'Lock'`, "queued for gray.tasks_computed")

		behind := make(chan error, 1)
		go func() {
			behind <- func() error {
				tx, err := tdb.App.Begin(ctx)
				if err != nil {
					return err
				}
				defer func() { _ = tx.Rollback(ctx) }()
				if _, err := tx.Exec(ctx, `SELECT set_config('app.current_user_id', $1, true),
					set_config('statement_timeout', '9s', true), set_config('lock_timeout', '5s', true)`,
					a.user.String()); err != nil {
					return err
				}
				if _, err := tx.Exec(ctx, `SELECT count(*) FROM gray.tasks_computed`); err != nil {
					return err
				}
				return tx.Commit(ctx)
			}()
		}()
		waitingForTheView(t, tdb, 2)

		_, err = holder.Exec(ctx, `UPDATE gray.tasks SET title = 'meanwhile' WHERE id = $1`, a.task)
		require.NoError(t, err, "the request writes a task while the migration waits")
		_, err = holder.Exec(ctx, `SELECT count(*) FROM gray.tasks_computed`)
		require.NoError(t, err, "the request reads the view again while the migration waits")
		require.NoError(t, holder.Commit(ctx))
		require.NoError(t, <-done)
		require.NoError(t, <-behind, "the request behind the migration")
		requireRecorded(t, tdb, migrate.LatestVersion(), false)
	})

	t.Run("it gives up on a request that outlasts its lock timeout, and is retried", func(t *testing.T) {
		tdb := testdb.AtVersion(t, 12)
		a := newAccount(t, tdb)
		holder := beginRequest(t, tdb, a.user)
		_, err := holder.Exec(ctx, `SELECT count(*) FROM gray.tasks_computed`)
		require.NoError(t, err)

		u, err := url.Parse(tdb.OwnerURL)
		require.NoError(t, err)
		q := u.Query()
		q.Set("statement_timeout", "2s")
		u.RawQuery = q.Encode()
		err = migrate.Up(ctx, u.String())
		require.Error(t, err)
		assert.ErrorContains(t, err, "(SQLSTATE 55P03)")
		requireRecorded(t, tdb, 12, false)
		var old bool
		require.NoError(t, tdb.Owner.QueryRow(ctx,
			`SELECT pg_get_viewdef('gray.tasks_computed'::regclass) LIKE '%time_of_day%'`).Scan(&old))
		assert.True(t, old, "gray.tasks_computed is still migration 12's")

		require.NoError(t, holder.Rollback(ctx))
		require.NoError(t, migrate.Up(ctx, tdb.OwnerURL), "the retry")
		requireRecorded(t, tdb, migrate.LatestVersion(), false)
	})
}
