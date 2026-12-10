package api

import (
	"net/http"
	"time"

	"github.com/eswan18/gray/api/internal/auth"
	"github.com/eswan18/gray/api/internal/config"
)

// The bounds on the requests in flight on the User routes (api/CLAUDE.md,
// "Server"). Every such request holds at most one pooled database
// connection at a time, and takes its slot before it touches the database,
// so:
//
//   - one user holds at most maxRequestsPerUser connections, however many
//     requests they send at once;
//   - all users together hold at most the pool's size less reservedConns,
//     kept back from every request, and less auth.MaxUserLookups, the
//     connections sign-in's lookups of users may hold (they come before a
//     request has a caller, so they take no slot): so however busy users
//     are, the pool keeps connections none of their requests can take.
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

// A request's body is read before it takes its slot (httpx.BodyBuffer), so
// that a client sending its body slowly holds no slot: at most
// maxBodiesPerUser bodies at once per user, so at most that many times
// httpx.MaxBodyBytes of a user's bodies in memory, each within
// bodyReadTimeout. The timeout matches requestWait: a request spends at
// most 2 seconds on each wait before it does any work, well inside its
// 10-second deadline, and 2 seconds is still ample for the bodies Gray
// takes, whose largest real one, a 20,000-character description, is under
// 100 KB, under half a megabit a second; even a whole MiB needs only about
// four.
const (
	maxBodiesPerUser = 4
	bodyReadTimeout  = 2 * time.Second
)

// userRequestSlots is how many User requests may be in flight at once in
// all: the pool's size, from the same DATABASE_MAX_CONNS that sizes it,
// less reservedConns and auth.MaxUserLookups; 4 for the smallest pool
// config allows, 8 for the default. A Config that does not set it has the
// default pool.
func userRequestSlots(cfg config.Config) int {
	conns := cfg.DatabaseMaxConns
	if conns == 0 {
		conns = config.DefaultDatabaseMaxConns
	}
	return conns - reservedConns - auth.MaxUserLookups
}

// mcpKey is the request's MCP caller, which auth.MCPGate has made sure of,
// as the body buffer counts it: by the token's subject, one person.
func mcpKey(r *http.Request) (string, bool) {
	c, ok := auth.MCPClaimsFrom(r.Context())
	if !ok {
		return "", false
	}
	return c.Sub.String(), true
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

// applicantKey is the request's applicant, which auth.ApplicantGate has
// made sure of, as the body buffer and the request limiter count it: by
// identity account, which may have no Gray user, kept apart from the Gray
// user ids callerKey gives.
func applicantKey(r *http.Request) (string, bool) {
	a, ok := auth.ApplicantFrom(r.Context())
	if !ok {
		return "", false
	}
	return "account:" + a.Sub.String(), true
}
