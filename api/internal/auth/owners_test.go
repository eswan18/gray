package auth

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/auth/idptest"
	"github.com/eswan18/gray/api/internal/httpx"
)

func assertNotInvited(t *testing.T, res result) {
	t.Helper()
	assert.False(t, res.called)
	assert.Equal(t, http.StatusForbidden, res.rec.Code)
	env := decodeEnvelope(t, res.rec)
	assert.Equal(t, httpx.CodeUnauthorized, env.Error.Code)
	assert.Equal(t, "This account has not been invited to Gray yet", env.Error.Message)
}

// setStanding gives sub's account a row of standing, as the owner, which
// bypasses row-level security: the seed of a test, never its subject.
func (e *testEnv) setStanding(sub, standing string) {
	e.t.Helper()
	reason := any(nil)
	if standing == StandingGranted {
		reason = GrantInvited
	}
	decided := any(nil)
	if standing != StandingPending {
		decided = time.Now()
	}
	_, err := e.tdb.Owner.Exec(context.Background(), `INSERT INTO gray.account_access
		(idp_user_id, standing, grant_reason, decided_at) VALUES ($1, $2, $3, $4)
		ON CONFLICT (idp_user_id) DO UPDATE SET standing = $2, grant_reason = $3, decided_at = $4`,
		sub, standing, reason, decided)
	require.NoError(e.t, err)
}

// accessRows counts sub's rows of gray.account_access, as the owner.
func (e *testEnv) accessRows(sub string) int {
	e.t.Helper()
	var n int
	require.NoError(e.t, e.tdb.Owner.QueryRow(context.Background(),
		`SELECT count(*) FROM gray.account_access WHERE idp_user_id = $1`, sub).Scan(&n))
	return n
}

func TestAnAccountWithoutAccessIsRefusedOnEveryPath(t *testing.T) {
	owner, stranger := idptest.NewSub(), idptest.NewSub()
	e := newEnv(t, withOwners(owner))

	assertNotInvited(t, e.serve(bearerRequest(http.MethodGet, e.idp.BearerToken(stranger, "gray:read"))))
	assertNotInvited(t, e.serve(sessionRequest(http.MethodGet, e.tokenCookie(e.idp.SessionToken(stranger)))))
	ctx := context.WithValue(context.Background(), mcpClaimsKey{}, MCPClaims{Sub: uuid.MustParse(stranger)})
	_, err := e.auth.MCPUser(ctx)
	var he *httpx.Error
	require.ErrorAs(t, err, &he)
	assert.Equal(t, http.StatusForbidden, he.Status)
	assert.Equal(t, msgNotInvited, he.Message)

	// Pending, declined and revoked accounts are refused alike.
	for _, standing := range []string{StandingPending, StandingDeclined, StandingRevoked} {
		someone := idptest.NewSub()
		e.setStanding(someone, standing)
		assertNotInvited(t, e.serve(sessionRequest(http.MethodGet, e.tokenCookie(e.idp.SessionToken(someone)))))
		_, found := e.userRow(someone)
		assert.False(t, found, standing)
	}

	_, found := e.userRow(stranger)
	assert.False(t, found, "a refused caller gets no user row")
	assert.Equal(t, 0, e.userCount())
}

func TestAnOwnerIsLetIn(t *testing.T) {
	a, b := idptest.NewSub(), idptest.NewSub()
	e := newEnv(t, withOwners(a, b))
	res := e.serve(bearerRequest(http.MethodGet, e.idp.BearerToken(a, "gray:read")))
	require.NotNil(t, res.caller)
	assert.Equal(t, uuid.MustParse(a), res.caller.Sub)
	res = e.serve(sessionRequest(http.MethodGet, e.tokenCookie(e.idp.SessionToken(b))))
	require.NotNil(t, res.caller)
	assert.Equal(t, uuid.MustParse(b), res.caller.Sub)
	assert.True(t, e.auth.IsOwner(uuid.MustParse(a)))
	assert.False(t, e.auth.IsOwner(uuid.New()))
}

// An owner is let in whatever the table says of them.
func TestAnOwnerIsLetInWhateverTheTableSays(t *testing.T) {
	owner := idptest.NewSub()
	e := newEnv(t, withOwners(owner))
	e.setStanding(owner, StandingRevoked)
	require.NotNil(t, e.serve(sessionRequest(http.MethodGet, e.tokenCookie(e.idp.SessionToken(owner)))).caller)
}

func TestOwnersCompareIDsNotSpellings(t *testing.T) {
	sub := idptest.NewSub()
	e := newEnv(t, withOwners(sub))
	upper := e.idp.BearerToken(toUpper(sub), "gray:read")
	res := e.serve(bearerRequest(http.MethodGet, upper))
	require.NotNil(t, res.caller)
	_, found := e.userRow(sub)
	assert.True(t, found, "the user is stored under the canonical id")
}

func TestNoOwnersLetsAnyoneIn(t *testing.T) {
	e := newEnv(t)
	for range 3 {
		res := e.serve(bearerRequest(http.MethodGet, e.idp.BearerToken(idptest.NewSub(), "gray:read")))
		require.NotNil(t, res.caller)
	}
	assert.Equal(t, 3, e.userCount())
	assert.False(t, e.auth.IsOwner(uuid.New()), "nobody is an owner")
}

func TestAnApprovedAccountIsLetInOnEveryPath(t *testing.T) {
	owner, friend := idptest.NewSub(), idptest.NewSub()
	e := newEnv(t, withOwners(owner))
	e.setStanding(friend, StandingGranted)

	res := e.serve(sessionRequest(http.MethodGet, e.tokenCookie(e.idp.SessionToken(friend))))
	require.NotNil(t, res.caller, res.why())
	assert.Equal(t, uuid.MustParse(friend), res.caller.Sub)
	require.NotNil(t, e.serve(bearerRequest(http.MethodGet, e.idp.BearerToken(friend, "gray:read"))).caller)
	ctx := context.WithValue(context.Background(), mcpClaimsKey{}, MCPClaims{Sub: uuid.MustParse(friend)})
	id, err := e.auth.MCPUser(ctx)
	require.NoError(t, err)
	assert.Equal(t, res.caller.UserID, id)
	_, found := e.userRow(friend)
	assert.True(t, found)
	assert.False(t, e.auth.IsOwner(uuid.MustParse(friend)), "an approved account is no owner")
}

// An owner's decision made through this server takes effect at its next
// request; one made through another server, or in the database, within
// accessCacheTTL.
func TestDecisionsTakeEffectPromptly(t *testing.T) {
	owner, friend := idptest.NewSub(), idptest.NewSub()
	e := newEnv(t, withOwners(owner))
	session := e.tokenCookie(e.idp.SessionToken(friend))
	friendID, ownerID := uuid.MustParse(friend), uuid.MustParse(owner)
	ctx := context.Background()

	// Asks, and is refused while pending; the refusal is remembered.
	_, made, err := e.auth.RequestAccess(ctx, Applicant{Sub: friendID, Username: "friend"}, "")
	require.NoError(t, err)
	require.NotNil(t, made)
	assertNotInvited(t, e.serve(sessionRequest(http.MethodGet, session)))
	id, cached := e.auth.users.get(friendID)
	require.True(t, cached)
	assert.Equal(t, uuid.Nil, id, "the refusal is cached")

	// Approved through this server: let in at once.
	rows, err := e.auth.ListAccess(ctx, ownerID)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	x, err := e.auth.DecideAccess(ctx, ownerID, rows[0].ID, DecisionApprove)
	require.NoError(t, err)
	assert.Equal(t, StandingGranted, x.Standing)
	require.NotNil(t, x.GrantReason)
	assert.Equal(t, GrantInvited, *x.GrantReason)
	require.NotNil(t, e.serve(sessionRequest(http.MethodGet, session)).caller)

	// Revoked through this server: refused at once, though the user was
	// cached.
	_, err = e.auth.DecideAccess(ctx, ownerID, rows[0].ID, DecisionRevoke)
	require.NoError(t, err)
	assertNotInvited(t, e.serve(sessionRequest(http.MethodGet, session)))

	// Approved again through another server: this one learns of it within
	// accessCacheTTL.
	other := e.another(e.cfg)
	_, err = other.DecideAccess(ctx, ownerID, rows[0].ID, DecisionApprove)
	require.NoError(t, err)
	assertNotInvited(t, e.serve(sessionRequest(http.MethodGet, session)))
	e.clock.Advance(accessCacheTTL)
	require.NotNil(t, e.serve(sessionRequest(http.MethodGet, session)).caller)

	// And revoked there: refused here within accessCacheTTL.
	_, err = other.DecideAccess(ctx, ownerID, rows[0].ID, DecisionRevoke)
	require.NoError(t, err)
	require.NotNil(t, e.serve(sessionRequest(http.MethodGet, session)).caller, "still cached")
	e.clock.Advance(accessCacheTTL)
	assertNotInvited(t, e.serve(sessionRequest(http.MethodGet, session)))
}

// A session without access is refreshed as any other: it stays signed in,
// to ask for access and to be let in once approved, and its requests that
// need a Gray user are refused.
func TestASessionWithoutAccessIsRefreshed(t *testing.T) {
	owner, stranger := idptest.NewSub(), idptest.NewSub()
	e := newEnv(t, withOwners(owner))

	g := e.expiring(stranger, 30*time.Second)
	res := e.serve(sessionRequest(http.MethodGet, e.tokenCookie(g.Access), e.refreshCookie(g.Refresh)))
	assertNotInvited(t, res)
	assert.Equal(t, 1, e.idp.RefreshCalls())
	assert.NotNil(t, res.cookie(cookieToken), "the new token is kept")
	_, found := e.userRow(stranger)
	assert.False(t, found)
}

// The applicant's operations: what an account without access may do.
func TestAskingForAccess(t *testing.T) {
	owner, stranger := idptest.NewSub(), idptest.NewSub()
	e := newEnv(t, withOwners(owner))
	ctx := context.Background()
	who := Applicant{Sub: uuid.MustParse(stranger), Username: "stranger"}

	standing, err := e.auth.OwnStanding(ctx, who.Sub)
	require.NoError(t, err)
	assert.Equal(t, StandingNone, standing)

	standing, made, err := e.auth.RequestAccess(ctx, who, "  It's me, from the climbing gym.  ")
	require.NoError(t, err)
	assert.Equal(t, StandingPending, standing)
	require.NotNil(t, made)
	assert.Equal(t, AccessRequest{Sub: who.Sub, Username: "stranger", Note: "It's me, from the climbing gym."}, *made)

	// Asking again changes nothing and makes no new request.
	standing, made, err = e.auth.RequestAccess(ctx, Applicant{Sub: who.Sub, Username: "renamed"}, "again")
	require.NoError(t, err)
	assert.Equal(t, StandingPending, standing)
	assert.Nil(t, made)
	assert.Equal(t, 1, e.accessRows(stranger))
	var username, note string
	require.NoError(t, e.tdb.Owner.QueryRow(ctx, `SELECT username, note FROM gray.account_access WHERE idp_user_id = $1`,
		stranger).Scan(&username, &note))
	assert.Equal(t, "stranger", username)
	assert.Equal(t, "It's me, from the climbing gym.", note)

	standing, err = e.auth.OwnStanding(ctx, who.Sub)
	require.NoError(t, err)
	assert.Equal(t, StandingPending, standing)

	// Declined, or revoked, it reads as declined and cannot ask again.
	for _, s := range []string{StandingDeclined, StandingRevoked} {
		e.setStanding(stranger, s)
		standing, err = e.auth.OwnStanding(ctx, who.Sub)
		require.NoError(t, err)
		assert.Equal(t, StandingDeclined, standing, s)
		standing, made, err = e.auth.RequestAccess(ctx, who, "please")
		require.NoError(t, err)
		assert.Equal(t, StandingDeclined, standing, s)
		assert.Nil(t, made, s)
	}
	assert.Equal(t, 1, e.accessRows(stranger))

	// No user row came of any of it.
	_, found := e.userRow(stranger)
	assert.False(t, found)

	// An owner may already use Gray, and asks nothing.
	standing, made, err = e.auth.RequestAccess(ctx, Applicant{Sub: uuid.MustParse(owner)}, "")
	require.NoError(t, err)
	assert.Equal(t, StandingGranted, standing)
	assert.Nil(t, made)
	assert.Equal(t, 0, e.accessRows(owner))
}

// Without owners anyone may use Gray, and nobody asks.
func TestAskingWithNoOwners(t *testing.T) {
	e := newEnv(t)
	sub := idptest.NewSub()
	standing, made, err := e.auth.RequestAccess(context.Background(), Applicant{Sub: uuid.MustParse(sub)}, "hi")
	require.NoError(t, err)
	assert.Equal(t, StandingGranted, standing)
	assert.Nil(t, made)
	assert.Equal(t, 0, e.accessRows(sub))
}

// A username the server would not store is stored as unknown, and a blank
// note as none.
func TestARequestStoresOnlyWhatItShould(t *testing.T) {
	e := newEnv(t, withOwners(idptest.NewSub()))
	sub := idptest.NewSub()
	_, made, err := e.auth.RequestAccess(context.Background(),
		Applicant{Sub: uuid.MustParse(sub), Username: "bad\nname"}, "   ")
	require.NoError(t, err)
	require.NotNil(t, made)
	assert.Equal(t, "", made.Username)
	assert.Equal(t, "", made.Note)
	var username, note *string
	require.NoError(t, e.tdb.Owner.QueryRow(context.Background(),
		`SELECT username, note FROM gray.account_access WHERE idp_user_id = $1`, sub).Scan(&username, &note))
	assert.Nil(t, username)
	assert.Nil(t, note)
}

// New requests are bounded in a day, in all; asking again is not one.
func TestNewRequestsAreBounded(t *testing.T) {
	e := newEnv(t, withOwners(idptest.NewSub()))
	ctx := context.Background()
	first := uuid.MustParse(idptest.NewSub())
	for i := range requestsPerDay {
		sub := first
		if i > 0 {
			sub = uuid.MustParse(idptest.NewSub())
		}
		_, made, err := e.auth.RequestAccess(ctx, Applicant{Sub: sub}, "")
		require.NoError(t, err)
		require.NotNil(t, made)
	}
	late := uuid.MustParse(idptest.NewSub())
	_, _, err := e.auth.RequestAccess(ctx, Applicant{Sub: late}, "")
	assert.Equal(t, errAccessBusy, err)
	assert.Equal(t, 0, e.accessRows(late.String()))
	// One that has a row still reads it.
	standing, _, err := e.auth.RequestAccess(ctx, Applicant{Sub: first}, "")
	require.NoError(t, err)
	assert.Equal(t, StandingPending, standing)
	// A day later there is room again.
	e.clock.Advance(24 * time.Hour)
	_, made, err := e.auth.RequestAccess(ctx, Applicant{Sub: late}, "")
	require.NoError(t, err)
	assert.NotNil(t, made)
}

func TestValidAccessNote(t *testing.T) {
	long := make([]rune, MaxAccessNoteChars)
	for i := range long {
		long[i] = 'é'
	}
	for note, want := range map[string]string{
		"":                         "",
		"Hello,\nit's me.\tThanks": "",
		string(long):               "",
		" " + string(long) + "\n":  "",
		string(long) + "x":         "must be at most 500 characters",
		"nul\x00":                  "must not contain control characters",
		"bell\x07":                 "must not contain control characters",
		"del\x7f":                  "must not contain control characters",
		"bad \xff":                 "must be valid UTF-8",
	} {
		assert.Equal(t, want, ValidAccessNote(note), "%q", note)
	}
}

// Only an owner lists or decides, and a decision moves a row only from the
// standings it may follow.
func TestOwnersDecide(t *testing.T) {
	owner, friend, other := idptest.NewSub(), idptest.NewSub(), idptest.NewSub()
	e := newEnv(t, withOwners(owner))
	ctx := context.Background()
	o := uuid.MustParse(owner)

	_, err := e.auth.ListAccess(ctx, uuid.MustParse(friend))
	assert.ErrorIs(t, err, errNotOwner)
	_, err = e.auth.DecideAccess(ctx, uuid.MustParse(friend), uuid.New(), DecisionApprove)
	assert.ErrorIs(t, err, errNotOwner)

	for _, sub := range []string{friend, other} {
		_, _, err := e.auth.RequestAccess(ctx, Applicant{Sub: uuid.MustParse(sub), Username: "u"}, "")
		require.NoError(t, err)
	}
	_, err = e.tdb.Owner.Exec(ctx, `UPDATE gray.account_access SET created_at = created_at - interval '1 hour'
		WHERE idp_user_id = $1`, friend)
	require.NoError(t, err)
	rows, err := e.auth.ListAccess(ctx, o)
	require.NoError(t, err)
	require.Len(t, rows, 2)
	assert.Equal(t, other, rows[0].Sub, "the newest first")
	id := rows[1].ID
	assert.Equal(t, StandingPending, rows[1].Standing)
	assert.Nil(t, rows[1].DecidedAt)

	_, err = e.auth.DecideAccess(ctx, o, id, DecisionRevoke)
	assert.Equal(t, errCannotDecide, err, "a pending account is not revoked")
	x, err := e.auth.DecideAccess(ctx, o, id, DecisionDecline)
	require.NoError(t, err)
	assert.Equal(t, StandingDeclined, x.Standing)
	assert.NotNil(t, x.DecidedAt)
	x, err = e.auth.DecideAccess(ctx, o, id, DecisionDecline)
	require.NoError(t, err, "a decision already made is the row as it is")
	assert.Equal(t, StandingDeclined, x.Standing)
	x, err = e.auth.DecideAccess(ctx, o, id, DecisionApprove)
	require.NoError(t, err, "a declined account may be approved later")
	assert.Equal(t, StandingGranted, x.Standing)
	_, err = e.auth.DecideAccess(ctx, o, id, DecisionDecline)
	assert.Equal(t, errCannotDecide, err, "an approved account is revoked, not declined")
	x, err = e.auth.DecideAccess(ctx, o, id, DecisionRevoke)
	require.NoError(t, err)
	assert.Equal(t, StandingRevoked, x.Standing)
	assert.Nil(t, x.GrantReason)

	_, err = e.auth.DecideAccess(ctx, o, uuid.New(), DecisionApprove)
	assert.Equal(t, errNoSuchAccess, err)
}
