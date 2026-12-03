package dbtest

import (
	"context"
	"errors"
	"io/fs"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/migrate"
	"github.com/eswan18/gray/api/internal/testdb"
	"github.com/eswan18/gray/api/migrations"
)

// gray.member_project_ids() is the current user's live memberships, and
// '{}', never NULL, with no current user, a malformed or empty one, so that
// project_id = ANY (...) is false in every policy (migration 0011). A
// deleted membership counts for nothing.
func TestMemberProjectIDs(t *testing.T) {
	db := testdb.Fresh(t)
	ctx := context.Background()
	a, b := newAccount(t, db), newAccount(t, db)
	// a is also a live member of b's project; b a deleted member of a's,
	// inserted live and then soft-deleted, as every deleted row is.
	_, err := db.Owner.Exec(ctx, `
		INSERT INTO gray.project_members (project_id, user_id, role)
		VALUES ($1, $2, 'member'), ($3, $4, 'member')`, b.project, a.user, a.project, b.user)
	require.NoError(t, err)
	_, err = db.Owner.Exec(ctx, `
		UPDATE gray.project_members SET deleted_at = now() WHERE project_id = $1 AND user_id = $2`, a.project, b.user)
	require.NoError(t, err)

	query := func(got *[]uuid.UUID, empty *bool) func(pgx.Tx) error {
		return func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, `SELECT gray.member_project_ids(), gray.member_project_ids() = '{}'::uuid[]`).
				Scan(got, empty)
		}
	}
	var got []uuid.UUID
	var empty bool
	require.NoError(t, db.AsUser(t, a.user, query(&got, &empty)))
	assert.ElementsMatch(t, []uuid.UUID{a.project, b.project}, got, "a's live memberships")
	require.NoError(t, db.AsUser(t, b.user, query(&got, &empty)))
	assert.Equal(t, []uuid.UUID{b.project}, got, "b's deleted membership counts for nothing")

	for name, run := range map[string]func(func(pgx.Tx) error) error{
		"no current user": func(fn func(pgx.Tx) error) error { return db.AsNobody(t, fn) },
		"a malformed one": func(fn func(pgx.Tx) error) error { return db.AsSetting(t, "not-a-uuid", fn) },
		"an empty one":    func(fn func(pgx.Tx) error) error { return db.AsSetting(t, "", fn) },
	} {
		got, empty = nil, false
		require.NoError(t, run(query(&got, &empty)), name)
		assert.True(t, empty, "%s: '{}', not NULL", name)
		assert.Empty(t, got, name)
	}
}

// Every policy that tests membership does it as X = ANY ((SELECT
// gray.member_project_ids())::uuid[]), the form Postgres evaluates once a
// statement, as an InitPlan, and can use as an index condition; a bare
// call would run once a row again. The users and filters policies test the
// current user, not membership (migration 0011).
func TestPoliciesTestMembershipByArray(t *testing.T) {
	db := testdb.Fresh(t)
	rows, err := db.Owner.Query(context.Background(), `
		SELECT tablename || '.' || policyname, coalesce(qual, ''), coalesce(with_check, '')
		FROM pg_policies WHERE schemaname = 'gray' ORDER BY 1`)
	require.NoError(t, err)
	type policy struct{ Name, Using, Check string }
	all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[policy])
	require.NoError(t, err)

	// How Postgres prints the policy's form back.
	const call = `gray.member_project_ids()`
	const form = `= ANY (( SELECT gray.member_project_ids() AS member_project_ids)::uuid[])`
	var testers []string
	for _, p := range all {
		for _, expr := range []string{p.Using, p.Check} {
			assert.Equal(t, strings.Count(expr, call), strings.Count(expr, form), "%s: %s", p.Name, expr)
		}
		if strings.Contains(p.Using+p.Check, call) {
			testers = append(testers, p.Name)
		}
	}
	assert.Equal(t, []string{
		"comments.comments_insert", "comments.comments_select", "comments.comments_update",
		"labels.labels_insert", "labels.labels_select", "labels.labels_update",
		"project_members.project_members_select",
		"projects.projects_select", "projects.projects_update",
		"task_events.task_events_insert", "task_events.task_events_select",
		"task_labels.task_labels_insert", "task_labels.task_labels_select", "task_labels.task_labels_update",
		"tasks.tasks_insert", "tasks.tasks_select", "tasks.tasks_update",
	}, testers)
}

// membershipTables are the tables whose policies migration 0011 changes,
// as its first step locks them.
const membershipTables = `gray.projects, gray.project_members, gray.tasks, gray.task_events,
	gray.labels, gray.task_labels, gray.comments`

// Migration 0011 locks every table whose policy it changes before anything
// else, all of them in one attempt or none, and never queues for them: a DO
// block asks for all seven with NOWAIT, and, while a request holds one,
// again every 50 ms, for at most 30 seconds (design, D11 and 5.1 step 0).
// The statements before it only set the transaction's timeouts. The tables
// are exactly those whose policies now test membership, and the block
// leaves every one of them locked ACCESS EXCLUSIVE, the mode ALTER POLICY
// and DROP INDEX take, until the transaction ends. The tests after this one
// run the migration against live requests.
func TestMembershipMigrationLocksItsTablesFirst(t *testing.T) {
	src, err := fs.ReadFile(migrations.FS, "0011_membership_array.up.sql")
	require.NoError(t, err)
	// The file with its comment lines dropped.
	var code []string
	for _, line := range strings.Split(string(src), "\n") {
		if l := strings.TrimSpace(line); l != "" && !strings.HasPrefix(l, "--") {
			code = append(code, l)
		}
	}
	step0 := regexp.MustCompile(`(?s)^(.*?)DO \$\$(.*?)\$\$;`).FindStringSubmatch(strings.Join(code, "\n"))
	require.NotNil(t, step0, "the file has no DO block")
	for _, s := range strings.Split(step0[1], ";") {
		if s = strings.TrimSpace(s); s != "" {
			assert.Regexp(t, `^SET LOCAL (lock_timeout|statement_timeout) = '\d+s'$`, s, "a statement before the lock")
		}
	}
	block := strings.Join(strings.Fields(step0[2]), " ")
	locks := regexp.MustCompile(`LOCK TABLE ([^;]+?) IN ACCESS EXCLUSIVE MODE NOWAIT;`).FindAllStringSubmatch(block, -1)
	require.Len(t, locks, 1, "the block takes every table in one LOCK: %s", block)
	assert.Contains(t, block, "EXCEPTION WHEN lock_not_available THEN", "the block tries again when a table is held")
	locked := strings.Split(locks[0][1], ",")
	for i := range locked {
		locked[i] = strings.TrimSpace(locked[i])
	}
	slices.Sort(locked)

	db := testdb.Fresh(t)
	ctx := context.Background()
	rows, err := db.Owner.Query(ctx, `
		SELECT DISTINCT 'gray.' || tablename FROM pg_policies
		WHERE schemaname = 'gray'
		  AND (qual LIKE '%member_project_ids%' OR with_check LIKE '%member_project_ids%')
		ORDER BY 1`)
	require.NoError(t, err)
	tables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	require.NoError(t, err)
	assert.Equal(t, tables, locked)

	// What the step holds once it is done, in the transaction it ran in.
	tx, err := db.Owner.Begin(ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback(ctx) }()
	_, err = tx.Exec(ctx, step0[0])
	require.NoError(t, err)
	rows, err = tx.Query(ctx, `
		SELECT c.oid::regclass::text FROM pg_locks l JOIN pg_class c ON c.oid = l.relation
		WHERE l.pid = pg_backend_pid() AND l.granted AND l.mode = 'AccessExclusiveLock' AND c.relkind = 'r'
		ORDER BY 1`)
	require.NoError(t, err)
	held, err := pgx.CollectRows(rows, pgx.RowTo[string])
	require.NoError(t, err)
	assert.Equal(t, locked, held, "the tables locked when the step ends")
}

// While a request holds one of the seven tables, every attempt of migration
// 0011 to lock them fails at once and releases what it took, and the next
// follows 50 ms later. So a request that holds the last table for about a
// second delays the migration by that long; another request reading the
// other six tables meanwhile is not held up; and the migration then
// completes, recorded at the newest version and not dirty.
func TestMembershipMigrationWaitsOutARequest(t *testing.T) {
	ctx := context.Background()
	db := testdb.AtVersion(t, 10)
	a := newAccount(t, db)

	// The last table alone, so that each attempt takes the other six before
	// it fails. A request that reads gray.comments holds gray.project_members
	// too, which the policy's membership function reads, and an attempt then
	// fails on the second table.
	holder := beginRequest(t, db, a.user)
	_, err := holder.Exec(ctx, `LOCK TABLE gray.comments IN ACCESS SHARE MODE`)
	require.NoError(t, err)
	held := time.Now()

	done := make(chan error, 1)
	go func() { done <- migrate.Up(ctx, db.OwnerURL) }()
	waitForMigration(t, db, done, `wait_event = 'PgSleep'`, "sleeping between attempts")

	// Were a failed attempt to keep the six tables it took, this request
	// would wait for them until its lock timeout, since the migration cannot
	// finish while the holder holds the seventh.
	probe := beginRequest(t, db, a.user)
	for _, table := range []string{"projects", "project_members", "tasks", "task_events", "labels", "task_labels"} {
		_, err := probe.Exec(ctx, `SELECT count(*) FROM gray.`+table)
		require.NoError(t, err, "a request reading gray.%s while the migration retries", table)
	}
	require.NoError(t, probe.Commit(ctx))

	time.Sleep(time.Until(held.Add(time.Second)))
	require.NoError(t, holder.Commit(ctx))
	require.NoError(t, <-done)
	requireRecorded(t, db, migrate.LatestVersion(), false)
}

// A request that has read gray.tasks and then reads gray.projects, while the
// migration starts in between, deadlocked with a migration that queued for
// its seven tables in one LOCK: the LOCK took gray.projects and waited for
// gray.tasks, and the request waited for gray.projects (the review of the
// first version, which reproduced it). Postgres then ended one of the two;
// ending the migration left it recorded as dirty. Migration 0011's first
// step never waits for a lock, and holds none between its attempts, so both
// complete.
func TestMembershipMigrationAndARequestBothComplete(t *testing.T) {
	ctx := context.Background()
	db := testdb.AtVersion(t, 10)
	a := newAccount(t, db)

	// The control: the same interleaving with a queued LOCK, as the
	// migration's first version took its tables, deadlocks.
	req := beginRequest(t, db, a.user)
	_, err := req.Exec(ctx, `SELECT count(*) FROM gray.tasks`)
	require.NoError(t, err)
	queued := make(chan error, 1)
	go func() {
		queued <- func() error {
			tx, err := db.Owner.Begin(ctx)
			if err != nil {
				return err
			}
			defer func() { _ = tx.Rollback(ctx) }()
			_, err = tx.Exec(ctx, `SET LOCAL lock_timeout = '5s'; LOCK TABLE `+membershipTables+` IN ACCESS EXCLUSIVE MODE`)
			return err
		}()
	}()
	waitForMigration(t, db, queued, `wait_event_type = 'Lock'`, "queued for gray.tasks")
	_, reqErr := req.Exec(ctx, `SELECT count(*) FROM gray.projects`)
	require.NoError(t, req.Rollback(ctx))
	lockErr := <-queued
	var deadlocks int
	for _, err := range []error{reqErr, lockErr} {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "40P01" {
			deadlocks++
		} else {
			assert.NoError(t, err)
		}
	}
	require.Equal(t, 1, deadlocks, "the control: one of the two ends in a deadlock (request: %v; LOCK: %v)", reqErr, lockErr)
	requireRecorded(t, db, 10, false)

	// The migration in the same interleaving.
	req = beginRequest(t, db, a.user)
	_, err = req.Exec(ctx, `SELECT count(*) FROM gray.tasks`)
	require.NoError(t, err)
	done := make(chan error, 1)
	go func() { done <- migrate.Up(ctx, db.OwnerURL) }()
	waitForMigration(t, db, done, `wait_event = 'PgSleep'`, "sleeping between attempts")
	_, err = req.Exec(ctx, `SELECT count(*) FROM gray.projects`)
	require.NoError(t, err, "the request's second statement")
	require.NoError(t, req.Commit(ctx))
	require.NoError(t, <-done)
	requireRecorded(t, db, migrate.LatestVersion(), false)
}

// When a request holds one of the seven tables throughout, migration 0011
// gives up after 30 seconds of attempts with SQLSTATE 55P03, even on a
// connection whose own statement timeout is shorter. The file is one
// transaction, so nothing of it is applied; and migrate.Up records version
// 10 again, not dirty, rather than leave the dirty mark golang-migrate set
// before it ran the file, which would refuse every later run and fail the
// schema safety check's migration: rule. So the database is exactly as
// migration 10 left it, the running server, built for 10, can still restart,
// and the migrate Job's retry, once the request is gone, completes.
func TestMembershipMigrationGivesUpAndIsRetried(t *testing.T) {
	ctx := context.Background()
	db := testdb.AtVersion(t, 10)
	a := newAccount(t, db)

	holder := beginRequest(t, db, a.user)
	_, err := holder.Exec(ctx, `SELECT count(*) FROM gray.comments`)
	require.NoError(t, err)

	u, err := url.Parse(db.OwnerURL)
	require.NoError(t, err)
	q := u.Query()
	q.Set("statement_timeout", "2s")
	u.RawQuery = q.Encode()
	start := time.Now()
	err = migrate.Up(ctx, u.String())
	elapsed := time.Since(start)
	require.Error(t, err)
	assert.ErrorContains(t, err, "(SQLSTATE 55P03)")
	assert.GreaterOrEqual(t, elapsed, 30*time.Second, "gave up before its deadline")
	t.Logf("gave up after %v: %.330s", elapsed, err)

	requireRecorded(t, db, 10, false)
	var state struct {
		NewFunction, OldFunction, NewIndex, OldIndex bool
		OldPolicies                                  int
	}
	require.NoError(t, db.Owner.QueryRow(ctx, `
		SELECT to_regprocedure('gray.member_project_ids()') IS NOT NULL,
		       to_regprocedure('gray.is_project_member(uuid)') IS NOT NULL,
		       to_regclass('gray.task_labels_task_id_project_id_label_id_live_key') IS NOT NULL,
		       to_regclass('gray.task_labels_project_id_task_id_label_id_live_key') IS NOT NULL,
		       (SELECT count(*) FROM pg_policies WHERE schemaname = 'gray'
		          AND (qual LIKE '%is_project_member%' OR with_check LIKE '%is_project_member%'))`).
		Scan(&state.NewFunction, &state.OldFunction, &state.NewIndex, &state.OldIndex, &state.OldPolicies))
	assert.Equal(t, struct {
		NewFunction, OldFunction, NewIndex, OldIndex bool
		OldPolicies                                  int
	}{false, true, false, true, 17}, state, "the schema is migration 10's")

	require.NoError(t, holder.Rollback(ctx))
	require.NoError(t, migrate.Up(ctx, db.OwnerURL), "the retry")
	requireRecorded(t, db, migrate.LatestVersion(), false)
}

// beginRequest begins a gray_app transaction for user with the settings of
// a request's first statement (internal/db, firstStatement) that decide
// how it waits for a lock: the current user, a 9-second statement timeout
// and a 5-second lock timeout. It leaves out JIT and sequential scans,
// which change only plans, and these tests check locks, not plans. The
// test ends it; it is rolled back at cleanup otherwise.
func beginRequest(t *testing.T, db *testdb.DB, user uuid.UUID) pgx.Tx {
	t.Helper()
	ctx := context.Background()
	tx, err := db.App.Begin(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = tx.Rollback(context.Background()) })
	_, err = tx.Exec(ctx, `SELECT set_config('app.current_user_id', $1, true),
		set_config('statement_timeout', '9s', true), set_config('lock_timeout', '5s', true)`, user.String())
	require.NoError(t, err)
	return tx
}

// waitForMigration waits until a gray_owner session of db's other than the
// test's own is in the state where names, for at most 20 seconds, and fails
// the test if done reports first.
func waitForMigration(t *testing.T, db *testdb.DB, done <-chan error, where, state string) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		var n int
		require.NoError(t, db.Owner.QueryRow(context.Background(), `
			SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database() AND usename = current_user
			  AND pid <> pg_backend_pid() AND `+where).Scan(&n))
		if n > 0 {
			return
		}
		select {
		case err := <-done:
			t.Fatalf("finished before it was seen %s: %v", state, err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("never seen %s", state)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// requireRecorded fails the test unless golang-migrate's record of db is
// the one row version, dirty.
func requireRecorded(t *testing.T, db *testdb.DB, version uint, dirty bool) {
	t.Helper()
	rows, err := db.Owner.Query(context.Background(), `SELECT version, dirty FROM public.schema_migrations`)
	require.NoError(t, err)
	type record struct {
		Version uint
		Dirty   bool
	}
	got, err := pgx.CollectRows(rows, pgx.RowToStructByPos[record])
	require.NoError(t, err)
	require.Equal(t, []record{{version, dirty}}, got, "public.schema_migrations")
}
