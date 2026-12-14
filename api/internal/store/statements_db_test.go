//go:build !race

package store

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/testdb"
	"github.com/eswan18/gray/api/wire"
)

// Not under the race detector (the build line above): it checks the plans
// Postgres chooses and the rows they read, not Go's concurrency, and under
// -race it added minutes to CI's store package for nothing the detector
// could find. The plain run holds it (api/CLAUDE.md, "Commands").

// Every statement a request sends, the writes' included, reads a table of
// gray only through an index whose leading column it bounds by equality,
// in many small databases, where a table is a few pages and Postgres would
// sooner read a whole one than descend an index into it.

// smallDatabases is how many fresh small databases, in each statistics
// state, TestEveryStatementReadsOnlyTheCallersRows builds. A plan that
// walked another user's labels did so in 10 of 80 databases and, in other
// runs, in none or all of 20, so one database proves little.
const smallDatabases = 40

// errRollBack ends a transaction a test only looks into.
var errRollBack = errors.New("roll back")

// TestEveryStatementReadsOnlyTheCallersRows runs each kind of request the
// server makes, through the store's own functions, in a small database with
// another user's tasks, labels, links, comments, events and saved filters
// beside the caller's, and checks the plan of every statement it runs:
// every scan of a table of gray must be an index scan bounded by an
// equality on its index's leading column (testdb.LeadingWalks). It records
// every statement a request sends and replays them in order with EXPLAIN
// (ANALYZE); and it reads the plans Postgres reports as the request runs
// (testdb.ExplainNested), which add the statements EXPLAIN shows as one
// node: those inside gray.member_project_ids, which every policy calls, and
// gray.create_project, SECURITY DEFINER functions whose bodies run as their
// owner without row-level security, a trigger's queries, and a foreign
// key's checks. The leading column's value is one of the caller's (a task's
// id, a project of the membership array, the current user) or a key the
// request names, so the scan reads none of another user's rows or index
// entries. gray.member_project_ids()'s body must also read the caller's
// memberships through project_members_user_id_idx
// (readsMembershipsByUser), each time it runs, which is in every request.
// TestEveryRequestCallsEveryStoreFunction holds everyRequest to
// every function of store that sends a statement; sign-in's statements,
// which are auth's, are TestSignInReadsOnlyByKey's.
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
					s.tdb.ExplainNested(t)
					lead := s.tdb.LeadingColumns(t)
					membership := memberProjectIDsBody(t, s)
					memberships, bodyPlans := 0, map[string]bool{}
					rec := &testdb.Recorder{}
					pool := s.tdb.RecordingPool(t, rec)
					for _, r := range everyRequest(t, s) {
						rec.Start()
						err := pool.WithUser(context.Background(), s.caller, func(tx pgx.Tx) error {
							if err := r.run(context.Background(), tx); err != nil {
								return err
							}
							return errRollBack
						})
						sent, reported := rec.Stop(t)
						require.ErrorIs(t, err, errRollBack, r.name)
						require.NotEmpty(t, reported, "%s: no plan was reported", r.name)
						var relations []string
						for _, root := range replay(t, s, sent) {
							for _, w := range testdb.LeadingWalks(root, lead) {
								t.Errorf("%s, database %d: %s", r.name, i, w)
							}
							relations = append(relations, testdb.Relations(root)...)
						}
						for _, p := range reported {
							for _, w := range testdb.LeadingWalks(p.Root, lead) {
								t.Errorf("%s, database %d, as it ran %q: %s", r.name, i, p.Query, w)
							}
							if p.Query == membership {
								memberships++
								bodyPlans[planSummary(p.Root)] = true
								if !readsMembershipsByUser(p.Root) {
									t.Errorf("%s, database %d: gray.member_project_ids() read gray.project_members other "+
										"than through project_members_user_id_idx by user_id: %s", r.name, i, planSummary(p.Root))
								}
							}
							relations = append(relations, testdb.Relations(p.Root)...)
						}
						mu.Lock()
						for _, rel := range relations {
							scanned[rel] = true
						}
						mu.Unlock()
					}
					assert.Positive(t, memberships, "database %d: no plan of gray.member_project_ids()'s body was reported", i)
					for plan := range bodyPlans {
						t.Logf("gray.member_project_ids()'s body, %d runs: %s", memberships, plan)
					}
				})
			}
		})
	}
	for _, table := range []string{"tasks", "task_labels", "labels", "projects", "comments", "task_events",
		"project_members", "users", "filters", "images"} {
		assert.True(t, scanned["gray."+table], "no request read gray.%s", table)
	}
}

// readsMembershipsByUser reports whether a plan of gray.member_project_ids()'s
// body reads gray.project_members through project_members_user_id_idx alone,
// bounded by an equality on user_id: the caller's memberships and no other
// user's. With an ORDER BY in its array_agg, Postgres had skip scanned
// project_members_project_id_user_id_key on user_id instead, in every small
// database with statistics, one descent for each project in the database,
// for the rows already in project order;
// the array is only ever compared with = ANY, so its order is nothing.
func readsMembershipsByUser(root map[string]any) bool {
	// byUser counts the scans of project_members_user_id_idx by user_id, and
	// other every other scan.
	byUser, other := 0, 0
	userID := regexp.MustCompile(`(^|[^\w.])(\w+\.)?user_id = `)
	walkPlan(root, false, func(n map[string]any, _ bool) {
		if n["Node Type"] == "Seq Scan" {
			other++
		}
		index, ok := n["Index Name"].(string)
		if !ok {
			return
		}
		if cond, _ := n["Index Cond"].(string); index == "project_members_user_id_idx" && userID.MatchString(cond) {
			byUser++
		} else {
			other++
		}
	})
	return byUser > 0 && other == 0
}

// planSummary is each node of a plan, its type, index and index condition,
// for a failure's message.
func planSummary(root map[string]any) string {
	var nodes []string
	walkPlan(root, false, func(n map[string]any, _ bool) {
		nodes = append(nodes, fmt.Sprintf("%v %v %v", n["Node Type"], n["Index Name"], n["Index Cond"]))
	})
	return strings.Join(nodes, "; ")
}

// memberProjectIDsBody is gray.member_project_ids()'s body, as Postgres
// reports the statement when it runs.
func memberProjectIDsBody(t *testing.T, s *shape) string {
	t.Helper()
	var body string
	require.NoError(t, s.tdb.Owner.QueryRow(context.Background(),
		`SELECT prosrc FROM pg_proc WHERE oid = 'gray.member_project_ids()'::regprocedure`).Scan(&body))
	return body
}

// replay runs sent in order in a transaction of the caller's that it rolls
// back, each statement that a plan can be explained for as EXPLAIN
// (ANALYZE, VERBOSE, FORMAT JSON), so that each runs on the state the
// statements before it left, and the rest, a savepoint or a setting, as it
// is. It returns the plans. A request whose statement passes an id that an
// earlier one generated cannot be replayed so, since the replay generates
// another.
func replay(t *testing.T, s *shape, sent []testdb.Sent) []map[string]any {
	t.Helper()
	ctx := context.Background()
	var roots []map[string]any
	err := s.pool.WithUser(ctx, s.caller, func(tx pgx.Tx) error {
		for _, st := range sent {
			if !explainable(st.SQL) {
				_, err := tx.Exec(ctx, st.SQL, st.Args...)
				require.NoError(t, err, st.SQL)
				continue
			}
			var raw string
			require.NoError(t, tx.QueryRow(ctx, "EXPLAIN (ANALYZE, VERBOSE, FORMAT JSON) "+st.SQL, st.Args...).Scan(&raw), st.SQL)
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
	var task, other, labelled, completed, repeating, repeatingToo callerTask
	for _, c := range s.tasks {
		switch {
		case c.deleted:
		case c.recurring && repeating.n == 0:
			repeating = c
		case c.recurring:
			repeatingToo = c
		case c.completed && completed.n == 0:
			completed = c
		case c.completed:
		case c.labelX && labelled.n == 0:
			labelled = c
		case !c.labelX && task.n == 0:
			task = c
		case !c.labelX && other.n == 0 && c.project == task.project:
			other = c
		}
	}
	for _, c := range []callerTask{task, other, labelled, completed, repeating, repeatingToo} {
		require.NotZero(t, c.n)
	}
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
	var comment, savedFilter uuid.UUID
	require.NoError(t, s.tdb.Owner.QueryRow(ctx, `SELECT id FROM gray.comments WHERE task_id = $1`, task.id).Scan(&comment))
	require.NoError(t, s.tdb.Owner.QueryRow(ctx, `SELECT id FROM gray.filters
		WHERE user_id = $1 AND deleted_at IS NULL ORDER BY name LIMIT 1`, s.caller).Scan(&savedFilter))
	var imageID uuid.UUID
	require.NoError(t, s.tdb.Owner.QueryRow(ctx, `INSERT INTO gray.images (created_by,media_type,data)
        VALUES ($1,'image/png','x') RETURNING id`, s.caller).Scan(&imageID))
	var today wire.Date
	require.NoError(t, s.pool.WithUser(ctx, s.caller, func(tx pgx.Tx) error {
		me, err := GetMe(ctx, tx)
		today = me.Today
		return err
	}))
	expr := parseFilter(t, `'x' = ANY(labels) AND NOT is_overdue`)
	// lockTask is internal/ops' lockTask: an action resolves the reference
	// it was given, locks the task, and reads its latest event.
	lockTask := func(ctx context.Context, tx pgx.Tx, c callerTask) (TaskState, error) {
		id, err := ResolveTask(ctx, tx, hexOf(c.id)[:8])
		if err != nil {
			return TaskState{}, err
		}
		state, err := LockTaskState(ctx, tx, id)
		if err != nil {
			return TaskState{}, err
		}
		_, _, err = LatestEvent(ctx, tx, id)
		return state, err
	}
	// dayAfter is the date after a repeating task's due date, where a skip
	// or a completion moves it.
	dayAfter := func(state TaskState) wire.Date {
		require.NotNil(t, state.DueDate)
		next := state.DueDate.Time().AddDate(0, 0, 1)
		d, err := wire.NewDate(next.Date())
		require.NoError(t, err)
		return d
	}
	return []requestKind{
		{"upload an image", func(ctx context.Context, tx pgx.Tx) error {
			size := 16
			id, err := CreateImage(ctx, tx, "image/png", nil, &size, 256<<20)
			if err != nil {
				return err
			}
			if err := AbortImage(ctx, tx, id, false); err != nil {
				return err
			}
			ids, err := PendingImages(ctx, tx)
			if err != nil {
				return err
			}
			return MarkPurged(ctx, tx, ids)
		}},
		{"attach and read a comment image", func(ctx context.Context, tx pgx.Tx) error {
			if err := SetImages(ctx, tx, task.id, &comment, []uuid.UUID{imageID}, true); err != nil {
				return err
			}
			if _, err := GetImage(ctx, tx, imageID); err != nil {
				return err
			}
			return DeleteCommentImages(ctx, tx, comment)
		}},
		{"attach and remove a description image", func(ctx context.Context, tx pgx.Tx) error {
			if err := SetImages(ctx, tx, task.id, nil, []uuid.UUID{imageID}, true); err != nil {
				return err
			}
			return DeleteTaskImages(ctx, tx, task.id)
		}},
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
		// A repeating task's track record (GET /api/v1/tasks/{ref}/record),
		// as internal/ops' TaskRecord composes it; its roll is "roll
		// forward"'s.
		{"read a task's track record", func(ctx context.Context, tx pgx.Tx) error {
			id, err := ResolveTask(ctx, tx, hexOf(repeating.id)[:8])
			if err != nil {
				return err
			}
			if _, err := GetMe(ctx, tx); err != nil {
				return err
			}
			rt, err := GetRecordTask(ctx, tx, id)
			if err != nil {
				return err
			}
			_, err = ListRecordEvents(ctx, tx, id, rt.SinceAt)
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
		// A title search (GET /api/v1/tasks?q=) as internal/ops' searchTasks
		// composes its second transaction; its first, the roll and the
		// project's check, is "list a project's tasks"'s.
		{"search tasks by title", func(ctx context.Context, tx pgx.Tx) error {
			ids, err := TaskIDsWithTitle(ctx, tx, "A1")
			if err != nil {
				return err
			}
			_, err = ListTasks(ctx, tx, ids, nil, Page{Limit: 200})
			return err
		}},
		// The web app's home screen (GET /api/internal/home), as internal/ops'
		// Home composes its second transaction; its first, the roll, is
		// "list a project's tasks"'s. Home asks EverHadTask only when no
		// project holds an open task; here it is always asked, so that its
		// statement is held whatever the database holds.
		{"read the home screen", func(ctx context.Context, tx pgx.Tx) error {
			if _, err := GetMe(ctx, tx); err != nil {
				return err
			}
			if _, _, err := HomeTasks(ctx, tx, 50, nil); err != nil {
				return err
			}
			if _, err := OpenCounts(ctx, tx); err != nil {
				return err
			}
			_, err := EverHadTask(ctx, tx)
			return err
		}},
		// A project's home screen (GET /api/internal/projects/{id}/home), as
		// internal/ops' ProjectHome composes its second transaction; its
		// first, the roll, is "list a project's tasks"'s.
		{"read a project's home screen", func(ctx context.Context, tx pgx.Tx) error {
			if _, err := GetMe(ctx, tx); err != nil {
				return err
			}
			if _, err := GetProject(ctx, tx, task.project); err != nil {
				return err
			}
			_, _, err := HomeTasks(ctx, tx, 50, &task.project)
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
		// Each delete reads what it deletes first, in its own transaction,
		// to report it (internal/ops' DeleteTask, DeleteLabel, DeleteProject
		// and DeleteFilter).
		{"delete a task", func(ctx context.Context, tx pgx.Tx) error {
			id, err := ResolveTask(ctx, tx, hexOf(other.id)[:8])
			if err != nil {
				return err
			}
			if _, err := GetTask(ctx, tx, id); err != nil {
				return err
			}
			return DeleteTask(ctx, tx, id)
		}},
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
		{"delete a label", func(ctx context.Context, tx pgx.Tx) error {
			l, err := GetLabel(ctx, tx, labels[0])
			if err != nil {
				return err
			}
			if _, err := GetProject(ctx, tx, l.ProjectID); err != nil {
				return err
			}
			_, err = DeleteLabel(ctx, tx, labels[0])
			return err
		}},
		{"rename a project", func(ctx context.Context, tx pgx.Tx) error {
			_, err := RenameProject(ctx, tx, second, "renamed")
			return err
		}},
		{"delete a project", func(ctx context.Context, tx pgx.Tx) error {
			if _, err := GetProject(ctx, tx, second); err != nil {
				return err
			}
			if _, _, _, err := ProjectContents(ctx, tx, second); err != nil {
				return err
			}
			if err := DeleteProject(ctx, tx, second); err != nil {
				return err
			}
			return DeleteProjectImages(ctx, tx, second)
		}},
		// The rest are internal/ops' other uses of the store, each as ops
		// composes it (TestEveryRequestCallsEveryStoreFunction).
		{"list a project's tasks", func(ctx context.Context, tx pgx.Tx) error {
			me, err := GetMe(ctx, tx)
			if err != nil {
				return err
			}
			if _, err := OverdueToRoll(ctx, tx, me.Today, nil, 200); err != nil {
				return err
			}
			if err := CheckProject(ctx, tx, task.project); err != nil {
				return err
			}
			ids, err := TaskIDsMatching(ctx, tx, expr, me.Timezone)
			if err != nil {
				return err
			}
			_, err = ListTasks(ctx, tx, ids, &task.project, Page{Limit: 200})
			return err
		}},
		// A task created already completed reads the clock first. Its id is
		// new, so a replay reads no task by it; that changes no plan.
		{"create a completed task", func(ctx context.Context, tx pgx.Tx) error {
			if _, err := GetMe(ctx, tx); err != nil {
				return err
			}
			now, err := Now(ctx, tx)
			if err != nil {
				return err
			}
			done := now.Add(-time.Hour)
			id, err := CreateTask(ctx, tx, task.project, TaskFields{Title: "done", Priority: 2, OverdueMode: "stay"}, &done)
			if err != nil {
				return err
			}
			if err := AttachLabels(ctx, tx, id, task.project, nil); err != nil {
				return err
			}
			_, err = GetTask(ctx, tx, id)
			return err
		}},
		{"reopen a task", func(ctx context.Context, tx pgx.Tx) error {
			state, err := lockTask(ctx, tx, completed)
			if err != nil {
				return err
			}
			if err := MarkIncomplete(ctx, tx, completed.id); err != nil {
				return err
			}
			if err := AddEvent(ctx, tx, completed.id, EventReopened, state.DueDate); err != nil {
				return err
			}
			_, err = GetTask(ctx, tx, completed.id)
			return err
		}},
		{"skip a repeating task", func(ctx context.Context, tx pgx.Tx) error {
			state, err := lockTask(ctx, tx, repeating)
			if err != nil {
				return err
			}
			if err := SetDueDate(ctx, tx, repeating.id, dayAfter(state)); err != nil {
				return err
			}
			if err := AddEvent(ctx, tx, repeating.id, EventSkipped, state.DueDate); err != nil {
				return err
			}
			_, err = GetTask(ctx, tx, repeating.id)
			return err
		}},
		{"complete a repeating task", func(ctx context.Context, tx pgx.Tx) error {
			state, err := lockTask(ctx, tx, repeatingToo)
			if err != nil {
				return err
			}
			if _, err := GetMe(ctx, tx); err != nil {
				return err
			}
			if err := SetDueDate(ctx, tx, repeatingToo.id, dayAfter(state)); err != nil {
				return err
			}
			if err := AddEvent(ctx, tx, repeatingToo.id, EventCompleted, state.DueDate); err != nil {
				return err
			}
			_, err = GetTask(ctx, tx, repeatingToo.id)
			return err
		}},
		{"read a comment of one's own", func(ctx context.Context, tx pgx.Tx) error {
			_, err := GetOwnComment(ctx, tx, comment)
			return err
		}},
		{"create a project", func(ctx context.Context, tx pgx.Tx) error {
			_, err := CreateProject(ctx, tx, "new")
			return err
		}},
		{"edit the current user", func(ctx context.Context, tx pgx.Tx) error {
			_, err := UpdateMe(ctx, tx, wire.UserPatch{DisplayName: wire.Optional[string]{Set: true, Value: "renamed"}})
			return err
		}},
		{"change the current user's time zone", func(ctx context.Context, tx pgx.Tx) error {
			_, err := UpdateMe(ctx, tx, wire.UserPatch{Timezone: wire.Optional[string]{Set: true, Value: "America/Chicago"}})
			return err
		}},
		{"save a filter", func(ctx context.Context, tx pgx.Tx) error {
			_, err := CreateFilter(ctx, tx, "new", "priority = 1", nil)
			return err
		}},
		{"get a saved filter", func(ctx context.Context, tx pgx.Tx) error {
			_, err := GetFilter(ctx, tx, savedFilter)
			return err
		}},
		{"edit a saved filter", func(ctx context.Context, tx pgx.Tx) error {
			_, err := UpdateFilter(ctx, tx, savedFilter, wire.FilterPatch{Name: wire.Optional[string]{Set: true, Value: "renamed"}})
			return err
		}},
		{"delete a saved filter", func(ctx context.Context, tx pgx.Tx) error {
			if _, err := GetFilter(ctx, tx, savedFilter); err != nil {
				return err
			}
			return DeleteFilter(ctx, tx, savedFilter)
		}},
		// internal/ops' resolvers (names.go): each reads every page of a
		// list, a thousand at a time, oldest first, in one transaction; here
		// one page is every page.
		{"resolve a project's name", func(ctx context.Context, tx pgx.Tx) error {
			_, err := ListProjects(ctx, tx, Page{Limit: 1000, Sort: "created_at"})
			return err
		}},
		{"resolve labels", func(ctx context.Context, tx pgx.Tx) error {
			_, err := ListLabels(ctx, tx, task.project, Page{Limit: 1000, Sort: "created_at"})
			return err
		}},
		{"resolve a filter's name", func(ctx context.Context, tx pgx.Tx) error {
			_, err := ListFilters(ctx, tx, Page{Limit: 1000, Sort: "created_at"})
			return err
		}},
	}
}
