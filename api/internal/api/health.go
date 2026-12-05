package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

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

// poolStats is what *db.Pool also has: the pool's counts, which a failed
// health check logs, so that a full pool can be told from a database that
// does not answer.
type poolStats interface {
	Stats() (acquired, idle, max int32)
}

// check reports whether the database answered a ping. The ping does not
// end with ctx: its answer is shared, so one caller going away must not
// make it a failure for the others. A failed ping is logged at WARN, so at
// most once a healthTTL, with the pool's counts; the pool's errors name the
// host, user and database, never the password or the connection string.
func (h *healthCheck) check(ctx context.Context) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.at.IsZero() && h.now().Sub(h.at) < healthTTL {
		return h.ok
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), healthTimeout)
	defer cancel()
	err := h.db.Ping(ctx)
	if err != nil {
		attrs := pingErrorAttrs(err)
		if p, ok := h.db.(poolStats); ok {
			acquired, idle, max := p.Stats()
			attrs = append(attrs, "pool_acquired", acquired, "pool_idle", idle, "pool_max", max)
		}
		slog.WarnContext(ctx, "api: the database did not answer the health check", attrs...)
	}
	h.ok = err == nil
	h.at = h.now()
	return h.ok
}

// pingErrorAttrs are the log attributes of a failed ping: a Postgres error
// by its SQLSTATE, constraint, table, schema, column and routine, never by
// its message or detail, as every Postgres error the server logs (design
// 5.1). A ping reads no stored row, so its message could quote nothing of
// a user's; the rule has no exception all the same, since a rule with none
// is the one that is kept, and the SQLSTATE names each way a ping fails.
// The error's own text is logged with the Postgres error's cut out, and is
// left out if its message or detail would still show. Any other error,
// pgx's or the network's, is logged as it is. (internal/db's LogAttrs is
// the same, for the packages that may import it.)
func pingErrorAttrs(err error) []any {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return []any{"error", err}
	}
	text := strings.ReplaceAll(err.Error(), pgErr.Error(), "(Postgres error "+pgErr.Code+")")
	if pgErr.Message != "" && strings.Contains(text, pgErr.Message) ||
		pgErr.Detail != "" && strings.Contains(text, pgErr.Detail) {
		text = "(the error quotes Postgres's message, so is not logged)"
	}
	return []any{"sqlstate", pgErr.Code, "constraint", pgErr.ConstraintName, "table", pgErr.TableName,
		"schema", pgErr.SchemaName, "column", pgErr.ColumnName, "routine", pgErr.Routine, "error", text}
}

// healthStatus is GET /api/health's answer when the database answers.
type healthStatus struct {
	Status string `json:"status"`
}

// health is GET /api/health, the readiness probe: 200 {"status":"ok"} when
// the database answers, and otherwise 503 with the error envelope; 503 at
// once, without a ping, while the server is draining. It needs no caller,
// and takes any query string, such as an uptime checker's cache-buster.
func (s *server) health() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.draining != nil && s.draining() {
			httpx.WriteError(w, r, &httpx.Error{Status: http.StatusServiceUnavailable, Code: httpx.CodeUnknown,
				Message: "The server is shutting down"})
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

// live is GET /api/live, the liveness probe: 200 {"status":"ok"} whenever
// the process can answer at all. It touches neither the database nor the
// pool, so a database outage never restarts the server, which would then
// refuse to start until the database came back. It needs no caller and
// takes any query string.
func (s *server) live() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpx.WriteJSONFor(w, r, http.StatusOK, healthStatus{Status: "ok"})
	})
}
