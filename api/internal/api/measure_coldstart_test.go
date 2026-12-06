//go:build measure

// TestMeasureFirstRequestAfterIdle measures what each front door's first
// request answers, and when, while the database wakes from a suspended
// compute: the server's own limits, the production ones, against a proxy
// (testdb.Proxy) that holds every new connection's first bytes until a
// fixed time after the first connection it held, as Neon's proxy holds a
// connection while it wakes the compute. Each request is the first after
// idle: a new server, with a new pool holding no connection and an empty
// user cache, for a person who already has a Gray user. The second request
// is the same request again at once, which is what a client's retry finds.
// The server design's 5.3, "Waking the database", records the results.
//
// It takes about four minutes. From api/:
//
//	go test -tags measure -count=1 -run '^TestMeasureFirstRequestAfterIdle$' -v ./internal/api/
package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/api"
	"github.com/eswan18/gray/api/internal/auth"
	"github.com/eswan18/gray/api/internal/auth/idptest"
	"github.com/eswan18/gray/api/internal/db"
	"github.com/eswan18/gray/api/internal/ops"
	"github.com/eswan18/gray/api/internal/testdb"
)

func TestMeasureFirstRequestAfterIdle(t *testing.T) {
	e := newEnvNoServer(t)
	warm := api.Handler(ops.New(e.pool), auth.New(e.cfg, e.pool, nil), e.pool, e.cfg)
	proxy := testdb.NewProxy(t, e.tdb.AppURL)

	type door struct {
		name string
		// person signs a new person up through the warm server and
		// returns the request their client sends first.
		person func() func() *http.Request
	}
	doors := []door{
		{"MCP tool call (get_overview)", func() func() *http.Request {
			token := e.idp.MCPToken(mcpResource, idptest.NewSub(), "gray:read")
			req := func() *http.Request {
				return mcpRequest(token, `{"jsonrpc":"2.0","id":1,"method":"tools/call",
					"params":{"name":"get_overview","arguments":{"per_section":0}}}`)
			}
			resp := serveWith(t, warm, req())
			require.Equal(t, http.StatusOK, resp.Code, "%s", resp.Body)
			return req
		}},
		{"web: cookie GET /api/v1/me", func() func() *http.Request {
			c := e.sessionClient()
			require.Equal(t, http.StatusOK, serveWith(t, warm, c.newRequest(http.MethodGet, "/api/v1/me", nil)).Code)
			return func() *http.Request { return c.newRequest(http.MethodGet, "/api/v1/me", nil) }
		}},
		{"CLI: bearer GET /api/v1/me", func() func() *http.Request {
			c := e.user()
			require.Equal(t, http.StatusOK, serveWith(t, warm, c.newRequest(http.MethodGet, "/api/v1/me", nil)).Code)
			return func() *http.Request { return c.newRequest(http.MethodGet, "/api/v1/me", nil) }
		}},
	}
	var rows []string
	for _, d := range doors {
		// 30 s is a database that does not wake within a request's
		// deadline: one that is down, to the server.
		for _, hold := range []time.Duration{2 * time.Second, 4 * time.Second, 6 * time.Second, 8 * time.Second,
			30 * time.Second} {
			first := d.person()
			pool, err := db.Open(context.Background(), proxy.URL(e.tdb.AppURL))
			require.NoError(t, err)
			cold := api.Handler(ops.New(pool), auth.New(e.cfg, pool, nil), pool, e.cfg)
			proxy.SleepFor(hold)
			start := time.Now()
			got := outcome(serveWith(t, cold, first()))
			took := time.Since(start)
			start = time.Now()
			again := outcome(serveWith(t, cold, first()))
			tookAgain := time.Since(start)
			proxy.Wake()
			pool.Close()
			row := fmt.Sprintf("| %s | %s | %s | %.1f s | %s | %.1f s |", d.name, hold, got, took.Seconds(), again,
				tookAgain.Seconds())
			t.Log(row)
			rows = append(rows, row)
		}
	}
	t.Log("\n| Front door | Wake | First request | Took | At once again | Took |\n|---|---|---|---|---|---|\n" +
		strings.Join(rows, "\n"))
}

// outcome is what a response says, in a few words: its status and code, or
// for a tool call whether the tool succeeded and, if not, its text.
func outcome(resp *response) string {
	if resp.Code >= 400 {
		var env envelope
		_ = json.Unmarshal(resp.Body, &env)
		retry := ""
		if v := resp.Header.Get("Retry-After"); v != "" {
			retry = ", Retry-After " + v
		}
		return fmt.Sprintf("%d %s%s", resp.Code, env.Error.Code, retry)
	}
	var msg struct {
		Result *struct {
			IsError bool `json:"isError"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	if err := json.Unmarshal(resp.Body, &msg); err != nil || msg.Result == nil {
		return fmt.Sprintf("%d", resp.Code)
	}
	if !msg.Result.IsError {
		return fmt.Sprintf("%d, the tool succeeded", resp.Code)
	}
	text := ""
	if len(msg.Result.Content) > 0 {
		text = msg.Result.Content[0].Text
	}
	return fmt.Sprintf("%d, tool error %q", resp.Code, text)
}
