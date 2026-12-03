//go:build darwin || linux

package main

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/auth/idptest"
	"github.com/eswan18/gray/api/internal/cli/fakeapi"
	"github.com/eswan18/gray/api/internal/cli/prefs"
	"github.com/eswan18/gray/api/internal/cli/store"
	"github.com/eswan18/gray/api/internal/cli/store/storetest"
	"github.com/eswan18/gray/api/wire"
)

// deadline bounds every wait here; none is reached when the test passes.
const deadline = 30 * time.Second

func TestInterruptWaitsForTheRefreshToBeStored(t *testing.T) {
	// The built gray runs `whoami` with a sign-in 30 s from its expiry, so
	// it refreshes first. Its refresh is held at identity's door until the
	// test has sent SIGINT; then identity spends the old refresh token and
	// answers. gray must store the new sign-in before it stops, exiting 1
	// with "interrupted": otherwise the next command would spend the old,
	// spent token and identity would revoke the whole sign-in. GET /me
	// never answers, so that a gray that noticed the signal only after its
	// refresh is interrupted there, and the test never depends on when the
	// signal is noticed.
	r := startRefreshingWhoami(t)
	require.NoError(t, r.cmd.Process.Signal(os.Interrupt))
	close(r.gate.release)

	waitErr := r.wait(t)
	var exit *exec.ExitError
	require.True(t, errors.As(waitErr, &exit), "%v", waitErr)
	assert.Equal(t, 1, exit.ExitCode())
	assert.Equal(t, "interrupted\n", r.stderr.String())
	assert.Empty(t, r.stdout.String())

	assert.Equal(t, 1, r.idp.RefreshCalls())
	stored, ok, err := r.store.Load()
	require.NoError(t, err)
	require.True(t, ok)
	assert.True(t, stored.Refresh.Reveal() != r.grant.Refresh, "the new refresh token is stored")
	assert.False(t, r.idp.Revoked(r.grant.Refresh), "the sign-in is not revoked")
	assert.False(t, r.idp.Revoked(stored.Refresh.Reveal()))
}

func TestASecondInterruptStopsAtOnce(t *testing.T) {
	// While the refresh is held, a second stop signal (SIGTERM, so that the
	// kernel cannot merge it with the first) stops gray at once, saying
	// that the next command may need gray login: the refresh may have
	// spent the stored sign-in.
	r := startRefreshingWhoami(t)
	require.NoError(t, r.cmd.Process.Signal(os.Interrupt))
	require.NoError(t, r.cmd.Process.Signal(syscall.SIGTERM))
	waitErr := r.wait(t)
	close(r.gate.release)
	var exit *exec.ExitError
	require.True(t, errors.As(waitErr, &exit), "%v", waitErr)
	assert.Equal(t, 1, exit.ExitCode())
	assert.Contains(t, r.stderr.String(), "interrupted again")
	assert.Contains(t, r.stderr.String(), "gray login")
	assert.Empty(t, r.stdout.String())
}

// refreshingWhoami is a built gray running `whoami`, held in the middle of
// its refresh.
type refreshingWhoami struct {
	cmd            *exec.Cmd
	exited         chan error
	stdout, stderr *bytes.Buffer
	gate           *tokenGate
	idp            *idptest.IDP
	store          *store.Store
	grant          idptest.Tokens
}

func (r *refreshingWhoami) wait(t *testing.T) error {
	t.Helper()
	select {
	case err := <-r.exited:
		return err
	case <-time.After(deadline):
		_ = r.cmd.Process.Kill()
		t.Fatalf("gray did not stop after the interrupt\n%s", r.stderr.String())
		return nil
	}
}

// startRefreshingWhoami starts the built gray's `whoami` with a file-stored
// sign-in 30 s from its expiry, against fakeapi and the stub identity, and
// returns once its refresh is held at identity's door.
func startRefreshingWhoami(t *testing.T) *refreshingWhoami {
	t.Helper()
	gray := buildGray(t)

	idp := idptest.New(t)
	idp.AddPublicClient("gray-cli")
	idp.AuthorizationResponseIss = true
	gate := newTokenGate(t, idp)

	fake := fakeapi.New(t)
	fakeURL, err := url.Parse(fake.URL)
	require.NoError(t, err)
	toFake := httputil.NewSingleHostReverseProxy(fakeURL)
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/me" {
			<-r.Context().Done()
			return
		}
		toFake.ServeHTTP(w, r)
	}))
	t.Cleanup(front.Close)
	resource, clientID := front.URL+"/api", "gray-cli"
	idp.Resource = resource
	fake.Reply(http.MethodGet, "/api/v1/config", fakeapi.OK(wire.PublicConfig{Environment: "test",
		IDPPublicURL: idp.Issuer, CLIClientID: &clientID, APIResourceURL: &resource}))

	configDir := filepath.Join(t.TempDir(), "config")
	server, err := prefs.ParseServer(front.URL)
	require.NoError(t, err)
	st := store.Open(store.Options{ConfigDir: configDir, Dir: prefs.ServerDir(configDir, server),
		Account: prefs.ServerKey(server), Keychain: storetest.NewMemoryKeychain(), Choice: store.ChooseFile})
	grant := idp.Grant(idptest.GrantOptions{ClientID: clientID, Resource: resource, Scope: "gray:read gray:write"})
	require.NoError(t, st.Save(store.Tokens{Access: store.NewSecret(grant.Access), Refresh: store.NewSecret(grant.Refresh),
		ExpiresAt: time.Now().Add(30 * time.Second), Scope: "gray:read gray:write", ClientID: clientID,
		TokenURL: idp.Issuer + "/oauth/token"}))

	cmd := exec.Command(gray, "whoami")
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "GRAY_CONFIG_DIR=" + configDir,
		"GRAY_SERVER=" + front.URL, "GRAY_TOKEN_STORE=file"}
	r := &refreshingWhoami{cmd: cmd, exited: make(chan error, 1), stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{},
		gate: gate, idp: idp, store: st, grant: grant}
	cmd.Stdout, cmd.Stderr = r.stdout, r.stderr
	require.NoError(t, cmd.Start())
	go func() { r.exited <- cmd.Wait() }()
	t.Cleanup(func() { _ = cmd.Process.Kill() })

	select {
	case <-gate.arrived:
	case err := <-r.exited:
		t.Fatalf("gray exited before refreshing: %v\n%s", err, r.stderr.String())
	case <-time.After(deadline):
		_ = cmd.Process.Kill()
		t.Fatal("no refresh arrived")
	}
	return r
}

// tokenGate stands in front of the stub identity, as its public address:
// it holds the first token request until release is closed, after telling
// arrived, and forwards everything else at once.
type tokenGate struct {
	arrived chan struct{}
	release chan struct{}
}

func newTokenGate(t *testing.T, idp *idptest.IDP) *tokenGate {
	t.Helper()
	g := &tokenGate{arrived: make(chan struct{}, 1), release: make(chan struct{})}
	target, err := url.Parse(idp.URL())
	require.NoError(t, err)
	forward := httputil.NewSingleHostReverseProxy(target)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/oauth/token" {
			body, _ := io.ReadAll(r.Body)
			r.Body = io.NopCloser(bytes.NewReader(body))
			select {
			case g.arrived <- struct{}{}:
			default:
			}
			select {
			case <-g.release:
			case <-r.Context().Done():
				return
			}
		}
		forward.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	idp.Issuer = srv.URL
	return g
}
