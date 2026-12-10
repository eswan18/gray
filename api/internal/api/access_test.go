package api_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/api"
	"github.com/eswan18/gray/api/internal/report"
	"github.com/eswan18/gray/api/internal/report/reporttest"
	"github.com/eswan18/gray/api/internal/webwire"
	"github.com/eswan18/gray/api/wire"
)

const (
	mine    = "/api/internal/access/mine"
	allOfIt = "/api/internal/access"
)

func decision(id, what string) (string, map[string]string) {
	return "/api/internal/access/" + id + "/decision", map[string]string{"decision": what}
}

// users counts gray.users, as the database's owner.
func (e *env) users(t *testing.T) int {
	t.Helper()
	var n int
	require.NoError(t, e.tdb.Owner.QueryRow(context.Background(), `SELECT count(*) FROM gray.users`).Scan(&n))
	return n
}

func standing(t *testing.T, c *client) string {
	t.Helper()
	return exactly[webwire.OwnAccess](t, c.do(http.MethodGet, mine, nil)).Standing
}

// What an account without access may do: ask, once, and read its own
// standing. Nothing else: no Gray user, no other account's request, no
// owner's route.
func TestAnAccountWithoutAccess(t *testing.T) {
	e, owner := newOwnedEnv(t)
	stranger, other := e.namedSession("stranger"), e.sessionClient()

	stranger.do(http.MethodGet, path("me"), nil).
		requireError(t, http.StatusForbidden, "UNAUTHORIZED", "This account has not been invited to Gray yet")
	stranger.do(http.MethodGet, path("tasks"), nil).requireError(t, http.StatusForbidden, "UNAUTHORIZED")
	stranger.do(http.MethodPost, path("feedback"), feedbackBody("bug", "x")).
		requireError(t, http.StatusForbidden, "UNAUTHORIZED")
	assert.Equal(t, "none", standing(t, stranger))

	assert.Equal(t, "pending", exactly[webwire.OwnAccess](t,
		stranger.do(http.MethodPost, mine, map[string]string{"note": "hi"})).Standing)
	assert.Equal(t, "none", standing(t, other), "another account's request is not this one's")

	// The owners' routes, whatever the request names.
	stranger.do(http.MethodGet, allOfIt, nil).requireError(t, http.StatusForbidden, "UNAUTHORIZED")
	all := listOf[webwire.AccountAccess](t, owner.do(http.MethodGet, allOfIt, nil))
	require.Len(t, all, 1)
	for _, what := range []string{"approve", "decline", "revoke"} {
		target, body := decision(all[0].ID.String(), what)
		stranger.do(http.MethodPost, target, body).requireError(t, http.StatusForbidden, "UNAUTHORIZED")
	}
	assert.Equal(t, "pending", standing(t, stranger))
	stranger.do(http.MethodGet, path("me"), nil).requireError(t, http.StatusForbidden, "UNAUTHORIZED")
	assert.Equal(t, 1, e.users(t), "the owner's alone: an account without access got a Gray user")
}

// An approved account uses Gray, and is no owner: it cannot list or decide
// anyone's access, its own included.
func TestAnApprovedAccountIsNoOwner(t *testing.T) {
	e, owner := newOwnedEnv(t)
	friend, asker := e.sessionClient(), e.sessionClient()
	friend.do(http.MethodPost, mine, `{}`)
	asker.do(http.MethodPost, mine, `{}`)
	all := listOf[webwire.AccountAccess](t, owner.do(http.MethodGet, allOfIt, nil))
	require.Len(t, all, 2)
	ids := map[string]string{}
	for _, a := range all {
		ids[a.Sub] = a.ID.String()
	}
	target, body := decision(ids[friend.sub], "approve")
	exactly[webwire.AccountAccess](t, owner.do(http.MethodPost, target, body))

	me := exactly[wire.User](t, friend.do(http.MethodGet, path("me"), nil))
	assert.False(t, me.Owner)
	assert.True(t, exactly[wire.User](t, owner.do(http.MethodGet, path("me"), nil)).Owner)
	assert.Equal(t, "granted", standing(t, friend))

	friend.do(http.MethodGet, allOfIt, nil).requireError(t, http.StatusForbidden, "UNAUTHORIZED")
	for _, sub := range []string{friend.sub, asker.sub} {
		for _, what := range []string{"approve", "decline", "revoke"} {
			target, body := decision(ids[sub], what)
			friend.do(http.MethodPost, target, body).requireError(t, http.StatusForbidden, "UNAUTHORIZED")
		}
	}
	// Nor as a bearer caller, nor the owner as one: the owners' page is a
	// browser's alone.
	for _, c := range []*client{friend.as(bearer, "gray:read gray:write"), owner.as(bearer, "gray:read gray:write")} {
		c.do(http.MethodGet, allOfIt, nil).requireError(t, http.StatusForbidden, "UNAUTHORIZED")
		target, body := decision(ids[asker.sub], "approve")
		c.do(http.MethodPost, target, body).requireError(t, http.StatusForbidden, "UNAUTHORIZED")
		c.do(http.MethodGet, mine, nil).requireError(t, http.StatusUnauthorized, "UNAUTHORIZED")
		c.do(http.MethodPost, mine, `{}`).requireError(t, http.StatusUnauthorized, "UNAUTHORIZED")
	}
	assert.Equal(t, "pending", standing(t, asker))
}

// An owner's decisions take effect at the account's next request, and a
// declined account cannot ask again, though an owner may approve it later.
func TestOwnersDecide(t *testing.T) {
	e, owner := newOwnedEnv(t)
	asker := e.sessionClient()
	asker.do(http.MethodPost, mine, `{}`)
	asker.do(http.MethodGet, path("me"), nil).requireError(t, http.StatusForbidden, "UNAUTHORIZED")
	id := listOf[webwire.AccountAccess](t, owner.do(http.MethodGet, allOfIt, nil))[0].ID.String()
	decide := func(what string) *response {
		target, body := decision(id, what)
		return owner.do(http.MethodPost, target, body)
	}

	decide("revoke").requireError(t, http.StatusConflict, "CONFLICT")
	assert.Equal(t, "declined", exactly[webwire.AccountAccess](t, decide("decline")).Standing)
	assert.Equal(t, "declined", standing(t, asker))
	assert.Equal(t, "declined", exactly[webwire.OwnAccess](t, asker.do(http.MethodPost, mine, `{}`)).Standing,
		"a declined account cannot ask again")
	asker.do(http.MethodGet, path("me"), nil).requireError(t, http.StatusForbidden, "UNAUTHORIZED")

	assert.Equal(t, "granted", exactly[webwire.AccountAccess](t, decide("approve")).Standing)
	assert.Equal(t, http.StatusOK, asker.do(http.MethodGet, path("me"), nil).Code)
	assert.Equal(t, "revoked", exactly[webwire.AccountAccess](t, decide("revoke")).Standing)
	asker.do(http.MethodGet, path("me"), nil).requireError(t, http.StatusForbidden, "UNAUTHORIZED")
	assert.Equal(t, "declined", standing(t, asker), "a revoked account is told it was declined")

	env := decide("ignore").requireError(t, http.StatusBadRequest, "VALIDATION_ERROR")
	assert.Equal(t, map[string][]string{"decision": {`must be "approve", "decline" or "revoke"`}}, env.Error.Fields)
	target, body := decision("4b9c1f6e-2d3a-4e5f-8a7b-9c0d1e2f3a4b", "approve")
	owner.do(http.MethodPost, target, body).requireError(t, http.StatusNotFound, "NOT_FOUND")
}

func TestARequestsNote(t *testing.T) {
	e, owner := newOwnedEnv(t)
	asker := e.sessionClient()
	env := asker.do(http.MethodPost, mine, map[string]string{"note": strings.Repeat("x", 501)}).
		requireError(t, http.StatusBadRequest, "VALIDATION_ERROR", "The request is not valid.")
	assert.Equal(t, map[string][]string{"note": {"must be at most 500 characters"}}, env.Error.Fields)
	asker.do(http.MethodPost, mine, map[string]string{"note": "bell\a"}).
		requireError(t, http.StatusBadRequest, "VALIDATION_ERROR")
	assert.Equal(t, "none", standing(t, asker))
	assert.Empty(t, listOf[webwire.AccountAccess](t, owner.do(http.MethodGet, allOfIt, nil)))
}

// A new request is the owners' notice, carrying its username, note and sub;
// asking again is not, nor is an owner's or an approved account's asking.
func TestANewRequestTellsTheOwners(t *testing.T) {
	in := reporttest.New(t)
	dsn, err := report.ParseDSN(in.DSN())
	require.NoError(t, err)
	r := report.New(report.Options{DSN: dsn, Version: "apitest", Environment: "test", AppBaseURL: appBase})
	e, owner := newOwnedEnv(t, api.Reports(r))
	asker := e.namedSession("asker")
	asker.do(http.MethodPost, mine, map[string]string{"note": "It's me."})
	asker.do(http.MethodPost, mine, map[string]string{"note": "It's me again."})
	owner.do(http.MethodPost, mine, `{}`)
	r.Close(context.Background())

	got := in.Envelopes()
	require.Len(t, got, 1)
	assert.Equal(t, "feedback", got[0].Items[0].Type())
	ev := got[0].Items[0].JSON(t)
	assert.Equal(t, map[string]any{"feedback": map[string]any{
		"message": "Request for access to Gray from asker (identity user id " + asker.sub + ").\n\nIt's me.",
		"name":    "asker"}}, ev["contexts"])
	assert.Equal(t, map[string]any{"id": asker.sub, "username": "asker"}, ev["user"])
	assert.Equal(t, map[string]any{"kind": "access_request"}, ev["tags"])
}

// With reporting off a request still stands.
func TestARequestStandsWithReportsOff(t *testing.T) {
	e, owner := newOwnedEnv(t)
	assert.Equal(t, "pending", exactly[webwire.OwnAccess](t, e.sessionClient().do(http.MethodPost, mine, `{}`)).Standing)
	assert.Len(t, listOf[webwire.AccountAccess](t, owner.do(http.MethodGet, allOfIt, nil)), 1)
}
