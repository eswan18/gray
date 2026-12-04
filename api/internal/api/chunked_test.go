package api_test

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// readSignals wraps h so that each request's body says, on its first read,
// that something has begun to read it.
func readSignals(h http.Handler, reads chan<- struct{}) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Body != nil && r.Body != http.NoBody {
			r.Body = &signallingBody{ReadCloser: r.Body, reads: reads}
		}
		h.ServeHTTP(w, r)
	})
}

type signallingBody struct {
	io.ReadCloser
	once  sync.Once
	reads chan<- struct{}
}

func (b *signallingBody) Read(p []byte) (int, error) {
	b.once.Do(func() { b.reads <- struct{}{} })
	return b.ReadCloser.Read(p)
}

// stallChunked opens a connection to addr and sends a request as c whose
// body is chunked, with no Content-Length, and stops after its first chunk:
// a client that sends its body slowly, or never.
func stallChunked(t *testing.T, addr string, c *client) net.Conn {
	t.Helper()
	conn, err := net.Dial("tcp", addr)
	require.NoError(t, err)
	t.Cleanup(func() { conn.Close() })
	_, err = fmt.Fprintf(conn, "POST /api/v1/tasks HTTP/1.1\r\nHost: gray.test\r\nAuthorization: Bearer %s\r\n"+
		"Content-Type: application/json\r\nTransfer-Encoding: chunked\r\n\r\n9\r\n{\"title\":\r\n", c.token)
	require.NoError(t, err)
	return conn
}

// answerOn reads the response on conn, waiting at most wait: its status and
// body, or 0 when none came.
func answerOn(t *testing.T, conn net.Conn, wait time.Duration) (int, string) {
	t.Helper()
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(wait)))
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		return 0, ""
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

// A chunked body, with no Content-Length, is read before the request takes
// a request slot, like any other (httpx.BodyBuffer): so a user stalling as
// many chunked bodies as they may still has every slot for the rest of
// their requests, a further chunked body is refused at once by the body
// buffer, and each stalled body is refused at its read deadline. Every
// slow-body test sent a Content-Length; a buffer that let a chunked body
// through would leave the stalled requests holding all four of the user's
// slots, and the user's next request BUSY.
func TestSlowChunkedBodiesHoldNoSlots(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	reads := make(chan struct{}, 16)
	srv := httptest.NewServer(readSignals(e.h, reads))
	t.Cleanup(srv.Close)
	addr := strings.TrimPrefix(srv.URL, "http://")
	slow := e.user()
	require.Equal(t, http.StatusOK, slow.do(http.MethodGet, path("me"), nil).Code)

	var stalled []net.Conn
	for range 4 {
		stalled = append(stalled, stallChunked(t, addr, slow))
	}
	for i := range 4 {
		select {
		case <-reads:
		case <-time.After(10 * time.Second):
			t.Fatalf("only %d of the stalled chunked bodies were being read after 10s", i)
		}
	}

	// The same user's request without a body needs a slot, and has one.
	req, err := http.NewRequest(http.MethodGet, srv.URL+path("me"), nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+slow.token)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode, "the stalled chunked bodies held the user's request slots")

	// A fifth chunked body is refused by the body buffer, not the limiter.
	code, body := answerOn(t, stallChunked(t, addr, slow), 10*time.Second)
	assert.Equal(t, http.StatusTooManyRequests, code)
	assert.Contains(t, body, "Too many request bodies at once")

	// Each stalled body is refused once the read deadline passes.
	for _, conn := range stalled {
		code, body := answerOn(t, conn, 10*time.Second)
		assert.Equal(t, http.StatusBadRequest, code)
		assert.Contains(t, body, "The request body arrived too slowly")
	}
}
