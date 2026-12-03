package client

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/wire"
)

// createOnce sends a create, which is not repeatable, with c and returns its
// TransportError.
func createOnce(t *testing.T, ctx context.Context, c *Client) *TransportError {
	t.Helper()
	_, err := c.CreateTask(ctx, wire.TaskCreate{Title: "Buy milk"})
	var te *TransportError
	require.ErrorAs(t, err, &te)
	return te
}

func TestNeverSentIsNotOutcomeUnknown(t *testing.T) {
	// A request that never left gray cannot have been applied, however it
	// failed: only one whose headers were written may have been.
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	defer plain.Close()
	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	defer tlsSrv.Close()

	clientFor := func(t *testing.T, server string, mod func(*Options)) *Client {
		o := testOptions(t, server, newTokens(t), &sleeps{}, func(o *Options) {
			o.HTTP = &http.Client{Transport: &http.Transport{Proxy: nil}}
		})
		if mod != nil {
			mod(&o)
		}
		return New(o)
	}

	t.Run("an untrusted certificate", func(t *testing.T) {
		te := createOnce(t, context.Background(), clientFor(t, tlsSrv.URL, nil))
		assert.False(t, te.MayHaveApplied, "%v", te)
		assert.False(t, te.Sent, "%v", te)
	})

	t.Run("https to a server that speaks plain http", func(t *testing.T) {
		u, err := url.Parse(plain.URL)
		require.NoError(t, err)
		te := createOnce(t, context.Background(), clientFor(t, "https://"+u.Host, nil))
		assert.False(t, te.MayHaveApplied, "%v", te)
		assert.False(t, te.Sent, "%v", te)
	})

	t.Run("a proxy that refuses CONNECT", func(t *testing.T) {
		proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "no", http.StatusForbidden)
		}))
		defer proxy.Close()
		proxyURL, err := url.Parse(proxy.URL)
		require.NoError(t, err)
		c := clientFor(t, tlsSrv.URL, func(o *Options) {
			o.HTTP = &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)}}
		})
		te := createOnce(t, context.Background(), c)
		assert.False(t, te.MayHaveApplied, "%v", te)
		assert.False(t, te.Sent, "%v", te)
	})

	t.Run("cancelled while dialing", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		c := clientFor(t, plain.URL, func(o *Options) {
			o.HTTP = &http.Client{Transport: &http.Transport{
				DialContext: func(dctx context.Context, _, _ string) (net.Conn, error) {
					cancel()
					<-dctx.Done()
					return nil, dctx.Err()
				},
			}}
		})
		te := createOnce(t, ctx, c)
		assert.False(t, te.MayHaveApplied, "%v", te)
		assert.False(t, te.Sent, "%v", te)
		assert.ErrorIs(t, te, context.Canceled)
	})

	t.Run("a header value net/http refuses", func(t *testing.T) {
		c := clientFor(t, plain.URL, func(o *Options) { o.Timezone = "Europe/Paris\r\nX-Evil: 1" })
		te := createOnce(t, context.Background(), c)
		assert.False(t, te.MayHaveApplied, "%v", te)
		assert.False(t, te.Sent, "%v", te)
	})

	t.Run("sent, then the connection closed: it may have been applied", func(t *testing.T) {
		var once sync.Once
		received := make(chan struct{})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			conn, _, err := http.NewResponseController(w).Hijack()
			if err == nil {
				_ = conn.Close()
			}
			once.Do(func() { close(received) })
		}))
		defer srv.Close()
		te := createOnce(t, context.Background(), clientFor(t, srv.URL, nil))
		<-received
		assert.True(t, te.MayHaveApplied, "%v", te)
		assert.True(t, te.Sent, "%v", te)
		assert.True(t, errors.Is(te, ErrOutcomeUnknown))
	})

	t.Run("sent, then the connection closed, a repeatable request: sent, its outcome not flagged", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			conn, _, err := http.NewResponseController(w).Hijack()
			if err == nil {
				_ = conn.Close()
			}
		}))
		defer srv.Close()
		_, err := clientFor(t, srv.URL, nil).UpdateTask(context.Background(), "a3f9", wire.TaskPatch{Title: wire.Some("x")})
		var te *TransportError
		require.ErrorAs(t, err, &te)
		assert.True(t, te.Sent, "%v", te)
		assert.False(t, te.MayHaveApplied, "%v", te)
	})
}
