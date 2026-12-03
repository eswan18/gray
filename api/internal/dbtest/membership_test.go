package dbtest

import (
	"context"
	"io/fs"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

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
	// a is also a live member of b's project; b a deleted member of a's.
	_, err := db.Owner.Exec(ctx, `
		INSERT INTO gray.project_members (project_id, user_id, role, deleted_at)
		VALUES ($1, $2, 'member', NULL), ($3, $4, 'member', now())`, b.project, a.user, a.project, b.user)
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

// Migration 0011 locks every table whose policy it changes, in one
// statement, before anything else, after a 5-second lock timeout, so that
// it cannot deadlock with a request that holds one of them and waits for
// another (design, D11). The tables it locks are exactly those whose
// policies now test membership.
func TestMembershipMigrationLocksItsTablesFirst(t *testing.T) {
	src, err := fs.ReadFile(migrations.FS, "0011_membership_array.up.sql")
	require.NoError(t, err)
	// The statements, in order, with the comment lines dropped.
	var code []string
	for _, line := range strings.Split(string(src), "\n") {
		if l := strings.TrimSpace(line); l != "" && !strings.HasPrefix(l, "--") {
			code = append(code, l)
		}
	}
	statements := strings.Split(strings.Join(code, " "), ";")
	require.GreaterOrEqual(t, len(statements), 2)
	assert.Equal(t, "SET LOCAL lock_timeout = '5s'", strings.TrimSpace(statements[0]))
	lock := regexp.MustCompile(`^LOCK TABLE (.+) IN ACCESS EXCLUSIVE MODE$`).
		FindStringSubmatch(strings.TrimSpace(statements[1]))
	require.NotNil(t, lock, "the second statement locks the tables: %s", statements[1])
	locked := strings.Split(lock[1], ",")
	for i := range locked {
		locked[i] = strings.TrimSpace(locked[i])
	}
	slices.Sort(locked)

	db := testdb.Fresh(t)
	rows, err := db.Owner.Query(context.Background(), `
		SELECT DISTINCT 'gray.' || tablename FROM pg_policies
		WHERE schemaname = 'gray'
		  AND (qual LIKE '%member_project_ids%' OR with_check LIKE '%member_project_ids%')
		ORDER BY 1`)
	require.NoError(t, err)
	tables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	require.NoError(t, err)
	assert.Equal(t, tables, locked)
}
