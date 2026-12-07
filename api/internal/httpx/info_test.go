package httpx_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/eswan18/gray/api/internal/httpx"
)

// The route and the account noted inside a request reach what Recover
// logs outside it, so that a panic's report names its route, never its
// path.
func TestRouteAndAccountReachRecover(t *testing.T) {
	var seen context.Context
	inner := httpx.Routed("POST /api/v1/tasks/{ref}/complete", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpx.NoteAccount(r.Context(), "tag-1")
		seen = r.Context()
		w.WriteHeader(http.StatusNoContent)
	}))
	h := httpx.Recover(httpx.RequestID(httpx.Logging(inner)))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("POST", "/api/v1/tasks/abc/complete", nil))
	assert.Equal(t, "POST /api/v1/tasks/{ref}/complete", httpx.RouteFrom(seen))
	assert.Equal(t, "tag-1", httpx.AccountFrom(seen))

	// Outside both middlewares nothing is noted, and nothing fails.
	ctx := context.Background()
	httpx.NoteAccount(ctx, "tag")
	assert.Empty(t, httpx.RouteFrom(ctx))
	assert.Empty(t, httpx.AccountFrom(ctx))
}
