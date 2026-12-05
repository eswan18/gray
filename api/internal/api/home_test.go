package api_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/webwire"
)

// homePath is the web app's home screen, outside /api/v1: the web app's
// own route, not the public API (web design 8.2).
const homePath = "/api/internal/home"

// GET /api/internal/home is a user route like any other: a browser session
// and a bearer token with gray:read both read it, nobody else does, and it
// takes no query string. serve checks what every answer holds, no-store
// among it.
func TestHomeRoute(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	browser := e.sessionClient()
	keys := func(h webwire.Home) []string {
		var out []string
		for _, s := range h.Sections {
			out = append(out, s.Key)
		}
		return out
	}

	home := exactly[webwire.Home](t, browser.do(http.MethodGet, homePath, nil))
	assert.Equal(t, []string{"overdue", "today", "ready", "coming_up"}, keys(home))
	assert.Equal(t, browser.me(t).Today, home.Today)
	assert.Equal(t, "no-store", browser.do(http.MethodGet, homePath, nil).Header.Get("Cache-Control"))

	reader := e.bearerClient("gray:read")
	home = exactly[webwire.Home](t, reader.do(http.MethodGet, homePath, nil))
	require.Len(t, home.Sections, 4)

	browser.do(http.MethodGet, homePath+"?x=1", nil).requireError(t, http.StatusBadRequest, "VALIDATION_ERROR")
	e.anon().do(http.MethodGet, homePath, nil).requireError(t, http.StatusUnauthorized, "UNAUTHORIZED")
	e.bearerClient("gray:write").do(http.MethodGet, homePath, nil).requireError(t, http.StatusForbidden, "UNAUTHORIZED")
}
