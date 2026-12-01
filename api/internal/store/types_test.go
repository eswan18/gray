package store_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/db"
	"github.com/eswan18/gray/api/internal/testdb"
	"github.com/eswan18/gray/api/wire"
)

// wire.Date and wire.TimeOfDay go to Postgres and back through the pool the
// server uses, in QueryExecModeExec, where every parameter is text with no
// type: as parameters, as results, and as NULL through a pointer.
func TestDateAndTimeOfDayRoundTripInExecMode(t *testing.T) {
	tdb := testdb.Fresh(t)
	ctx := context.Background()
	pool, err := db.Open(ctx, tdb.AppURL)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	user := tdb.NewUser(t, "Pacific/Kiritimati")
	project := tdb.PersonalProject(t, user)

	d, err := wire.NewDate(2026, 2, 28)
	require.NoError(t, err)
	tod, err := wire.NewTimeOfDay(23, 59)
	require.NoError(t, err)

	err = pool.WithUser(ctx, user, func(tx pgx.Tx) error {
		// Plain parameters and results. The session's TimeZone is far from
		// UTC on purpose: neither type carries a zone, so it must not matter.
		_, err := tx.Exec(ctx, `SELECT set_config('TimeZone', 'Pacific/Kiritimati', true)`)
		require.NoError(t, err)
		var gotD wire.Date
		var gotT wire.TimeOfDay
		var asText string
		require.NoError(t, tx.QueryRow(ctx, `SELECT $1::date, $2::time, $1::date::text || ' ' || $2::time::text`, d, tod).
			Scan(&gotD, &gotT, &asText))
		assert.Equal(t, d, gotD)
		assert.Equal(t, tod, gotT)
		assert.Equal(t, "2026-02-28 23:59:00", asText)

		// Date arithmetic sees the date itself.
		var next wire.Date
		require.NoError(t, tx.QueryRow(ctx, `SELECT $1::date + 1`, d).Scan(&next))
		assert.Equal(t, "2026-03-01", next.String())

		// NULL in both directions, through pointers.
		var nd *wire.Date
		var nt *wire.TimeOfDay
		require.NoError(t, tx.QueryRow(ctx, `SELECT $1::date, $2::time`, (*wire.Date)(nil), (*wire.TimeOfDay)(nil)).
			Scan(&nd, &nt))
		assert.Nil(t, nd)
		assert.Nil(t, nt)
		var isNull bool
		require.NoError(t, tx.QueryRow(ctx, `SELECT $1::date IS NULL`, (*wire.Date)(nil)).Scan(&isNull))
		assert.True(t, isNull)

		// A non-NULL value through a pointer.
		require.NoError(t, tx.QueryRow(ctx, `SELECT $1::date, $2::time`, &d, &tod).Scan(&nd, &nt))
		require.NotNil(t, nd)
		require.NotNil(t, nt)
		assert.Equal(t, d, *nd)
		assert.Equal(t, tod, *nt)

		// NULL into a value, not a pointer, is an error, not a zero.
		var v wire.Date
		assert.Error(t, tx.QueryRow(ctx, `SELECT NULL::date`).Scan(&v))
		var vt wire.TimeOfDay
		assert.Error(t, tx.QueryRow(ctx, `SELECT NULL::time`).Scan(&vt))

		// Through a real table, where Postgres infers the parameters' types
		// from the columns.
		var id uuid.UUID
		require.NoError(t, tx.QueryRow(ctx, `
			INSERT INTO gray.tasks (project_id, title, overdue_mode, created_by, due_date, due_time)
			VALUES ($1, 't', 'stay', gray.current_user_id(), $2, $3)
			RETURNING id`, project, d, tod).Scan(&id))
		var due, display *wire.Date
		var at *wire.TimeOfDay
		require.NoError(t, tx.QueryRow(ctx, `
			SELECT due_date, display_due_date, due_time FROM gray.tasks_computed WHERE id = $1`, id).
			Scan(&due, &display, &at))
		require.NotNil(t, due)
		require.NotNil(t, at)
		assert.Equal(t, d, *due)
		assert.Equal(t, d, *display)
		assert.Equal(t, tod, *at)

		_, err = tx.Exec(ctx, `UPDATE gray.tasks SET due_time = NULL, due_date = $2 WHERE id = $1`, id, (*wire.Date)(nil))
		require.NoError(t, err)
		require.NoError(t, tx.QueryRow(ctx, `SELECT due_date, due_time FROM gray.tasks WHERE id = $1`, id).Scan(&due, &at))
		assert.Nil(t, due)
		assert.Nil(t, at)

		// A stored time with seconds, which the server never writes, reads
		// back to the minute.
		require.NoError(t, tx.QueryRow(ctx, `SELECT '07:08:09.5'::time`).Scan(&vt))
		assert.Equal(t, "07:08", vt.String())

		// The extremes of the Date's range.
		for _, s := range []string{"0001-01-01", "9999-12-31", "2024-02-29"} {
			in, err := wire.ParseDate(s)
			require.NoError(t, err)
			require.NoError(t, tx.QueryRow(ctx, `SELECT $1::date`, in).Scan(&v))
			assert.Equal(t, s, v.String())
		}
		// A date Postgres has and Date does not is an error.
		assert.Error(t, tx.QueryRow(ctx, `SELECT 'infinity'::date`).Scan(&v))
		assert.Error(t, tx.QueryRow(ctx, `SELECT '10000-01-01'::date`).Scan(&v))
		return nil
	})
	require.NoError(t, err)
}

// The zero Date is not a date: sending one is an error, not a NULL.
func TestZeroDateIsNotSent(t *testing.T) {
	tdb := testdb.Fresh(t)
	ctx := context.Background()
	pool, err := db.Open(ctx, tdb.AppURL)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	user := tdb.NewUser(t, "UTC")
	err = pool.WithUser(ctx, user, func(tx pgx.Tx) error {
		var s *string
		return tx.QueryRow(ctx, `SELECT $1::date::text`, wire.Date{}).Scan(&s)
	})
	assert.Error(t, err)
}
