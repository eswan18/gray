package api_test

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/api"
	"github.com/eswan18/gray/api/internal/auth"
	"github.com/eswan18/gray/api/internal/auth/idptest"
	"github.com/eswan18/gray/api/internal/ops"
)

// probe stands where the MCP server sits, behind its route's chain, and
// records what reaches it.
type probe struct {
	calls    atomic.Int32
	deadline atomic.Pointer[time.Time]
	body     atomic.Pointer[string]
	signedIn atomic.Bool
}

func (p *probe) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.calls.Add(1)
	if d, ok := r.Context().Deadline(); ok {
		p.deadline.Store(&d)
	}
	_, ok := auth.MCPClaimsFrom(r.Context())
	p.signedIn.Store(ok)
	b, _ := io.ReadAll(r.Body)
	body := string(b)
	p.body.Store(&body)
	w.WriteHeader(http.StatusNoContent)
}

func newProbeEnv(t *testing.T) (*env, *probe) {
	t.Helper()
	e := newEnvNoServer(t)
	p := &probe{}
	e.h = api.Handler(ops.New(e.pool), auth.New(e.cfg, e.pool, nil), e.pool, e.cfg, api.MCPHandler(p))
	return e, p
}

// /mcp's chain gives every request the API's deadline, so that nothing a
// tool call does waits without bound, and the MCP server the request's
// claims and its body, already read.
func TestTheMCPRouteHasTheDeadline(t *testing.T) {
	e, p := newProbeEnv(t)
	token := e.idp.MCPToken(mcpResource, idptest.NewSub(), "gray:read")
	start := time.Now()
	resp := e.serve(mcpRequest(token, listTools))
	require.Equal(t, http.StatusNoContent, resp.Code, "%s", resp.Body)
	require.Equal(t, int32(1), p.calls.Load())
	assert.True(t, p.signedIn.Load())
	assert.Equal(t, listTools, *p.body.Load())
	d := p.deadline.Load()
	require.NotNil(t, d, "the request reached the MCP server with no deadline")
	assert.WithinDuration(t, start.Add(10*time.Second), *d, 2*time.Second, "the API's 10-second deadline")
}

// /mcp reads a request's body before the MCP server sees it, under a
// deadline of its own: a client that sends its body slowly, or never, is
// told so and closed, and reaches nothing, so that no tool call waits on
// it with a request slot held.
func TestTheMCPRouteReadsTheBodyFirst(t *testing.T) {
	e, p := newProbeEnv(t)
	srv := httptest.NewServer(e.h)
	t.Cleanup(srv.Close)
	token := e.idp.MCPToken(mcpResource, idptest.NewSub(), "gray:read")
	conn, err := net.Dial("tcp", strings.TrimPrefix(srv.URL, "http://"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	_, err = io.WriteString(conn, "POST /mcp HTTP/1.1\r\nHost: "+strings.TrimPrefix(srv.URL, "http://")+"\r\n"+
		"Authorization: Bearer "+token+"\r\nContent-Type: application/json\r\nContent-Length: 100\r\n\r\n{\"jsonrpc\"")
	require.NoError(t, err)
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(20*time.Second)))
	res, err := http.ReadResponse(bufio.NewReader(conn), nil)
	require.NoError(t, err, "no answer to a body that never came")
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	assert.Equal(t, http.StatusBadRequest, res.StatusCode, "%s", body)
	assert.Contains(t, string(body), "The request body arrived too slowly")
	assert.Zero(t, p.calls.Load(), "the MCP server never saw it")
}
