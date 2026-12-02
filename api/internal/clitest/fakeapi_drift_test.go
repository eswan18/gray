// Package clitest runs the command-line client against the real server: its
// handler in-process, a test database and the stub identity. Nothing
// imports it.
package clitest

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/api"
	"github.com/eswan18/gray/api/internal/auth"
	"github.com/eswan18/gray/api/internal/auth/idptest"
	"github.com/eswan18/gray/api/internal/cli/fakeapi"
	"github.com/eswan18/gray/api/internal/config"
	"github.com/eswan18/gray/api/internal/db"
	"github.com/eswan18/gray/api/internal/ops"
	"github.com/eswan18/gray/api/internal/testdb"
)

// TestFakeAPIAgreesWithTheServer sends every fakeapi.Probes request to the
// real handler and holds its answer to the probe: the status, the envelope
// and the headers named. fakeapi's own test holds the fake to the same
// table, so the fake answers these requests as the server does. Task 5's
// harness may take over the server's construction here.
func TestFakeAPIAgreesWithTheServer(t *testing.T) {
	tdb := testdb.Fresh(t)
	idp := idptest.New(t)
	cfg := config.Config{AppBaseURL: "https://gray.test", Env: "test", CLIClientID: "gray-cli", LogLevel: "info",
		DatabaseMaxConns: config.DefaultDatabaseMaxConns, AllowedUserIDs: []uuid.UUID{}}
	idp.Configure(&cfg)
	pool, err := db.Open(context.Background(), tdb.AppURL)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	srv := httptest.NewServer(api.Handler(ops.New(pool), auth.New(cfg, pool, nil), pool, cfg))
	defer srv.Close()
	token := idp.BearerToken(idptest.NewSub(), "gray:read gray:write")

	for _, p := range fakeapi.Probes() {
		t.Run(p.Name, func(t *testing.T) {
			var body io.Reader
			if p.Body != "" {
				body = strings.NewReader(p.Body)
			}
			req, err := http.NewRequestWithContext(context.Background(), p.Method, srv.URL+p.Target, body)
			require.NoError(t, err)
			req.Header = p.HeaderWith(token)
			resp, err := srv.Client().Do(req)
			require.NoError(t, err)
			defer resp.Body.Close()
			got, err := io.ReadAll(resp.Body)
			require.NoError(t, err)

			assert.Equal(t, p.Status, resp.StatusCode, "%s: %s", p.Source, got)
			for k, v := range p.Headers {
				assert.Equal(t, v, resp.Header.Get(k), "%s (%s)", k, p.Source)
			}
			if p.Code == "" {
				return
			}
			var e struct {
				Error struct {
					Code    string              `json:"code"`
					Message string              `json:"message"`
					Fields  map[string][]string `json:"fields"`
				} `json:"error"`
			}
			require.NoError(t, json.Unmarshal(got, &e), "%s", got)
			assert.Equal(t, p.Code, e.Error.Code, p.Source)
			assert.Equal(t, p.Message, e.Error.Message, p.Source)
			assert.Equal(t, p.Fields, e.Error.Fields, p.Source)
		})
	}
}
