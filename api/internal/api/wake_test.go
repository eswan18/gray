package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/api"
	"github.com/eswan18/gray/api/internal/auth"
	"github.com/eswan18/gray/api/internal/auth/idptest"
	"github.com/eswan18/gray/api/internal/db"
	"github.com/eswan18/gray/api/internal/ops"
	"github.com/eswan18/gray/api/internal/testdb"
)

// The first request after a quiet spell, through the real handler, while
// the database wakes from suspension (server design 5.3, "Waking the
// database"): testdb.Proxy holds every new connection while it sleeps, as
// Neon's proxy holds one while it wakes the compute. Every test wakes it at
// a step it chooses, or not at all; what runs out of time is a connection's
// connect_timeout, set short where a test needs the database not to answer
// in time, never a race with a limit.

// hang bounds a wait only a bug reaches.
const hang = time.Minute

// coldPool is a pool on e's database through a proxy, asleep, with no
// connection yet, whose connections may take connectSeconds to open.
func coldPool(t *testing.T, e *env, connectSeconds int) (*db.Pool, *testdb.Proxy) {
	t.Helper()
	proxy := testdb.NewProxy(t, e.tdb.AppURL)
	u, err := url.Parse(proxy.URL(e.tdb.AppURL))
	require.NoError(t, err)
	q := u.Query()
	q.Set("connect_timeout", strconv.Itoa(connectSeconds))
	u.RawQuery = q.Encode()
	pool, err := db.Open(context.Background(), u.String())
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	proxy.Sleep()
	return pool, proxy
}

// door is a front door: how a new person's client sends its first request.
type door struct {
	name    string
	request func(e *env) func() *http.Request
}

var doors = []door{
	{"CLI", func(e *env) func() *http.Request {
		c := e.user()
		return func() *http.Request { return c.newRequest(http.MethodGet, "/api/v1/me", nil) }
	}},
	{"web", func(e *env) func() *http.Request {
		c := e.sessionClient()
		return func() *http.Request { return c.newRequest(http.MethodGet, "/api/v1/me", nil) }
	}},
	{"MCP", func(e *env) func() *http.Request {
		token := e.idp.MCPToken(mcpResource, idptest.NewSub(), "gray:read gray:write")
		return func() *http.Request {
			return mcpRequest(token, `{"jsonrpc":"2.0","id":1,"method":"tools/call",
				"params":{"name":"get_overview","arguments":{"per_section":0}}}`)
		}
	}},
}

// toolResult is a tool call's answer: whether the tool failed, and its
// text when it did.
func toolResult(t *testing.T, resp *response) (failed bool, text string) {
	t.Helper()
	require.Equal(t, http.StatusOK, resp.Code, "%s", resp.Body)
	var msg struct {
		Result struct {
			IsError bool `json:"isError"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	require.NoError(t, json.Unmarshal(resp.Body, &msg), "%s", resp.Body)
	if len(msg.Result.Content) > 0 {
		text = msg.Result.Content[0].Text
	}
	return msg.Result.IsError, text
}

// succeeded requires resp to be its door's success.
func succeeded(t *testing.T, d door, resp *response) {
	t.Helper()
	if d.name == "MCP" {
		failed, text := toolResult(t, resp)
		assert.False(t, failed, text)
		return
	}
	assert.Equal(t, http.StatusOK, resp.Code, "%s", resp.Body)
}

// serveAsync serves req on h in a goroutine; the response comes on the
// channel.
func serveAsync(t *testing.T, h http.Handler, req *http.Request) <-chan *response {
	done := make(chan *response, 1)
	go func() { done <- serveWith(t, h, req) }()
	return done
}

func await(t *testing.T, done <-chan *response) *response {
	t.Helper()
	select {
	case resp := <-done:
		return resp
	case <-time.After(hang):
		t.Fatal("never answered")
		return nil
	}
}

// Through every front door, the first request after a quiet spell waits
// for the database to wake, and succeeds.
func TestTheFirstRequestThroughEachDoorWaitsForTheDatabase(t *testing.T) {
	e := newEnvNoServer(t)
	for _, d := range doors {
		t.Run(d.name, func(t *testing.T) {
			pool, proxy := coldPool(t, e, int(hang/time.Second))
			h := api.Handler(ops.New(pool), auth.New(e.cfg, pool, nil), pool, e.cfg)
			done := serveAsync(t, h, d.request(e)())
			proxy.WaitFor(t, hang, "a connection held", func(s testdb.ProxyStats) bool { return s.Held >= 1 })
			proxy.Wake()
			succeeded(t, d, await(t, done))
		})
	}
}

// Through every front door, a first request whose user lookup the database
// does not answer in time is TIMEOUT with Retry-After, which the CLI and
// the web app send again once, never DATABASE_ERROR; to an MCP client, a
// tool error saying that nothing was done and the call may be made again.
// The request did nothing, so once the database has woken the same request
// succeeds.
func TestAFirstRequestTheDatabaseDoesNotAnswerInTimeIsTimeout(t *testing.T) {
	e := newEnvNoServer(t)
	for _, d := range doors {
		t.Run(d.name, func(t *testing.T) {
			pool, proxy := coldPool(t, e, 1)
			h := api.Handler(ops.New(pool), auth.New(e.cfg, pool, nil), pool, e.cfg)
			request := d.request(e)
			resp := serveWith(t, h, request())
			if d.name == "MCP" {
				failed, text := toolResult(t, resp)
				assert.True(t, failed)
				assert.Contains(t, text, "did not answer in time")
				assert.Contains(t, text, "Nothing was done")
				assert.NotContains(t, text, "may or may not")
			} else {
				resp.requireError(t, http.StatusServiceUnavailable, "TIMEOUT",
					"The database did not answer in time; try again in a moment")
				assert.Equal(t, "1", resp.Header.Get("Retry-After"))
			}
			proxy.Wake()
			succeeded(t, d, serveWith(t, h, request()))
		})
	}
}

// A request whose own transaction the database does not answer in time,
// after its user was found, is TIMEOUT with Retry-After too; to an MCP
// client a read could not answer, and a write's change may or may not
// have been made, since an operation's later transaction can follow one
// that wrote. Woken, the database answers the next.
func TestARequestsOwnTransactionTheDatabaseDoesNotAnswerInTimeIsTimeout(t *testing.T) {
	e := newEnvNoServer(t)
	for _, d := range doors {
		t.Run(d.name, func(t *testing.T) {
			// Sign-in looks the user up on the warm pool; the operation's
			// transactions go through the proxy.
			pool, proxy := coldPool(t, e, 1)
			h := api.Handler(ops.New(pool), auth.New(e.cfg, e.pool, nil), e.pool, e.cfg)
			request := d.request(e)
			resp := serveWith(t, h, request())
			if d.name == "MCP" {
				failed, text := toolResult(t, resp)
				assert.True(t, failed)
				assert.Equal(t, "Gray could not answer just now; try again in a moment", text)
			} else {
				resp.requireError(t, http.StatusServiceUnavailable, "TIMEOUT")
				assert.Equal(t, "1", resp.Header.Get("Retry-After"))
			}
			proxy.Wake()
			succeeded(t, d, serveWith(t, h, request()))
		})
	}

	t.Run("an MCP write", func(t *testing.T) {
		pool, _ := coldPool(t, e, 1)
		h := api.Handler(ops.New(pool), auth.New(e.cfg, e.pool, nil), e.pool, e.cfg)
		token := e.idp.MCPToken(mcpResource, idptest.NewSub(), "gray:write")
		failed, text := toolResult(t, serveWith(t, h, mcpRequest(token, `{"jsonrpc":"2.0","id":1,"method":"tools/call",
			"params":{"name":"add_task","arguments":{"title":"after a quiet spell"}}}`)))
		assert.True(t, failed)
		assert.Contains(t, text, "may or may not have been made")
	})
}
