package store

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/db"
	"github.com/eswan18/gray/api/internal/testdb"
	"github.com/eswan18/gray/api/wire"
)

// Every statement a request sends, the writes' included, reads a table of
// gray only through an index whose leading column it bounds by equality,
// in many small databases, where a table is a few pages and Postgres would
// sooner read a whole one than descend an index into it (membership
// design; the fix round's part B).

// smallDatabases is how many fresh small databases, in each statistics
// state, TestEveryStatementReadsOnlyTheCallersRows builds. A plan that
// walked another user's labels did so in 10 of 80 databases and, in other
// runs, in none or all of 20, so one database proves little.
const smallDatabases = 40

// errRollBack ends a transaction a test only looks into.
var errRollBack = errors.New("roll back")

// TestEveryStatementReadsOnlyTheCallersRows runs each kind of request the
// server makes, through the store's own functions, in a small database with
// another user's tasks, labels, links, comments and events beside the
// caller's, records every statement it sends, and replays them in order
// with EXPLAIN (ANALYZE): every scan of a table of gray must be an index
// scan bounded by an equality on its index's leading column (leadingWalks).
// The leading column's value is one of the caller's (a task's id, a
// project of the membership array, the current user) or a key the request
// names, so the scan reads none of another user's rows or index entries.
func TestEveryStatementReadsOnlyTheCallersRows(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	scanned := map[string]bool{}
	for _, analyzed := range []bool{false, true} {
		state := map[bool]string{false: "unanalyzed", true: "analyzed"}[analyzed]
		t.Run(state, func(t *testing.T) {
			for i := range smallDatabases {
				t.Run(fmt.Sprint(i), func(t *testing.T) {
					t.Parallel()
					s := buildShape(t, requestShapes[2].spec, analyzed)
					lead := leadingColumns(t, s.tdb)
					rec := &statementRecorder{}
					pool := recordingPool(t, s.tdb, rec)
					for _, r := range everyRequest(t, s) {
						rec.start()
						err := pool.WithUser(context.Background(), s.caller, func(tx pgx.Tx) error {
							if err := r.run(context.Background(), tx); err != nil {
								return err
							}
							return errRollBack
						})
						sent := rec.stop()
						require.ErrorIs(t, err, errRollBack, r.name)
						for _, root := range replay(t, s, sent) {
							for _, w := range leadingWalks(root, lead) {
								t.Errorf("%s, database %d: %s", r.name, i, w)
							}
							walkPlan(root, false, func(n map[string]any, _ bool) {
								if rel, ok := n["Relation Name"].(string); ok {
									mu.Lock()
									scanned[rel] = true
									mu.Unlock()
								}
							})
						}
					}
				})
			}
		})
	}
	for _, table := range []string{"tasks", "task_labels", "labels", "projects", "comments", "task_events",
		"project_members", "users"} {
		assert.True(t, scanned[table], "no request read gray.%s", table)
	}
}

// replay runs sent in order in a transaction of the caller's that it rolls
// back, each statement that a plan can be explained for as EXPLAIN
// (ANALYZE, VERBOSE, FORMAT JSON), so that each runs on the state the
// statements before it left, and the rest, a savepoint or a setting, as it
// is. It returns the plans. A request whose statement passes an id that an
// earlier one generated cannot be replayed so, since the replay generates
// another.
func replay(t *testing.T, s *shape, sent []sentStatement) []map[string]any {
	t.Helper()
	ctx := context.Background()
	var roots []map[string]any
	err := s.pool.WithUser(ctx, s.caller, func(tx pgx.Tx) error {
		for _, st := range sent {
			if !explainable(st.sql) {
				_, err := tx.Exec(ctx, st.sql, st.args...)
				require.NoError(t, err, st.sql)
				continue
			}
			var raw string
			require.NoError(t, tx.QueryRow(ctx, "EXPLAIN (ANALYZE, VERBOSE, FORMAT JSON) "+st.sql, st.args...).Scan(&raw), st.sql)
			roots = append(roots, planRoot(t, raw))
		}
		return errRollBack
	})
	require.ErrorIs(t, err, errRollBack)
	return roots
}

// explainable reports whether EXPLAIN takes sql: not a savepoint, a
// setting, or the transaction's first statement.
func explainable(sql string) bool {
	upper := strings.ToUpper(strings.TrimSpace(sql))
	for _, p := range []string{"SAVEPOINT", "RELEASE", "ROLLBACK", "SET ", "SELECT SET_CONFIG("} {
		if strings.HasPrefix(upper, p) {
			return false
		}
	}
	return true
}

// leadingColumns maps each index of gray to the name of its leading
// column.
func leadingColumns(t *testing.T, tdb *testdb.DB) map[string]string {
	t.Helper()
	rows, err := tdb.Owner.Query(context.Background(), `
		SELECT c.relname, a.attname FROM pg_index i
		JOIN pg_class c ON c.oid = i.indexrelid
		JOIN pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = i.indkey[0]
		WHERE c.relnamespace = 'gray'::regnamespace`)
	require.NoError(t, err)
	lead := map[string]string{}
	for rows.Next() {
		var index, column string
		require.NoError(t, rows.Scan(&index, &column))
		lead[index] = column
	}
	require.NoError(t, rows.Err())
	require.NotEmpty(t, lead)
	return lead
}

// leadingWalks names each scan in a plan that may read rows or index
// entries of other users: a sequential scan of a table of gray, or a scan
// of one of its indexes whose condition bounds no leading column by
// equality, such as an index scan with no condition, which reads the index
// whole, or one with a condition on a later column only, which skips
// through it or reads it whole (lead maps an index to its leading column).
func leadingWalks(root map[string]any, lead map[string]string) []string {
	var found []string
	walkPlan(root, false, func(n map[string]any, _ bool) {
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

// requestKind is one kind of request, through the store's functions.
type requestKind struct {
	name string
	run  func(ctx context.Context, tx pgx.Tx) error
}

// everyRequest is one request of each kind the server makes, on the
// caller's rows of s, as internal/ops composes them from the store's
// functions.
func everyRequest(t *testing.T, s *shape) []requestKind {
	t.Helper()
	ctx := context.Background()
	var task, other, labelled callerTask
	for _, c := range s.tasks {
		switch {
		case c.deleted || c.completed || c.recurring:
		case c.labelX && labelled.n == 0:
			labelled = c
		case !c.labelX && task.n == 0:
			task = c
		case !c.labelX && other.n == 0 && c.project == task.project:
			other = c
		}
	}
	require.NotZero(t, task.n)
	require.NotZero(t, other.n)
	require.NotZero(t, labelled.n)
	// elsewhere is a project of the caller's that labelled is not in, and
	// second the caller's project that is not the personal one, which may
	// be renamed and deleted.
	var elsewhere, second uuid.UUID
	require.NoError(t, s.tdb.Owner.QueryRow(ctx, `SELECT project_id FROM gray.project_members
		WHERE user_id = $1 AND project_id <> $2 LIMIT 1`, s.caller, labelled.project).Scan(&elsewhere))
	require.NoError(t, s.tdb.Owner.QueryRow(ctx, `SELECT m.project_id FROM gray.project_members m
		JOIN gray.users u ON u.id = m.user_id WHERE m.user_id = $1 AND m.project_id <> u.personal_project_id`,
		s.caller).Scan(&second))
	rows, err := s.tdb.Owner.Query(ctx, `SELECT id FROM gray.labels WHERE project_id = $1 ORDER BY name`, task.project)
	require.NoError(t, err)
	labels, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	require.NoError(t, err)
	var comment uuid.UUID
	require.NoError(t, s.tdb.Owner.QueryRow(ctx, `SELECT id FROM gray.comments WHERE task_id = $1`, task.id).Scan(&comment))
	var today wire.Date
	require.NoError(t, s.pool.WithUser(ctx, s.caller, func(tx pgx.Tx) error {
		me, err := GetMe(ctx, tx)
		today = me.Today
		return err
	}))
	expr := parseFilter(t, `'x' = ANY(labels) AND NOT is_overdue`)
	return []requestKind{
		{"read the current user", func(ctx context.Context, tx pgx.Tx) error { _, err := GetMe(ctx, tx); return err }},
		{"list projects", func(ctx context.Context, tx pgx.Tx) error {
			_, err := ListProjects(ctx, tx, Page{Limit: 200})
			return err
		}},
		{"get a project", func(ctx context.Context, tx pgx.Tx) error { _, err := GetProject(ctx, tx, task.project); return err }},
		{"list a project's labels", func(ctx context.Context, tx pgx.Tx) error {
			_, err := ListLabels(ctx, tx, task.project, Page{Limit: 200})
			return err
		}},
		{"get a label", func(ctx context.Context, tx pgx.Tx) error { _, err := GetLabel(ctx, tx, labels[0]); return err }},
		{"list a task's comments", func(ctx context.Context, tx pgx.Tx) error {
			_, err := ListComments(ctx, tx, task.id, Page{Limit: 200})
			return err
		}},
		{"list a task's events", func(ctx context.Context, tx pgx.Tx) error {
			_, err := ListTaskEvents(ctx, tx, task.id, Page{Limit: 200})
			return err
		}},
		{"list saved filters", func(ctx context.Context, tx pgx.Tx) error {
			_, err := ListFilters(ctx, tx, Page{Limit: 200})
			return err
		}},
		{"get a task", func(ctx context.Context, tx pgx.Tx) error { _, err := GetTask(ctx, tx, labelled.id); return err }},
		{"resolve a reference", func(ctx context.Context, tx pgx.Tx) error {
			_, err := ResolveTask(ctx, tx, hexOf(labelled.id)[:8])
			return err
		}},
		{"list tasks after a filter", func(ctx context.Context, tx pgx.Tx) error {
			ids, err := TaskIDsMatching(ctx, tx, expr, "UTC")
			if err != nil {
				return err
			}
			_, err = ListTasks(ctx, tx, ids, nil, Page{Limit: 200})
			return err
		}},
		{"roll forward", func(ctx context.Context, tx pgx.Tx) error {
			overdue, err := OverdueToRoll(ctx, tx, today, nil, 200)
			if err != nil || len(overdue) == 0 {
				return err
			}
			_, err = RollForward(ctx, tx, []Move{{TaskID: overdue[0].ID, From: overdue[0].DueDate, To: today}})
			return err
		}},
		{"create a task", func(ctx context.Context, tx pgx.Tx) error {
			_, err := CreateTask(ctx, tx, task.project, TaskFields{Title: "new", Priority: 2, OverdueMode: "stay"}, nil)
			return err
		}},
		// Creating a task with labels attaches them to the new task; a replay
		// would give it another id, so they are attached to an existing one.
		{"attach labels to a task", func(ctx context.Context, tx pgx.Tx) error {
			return AttachLabels(ctx, tx, task.id, task.project, labels[:1])
		}},
		{"edit a task", func(ctx context.Context, tx pgx.Tx) error {
			f, err := LockTask(ctx, tx, task.id)
			if err != nil {
				return err
			}
			f.Title = "edited"
			return UpdateTask(ctx, tx, task.id, f)
		}},
		{"set a task's labels", func(ctx context.Context, tx pgx.Tx) error {
			return SetTaskLabels(ctx, tx, other.id, other.project, labels)
		}},
		{"complete a task", func(ctx context.Context, tx pgx.Tx) error {
			if _, _, err := LatestEvent(ctx, tx, task.id); err != nil {
				return err
			}
			if _, err := LockTaskState(ctx, tx, task.id); err != nil {
				return err
			}
			if err := MarkCompleted(ctx, tx, task.id); err != nil {
				return err
			}
			return AddEvent(ctx, tx, task.id, "completed", nil)
		}},
		{"move a task with labels", func(ctx context.Context, tx pgx.Tx) error {
			if _, err := RemoveTaskLabels(ctx, tx, labelled.id); err != nil {
				return err
			}
			return MoveTask(ctx, tx, labelled.id, elsewhere)
		}},
		{"delete a task", func(ctx context.Context, tx pgx.Tx) error { return DeleteTask(ctx, tx, other.id) }},
		{"add a comment", func(ctx context.Context, tx pgx.Tx) error {
			_, err := CreateComment(ctx, tx, task.id, "a comment")
			return err
		}},
		{"edit a comment", func(ctx context.Context, tx pgx.Tx) error {
			_, err := EditComment(ctx, tx, comment, "edited")
			return err
		}},
		{"delete a comment", func(ctx context.Context, tx pgx.Tx) error { return DeleteComment(ctx, tx, comment) }},
		{"create a label", func(ctx context.Context, tx pgx.Tx) error {
			_, err := CreateLabel(ctx, tx, task.project, "new")
			return err
		}},
		{"rename a label", func(ctx context.Context, tx pgx.Tx) error {
			_, err := RenameLabel(ctx, tx, labels[0], "renamed")
			return err
		}},
		{"delete a label", func(ctx context.Context, tx pgx.Tx) error { return DeleteLabel(ctx, tx, labels[0]) }},
		{"rename a project", func(ctx context.Context, tx pgx.Tx) error {
			_, err := RenameProject(ctx, tx, second, "renamed")
			return err
		}},
		{"delete a project", func(ctx context.Context, tx pgx.Tx) error { return DeleteProject(ctx, tx, second) }},
	}
}

// statementRecorder keeps the statements a pool sends while it is on.
type statementRecorder struct {
	mu   sync.Mutex
	on   bool
	sent []sentStatement
}

// sentStatement is a statement a pool sent: its text and its arguments.
type sentStatement struct {
	sql  string
	args []any
}

func (r *statementRecorder) start() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.on, r.sent = true, nil
}

func (r *statementRecorder) stop() []sentStatement {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.on = false
	return r.sent
}

func (r *statementRecorder) TraceQueryStart(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	r.mu.Lock()
	defer r.mu.Unlock()
	upper := strings.ToUpper(strings.TrimSpace(d.SQL))
	if r.on && !strings.HasPrefix(upper, "BEGIN") && !strings.HasPrefix(upper, "COMMIT") &&
		!(strings.HasPrefix(upper, "ROLLBACK") && !strings.HasPrefix(upper, "ROLLBACK TO")) {
		r.sent = append(r.sent, sentStatement{sql: d.SQL, args: d.Args})
	}
	return ctx
}

func (r *statementRecorder) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// recordingPool is a pool of gray_app connections in exec mode, as
// db.Open's, whose statements rec sees.
func recordingPool(t *testing.T, tdb *testdb.DB, rec *statementRecorder) *db.Pool {
	t.Helper()
	cfg, err := pgxpool.ParseConfig(tdb.AppURL)
	require.NoError(t, err)
	cfg.MaxConns = 2
	cfg.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeExec
	cfg.ConnConfig.Tracer = rec
	// As db.Open's: in exec mode pgx cannot encode a []uuid.UUID alone.
	cfg.AfterConnect = func(_ context.Context, conn *pgx.Conn) error {
		conn.TypeMap().RegisterDefaultPgType(uuid.UUID{}, "uuid")
		conn.TypeMap().RegisterDefaultPgType([]uuid.UUID{}, "_uuid")
		return nil
	}
	raw, err := pgxpool.NewWithConfig(context.Background(), cfg)
	require.NoError(t, err)
	t.Cleanup(raw.Close)
	return db.FromPgxPool(raw)
}
