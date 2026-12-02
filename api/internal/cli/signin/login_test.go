package signin_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/auth/idptest"
	"github.com/eswan18/gray/api/internal/cli/fakeapi"
	"github.com/eswan18/gray/api/internal/cli/signin"
)

// loginOptions are the options of a Login against idp with b as the
// browser and l as the listener.
func loginOptions(t *testing.T, idp *idptest.IDP, b *browser, l *listenRecorder, prompt io.Writer) signin.LoginOptions {
	t.Helper()
	o := signin.LoginOptions{
		Identity: identityAt(t, idp.Issuer),
		Prompt:   prompt,
		Listen:   l.listen,
		HTTP:     fakeapi.LoopbackOnly(),
		Now:      func() time.Time { return testNow },
		Wait:     deadline, // a test that fails ends in 20 s, not 3 minutes
	}
	if b != nil {
		o.OpenBrowser = b.open
	}
	return o
}

// assertPageHeaders checks the headers every answer of the listener
// carries.
func assertPageHeaders(t *testing.T, p page) {
	t.Helper()
	assert.Equal(t, "no-store", p.header.Get("Cache-Control"))
	assert.Equal(t, "no-referrer", p.header.Get("Referrer-Policy"))
	assert.Contains(t, p.header.Get("Content-Security-Policy"), "default-src 'none'")
	assert.Equal(t, "nosniff", p.header.Get("X-Content-Type-Options"))
	assert.Equal(t, "DENY", p.header.Get("X-Frame-Options"))
}

// assertPlainPage checks that a result page loads nothing and runs nothing.
func assertPlainPage(t *testing.T, p page) {
	t.Helper()
	assertPageHeaders(t, p)
	assert.True(t, strings.HasPrefix(p.header.Get("Content-Type"), "text/html"), p.header.Get("Content-Type"))
	for _, s := range []string{"<script", "src=", "<link", "url(", "http:", "https:", "<form", "<img", "<iframe"} {
		assert.NotContains(t, strings.ToLower(p.body), s)
	}
}

func TestLoginEndToEnd(t *testing.T) {
	idp := newIDP(t)
	b := newBrowser()
	l := &listenRecorder{}
	prompt := &syncBuffer{}
	tokens, err := signin.Login(context.Background(), loginOptions(t, idp, b, l, prompt))
	require.NoError(t, err)
	port := l.port(t)

	// Only 127.0.0.1, at a port the system chooses.
	assert.Equal(t, "tcp", l.network)
	assert.Equal(t, "127.0.0.1:0", l.address)

	// The browser was sent to /start and nothing else.
	require.Len(t, b.opened, 1)
	assert.Equal(t, "http://127.0.0.1:"+port+"/start", <-b.opened)

	// The authorization request.
	require.Len(t, idp.AuthorizeRequests(), 1)
	q := idp.AuthorizeRequests()[0]
	assert.Equal(t, []string{"code"}, q["response_type"])
	assert.Equal(t, []string{cliClient}, q["client_id"])
	assert.Equal(t, []string{"http://127.0.0.1:" + port + "/callback"}, q["redirect_uri"])
	assert.Equal(t, []string{"S256"}, q["code_challenge_method"])
	assert.Equal(t, []string{testServer + "/api"}, q["resource"])
	assert.Equal(t, []string{"gray:read gray:write"}, q["scope"])
	require.Len(t, q["state"], 1)
	assert.Regexp(t, `^[A-Za-z0-9_-]{43,}$`, q["state"][0], "at least 256 bits of state")
	assert.Len(t, q, 8, "exactly the parameters of the plan")

	// The code exchange: a public client, with the verifier of the
	// challenge, and no secret.
	require.Len(t, idp.TokenRequests(), 1)
	form := idp.TokenRequests()[0]
	assert.NotContains(t, form, "client_secret")
	assert.Equal(t, []string{"authorization_code"}, form["grant_type"])
	assert.Equal(t, []string{cliClient}, form["client_id"])
	assert.Equal(t, []string{"http://127.0.0.1:" + port + "/callback"}, form["redirect_uri"])
	require.Len(t, form["code_verifier"], 1)
	assert.Regexp(t, `^[A-Za-z0-9_-]{43}$`, form["code_verifier"][0])
	assert.Equal(t, q.Get("code_challenge"), idptest.PKCEChallenge(form.Get("code_verifier")))
	assert.Len(t, form, 5)
	assert.Equal(t, 1, idp.CodeCalls())

	// What is returned, for the store.
	assert.NotEmpty(t, tokens.Access.Reveal())
	assert.NotEmpty(t, tokens.Refresh.Reveal())
	assert.Equal(t, testNow.Add(idptest.DefaultAccessTTL), tokens.ExpiresAt)
	assert.Equal(t, "gray:read gray:write", tokens.Scope)
	assert.Equal(t, cliClient, tokens.ClientID)
	assert.Equal(t, idp.URL()+"/oauth/token", tokens.TokenURL)

	// The browser's last page.
	p := b.last(t)
	require.NoError(t, p.err)
	assert.Equal(t, http.StatusOK, p.status)
	assert.Contains(t, p.body, "You can close this tab")
	assertPlainPage(t, p)

	// The listener is gone, so a second callback reaches nothing.
	assert.True(t, refusesConnections(port), "the listener is still open")

	// The person was told what is happening, and nothing secret.
	assert.Contains(t, prompt.String(), "Opening a browser to sign in")
	assert.Contains(t, prompt.String(), "http://127.0.0.1:"+port+"/start")
	assert.Empty(t, containsAny(prompt.String(), map[string]string{
		"state": q.Get("state"), "challenge": q.Get("code_challenge"), "verifier": form.Get("code_verifier"),
		"code": form.Get("code"), "access": tokens.Access.Reveal(), "refresh": tokens.Refresh.Reveal(),
	}))
}

// manualRun is a Login whose browser the test plays step by step: it takes
// /start's redirect without following it, signs in at the stub identity
// itself, and has the callback address that identity sent back.
type manualRun struct {
	run      *loginRun
	port     string
	authURL  string
	state    string
	callback string // identity's redirect back, with code, state and iss
	l        *listenRecorder
}

func startManual(t *testing.T, idp *idptest.IDP, mod ...func(*signin.LoginOptions)) *manualRun {
	t.Helper()
	b := &browser{opened: make(chan string, 1), done: make(chan struct{}, 1)}
	l := &listenRecorder{}
	o := loginOptions(t, idp, nil, l, io.Discard)
	o.OpenBrowser = func(u string) error { b.opened <- u; return nil }
	for _, m := range mod {
		m(&o)
	}
	m := &manualRun{run: startLogin(context.Background(), o), l: l}
	var start string
	select {
	case start = <-b.opened:
	case <-time.After(deadline):
		t.Fatal("the browser was never opened")
	}
	m.port = l.port(t)
	p := get(noFollow(), start)
	require.NoError(t, p.err)
	require.Equal(t, http.StatusFound, p.status)
	m.authURL = p.header.Get("Location")
	m.state = queryOf(t, m.authURL).Get("state")
	m.callback = idp.Authorize(t, m.authURL)
	return m
}

// callbackWith is the callback address with its query changed.
func (m *manualRun) callbackWith(t *testing.T, change func(q url.Values)) string {
	t.Helper()
	u, err := url.Parse(m.callback)
	require.NoError(t, err)
	q := u.Query()
	change(q)
	u.RawQuery = q.Encode()
	return u.String()
}

func TestLoginWrongState(t *testing.T) {
	idp := newIDP(t)
	m := startManual(t, idp)

	// A callback with a good code and iss but another state, or none, is
	// refused without detail and does not end the wait: it could be any
	// program on this machine.
	for _, change := range []func(url.Values){
		func(q url.Values) { q.Set("state", "wrong") },
		func(q url.Values) { q.Set("state", m.state+"x") },
		func(q url.Values) { q.Del("state") },
		func(q url.Values) { q.Add("state", m.state) }, // two states
	} {
		p := get(noFollow(), m.callbackWith(t, change))
		require.NoError(t, p.err)
		assert.Equal(t, http.StatusBadRequest, p.status)
		assert.NotContains(t, p.body, "state")
		assertPageHeaders(t, p)
		assert.True(t, m.run.running(), "a callback with the wrong state ended the sign-in")
	}
	assert.Equal(t, 0, idp.TokenCalls())

	// The real answer still completes the sign-in.
	p := get(noFollow(), m.callback)
	require.NoError(t, p.err)
	assert.Equal(t, http.StatusOK, p.status)
	_, err := m.run.wait(t)
	require.NoError(t, err)
	assert.Equal(t, 1, idp.CodeCalls())
}

func TestLoginWrongIssuer(t *testing.T) {
	cases := []struct {
		name string
		iss  func(issuer string) []string
		want error
	}{
		{"another identity", func(string) []string { return []string{"https://evil.test"} }, signin.ErrIssuerMismatch},
		{"a trailing slash", func(i string) []string { return []string{i + "/"} }, signin.ErrIssuerMismatch},
		{"another case", func(i string) []string { return []string{strings.ToUpper(i)} }, signin.ErrIssuerMismatch},
		{"twice, once right", func(i string) []string { return []string{i, "https://evil.test"} }, signin.ErrIssuerMismatch},
		{"empty", func(string) []string { return []string{""} }, signin.ErrIssuerMissing},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			idp := newIDP(t)
			m := startManual(t, idp)
			p := get(noFollow(), m.callbackWith(t, func(q url.Values) { q["iss"] = tt.iss(idp.Issuer) }))
			require.NoError(t, p.err)
			assert.Contains(t, p.body, "Sign-in failed")
			_, err := m.run.wait(t)
			require.ErrorIs(t, err, tt.want)
			assert.Equal(t, 0, idp.TokenCalls(), "the code was exchanged")
		})
	}
}

func TestLoginIssuerMissingIsRefused(t *testing.T) {
	t.Run("from the browser", func(t *testing.T) {
		idp := newIDP(t)
		idp.AuthorizationResponseIss = false
		b := newBrowser()
		_, err := signin.Login(context.Background(), loginOptions(t, idp, b, &listenRecorder{}, io.Discard))
		require.ErrorIs(t, err, signin.ErrIssuerMissing)
		assert.Equal(t, 0, idp.TokenCalls())
		p := b.last(t)
		assert.Contains(t, p.body, "Sign-in failed")
		assertPlainPage(t, p)
	})
	t.Run("pasted", func(t *testing.T) {
		idp := newIDP(t)
		paste, write := io.Pipe()
		defer func() { _ = write.Close() }()
		prompt := &syncBuffer{}
		o := loginOptions(t, idp, nil, &listenRecorder{}, prompt)
		o.Paste = paste
		run := startLogin(context.Background(), o)
		authURL := waitForAuthorizeURL(t, idp, prompt)
		back := idp.Authorize(t, authURL)
		u, err := url.Parse(back)
		require.NoError(t, err)
		q := u.Query()
		q.Del("iss")
		u.RawQuery = q.Encode()
		_, err = io.WriteString(write, u.String()+"\n")
		require.NoError(t, err)
		_, err = run.wait(t)
		require.ErrorIs(t, err, signin.ErrIssuerMissing)
		assert.Equal(t, 0, idp.TokenCalls())
	})
}

func TestLoginServesEachAddressOnce(t *testing.T) {
	idp := newIDP(t)
	m := startManual(t, idp)
	base := "http://127.0.0.1:" + m.port

	// /start has been used: a second time is 410, and gives away nothing.
	p := get(noFollow(), base+"/start")
	require.NoError(t, p.err)
	assert.Equal(t, http.StatusGone, p.status)
	assert.NotContains(t, p.body, m.state)
	assert.Empty(t, p.header.Get("Location"))
	assertPageHeaders(t, p)

	// Anything but /start and /callback, and anything but GET, is refused.
	for _, path := range []string{"/other", "/", "/callback/", "/start/x", "//callback"} {
		p = get(noFollow(), base+path+"?"+queryOf(t, m.callback).Encode())
		require.NoError(t, p.err, path)
		assert.Equal(t, http.StatusBadRequest, p.status, path)
	}
	resp, err := noFollow().PostForm(m.callback, url.Values{})
	require.NoError(t, err)
	_ = resp.Body.Close()
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)

	// A good callback under another Host, as a page on another site could
	// send through DNS rebinding, is refused and does not end the wait.
	for _, host := range []string{"evil.test:" + m.port, "localhost:" + m.port, "127.0.0.1", "127.0.0.1:1"} {
		p = get(noFollow(), m.callback, func(r *http.Request) { r.Host = host })
		require.NoError(t, p.err)
		assert.Equal(t, http.StatusBadRequest, p.status, host)
	}
	assert.True(t, m.run.running())
	assert.Equal(t, 0, idp.TokenCalls())

	// Two good callbacks at once: one sign-in, one code exchange; the other
	// is refused, or finds the listener gone.
	var wg sync.WaitGroup
	pages := make([]page, 2)
	for i := range pages {
		wg.Add(1)
		go func() {
			defer wg.Done()
			pages[i] = get(noFollow(), m.callback)
		}()
	}
	wg.Wait()
	_, err = m.run.wait(t)
	require.NoError(t, err)
	assert.Equal(t, 1, idp.CodeCalls())
	ok := 0
	for _, p := range pages {
		switch {
		case p.err == nil && p.status == http.StatusOK:
			ok++
		case p.err == nil:
			assert.Equal(t, http.StatusBadRequest, p.status)
		}
	}
	assert.Equal(t, 1, ok, "exactly one callback was accepted")

	// After success, the listener is closed.
	assert.Error(t, get(noFollow(), m.callback).err)
	assert.True(t, refusesConnections(m.port))
}

func TestLoginUserCancels(t *testing.T) {
	idp := newIDP(t)
	m := startManual(t, idp)
	u := "http://127.0.0.1:" + m.port + "/callback?" + url.Values{
		"error": {"access_denied"}, "state": {m.state}, "iss": {idp.Issuer},
	}.Encode()
	p := get(noFollow(), u)
	require.NoError(t, p.err)
	assert.Equal(t, http.StatusOK, p.status)
	assert.Contains(t, p.body, "Sign-in was cancelled")
	assertPlainPage(t, p)
	_, err := m.run.wait(t)
	require.ErrorIs(t, err, signin.ErrLoginCancelled)
	assert.Equal(t, 0, idp.TokenCalls())
}

func TestLoginCallbackWithAnError(t *testing.T) {
	idp := newIDP(t)
	m := startManual(t, idp)
	description := "<script>alert(1)</script>\x1b[31m‮" + strings.Repeat("é", 300)
	u := "http://127.0.0.1:" + m.port + "/callback?" + url.Values{
		"error": {"server_error\x07"}, "error_description": {description}, "state": {m.state}, "iss": {idp.Issuer},
	}.Encode()
	p := get(noFollow(), u)
	require.NoError(t, p.err)
	assert.Contains(t, p.body, "Sign-in failed")
	assertPlainPage(t, p)
	assert.NotContains(t, p.body, "alert", "the page shows nothing from the request")

	_, err := m.run.wait(t)
	var ae *signin.AuthorizationError
	require.ErrorAs(t, err, &ae)
	assert.LessOrEqual(t, utf8.RuneCountInString(ae.Description), 200)
	assert.True(t, strings.HasPrefix(ae.Description, "<script>alert(1)</script>"))
	assert.False(t, regexp.MustCompile(`[\x00-\x1f\x7f\x{202e}]`).MatchString(ae.Description), "%q", ae.Description)
	assert.False(t, regexp.MustCompile(`[\x00-\x1f\x7f]`).MatchString(ae.Code), "%q", ae.Code)
	assert.False(t, regexp.MustCompile(`[\x00-\x1f\x7f\x{202e}]`).MatchString(err.Error()))
	assert.Equal(t, 0, idp.TokenCalls())
}

func TestLoginInterrupted(t *testing.T) {
	idp := newIDP(t)
	l := &listenRecorder{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	o := loginOptions(t, idp, nil, l, io.Discard)
	o.OpenBrowser = func(string) error { cancel(); return nil } // Ctrl-C while the browser is open
	_, err := signin.Login(ctx, o)
	require.ErrorIs(t, err, context.Canceled)
	assert.True(t, refusesConnections(l.port(t)), "the listener is still open")
	assert.Equal(t, 0, idp.AuthorizeCalls())

	// A context cancelled before Login starts: nothing is listened on.
	l = &listenRecorder{}
	o.Listen = l.listen
	_, err = signin.Login(ctx, o)
	require.ErrorIs(t, err, context.Canceled)
	assert.Empty(t, l.listeners)
}

func TestLoginBrowserDoesNotOpen(t *testing.T) {
	idp := newIDP(t)
	l := &listenRecorder{}
	prompt := &syncBuffer{}
	o := loginOptions(t, idp, nil, l, prompt)
	o.OpenBrowser = func(string) error { return errors.New("no display\x1b[2J") }
	run := startLogin(context.Background(), o)
	waitFor(t, "the fallback line", func() bool { return strings.Contains(prompt.String(), "Could not open a browser") })
	start := "http://127.0.0.1:" + l.port(t) + "/start"
	assert.Contains(t, prompt.String(), start)
	assert.NotContains(t, prompt.String(), "\x1b")

	b := newBrowser()
	require.NoError(t, b.open(start))
	_, err := run.wait(t)
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, b.last(t).status)
}

func TestLoginPortInUse(t *testing.T) {
	idp := newIDP(t)
	opened := false
	o := loginOptions(t, idp, nil, &listenRecorder{}, io.Discard)
	o.OpenBrowser = func(string) error { opened = true; return nil }
	o.Listen = func(network, address string) (net.Listener, error) {
		return nil, &net.OpError{Op: "listen", Net: network, Err: errors.New("bind: address already in use")}
	}
	_, err := signin.Login(context.Background(), o)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "127.0.0.1")
	assert.Contains(t, err.Error(), "address already in use")
	assert.False(t, opened)

	// A listener that is not on 127.0.0.1 is closed and refused.
	var given net.Listener
	o.Listen = func(network, _ string) (net.Listener, error) {
		ln, err := net.Listen(network, "127.0.0.1:0")
		if err != nil {
			return nil, err
		}
		given = &addrListener{Listener: ln, addr: &net.TCPAddr{IP: net.IPv4zero, Port: ln.Addr().(*net.TCPAddr).Port}}
		return given, nil
	}
	_, err = signin.Login(context.Background(), o)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "0.0.0.0")
	assert.False(t, opened)
	_, err = given.Accept()
	assert.Error(t, err, "the refused listener was left open")
}

// addrListener is a listener that reports another address.
type addrListener struct {
	net.Listener
	addr net.Addr
}

func (l *addrListener) Addr() net.Addr { return l.addr }

// waitForAuthorizeURL waits for the --no-browser instructions and returns
// the authorization address they show.
func waitForAuthorizeURL(t *testing.T, idp *idptest.IDP, prompt *syncBuffer) string {
	t.Helper()
	re := regexp.MustCompile(regexp.QuoteMeta(idp.Issuer+"/oauth/authorize?") + `\S+`)
	waitFor(t, "the authorization address", func() bool { return re.MatchString(prompt.String()) })
	return re.FindString(prompt.String())
}

func TestLoginNoBrowserPaste(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		idp := newIDP(t)
		paste, write := io.Pipe()
		defer func() { _ = write.Close() }()
		prompt := &syncBuffer{}
		o := loginOptions(t, idp, nil, &listenRecorder{}, prompt)
		o.Paste = paste
		run := startLogin(context.Background(), o)
		authURL := waitForAuthorizeURL(t, idp, prompt)
		assert.Contains(t, prompt.String(), "paste it here")
		back := idp.Authorize(t, authURL)
		_, err := io.WriteString(write, "  "+back+"  \r\n")
		require.NoError(t, err)
		tokens, err := run.wait(t)
		require.NoError(t, err)
		assert.NotEmpty(t, tokens.Refresh.Reveal())
		assert.Equal(t, 1, idp.CodeCalls())
		// The verifier never left the process: the instructions hold the
		// challenge, as any authorization request must, and not the verifier.
		assert.NotContains(t, prompt.String(), idp.TokenRequests()[0].Get("code_verifier"))
	})

	bad := []struct {
		name   string
		change func(t *testing.T, back string) string
		want   string
	}{
		{"another port", func(t *testing.T, back string) string {
			u, err := url.Parse(back)
			require.NoError(t, err)
			u.Host = "127.0.0.1:1"
			return u.String()
		}, "port 1"},
		{"another path", func(t *testing.T, back string) string { return strings.Replace(back, "/callback", "/elsewhere", 1) },
			"/callback"},
		{"another host", func(t *testing.T, back string) string { return strings.Replace(back, "127.0.0.1", "localhost", 1) },
			"127.0.0.1"},
		{"https", func(t *testing.T, back string) string { return strings.Replace(back, "http:", "https:", 1) }, "127.0.0.1"},
		{"not a URL", func(t *testing.T, back string) string { return "code=" + queryOf(t, back).Get("code") }, "not an address"},
		{"another state", func(t *testing.T, back string) string {
			u, err := url.Parse(back)
			require.NoError(t, err)
			q := u.Query()
			q.Set("state", "x"+q.Get("state"))
			u.RawQuery = q.Encode()
			return u.String()
		}, signin.ErrStateMismatch.Error()},
		{"nothing", func(*testing.T, string) string { return "" }, "nothing was pasted"},
	}
	for _, tt := range bad {
		t.Run(tt.name, func(t *testing.T) {
			idp := newIDP(t)
			paste, write := io.Pipe()
			prompt := &syncBuffer{}
			o := loginOptions(t, idp, nil, &listenRecorder{}, prompt)
			o.Paste = paste
			run := startLogin(context.Background(), o)
			back := idp.Authorize(t, waitForAuthorizeURL(t, idp, prompt))
			text := tt.change(t, back)
			if text == "" {
				require.NoError(t, write.Close())
			} else {
				_, err := io.WriteString(write, text+"\n")
				require.NoError(t, err)
			}
			_, err := run.wait(t)
			_ = write.Close()
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.want)
			assert.NotContains(t, err.Error(), queryOf(t, back).Get("code"), "the error repeats the code")
			assert.Equal(t, 0, idp.TokenCalls())
		})
	}
}

func TestLoginTokenExchangeFails(t *testing.T) {
	idp := newIDP(t)
	idp.FailToken(http.StatusInternalServerError, "")
	b := newBrowser()
	tokens, err := signin.Login(context.Background(), loginOptions(t, idp, b, &listenRecorder{}, io.Discard))
	var te *signin.TokenEndpointError
	require.ErrorAs(t, err, &te)
	assert.Equal(t, http.StatusInternalServerError, te.Status)
	assert.Empty(t, tokens.Access.Reveal())
	assert.Contains(t, b.last(t).body, "Sign-in failed")
}

func TestLoginRefusesNarrowerScope(t *testing.T) {
	idp := newIDP(t)
	proxy := newIdentityProxy(t, idp)
	proxy.setToken(func(w http.ResponseWriter, _ *http.Request, forward func() page) {
		a := forward()
		var body map[string]any
		require.NoError(t, json.Unmarshal([]byte(a.body), &body))
		body["scope"] = "gray:read"
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(body)
	})
	b := newBrowser()
	tokens, err := signin.Login(context.Background(), loginOptions(t, idp, b, &listenRecorder{}, io.Discard))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "gray:write")
	assert.Empty(t, tokens.Access.Reveal())
	assert.Contains(t, b.last(t).body, "Sign-in failed")
}

// The listener's answers to anything it refuses say nothing about why.
func TestLoginRefusalsHaveNoDetail(t *testing.T) {
	idp := newIDP(t)
	m := startManual(t, idp)
	p := get(noFollow(), m.callbackWith(t, func(q url.Values) { q.Set("state", "wrong") }))
	require.NoError(t, p.err)
	assert.Equal(t, http.StatusBadRequest, p.status)
	assert.Equal(t, "Bad request\n", p.body)
	require.NoError(t, get(noFollow(), m.callback).err)
	_, err := m.run.wait(t)
	require.NoError(t, err)
}
