package testdb

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	appdb "github.com/eswan18/gray/api/internal/db"
)

// The plan checks: whether a statement may read another user's rows, read
// from the plan Postgres chose for it. internal/store's and internal/auth's
// tests hold every statement the server sends to them, and every statement
// those run inside functions and triggers, which EXPLAIN does not show.

// ExplainNested makes every connection to db opened from now on report the
// plan of each statement it runs, as a NOTICE, through auto_explain: the
// statements a function or a trigger runs included, such as a SECURITY
// DEFINER function's body, a trigger's queries and a foreign key's checks.
// Connections already open are unchanged, and a pool that sets no OnNotice
// ignores the notices. It sets this database's settings, as the superuser,
// and changes no role.
func (db *DB) ExplainNested(t testing.TB) {
	t.Helper()
	u, err := url.Parse(db.OwnerURL)
	if err != nil {
		t.Fatalf("testdb: parse the owner's URL: %v", err)
	}
	name := pgx.Identifier{strings.TrimPrefix(u.Path, "/")}.Sanitize()
	var sql strings.Builder
	// Loaded here first, so that the settings below are known ones.
	sql.WriteString(`LOAD 'auto_explain';`)
	for _, setting := range []string{
		`session_preload_libraries = 'auto_explain'`,
		`auto_explain.log_min_duration = 0`,
		`auto_explain.log_nested_statements = on`,
		`auto_explain.log_format = json`,
		`auto_explain.log_verbose = on`,
		`auto_explain.log_level = notice`,
	} {
		fmt.Fprintf(&sql, `ALTER DATABASE %s SET %s;`, name, setting)
	}
	if err := getCluster(t).superExec(context.Background(), sql.String()); err != nil {
		t.Fatalf("testdb: turn auto_explain on: %v", err)
	}
}

// Reported is a plan a connection reported (ExplainNested): the statement's
// text and its plan's root, as EXPLAIN (VERBOSE, FORMAT JSON) gives it.
type Reported struct {
	Query string
	Root  map[string]any
}

// Sent is a statement a RecordingPool sent: its text and its arguments.
type Sent struct {
	SQL  string
	Args []any
}

// Recorder keeps, while it is on, the statements a RecordingPool sends and
// the plans its connections report.
type Recorder struct {
	mu       sync.Mutex
	on       bool
	sent     []Sent
	reported []Reported
	unread   []string
}

// Start forgets what the recorder kept and turns it on.
func (r *Recorder) Start() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.on, r.sent, r.reported, r.unread = true, nil, nil, nil
}

// Stop turns the recorder off and returns what it kept since Start: the
// statements sent, but BEGIN, COMMIT and ROLLBACK, and the plans reported.
// It fails the test if a report could not be read.
func (r *Recorder) Stop(t testing.TB) ([]Sent, []Reported) {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	r.on = false
	for _, n := range r.unread {
		t.Errorf("testdb: a plan report that does not read as auto_explain's JSON: %s", n)
	}
	return r.sent, r.reported
}

// TraceQueryStart keeps the statement.
func (r *Recorder) TraceQueryStart(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	r.mu.Lock()
	defer r.mu.Unlock()
	upper := strings.ToUpper(strings.TrimSpace(d.SQL))
	if r.on && !strings.HasPrefix(upper, "BEGIN") && !strings.HasPrefix(upper, "COMMIT") &&
		!(strings.HasPrefix(upper, "ROLLBACK") && !strings.HasPrefix(upper, "ROLLBACK TO")) {
		r.sent = append(r.sent, Sent{SQL: d.SQL, Args: d.Args})
	}
	return ctx
}

// TraceQueryEnd does nothing.
func (r *Recorder) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// notice keeps a plan auto_explain reported. Its message is "duration: ...
// ms  plan:" and, on the next line, the plan in JSON.
func (r *Recorder) notice(_ *pgconn.PgConn, n *pgconn.Notice) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.on || !strings.HasPrefix(n.Message, "duration: ") {
		return
	}
	var report struct {
		Query string         `json:"Query Text"`
		Plan  map[string]any `json:"Plan"`
	}
	_, plan, ok := strings.Cut(n.Message, "plan:\n")
	if !ok || json.Unmarshal([]byte(plan), &report) != nil || report.Plan == nil {
		r.unread = append(r.unread, n.Message)
		return
	}
	r.reported = append(r.reported, Reported{Query: report.Query, Root: report.Plan})
}

// RecordingPool is a pool of gray_app connections to db in exec mode, as
// db.Open's, whose statements, and whose reported plans after
// ExplainNested, rec keeps.
func (db *DB) RecordingPool(t testing.TB, rec *Recorder) *appdb.Pool {
	t.Helper()
	cfg, err := pgxpool.ParseConfig(db.AppURL)
	if err != nil {
		t.Fatalf("testdb: parse the app's URL: %v", err)
	}
	cfg.MaxConns = 2
	cfg.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeExec
	cfg.ConnConfig.Tracer = rec
	cfg.ConnConfig.OnNotice = rec.notice
	// As db.Open's: in exec mode pgx cannot encode a []uuid.UUID alone.
	cfg.AfterConnect = func(_ context.Context, conn *pgx.Conn) error {
		conn.TypeMap().RegisterDefaultPgType(uuid.UUID{}, "uuid")
		conn.TypeMap().RegisterDefaultPgType([]uuid.UUID{}, "_uuid")
		return nil
	}
	raw, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatalf("testdb: open a recording pool: %v", err)
	}
	t.Cleanup(raw.Close)
	return appdb.FromPgxPool(raw)
}

// LeadingColumns maps each index of schema gray to the name of its leading
// column.
func (db *DB) LeadingColumns(t testing.TB) map[string]string {
	t.Helper()
	rows, err := db.Owner.Query(context.Background(), `
		SELECT c.relname, a.attname FROM pg_index i
		JOIN pg_class c ON c.oid = i.indexrelid
		JOIN pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = i.indkey[0]
		WHERE c.relnamespace = 'gray'::regnamespace`)
	if err != nil {
		t.Fatalf("testdb: read the indexes of gray: %v", err)
	}
	lead, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) ([2]string, error) {
		var pair [2]string
		err := row.Scan(&pair[0], &pair[1])
		return pair, err
	})
	if err != nil || len(lead) == 0 {
		t.Fatalf("testdb: read the indexes of gray: %v (%d indexes)", err, len(lead))
	}
	out := map[string]string{}
	for _, pair := range lead {
		out[pair[0]] = pair[1]
	}
	return out
}

// Relations names, schema-qualified, the relation of every node of the plan
// whose root is root that reads or writes one, in the order met. The plan is
// EXPLAIN (VERBOSE, FORMAT JSON)'s.
func Relations(root map[string]any) []string {
	var out []string
	walkPlan(root, func(n map[string]any) {
		if rel, ok := n["Relation Name"].(string); ok {
			out = append(out, fmt.Sprintf("%v.%s", n["Schema"], rel))
		}
	})
	return out
}

// walkPlan calls fn on every node of a plan, InitPlans and SubPlans
// included.
func walkPlan(n map[string]any, fn func(n map[string]any)) {
	fn(n)
	children, _ := n["Plans"].([]any)
	for _, c := range children {
		if m, ok := c.(map[string]any); ok {
			walkPlan(m, fn)
		}
	}
}

// LeadingWalks names each scan in the plan whose root is root that may read
// rows or index entries of other users: a sequential scan of a table of
// gray, or a scan of one of its indexes whose condition bounds no leading
// column by equality, such as an index scan with no condition, which reads
// the index whole, or one with a condition on a later column only, which
// skips through it or reads it whole (lead maps an index to its leading
// column, LeadingColumns). The plan is EXPLAIN (VERBOSE, FORMAT JSON)'s.
func LeadingWalks(root map[string]any, lead map[string]string) []string {
	var found []string
	walkPlan(root, func(n map[string]any) {
		typ, _ := n["Node Type"].(string)
		if typ == "Seq Scan" && n["Schema"] == "gray" {
			found = append(found, fmt.Sprintf("a sequential scan of gray.%v", n["Relation Name"]))
			return
		}
		index, _ := n["Index Name"].(string)
		column, ok := lead[index]
		if !ok {
			return
		}
		cond, _ := n["Index Cond"].(string)
		if !regexp.MustCompile(`(^|[^\w.])(\w+\.)?` + regexp.QuoteMeta(column) + ` = `).MatchString(cond) {
			found = append(found, fmt.Sprintf("%s using %s, whose leading column is %s, on %q", typ, index, column, cond))
		}
	})
	return found
}
