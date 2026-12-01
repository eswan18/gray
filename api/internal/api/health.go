package api

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/eswan18/gray/api/internal/httpx"
)

const (
	// healthTTL is how long one answer of the database is shared, so that
	// GET /api/health, which anyone may call as often as they like, costs
	// the pool at most one ping a second.
	healthTTL = time.Second
	// healthTimeout bounds one ping.
	healthTimeout = 2 * time.Second
)

// healthCheck asks the database whether it answers, at most once a
// healthTTL; callers in between share the last answer, and callers that
// arrive during a ping wait for it.
type healthCheck struct {
	db  Pinger
	now func() time.Time

	mu sync.Mutex
	at time.Time
	ok bool
}

func newHealthCheck(db Pinger) *healthCheck {
	return &healthCheck{db: db, now: time.Now}
}

// check reports whether the database answered a ping. The ping does not
// end with ctx: its answer is shared, so one caller going away must not
// make it a failure for the others.
func (h *healthCheck) check(ctx context.Context) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.at.IsZero() && h.now().Sub(h.at) < healthTTL {
		return h.ok
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), healthTimeout)
	defer cancel()
	h.ok = h.db.Ping(ctx) == nil
	h.at = h.now()
	return h.ok
}

// healthStatus is GET /api/health's answer when the database answers.
type healthStatus struct {
	Status string `json:"status"`
}

// health is GET /api/health: 200 {"status":"ok"} when the database
// answers, and otherwise 503 with the error envelope. It needs no caller.
func (s *server) health() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := noQuery(r); err != nil {
			writeError(w, r, err)
			return
		}
		if !s.healthCheck.check(r.Context()) {
			httpx.WriteError(w, r, &httpx.Error{Status: http.StatusServiceUnavailable, Code: httpx.CodeDatabase,
				Message: "The database is not answering"})
			return
		}
		httpx.WriteJSONFor(w, r, http.StatusOK, healthStatus{Status: "ok"})
	})
}
