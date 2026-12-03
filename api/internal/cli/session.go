package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/eswan18/gray/api/internal/cli/client"
	"github.com/eswan18/gray/api/internal/cli/prefs"
	"github.com/eswan18/gray/api/internal/cli/render"
	"github.com/eswan18/gray/api/internal/cli/signin"
	"github.com/eswan18/gray/api/internal/cli/store"
	"github.com/eswan18/gray/api/internal/cli/termtext"
)

// The wiring every command that talks to a server shares: where the
// server's sign-in is stored, the session that keeps it fresh under the
// cross-process lock, and the API client. A command that needs no server
// (version, config, help, completion scripts) builds none of it.

// lockFile is the name of a server's sign-in lock, in its directory.
const lockFile = "lock"

// store returns where server's sign-in is kept: the keychain or a private
// file, as GRAY_TOKEN_STORE chooses (store.ParseChoice). It fails without a
// configuration directory, and on a GRAY_TOKEN_STORE that is neither
// "file" nor "keychain", which, as a bad GRAY_SERVER, is a failure (exit 1)
// and not a usage error.
func (a *app) store(server *url.URL) (*store.Store, error) { return a.storeChoosing(server, false) }

// storeChoosing is store; when lenient, a GRAY_TOKEN_STORE it cannot read
// is a warning on stderr, and the store chooses as if it were unset: for
// logout, which removes every copy, wherever it is.
func (a *app) storeChoosing(server *url.URL, lenient bool) (*store.Store, error) {
	if a.env.ConfigDir == "" {
		return nil, a.noConfigDir()
	}
	choice := store.ChooseAuto
	if v, ok := a.env.LookupEnv(store.EnvTokenStore); ok {
		c, err := store.ParseChoice(v)
		switch {
		case err == nil:
			choice = c
		case lenient:
			a.notice(render.Clean(fmt.Sprintf("warning: %s=%q is ignored here, and every copy of the sign-in is removed (%v)",
				store.EnvTokenStore, v, err)))
		default:
			return nil, err
		}
	}
	return store.Open(store.Options{
		ConfigDir: a.env.ConfigDir,
		Dir:       prefs.ServerDir(a.env.ConfigDir, server),
		Account:   prefs.ServerKey(server),
		Keychain:  a.env.Keychain,
		Notice:    a.notice,
		Choice:    choice,
	}), nil
}

// lockPath is server's sign-in lock: every refresh, and login's and
// logout's writes to the store, hold it.
func (a *app) lockPath(server *url.URL) string {
	return filepath.Join(prefs.ServerDir(a.env.ConfigDir, server), lockFile)
}

// withLock runs f holding server's sign-in lock.
func (a *app) withLock(ctx context.Context, server *url.URL, f func() error) error {
	unlock, err := a.env.Locker.Lock(ctx, a.lockPath(server), a.env.LockWait)
	if err != nil {
		return err
	}
	ferr := f()
	if uerr := unlock(); ferr == nil && uerr != nil {
		return fmt.Errorf("releasing the sign-in lock: %w", uerr)
	}
	return ferr
}

// session returns the session over st, server's stored sign-in: it hands
// the API client tokens, refreshing them under the lock. identity gives
// this run's checked /config, which a refresh needs.
func (a *app) session(server *url.URL, st *store.Store, identity func(context.Context) (signin.Identity, error)) *signin.Session {
	return signin.NewSession(signin.SessionOptions{
		Store:    st,
		Identity: identity,
		Locker:   a.env.Locker,
		LockPath: a.lockPath(server),
		LockWait: a.env.LockWait,
		HTTP:     a.env.HTTP,
		Now:      a.env.Now,
		Notice:   a.notice,
	})
}

// newClient is the API client for server, with tokens from tokens (nil for
// none). The verbose log is the client's.
func (a *app) newClient(server *url.URL, tokens client.TokenSource) *client.Client {
	return client.New(client.Options{
		Server:    server,
		Tokens:    tokens,
		Timezone:  a.env.Timezone,
		UserAgent: a.userAgent(),
		HTTP:      a.env.HTTP,
		Now:       a.env.Now,
		Log:       a.log,
	})
}

// publicClient is a client for server that signs nothing: for GET
// /api/v1/config before there is a sign-in.
func (a *app) publicClient(server *url.URL) *client.Client {
	return a.newClient(server, nil)
}

// userAgent is "gray/<version> (<os>/<arch>)".
func (a *app) userAgent() string {
	return "gray/" + a.env.Version + " (" + runtime.GOOS + "/" + runtime.GOARCH + ")"
}

// checkedIdentity is server's sign-in settings, GET /api/v1/config through
// c (which sends it no token), checked by signin.CheckPublicConfig.
func checkedIdentity(ctx context.Context, c *client.Client, server *url.URL) (signin.Identity, error) {
	r, err := c.PublicConfig(ctx)
	if err != nil {
		return signin.Identity{}, fmt.Errorf("asking %s how to sign in: %w", prefs.ServerKey(server), err)
	}
	return signin.CheckPublicConfig(server, r.Value)
}

// apiClient is the API client of every command that needs the server and a
// sign-in: one per invocation, so that client.MaxInFlight holds for the
// whole command. It resolves the server, opens its store, and makes sure of
// a sign-in before any request: not signed in is an error naming the server
// (and any other this machine is signed in to), with nothing sent. Its
// token source refreshes under the cross-process lock, fetching /config
// through the same client only when it refreshes.
func (a *app) apiClient(ctx context.Context) (*client.Client, error) {
	server, err := a.server()
	if err != nil {
		return nil, err
	}
	st, err := a.store(server)
	if err != nil {
		return nil, err
	}
	var c *client.Client
	sess := a.session(server, st, func(ctx context.Context) (signin.Identity, error) {
		return checkedIdentity(ctx, c, server)
	})
	c = a.newClient(server, sess)
	if _, err := sess.Token(ctx); err != nil {
		return nil, a.signInError(server, err)
	}
	return c, nil
}

// maxNotice bounds a notice, in columns.
const maxNotice = 2000

// notice tells the person one line on stderr. It is cleaned here
// (termtext.Clean), whoever wrote it: a notice can quote a keychain's
// error, a path from the environment or a store's message.
func (a *app) notice(msg string) {
	_, _ = io.WriteString(a.env.Stderr, termtext.CleanCut(msg, maxNotice)+"\n")
}

// notSignedInError is a command that needs a sign-in to server, run where
// there is none. others are the servers this machine is signed in to.
type notSignedInError struct {
	server string
	others []string
}

func (e *notSignedInError) Error() string {
	msg := fmt.Sprintf("not signed in to %s; run \"gray login\"", e.server)
	switch len(e.others) {
	case 0:
	case 1:
		msg += fmt.Sprintf(" (this machine is signed in to %s: pass --server %s to use it)", e.others[0], e.others[0])
	default:
		msg += " (this machine is signed in to " + strings.Join(e.others, ", ") + ": pass --server to use one)"
	}
	return msg
}

func (e *notSignedInError) Unwrap() error { return signin.ErrNotSignedIn }

// rejectedError is the server refusing a sign-in even after it was
// renewed: the tokens are out of date, and only a new sign-in will do. err
// is the server's answer (a 401 after renewing), or
// signin.ErrRenewedTokenRejected (a 401 for a token renewed moments ago).
type rejectedError struct {
	server string
	err    error
}

func (e *rejectedError) Error() string {
	var api *client.APIError
	if errors.As(e.err, &api) {
		return fmt.Sprintf("%s refused this machine's sign-in (%s), even after renewing it; run \"gray login\" to sign in again",
			e.server, api.Error())
	}
	return fmt.Sprintf("%s refused this machine's sign-in, even after renewing it; run \"gray login\" to sign in again", e.server)
}

func (e *rejectedError) Unwrap() error { return e.err }

// signInError makes the errors of a sign-in that cannot be used say what
// to do about it: not signed in to server (naming any other server this
// machine is signed in to), and the server refusing the sign-in even after
// renewing it. The others say it already: an ended sign-in
// (signin.SignedOutError), identity changed since login
// (signin.IdentityChangedError), and a stored sign-in that cannot be read
// (store.ErrCorrupt), each ending "run gray login".
func (a *app) signInError(server *url.URL, err error) error {
	var nse *notSignedInError
	var rej *rejectedError
	var nk *notKeptError
	var api *client.APIError
	switch {
	case err == nil, server == nil, errors.As(err, &nse), errors.As(err, &rej), errors.As(err, &nk):
		return err
	case errors.Is(err, signin.ErrNotSignedIn):
		return &notSignedInError{server: prefs.ServerKey(server), others: a.otherSignIns(server)}
	case errors.As(err, &api) && api.SignInRejected():
		return &rejectedError{server: prefs.ServerKey(server), err: api}
	case errors.Is(err, signin.ErrRenewedTokenRejected):
		return &rejectedError{server: prefs.ServerKey(server), err: err}
	}
	return err
}

// explainSignIn is signInError for the server this invocation resolved,
// applied to whatever error a command returns.
func (a *app) explainSignIn(err error) error {
	return a.signInError(a.prefs.Server, err)
}

// otherSignIns lists, sorted, the servers other than server that this
// machine has a sign-in recorded for: each directory under servers/ whose
// server file names a server that maps back to that directory, and whose
// store record says where its tokens are. None of it is secret, and no
// keychain is asked.
func (a *app) otherSignIns(server *url.URL) []string {
	if a.env.ConfigDir == "" {
		return nil
	}
	parent := filepath.Dir(prefs.ServerDir(a.env.ConfigDir, server))
	entries, err := os.ReadDir(parent)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		dir := filepath.Join(parent, e.Name())
		if !e.IsDir() || dir == prefs.ServerDir(a.env.ConfigDir, server) {
			continue
		}
		key, ok := readServerFile(filepath.Join(dir, "server"))
		if !ok {
			continue
		}
		u, err := prefs.ParseServer(key)
		if err != nil || prefs.ServerDir(a.env.ConfigDir, u) != dir {
			continue
		}
		st := store.Open(store.Options{ConfigDir: a.env.ConfigDir, Dir: dir, Account: prefs.ServerKey(u),
			Keychain: a.env.Keychain})
		if _, recorded, err := st.Kind(); err == nil && recorded {
			out = append(out, prefs.ServerKey(u))
		}
	}
	slices.Sort(out)
	return out
}

// readServerFile reads a server directory's server file: one line, at
// most a few hundred bytes.
func readServerFile(path string) (string, bool) {
	f, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 1024))
	if err != nil || len(data) == 0 || len(data) >= 1024 {
		return "", false
	}
	key := strings.TrimSuffix(string(data), "\n")
	if strings.ContainsAny(key, "\n\r") {
		return "", false
	}
	return key, true
}
