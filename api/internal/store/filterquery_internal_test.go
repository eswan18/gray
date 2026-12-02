package store

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// marker stands for anything of the request's or the rows' that a Postgres
// message might quote.
const marker = "zz-quoted-value-zz"

// Every SQLSTATE a validated filter can raise for what it says is the
// filter's own error, with a fixed message of the server's that quotes
// nothing; everything else is the server's, passed through. One row per
// code.
func TestFilterErrorTable(t *testing.T) {
	cases := []struct {
		code string
		want string // the message, or "" for a server error
	}{
		// Class 22: data exceptions.
		{"22P02", "a value could not be converted to the type it is cast or compared to"},
		{"22007", "a value could not be read as a date, time or interval"},
		{"22008", "a date or time is out of range"},
		{"22003", "a number is out of range"},
		{"22012", "division by zero"},
		{"22015", "an interval is out of range"},
		// Filters have no regular expressions, so an invalid one is no
		// longer listed; it would still be the filter's, as class 22.
		{"2201B", "the filter failed while running"},
		{"22023", "a function was given a value it does not accept"},
		{"22011", "a substring position or length is not valid"},
		{"22021", "a value contains a character that is not valid"},
		{"2202E", "an array subscript is out of range"},
		{"22000", "the filter failed while running"},
		{"22P05", "the filter failed while running"},
		// Class 42: only the codes a filter that filter.Parse accepted can
		// raise by what it says, each reached by a filter in ops' tests.
		{"42883", "a function or operator does not exist for these types; add a cast"},
		{"42804", "the types of the values do not match"},
		{"42846", "a value cannot be cast to that type"},
		{"42725", "a function or operator call is ambiguous; add a cast"},
		{"42P18", "the type of a value could not be determined; add a cast"},
		// Feature not supported, and program limits.
		{"0A000", "the filter uses something the database does not support there"},
		{"54000", "the filter is too complex"},
		{"54001", "the filter is too complex"},
		{"54011", "the filter is too complex"},
		{"54023", "the filter is too complex"},
		// The server's: privilege, connection, resources, other cancellations,
		// internal errors, and anything unlisted. The rest of class 42 is the
		// server's too: filter.Parse checks names, columns and syntax, so a
		// missing table, column or object, or a syntax error, means the
		// schema or the parser is not what the server expects, as after a
		// broken deploy. 42P22, an indeterminate collation, needs COLLATE,
		// which filter.Parse refuses.
		{"42501", ""},
		{"42P01", ""},
		{"42601", ""},
		{"42703", ""},
		{"42P02", ""},
		{"42704", ""},
		{"42P22", ""},
		{"42000", ""},
		{"42P10", ""},
		{"08000", ""},
		{"08006", ""},
		{"53100", ""},
		{"53200", ""},
		{"53300", ""},
		{"57000", ""},
		{"57P01", ""},
		{"XX000", ""},
		{"XX001", ""},
		{"40001", ""},
		{"40P01", ""},
		{"25P02", ""},
		{"23505", ""},
		{"0A001", ""},
		{"", ""},
	}
	for _, tc := range cases {
		t.Run(tc.code, func(t *testing.T) {
			pg := &pgconn.PgError{Code: tc.code, Message: "message " + marker, Detail: marker, Hint: marker, Where: marker}
			err := filterError(context.Background(), context.Background(), fmt.Errorf("x: %w", pg))
			var run *FilterRunError
			if tc.want == "" {
				assert.False(t, errors.As(err, &run), "%v", err)
				assert.ErrorIs(t, err, ErrFilterFailed)
				var back *pgconn.PgError
				assert.True(t, errors.As(err, &back), "the Postgres error stays findable, for its code")
				return
			}
			require.ErrorAs(t, err, &run)
			assert.Equal(t, tc.code, run.Code)
			assert.Equal(t, tc.want, run.Message)
			assert.NotContains(t, run.Message+run.Error(), marker)
			assert.Less(t, len(run.Message), 100)
			assert.NotErrorIs(t, err, ErrFilterFailed)
		})
	}

	// The statement timeout is its own answer.
	err := filterError(context.Background(), context.Background(), &pgconn.PgError{Code: "57014", Message: marker})
	assert.ErrorIs(t, err, ErrFilterTimeout)

	// A request that ended is not the filter's fault, whatever the code.
	done, cancel := context.WithCancel(context.Background())
	cancel()
	for _, code := range []string{"57014", "22012"} {
		err := filterError(done, context.Background(), &pgconn.PgError{Code: code, Message: marker})
		assert.NotErrorIs(t, err, ErrFilterTimeout)
		var run *FilterRunError
		assert.False(t, errors.As(err, &run))
	}
	// The query's own deadline running out, from the server's side, is the
	// filter's timeout, as its statement timeout is, whichever fired first
	// and whatever error the query then returned.
	expired, cancelExpired := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancelExpired()
	for _, err := range []error{
		&pgconn.PgError{Code: "57014", Message: marker},
		&pgconn.PgError{Code: "22012", Message: marker},
		fmt.Errorf("timeout: %w", context.DeadlineExceeded),
		errors.New("conn closed"),
	} {
		got := filterError(context.Background(), expired, err)
		assert.ErrorIs(t, got, ErrFilterTimeout, "%v", err)
		assert.NotErrorIs(t, got, ErrFilterFailed, "%v", err)
	}
	// A query context cancelled rather than out of time is not the
	// filter's; TaskIDsMatching never cancels it before the query ends.
	for _, code := range []string{"57014", "22012"} {
		err := filterError(context.Background(), done, &pgconn.PgError{Code: code, Message: marker})
		assert.NotErrorIs(t, err, ErrFilterTimeout)
		var run *FilterRunError
		assert.False(t, errors.As(err, &run))
	}
	// An error that is not Postgres's is the server's.
	assert.ErrorIs(t, filterError(context.Background(), context.Background(), errors.New("conn closed")), ErrFilterFailed)
}
