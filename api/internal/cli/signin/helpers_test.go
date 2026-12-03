package signin_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/auth/idptest"
	"github.com/eswan18/gray/api/internal/cli/fakeapi"
	"github.com/eswan18/gray/api/internal/cli/signin"
	"github.com/eswan18/gray/api/internal/cli/signin/signintest"
	"github.com/eswan18/gray/api/internal/cli/store"
	"github.com/eswan18/gray/api/wire"
)

// testServer is the Gray server every test signs in to: a loopback
// address with nothing listening, since signin never calls the server.
const testServer = "http://127.0.0.1:9"

const cliClient = "gray-cli"

// testNow is the clock of every Login and Session that does not need the
// real one.
var testNow = time.Date(2026, 12, 2, 9, 30, 0, 0, time.UTC)

// deadline bounds every wait in these tests; none is reached when they pass.
const deadline = 20 * time.Second

// newIDP is a stub identity as the command-line client meets it: its issuer
// is its own address, so that a browser can follow the redirect to it; the
// CLI's public client is registered; and the authorization response carries
// iss.
func newIDP(t *testing.T) *idptest.IDP {
	t.Helper()
	idp := idptest.New(t)
	idp.Issuer = idp.URL()
	idp.Resource = testServer + "/api"
	idp.AddPublicClient(cliClient)
	idp.AuthorizationResponseIss = true
	return idp
}

// identityAt is the Identity CheckPublicConfig makes of a server whose
// /config names publicURL.
func identityAt(t *testing.T, publicURL string) signin.Identity {
	t.Helper()
	id, err := signin.CheckPublicConfig(mustServer(t, testServer), wire.PublicConfig{
		Environment: "test", IDPPublicURL: publicURL, CLIClientID: ptr(cliClient), APIResourceURL: ptr(testServer + "/api"),
	})
	require.NoError(t, err)
	return id
}

// randomHex is n random bytes in hex, for values a test makes up at run
// time rather than writing down.
func randomHex(t testing.TB, n int) string {
	t.Helper()
	b := make([]byte, n)
	_, err := rand.Read(b)
	require.NoError(t, err)
	return hex.EncodeToString(b)
}

// syncBuffer is a bytes.Buffer safe for one writer and readers in other
// goroutines.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// waitFor polls cond until it holds, failing the test at the deadline.
func waitFor(t testing.TB, what string, cond func() bool) {
	t.Helper()
	end := time.Now().Add(deadline)
	for !cond() {
		if time.Now().After(end) {
			t.Fatalf("waited %s for %s", deadline, what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// noFollow is a loopback-only client that follows no redirect, as a test
// playing the browser step by step uses.
func noFollow() *http.Client {
	c := fakeapi.LoopbackOnly()
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return c
}

// page is one answer a browser received.
type page struct {
	status int
	header http.Header
	body   string
	err    error
}

func get(client *http.Client, u string, mod ...func(*http.Request)) page {
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return page{err: err}
	}
	for _, m := range mod {
		m(req)
	}
	resp, err := client.Do(req)
	if err != nil {
		return page{err: err}
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	return page{status: resp.StatusCode, header: resp.Header, body: string(body), err: err}
}

// browser is the fake browser: given an address it GETs it in the
// background, following every redirect, as a real one opened by gray would.
type browser struct {
	client *http.Client
	opened chan string
	mu     sync.Mutex
	pages  []page
	done   chan struct{}
}

func newBrowser() *browser {
	return &browser{client: fakeapi.LoopbackOnly(), opened: make(chan string, 8), done: make(chan struct{}, 8)}
}

// viaPage is an opener that reads the start page, as the browser would,
// and hands open the address the page sends the browser to.
func viaPage(t testing.TB, open func(address string) error) func(path string) error {
	return func(path string) error {
		address, err := signintest.PageAddress(path)
		if err != nil {
			t.Errorf("the start page: %v", err)
			return err
		}
		return open(address)
	}
}

// open is LoginOptions.OpenBrowser: it reads the start page at u, when u
// is one, and loads the address it sends the browser to; otherwise it
// loads u.
func (b *browser) open(u string) error {
	if strings.HasSuffix(u, ".html") {
		address, err := signintest.PageAddress(u)
		if err != nil {
			return err
		}
		u = address
	}
	b.opened <- u
	go func() {
		p := get(b.client, u)
		b.mu.Lock()
		b.pages = append(b.pages, p)
		b.mu.Unlock()
		b.done <- struct{}{}
	}()
	return nil
}

// last waits for the browser to finish loading and returns its last page.
func (b *browser) last(t testing.TB) page {
	t.Helper()
	select {
	case <-b.done:
	case <-time.After(deadline):
		t.Fatal("the browser never finished loading")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.pages[len(b.pages)-1]
}

// loginRun is a Login running in the background.
type loginRun struct {
	done   chan struct{}
	tokens store.Tokens
	err    error
}

func startLogin(ctx context.Context, o signin.LoginOptions) *loginRun {
	r := &loginRun{done: make(chan struct{})}
	go func() {
		defer close(r.done)
		r.tokens, r.err = signin.Login(ctx, o)
	}()
	return r
}

func (r *loginRun) wait(t testing.TB) (store.Tokens, error) {
	t.Helper()
	select {
	case <-r.done:
	case <-time.After(deadline):
		t.Fatal("Login never returned")
	}
	return r.tokens, r.err
}

func (r *loginRun) running() bool {
	select {
	case <-r.done:
		return false
	default:
		return true
	}
}

// listenRecorder is LoginOptions.Listen over net.Listen, remembering what
// it was asked for and the listener it gave.
type listenRecorder struct {
	mu        sync.Mutex
	network   string
	address   string
	listeners []net.Listener
}

func (l *listenRecorder) listen(network, address string) (net.Listener, error) {
	ln, err := net.Listen(network, address)
	l.mu.Lock()
	defer l.mu.Unlock()
	l.network, l.address = network, address
	if err == nil {
		l.listeners = append(l.listeners, ln)
	}
	return ln, err
}

// port is the port of the listener Login was given.
func (l *listenRecorder) port(t testing.TB) string {
	t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()
	require.Len(t, l.listeners, 1)
	_, port, err := net.SplitHostPort(l.listeners[0].Addr().String())
	require.NoError(t, err)
	return port
}

// refusesConnections reports whether nothing listens at 127.0.0.1:port.
func refusesConnections(port string) bool {
	c, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", port), time.Second)
	if err == nil {
		_ = c.Close()
		return false
	}
	return true
}

// identityProxy stands in front of a stub identity, at its own address,
// forwarding every request to it, so that a test can hold, change or drop
// the token endpoint's answers. Tests that use it make it identity's
// public address: idp.Issuer is set to its URL.
type identityProxy struct {
	URL string
	idp *idptest.IDP

	mu sync.Mutex
	// token, when set, answers POST /oauth/token in place of forwarding;
	// forward sends the request on to the stub and returns its answer.
	token func(w http.ResponseWriter, r *http.Request, forward func() page)
	calls int
}

func newIdentityProxy(t *testing.T, idp *idptest.IDP) *identityProxy {
	t.Helper()
	p := &identityProxy{idp: idp}
	srv := httptest.NewServer(http.HandlerFunc(p.serve))
	t.Cleanup(srv.Close)
	p.URL = srv.URL
	idp.Issuer = srv.URL
	return p
}

func (p *identityProxy) setToken(h func(w http.ResponseWriter, r *http.Request, forward func() page)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.token = h
}

// tokenCalls is how many token requests reached the proxy.
func (p *identityProxy) tokenCalls() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

func (p *identityProxy) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	forward := func() page {
		req, err := http.NewRequest(r.Method, p.idp.URL()+r.URL.RequestURI(), bytes.NewReader(body))
		if err != nil {
			return page{err: err}
		}
		req.Header = r.Header.Clone()
		resp, err := noFollow().Do(req)
		if err != nil {
			return page{err: err}
		}
		defer func() { _ = resp.Body.Close() }()
		b, err := io.ReadAll(resp.Body)
		return page{status: resp.StatusCode, header: resp.Header, body: string(b), err: err}
	}
	var hook func(http.ResponseWriter, *http.Request, func() page)
	if r.Method == http.MethodPost && r.URL.Path == "/oauth/token" {
		p.mu.Lock()
		p.calls++
		hook = p.token
		p.mu.Unlock()
		r.Body = io.NopCloser(bytes.NewReader(body))
		_ = r.ParseForm()
	}
	if hook != nil {
		hook(w, r, forward)
		return
	}
	relay(w, forward())
}

// relay writes a forwarded answer back as it came.
func relay(w http.ResponseWriter, a page) {
	if a.err != nil {
		http.Error(w, "proxy: "+a.err.Error(), http.StatusBadGateway)
		return
	}
	for k, vs := range a.header {
		for _, v := range vs {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(a.status)
	_, _ = io.WriteString(w, a.body)
}

// dropAnswer forwards the request, so identity acts on it, and then closes
// the connection without answering: the answer is lost.
func dropAnswer(w http.ResponseWriter, _ *http.Request, forward func() page) {
	forward()
	hj, ok := w.(http.Hijacker)
	if !ok {
		panic("the test server cannot hijack")
	}
	conn, _, err := hj.Hijack()
	if err == nil {
		_ = conn.Close()
	}
}

// gate holds token requests until released, then forwards them.
type gate struct {
	arrived chan struct{}
	release chan struct{}
}

func newGate() *gate { return &gate{arrived: make(chan struct{}, 16), release: make(chan struct{})} }

func (g *gate) hold(w http.ResponseWriter, r *http.Request, forward func() page) {
	g.arrived <- struct{}{}
	select {
	case <-g.release:
	case <-r.Context().Done():
	}
	relay(w, forward())
}

// waitArrival waits for a held request.
func (g *gate) waitArrival(t testing.TB) {
	t.Helper()
	select {
	case <-g.arrived:
	case <-time.After(deadline):
		t.Fatal("no token request arrived")
	}
}

// containsAny reports which of secrets s holds, by name.
func containsAny(s string, secrets map[string]string) []string {
	var found []string
	for name, v := range secrets {
		if v != "" && strings.Contains(s, v) {
			found = append(found, name)
		}
	}
	return found
}

// queryOf parses the query of an address.
func queryOf(t testing.TB, u string) url.Values {
	t.Helper()
	parsed, err := url.Parse(u)
	require.NoError(t, err)
	return parsed.Query()
}
