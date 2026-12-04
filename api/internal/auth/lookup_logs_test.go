package auth

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/auth/idptest"
)

// marker is a string made at run time, so that a log line holding it is
// easy to find.
func marker(t *testing.T, prefix string) string {
	t.Helper()
	b := make([]byte, 8)
	_, err := rand.Read(b)
	require.NoError(t, err)
	return prefix + "-" + hex.EncodeToString(b)
}

// A user lookup that fails with a Postgres error is logged by the error's
// SQLSTATE, constraint, table, schema, column and routine, as every other
// database error the server logs, never by its message or detail: either
// can quote a value from the request (CLAUDE.md, "Logging"). Each path
// that looks a user up is tried: a bearer request, a browser session and
// the sign-in callback. An error that is not Postgres's, pgx's or the
// server's own, is logged as it is.
func TestFailedLookupsLogNoDatabaseMessage(t *testing.T) {
	buf := debugLogs(t)
	e := newEnvNoDB(t)
	message, detail := marker(t, "message"), marker(t, "detail")
	pgErr := &pgconn.PgError{Severity: "ERROR", Code: "23514", Message: `new row violates "` + message + `"`,
		Detail: "Failing row contains (" + detail + ").", ConstraintName: "users_display_name_length",
		TableName: "users", SchemaName: "gray", ColumnName: "display_name", Routine: "ExecConstraints"}
	var fail error = pgErr
	e.auth.ensure = func(context.Context, uuid.UUID, string, string) (uuid.UUID, error) {
		return uuid.Nil, fmt.Errorf("db: run: %w", fail)
	}

	res := e.serve(bearerRequest(http.MethodGet, e.idp.BearerToken(idptest.NewSub(), "gray:read")))
	assert.Equal(t, http.StatusInternalServerError, res.rec.Code)
	res = e.serve(sessionRequest(http.MethodGet, e.tokenCookie(e.idp.SessionToken(idptest.NewSub()))))
	assert.Equal(t, http.StatusInternalServerError, res.rec.Code)
	rec := e.callback(t, e.login(nil), nil)
	e.assertRedirect(t, rec, "/?error=sign_in_failed")

	lines := buf.lines()
	var lookups []string
	for _, l := range lines {
		if strings.Contains(l, "could not map") {
			lookups = append(lookups, l)
		}
	}
	require.Len(t, lookups, 3, "a line for each path: %v", lines)
	for _, l := range lookups {
		for _, want := range []string{"sqlstate=23514", "constraint=users_display_name_length", "table=users",
			"schema=gray", "column=display_name", "routine=ExecConstraints"} {
			assert.Contains(t, l, want)
		}
	}
	all := strings.Join(lines, "\n")
	assert.NotContains(t, all, message, "a Postgres error's message reached the log")
	assert.NotContains(t, all, detail, "a Postgres error's detail reached the log")

	// Any other error is logged as it is: it is the server's, pgx's or the
	// network's, and quotes nothing of the request.
	buf.reset()
	fail = errors.New(marker(t, "dial"))
	e.serve(bearerRequest(http.MethodGet, e.idp.BearerToken(idptest.NewSub(), "gray:read")))
	assert.Contains(t, strings.Join(buf.lines(), "\n"), fail.Error())
}
