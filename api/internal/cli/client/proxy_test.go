package client

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/wire"
)

// connectProxy is an HTTP proxy for tests: it tunnels CONNECT, records each
// request line it was sent and every byte it carried from the client, and
// refuses everything else.
type connectProxy struct {
	*httptest.Server
	mu    sync.Mutex
	lines []string
	seen  bytes.Buffer
}

func newConnectProxy(t *testing.T) *connectProxy {
	p := &connectProxy{}
	p.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		p.lines = append(p.lines, r.Method+" "+r.RequestURI)
		p.mu.Unlock()
		if r.Method != http.MethodConnect {
			http.Error(w, "only CONNECT", http.StatusMethodNotAllowed)
			return
		}
		target, err := net.Dial("tcp", r.Host)
		if err != nil {
			http.Error(w, "no", http.StatusBadGateway)
			return
		}
		conn, buf, err := http.NewResponseController(w).Hijack()
		if err != nil {
			_ = target.Close()
			return
		}
		_, _ = conn.Write([]byte("HTTP/1.1 200 Connection established\r\n\r\n"))
		done := make(chan struct{})
		go func() {
			_, _ = io.Copy(conn, target)
			close(done)
		}()
		_, _ = io.Copy(io.MultiWriter(target, writerFunc(func(b []byte) {
			p.mu.Lock()
			p.seen.Write(b)
			p.mu.Unlock()
		})), buf)
		_ = target.Close()
		<-done
		_ = conn.Close()
	}))
	t.Cleanup(p.Close)
	return p
}

type writerFunc func([]byte)

func (f writerFunc) Write(b []byte) (int, error) { f(b); return len(b), nil }

func TestAProxyOnlyTunnels(t *testing.T) {
	// HTTPS_PROXY is honoured, as corporate networks need, but an https
	// server is reached through the proxy only by CONNECT: the proxy sees a
	// host and a port, and then nothing but TLS.
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(taskJSON))
	}))
	defer srv.Close()
	proxy := newConnectProxy(t)
	proxyURL, err := url.Parse(proxy.URL)
	require.NoError(t, err)
	tlsConfig := srv.Client().Transport.(*http.Transport).TLSClientConfig
	ts := newTokens(t)
	c := New(testOptions(t, srv.URL, ts, &sleeps{}, func(o *Options) {
		o.HTTP = &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL), TLSClientConfig: tlsConfig}}
	}))
	_, err = c.GetTask(context.Background(), "a3f9")
	require.NoError(t, err)

	proxy.mu.Lock()
	defer proxy.mu.Unlock()
	host := strings.TrimPrefix(srv.URL, "https://")
	assert.Equal(t, []string{"CONNECT " + host}, proxy.lines)
	assert.NotContains(t, proxy.seen.String(), ts.token)
	assert.NotContains(t, proxy.seen.String(), "/api/v1")
	assert.NotContains(t, proxy.seen.String(), "Bearer")
}

func TestAProxyIsNamedWhenItFails(t *testing.T) {
	// A proxy that refuses: the error names it, so that its "Forbidden" is
	// explicable, and never its user name or password.
	refusing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "no", http.StatusForbidden)
	}))
	defer refusing.Close()
	user, pass := "user-"+randomHex(t, 4), "pass-"+randomHex(t, 4)
	proxyURL, err := url.Parse(refusing.URL)
	require.NoError(t, err)
	proxyURL.User = url.UserPassword(user, pass)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	c := New(testOptions(t, srv.URL, newTokens(t), &sleeps{}, func(o *Options) {
		o.HTTP = &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)}}
	}))
	_, err = c.CreateTask(context.Background(), wire.TaskCreate{Title: "x"})
	var te *TransportError
	require.ErrorAs(t, err, &te)
	assert.Equal(t, proxyURL.Host, te.Proxy)
	assert.Contains(t, err.Error(), "through the proxy "+proxyURL.Host)
	for _, e := range chain(err) {
		assert.NotContains(t, e.Error(), user)
		assert.NotContains(t, e.Error(), pass)
	}

	// No proxy: none named.
	direct := New(testOptions(t, "http://127.0.0.1:1", newTokens(t), &sleeps{}))
	_, err = direct.GetTask(context.Background(), "a3f9")
	require.ErrorAs(t, err, &te)
	assert.Empty(t, te.Proxy)
	assert.NotContains(t, err.Error(), "proxy")
}
