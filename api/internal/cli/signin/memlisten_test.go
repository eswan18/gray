package signin_test

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/signin"
)

// memListener is a net.Listener in memory, at 127.0.0.1:40000 as far as
// anyone asks, so that a Login can run in a synctest bubble, where time
// passes only when every goroutine is waiting.
type memListener struct {
	conns  chan net.Conn
	mu     sync.Mutex
	closed chan struct{}
	done   bool
}

func newMemListener() *memListener {
	return &memListener{conns: make(chan net.Conn), closed: make(chan struct{})}
}

func (l *memListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *memListener) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.done {
		l.done = true
		close(l.closed)
	}
	return nil
}

func (l *memListener) isClosed() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.done
}

func (l *memListener) Addr() net.Addr { return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 40000} }

// dial connects to the listener, as a browser on this machine would.
func (l *memListener) dial(ctx context.Context, _, _ string) (net.Conn, error) {
	server, client := net.Pipe()
	select {
	case l.conns <- server:
		return client, nil
	case <-l.closed:
		return nil, errors.New("connection refused")
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func TestLoginTimesOut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ln := newMemListener()
		o := signin.LoginOptions{
			Identity:    identityAt(t, "http://127.0.0.1:7"),
			OpenBrowser: func(string) error { return nil }, // the browser does nothing
			PageDir:     t.TempDir(),
			Prompt:      io.Discard,
			Listen:      func(string, string) (net.Listener, error) { return ln, nil },
			HTTP:        &http.Client{Transport: refuseAll{}},
		}
		start := time.Now()
		_, err := signin.Login(context.Background(), o)
		require.ErrorIs(t, err, signin.ErrLoginTimedOut)
		assert.Equal(t, 3*time.Minute, time.Since(start), "the default wait is 3 minutes")
		assert.True(t, ln.isClosed(), "the listener was left open")
	})
}

// A wait given in the options is the wait.
func TestLoginWaitIsTheOption(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ln := newMemListener()
		o := signin.LoginOptions{
			Identity:    identityAt(t, "http://127.0.0.1:7"),
			OpenBrowser: func(string) error { return nil },
			PageDir:     t.TempDir(),
			Prompt:      io.Discard,
			Listen:      func(string, string) (net.Listener, error) { return ln, nil },
			HTTP:        &http.Client{Transport: refuseAll{}},
			Wait:        200 * time.Millisecond,
		}
		start := time.Now()
		_, err := signin.Login(context.Background(), o)
		require.ErrorIs(t, err, signin.ErrLoginTimedOut)
		assert.Equal(t, 200*time.Millisecond, time.Since(start))
		assert.True(t, ln.isClosed())
	})
}

// The /start page answers in the bubble too: the in-memory listener is a
// real enough listener for the flow.
func TestLoginOverTheMemoryListener(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ln := newMemListener()
		opened := make(chan string, 1)
		o := signin.LoginOptions{
			Identity:    identityAt(t, "http://127.0.0.1:7"),
			OpenBrowser: viaPage(t, func(u string) error { opened <- u; return nil }),
			PageDir:     t.TempDir(),
			Prompt:      io.Discard,
			Listen:      func(string, string) (net.Listener, error) { return ln, nil },
			HTTP:        &http.Client{Transport: refuseAll{}},
		}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			_, err := signin.Login(ctx, o)
			done <- err
		}()
		start := <-opened
		assert.Regexp(t, `^http://127\.0\.0\.1:40000/start/[A-Za-z0-9_-]{43}$`, start)
		client := &http.Client{
			Transport:     &http.Transport{DialContext: ln.dial},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
		resp, err := client.Get(start)
		require.NoError(t, err)
		_ = resp.Body.Close()
		assert.Equal(t, http.StatusFound, resp.StatusCode)
		client.CloseIdleConnections()
		cancel()
		require.ErrorIs(t, <-done, context.Canceled)
		assert.True(t, ln.isClosed())
	})
}

// refuseAll is a transport that sends nothing anywhere.
type refuseAll struct{}

func (refuseAll) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("this test sends nothing")
}
