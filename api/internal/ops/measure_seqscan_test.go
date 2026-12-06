//go:build measure

package ops_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/db"
	"github.com/eswan18/gray/api/internal/migrate"
	"github.com/eswan18/gray/api/internal/ops"
	"github.com/eswan18/gray/api/internal/schemacheck"
	"github.com/eswan18/gray/api/internal/testdb"
	"github.com/eswan18/gray/api/wire"
)

// This file is a measurement made by hand, never in CI: the build tag keeps
// it out of every other build. It answers what the membership design asks
// before decision D6 is accepted (section 5.4): what turning sequential
// scans off in every request transaction costs the requests that write,
// sign-in, roll-forward and the start-up safety check.
//
// It runs each operation through ops, or, for sign-in and the safety
// check, through the statements their packages send, 15 times on a pool
// whose sessions start with enable_seqscan off and 15 times on one with the
// default, alternating, on one CPU, in both statistics states; and it
// explains every statement each operation sends, with the setting off, to
// list the nodes Postgres had to use although the setting disables them.
// Once internal/db's firstStatement turns the setting off itself, both
// pools run with it off; requireSeqScan then fails the test, so it is run
// at the commit before that. Run it with:
//
//	cd api && GOMAXPROCS=1 GRAY_REQUIRE_DOCKER=1 go test -tags measure -count=1 -timeout 60m \
//	    -run '^TestMeasureSequentialScansOff$' -v ./internal/ops/
//
// Besides the times, it replays every statement the recorded call sent,
// with EXPLAIN (ANALYZE), under each setting, in a transaction it rolls
// back, and reports each operation's scans under both settings, whether any
// statement's plan changed, and the rows its scans of gray.tasks read. So a
// time compared across the settings can be read against whether the plan
// differed at all. The replay runs on the state the recorded call left (an
// insert that would now collide is explained without ANALYZE, and says so),
// and EXPLAIN shows no plan of a statement run inside a function or a
// trigger (gray.ensure_user, gray.create_project, the label triggers, the
// foreign keys' cascades): those count in the times only.

const (
	// measureRuns is how many times each operation runs with each setting.
	measureRuns = 15
	// measureTargets is how many distinct rows an operation that uses one up
	// needs: one for each timed call, and one for the recorded call.
	measureTargets = 2*measureRuns + 1
)

func TestMeasureSequentialScansOff(t *testing.T) {
	for _, analyzed := range []bool{false, true} {
		name := "unanalyzed"
		if analyzed {
			name = "analyzed"
		}
		t.Run(name, func(t *testing.T) { measureSeqScan(t, analyzed) })
	}
}

// measureFixture is what the measured operations work on.
type measureFixture struct {
	caller    uuid.UUID
	callerIdp string
	projects  []uuid.UUID            // the caller's five, the personal one first
	labels    []uuid.UUID            // projects[0]'s twenty labels, by name
	targets   map[string][]uuid.UUID // measureTargets task ids of each kind
	gone      []uuid.UUID            // labels to delete, each on 20 tasks
	doomed    []uuid.UUID            // projects to delete, with 10 tasks each
	rolls     []uuid.UUID            // 200 overdue bump_next tasks
}

// measured is one operation.
type measured struct {
	name string
	// before, when not nil, runs before each call, as the owner, to give
	// the call something to do.
	before func(t *testing.T)
	// run makes call k, 0 to measureTargets-1, each with its own target,
	// through o, or through p where no ops method makes it.
	run func(ctx context.Context, o *ops.Ops, p *db.Pool, k int) error
}

func measureSeqScan(t *testing.T, analyzed bool) {
	ctx := context.Background()
	tdb := testdb.Fresh(t)
	tdb.LimitCPU(t, "1")
	tdb.Unanalyzed(t)
	f := seedMeasure(t, tdb)
	if analyzed {
		tdb.Analyze(t)
	} else {
		tdb.RequireNoStatistics(t)
	}

	pools := map[string]*db.Pool{}
	opsOf := map[string]*ops.Ops{}
	for _, setting := range []string{"on", "off"} {
		p, err := db.Open(ctx, withSeqScan(t, tdb.AppURL, setting))
		require.NoError(t, err)
		t.Cleanup(p.Close)
		requireSeqScan(t, ctx, p, setting)
		o := ops.New(p)
		ops.UnlimitedRollTime(o)
		pools[setting], opsOf[setting] = p, o
	}
	rec := &recorder{}
	recPool := recordingPool(t, tdb, rec)
	recOps := ops.New(recPool)
	ops.UnlimitedRollTime(recOps)

	table := []string{
		"| Operation | On (ms) | Off (ms) | Off/on | On p25–p75 (min–max) | Off p25–p75 (min–max) | Plans changed | Verdict |",
		"|---|---|---|---|---|---|---|---|",
	}
	plansTable := []string{
		"| Operation | Statements | Plans changed | gray.tasks rows read, on | gray.tasks rows read, off |",
		"|---|---|---|---|---|",
	}
	var disabled, scans []string
	for _, m := range measurements(tdb, f) {
		// One call with the setting off, recorded, for the statements.
		if m.before != nil {
			m.before(t)
		}
		rec.start()
		require.NoError(t, m.run(ctx, recOps, recPool, measureTargets-1), m.name)
		sent := rec.stop()

		// Its statements replayed under each setting, before the timed
		// calls, so that an operation whose before resets its state is
		// replayed on that state, and each replay rolls back.
		if m.before != nil {
			m.before(t)
		}
		plans := comparePlans(t, ctx, pools, sent)
		plansTable = append(plansTable, fmt.Sprintf("| %s | %d | %d | %s | %s |",
			m.name, len(sent), plans.changed, plans.tasksRead["on"], plans.tasksRead["off"]))
		scans = append(scans, plans.describe(m.name)...)

		times := map[string][]time.Duration{}
		for i := range measureRuns {
			order := []string{"on", "off"}
			if i%2 == 1 {
				order = []string{"off", "on"}
			}
			for slot, setting := range order {
				if m.before != nil {
					m.before(t)
				}
				start := time.Now()
				err := m.run(ctx, opsOf[setting], pools[setting], 2*i+slot)
				times[setting] = append(times[setting], time.Since(start))
				require.NoError(t, err, "%s, sequential scans %s", m.name, setting)
			}
		}
		on, off := median(times["on"]), median(times["off"])
		verdict := "pass"
		if off > on*5/4+time.Millisecond {
			verdict = "FAIL"
		}
		assert.LessOrEqual(t, off, on*5/4+time.Millisecond, "%s is slower with sequential scans off", m.name)
		table = append(table, fmt.Sprintf("| %s | %.2f | %.2f | %.2f | %s | %s | %d of %d | %s |",
			m.name, ms(on), ms(off), float64(off)/float64(on), spread(times["on"]), spread(times["off"]),
			plans.changed, len(sent), verdict))
		for _, s := range sent {
			for _, node := range disabledNodes(t, ctx, recPool, s) {
				disabled = append(disabled, fmt.Sprintf("- %s: %s: `%s`", m.name, node, summary(s.sql)))
			}
		}
	}
	t.Logf("\n%s\n\nDisabled nodes with sequential scans off:\n%s", strings.Join(table, "\n"), strings.Join(disabled, "\n"))
	t.Logf("\nPlans of the recorded call's statements, replayed with EXPLAIN (ANALYZE) under each setting:\n\n%s\n\n%s",
		strings.Join(plansTable, "\n"), strings.Join(scans, "\n"))
}

// measurements are the operations of the design's section 5.4, in an
// order where each finds what it needs: reopen reopens what complete
// completed, and the roll with nothing to move follows the one that moved
// everything.
func measurements(tdb *testdb.DB, f *measureFixture) []measured {
	ref := func(kind string, k int) string { return f.targets[kind][k].String() }
	p0, p1 := f.projects[0], f.projects[1]
	resetRolls := func(t *testing.T) {
		t.Helper()
		_, err := tdb.Owner.Exec(context.Background(),
			`UPDATE gray.tasks SET due_date = current_date - 3 WHERE id = ANY($1)`, f.rolls)
		require.NoError(t, err)
	}
	return []measured{
		{name: "create a task", run: func(ctx context.Context, o *ops.Ops, _ *db.Pool, k int) error {
			_, err := o.CreateTask(ctx, f.caller, wire.TaskCreate{Title: fmt.Sprintf("new %d", k), ProjectID: &p0})
			return err
		}},
		{name: "create a task with two labels", run: func(ctx context.Context, o *ops.Ops, _ *db.Pool, k int) error {
			_, err := o.CreateTask(ctx, f.caller, wire.TaskCreate{Title: fmt.Sprintf("labelled %d", k),
				ProjectID: &p0, LabelIDs: f.labels[:2]})
			return err
		}},
		{name: "edit a task", run: func(ctx context.Context, o *ops.Ops, _ *db.Pool, k int) error {
			_, err := o.UpdateTask(ctx, f.caller, ref("plain", k), wire.TaskPatch{Title: wire.Some(fmt.Sprintf("edited %d", k))})
			return err
		}},
		{name: "complete a task", run: func(ctx context.Context, o *ops.Ops, _ *db.Pool, k int) error {
			_, err := o.CompleteTask(ctx, f.caller, ref("complete", k), wire.CompleteRequest{})
			return err
		}},
		{name: "reopen a task", run: func(ctx context.Context, o *ops.Ops, _ *db.Pool, k int) error {
			_, err := o.ReopenTask(ctx, f.caller, ref("complete", k))
			return err
		}},
		{name: "skip a task", run: func(ctx context.Context, o *ops.Ops, _ *db.Pool, k int) error {
			_, err := o.SkipTask(ctx, f.caller, ref("skip", k), wire.CompleteRequest{})
			return err
		}},
		{name: "delete a task", run: func(ctx context.Context, o *ops.Ops, _ *db.Pool, k int) error {
			_, err := o.DeleteTask(ctx, f.caller, ref("delete", k))
			return err
		}},
		{name: "move a task", run: func(ctx context.Context, o *ops.Ops, _ *db.Pool, k int) error {
			_, err := o.MoveTask(ctx, f.caller, ref("move", k), wire.MoveRequest{ProjectID: p1})
			return err
		}},
		{name: "move a task with labels, a comment and an event", run: func(ctx context.Context, o *ops.Ops, _ *db.Pool, k int) error {
			_, err := o.MoveTask(ctx, f.caller, ref("movelabels", k), wire.MoveRequest{ProjectID: p1})
			return err
		}},
		{name: "set a task's labels", run: func(ctx context.Context, o *ops.Ops, _ *db.Pool, k int) error {
			_, err := o.SetTaskLabels(ctx, f.caller, ref("setlabels", k), f.labels[2:5])
			return err
		}},
		{name: "create a label", run: func(ctx context.Context, o *ops.Ops, _ *db.Pool, k int) error {
			_, err := o.CreateLabel(ctx, f.caller, p0, wire.LabelCreate{Name: fmt.Sprintf("new %d", k)})
			return err
		}},
		{name: "delete a label on 20 tasks", run: func(ctx context.Context, o *ops.Ops, _ *db.Pool, k int) error {
			_, err := o.DeleteLabel(ctx, f.caller, f.gone[k])
			return err
		}},
		{name: "create a project", run: func(ctx context.Context, o *ops.Ops, _ *db.Pool, k int) error {
			_, err := o.CreateProject(ctx, f.caller, wire.ProjectCreate{Name: fmt.Sprintf("new %d", k)})
			return err
		}},
		{name: "delete a project", run: func(ctx context.Context, o *ops.Ops, _ *db.Pool, k int) error {
			_, err := o.DeleteProject(ctx, f.caller, f.doomed[k])
			return err
		}},
		{name: "add a comment", run: func(ctx context.Context, o *ops.Ops, _ *db.Pool, k int) error {
			_, err := o.CreateComment(ctx, f.caller, ref("plain", k), wire.CommentCreate{Body: "measured"})
			return err
		}},
		{name: "sign in, a returning user", run: func(ctx context.Context, _ *ops.Ops, p *db.Pool, _ int) error {
			return signIn(ctx, p, f.callerIdp)
		}},
		{name: "sign in, a new user", run: func(ctx context.Context, _ *ops.Ops, p *db.Pool, k int) error {
			return signIn(ctx, p, fmt.Sprintf("measure|new|%d", k))
		}},
		{name: "roll forward, 200 to move", before: resetRolls, run: func(ctx context.Context, o *ops.Ops, _ *db.Pool, _ int) error {
			_, err := o.RollOverdue(ctx, f.caller)
			return err
		}},
		{name: "roll forward, none to move", run: func(ctx context.Context, o *ops.Ops, _ *db.Pool, _ int) error {
			_, err := o.RollOverdue(ctx, f.caller)
			return err
		}},
		{name: "the start-up safety check", run: func(ctx context.Context, _ *ops.Ops, p *db.Pool, _ int) error {
			return p.WithNobody(ctx, func(tx pgx.Tx) error {
				return schemacheck.Check(ctx, tx, migrate.LatestVersion())
			})
		}},
	}
}

// seedMeasure seeds, as the owner: the caller's five projects, 20 labels
// in each, and 2,000 tasks over them, each with two labels of its project
// and a comment; measureTargets tasks of each kind an operation uses up;
// 200 overdue bump_next tasks; labels and projects to delete; and another
// user's 14,000 tasks in one project, 100 of them overdue bump_next, the
// shape in which roll-forward's read scanned gray.tasks (design, 5.4). Every
// table stays under 30,000 rows.
func seedMeasure(t *testing.T, tdb *testdb.DB) *measureFixture {
	t.Helper()
	ctx := context.Background()
	owner := tdb.Owner
	exec := func(sql string, args ...any) {
		t.Helper()
		_, err := owner.Exec(ctx, sql, args...)
		require.NoError(t, err, sql)
	}
	ids := func(sql string, args ...any) []uuid.UUID {
		t.Helper()
		rows, err := owner.Query(ctx, sql, args...)
		require.NoError(t, err, sql)
		out, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		require.NoError(t, err, sql)
		return out
	}
	createProjects := func(user uuid.UUID, prefix string, n int) []uuid.UUID {
		t.Helper()
		var out []uuid.UUID
		require.NoError(t, tdb.AsUser(t, user, func(tx pgx.Tx) error {
			rows, err := tx.Query(ctx, `SELECT gray.create_project($1::text || g) FROM generate_series(1, $2::integer) g`, prefix, n)
			if err != nil {
				return err
			}
			out, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
			return err
		}))
		return out
	}

	f := &measureFixture{caller: tdb.NewUser(t, "UTC"), targets: map[string][]uuid.UUID{}}
	require.NoError(t, owner.QueryRow(ctx, `SELECT idp_user_id FROM gray.users WHERE id = $1`, f.caller).Scan(&f.callerIdp))
	f.projects = append([]uuid.UUID{tdb.PersonalProject(t, f.caller)}, createProjects(f.caller, "p", 4)...)
	exec(`INSERT INTO gray.labels (project_id, name)
		SELECT p, 'l' || lpad(g::text, 2, '0') FROM unnest($1::uuid[]) p, generate_series(1, 20) g`, f.projects)
	f.labels = ids(`SELECT id FROM gray.labels WHERE project_id = $1 ORDER BY name`, f.projects[0])

	exec(`INSERT INTO gray.tasks (project_id, title, description, priority, due_date, overdue_mode, created_by)
		SELECT ($1::uuid[])[1 + g % 5], 'plain-' || g, 'description ' || g, 1 + g % 4,
		       CASE WHEN g % 3 = 0 THEN current_date + g % 30 - 10 END, 'stay', $2
		FROM generate_series(1, 2000) g`, f.projects, f.caller)
	for _, kind := range []string{"complete", "delete", "move", "movelabels", "setlabels"} {
		exec(`INSERT INTO gray.tasks (project_id, title, overdue_mode, created_by)
			SELECT $1, $2 || '-' || g, 'stay', $3 FROM generate_series(1, $4::integer) g`,
			f.projects[0], kind, f.caller, measureTargets)
	}
	exec(`INSERT INTO gray.tasks (project_id, title, due_date, rrule, repeat_mode, overdue_mode, created_by)
		SELECT $1, 'skip-' || g, current_date, 'FREQ=DAILY', 'schedule', 'stay', $2
		FROM generate_series(1, $3::integer) g`, f.projects[0], f.caller, measureTargets)
	exec(`INSERT INTO gray.tasks (project_id, title, due_date, rrule, repeat_mode, overdue_mode, created_by)
		SELECT $1, 'roll-' || g, current_date - 3, 'FREQ=DAILY', 'schedule', 'bump_next', $2
		FROM generate_series(1, 200) g`, f.projects[0], f.caller)
	for _, kind := range []string{"plain", "complete", "delete", "move", "movelabels", "setlabels", "skip"} {
		f.targets[kind] = ids(`SELECT id FROM gray.tasks WHERE created_by = $1 AND title LIKE $2 || '-%'
			ORDER BY id LIMIT $3`, f.caller, kind, measureTargets)
	}
	f.rolls = ids(`SELECT id FROM gray.tasks WHERE created_by = $1 AND title LIKE 'roll-%'`, f.caller)

	// Two labels of its project on each plain, movelabels and setlabels
	// task; a comment on each plain and movelabels task; and an event on
	// each movelabels task, which a move's cascade carries.
	exec(`INSERT INTO gray.task_labels (task_id, label_id, project_id)
		SELECT t.id, l.id, t.project_id
		FROM (SELECT id, project_id, split_part(title, '-', 2)::integer AS n FROM gray.tasks
		      WHERE created_by = $1 AND split_part(title, '-', 1) IN ('plain', 'movelabels', 'setlabels')) t
		JOIN (SELECT id, project_id, row_number() OVER (PARTITION BY project_id ORDER BY name) - 1 AS k
		      FROM gray.labels WHERE name LIKE 'l%') l
		  ON l.project_id = t.project_id AND l.k IN (t.n % 20, (t.n + 7) % 20)`, f.caller)
	exec(`INSERT INTO gray.comments (task_id, project_id, author_id, body)
		SELECT id, project_id, $1, 'a comment' FROM gray.tasks
		WHERE created_by = $1 AND split_part(title, '-', 1) IN ('plain', 'movelabels')`, f.caller)
	exec(`INSERT INTO gray.task_events (task_id, project_id, kind, actor_id)
		SELECT id, project_id, 'completed', $1 FROM gray.tasks
		WHERE created_by = $1 AND title LIKE 'movelabels-%'`, f.caller)

	// Labels to delete, each on 20 of projects[0]'s plain tasks.
	f.gone = ids(`INSERT INTO gray.labels (project_id, name)
		SELECT $1, 'gone-' || g FROM generate_series(1, $2::integer) g RETURNING id`, f.projects[0], measureTargets)
	exec(`INSERT INTO gray.task_labels (task_id, label_id, project_id)
		SELECT p.id, g.id, $1
		FROM (SELECT id, row_number() OVER (ORDER BY id) AS n FROM unnest($2::uuid[]) id) g
		JOIN (SELECT id, row_number() OVER (ORDER BY id) AS n FROM gray.tasks
		      WHERE project_id = $1 AND title LIKE 'plain-%') p
		  ON p.n BETWEEN (g.n - 1) * 10 + 1 AND (g.n - 1) * 10 + 20`, f.projects[0], f.gone)

	// Projects to delete, with 10 tasks each.
	f.doomed = createProjects(f.caller, "doomed-", measureTargets)
	exec(`INSERT INTO gray.tasks (project_id, title, overdue_mode, created_by)
		SELECT p, 'doomed task', 'stay', $2 FROM unnest($1::uuid[]) p, generate_series(1, 10)`, f.doomed, f.caller)

	// The other user.
	other := tdb.NewUser(t, "UTC")
	otherProject := tdb.PersonalProject(t, other)
	exec(`INSERT INTO gray.labels (project_id, name) SELECT $1, 'o' || g FROM generate_series(1, 20) g`, otherProject)
	exec(`INSERT INTO gray.tasks (project_id, title, due_date, rrule, repeat_mode, overdue_mode, created_by)
		SELECT $1, 'other-' || g,
		       current_date + CASE WHEN g <= 100 THEN -3 ELSE g % 60 - 30 END,
		       CASE WHEN g <= 100 THEN 'FREQ=DAILY' END, CASE WHEN g <= 100 THEN 'schedule' END,
		       CASE WHEN g <= 100 THEN 'bump_next' ELSE 'stay' END, $2
		FROM generate_series(1, 14000) g`, otherProject, other)
	exec(`INSERT INTO gray.task_labels (task_id, label_id, project_id)
		SELECT t.id, l.id, $1 FROM gray.tasks t,
		       (SELECT id FROM gray.labels WHERE project_id = $1 ORDER BY name LIMIT 1) l
		WHERE t.project_id = $1`, otherProject)
	return f
}

// withSeqScan is appURL with sessions that start with enable_seqscan set
// to setting.
func withSeqScan(t *testing.T, appURL, setting string) string {
	t.Helper()
	u, err := url.Parse(appURL)
	require.NoError(t, err)
	q := u.Query()
	q.Set("options", "-c enable_seqscan="+setting)
	// Encode writes the space as "+", which pgx passes on to Postgres as it
	// is ("unrecognized configuration parameter "+enable_seqscan"").
	u.RawQuery = strings.ReplaceAll(q.Encode(), "+", "%20")
	return u.String()
}

// requireSeqScan fails the test unless p's transactions run with
// enable_seqscan as want. Once firstStatement turns it off itself, the
// pool meant to run with it on runs with it off too, and the measurement
// would compare nothing.
func requireSeqScan(t *testing.T, ctx context.Context, p *db.Pool, want string) {
	t.Helper()
	var got string
	require.NoError(t, p.WithNobody(ctx, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT current_setting('enable_seqscan')`).Scan(&got)
	}))
	require.Equal(t, want, got, "this tree's firstStatement sets enable_seqscan itself: measure at the commit before it does")
}

// recordingPool is a pool of gray_app connections in exec mode, as the
// server's, whose sessions start with sequential scans off and whose
// statements rec sees.
func recordingPool(t *testing.T, tdb *testdb.DB, rec *recorder) *db.Pool {
	t.Helper()
	cfg, err := pgxpool.ParseConfig(tdb.AppURL)
	require.NoError(t, err)
	cfg.MaxConns = 2
	cfg.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeExec
	cfg.ConnConfig.RuntimeParams["enable_seqscan"] = "off"
	cfg.ConnConfig.Tracer = rec
	// As db.Open's registerTypes: in exec mode pgx cannot encode a
	// []uuid.UUID alone.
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

// sentStatement is a statement a pool sent: its text, its arguments, and
// the current user its transaction set, "" for nobody.
type sentStatement struct {
	user, sql string
	args      []any
}

// recorder keeps the statements a pool sends while it is on.
type recorder struct {
	mu   sync.Mutex
	on   bool
	user string
	sent []sentStatement
}

func (r *recorder) start() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.on, r.user, r.sent = true, "", nil
}

func (r *recorder) stop() []sentStatement {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.on = false
	return r.sent
}

func (r *recorder) TraceQueryStart(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.on {
		return ctx
	}
	sql := strings.TrimSpace(d.SQL)
	upper := strings.ToUpper(sql)
	switch {
	case strings.HasPrefix(sql, "SELECT set_config('app.current_user_id'"):
		if len(d.Args) == 1 {
			r.user, _ = d.Args[0].(string)
		}
	case strings.HasPrefix(upper, "BEGIN"), strings.HasPrefix(upper, "COMMIT"), strings.HasPrefix(upper, "ROLLBACK"),
		strings.HasPrefix(upper, "SAVEPOINT"), strings.HasPrefix(upper, "RELEASE"), strings.HasPrefix(upper, "SET "):
		// A transaction's own statements, which EXPLAIN cannot take.
	default:
		r.sent = append(r.sent, sentStatement{user: r.user, sql: sql, args: d.Args})
	}
	return ctx
}

func (r *recorder) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// disabledNodes explains s, as its own user or as nobody, on p, whose
// sessions have sequential scans off, and names every node Postgres used
// although the setting disables it: a scan with no index path.
func disabledNodes(t *testing.T, ctx context.Context, p *db.Pool, s sentStatement) []string {
	t.Helper()
	var raw string
	explain := func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, "EXPLAIN (FORMAT JSON) "+s.sql, s.args...).Scan(&raw)
	}
	var err error
	if s.user == "" {
		err = p.WithNobody(ctx, explain)
	} else {
		err = p.WithUser(ctx, uuid.MustParse(s.user), explain)
	}
	if err != nil {
		return []string{"not explained: " + err.Error()}
	}
	var out []struct {
		Plan map[string]any `json:"Plan"`
	}
	require.NoError(t, json.Unmarshal([]byte(raw), &out))
	var found []string
	var walk func(n map[string]any)
	walk = func(n map[string]any) {
		if d, _ := n["Disabled"].(bool); d {
			found = append(found, fmt.Sprintf("%v on %v", n["Node Type"], n["Relation Name"]))
		}
		children, _ := n["Plans"].([]any)
		for _, c := range children {
			if m, ok := c.(map[string]any); ok {
				walk(m)
			}
		}
	}
	for _, o := range out {
		walk(o.Plan)
	}
	return found
}

// planNode is the part of a node of EXPLAIN (FORMAT JSON) that
// comparePlans reads.
type planNode struct {
	NodeType          string     `json:"Node Type"`
	Operation         string     `json:"Operation"`
	Relation          string     `json:"Relation Name"`
	Index             string     `json:"Index Name"`
	JoinType          string     `json:"Join Type"`
	Strategy          string     `json:"Strategy"`
	ActualRows        float64    `json:"Actual Rows"`
	ActualLoops       float64    `json:"Actual Loops"`
	RemovedByFilter   float64    `json:"Rows Removed by Filter"`
	RemovedByRecheck  float64    `json:"Rows Removed by Index Recheck"`
	RemovedByJoinFltr float64    `json:"Rows Removed by Join Filter"`
	Plans             []planNode `json:"Plans"`
}

// statementPlan is one statement's plan under one setting.
type statementPlan struct {
	// shape is the tree: node types, relations, indexes, join types.
	shape string
	// scans are its scans, each as "Seq Scan on tasks" or "Index Scan on
	// tasks using tasks_pkey".
	scans []string
	// tasksRead is the rows its scans of gray.tasks read (returned, and
	// removed by a filter or a recheck, over every loop), when analyzed.
	tasksRead float64
	// analyzed is false when the statement could not be replayed, and the
	// plan is EXPLAIN's alone; err is set when it could not be explained.
	analyzed bool
	err      string
}

// operationPlans is every statement's plan of one operation, under each
// setting.
type operationPlans struct {
	sent    []sentStatement
	plans   map[string][]statementPlan
	changed int
	// tasksRead is the rows of gray.tasks the statements' scans read, under
	// each setting, as text: "n" when every statement was replayed with
	// ANALYZE, with what was not added after it.
	tasksRead map[string]string
}

// errRolledBack ends a transaction that only explains, so that it rolls
// back.
var errRolledBack = errors.New("measure: rolled back on purpose")

// comparePlans replays each statement in sent with EXPLAIN (ANALYZE,
// FORMAT JSON), as its own user or as nobody, on each of pools, in a
// transaction it rolls back, and compares the plans.
func comparePlans(t *testing.T, ctx context.Context, pools map[string]*db.Pool, sent []sentStatement) operationPlans {
	t.Helper()
	out := operationPlans{sent: sent, plans: map[string][]statementPlan{}, tasksRead: map[string]string{}}
	for _, setting := range []string{"on", "off"} {
		var read float64
		unread := 0
		for _, s := range sent {
			sp := explainStatement(t, ctx, pools[setting], s)
			out.plans[setting] = append(out.plans[setting], sp)
			if sp.analyzed {
				read += sp.tasksRead
			} else {
				unread++
			}
		}
		out.tasksRead[setting] = fmt.Sprintf("%.0f", read)
		if unread > 0 {
			out.tasksRead[setting] += fmt.Sprintf(" (%d statements not replayed)", unread)
		}
	}
	for i := range sent {
		if out.plans["on"][i].shape != out.plans["off"][i].shape {
			out.changed++
		}
	}
	return out
}

// describe is the operation's scans under each setting, and each statement
// whose plan changed, as lines of a list.
func (p operationPlans) describe(name string) []string {
	count := func(setting string) string {
		n := map[string]int{}
		for _, sp := range p.plans[setting] {
			for _, s := range sp.scans {
				n[s]++
			}
			if sp.err != "" {
				n["not explained: "+sp.err]++
			}
		}
		keys := make([]string, 0, len(n))
		for k := range n {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for i, k := range keys {
			keys[i] = fmt.Sprintf("%s ×%d", k, n[k])
		}
		return strings.Join(keys, "; ")
	}
	lines := []string{fmt.Sprintf("- **%s**: %d of %d plans changed.", name, p.changed, len(p.sent))}
	if on, off := count("on"), count("off"); on == off {
		lines = append(lines, "  - Scans under both: "+on)
	} else {
		lines = append(lines, "  - Scans, on: "+on, "  - Scans, off: "+off)
	}
	for i, s := range p.sent {
		on, off := p.plans["on"][i], p.plans["off"][i]
		if on.shape == off.shape {
			continue
		}
		lines = append(lines, fmt.Sprintf("  - Changed: `%s`: on %s (gray.tasks rows %s) → off %s (gray.tasks rows %s)",
			summary(s.sql), strings.Join(on.scans, ", "), rowsRead(on), strings.Join(off.scans, ", "), rowsRead(off)))
	}
	return lines
}

func rowsRead(sp statementPlan) string {
	if !sp.analyzed {
		return "not replayed"
	}
	return fmt.Sprintf("%.0f", sp.tasksRead)
}

// explainStatement explains s on p, with ANALYZE in a transaction it rolls
// back, or, when the statement fails as it is replayed, without.
func explainStatement(t *testing.T, ctx context.Context, p *db.Pool, s sentStatement) statementPlan {
	t.Helper()
	run := func(options string) (string, error) {
		var raw string
		fn := func(tx pgx.Tx) error {
			if err := tx.QueryRow(ctx, "EXPLAIN ("+options+") "+s.sql, s.args...).Scan(&raw); err != nil {
				return err
			}
			return errRolledBack
		}
		var err error
		if s.user == "" {
			err = p.WithNobody(ctx, fn)
		} else {
			err = p.WithUser(ctx, uuid.MustParse(s.user), fn)
		}
		if errors.Is(err, errRolledBack) {
			return raw, nil
		}
		return "", err
	}
	sp := statementPlan{analyzed: true}
	raw, err := run("ANALYZE, FORMAT JSON")
	if err != nil {
		sp.analyzed = false
		if raw, err = run("FORMAT JSON"); err != nil {
			sp.err = err.Error()
			return sp
		}
	}
	var out []struct {
		Plan planNode `json:"Plan"`
	}
	require.NoError(t, json.Unmarshal([]byte(raw), &out))
	var shape func(n planNode) string
	shape = func(n planNode) string {
		s := n.NodeType
		for _, part := range []string{n.Operation, n.JoinType, n.Strategy} {
			if part != "" {
				s += " " + part
			}
		}
		scan := ""
		if n.Relation != "" {
			scan = " on " + n.Relation
		}
		if n.Index != "" {
			scan += " using " + n.Index
		}
		s += scan
		if strings.HasSuffix(n.NodeType, "Scan") && scan != "" {
			sp.scans = append(sp.scans, n.NodeType+scan)
		}
		if n.Relation == "tasks" && strings.HasSuffix(n.NodeType, "Scan") {
			sp.tasksRead += n.ActualLoops * (n.ActualRows + n.RemovedByFilter + n.RemovedByRecheck)
		}
		var children []string
		for _, c := range n.Plans {
			children = append(children, shape(c))
		}
		if len(children) > 0 {
			s += "(" + strings.Join(children, ", ") + ")"
		}
		return s
	}
	var shapes []string
	for _, o := range out {
		shapes = append(shapes, shape(o.Plan))
	}
	sp.shape = strings.Join(shapes, "; ")
	return sp
}

// signIn sends what sign-in sends for a user (internal/auth's ensureUser):
// gray.ensure_user with no current user, then the username, as the user.
func signIn(ctx context.Context, p *db.Pool, idp string) error {
	var id uuid.UUID
	err := p.WithNobody(ctx, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT gray.ensure_user($1::text, $2::text, $3::text)`, idp, "Measured", "UTC").Scan(&id)
	})
	if err != nil {
		return err
	}
	return p.WithUser(ctx, id, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE gray.users SET username = $1::text
WHERE id = gray.current_user_id() AND deleted_at IS NULL AND username IS DISTINCT FROM $1::text`, "measured")
		return err
	})
}

func median(d []time.Duration) time.Duration {
	s := slices.Clone(d)
	slices.Sort(s)
	return s[len(s)/2]
}

// spread is d's interquartile range and its extremes, in milliseconds.
func spread(d []time.Duration) string {
	s := slices.Clone(d)
	slices.Sort(s)
	n := len(s)
	return fmt.Sprintf("%.2f–%.2f (%.2f–%.2f)", ms(s[n/4]), ms(s[n*3/4]), ms(s[0]), ms(s[n-1]))
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

// summary is sql on one line, cut to 90 bytes.
func summary(sql string) string {
	s := strings.Join(strings.Fields(sql), " ")
	if len(s) > 90 {
		s = s[:90] + "..."
	}
	return s
}
