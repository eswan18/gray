package api

import (
	"net/http"

	"github.com/eswan18/gray/api/internal/httpx"
)

// liveStatus is GET /api/live's answer.
type liveStatus struct {
	Status string `json:"status"`
}

// live is GET /api/live, the server's one probe: 200 {"status":"ok"}
// whenever the process can answer at all. It touches neither the database
// nor the pool, so a database outage never restarts the server, which
// would then refuse to start until the database came back, and no probe or
// uptime check keeps Neon's compute awake. The server listens only once
// its start-up checks of the database have passed, so one that answers had
// a reachable, migrated and checked database when it started. It needs no
// caller and takes any query string, such as an uptime checker's
// cache-buster.
func (s *server) live() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpx.WriteJSONFor(w, r, http.StatusOK, liveStatus{Status: "ok"})
	})
}
