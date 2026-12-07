package api_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/api"
	"github.com/eswan18/gray/api/internal/auth"
	"github.com/eswan18/gray/api/internal/config"
	"github.com/eswan18/gray/api/internal/db"
	"github.com/eswan18/gray/api/internal/ops"
)

// unreachable is a pool whose database cannot be reached: nothing listens
// at its address. Its password is made at run time, as every test's is.
func unreachable(t *testing.T) *db.Pool {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := ln.Addr().String()
	require.NoError(t, ln.Close())
	b := make([]byte, 8)
	_, err = rand.Read(b)
	require.NoError(t, err)
	pool, err := db.Open(context.Background(), fmt.Sprintf("postgres://gray_app:%s@%s/gray?sslmode=disable", hex.EncodeToString(b), addr))
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	return pool
}

func probeConfig() config.Config {
	return config.Config{AppBaseURL: appBase, Env: "test", DatabaseMaxConns: config.DefaultDatabaseMaxConns}
}

// GET /api/live answers 200 with no database at all: a liveness probe must
// not restart the server while the database is down, and serve refuses to
// start while it is unreachable. It uses no pooled connection either: one
// pool cannot reach its database, and the other is closed.
func TestLiveNeedsNoDatabase(t *testing.T) {
	cfg := probeConfig()
	pool := unreachable(t)
	closed := unreachable(t)
	closed.Close()
	for _, p := range []*db.Pool{pool, closed} {
		h := api.Handler(ops.New(p), auth.New(cfg, p, nil), cfg)
		for _, target := range []string{"/api/live", "/api/live?_=123"} {
			resp := serveWith(t, h, httptest.NewRequest(http.MethodGet, appBase+target, nil))
			require.Equal(t, http.StatusOK, resp.Code, "%s", resp.Body)
			assert.JSONEq(t, `{"status":"ok"}`, string(resp.Body))
		}
	}
}

// GET /api/live is the only probe, and no route pings the database
// without a caller: /api/health answers as any path the server does not
// have does, the JSON 404, whatever its query string.
func TestThereIsNoHealthRoute(t *testing.T) {
	cfg := probeConfig()
	pool := unreachable(t)
	h := api.Handler(ops.New(pool), auth.New(cfg, pool, nil), cfg)
	unknown := serveWith(t, h, httptest.NewRequest(http.MethodGet, appBase+"/api/nothing-here", nil))
	unknown.requireError(t, http.StatusNotFound, "NOT_FOUND")
	for _, target := range []string{"/api/health", "/api/health?_=1700000000"} {
		resp := serveWith(t, h, httptest.NewRequest(http.MethodGet, appBase+target, nil))
		resp.requireError(t, http.StatusNotFound, "NOT_FOUND")
		assert.Equal(t, string(unknown.Body), string(resp.Body), target)
		assert.Equal(t, unknown.Header.Get("Content-Type"), resp.Header.Get("Content-Type"), target)
	}
}
