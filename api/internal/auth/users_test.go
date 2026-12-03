package auth

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/auth/idptest"
	"github.com/eswan18/gray/api/internal/httpx"
)

func toUpper(s string) string { return strings.ToUpper(s) }

func bearerWithZone(token, zone string) *http.Request {
	req := bearerRequest(http.MethodGet, token)
	if zone != "" {
		req.Header.Set(headerTimezone, zone)
	}
	return req
}

func TestFirstBearerRequestCreatesTheUser(t *testing.T) {
	e := newEnv(t)
	sub := idptest.NewSub()
	jwt := e.idp.Token(idptest.TokenOptions{Sub: sub, Username: "alice", Aud: []string{idptest.DefaultResource},
		Scope: "gray:read"})
	res := e.serve(bearerWithZone(jwt, "America/Chicago"))
	require.NotNil(t, res.caller)
	u, found := e.userRow(sub)
	require.True(t, found)
	assert.Equal(t, u.id, res.caller.UserID)
	assert.Equal(t, "America/Chicago", u.timezone)
	require.NotNil(t, u.displayName)
	assert.Equal(t, "alice", *u.displayName)
}

func TestATimezoneTheDatabaseRefusesBecomesUTC(t *testing.T) {
	e := newEnv(t)
	for _, zone := range []string{
		"EST",          // a zone Postgres knows but the trigger refuses
		"EST5EDT",      // one Go accepts and the trigger refuses
		"Mars/Olympus", // the right shape, but no such zone
		"America/Chicago'; DROP TABLE gray.users; --", // the wrong shape
		strings.Repeat("A", 65),                       // too long
		"Europe/Lon don",                              // a space
		"",                                            // none sent
	} {
		sub := idptest.NewSub()
		res := e.serve(bearerWithZone(e.idp.BearerToken(sub, "gray:read"), zone))
		require.NotNil(t, res.caller, zone)
		u, found := e.userRow(sub)
		require.True(t, found)
		assert.Equal(t, "UTC", u.timezone, "%q", zone)
	}
}

func TestAReturningUsersTimezoneIsNotChanged(t *testing.T) {
	e := newEnv(t)
	sub := idptest.NewSub()
	require.NotNil(t, e.serve(bearerWithZone(e.idp.BearerToken(sub, "gray:read"), "Europe/Paris")).caller)

	// A second Auth has an empty cache, so the request reaches the database.
	other := New(e.cfg, e.pool, nil)
	other.nowFn = e.clock.Now
	e2 := *e
	e2.auth = other
	for _, zone := range []string{"Asia/Tokyo", "EST", ""} {
		res := e2.serve(bearerWithZone(e.idp.BearerToken(sub, "gray:read"), zone))
		require.NotNil(t, res.caller)
	}
	u, _ := e.userRow(sub)
	assert.Equal(t, "Europe/Paris", u.timezone)
	assert.Equal(t, 1, e.userCount())
}

func TestASessionForAnUnknownUserCreatesItInUTC(t *testing.T) {
	e := newEnv(t)
	sub := idptest.NewSub()
	res := e.serve(sessionRequest(http.MethodGet, e.tokenCookie(e.idp.SessionToken(sub))))
	require.NotNil(t, res.caller)
	u, found := e.userRow(sub)
	require.True(t, found)
	assert.Equal(t, "UTC", u.timezone)
	assert.Equal(t, u.id, res.caller.UserID)
	assert.False(t, res.caller.Bearer)
}

// The mapping is cached for a minute: within it, a request needs no
// database at all; after it, the database is asked again.
func TestTheUserMappingIsCached(t *testing.T) {
	tdbEnv := newEnv(t)
	sub := idptest.NewSub()
	token := tdbEnv.idp.BearerToken(sub, "gray:read")
	first := tdbEnv.serve(bearerRequest(http.MethodGet, token))
	require.NotNil(t, first.caller)

	// The same Auth, its pool now closed.
	tdbEnv.pool.Close()
	tdbEnv.clock.Advance(userCacheTTL - time.Second)
	res := tdbEnv.serve(bearerRequest(http.MethodGet, token))
	require.NotNil(t, res.caller)
	assert.Equal(t, first.caller.UserID, res.caller.UserID)

	tdbEnv.clock.Advance(time.Second)
	res = tdbEnv.serve(bearerRequest(http.MethodGet, token))
	assert.Equal(t, http.StatusInternalServerError, res.rec.Code)
	assert.Equal(t, httpx.CodeDatabase, decodeEnvelope(t, res.rec).Error.Code)
}

func TestUserCacheIsBounded(t *testing.T) {
	clock := newTestClock()
	c := newUserCache(clock.Now)
	for range userCacheMax + 50 {
		c.put(uuid.New(), uuid.New())
	}
	assert.LessOrEqual(t, c.len(), userCacheMax)

	// Expired entries go first.
	c = newUserCache(clock.Now)
	old := uuid.New()
	c.put(old, uuid.New())
	clock.Advance(userCacheTTL)
	_, ok := c.get(old)
	assert.False(t, ok, "an entry a minute old is not used")
	for range userCacheMax {
		c.put(uuid.New(), uuid.New())
	}
	assert.LessOrEqual(t, c.len(), userCacheMax)
}

func TestConcurrentFirstRequestsMakeOneUser(t *testing.T) {
	e := newEnv(t)
	sub := idptest.NewSub()
	var wg sync.WaitGroup
	ids := make([]uuid.UUID, 10)
	for i := range ids {
		// Separate Auths, so no cache hides the race in the database.
		a := New(e.cfg, e.pool, nil)
		a.nowFn = e.clock.Now
		wg.Go(func() {
			id, err := a.mapUser(context.Background(), uuid.MustParse(sub), "u", "UTC")
			assert.NoError(t, err)
			ids[i] = id
		})
	}
	wg.Wait()
	for _, id := range ids {
		assert.Equal(t, ids[0], id)
	}
	assert.Equal(t, 1, e.userCount())
}

func TestDisplayNameIsCleaned(t *testing.T) {
	e := newEnv(t)
	sub := idptest.NewSub()
	token := e.idp.Token(idptest.TokenOptions{Sub: sub, Aud: []string{idptest.DefaultResource}, Scope: "gray:read",
		Claims: map[string]any{"username": "al\x00ice\xff" + strings.Repeat("x", 300)}})
	res := e.serve(bearerRequest(http.MethodGet, token))
	require.NotNil(t, res.caller)
	u, _ := e.userRow(sub)
	require.NotNil(t, u.displayName)
	assert.True(t, strings.HasPrefix(*u.displayName, "alice"))
	assert.LessOrEqual(t, len([]rune(*u.displayName)), maxDisplayName)

	sub = idptest.NewSub()
	token = e.idp.Token(idptest.TokenOptions{Sub: sub, Aud: []string{idptest.DefaultResource}, Scope: "gray:read",
		Omit: []string{"username"}})
	require.NotNil(t, e.serve(bearerRequest(http.MethodGet, token)).caller)
	u, _ = e.userRow(sub)
	assert.Nil(t, u.displayName, "no username claim: no display name")
}

// A display name taken at sign-in is at most 100 characters, the most
// PATCH /me accepts, cut at a character boundary however many bytes each
// takes, so that what sign-in stores can always be sent back unchanged.
func TestDisplayNameIsCutToWhatMeAccepts(t *testing.T) {
	assert.Equal(t, 100, maxDisplayName)
	for _, c := range []struct{ in, want string }{
		{strings.Repeat("é", 150), strings.Repeat("é", 100)},
		{strings.Repeat("日本", 60), strings.Repeat("日本", 50)},
		{strings.Repeat("a", 99) + "😀😀", strings.Repeat("a", 99) + "😀"},
		{strings.Repeat("x", 100), strings.Repeat("x", 100)},
		{strings.Repeat("y", 99) + " z", strings.Repeat("y", 99)},
	} {
		got := cleanDisplayName(c.in)
		assert.Equal(t, c.want, got)
		assert.True(t, utf8.ValidString(got))
	}
}

// usernameToken is a bearer token for sub whose username claim is name.
func (e *testEnv) usernameToken(sub, name string) string {
	return e.idp.Token(idptest.TokenOptions{Sub: sub, Aud: []string{idptest.DefaultResource}, Scope: "gray:read",
		Claims: map[string]any{"username": name}})
}

// Sign-in stores identity's username, the access token's username claim,
// as the user's first request creates the user, without asking identity
// for anything more.
func TestSignInStoresTheUsername(t *testing.T) {
	e := newEnv(t)
	sub := idptest.NewSub()
	require.NotNil(t, e.serve(bearerRequest(http.MethodGet, e.usernameToken(sub, "alice_1"))).caller)
	u, found := e.userRow(sub)
	require.True(t, found)
	require.NotNil(t, u.username)
	assert.Equal(t, "alice_1", *u.username)
	assert.Zero(t, e.idp.UserinfoCalls())
}

// When identity's username changes, the first lookup of the user after
// the cache's minute, from a bearer token or a session, stores the new
// one; a lookup whose username has not changed writes nothing.
func TestALaterSignInUpdatesTheUsername(t *testing.T) {
	e := newEnv(t)
	sub := idptest.NewSub()
	require.NotNil(t, e.serve(bearerRequest(http.MethodGet, e.usernameToken(sub, "alice"))).caller)
	first, _ := e.userRow(sub)
	require.NotNil(t, first.username)

	// Within the minute the database is not asked.
	require.NotNil(t, e.serve(bearerRequest(http.MethodGet, e.usernameToken(sub, "alice_2"))).caller)
	u, _ := e.userRow(sub)
	assert.Equal(t, "alice", *u.username)

	// The same name again: no write.
	e.clock.Advance(userCacheTTL)
	require.NotNil(t, e.serve(bearerRequest(http.MethodGet, e.usernameToken(sub, "alice"))).caller)
	u, _ = e.userRow(sub)
	assert.Equal(t, first, u, "nothing written, updated_at included")

	// A new name, from a browser session.
	e.clock.Advance(userCacheTTL)
	session := e.idp.Token(idptest.TokenOptions{Sub: sub, Username: "alice_renamed"})
	require.NotNil(t, e.serve(sessionRequest(http.MethodGet, e.tokenCookie(session))).caller)
	u, _ = e.userRow(sub)
	require.NotNil(t, u.username)
	assert.Equal(t, "alice_renamed", *u.username)
	assert.Equal(t, first.displayName, u.displayName, "the display name is the user's, set once")
}

// A username sign-in cannot store as it is, because it is longer than 100
// characters, holds a control, format or other unprintable character, or
// is empty or blank, is not stored, changed or cut: the user's username is
// then unknown (NULL), even if an earlier one was stored. One of exactly
// 100 characters, of any width, is stored as it is.
func TestAnUnusableUsernameIsNotStored(t *testing.T) {
	e := newEnv(t)
	for _, name := range []string{
		strings.Repeat("a", 101),
		strings.Repeat("é", 101),
		"al\x00ice",
		"al\nice",
		"al\u007fice",
		"al\U0000202Eice", // right-to-left override, a format character
		"al\U0000200Bice", // zero-width space, a format character
		"al\U00002028ice", // line separator
		"",
		"   ",
	} {
		sub := idptest.NewSub()
		require.NotNil(t, e.serve(bearerRequest(http.MethodGet, e.usernameToken(sub, "alice"))).caller)
		e.clock.Advance(userCacheTTL)
		require.NotNil(t, e.serve(bearerRequest(http.MethodGet, e.usernameToken(sub, name))).caller, "%q", name)
		u, _ := e.userRow(sub)
		assert.Nil(t, u.username, "%q", name)
	}
	for _, name := range []string{strings.Repeat("a", 100), strings.Repeat("😀", 100), "Zoë O'Brien-Smith"} {
		sub := idptest.NewSub()
		require.NotNil(t, e.serve(bearerRequest(http.MethodGet, e.usernameToken(sub, name))).caller)
		u, _ := e.userRow(sub)
		require.NotNil(t, u.username, "%q", name)
		assert.Equal(t, name, *u.username)
	}

	// No username claim at all: unknown.
	sub := idptest.NewSub()
	token := e.idp.Token(idptest.TokenOptions{Sub: sub, Aud: []string{idptest.DefaultResource}, Scope: "gray:read",
		Omit: []string{"username"}})
	require.NotNil(t, e.serve(bearerRequest(http.MethodGet, token)).caller)
	u, _ := e.userRow(sub)
	assert.Nil(t, u.username)
}

func TestTimezoneShape(t *testing.T) {
	for zone, ok := range map[string]bool{
		"UTC": true, "America/Chicago": true, "America/Argentina/Buenos_Aires": true,
		"Etc/GMT+5": true, "Etc/GMT-14": true, "": false, "Europe/Lon don": false,
		"a'b": false, "x;y": false, strings.Repeat("a", 64): true, strings.Repeat("a", 65): false,
		"Zürich": false, "a\nb": false,
	} {
		assert.Equal(t, ok, timezoneShapeOK(zone), "%q", zone)
	}
}
