package cli

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/auth/idptest"
	"github.com/eswan18/gray/api/internal/cli/fakeapi"
	"github.com/eswan18/gray/api/internal/cli/prefs"
	"github.com/eswan18/gray/api/internal/cli/signin/signintest"
	"github.com/eswan18/gray/api/internal/cli/store"
	"github.com/eswan18/gray/api/wire"
)

// cliClient is the command-line client's id at the stub identity.
const cliClient = "gray-cli"

// signInEnv is a test Env pointed at a fake API (GRAY_SERVER) whose /config
// names a stub identity, with a browser that follows the sign-in through it,
// and a terminal on stdin and stderr, as gray login needs. Nothing is
// signed in until a test signs in.
type signInEnv struct {
	*testEnv
	fake    *fakeapi.Server
	idp     *idptest.IDP
	ident   *identityRecorder
	browser *testBrowser
}

func newSignInEnv(t *testing.T) *signInEnv {
	t.Helper()
	e := newTestEnv(t)
	fake := fakeapi.New(t)
	idp := idptest.New(t)
	idp.Resource = fake.URL + "/api"
	idp.AddPublicClient(cliClient)
	idp.AuthorizationResponseIss = true
	ident := newIdentityRecorder(t, idp)
	b := newTestBrowser(t)
	e.vars["GRAY_SERVER"] = fake.URL
	e.env.OpenBrowser = b.open
	e.env.StdinTerminal, e.env.StderrTerminal = true, true
	return &signInEnv{testEnv: e, fake: fake, idp: idp, ident: ident, browser: b}
}

// publicConfig is what the fake's GET /api/v1/config answers: the stub
// identity, the CLI's client and the fake's own resource.
func (s *signInEnv) publicConfig() wire.PublicConfig {
	client, resource := cliClient, s.fake.URL+"/api"
	return wire.PublicConfig{Environment: "test", IDPPublicURL: s.idp.Issuer, CLIClientID: &client, APIResourceURL: &resource}
}

func (s *signInEnv) replyConfig() {
	s.fake.Reply(http.MethodGet, "/api/v1/config", fakeapi.OK(s.publicConfig()))
}

// replyMe queues GET /api/v1/me's answer: u, encoded as the server encodes.
func (s *signInEnv) replyMe(u wire.User) []byte {
	body, err := json.Marshal(u)
	if err != nil {
		panic(err)
	}
	body = append(body, '\n')
	s.fake.Reply(http.MethodGet, "/api/v1/me", fakeapi.Reply{Status: http.StatusOK, Raw: body})
	return body
}

// login signs in as the fixture user and fails t unless it worked.
func (s *signInEnv) login(t *testing.T) {
	t.Helper()
	s.replyConfig()
	s.replyMe(fakeapi.Me())
	r := s.run("login")
	require.Equal(t, ExitOK, r.code, "login: %s", r.stderr)
}

// server is the fake's address as gray resolves it.
func (s *signInEnv) server(t testing.TB) *url.URL {
	t.Helper()
	u, err := prefs.ParseServer(s.fake.URL)
	require.NoError(t, err)
	return u
}

// tokenStore opens the store gray keeps the fake's sign-in in.
func (s *signInEnv) tokenStore(t testing.TB) *store.Store {
	t.Helper()
	u := s.server(t)
	return store.Open(store.Options{ConfigDir: s.env.ConfigDir, Dir: prefs.ServerDir(s.env.ConfigDir, u),
		Account: prefs.ServerKey(u), Keychain: s.env.Keychain})
}

// stored is the stored sign-in, and whether there is one.
func (s *signInEnv) stored(t testing.TB) (store.Tokens, bool) {
	t.Helper()
	tok, ok, err := s.tokenStore(t).Load()
	require.NoError(t, err)
	return tok, ok
}

// setStored replaces the stored sign-in.
func (s *signInEnv) setStored(t testing.TB, tok store.Tokens) {
	t.Helper()
	require.NoError(t, s.tokenStore(t).Save(tok))
}

// lockPath is the fake's sign-in lock.
func (s *signInEnv) lockPath(t testing.TB) string {
	t.Helper()
	return filepath.Join(prefs.ServerDir(s.env.ConfigDir, s.server(t)), "lock")
}

// secrets are every secret the sign-ins so far have made, by name: the
// tokens identity issued, the codes and verifiers sent to its token
// endpoint, and the states of the authorization requests.
func (s *signInEnv) secrets(t testing.TB) map[string]string {
	t.Helper()
	out := map[string]string{}
	for i, tok := range s.ident.issued() {
		out["issued token "+strings.Repeat("'", i)] = tok
	}
	for i, form := range s.idp.TokenRequests() {
		for _, k := range []string{"code", "code_verifier", "refresh_token"} {
			if v := form.Get(k); v != "" {
				out[k+" of token request "+strings.Repeat("'", i)] = v
			}
		}
	}
	for i, q := range s.idp.AuthorizeRequests() {
		out["state "+strings.Repeat("'", i)] = q.Get("state")
		out["code_challenge "+strings.Repeat("'", i)] = q.Get("code_challenge")
	}
	if tok, ok, err := s.tokenStore(t).Load(); err == nil && ok {
		out["stored access token"] = tok.Access.Reveal()
		out["stored refresh token"] = tok.Refresh.Reveal()
	}
	for i, req := range s.fake.Requests() {
		if h := req.Header.Get("Authorization"); h != "" {
			out["bearer token sent to the server "+strings.Repeat("'", i)] = strings.TrimPrefix(h, "Bearer ")
		}
	}
	return out
}

// leaks names each secret text holds, or a 12-character piece of one.
func leaks(text string, secrets map[string]string) []string {
	var found []string
	for name, v := range secrets {
		if v == "" {
			continue
		}
		for i := 0; i+12 <= len(v); i++ {
			if strings.Contains(text, v[i:i+12]) {
				found = append(found, name)
				break
			}
		}
		if len(v) < 12 && strings.Contains(text, v) {
			found = append(found, name)
		}
	}
	return found
}

// identityRecorder stands in front of the stub identity, at its own
// address, which becomes identity's public address (idp.Issuer): it
// forwards every request and records the tokens the token endpoint issues,
// so that a test can look for them in gray's output even when gray never
// stored them.
type identityRecorder struct {
	URL string
	idp *idptest.IDP

	mu     sync.Mutex
	tokens []string
	// onCode, when set, runs when a code exchange reaches the token
	// endpoint, before it is answered.
	onCode func()
}

func newIdentityRecorder(t *testing.T, idp *idptest.IDP) *identityRecorder {
	t.Helper()
	r := &identityRecorder{idp: idp}
	srv := httptest.NewServer(http.HandlerFunc(r.serve))
	t.Cleanup(srv.Close)
	r.URL = srv.URL
	idp.Issuer = srv.URL
	return r
}

func (r *identityRecorder) issued() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.tokens...)
}

func (r *identityRecorder) serve(w http.ResponseWriter, req *http.Request) {
	body, _ := io.ReadAll(req.Body)
	if req.URL.Path == "/oauth/token" && strings.Contains(string(body), "grant_type=authorization_code") {
		r.mu.Lock()
		hook := r.onCode
		r.mu.Unlock()
		if hook != nil {
			hook()
		}
	}
	fwd, err := http.NewRequest(req.Method, r.idp.URL()+req.URL.RequestURI(), bytes.NewReader(body))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	fwd.Header = req.Header.Clone()
	resp, err := noFollow().Do(fwd)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	answer, _ := io.ReadAll(resp.Body)
	if req.URL.Path == "/oauth/token" {
		var tok struct {
			Access  string `json:"access_token"`
			Refresh string `json:"refresh_token"`
		}
		if json.Unmarshal(answer, &tok) == nil {
			r.mu.Lock()
			r.tokens = append(r.tokens, tok.Access, tok.Refresh)
			r.mu.Unlock()
		}
	}
	for k, vs := range resp.Header {
		for _, v := range vs {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(answer)
}

// noFollow is a loopback-only client that follows no redirect.
func noFollow() *http.Client {
	c := fakeapi.LoopbackOnly()
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return c
}

// testBrowser is Env.OpenBrowser for tests: it reads the start page, as a
// browser would, and loads the address the page sends it to in the
// background, following every redirect, as a browser gray opened would:
// /start, identity's authorization page (which signs in at once as
// idp.SignInAs says), and the callback. With wrongStateFirst it first
// sends the callback with another state, which gray must refuse without
// ending the sign-in.
type testBrowser struct {
	wrongStateFirst bool
	// onOpen, when set, runs as the browser is opened, before it loads
	// anything.
	onOpen func()

	mu     sync.Mutex
	paths  []string // the start pages' paths, as the opener was given them
	opened []string // the addresses the pages sent the browser to
	pages  []int    // the status of each callback it loaded
	errs   []error
	wg     sync.WaitGroup
}

func newTestBrowser(t *testing.T) *testBrowser {
	b := &testBrowser{}
	t.Cleanup(func() { b.waitLoaded(t) })
	return b
}

// waitLoaded waits until the browser has finished loading every page it
// was sent to, and fails the test if that takes until the deadline.
func (b *testBrowser) waitLoaded(t *testing.T) {
	t.Helper()
	done := make(chan struct{})
	go func() { b.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(deadline):
		t.Error("the test browser never finished loading")
	}
}

func (b *testBrowser) open(path string) error {
	if b.onOpen != nil {
		b.onOpen()
	}
	u, err := signintest.PageAddress(path)
	if err != nil {
		return err
	}
	b.mu.Lock()
	b.paths = append(b.paths, path)
	b.opened = append(b.opened, u)
	b.mu.Unlock()
	b.wg.Add(1)
	go func() {
		defer b.wg.Done()
		if err := b.visit(u); err != nil {
			b.mu.Lock()
			b.errs = append(b.errs, err)
			b.mu.Unlock()
		}
	}()
	return nil
}

// visit loads u one redirect at a time.
func (b *testBrowser) visit(u string) error {
	c := noFollow()
	for range 5 {
		resp, err := c.Get(u)
		if err != nil {
			return err
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		if parsed, err := url.Parse(u); err == nil && parsed.Path == "/callback" {
			b.mu.Lock()
			b.pages = append(b.pages, resp.StatusCode)
			b.mu.Unlock()
		}
		next := resp.Header.Get("Location")
		if resp.StatusCode/100 != 3 || next == "" {
			return nil
		}
		if parsed, err := url.Parse(next); err == nil && parsed.Path == "/callback" && b.wrongStateFirst {
			q := parsed.Query()
			q.Set("state", "not-"+q.Get("state"))
			wrong := *parsed
			wrong.RawQuery = q.Encode()
			resp, err := c.Get(wrong.String())
			if err != nil {
				return err
			}
			_ = resp.Body.Close()
			b.mu.Lock()
			b.pages = append(b.pages, resp.StatusCode)
			b.mu.Unlock()
		}
		u = next
	}
	return errors.New("too many redirects")
}

// callbackStatuses is the status of each callback the browser loaded, once
// it has finished loading: gray's sign-in ends as its listener answers the
// callback, which can be before the browser has read that answer and
// recorded its status (a test that read the statuses at once failed so on
// a loaded runner).
func (b *testBrowser) callbackStatuses(t *testing.T) []int {
	t.Helper()
	b.waitLoaded(t)
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]int(nil), b.pages...)
}

// lockedBuffer is a bytes.Buffer safe for writers and readers in other
// goroutines.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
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

// lastLine is s's last line, with its newline.
func lastLine(s string) string {
	lines := strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	return lines[len(lines)-1] + "\n"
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
