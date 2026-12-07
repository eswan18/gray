package signin_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/signin"
	"github.com/eswan18/gray/api/internal/testlog"
)

// The sign-in address, /start, hands out the sign-in's state and PKCE
// challenge (in its redirect) to whoever asks for it first. Another user of
// the machine who gets it can sign in at identity as themselves, deliver
// that callback, and so sign the victim's gray in to the attacker's
// account: PKCE does not stop it, since the attacker's code is issued
// against the leaked challenge and the victim's verifier redeems it. So:
//
//   - /start is served only where a browser was opened on this machine, at
//     an address with a random path the opener alone is given;
//   - it is served once, and a second request for it ends the sign-in;
//   - with no browser opened (--no-browser, or an opener that failed),
//     there is no /start, and the authorization address is shown on the
//     person's own terminal.

var startPath = regexp.MustCompile(`^http://127\.0\.0\.1:\d+/start/[A-Za-z0-9_-]{43}$`)

func TestTheSignInAddressIsUnguessable(t *testing.T) {
	idp := newIDP(t)
	opened := make(chan string, 1)
	o := loginOptions(t, idp, nil, &listenRecorder{}, io.Discard)
	o.OpenBrowser = viaPage(t, func(u string) error { opened <- u; return nil })
	run := startLogin(context.Background(), o)
	var start string
	select {
	case start = <-opened:
	case <-time.After(deadline):
		t.Fatal("the browser was never opened")
	}
	require.Regexp(t, startPath, start, "a random path of at least 256 bits")
	base := start[:strings.Index(start, "/start/")]

	// A stranger who does not know the path learns nothing, and the
	// sign-in goes on.
	for _, guess := range []string{"/start", "/start/", "/start/" + randomHex(t, 32), start[len(base):] + "x",
		strings.ToUpper(start[len(base):])} {
		p := get(noFollow(), base+guess)
		require.NoError(t, p.err, guess)
		assert.Equal(t, http.StatusBadRequest, p.status, guess)
		assert.Empty(t, p.header.Get("Location"), guess)
	}
	assert.True(t, run.running())
	assert.Zero(t, idp.AuthorizeCalls())

	// The browser that was given it signs in.
	b := newBrowser()
	require.NoError(t, b.open(start))
	_, err := run.wait(t)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, b.last(t).status)

	// Each sign-in has an address of its own, unrelated to its state.
	other := startLogin(context.Background(), o)
	var second string
	select {
	case second = <-opened:
	case <-time.After(deadline):
		t.Fatal("the browser was never opened")
	}
	b = newBrowser()
	require.NoError(t, b.open(second))
	_, err = other.wait(t)
	require.NoError(t, err)
	path := func(u string) string { return u[strings.Index(u, "/start/")+len("/start/"):] }
	assert.NotEqual(t, path(start), path(second))
	for _, q := range idp.AuthorizeRequests() {
		assert.NotEqual(t, path(start), q.Get("state"))
		assert.NotEqual(t, path(second), q.Get("state"))
	}
}

func TestAStrangerAtTheSignInAddressFirstEndsTheSignIn(t *testing.T) {
	// A stranger who has seen the address (as `ps` can show another
	// user's arguments) asks for it before the browser: it gets the
	// redirect, but the browser's request, the second, ends the sign-in, so
	// the stranger's callback reaches nothing.
	idp := newIDP(t)
	opened := make(chan string, 1)
	o := loginOptions(t, idp, nil, &listenRecorder{}, io.Discard)
	o.OpenBrowser = viaPage(t, func(u string) error { opened <- u; return nil })
	run := startLogin(context.Background(), o)
	start := <-opened

	stranger := get(noFollow(), start)
	require.NoError(t, stranger.err)
	require.Equal(t, http.StatusFound, stranger.status)
	idp.SignInAs("stranger-sub", "stranger")
	strangersCallback := idp.Authorize(t, stranger.header.Get("Location"))

	browser := get(noFollow(), start)
	require.NoError(t, browser.err)
	assert.Equal(t, http.StatusGone, browser.status)
	assert.Empty(t, browser.header.Get("Location"))
	_, err := run.wait(t)
	require.ErrorIs(t, err, signin.ErrSignInAddressTaken)
	assert.Contains(t, err.Error(), "something else on this machine asked for the sign-in address")

	p := get(noFollow(), strangersCallback)
	assert.Error(t, p.err, "the listener is closed")
	assert.Zero(t, idp.TokenCalls(), "the stranger's code was never exchanged")
}

func TestASecondRequestForTheSignInAddressEndsTheSignIn(t *testing.T) {
	// The browser first, then something else: the sign-in ends too, since
	// what asked second may be about to send its own callback.
	idp := newIDP(t)
	m := startManual(t, idp)
	p := get(noFollow(), m.start)
	require.NoError(t, p.err)
	assert.Equal(t, http.StatusGone, p.status)
	assert.Contains(t, p.body, "cancelled for safety")
	assert.NotContains(t, p.body, m.state)
	assert.Empty(t, p.header.Get("Location"))
	assertPageHeaders(t, p)
	_, err := m.run.wait(t)
	require.ErrorIs(t, err, signin.ErrSignInAddressTaken)
	assert.Error(t, get(noFollow(), m.callback).err, "the listener is closed")
	assert.Zero(t, idp.TokenCalls())
}

func TestNoBrowserServesNoSignInAddress(t *testing.T) {
	// --no-browser: nothing on this machine is meant to ask for /start, so
	// there is none; the authorization address is on the terminal.
	idp := newIDP(t)
	paste, write := io.Pipe()
	defer func() { _ = write.Close() }()
	prompt := &testlog.Buffer{}
	l := &listenRecorder{}
	o := loginOptions(t, idp, nil, l, prompt)
	o.Paste = paste
	run := startLogin(context.Background(), o)
	authURL := waitForAuthorizeURL(t, idp, prompt)
	base := "http://127.0.0.1:" + l.port(t)
	for _, path := range []string{"/start", "/start/", "/start/" + randomHex(t, 32)} {
		p := get(noFollow(), base+path)
		require.NoError(t, p.err)
		assert.Equal(t, http.StatusBadRequest, p.status, path)
		assert.Empty(t, p.header.Get("Location"), path)
		assert.NotContains(t, p.body, queryOf(t, authURL).Get("state"), path)
	}
	assert.True(t, run.running(), "a refused request does not end the wait")
	assert.NotContains(t, prompt.String(), "/start")

	back := idp.Authorize(t, authURL)
	_, err := io.WriteString(write, back+"\n")
	require.NoError(t, err)
	_, err = run.wait(t)
	require.NoError(t, err)
}

func TestABrowserThatDoesNotOpen(t *testing.T) {
	// The opener fails (as with no display over SSH): there is no /start,
	// and the terminal shows the authorization address, and says how to
	// sign in from another machine. The address can be opened on this
	// machine, whose browser reaches the listener, or the address it ends
	// at pasted.
	for _, how := range []string{"the browser reaches the listener", "the address is pasted"} {
		t.Run(how, func(t *testing.T) {
			idp := newIDP(t)
			l := &listenRecorder{}
			prompt := &testlog.Buffer{}
			paste, write := io.Pipe()
			defer func() { _ = write.Close() }()
			o := loginOptions(t, idp, nil, l, prompt)
			o.Paste = paste
			given := make(chan string, 1)
			o.OpenBrowser = viaPage(t, func(u string) error { given <- u; return errors.New("no display\x1b[2J") })
			run := startLogin(context.Background(), o)
			authURL := waitForAuthorizeURL(t, idp, prompt)
			assert.Contains(t, prompt.String(), "Could not open a browser (no display")
			assert.Contains(t, prompt.String(), "gray login --no-browser")
			assert.NotContains(t, prompt.String(), "\x1b")
			assert.NotContains(t, prompt.String(), "/start")

			// Not even the address the opener was given is served.
			start := <-given
			require.Regexp(t, startPath, start)
			for _, u := range []string{start, "http://127.0.0.1:" + l.port(t) + "/start"} {
				p := get(noFollow(), u)
				require.NoError(t, p.err)
				assert.Equal(t, http.StatusBadRequest, p.status, u)
				assert.Empty(t, p.header.Get("Location"))
			}
			assert.True(t, run.running())

			back := idp.Authorize(t, authURL)
			if how == "the address is pasted" {
				_, err := io.WriteString(write, back+"\n")
				require.NoError(t, err)
			} else {
				p := get(noFollow(), back)
				require.NoError(t, p.err)
				assert.Equal(t, http.StatusOK, p.status)
			}
			_, err := run.wait(t)
			require.NoError(t, err)
			assert.Equal(t, 1, idp.CodeCalls())
		})
	}
}

func TestTheSignInAddressTakenBeforeTheBrowserFailed(t *testing.T) {
	// Something asked for /start before the opener reported that no
	// browser opened: that was not a browser of this sign-in, so it has the
	// state, and the sign-in ends.
	idp := newIDP(t)
	o := loginOptions(t, idp, nil, &listenRecorder{}, io.Discard)
	o.OpenBrowser = viaPage(t, func(u string) error {
		p := get(noFollow(), u)
		if p.err != nil || p.status != http.StatusFound {
			t.Errorf("the stranger did not get the redirect: %v %d", p.err, p.status)
		}
		return errors.New("no browser here")
	})
	_, err := signin.Login(context.Background(), o)
	require.ErrorIs(t, err, signin.ErrSignInAddressTaken)
	assert.Zero(t, idp.TokenCalls())
}

func TestAnErrorCallbackShowsNoSecret(t *testing.T) {
	// identity's error description is text gray shows: whatever it quotes of
	// this sign-in (the code, the state, the challenge) is redacted.
	idp := newIDP(t)
	m := startManual(t, idp)
	code := queryOf(t, m.callback).Get("code")
	challenge := queryOf(t, m.authURL).Get("code_challenge")
	u := m.callbackWith(t, func(q url.Values) {
		q.Set("error", "server_error")
		q.Set("error_description", "code "+code+" state "+m.state+" challenge "+challenge)
	})
	p := get(noFollow(), u)
	require.NoError(t, p.err)
	_, err := m.run.wait(t)
	var ae *signin.AuthorizationError
	require.ErrorAs(t, err, &ae)
	for name, secret := range map[string]string{"code": code, "state": m.state, "challenge": challenge} {
		assert.False(t, holdsPartOf(err.Error(), secret), "the error holds the %s: %s", name, err)
	}
	assert.Contains(t, ae.Description, "code [redacted] state [redacted] challenge [redacted]")
}
