package auth

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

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
// can quote a value from the request (api/CLAUDE.md, "Logging"). Each path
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

// A request that ends while its user is looked up is not the server's
// failure: it is logged at debug level only, and, like every lookup
// failure, by the error's attributes, never a Postgres message or detail
// (the lookup's own error can arrive in the same moment); a request the
// client cancelled gets nothing, and one out of time TIMEOUT, as
// httpx.WriteError decides. Through the middleware, a request cancelled
// while the lookup runs is answered so too, and the lookup goes on.
func TestARequestThatEndsDuringItsLookupIsNoError(t *testing.T) {
	buf := debugLogs(t)
	e := newEnvNoDB(t)
	message, detail := marker(t, "message"), marker(t, "detail")
	pgErr := &pgconn.PgError{Severity: "ERROR", Code: "57014", Message: "canceling statement " + message,
		Detail: detail, Routine: "ProcessInterrupts"}
	for name, end := range map[string]func(context.Context) (context.Context, context.CancelFunc){
		"cancelled": context.WithCancel,
		"out of time": func(ctx context.Context) (context.Context, context.CancelFunc) {
			return context.WithDeadline(ctx, time.Now().Add(-time.Second))
		},
	} {
		t.Run(name, func(t *testing.T) {
			buf.reset()
			ctx, cancel := end(context.Background())
			cancel()
			req := httptest.NewRequest(http.MethodGet, testAppBase+"/api/v1/tasks", nil).WithContext(ctx)
			rec := httptest.NewRecorder()
			e.auth.userNotFound(rec, req, fmt.Errorf("auth: find or create the Gray user: %w", pgErr),
				"auth: could not map a session to a Gray user", uuid.New())
			if name == "cancelled" {
				assert.Empty(t, rec.Body.String(), "nothing is written to a client that went away")
			} else {
				assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
				assert.Equal(t, "TIMEOUT", decodeEnvelope(t, rec).Error.Code)
			}
			all := strings.Join(buf.lines(), "\n")
			assert.Contains(t, all, "level=DEBUG msg=\"auth: the request ended while its user was looked up\"")
			assert.Contains(t, all, "sqlstate=57014")
			assert.Contains(t, all, "routine=ProcessInterrupts")
			assert.NotContains(t, all, "level=ERROR")
			assert.NotContains(t, all, message, "a Postgres error's message reached the log")
			assert.NotContains(t, all, detail, "a Postgres error's detail reached the log")
		})
	}

	t.Run("through the middleware", func(t *testing.T) {
		buf.reset()
		release := make(chan struct{})
		started := make(chan struct{}, 1)
		e.auth.ensure = func(context.Context, uuid.UUID, string, string) (uuid.UUID, error) {
			started <- struct{}{}
			<-release
			return uuid.New(), nil
		}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan result, 1)
		token := e.idp.BearerToken(idptest.NewSub(), "gray:read")
		go func() { done <- e.serve(bearerRequest(http.MethodGet, token).WithContext(ctx)) }()
		<-started
		cancel()
		res := <-done
		close(release)
		assert.False(t, res.called)
		assert.Empty(t, res.rec.Body.String())
		all := strings.Join(buf.lines(), "\n")
		assert.Contains(t, all, "auth: the request ended while its user was looked up")
		assert.NotContains(t, all, "level=ERROR")
	})
}
