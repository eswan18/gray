package api

import (
	"net/http"
	"time"

	"github.com/eswan18/gray/api/internal/auth"
	"github.com/eswan18/gray/api/internal/config"
)

// The bounds on the requests in flight on the User routes (design section
// 5.3, "Requests in flight"). Every such request holds at most one pooled database connection at
// a time, and takes its slot before it touches the database, so:
//
//   - one user holds at most maxRequestsPerUser connections, however many
//     requests they send at once;
//   - all users together hold at most the pool's size less reservedConns,
//     so that GET /api/health and sign-in, which take no slot, always find
//     a connection, and the readiness probe does not fail because one user
//     is busy.
//
// A request that finds no slot waits at most requestWait, within its
// 10-second deadline, and is then BUSY. A task list that runs a filter also
// takes its turn of the filter limiter (internal/ops), after its slot and
// with no connection held: always in that order, so the two cannot wait on
// each other, and the turn is no extra connection.
const (
	maxRequestsPerUser = 4
	reservedConns      = 2
	requestWait        = 2 * time.Second
)

// userRequestSlots is how many User requests may be in flight at once in
// all: the pool's size, from the same DATABASE_MAX_CONNS that sizes it,
// less reservedConns. A Config that does not set it has the default pool.
func userRequestSlots(cfg config.Config) int {
	conns := cfg.DatabaseMaxConns
	if conns == 0 {
		conns = config.DefaultDatabaseMaxConns
	}
	return conns - reservedConns
}

// callerKey is the request's caller, which auth.Require has made sure of,
// as the request limiter counts it: by Gray user, whatever the credential.
func callerKey(r *http.Request) (string, bool) {
	c, ok := auth.CallerFrom(r.Context())
	if !ok {
		return "", false
	}
	return c.UserID.String(), true
}
