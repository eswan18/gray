package signin_test

import (
	"context"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/fakeapi"
	"github.com/eswan18/gray/api/internal/cli/signin"
	"github.com/eswan18/gray/api/internal/cli/signin/signintest"
	"github.com/eswan18/gray/api/internal/testlog"
)

// The sign-in address is never in any program's arguments: another user of
// the machine can read those (ps), learn the address, and race the
// person's browser to it. gray writes a page, readable only by the person,
// that sends the browser there, and gives the opener the page's path. To
// learn the address now, one must read the person's own private directory,
// which only the person (or root) can.

// openedPage records the path an opener is given and the page's address.
type openedPage struct {
	mu      sync.Mutex
	paths   []string
	address string
	dirInfo os.FileInfo
	info    os.FileInfo
	gone    bool // the page and its directory are gone once /start was served
}

// opener is LoginOptions.OpenBrowser: it records what it is given, reads
// the page as a browser would, and has b load the address the page sends
// it to, then checks that the page is removed once /start is served.
func (p *openedPage) opener(t *testing.T, b *browser) func(string) error {
	return func(path string) error {
		dir, derr := os.Lstat(filepath.Dir(path))
		info, ferr := os.Lstat(path)
		address, err := signintest.PageAddress(path)
		p.mu.Lock()
		p.paths = append(p.paths, path)
		p.address, p.dirInfo, p.info = address, dir, info
		p.mu.Unlock()
		if derr != nil || ferr != nil || err != nil {
			return errors.Join(derr, ferr, err)
		}
		if b != nil {
			return b.open(address)
		}
		return nil
	}
}

var startAddress = regexp.MustCompile(`^http://127\.0\.0\.1:\d+/start/[A-Za-z0-9_-]{43}$`)

func TestTheOpenerIsGivenAPageNeverTheAddress(t *testing.T) {
	idp := newIDP(t)
	b := newBrowser()
	var prompt testlog.Buffer
	o := loginOptions(t, idp, nil, &listenRecorder{}, &prompt)
	o.PageDir = t.TempDir()
	var p openedPage
	o.OpenBrowser = p.opener(t, b)
	tokens, err := startLogin(context.Background(), o).wait(t)
	require.NoError(t, err)
	assert.False(t, tokens.Access.IsEmpty())

	require.Len(t, p.paths, 1)
	path := p.paths[0]
	require.Regexp(t, startAddress, p.address)
	random := p.address[strings.LastIndex(p.address, "/")+1:]
	auth := idp.AuthorizeRequests()
	require.Len(t, auth, 1)
	for name, secret := range map[string]string{"the start path": "/start/", "the random segment": random,
		"the state": auth[0].Get("state"), "the challenge": auth[0].Get("code_challenge"), "the listener": "127.0.0.1"} {
		assert.NotContains(t, path, secret, "the opener's argument holds %s", name)
	}
	assert.True(t, filepath.IsAbs(path), path)
	assert.True(t, strings.HasSuffix(path, ".html"), path)
	assert.Equal(t, o.PageDir, filepath.Dir(filepath.Dir(path)), "the page's directory is made where it was asked")
	for _, part := range []string{filepath.Base(filepath.Dir(path)), filepath.Base(path)} {
		assert.False(t, strings.HasPrefix(part, "."), "%s is hidden", part)
	}

	// The page and its directory are private.
	require.NotNil(t, p.dirInfo)
	require.NotNil(t, p.info)
	assert.True(t, p.dirInfo.IsDir())
	assert.Equal(t, os.FileMode(0o700), p.dirInfo.Mode().Perm(), "the directory")
	assert.True(t, p.info.Mode().IsRegular())
	assert.Equal(t, os.FileMode(0o600), p.info.Mode().Perm(), "the page")
	assertOwnedByMe(t, p.dirInfo)
	assertOwnedByMe(t, p.info)

	// It is gone, the directory with it.
	_, err = os.Lstat(filepath.Dir(path))
	assert.ErrorIs(t, err, os.ErrNotExist, "the page's directory outlived the sign-in")
	assert.Contains(t, prompt.String(), p.address, "the person's own terminal shows the address, for a browser that cannot read the page")
}

func TestThePageGoesOnceStartIsServed(t *testing.T) {
	idp := newIDP(t)
	o := loginOptions(t, idp, nil, &listenRecorder{}, io.Discard)
	o.PageDir = t.TempDir()
	served := make(chan string, 1)
	var p openedPage
	open := p.opener(t, nil)
	o.OpenBrowser = func(path string) error {
		if err := open(path); err != nil {
			return err
		}
		served <- path
		return nil
	}
	run := startLogin(context.Background(), o)
	var path string
	select {
	case path = <-served:
	case <-time.After(deadline):
		t.Fatal("the browser was never opened")
	}
	_, err := os.Lstat(path)
	require.NoError(t, err, "the page is there until /start is served")
	got := get(noFollow(), p.address)
	require.NoError(t, got.err)
	assert.Equal(t, 302, got.status)
	waitFor(t, "the page's directory to go", func() bool {
		_, err := os.Lstat(filepath.Dir(path))
		return errors.Is(err, os.ErrNotExist)
	})
	assert.True(t, run.running(), "the sign-in goes on")
	// The browser goes on to identity and back.
	_ = get(fakeapi.LoopbackOnly(), got.header.Get("Location"))
	_, err = run.wait(t)
	require.NoError(t, err)
}

// TestThePageGoesOnEveryExit: a sign-in that fails, times out or is
// interrupted leaves no page behind.
func TestThePageGoesOnEveryExit(t *testing.T) {
	// cancelInBrowser plays a browser in which the person cancels at
	// identity: /start, then identity's access_denied.
	cancelInBrowser := func(t *testing.T, idp string, p *openedPage) func(string) error {
		open := p.opener(t, nil)
		return func(path string) error {
			if err := open(path); err != nil {
				return err
			}
			go func() {
				got := get(noFollow(), p.address)
				loc, err := url.Parse(got.header.Get("Location"))
				if got.err != nil || err != nil {
					return
				}
				q := loc.Query()
				back := q.Get("redirect_uri") + "?" + url.Values{"error": {"access_denied"}, "state": {q.Get("state")},
					"iss": {idp}}.Encode()
				_ = get(noFollow(), back)
			}()
			return nil
		}
	}
	rows := []struct {
		name string
		set  func(t *testing.T, o *signin.LoginOptions, idp string, cancel context.CancelFunc, p *openedPage)
		want error
	}{
		{"timed out", func(t *testing.T, o *signin.LoginOptions, _ string, _ context.CancelFunc, p *openedPage) {
			o.Wait = 50 * time.Millisecond
			o.OpenBrowser = p.opener(t, nil)
		}, signin.ErrLoginTimedOut},
		{"interrupted", func(t *testing.T, o *signin.LoginOptions, _ string, cancel context.CancelFunc, p *openedPage) {
			open := p.opener(t, nil)
			o.OpenBrowser = func(path string) error { err := open(path); cancel(); return err }
		}, context.Canceled},
		{"the opener failed", func(t *testing.T, o *signin.LoginOptions, _ string, _ context.CancelFunc, p *openedPage) {
			open := p.opener(t, nil)
			o.OpenBrowser = func(path string) error { _ = open(path); return errors.New("no display") }
			o.Paste = strings.NewReader("")
		}, nil},
		{"cancelled in the browser", func(t *testing.T, o *signin.LoginOptions, idp string, _ context.CancelFunc, p *openedPage) {
			o.OpenBrowser = cancelInBrowser(t, idp, p)
		}, signin.ErrLoginCancelled},
	}
	for _, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			idp := newIDP(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			o := loginOptions(t, idp, nil, &listenRecorder{}, io.Discard)
			o.PageDir = t.TempDir()
			var p openedPage
			tt.set(t, &o, idp.Issuer, cancel, &p)
			_, err := startLogin(ctx, o).wait(t)
			require.Error(t, err)
			if tt.want != nil {
				assert.ErrorIs(t, err, tt.want)
			}
			require.Len(t, p.paths, 1)
			entries, rerr := os.ReadDir(o.PageDir)
			require.NoError(t, rerr)
			assert.Empty(t, entries, "a page was left behind")
		})
	}
}

// TestWithoutAPageThereIsNoStart: when the page cannot be written, the
// sign-in goes on as --no-browser does: no browser is opened, the
// authorization address is shown on the person's terminal, and no sign-in
// address is served.
func TestWithoutAPageThereIsNoStart(t *testing.T) {
	idp := newIDP(t)
	var prompt testlog.Buffer
	pr, pw := io.Pipe()
	defer pw.Close()
	o := loginOptions(t, idp, nil, &listenRecorder{}, &prompt)
	o.PageDir = filepath.Join(t.TempDir(), "missing", "dir")
	o.OpenBrowser = func(string) error { t.Error("no browser may be opened without a page"); return nil }
	o.Paste = pr
	run := startLogin(context.Background(), o)
	waitFor(t, "the authorization address", func() bool { return strings.Contains(prompt.String(), "/oauth/authorize?") })
	assert.Contains(t, prompt.String(), "Could not write the page that opens the sign-in")
	assert.Contains(t, prompt.String(), "gray login --no-browser")
	assert.NotContains(t, prompt.String(), "/start/")
	// The browser signs in elsewhere, and the address it ends at is pasted.
	auth := prompt.String()[strings.Index(prompt.String(), "http"):]
	auth = auth[:strings.IndexAny(auth, " \n")]
	callback := idp.Authorize(t, auth)
	_, err := io.WriteString(pw, callback+"\n")
	require.NoError(t, err)
	_, err = run.wait(t)
	require.NoError(t, err)
	entries, err := os.ReadDir(filepath.Dir(filepath.Dir(o.PageDir)))
	require.NoError(t, err)
	assert.Empty(t, entries, "nothing was made")
}

// TestStalePagesAreRemoved: a page a gray that died left behind is removed
// by the next sign-in, once it is old; a recent one, which may be another
// sign-in's in progress, and anything that is not a page directory, are
// left.
func TestStalePagesAreRemoved(t *testing.T) {
	base := t.TempDir()
	old := filepath.Join(base, "gray-sign-in-111")
	recent := filepath.Join(base, "gray-sign-in-222")
	other := filepath.Join(base, "photos")
	target := filepath.Join(t.TempDir(), "target")
	for _, d := range []string{old, recent, other, target} {
		require.NoError(t, os.Mkdir(d, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(d, "sign-in.html"), []byte("x"), 0o600))
	}
	require.NoError(t, os.Symlink(target, filepath.Join(base, "gray-sign-in-333")))
	long := testNow.Add(-time.Hour)
	require.NoError(t, os.Chtimes(old, long, long))
	require.NoError(t, os.Chtimes(other, long, long))
	short := testNow.Add(-time.Minute)
	require.NoError(t, os.Chtimes(recent, short, short))

	idp := newIDP(t)
	o := loginOptions(t, idp, newBrowser(), &listenRecorder{}, io.Discard)
	o.PageDir = base
	var p openedPage
	b := newBrowser()
	o.OpenBrowser = p.opener(t, b)
	_, err := startLogin(context.Background(), o).wait(t)
	require.NoError(t, err)

	for path, want := range map[string]bool{old: false, recent: true, other: true, target: true,
		filepath.Join(base, "gray-sign-in-333"): true} {
		_, err := os.Lstat(path)
		assert.Equal(t, want, err == nil, "%s kept", path)
	}
	_, err = os.Lstat(filepath.Join(target, "sign-in.html"))
	assert.NoError(t, err, "a link is not followed")
}
