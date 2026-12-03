# Gray Tasks Membership and List Performance Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Row-level security tests project membership with one array computed once per statement; no filter expression ever runs on another user's row; no request statement on `gray.tasks` reads another user's row in the measured shapes (the list, the short ids, roll-forward, the filter); a task list builds labels for its page only and finds its short ids in one pass; and tests that count rows and read plans, in both statistics states, one database per shape, pin all of it.

**Architecture:** One migration, `0011_membership_array`, replaces `gray.is_project_member(project_id)` in all 17 policies with `project_id = ANY ((SELECT gray.member_project_ids())::uuid[])`, drops the old function, rebuilds the live unique index on `task_labels` led by `task_id`, and puts `api.tasks` behind an `OFFSET 0` fence, all in one transaction after locking its seven tables. `internal/db`'s `firstStatement` turns JIT and sequential scans off for every request transaction; the filter's savepoint turns sequential scans off again. The store's list chooses its page from ids and sort keys first and finds short ids by one window over the caller's tasks. The filter package's column weights become first-reference weights. Nothing in the API, the wire types or the filter language changes.

**Tech Stack:** Postgres 18 (`postgres:18-alpine` in tests), Go, `github.com/jackc/pgx/v5` (`pgxpool`, `QueryTracer`), testify, Testcontainers through `internal/testdb`, golang-migrate through `internal/migrate`.

**Spec:** `docs/superpowers/specs/2026-12-03-membership-performance-design.md` ("the design"). Decision numbers (D1 to D13), findings (W1 to W6), problems (1 to 15), test letters (7.2(a) to (h)) and sections refer to it. Read its sections 3, 5, 7 and 11 and appendices A and B before any task.

**Prerequisite:** branch `perf` at `e174aa4` (`main` at `c3984d1` plus the design). The newest migration is `0010_user_username`.

**The owner's decisions.** D2 (replace `is_project_member` rather than add a fourth definer), D6 (sequential scans off in every request transaction) and D10 (a one-off `ANALYZE` of production) await the owner. This plan builds the recommended answers. D10 is a read-only check and, at most, one `ANALYZE` the owner runs by hand on production (design section 8, rollout step 1); no task here does it. D6 is gated: **Task 2 measures what the design requires before D6 is accepted, with a pass/fail criterion, and stops the plan if it fails.**

> **If the owner declines D6:**
> - **Task 2:** nothing more; its results are the evidence for the decision.
> - **Task 3:** `firstStatement` gains only `set_config('jit', 'off', true)` (D9), so `TestFirstStatement` pins that one call and `TestTransactionsTurnOffJITAndSequentialScans` asserts JIT alone; the filter's savepoint still gets `filterSeqScanSQL`. Add to Task 3 a savepoint around roll-forward's read: `store.OverdueToRoll` opens a savepoint, runs `SET LOCAL enable_seqscan = off`, reads, and rolls the savepoint back, the shape of `taskIDsMatching`, with a `TestFilterSequence`-style source test pinning it. Design D6's "roll-forward needs its own setting".
> - **Task 5:** D8 falls back to the probes for every list: keep the page-first statement (D7) but join `shortID` as in the fallback of Task 5 step 7, as `listTasksSQL` itself; skip the window and the D8 measurement. The page's own scan (W6) then stays open; see Open questions 1.
> - **Task 6:** the "control" subtest is the default and is dropped; the other assertions hold through the savepoints.
> - **Task 7:** CLAUDE.md's new sequential-scan trap and the quoted `firstStatement` change to match.

**Verified while writing this plan** (on `postgres:18-alpine`, migrations 0001 to 0010 applied as a non-superuser `BYPASSRLS` owner, then appendix A with the fenced sub-query aliased `fence`, sent as one string as golang-migrate sends it): appendix A applies in one implicit transaction; `pg_get_viewdef('api.tasks')` ends `FROM gray.tasks_computed c OFFSET 0) fence WHERE (NOT is_expired)`; Postgres deparses each policy as `(project_id = ANY (( SELECT gray.member_project_ids() AS member_project_ids)::uuid[]))`; `has_function_privilege` on `gray.member_project_ids()` is true for `gray_app` and `gray_filter`, false for `gray_views` and `public`; `gray_filter` calling it by name gets "permission denied for schema gray"; it returns `'{}'`, not NULL, with no current user; `EXPLAIN (VERBOSE)` prints a policy as `(t.project_id = ANY ((InitPlan 1).col1))` and its InitPlan's output as `gray.member_project_ids()`; `EXPLAIN (FORMAT JSON)` carries `"Disabled"` on every node and `"Alias": "fence"` on the fence's `Subquery Scan`; a filter's conditions sit on the fence's scan or above it; counted as `TestColumnsMatchTheView` counts (`debug_print_plan`, one `{` a node), `nodes(c IS NULL) - nodes(id IS NULL)` is `labels` 82, `is_overdue` 60, `is_ready` 29, `due_date` 16, `is_recurring` 3, `id` and `completed_at` 0, every other column 2, and a second reference of any column adds 2, with sequential scans on or off; `pg_stat_get_xact_tuples_returned` and `_fetched` work as `gray_app` and count an index scan's row twice (index entry and row fetched); appendix B runs, its label sub-plans run once per page row, and its window reads `gray.tasks` by `Index Only Scan using tasks_project_id_id_idx` with sequential scans off.

## Global Constraints

- Follow `CLAUDE.md`. Every command runs from `api/` unless it says otherwise, and every `go test` has `-count=1`. Database tests need Docker; run them with `GRAY_REQUIRE_DOCKER=1`, so a missing Docker fails rather than skips.
- Before the pull request, the whole suite also passes under a CPU limit (Task 8, step 3): CI is slow, and timing-sensitive tests have failed there before. Run it so whenever a task adds a database test.
- No applied migration changes. `0011_membership_array.up.sql` is written in Task 1 and gains its last step in Task 4; it is edited only on this branch before anything is pushed. A local database that applied the Task 1 version must be recreated after Task 4.
- The schema keeps every security property: three `SECURITY DEFINER` functions, each with `SET search_path = gray, pg_temp`; policies that fail closed; no new privilege for `gray_views` or `gray_filter`; `api.tasks`' 14 columns, names, types and order unchanged.
- Every setting is transaction-local: `set_config(..., true)` or `SET LOCAL`. Never a session setting.
- No test asserts wall-clock time. Plan tests assert rows read, loops, node types and where an expression sits. Every table in a plan test stays under 30,000 rows, so `ANALYZE` reads it whole; plan tests turn autovacuum off before seeding (`testdb`'s `Unanalyzed`) and run in both statistics states.
- Measurements by hand live in files with `//go:build measure`, which no other build compiles. `go vet -tags measure ./...` must pass. Their results are recorded in the design's section 12.
- No change to `api/wire`, so `make types-check` is unaffected.
- Work on branch `perf`. Commit at the end of each task, with the message the task gives. Push and open the pull request only when told to.

## Review Focus

1. **A filter's expressions on another user's rows.** Expected: never, whatever plan Postgres picks. The fence keeps every filter condition on the fence's `Subquery Scan` or above it; `TestRequestsReadOnlyTheCallersRows` checks the marker's place in every filter's plan, and its subtest "the fence holds under a scan" forces a sequential scan and checks again (Task 6).
2. **A transaction with no user, a malformed one, or only deleted memberships.** Expected: it sees and writes nothing. `gray.member_project_ids()` is `'{}'`, never NULL (`TestMemberProjectIDs`, `TestFilterRoleFailsClosed`, Task 1).
3. **The short-id rule under D6.** Expected: the list's window reads only the caller's rows, and the control shows it would not without the setting (Task 6, "the control scans").
4. **The migration against a live request.** Expected (revised after the review of Task 1): step 0 takes its seven tables all at once or none, asking with `NOWAIT` every 50 ms for up to 30 seconds, so it never queues, cannot deadlock there, and holds none of them between attempts. If it gives up, or, after Task 4, loses a deadlock over `api.tasks` to a filter, the file has rolled back whole and `migrate.Up` records version 10 again, not dirty, so the migrate Job's retry runs it over; any other failure stays dirty, for a person (design 5.1, step 0). `TestMembershipMigrationLocksItsTablesFirst`, `TestMembershipMigrationWaitsOutARequest`, `TestMembershipMigrationAndARequestBothComplete`, `TestMembershipMigrationGivesUpAndIsRetried`, `TestUpUndoesOnlyALockFailure`, `TestMigrationsAreOneTransaction`.
5. **Filters near the plan-size limit.** Expected (revised in the fix round after Task 6): none refused that `main` accepts. The model charges a column's weight once a filter and every reference and copy `plainColumnWeight`, so no accepted filter counts more than 8,273; 36,347 filters through `main`'s `Parse` and this tree's found none newly refused (design, problem 16).

## File Structure

| Path | Responsibility |
|---|---|
| `api/migrations/0011_membership_array.up.sql` | The migration: lock, function, grants, 17 policies, drop, index (Task 1), fence (Task 4) |
| `api/internal/schemacheck/check.go` | `allowedDefiners` names `gray.member_project_ids()` |
| `api/internal/ops/errors.go` | `uniqueFields` names the new index |
| `api/internal/db/db.go` | `firstStatement` turns JIT and sequential scans off |
| `api/internal/store/filterquery.go` | `filterSeqScanSQL` in the filter's savepoint |
| `api/internal/store/tasks.go` | `listPage`, the new `listTasksSQL`, comments |
| `api/internal/filter/allowlist.go`, `filter.go` | First-reference `columnWeights`, `plainColumnWeight` |
| `api/internal/testdb/testdb.go` | `Unanalyzed`, `RequireNoStatistics`, `Analyze`, `LimitCPU` |
| `api/internal/dbtest/membership_test.go` | The function, the policies' form, the migration's lock |
| `api/internal/store/plans_db_test.go` | Plan-reading helpers for the store's tests |
| `api/internal/store/list_db_test.go` | The list against today's list; labels built for the page only |
| `api/internal/store/requests_db_test.go` | The shapes and the rows-read, fence, InitPlan and control tests |
| `api/internal/ops/measure_seqscan_test.go` | D6's measurement (`measure` tag) |
| `api/internal/store/measure_list_test.go` | D8's measurement (`measure` tag) |
| `CLAUDE.md`, `docs/superpowers/specs/*.md` | Rules, traps, designs (Task 7); measurements (Tasks 2 and 5) |

---

### Task 1: Migration 0011, membership as an array (steps 0 to 5), and everything that names the old function

**Context.** Every policy in `gray` tests membership by calling `gray.is_project_member(project_id)` once for each row read. Postgres cannot estimate it or use an index for it, so plans read every user's tasks. This task adds migration 0011 with appendix A's steps 0 to 5: lock the seven tables, create `gray.member_project_ids()` (a `SECURITY DEFINER` function returning the caller's live memberships as `uuid[]`), grant it, rewrite the 17 policies, drop `is_project_member`, rebuild the live unique index on `task_labels` led by `task_id` (D3, D4). Step 6, the fence, comes in Task 4. Everything that names the old function or index must change in this commit: the start-up safety check refuses a definer not on `allowedDefiners`, so every serve test and nearly every `schemacheck` test fails until it does, and `TestMappedConstraintsExist` fails until `uniqueFields` names the new index.

> **Revised after the review of Task 1.** The step 0 and `TestMembershipMigrationLocksItsTablesFirst` below are the first version, kept as built. The queued `LOCK` deadlocked with an ordinary request and, failing, left version 11 recorded as dirty, which no retry could get past. Step 0 is now a `DO` block that retries `LOCK ... NOWAIT` every 50 ms for up to 30 seconds, `migrate.Up` undoes the dirty mark of a lock failure, and the tests named in Review Focus 4 hold both (design 5.1, step 0, and appendix A).

**Files:**
- Create: `api/migrations/0011_membership_array.up.sql`, `api/internal/dbtest/membership_test.go`
- Modify: `api/internal/schemacheck/check.go`, `api/internal/ops/errors.go`, `api/internal/store/tasks.go` (comment only)
- Test (modify): `api/internal/schemacheck/check_test.go`, `api/internal/dbtest/privileges_test.go`, `api/internal/dbtest/functions_test.go`, `api/internal/dbtest/isolation_test.go`, `api/internal/dbtest/filter_role_test.go`, `api/internal/ops/errors_internal_test.go`, `api/internal/store/filterquery_db_test.go`, `api/internal/filter/filtertest/filtertest.go`

- [ ] **Step 1: Write the new tests.** Create `api/internal/dbtest/membership_test.go`:

```go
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
```

In `api/internal/dbtest/filter_role_test.go`, add after `TestFilterRoleCannotTouchTables`' helper:

```go
// Through api.tasks, as gray_filter, a transaction with no current user, a
// malformed one, or one whose memberships are all deleted sees nothing:
// gray.member_project_ids() is '{}' for each, and project_id = ANY ('{}') is
// false in every policy (migration 0011). TestDeletedMembershipGrantsNothing
// covers the same through gray_app.
func TestFilterRoleFailsClosed(t *testing.T) {
	db := testdb.Fresh(t)
	ctx := context.Background()
	a := newAccount(t, db)
	// A user with a task in their personal project, who was a member of a's
	// project too, and is a member of nothing now.
	gone := db.NewUser(t, "UTC")
	_, err := db.Owner.Exec(ctx, `
		INSERT INTO gray.tasks (project_id, title, overdue_mode, created_by)
		VALUES ($1, 'a task', 'stay', $2)`, db.PersonalProject(t, gone), gone)
	require.NoError(t, err)
	_, err = db.Owner.Exec(ctx, `
		INSERT INTO gray.project_members (project_id, user_id, role) VALUES ($1, $2, 'member')`, a.project, gone)
	require.NoError(t, err)
	_, err = db.Owner.Exec(ctx, `UPDATE gray.project_members SET deleted_at = now() WHERE user_id = $1`, gone)
	require.NoError(t, err)

	asFilterRole := func(fn func(pgx.Tx) error) func(pgx.Tx) error {
		return func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, `SET LOCAL ROLE gray_filter`); err != nil {
				return err
			}
			return fn(tx)
		}
	}
	for name, run := range map[string]func(func(pgx.Tx) error) error{
		"no current user":          func(fn func(pgx.Tx) error) error { return db.AsNobody(t, asFilterRole(fn)) },
		"a malformed one":          func(fn func(pgx.Tx) error) error { return db.AsSetting(t, "not-a-uuid", asFilterRole(fn)) },
		"only deleted memberships": func(fn func(pgx.Tx) error) error { return db.AsUser(t, gone, asFilterRole(fn)) },
	} {
		var ids []uuid.UUID
		require.NoError(t, run(queryIDs(`SELECT id FROM api.tasks`, &ids)), name)
		assert.Empty(t, ids, name)
	}

	// The control: a member sees the task.
	var ids []uuid.UUID
	require.NoError(t, asFilter(t, db, a.user, queryIDs(`SELECT id FROM api.tasks`, &ids)))
	assert.Equal(t, []uuid.UUID{a.task}, ids)
}
```

In the same file, in `filterRoleCannotTouchTables`' list of statements, after `SELECT gray.create_project('x')`, add (7.2(g)):

```go
		// The policies' membership function: gray_filter reaches it only
		// through the policies, never by name (migration 0011).
		`SELECT gray.member_project_ids()`,
```

In `api/internal/filter/filtertest/filtertest.go`, in `Rejected`, after the `pg_catalog.pg_sleep(1) IS NULL` entry, add (7.2(g)):

```go
	{`gray.member_project_ids() IS NULL`, notAllowed, `function names cannot be schema-qualified in a filter ("member_project_ids")`},
	{`member_project_ids() IS NULL`, notAllowed, `function "member_project_ids" is not allowed in a filter`},
```

- [ ] **Step 2: Change the tests that name the old function or index.**

`api/internal/dbtest/privileges_test.go`, `TestFunctionGrants`: replace the row

```go
		"gray.is_project_member(uuid)":       {true, false, true, false},
```

with

```go
		"gray.member_project_ids()":          {true, false, true, false},
```

`api/internal/dbtest/functions_test.go`, `TestOnlyThreeDefinerFunctions`:

```go
	want := []string{"gray.create_project", "gray.ensure_user", "gray.member_project_ids"}
```

`api/internal/schemacheck/check_test.go`: in `TestCheckDefinerWithoutSearchPath`,

```go
			ownerExec(t, db, `ALTER FUNCTION gray.member_project_ids() `+alter)
			requireOneProblem(t, check(db), "definer:", "gray.member_project_ids()", "search_path")
```

and in `TestCheckDefinerSearchPathSpelling`,

```go
	ownerExec(t, db, `ALTER FUNCTION gray.member_project_ids() SET search_path TO "gray","pg_temp"`)
```

`api/internal/dbtest/isolation_test.go`: the comment above `TestDeletedMembershipGrantsNothing` becomes

```go
// Only a live membership grants access: gray.member_project_ids(), which
// every membership policy compares with, lists live memberships only.
```

`api/internal/ops/errors_internal_test.go`, `TestErrorTranslation`: the "live task label" case becomes

```go
		{"live task label", pgErr("23505", "task_labels_task_id_project_id_label_id_live_key"), false, CodeValidation,
			map[string][]string{"label_ids": {"a label was put on the task twice at once; try again"}}, false},
```

`api/internal/store/filterquery_db_test.go`, `TestFilterModelOnTheWorstTask` (problem 2): replace the two lines

```go
			assert.Equal(t, f.anys(levels), strings.Count(plan, "= ANY"), "%s: the = ANY in\n%s", f.name, plan)
```

so that the block reads

```go
			plan := explainFilter(t, ctx, tx, "VERBOSE", expr)
			fn := leaf[:strings.Index(leaf, "(")+1]
			// Each policy's membership test, project_id = ANY ((InitPlan
			// n).col1) since migration 0011, is the policy's, not the
			// filter's.
			policyAnys := strings.Count(plan, "= ANY ((InitPlan ")
			assert.Positive(t, policyAnys, "%s: the policies' = ANY in\n%s", f.name, plan)
			assert.Equal(t, f.anys(levels), strings.Count(plan, "= ANY")-policyAnys, "%s: the = ANY in\n%s", f.name, plan)
			assert.Equal(t, f.leaves(levels), strings.Count(plan, fn), "%s: the copies of %s in\n%s", f.name, leaf, plan)
```

- [ ] **Step 3: Run the tests and see them fail.** `GRAY_REQUIRE_DOCKER=1 go test -count=1 ./internal/dbtest/ ./internal/schemacheck/ ./internal/ops/ ./internal/store/ ./internal/filter/...`. Expect:
  - `TestMemberProjectIDs`: `function gray.member_project_ids() does not exist` (42883).
  - `TestPoliciesTestMembershipByArray`: `testers` is empty.
  - `TestMembershipMigrationLocksItsTablesFirst`: `open 0011_membership_array.up.sql: file does not exist`.
  - `TestFunctionGrants`: `function "gray.member_project_ids()" does not exist`.
  - `TestOnlyThreeDefinerFunctions`: the names differ.
  - `TestCheckDefinerWithoutSearchPath`, `TestCheckDefinerSearchPathSpelling`: the `ALTER FUNCTION` fails.
  - `TestErrorTranslation`: "live task label" answers `DATABASE_ERROR`.
  - `TestFilterModelOnTheWorstTask`: `policyAnys` is 0.
  - `TestFilterRoleFailsClosed`, the new `filterRoleCannotTouchTables` case and the two `Rejected` entries pass already. They pin today's fail-closed behaviour, and must still pass once the function replaces the old one.

- [ ] **Step 4: Write the migration.** Create `api/migrations/0011_membership_array.up.sql`. It is appendix A's steps 0 to 5 exactly; no statement line may carry a trailing comment, because `TestMembershipMigrationLocksItsTablesFirst` reads the file's statements:

```sql
-- Membership as one array a statement, and the live label index led by the
-- task (docs/superpowers/specs/2026-12-03-membership-performance-design.md).
--
-- 0. Every table whose policy changes is locked first, in one statement,
--    and the migration gives up after 5 seconds. Taken one ALTER POLICY at
--    a time, the locks could deadlock with a request that holds one of
--    these tables and waits for another; without the timeout every new
--    request would queue behind them. Both end with this migration's
--    transaction.
-- 1. gray.member_project_ids() is the current user's live memberships as
--    an array: the project_members rows of gray.current_user_id() whose
--    deleted_at is null, gray.is_project_member's rule exactly. The
--    project's own deleted_at is not read, as before: the views and the
--    queries leave deleted projects out. With no current user, a malformed
--    one or no live membership it is '{}', never NULL, and project_id =
--    ANY ('{}') is false, so every policy fails closed. It is SECURITY
--    DEFINER for is_project_member's two reasons: the policy on
--    project_members calls it, and a policy that read project_members
--    itself would recurse; and gray_filter, which reaches it through the
--    views' policies, holds nothing in schema gray. A definer with a SET
--    clause is never inlined, so its body never runs as the caller.
-- 2. gray_app and gray_filter may execute it, the roles that read through
--    the policies. PUBLIC and gray_views may not: a function in a policy
--    runs as the caller, never as a view's owner.
-- 3. Each of the 17 policies that called gray.is_project_member(X) tests
--    X = ANY ((SELECT gray.member_project_ids())::uuid[]) instead, and
--    nothing else changes; the INSERT policies keep 0006's who-did-it
--    terms. The scalar sub-select is what makes Postgres call the function
--    once a statement, as an InitPlan, where is_project_member ran once for
--    each row read; and = ANY on the indexed project_id can be an index
--    condition, where a function call never could. The cast makes = ANY
--    compare with the array: without it, = ANY ((SELECT ...)) is a
--    sub-query comparison, which fails with "operator does not exist: uuid
--    = uuid[]". The users and filters policies test the current user, not
--    membership, and are untouched.
-- 4. gray.is_project_member goes, without CASCADE: a policy records the
--    functions it calls, so the drop fails if one still calls it.
-- 5. The live unique index on task_labels leads with task_id, so a task's
--    links are one index descent however many projects the caller has. Its
--    columns are 0006's, so its uniqueness is the same, and it keeps
--    project_id for 0006's reason: an insert into the caller's own project
--    cannot collide with another user's row. It is built before the old
--    one goes, so the uniqueness is never absent, and without
--    CONCURRENTLY, which a transaction does not allow, on a table that is
--    small wherever this runs. 0003's task_labels_task_id_project_id_idx
--    stays: it serves the foreign key's ON UPDATE CASCADE when a task
--    moves, which must reach soft-deleted links too, and a partial index
--    cannot.

-- 0. Lock first.
SET LOCAL lock_timeout = '5s';
LOCK TABLE gray.projects, gray.project_members, gray.tasks, gray.task_events,
           gray.labels, gray.task_labels, gray.comments
    IN ACCESS EXCLUSIVE MODE;

-- 1. Membership as one array.
CREATE FUNCTION gray.member_project_ids() RETURNS uuid[]
LANGUAGE sql STABLE SECURITY DEFINER
SET search_path = gray, pg_temp
AS $$
    SELECT coalesce(array_agg(pm.project_id ORDER BY pm.project_id), '{}')
    FROM gray.project_members pm
    WHERE pm.user_id = gray.current_user_id()
      AND pm.deleted_at IS NULL
$$;

-- 2. Who may call it.
REVOKE EXECUTE ON FUNCTION gray.member_project_ids() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION gray.member_project_ids() TO gray_app, gray_filter;

-- 3. The 17 policies.
ALTER POLICY projects_select ON gray.projects
    USING (id = ANY ((SELECT gray.member_project_ids())::uuid[]));
ALTER POLICY projects_update ON gray.projects
    USING (id = ANY ((SELECT gray.member_project_ids())::uuid[]))
    WITH CHECK (id = ANY ((SELECT gray.member_project_ids())::uuid[]));
ALTER POLICY project_members_select ON gray.project_members
    USING (project_id = ANY ((SELECT gray.member_project_ids())::uuid[]));
ALTER POLICY tasks_select ON gray.tasks
    USING (project_id = ANY ((SELECT gray.member_project_ids())::uuid[]));
ALTER POLICY tasks_insert ON gray.tasks
    WITH CHECK (project_id = ANY ((SELECT gray.member_project_ids())::uuid[])
                AND created_by = gray.current_user_id());
ALTER POLICY tasks_update ON gray.tasks
    USING (project_id = ANY ((SELECT gray.member_project_ids())::uuid[]))
    WITH CHECK (project_id = ANY ((SELECT gray.member_project_ids())::uuid[]));
ALTER POLICY task_events_select ON gray.task_events
    USING (project_id = ANY ((SELECT gray.member_project_ids())::uuid[]));
ALTER POLICY task_events_insert ON gray.task_events
    WITH CHECK (project_id = ANY ((SELECT gray.member_project_ids())::uuid[])
                AND actor_id = gray.current_user_id());
ALTER POLICY labels_select ON gray.labels
    USING (project_id = ANY ((SELECT gray.member_project_ids())::uuid[]));
ALTER POLICY labels_insert ON gray.labels
    WITH CHECK (project_id = ANY ((SELECT gray.member_project_ids())::uuid[]));
ALTER POLICY labels_update ON gray.labels
    USING (project_id = ANY ((SELECT gray.member_project_ids())::uuid[]))
    WITH CHECK (project_id = ANY ((SELECT gray.member_project_ids())::uuid[]));
ALTER POLICY task_labels_select ON gray.task_labels
    USING (project_id = ANY ((SELECT gray.member_project_ids())::uuid[]));
ALTER POLICY task_labels_insert ON gray.task_labels
    WITH CHECK (project_id = ANY ((SELECT gray.member_project_ids())::uuid[]));
ALTER POLICY task_labels_update ON gray.task_labels
    USING (project_id = ANY ((SELECT gray.member_project_ids())::uuid[]))
    WITH CHECK (project_id = ANY ((SELECT gray.member_project_ids())::uuid[]));
ALTER POLICY comments_select ON gray.comments
    USING (project_id = ANY ((SELECT gray.member_project_ids())::uuid[]));
ALTER POLICY comments_insert ON gray.comments
    WITH CHECK (project_id = ANY ((SELECT gray.member_project_ids())::uuid[])
                AND author_id = gray.current_user_id());
ALTER POLICY comments_update ON gray.comments
    USING (project_id = ANY ((SELECT gray.member_project_ids())::uuid[]))
    WITH CHECK (project_id = ANY ((SELECT gray.member_project_ids())::uuid[]));

-- 4. Nothing calls it now.
DROP FUNCTION gray.is_project_member(uuid);

-- 5. The live unique index, led by task_id.
CREATE UNIQUE INDEX task_labels_task_id_project_id_label_id_live_key
    ON gray.task_labels (task_id, project_id, label_id) WHERE deleted_at IS NULL;
DROP INDEX gray.task_labels_project_id_task_id_label_id_live_key;
```

- [ ] **Step 5: Change what names the old function and index.**

`api/internal/schemacheck/check.go`:

```go
var allowedDefiners = []string{
	"gray.create_project(text)",
	"gray.ensure_user(text, text, text)",
	"gray.member_project_ids()",
}
```

`api/internal/ops/errors.go`, in `uniqueFields`, the third entry becomes:

```go
	"task_labels_task_id_project_id_label_id_live_key": {"label_ids", "a label was put on the task twice at once; try again"},
```

`api/internal/store/tasks.go`, the second comment block of the file (from "A task's short id is the shortest prefix" to "other users' task ids.") becomes:

```go
// A task's short id is the shortest prefix of its id, as 32 hex digits, at
// least 4 digits long, that no other task the caller can see shares,
// deleted tasks and tasks of deleted projects included; and a reference is
// resolved among the same tasks. They are the tasks of the projects the
// caller is a live member of: exactly the rows the tasks_select policy,
// project_id = ANY ((SELECT gray.member_project_ids())::uuid[]), lets the
// caller read (migration 0011).
//
// Both are found at a cost that depends on the caller's own tasks alone,
// never on other users': each reads gray.tasks one of the caller's
// projects at a time, through the index on (project_id, id) (migration
// 0009), and row-level security still applies to every row read. Reading
// gray.tasks whole, or along its primary key, would also read other users'
// tasks, only for the policy to drop them; and a short id taken from
// neighbours in the whole table would depend on, and so reveal something
// of, other users' task ids.
```

- [ ] **Step 6: Run the tests and see them pass.** `gofmt -l .` prints nothing; `go vet ./...`; `GRAY_REQUIRE_DOCKER=1 go test -count=1 ./...`. Expect PASS, including `TestSafetyCheckStillPasses`, `TestSchemaCheckPassesInsideWithNobody`, every serve test in `cmd/gray-server`, `TestMappedConstraintsExist`, `TestViewOptions`, `TestShortIDsReadOnlyTheCallersTasks` and `TestColumnsMatchTheView` (the fence is not in yet). `TestEnvironmentConfig` in `internal/deploytest` skips without `kustomize`; Task 8 deals with it.

- [ ] **Step 7: Commit** `git commit -m "feat: membership as one array a statement (migration 0011, steps 0 to 5)"`.

---

### Task 2: Measure D6 on the writes, sign-in, roll-forward and the safety check (stop if it fails)

**Context.** D6 turns sequential scans off in every request transaction. The design measured it on reads only, and requires, before D6 is accepted, a measurement of what it costs the requests that write, sign-in, roll-forward and the start-up safety check, "with it and without it, at one CPU, in both statistics states" (design section 5.4). This task builds that measurement and runs it on the schema Task 1 left, before `firstStatement` changes (Task 3): it compares a pool whose sessions start with `enable_seqscan` off against one with the default.

**Pass/fail criterion.** D6 passes when, for every operation below and in both statistics states, the median time with sequential scans off is at most 25% above the median with them on, plus 1 ms: `off <= on*5/4 + 1ms`. If an operation fails, run the whole measurement again; an operation fails D6 only if it fails both runs. Statements Postgres plans with a node the setting disables (a scan with no index path) are listed in the report and do not fail D6 by themselves.

**If D6 fails: stop.** Record the results (step 6), commit, do not start Task 3, and report to the owner, through whoever gave you this plan: the table, the operations that failed both runs, and the statements with disabled nodes. Resume only on the owner's word: accept D6 anyway, or decline it (then follow the note at the top of this plan).

**Files:**
- Modify: `api/internal/testdb/testdb.go`, `docs/superpowers/specs/2026-12-03-membership-performance-design.md`
- Test: `api/internal/testdb/testdb_test.go`
- Create: `api/internal/ops/measure_seqscan_test.go`

- [ ] **Step 1: Write the failing test** for the statistics helpers, in `api/internal/testdb/testdb_test.go`:

```go
// Unanalyzed leaves a database whose tables have no statistics however many
// rows they get, and Analyze gives them statistics.
func TestStatisticsStates(t *testing.T) {
	db := testdb.Fresh(t)
	db.Unanalyzed(t)
	ctx := context.Background()
	user := db.NewUser(t, "UTC")
	_, err := db.Owner.Exec(ctx, `INSERT INTO gray.tasks (project_id, title, overdue_mode, created_by)
		SELECT $1, 't' || g, 'stay', $2 FROM generate_series(1, 100) g`, db.PersonalProject(t, user), user)
	require.NoError(t, err)
	db.RequireNoStatistics(t)
	db.Analyze(t)
	var n int
	require.NoError(t, db.Owner.QueryRow(ctx,
		`SELECT count(*) FROM pg_stats WHERE schemaname = 'gray' AND tablename = 'tasks'`).Scan(&n))
	assert.Positive(t, n)
}
```

- [ ] **Step 2: Run** `GRAY_REQUIRE_DOCKER=1 go test -count=1 ./internal/testdb/`; expect a build failure: `db.Unanalyzed undefined`.

- [ ] **Step 3: Implement the helpers** in `api/internal/testdb/testdb.go`, adding `os/exec` to its imports (it imports `net/url` and `strings` already):

```go
// grayTables are the tables in schema gray, for the statistics helpers.
var grayTables = []string{"gray.users", "gray.projects", "gray.project_members", "gray.tasks",
	"gray.task_events", "gray.labels", "gray.task_labels", "gray.comments", "gray.filters"}

// Unanalyzed turns autovacuum off on every table in gray, as the owner, so
// that the database stays as one Postgres has never analyzed however many
// rows it gets, and fails the test if any table has statistics already.
// Call it before seeding. It changes this database's tables, not a role.
func (db *DB) Unanalyzed(t testing.TB) {
	t.Helper()
	ctx := context.Background()
	for _, table := range grayTables {
		if _, err := db.Owner.Exec(ctx, `ALTER TABLE `+table+` SET (autovacuum_enabled = false)`); err != nil {
			t.Fatalf("testdb: turn autovacuum off on %s: %v", table, err)
		}
	}
	db.RequireNoStatistics(t)
}

// RequireNoStatistics fails the test if Postgres holds statistics on any
// column of a table in gray.
func (db *DB) RequireNoStatistics(t testing.TB) {
	t.Helper()
	var n int
	if err := db.Owner.QueryRow(context.Background(),
		`SELECT count(*) FROM pg_stats WHERE schemaname = 'gray'`).Scan(&n); err != nil {
		t.Fatalf("testdb: read pg_stats: %v", err)
	}
	if n != 0 {
		t.Fatalf("testdb: %d columns in gray have statistics; the database is not unanalyzed", n)
	}
}

// Analyze gathers statistics on every table in gray, as the owner. A table
// under 30,000 rows (300 times the default statistics target) is read
// whole, so its statistics are the same on every run.
func (db *DB) Analyze(t testing.TB) {
	t.Helper()
	if _, err := db.Owner.Exec(context.Background(), `ANALYZE `+strings.Join(grayTables, ", ")); err != nil {
		t.Fatalf("testdb: analyze: %v", err)
	}
}

// LimitCPU limits the container this database lives in to cpus CPUs with
// docker update, for a measurement made by hand. The container is every
// database's in this test binary, so a test that calls it runs alone
// (-run). It finds the container by the host port in OwnerURL.
func (db *DB) LimitCPU(t testing.TB, cpus string) {
	t.Helper()
	u, err := url.Parse(db.OwnerURL)
	if err != nil {
		t.Fatalf("testdb: parse the owner's URL: %v", err)
	}
	out, err := exec.Command("docker", "ps", "--format", "{{.ID}} {{.Ports}}").Output()
	if err != nil {
		t.Fatalf("testdb: docker ps: %v", err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		id, ports, _ := strings.Cut(line, " ")
		if strings.Contains(ports, ":"+u.Port()+"->5432/tcp") {
			if out, err := exec.Command("docker", "update", "--cpus", cpus, id).CombinedOutput(); err != nil {
				t.Fatalf("testdb: docker update --cpus %s %s: %v: %s", cpus, id, err, out)
			}
			return
		}
	}
	t.Fatalf("testdb: no container publishes port %s", u.Port())
}
```

Run `GRAY_REQUIRE_DOCKER=1 go test -count=1 ./internal/testdb/`; expect PASS.

- [ ] **Step 4: Write the measurement**, `api/internal/ops/measure_seqscan_test.go`:

```go
//go:build measure

package ops_test

import (
	"context"
	"encoding/json"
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

	table := []string{"| Operation | On (ms) | Off (ms) | Verdict |", "|---|---|---|---|"}
	var disabled []string
	for _, m := range measurements(tdb, f) {
		// One call with the setting off, recorded, for the statements.
		if m.before != nil {
			m.before(t)
		}
		rec.start()
		require.NoError(t, m.run(ctx, recOps, recPool, measureTargets-1), m.name)
		sent := rec.stop()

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
		table = append(table, fmt.Sprintf("| %s | %.2f | %.2f | %s |", m.name, ms(on), ms(off), verdict))
		for _, s := range sent {
			for _, node := range disabledNodes(t, ctx, recPool, s) {
				disabled = append(disabled, fmt.Sprintf("- %s: %s: `%s`", m.name, node, summary(s.sql)))
			}
		}
	}
	t.Logf("\n%s\n\nDisabled nodes with sequential scans off:\n%s", strings.Join(table, "\n"), strings.Join(disabled, "\n"))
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
			return o.DeleteTask(ctx, f.caller, ref("delete", k))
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
			return o.DeleteLabel(ctx, f.caller, f.gone[k])
		}},
		{name: "create a project", run: func(ctx context.Context, o *ops.Ops, _ *db.Pool, k int) error {
			_, err := o.CreateProject(ctx, f.caller, wire.ProjectCreate{Name: fmt.Sprintf("new %d", k)})
			return err
		}},
		{name: "delete a project", run: func(ctx context.Context, o *ops.Ops, _ *db.Pool, k int) error {
			return o.DeleteProject(ctx, f.caller, f.doomed[k])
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
// shape in which roll-forward's read scanned gray.tasks (design, W3). Every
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
	u.RawQuery = q.Encode()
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

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

// summary is sql on one line, cut to 90 bytes.
func summary(sql string) string {
	s := strings.Join(strings.Fields(sql), " ")
	if len(s) > 90 {
		s = s[:90] + "..."
	}
	return s
}
```

- [ ] **Step 5: Run it.** `gofmt -l .` prints nothing; `go vet ./...` and `go vet -tags measure ./...` pass. Then, with no other test binary running: `GOMAXPROCS=1 GRAY_REQUIRE_DOCKER=1 go test -tags measure -count=1 -timeout 60m -run '^TestMeasureSequentialScansOff$' -v ./internal/ops/`. It logs, for each state, the table and the disabled nodes, and fails on an operation that does not meet the criterion. If anything fails, run it once more and keep both logs. Apply the criterion and the stop rule at the top of this task.

- [ ] **Step 6: Record the results** in the design: insert, before `## Appendix A. Migration 0011`, a section

```markdown
## 12. Measured while building

### 12.1 D6 on the writes, sign-in, roll-forward and the safety check (section 5.4)

Measured with `TestMeasureSequentialScansOff` (`api/internal/ops/measure_seqscan_test.go`, build tag `measure`) at commit `<the Task 1 commit>`, migration 0011 without its fence and `firstStatement` as on `main`: postgres:18-alpine limited to one CPU, `GOMAXPROCS=1`, each operation 15 times with each setting, alternating, the setting given as a session parameter. Median milliseconds through `ops`, or through the statements `internal/auth` and the safety check send.
```

followed by the two logged tables, under "Unanalyzed" and "Analyzed", the disabled-node lists as logged, and one closing line: "D6 passes the plan's criterion (off at most 25% plus 1 ms above on, in both states)" or "D6 fails it for: ..." with the operations and both runs' numbers. Replace `<the Task 1 commit>` with the short SHA of Task 1's commit.

- [ ] **Step 7: Commit** `git commit -m "test: measure sequential scans off on the writes, sign-in, roll-forward and the safety check"`. If D6 failed, stop here (see the stop rule).

---

### Task 3: JIT and sequential scans off in every transaction, and again in the filter's savepoint

**Context.** D6 and D9: `internal/db`'s `firstStatement`, the statement that starts every request transaction, gains `set_config('jit', 'off', true)` and `set_config('enable_seqscan', 'off', true)`, each for the transaction only. With sequential scans off, statements on `gray.tasks` reach it through `(project_id, id)`, where the policies' array can be the index condition; without it, the list's short ids, its page and roll-forward scanned every user's tasks in a database with few projects (W1, W3, W6). The filter's savepoint gets its own `SET LOCAL enable_seqscan = off`, second, after JIT: its settings are whole in themselves, and the plan tests run `setUpFilter` in transactions that `firstStatement` did not start. The filter keeps its own `SET LOCAL jit = off`, which `CLAUDE.md` forbids removing.

**Files:**
- Modify: `api/internal/db/db.go`, `api/internal/store/filterquery.go`
- Test: `api/internal/db/enforce_test.go`, `api/internal/db/timeout_test.go`, `api/internal/store/source_test.go`, `api/internal/store/filterquery_test.go`, `api/internal/store/filterquery_db_test.go`

- [ ] **Step 1: Write the failing tests.**

`api/internal/db/enforce_test.go`, `TestFirstStatement`: the pinned text becomes

```go
	assert.Equal(t, "SELECT set_config('app.current_user_id', $1, true), set_config('role', 'none', true), "+
		"set_config('statement_timeout', '9s', true), set_config('lock_timeout', '5s', true), "+
		"set_config('jit', 'off', true), set_config('enable_seqscan', 'off', true)", firstStatement)
```

and its doc comment ends: "...and bounds every statement and every lock wait, and turns JIT and sequential scans off, each for the transaction only (...)".

`api/internal/db/timeout_test.go`, after `TestTransactionsHaveStatementAndLockTimeouts` (7.2(h)):

```go
// Every transaction, WithUser's and WithNobody's, turns JIT and sequential
// scans off from its first statement, for the transaction only: the
// session keeps the server's defaults, so nothing outlives the transaction
// on a pooled connection (membership design, D6 and D9).
func TestTransactionsTurnOffJITAndSequentialScans(t *testing.T) {
	ctx := context.Background()
	tdb := testdb.Fresh(t)
	user := tdb.NewUser(t, "UTC")
	raw, pool := oneConn(t, tdb)
	read := func(q interface {
		QueryRow(context.Context, string, ...any) pgx.Row
	}) (jit, seqscan string) {
		require.NoError(t, q.QueryRow(ctx, `SELECT current_setting('jit'), current_setting('enable_seqscan')`).
			Scan(&jit, &seqscan))
		return jit, seqscan
	}
	check := func(tx pgx.Tx) error {
		jit, seqscan := read(tx)
		assert.Equal(t, "off", jit)
		assert.Equal(t, "off", seqscan)
		return nil
	}
	require.NoError(t, pool.WithUser(ctx, user, check))
	require.NoError(t, pool.WithNobody(ctx, check))

	jit, seqscan := read(raw)
	assert.Equal(t, "on", jit, "JIT stayed off after its transaction")
	assert.Equal(t, "on", seqscan, "sequential scans stayed off after their transaction")
}
```

`api/internal/store/source_test.go`, `TestFilterSequence`: add, after the `filterJITSQL` assertion,

```go
	assert.Equal(t, `SET LOCAL enable_seqscan = off`, filterSeqScanSQL)
```

and the order becomes

```go
	assert.Equal(t, []string{"filterJITSQL", "filterSeqScanSQL", "filterTimeoutSQL", "filterTimezoneSQL",
		"filterSearchPathSQL", "filterRoleSQL"}, execs)
```

Its doc comment: "setUpFilter runs exactly the six settings, in order, ... JIT goes off first, so that no statement after it is compiled, and sequential scans second, both inside the savepoint, so that rolling back the savepoint restores them with the rest."

`api/internal/store/filterquery_test.go`: `txState` gains the setting, and `TestTaskIDsMatchingLeavesTheTransactionAsItWas` sets it far from the filter's:

```go
type txState struct {
	Role, SearchPath, TimeZone, Timeout, JIT, SeqScan string
	UserID                                            uuid.UUID
}

func readState(t *testing.T, ctx context.Context, tx pgx.Tx) txState {
	t.Helper()
	var s txState
	require.NoError(t, tx.QueryRow(ctx, `
		SELECT current_user, current_setting('search_path'), current_setting('TimeZone'),
		       current_setting('statement_timeout'), current_setting('jit'), current_setting('enable_seqscan'),
		       gray.current_user_id()`).
		Scan(&s.Role, &s.SearchPath, &s.TimeZone, &s.Timeout, &s.JIT, &s.SeqScan, &s.UserID))
	return s
}
```

In the test, add `` `SET LOCAL enable_seqscan = on`, `` after `` `SET LOCAL jit = on`, `` and expect

```go
		require.Equal(t, txState{"gray_app", "public", "Europe/Paris", "7s", "on", "on", a}, before)
```

Its comment and `txState`'s list the sequential-scan setting with the others.

`api/internal/store/filterquery_db_test.go`, after `TestSetUpFilterSetsTheStatementTimeout`:

```go
// setUpFilter turns sequential scans off for the filter, whatever the
// transaction says, and rolling back the savepoint turns them back to the
// transaction's own.
func TestSetUpFilterTurnsSequentialScansOff(t *testing.T) {
	t.Parallel()
	tdb := testdb.Fresh(t)
	ctx := context.Background()
	pool, err := db.Open(ctx, tdb.AppURL)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	user := tdb.NewUser(t, "UTC")
	require.NoError(t, pool.WithUser(ctx, user, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `SET LOCAL enable_seqscan = on`)
		require.NoError(t, err)
		sp, err := tx.Begin(ctx)
		require.NoError(t, err)
		require.NoError(t, setUpFilter(ctx, sp, "UTC", filterStatementTimeout))
		var got string
		require.NoError(t, sp.QueryRow(ctx, `SELECT current_setting('enable_seqscan')`).Scan(&got))
		assert.Equal(t, "off", got)
		require.NoError(t, sp.Rollback(ctx))
		require.NoError(t, tx.QueryRow(ctx, `SELECT current_setting('enable_seqscan')`).Scan(&got))
		assert.Equal(t, "on", got)
		return nil
	}))
}
```

- [ ] **Step 2: Run** `GRAY_REQUIRE_DOCKER=1 go test -count=1 ./internal/db/ ./internal/store/`. Expect: `internal/db` fails `TestFirstStatement` (the text differs) and `TestTransactionsTurnOffJITAndSequentialScans` (`jit` is `on`); `internal/store` fails to build (`undefined: filterSeqScanSQL`).

- [ ] **Step 3: Implement.** In `api/internal/db/db.go`, the comment and constant become:

```go
// firstStatement starts every transaction, in one round trip. Each of its
// settings is for the transaction only (set_config's third argument):
//
//   - It sets the current user.
//   - It resets the role to gray_app's own: a session-level SET ROLE that
//     buggy code once left on the connection would otherwise carry into
//     every later transaction on it. 'none' is the value SET ROLE NONE
//     gives the role setting.
//   - It bounds every later statement of the transaction at
//     statementTimeout, so that no statement runs on after its request's
//     10-second deadline. A filter sets its own shorter timeout inside a
//     savepoint, which rolling the savepoint back undoes, back to this one.
//   - It bounds every wait for a lock at lockTimeout, so that a request
//     queued behind another's row lock gives up well within its deadline.
//   - It turns JIT off. Postgres compiles a plan whose estimated cost is
//     over jit_above_cost before it reads the first row, and the statement
//     timeout does not interrupt the compiler; no request's plan gained
//     from it where it was measured (membership design, D9). A filter
//     turns it off again in its savepoint (internal/store).
//   - It turns sequential scans off, so that a statement reaches
//     gray.tasks through an index, where the policies' membership array is
//     the index condition, and reads none of another user's rows: without
//     it the list's short ids, its page and roll-forward read every user's
//     tasks in a database with few projects (membership design, D6). It
//     only steers: a statement no index can serve still scans.
//
// A statement or lock timeout ends the statement with SQLSTATE 57014 or
// 55P03, both db.Timeout.
const firstStatement = `SELECT set_config('app.current_user_id', $1, true), set_config('role', 'none', true), ` +
	`set_config('statement_timeout', '` + statementTimeout + `', true), ` +
	`set_config('lock_timeout', '` + lockTimeout + `', true), ` +
	`set_config('jit', 'off', true), set_config('enable_seqscan', 'off', true)`
```

and `WithUser`'s doc comment: "The first statement sets app.current_user_id to userID, resets the role to gray_app's, sets the statement and lock timeouts, and turns JIT and sequential scans off, all local to the transaction, ...".

In `api/internal/store/filterquery.go`, the settings block becomes

```go
const (
	filterJITSQL        = `SET LOCAL jit = off`
	filterSeqScanSQL    = `SET LOCAL enable_seqscan = off`
	filterTimeoutSQL    = `SELECT set_config('statement_timeout', $1, true)`
	filterTimezoneSQL   = `SELECT set_config('TimeZone', $1, true)`
	filterSearchPathSQL = `SET LOCAL search_path = pg_catalog, pg_temp`
	filterRoleSQL       = `SET LOCAL ROLE gray_filter`
)
```

its comment's first paragraph reads "JIT compilation and sequential scans are off, the statement timeout bounds the filter ... Each is transaction-local, and rolling back to the savepoint undoes all six together.", and a paragraph follows the JIT one:

```go
// Sequential scans are off, second, so that the filter reaches gray.tasks
// through the index the policies' membership array can be the condition
// of, and reads no other user's row in a plan Postgres would otherwise
// choose (membership design, D6). Every request transaction already turns
// them off (internal/db's firstStatement); the filter does it again so
// that its settings are whole in themselves, as it does JIT's, and because
// the plan tests run setUpFilter in transactions that statement did not
// start. The fence in api.tasks, not this setting, is what keeps the
// filter's expressions off other users' rows.
```

In `setUpFilter`, after the JIT `Exec`:

```go
	if _, err := sp.Exec(ctx, filterSeqScanSQL); err != nil {
		return wrap("turn off sequential scans for the filter", err)
	}
```

`TaskIDsMatching`'s doc comment: "It opens a savepoint; in it turns JIT and sequential scans off and sets a 2-second statement timeout, ... That undoes the six settings together ...".

- [ ] **Step 4: Run** `gofmt -l .`, `go vet ./...`, then `GRAY_REQUIRE_DOCKER=1 go test -count=1 ./...`; expect PASS, including `TestFilterNeverCompilesWithJIT`, whose `forceJIT` turns JIT back on inside the transaction.

- [ ] **Step 5: Commit** `git commit -m "feat: JIT and sequential scans off in every transaction and every filter"`.

---

### Task 4: The fence in `api.tasks`, and first-reference column weights

**Context.** D5 and D12. Migration 0011 gains its last step: `api.tasks` reads `gray.tasks_computed` through a sub-query ending in `OFFSET 0`, the fence. Postgres never pushes a condition into such a sub-query, so a filter's expressions run only on rows that have passed the policies, whatever the plan. This changes what the filter package's plan-size model counts: behind the fence, the sub-query computes a column the filter names once a row, and each reference above the fence is one node. So a column's weight becomes what its *first* reference adds to the plan. Measured while writing this plan, as the rewritten `TestColumnsMatchTheView` measures it: `labels` 82, `is_overdue` 60, `is_ready` 29, `due_date` 16, `is_recurring` 3, every other column at most 2. The weights are set from what the test logs on your machine, not copied. The fenced sub-query is aliased `fence` (appendix A says `c`), so that plans name it (plan's call 2).

**Files:**
- Modify: `api/migrations/0011_membership_array.up.sql`, `api/internal/filter/allowlist.go`, `api/internal/filter/filter.go`, `api/internal/store/filterquery.go` (comment), `api/internal/filter/filtertest/filtertest.go` (comment)
- Test: `api/internal/dbtest/view_test.go`, `api/internal/store/filterquery_db_test.go`, `api/internal/filter/kinds_test.go`

- [ ] **Step 1: Write the failing tests.** In `api/internal/dbtest/view_test.go`, after `TestViewOptions`:

```go
// api.tasks reads gray.tasks_computed through a sub-query that ends in
// OFFSET 0, the fence, which Postgres never pushes a condition into, so a
// filter's expressions run only on rows the policies have passed
// (migration 0011). The sub-query names its columns, so a column added to
// gray.tasks_computed cannot reach api.tasks by accident.
func TestAPITasksIsFenced(t *testing.T) {
	db := testdb.Fresh(t)
	var def string
	require.NoError(t, db.Owner.QueryRow(context.Background(),
		`SELECT pg_get_viewdef('api.tasks'::regclass)`).Scan(&def))
	assert.Contains(t, def, "FROM gray.tasks_computed c")
	assert.Contains(t, def, "OFFSET 0) fence")
	assert.NotContains(t, def, "c.*")
}
```

In `api/internal/store/filterquery_db_test.go`, `TestColumnsMatchTheView`'s doc comment becomes

```go
// filter.Columns and filter.ColumnType are the columns of api.tasks and
// their types, in order; and each column's weight in filter bounds what its
// first reference adds to the plan of the migrated view, within a tenth
// and never less, as debug_print_plan prints it, while a second reference
// adds no more than the model counts for it anyway. When the view changes,
// this fails until the filter package's data follows.
```

and the loop after `nodes` is defined becomes

```go
	// Behind the fence in api.tasks (migration 0011), the fenced sub-query
	// computes a column the filter names once a row, and every reference
	// above the fence is a plain column reference. A column's weight bounds
	// what its first reference adds to the plan, measured against a filter
	// that names id, which the filter's own SELECT names anyway: the
	// column's expression in the sub-query and its place in the scans
	// above. The filter's NullTest and the column's name are left out, as
	// the cost model counts each on its own. A column the plan carries
	// already, such as id, adds nothing and is held to 1.
	base := nodes(`id IS NULL`)
	for _, c := range filter.Columns {
		measured := max(nodes(c+` IS NULL`)-base, 1)
		weight := filter.ColumnWeight(c)
		assert.GreaterOrEqual(t, weight, measured, "the weight of %s", c)
		assert.LessOrEqual(t, weight, measured+measured/10+1, "the weight of %s", c)
		t.Logf("%s: %d nodes its first reference, weight %d", c, measured, weight)
		// A second reference adds its NullTest and one column reference,
		// never the expression again: charged to every reference, the
		// weight overcounts all but the first.
		second := nodes(c+` IS NULL AND `+c+` IS NOT NULL`) - nodes(c+` IS NULL`)
		assert.LessOrEqual(t, second, 2, "a second reference to %s", c)
	}
```

- [ ] **Step 2: Run** `GRAY_REQUIRE_DOCKER=1 go test -count=1 -run 'TestAPITasksIsFenced|TestColumnsMatchTheView' -v ./internal/dbtest/ ./internal/store/`. Expect: `TestAPITasksIsFenced` fails (no `OFFSET 0) fence`); `TestColumnsMatchTheView` fails "a second reference to labels" (and to `is_overdue`, `is_ready`, `due_date`, `is_recurring`), because without the fence each reference brings the whole expression.

- [ ] **Step 3: Add the fence to migration 0011.** Append to the header comment, after item 5:

```sql
-- 6. api.tasks reads gray.tasks_computed through a sub-query that ends in
--    OFFSET 0, the fence. Postgres never pushes a condition into a
--    sub-query with OFFSET, so a filter's expressions run only on rows the
--    policies have passed, whatever plan Postgres chooses; the cost is that
--    every filter reads all of the caller's tasks, selective ones too. The
--    columns, their names, types and order are unchanged; CREATE OR
--    REPLACE would refuse a changed one. The sub-query names its 15
--    columns, so a column added to gray.tasks_computed later cannot reach
--    api.tasks by accident, and is aliased fence, so that plans name it.
--    WHERE NOT is_expired stays outside it. gray_views owns the view, so it
--    is replaced as gray_views, which holds CREATE on the schema for that
--    moment; security_barrier is restated, since CREATE OR REPLACE replaces
--    a view's options, while its grants and owner are kept. The migrating
--    role cannot lock api.tasks in step 0 ("permission denied for view
--    tasks"), so a filter that holds api.tasks and waits for a table can
--    still deadlock with this step: Postgres ends one of the two, and if
--    it ends the migration, the file rolls back whole and internal/migrate
--    records the previous version again, not dirty, so that the migrate
--    Job's retry starts it over.
--    Only api.tasks changes, so gray_app's reads of gray.tasks_computed by
--    id keep their index lookups.
```

and, at the end of the file:

```sql

-- 6. The fence.
GRANT CREATE ON SCHEMA api TO gray_views;
SET ROLE gray_views;
CREATE OR REPLACE VIEW api.tasks WITH (security_barrier = true) AS
SELECT
    id,
    title,
    description,
    project_name AS project,
    labels,
    priority,
    display_due_date AS due_date,
    due_time,
    is_overdue,
    is_ready,
    is_recurring,
    completed_at,
    created_at,
    updated_at
FROM (
    SELECT c.id, c.title, c.description, c.project_name, c.labels, c.priority,
           c.display_due_date, c.due_time, c.is_overdue, c.is_ready, c.is_recurring,
           c.completed_at, c.created_at, c.updated_at, c.is_expired
    FROM gray.tasks_computed c
    OFFSET 0
) AS fence
WHERE NOT is_expired;
RESET ROLE;
REVOKE CREATE ON SCHEMA api FROM gray_views;
```

- [ ] **Step 4: Run** the same command. Expect `TestAPITasksIsFenced` to pass, and `TestColumnsMatchTheView` to fail only on the weights' bounds; its log names each column's first-reference count. Expect `labels` 82, `is_overdue` 60, `is_ready` 29, `due_date` 16, `is_recurring` 3, `id` and `completed_at` 1, the rest 2. Use the logged numbers in step 5.

- [ ] **Step 5: Set the weights.** In `api/internal/filter/allowlist.go`, the `columnWeights` comment and value become (with the logged numbers if they differ; a plain column that logs more than 2 gets its own entry):

```go
// columnWeights are the nodes each computed column of api.tasks adds to the
// plan where a filter names it, for maxPlanNodes. api.tasks reads
// gray.tasks_computed behind a fence (migration 0011): a sub-query ending
// in OFFSET 0 that computes each column a filter names once a row, and
// leaves out the rest. So naming a column brings its expression into the
// plan once, and every later reference is one node: a weight bounds the
// column's first reference, and charging it to every reference, as the
// model does, overcounts the rest. Each is what that first reference adds
// to the plan of Postgres 18, as debug_print_plan prints it, beyond the
// filter's own nodes, which TestColumnsMatchTheView in internal/store
// measures against the migrated view; a column not listed weighs
// plainColumnWeight. The labels are a subquery, planned and started once.
//
// Planning and starting a filter took about 0.18 µs per weighted node on
// the reference machine with JIT off, measured before the fence, when
// every reference brought its column's expression (is_overdue, is_ready,
// due_date, 960 references each), so maxPlanNodes is about 7 ms there, a
// third of the 20 ms a filter may spend before its first row. Under the
// 2,000-byte input limit, is_overdue named 164 times under a BETWEEN that
// copies it counts 20,015; the budget binds where the model counts copies
// the plan may not have, such as an IN that is not one = ANY, and holds if
// the input limit is ever raised. With JIT on, 160 references to
// is_overdue compiled for 4.1 s, and 800 to priority for 1.2 s: no bound
// on the plan that ordinary filters fit under keeps compilation short, so
// the server turns JIT off for every transaction and again for every
// filter (internal/db, firstStatement; internal/store, filterquery.go).
var columnWeights = map[string]int{
	"labels":       82,
	"due_date":     16,
	"is_overdue":   60,
	"is_ready":     29,
	"is_recurring": 3,
}

// plainColumnWeight is the weight of a column columnWeights does not list:
// its first reference adds at most two nodes behind the fence.
const plainColumnWeight = 2
```

Also, in the same file, `maxPlanNodes`' comment: "...with each column counted at its columnWeights, which bound the nodes the view's first reference to it puts in the plan: ...".

In `api/internal/filter/filter.go`, `planWeight` and `ColumnWeight` become

```go
// planWeight is a node's weight in the plan: a column's from columnWeights
// or plainColumnWeight, or 1.
func planWeight(n *pgparse.Node) int {
	if fields := n.GetColumnRef().GetFields(); len(fields) == 1 {
		if w, ok := columnWeights[fields[0].GetString_().GetSval()]; ok {
			return w
		}
		return plainColumnWeight
	}
	return 1
}
```

```go
// ColumnWeight: see ColumnType.
func ColumnWeight(name string) int {
	if !columns[name] {
		return 0
	}
	if w, ok := columnWeights[name]; ok {
		return w
	}
	return plainColumnWeight
}
```

and `ColumnType`'s comment says "ColumnWeight returns the nodes the column's first reference puts in the plan (columnWeights or plainColumnWeight), or 0."

- [ ] **Step 6: Run** `GRAY_REQUIRE_DOCKER=1 go test -count=1 ./internal/filter/... ./internal/store/`. Expect `TestColumnsMatchTheView` to pass, and `TestWeightedSize` (`internal/filter/kinds_test.go`) to fail on its exact counts. Every other filter test, `filtertest.Accepted` and `Rejected` among them, must pass. An accepted filter now refused is a finding to report, not to paper over.

- [ ] **Step 7: Recompute `kinds_test`.** In `TestWeightedSize`, the plan block becomes (with `is_overdue` at W = 60 and a plain column at P = 2; for other measured weights the values are W+4, P+4, 2*(W+1)+5, 2*(1+160*(W+1))+5, 2*(1+164*(W+1))+5, 1+150*(W+1)+3+5 and W+4+4, and the capped case stays `maxPlanNodes+1` while 5*(1+150*(W+1)) > 40,000, that is for W of 53 or more):

```go
	// A_Expr, its name, ColumnRef at 60 and its name, A_Const.
	assert.Equal(t, 64, plan(`is_overdue = true`))
	// A plain column weighs 2.
	assert.Equal(t, 6, plan(`priority = 1`))
	// BETWEEN's left side twice: 2 × (60 + 1) + the A_Expr, its name, its
	// list and two bounds.
	assert.Equal(t, 127, plan(`is_overdue BETWEEN false AND true`))
	// GREATEST of k: 1 + k × 61, twice.
	assert.Equal(t, 2*(1+160*61)+5, plan(`GREATEST(`+strings.Repeat(`is_overdue, `, 159)+`is_overdue) BETWEEN false AND true`))
	// The densest filter the 2,000-byte input allows without an IN that
	// copies: is_overdue named 164 times under a BETWEEN, half the budget.
	assert.Equal(t, 2*(1+164*61)+5, plan(`GREATEST(`+strings.Repeat(`is_overdue, `, 163)+`is_overdue) BETWEEN false AND true`))
	// Counted once per item of an IN that may not be one = ANY, and
	// stopped just past the budget; once for one that is.
	assert.Equal(t, maxPlanNodes+1, plan(`GREATEST(`+strings.Repeat(`is_overdue, `, 149)+`is_overdue) IN (1, 2, 3, 4, 5)`))
	assert.Equal(t, 1+150*61+3+5, plan(`GREATEST(`+strings.Repeat(`is_overdue, `, 149)+`is_overdue) IN (true, false, true, false, true)`))
	// A simple CASE's test is planned once.
	assert.Equal(t, 64+4, plan(`CASE is_overdue WHEN true THEN 1 WHEN false THEN 2 END`))
```

- [ ] **Step 8: Fix the comments that quote the old numbers.** `api/internal/store/filterquery.go`, the JIT paragraph: "...and compiling takes time in proportion to the plan: is_overdue's expression alone is 60 nodes. Review measured 10.6 to 18.5 s for a filter of under 2,000 bytes naming it 160 times, before the fence in api.tasks computed each column once a row, against 0.13 s with JIT off. ...". `api/internal/store/filterquery_db_test.go`, `TestReviewAttacksAreRefusedOrFast`: the comment above the "JIT, without labels" attack becomes "// The densest plan that fits in 2,000 bytes: is_overdue named 164 times under a BETWEEN, 20,015 weighted nodes in the model." `api/internal/filter/filtertest/filtertest.go`, `JITAttack`'s comment: "...GREATEST of refs references to is_overdue, a 60-node expression in the view, computed once a row behind the fence since migration 0011, under BETWEEN, which copies it. ...".

- [ ] **Step 9: Run** `gofmt -l .`, `go vet ./...`, `GRAY_REQUIRE_DOCKER=1 go test -count=1 ./...` and `go test -count=1 -run '^$' -fuzz '^FuzzParse$' -fuzztime 30s ./internal/filter/`; expect PASS. If a database at version 11 exists locally from Task 1, recreate it.

- [ ] **Step 10: Commit** `git commit -m "feat: fence api.tasks (migration 0011, step 6) and weigh a column's first reference"`.

---

### Task 5: The list chooses its page first and finds short ids in one pass

**Context.** D7 and D8. Today's `listTasksSQL` (`api/internal/store/tasks.go`) builds every match's labels and label ids before it keeps a page, and finds each page row's short id by two index probes per caller project. Appendix B's statement picks the page from ids and sort keys first (`page`), reads the page's rows by id, and finds short ids by one window (`lag`/`lead` in id order) over the caller's tasks, read project by project. That per-project read has no bound on the id, so it reaches `(project_id, id)` only because sequential scans are off (Task 3); without the setting it scanned the table (W1). Today's statement is kept in a test as the reference, and every column of every row must equal it. D8's condition is measured once, by hand: if the window costs more than 20 ms beyond the probes for a page of 1, small pages fall back to the probes.

**Files:**
- Modify: `api/internal/store/tasks.go`, `docs/superpowers/specs/2026-12-03-membership-performance-design.md` (section 12.3)
- Create: `api/internal/store/plans_db_test.go`, `api/internal/store/list_db_test.go`, `api/internal/store/measure_list_test.go`

- [ ] **Step 1: Write the plan helpers**, `api/internal/store/plans_db_test.go`:

```go
package store

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"
)

// planRoot is the root of the one plan in EXPLAIN (..., FORMAT JSON)'s
// output.
func planRoot(t *testing.T, raw string) map[string]any {
	t.Helper()
	var out []map[string]any
	require.NoError(t, json.Unmarshal([]byte(raw), &out))
	require.Len(t, out, 1)
	root, ok := out[0]["Plan"].(map[string]any)
	require.True(t, ok, "no plan in %s", raw)
	return root
}

// explainPlan runs EXPLAIN (ANALYZE, VERBOSE, FORMAT JSON) of sql with args
// in tx and returns the plan's root.
func explainPlan(t *testing.T, ctx context.Context, tx pgx.Tx, sql string, args ...any) map[string]any {
	t.Helper()
	var raw string
	require.NoError(t, tx.QueryRow(ctx, "EXPLAIN (ANALYZE, VERBOSE, FORMAT JSON) "+sql, args...).Scan(&raw))
	return planRoot(t, raw)
}

// isFence reports whether n is the fence: the sub-query scan in api.tasks
// aliased fence (migration 0011).
func isFence(n map[string]any) bool {
	return n["Node Type"] == "Subquery Scan" && n["Alias"] == "fence"
}

// walkPlan calls fn on every node of a plan, InitPlans and SubPlans
// included, with whether the node lies beneath the fence.
func walkPlan(n map[string]any, belowFence bool, fn func(n map[string]any, belowFence bool)) {
	fn(n, belowFence)
	children, _ := n["Plans"].([]any)
	for _, c := range children {
		if m, ok := c.(map[string]any); ok {
			walkPlan(m, belowFence || isFence(n), fn)
		}
	}
}

// nodeText is every string a plan node shows but its children's: its
// conditions, filters and output.
func nodeText(n map[string]any) string {
	var parts []string
	for k, v := range n {
		if k == "Plans" {
			continue
		}
		switch v := v.(type) {
		case string:
			parts = append(parts, v)
		case []any:
			for _, e := range v {
				if s, ok := e.(string); ok {
					parts = append(parts, s)
				}
			}
		}
	}
	return strings.Join(parts, "\n")
}

// seqScansOfTasks counts the plan's sequential scans of gray.tasks.
func seqScansOfTasks(root map[string]any) int {
	n := 0
	walkPlan(root, false, func(node map[string]any, _ bool) {
		if node["Node Type"] == "Seq Scan" && node["Relation Name"] == "tasks" {
			n++
		}
	})
	return n
}

// readsTable reports whether the plan under n reads relation.
func readsTable(n map[string]any, relation string) bool {
	found := false
	walkPlan(n, false, func(node map[string]any, _ bool) {
		if node["Relation Name"] == relation {
			found = true
		}
	})
	return found
}
```

- [ ] **Step 2: Write the tests**, `api/internal/store/list_db_test.go`:

```go
package store

import (
	"context"
	"fmt"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/db"
	"github.com/eswan18/gray/api/internal/testdb"
)

// listTasksBeforeSQL is listTasksSQL as it was before the page was chosen
// first and the short ids came from a window (membership design, D7 and
// D8): the reference TestListMatchesTheOldList holds the list to. It never
// named a membership function, so it still runs.
const listTasksBeforeSQL = `WITH ` + myProjects + `
SELECT ` + taskColumns + `
FROM (
    SELECT t.* FROM gray.tasks_computed t
    WHERE t.id = ANY($1::uuid[]) AND ($2::uuid IS NULL OR t.project_id = $2::uuid)
    ORDER BY ` + taskListOrder + `
    LIMIT $5 OFFSET $6
) t CROSS JOIN ` + shortID + `
ORDER BY ` + taskListOrder

// listUser is a user TestListMatchesTheOldList lists the tasks of.
type listUser struct {
	id       uuid.UUID
	projects []uuid.UUID // personal, second
	live     []uuid.UUID // the user's tasks in gray.tasks_computed
}

// The list returns what the list before it returned: every column of every
// row, in order, for every sort key in both directions, pages of 1, 7 and
// 200 at offsets, with and without a project, over random sets of tasks
// with deleted tasks, deleted projects and ties on every sort key, before
// and after the tables are analyzed. Every user's tasks stay in the table
// as other users' tasks.
func TestListMatchesTheOldList(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	tdb := testdb.Fresh(t)
	tdb.Unanalyzed(t)
	pool, err := db.Open(ctx, tdb.AppURL)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	seed := uint64(time.Now().UnixNano())
	t.Logf("seed %d", seed)
	rng := rand.New(rand.NewPCG(seed, 11))
	var users []listUser
	for range 6 {
		users = append(users, seedListUser(t, ctx, tdb, rng))
	}
	for _, state := range []string{"unanalyzed", "analyzed"} {
		if state == "analyzed" {
			tdb.Analyze(t)
		}
		for i, u := range users {
			compareLists(t, ctx, pool, u, fmt.Sprintf("%s, user %d, seed %d", state, i, seed))
		}
	}
}

// seedListUser makes a user with a personal and a second project and 10 to
// 60 tasks over them, as the owner, with titles, priorities, due dates and
// times, modes and completions drawn from small sets so that every sort
// key has ties; then deletes about a fifth of the tasks, and the second
// project one time in four.
func seedListUser(t *testing.T, ctx context.Context, tdb *testdb.DB, rng *rand.Rand) listUser {
	t.Helper()
	u := listUser{id: tdb.NewUser(t, "UTC")}
	u.projects = []uuid.UUID{tdb.PersonalProject(t, u.id)}
	require.NoError(t, tdb.AsUser(t, u.id, func(tx pgx.Tx) error {
		var p uuid.UUID
		err := tx.QueryRow(ctx, `SELECT gray.create_project('second')`).Scan(&p)
		u.projects = append(u.projects, p)
		return err
	}))
	titles := []string{"alpha", "beta", "Gamma", "delta"}
	modes := []string{"stay", "bump_today", "expire"}
	var ids []uuid.UUID
	for range 10 + rng.IntN(51) {
		var due *int
		if rng.IntN(3) > 0 {
			d := rng.IntN(21) - 10
			due = &d
		}
		var id uuid.UUID
		require.NoError(t, tdb.Owner.QueryRow(ctx, `
			INSERT INTO gray.tasks (project_id, title, priority, due_date, due_time, overdue_mode,
			    completed_at, created_by)
			VALUES ($1, $2, $3, current_date + $4::integer,
			    CASE WHEN $5::boolean AND $4::integer IS NOT NULL THEN time '09:00' END, $6,
			    CASE WHEN $7::boolean THEN now() - make_interval(hours => $8::integer) END, $9)
			RETURNING id`,
			u.projects[rng.IntN(2)], titles[rng.IntN(len(titles))], 1+rng.IntN(4), due, rng.IntN(3) == 0,
			modes[rng.IntN(len(modes))], rng.IntN(3) == 0, rng.IntN(48), u.id).Scan(&id))
		ids = append(ids, id)
	}
	var touched, deleted []uuid.UUID
	for _, id := range ids {
		if rng.IntN(4) == 0 {
			touched = append(touched, id)
		}
		if rng.IntN(5) == 0 {
			deleted = append(deleted, id)
		}
	}
	_, err := tdb.Owner.Exec(ctx, `UPDATE gray.tasks SET title = title WHERE id = ANY($1)`, touched)
	require.NoError(t, err)
	_, err = tdb.Owner.Exec(ctx, `UPDATE gray.tasks SET deleted_at = now() WHERE id = ANY($1)`, deleted)
	require.NoError(t, err)
	if rng.IntN(4) == 0 {
		_, err = tdb.Owner.Exec(ctx, `UPDATE gray.projects SET deleted_at = now() WHERE id = $1`, u.projects[1])
		require.NoError(t, err)
	}
	require.NoError(t, tdb.AsUser(t, u.id, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id FROM gray.tasks_computed`)
		if err != nil {
			return err
		}
		u.live, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		return err
	}))
	return u
}

// compareLists runs the list and the list before it over u's live tasks
// for every sort, direction, page and project, in one transaction, so that
// both see one now(), and requires their rows to be equal.
func compareLists(t *testing.T, ctx context.Context, pool *db.Pool, u listUser, name string) {
	t.Helper()
	pages := []Page{{Limit: 1}, {Limit: 7, Offset: 3}, {Limit: 200}}
	projects := []*uuid.UUID{nil, &u.projects[1]}
	require.NoError(t, pool.WithUser(ctx, u.id, func(tx pgx.Tx) error {
		for _, sort := range append([]string{""}, taskSortKeys...) {
			for _, desc := range []bool{false, true} {
				for _, pg := range pages {
					for _, project := range projects {
						pg.Sort, pg.Desc = sort, desc
						rows, err := tx.Query(ctx, listTasksBeforeSQL, u.live, project, pg.Sort, pg.Desc, pg.Limit, pg.Offset)
						require.NoError(t, err)
						want, err := collect(rows, scanTask)
						require.NoError(t, err)
						got, err := ListTasks(ctx, tx, u.live, project, pg)
						require.NoError(t, err)
						require.Equal(t, want, got, "%s: sort %q, desc %v, limit %d, offset %d, project %v",
							name, sort, desc, pg.Limit, pg.Offset, project != nil)
					}
				}
			}
		}
		return nil
	}))
}

// The list builds a task's labels and label ids for the rows of its page
// alone, not for every task the filter matched (membership design, D7): a
// caller with 600 tasks of 5 labels each, the filter true and a page of 10
// run each label subplan at most 10 times, with and without statistics.
func TestListBuildsLabelsForThePageOnly(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	tdb := testdb.Fresh(t)
	tdb.Unanalyzed(t)
	pool, err := db.Open(ctx, tdb.AppURL)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	user := tdb.NewUser(t, "UTC")
	project := tdb.PersonalProject(t, user)
	_, err = tdb.Owner.Exec(ctx, `INSERT INTO gray.labels (project_id, name)
		SELECT $1, 'l' || g FROM generate_series(1, 5) g`, project)
	require.NoError(t, err)
	_, err = tdb.Owner.Exec(ctx, `INSERT INTO gray.tasks (project_id, title, overdue_mode, created_by)
		SELECT $1, 't' || g, 'stay', $2 FROM generate_series(1, 600) g`, project, user)
	require.NoError(t, err)
	_, err = tdb.Owner.Exec(ctx, `INSERT INTO gray.task_labels (task_id, label_id, project_id)
		SELECT t.id, l.id, $1 FROM gray.tasks t, gray.labels l WHERE t.project_id = $1 AND l.project_id = $1`, project)
	require.NoError(t, err)
	var ids []uuid.UUID
	require.NoError(t, tdb.AsUser(t, user, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id FROM gray.tasks_computed`)
		if err != nil {
			return err
		}
		ids, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		return err
	}))
	require.Len(t, ids, 600)

	for _, state := range []string{"unanalyzed", "analyzed"} {
		if state == "analyzed" {
			tdb.Analyze(t)
		}
		require.NoError(t, pool.WithUser(ctx, user, func(tx pgx.Tx) error {
			root := explainPlan(t, ctx, tx, listTasksSQL, ids, (*uuid.UUID)(nil), "", false, 10, 0)
			subplans := 0
			walkPlan(root, false, func(n map[string]any, _ bool) {
				if n["Parent Relationship"] != "SubPlan" || !readsTable(n, "task_labels") {
					return
				}
				subplans++
				loops, _ := n["Actual Loops"].(float64)
				assert.LessOrEqual(t, loops, 10.0, "%s: %v ran %v times", state, n["Subplan Name"], loops)
			})
			assert.GreaterOrEqual(t, subplans, 2, "%s: the labels and label ids subplans", state)
			return nil
		}))
	}
}
```

- [ ] **Step 3: Run** `GRAY_REQUIRE_DOCKER=1 go test -count=1 -run 'TestListMatchesTheOldList|TestListBuildsLabelsForThePageOnly' -v ./internal/store/`. Expect `TestListBuildsLabelsForThePageOnly` to fail: each label subplan ran 600 times. `TestListMatchesTheOldList` passes, comparing today's list with itself; it is the guard for step 4.

- [ ] **Step 4: Replace the list.** In `api/internal/store/tasks.go`, add after `taskListOrder`:

```go
// listPage is a WITH item, page: the ids and sort keys of the tasks among
// $1 that are in project $2, or in any project when $2 is NULL, in
// taskListOrder, paged by $5 and $6. It names no label column of
// gray.tasks_computed, so the view builds none for it.
const listPage = `page AS MATERIALIZED (
    SELECT t.id, t.display_due_date, t.priority, t.created_at, t.updated_at, t.title, t.completed_at
    FROM gray.tasks_computed t
    WHERE t.id = ANY($1::uuid[]) AND ($2::uuid IS NULL OR t.project_id = $2::uuid)
    ORDER BY ` + taskListOrder + `
    LIMIT $5 OFFSET $6
)`
```

and replace `listTasksSQL` and its comment with:

```go
	// The tasks of listPage's page, in taskListOrder, each read by id from
	// gray.tasks_computed, so that a task's labels and label ids are built
	// for the page alone, not for every match (membership design, D7). The
	// page and the lookups run in one statement, so they share one snapshot
	// and one now(); the final ORDER BY repeats the page's, which ends in
	// the id and so is total.
	//
	// The short ids come from one pass of a window over the caller's tasks,
	// deleted ones and those of deleted projects included, read one of the
	// caller's projects at a time: lag and lead in id order are each task's
	// neighbours, the ones shortID's probes find, and the formula is
	// shortID's. The window has no PARTITION BY, so the filter to the page's
	// ids cannot be pushed below it. Both CTEs are MATERIALIZED and the
	// window is filtered by an array of the page's ids, so that no estimate
	// can put the window inside a nested loop. It costs the caller's task
	// count once a list, where the probes cost two descents per project for
	// each row of the page (D8).
	//
	// The per-project read has no bound on the id: only the setting that
	// every transaction turns sequential scans off with (internal/db's
	// firstStatement) keeps Postgres reading each project through
	// (project_id, id) rather than scanning the whole table, which it did
	// for a caller beside one user with many tasks in one project (W1).
	// TestRequestsReadOnlyTheCallersRows holds it for the shapes that tempt
	// a scan, and TestListMatchesTheOldList holds the rows to the list's
	// earlier statement.
	listTasksSQL = `WITH ` + myProjects + `,
` + listPage + `,
sid AS MATERIALIZED (
    SELECT n.id, left(n.hex, greatest(4,
               (strpos((('x' || n.hex)::bit(128) # ('x' || n.prev)::bit(128))::text, '1') - 1) / 4 + 1,
               (strpos((('x' || n.hex)::bit(128) # ('x' || n.next)::bit(128))::text, '1') - 1) / 4 + 1
           )) AS short_id
    FROM (
        SELECT w.id, replace(w.id::text, '-', '') AS hex,
               replace(w.prev::text, '-', '') AS prev, replace(w.next::text, '-', '') AS next
        FROM (
            SELECT x.id, lag(x.id) OVER o AS prev, lead(x.id) OVER o AS next
            FROM my_projects m CROSS JOIN LATERAL (
                SELECT x.id FROM gray.tasks x WHERE x.project_id = m.project_id OFFSET 0
            ) x
            WINDOW o AS (ORDER BY x.id)
        ) w
        WHERE w.id = ANY (ARRAY(SELECT id FROM page))
    ) n
)
SELECT ` + taskColumns + `
FROM page p CROSS JOIN LATERAL (
    SELECT c.* FROM gray.tasks_computed c WHERE c.id = p.id LIMIT 1
) t LEFT JOIN LATERAL (
    SELECT sid.short_id FROM sid WHERE sid.id = t.id
) s ON true
ORDER BY ` + taskListOrder
```

In the file's second comment block (Task 1's text), replace the paragraph "Both are found at a cost ..." with:

```go
// Both are found at a cost that depends on the caller's own tasks alone,
// never on other users': each reads gray.tasks one of the caller's
// projects at a time, through the index on (project_id, id) (migration
// 0009), and row-level security still applies to every row read. A get
// and a resolve find a task's neighbours by shortID's probes, whose row
// comparisons only that index can serve; a list finds its page's by one
// window over the caller's tasks (listTasksSQL), which reaches the index
// because every transaction turns sequential scans off. Reading gray.tasks
// whole, or along its primary key, would also read other users' tasks,
// only for the policy to drop them; and a short id taken from neighbours
// in the whole table would depend on, and so reveal something of, other
// users' task ids.
```

- [ ] **Step 5: Run** `gofmt -l .`, `go vet ./...`, `GRAY_REQUIRE_DOCKER=1 go test -count=1 ./internal/store/ ./internal/ops/ ./internal/api/`. Expect PASS: the two new tests, and unchanged `TestShortIDsAndReferencesMatchTheDefinition` and `TestShortIDsReadOnlyTheCallersTasks`.

- [ ] **Step 6: Measure D8's condition**, `api/internal/store/measure_list_test.go`:

```go
//go:build measure

package store

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/db"
	"github.com/eswan18/gray/api/internal/testdb"
)

// D8's condition (membership design, section 10), measured once by hand:
// a page of 1 for a 10,000-task, 20-project account, at one CPU, in both
// statistics states, with the window (listTasksSQL) and with shortID's
// probes for the page's rows (listTasksProbesSQL). If the window costs more
// than 20 ms beyond the probes, small pages fall back to the probes. Run:
//
//	cd api && GOMAXPROCS=1 GRAY_REQUIRE_DOCKER=1 go test -tags measure -count=1 -timeout 30m \
//	    -run '^TestMeasureListShortIDs$' -v ./internal/store/

// listTasksProbesSQL is listTasksSQL with shortID's probes for each row of
// the page in place of the window.
const listTasksProbesSQL = `WITH ` + myProjects + `,
` + listPage + `
SELECT ` + taskColumns + `
FROM page p CROSS JOIN LATERAL (
    SELECT c.* FROM gray.tasks_computed c WHERE c.id = p.id LIMIT 1
) t CROSS JOIN ` + shortID + `
ORDER BY ` + taskListOrder

func TestMeasureListShortIDs(t *testing.T) {
	for _, analyzed := range []bool{false, true} {
		name := "unanalyzed"
		if analyzed {
			name = "analyzed"
		}
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			tdb := testdb.Fresh(t)
			tdb.LimitCPU(t, "1")
			tdb.Unanalyzed(t)
			pool, err := db.Open(ctx, tdb.AppURL)
			require.NoError(t, err)
			t.Cleanup(pool.Close)
			user := tdb.NewUser(t, "UTC")
			projects := []uuid.UUID{tdb.PersonalProject(t, user)}
			require.NoError(t, tdb.AsUser(t, user, func(tx pgx.Tx) error {
				rows, err := tx.Query(ctx, `SELECT gray.create_project('p' || g) FROM generate_series(1, 19) g`)
				if err != nil {
					return err
				}
				more, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
				projects = append(projects, more...)
				return err
			}))
			_, err = tdb.Owner.Exec(ctx, `INSERT INTO gray.tasks (project_id, title, priority, due_date, overdue_mode, created_by)
				SELECT ($1::uuid[])[1 + g % 20], 't' || g, 1 + g % 4, current_date + g % 40 - 20, 'stay', $2
				FROM generate_series(1, 10000) g`, projects, user)
			require.NoError(t, err)
			if analyzed {
				tdb.Analyze(t)
			}
			var ids []uuid.UUID
			require.NoError(t, tdb.AsUser(t, user, func(tx pgx.Tx) error {
				rows, err := tx.Query(ctx, `SELECT id FROM gray.tasks_computed`)
				if err != nil {
					return err
				}
				ids, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
				return err
			}))

			times := map[string][]float64{}
			sqls := map[string]string{"window": listTasksSQL, "probes": listTasksProbesSQL}
			for i := range 15 {
				order := []string{"window", "probes"}
				if i%2 == 1 {
					order = []string{"probes", "window"}
				}
				for _, which := range order {
					require.NoError(t, pool.WithUser(ctx, user, func(tx pgx.Tx) error {
						var raw string
						if err := tx.QueryRow(ctx, "EXPLAIN (ANALYZE, FORMAT JSON) "+sqls[which],
							ids, (*uuid.UUID)(nil), "", false, 1, 0).Scan(&raw); err != nil {
							return err
						}
						var out []map[string]any
						if err := json.Unmarshal([]byte(raw), &out); err != nil {
							return err
						}
						planning, _ := out[0]["Planning Time"].(float64)
						execution, _ := out[0]["Execution Time"].(float64)
						times[name] = append(times[name], planning+execution)
						return nil
					}))
				}
			}
			med := func(v []float64) float64 {
				s := slices.Clone(v)
				slices.Sort(s)
				return s[len(s)/2]
			}
			window, probes := med(times["window"]), med(times["probes"])
			t.Logf("a page of 1, 10,000 tasks in 20 projects, %s: window %.1f ms, probes %.1f ms", name, window, probes)
			assert.LessOrEqual(t, window, probes+20, "the window costs more than 20 ms beyond the probes: add the fallback")
		})
	}
}
```

Run `go vet -tags measure ./...`, then, alone: `GOMAXPROCS=1 GRAY_REQUIRE_DOCKER=1 go test -tags measure -count=1 -timeout 30m -run '^TestMeasureListShortIDs$' -v ./internal/store/`. Add to the design's section 12 a subsection `### 12.3 D8: a page of 1 (section 10)` (12.2 is D6 for a caller who owns most of the table) with the two logged lines, the commit, and "the window is within 20 ms of the probes; no fallback" or "the window costs N ms beyond the probes; the fallback is in".

- [ ] **Step 7: Only if the measurement failed, add the fallback.** Move `listTasksProbesSQL`, with its comment, from `measure_list_test.go` into `tasks.go`'s constant block (after `listTasksSQL`), and change `ListTasks`' query to choose by the page's size. Two calls with constant SQL, so `TestSQLIsNotBuiltFromInput`'s rule 3 still holds:

```go
// probesPageLimit is the largest page whose short ids come from shortID's
// probes rather than the window: below it the window's pass over every
// task the caller has cost more than two probes per project for each row
// (membership design, section 12.3).
const probesPageLimit = 20
```

```go
	var rows pgx.Rows
	var err error
	if page.Limit <= probesPageLimit {
		rows, err = tx.Query(ctx, listTasksProbesSQL, ids, projectID, page.Sort, page.Desc, page.Limit, page.Offset)
	} else {
		rows, err = tx.Query(ctx, listTasksSQL, ids, projectID, page.Sort, page.Desc, page.Limit, page.Offset)
	}
	if err != nil {
		return nil, wrap("list tasks", err)
	}
```

`TestListMatchesTheOldList`' pages of 1 and 7 then cover the probes and its page of 200 the window, and Task 6's page of 1 and page of 200 do the same. Re-run step 5's command.

- [ ] **Step 8: Commit** `git commit -m "feat: list a page first and find its short ids in one pass"`.

---

### Task 6: The plan tests, one database per shape and statistics state

**Context.** Design 7.1 and 7.2(a), (b), (c). The guarantee that no request statement reads another user's rows rests on plan choice (the policies' index condition and the sequential-scan setting); the guarantee that no filter expression runs on another user's row rests on the fence. These tests hold both for the shapes known to tempt a scan, with counts and plan shapes, never time. Each shape is its own database, built once per statistics state, and shared by the checks, which only read: the caller's 24 tasks (4 deleted) in two projects, with labels, beside another user's 14,000 tasks either in one project ("few projects", W1's and W3's shape) or over 200 ("many projects"). A control shows that, in the few-projects shape with statistics, the list and roll-forward do scan `gray.tasks` once sequential scans are back on, so the test can fail. The rows-read counters (`pg_stat_get_xact_tuples_returned` and `_fetched`) count a row read through an index twice, once as an index entry and once as the row fetched, so the design's "6 times the caller's own rows" is 12 in counter units (plan's call 4).

**Files:**
- Create: `api/internal/store/requests_db_test.go`
- Modify: `api/internal/store/filterquery_db_test.go` (`explainFilterWith`)

- [ ] **Step 1: Let a test add settings after `setUpFilter`.** In `api/internal/store/filterquery_db_test.go`, replace `explainFilter` with:

```go
// explainFilter explains expr as the server runs it: in a savepoint,
// after setUpFilter, with the server's own text around it. It returns the
// EXPLAIN output, read by explainJSON, planRoot or as text.
func explainFilter(t *testing.T, ctx context.Context, tx pgx.Tx, options string, expr filter.Expr) string {
	t.Helper()
	return explainFilterWith(t, ctx, tx, options, expr)
}

// explainFilterWith is explainFilter with settings run after setUpFilter,
// in the filter's savepoint, as the filter's role.
func explainFilterWith(t *testing.T, ctx context.Context, tx pgx.Tx, options string, expr filter.Expr, settings ...string) string {
	t.Helper()
	sp, err := tx.Begin(ctx)
	require.NoError(t, err)
	defer func() { require.NoError(t, sp.Rollback(ctx)) }()
	require.NoError(t, setUpFilter(ctx, sp, "UTC", filterStatementTimeout))
	for _, s := range settings {
		_, err := sp.Exec(ctx, s)
		require.NoError(t, err, s)
	}
	rows, err := sp.Query(ctx, "EXPLAIN ("+options+") "+filterSelectSQL+expr.SQL()+filterEndSQL)
	require.NoError(t, err)
	var lines []string
	for rows.Next() {
		var line string
		require.NoError(t, rows.Scan(&line))
		lines = append(lines, line)
	}
	require.NoError(t, rows.Err())
	return strings.Join(lines, "\n")
}
```

- [ ] **Step 2: Write the tests**, `api/internal/store/requests_db_test.go`:

```go
package store

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/db"
	"github.com/eswan18/gray/api/internal/filter"
	"github.com/eswan18/gray/api/internal/testdb"
	"github.com/eswan18/gray/api/wire"
)

// The plan tests' databases (membership design, section 7.1): one per
// shape and statistics state, every table under 30,000 rows so that ANALYZE
// reads every row and its statistics are the same on every run, and
// autovacuum off, so that the unanalyzed state stays so.

const (
	// otherTasks, otherLinks and otherLabels are the other user's: far
	// more than any bound below allows the caller's requests to read, so
	// that reading them fails a test.
	otherTasks  = 14_000
	otherLinks  = 5_000
	otherLabels = 5_000
	// fenceMarker is a constant every filter here carries, so that a plan
	// shows where the filter's own expressions are evaluated.
	fenceMarker = "fence-marker-0011"
)

// callerTask is one of the caller's 24 tasks as buildShape seeds it, from
// which the tests work out what each request should answer.
type callerTask struct {
	n         int // 1 to 24, the order the shape inserted them in
	id        uuid.UUID
	project   uuid.UUID
	priority  int
	due       *int // days from today
	completed bool
	recurring bool // FREQ=DAILY, bump_next
	labelX    bool // a live link to a label named x
	deleted   bool
}

func (c callerTask) overdue() bool { return c.due != nil && *c.due < 0 && !c.completed }

// shape is one plan-test database.
type shape struct {
	tdb    *testdb.DB
	pool   *db.Pool
	caller uuid.UUID
	tasks  []callerTask // n order
	live   []uuid.UUID  // the caller's tasks in gray.tasks_computed
	// callerRows are the caller's rows of each table, deleted ones included.
	callerRows map[string]int
}

// buildShape builds one shape. The caller has 24 tasks in two projects,
// the last 4 deleted, titled a01 to a24 and described "desc 01" to "desc
// 24", with priorities, due dates, two completions in ten and two
// recurring bump_next tasks overdue; labels x and y in the personal
// project and x, w and u in the second; and a link from each task to its
// project's y or w, and to its x unless n is a multiple of 3, the links of
// tasks 1 and 2 to x deleted. Beside them, another user has otherTasks
// tasks, the first otherLinks with a link each, and otherLabels labels: in
// one project when few is true, the shape in which the list's short ids and
// roll-forward scanned the table (W1, W3), or over 200 projects, the shape
// whose plans started from every project. 100 of the other user's tasks are
// overdue bump_next, so that roll-forward's conditions match rows that are
// not the caller's.
func buildShape(t *testing.T, few, analyzed bool) *shape {
	t.Helper()
	ctx := context.Background()
	tdb := testdb.Fresh(t)
	tdb.Unanalyzed(t)
	pool, err := db.Open(ctx, tdb.AppURL)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	owner := tdb.Owner
	s := &shape{tdb: tdb, pool: pool, caller: tdb.NewUser(t, "UTC")}

	personal := tdb.PersonalProject(t, s.caller)
	var second uuid.UUID
	require.NoError(t, tdb.AsUser(t, s.caller, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT gray.create_project('second')`).Scan(&second)
	}))
	label := map[string]uuid.UUID{}
	for _, l := range []struct {
		key     string
		project uuid.UUID
		name    string
	}{{"px", personal, "x"}, {"py", personal, "y"}, {"sx", second, "x"}, {"sw", second, "w"}, {"su", second, "u"}} {
		var id uuid.UUID
		require.NoError(t, owner.QueryRow(ctx,
			`INSERT INTO gray.labels (project_id, name) VALUES ($1, $2) RETURNING id`, l.project, l.name).Scan(&id))
		label[l.key] = id
	}

	links := 0
	for n := 1; n <= 24; n++ {
		c := callerTask{n: n, project: personal, priority: 1 + n%4, completed: n%5 == 0,
			recurring: n == 18 || n == 19, labelX: n%3 != 0 && n > 2, deleted: n > 20}
		x, other := label["px"], label["py"]
		if n%2 == 0 {
			c.project, x, other = second, label["sx"], label["sw"]
		}
		switch {
		case c.recurring:
			d := -2
			c.due = &d
		case n%3 == 0:
			d := -1
			c.due = &d
		case n%3 == 1:
			d := 5
			c.due = &d
		}
		var rrule, repeat *string
		mode := "stay"
		if c.recurring {
			r, m := "FREQ=DAILY", "schedule"
			rrule, repeat, mode = &r, &m, "bump_next"
		}
		require.NoError(t, owner.QueryRow(ctx, `
			INSERT INTO gray.tasks (project_id, title, description, priority, due_date, rrule, repeat_mode,
			    overdue_mode, completed_at, created_by)
			VALUES ($1, $2, $3, $4, current_date + $5::integer, $6, $7, $8,
			    CASE WHEN $9::boolean THEN now() END, $10)
			RETURNING id`, c.project, fmt.Sprintf("a%02d", n), fmt.Sprintf("desc %02d", n), c.priority,
			c.due, rrule, repeat, mode, c.completed, s.caller).Scan(&c.id))
		linked := []uuid.UUID{other}
		if n%3 != 0 {
			linked = append(linked, x)
		}
		for _, l := range linked {
			_, err := owner.Exec(ctx, `INSERT INTO gray.task_labels (task_id, label_id, project_id) VALUES ($1, $2, $3)`,
				c.id, l, c.project)
			require.NoError(t, err)
			links++
		}
		if n <= 2 {
			_, err := owner.Exec(ctx, `UPDATE gray.task_labels SET deleted_at = now() WHERE task_id = $1 AND label_id = $2`,
				c.id, x)
			require.NoError(t, err)
		}
		s.tasks = append(s.tasks, c)
	}
	var deleted []uuid.UUID
	for _, c := range s.tasks {
		if c.deleted {
			deleted = append(deleted, c.id)
		}
	}
	_, err = owner.Exec(ctx, `UPDATE gray.tasks SET deleted_at = now() WHERE id = ANY($1)`, deleted)
	require.NoError(t, err)
	s.callerRows = map[string]int{"gray.tasks": len(s.tasks), "gray.task_labels": links, "gray.labels": len(label)}

	other := tdb.NewUser(t, "UTC")
	projects := []uuid.UUID{tdb.PersonalProject(t, other)}
	if !few {
		rows, err := owner.Query(ctx, `
			WITH p AS (
			    INSERT INTO gray.projects (name, created_by) SELECT 'o' || g, $1 FROM generate_series(1, 199) g
			    RETURNING id),
			m AS (INSERT INTO gray.project_members (project_id, user_id, role) SELECT id, $1, 'owner' FROM p)
			SELECT id FROM p`, other)
		require.NoError(t, err)
		more, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		require.NoError(t, err)
		projects = append(projects, more...)
	}
	_, err = owner.Exec(ctx, `INSERT INTO gray.labels (project_id, name)
		SELECT ($1::uuid[])[1 + g % cardinality($1::uuid[])], 'o' || g FROM generate_series(1, $2::integer) g`,
		projects, otherLabels)
	require.NoError(t, err)
	_, err = owner.Exec(ctx, `INSERT INTO gray.tasks (project_id, title, description, priority, due_date, rrule,
	        repeat_mode, overdue_mode, created_by)
		SELECT ($1::uuid[])[1 + g % cardinality($1::uuid[])], 'b' || g, 'desc ' || g, 1 + g % 4,
		       current_date + CASE WHEN g <= 100 THEN -2 ELSE g % 60 - 30 END,
		       CASE WHEN g <= 100 THEN 'FREQ=DAILY' END, CASE WHEN g <= 100 THEN 'schedule' END,
		       CASE WHEN g <= 100 THEN 'bump_next' ELSE 'stay' END, $2
		FROM generate_series(1, $3::integer) g`, projects, other, otherTasks)
	require.NoError(t, err)
	// A link on each of the first otherLinks tasks, to its project's first label.
	_, err = owner.Exec(ctx, `
		WITH first AS (
		    SELECT DISTINCT ON (project_id) project_id, id FROM gray.labels
		    WHERE project_id = ANY($1::uuid[]) ORDER BY project_id, name)
		INSERT INTO gray.task_labels (task_id, label_id, project_id)
		SELECT t.id, f.id, t.project_id FROM gray.tasks t JOIN first f USING (project_id)
		WHERE t.created_by = $2 AND substr(t.title, 2)::integer <= $3::integer`, projects, other, otherLinks)
	require.NoError(t, err)

	if analyzed {
		tdb.Analyze(t)
	} else {
		tdb.RequireNoStatistics(t)
	}
	require.NoError(t, tdb.AsUser(t, s.caller, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id FROM gray.tasks_computed`)
		if err != nil {
			return err
		}
		s.live, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		return err
	}))
	require.Len(t, s.live, 20)
	return s
}

// liveWhere is the ids of the caller's live tasks that match.
func (s *shape) liveWhere(match func(callerTask) bool) []uuid.UUID {
	var out []uuid.UUID
	for _, c := range s.tasks {
		if !c.deleted && match(c) {
			out = append(out, c.id)
		}
	}
	return out
}

// firstInDefaultOrder is the live task the default order puts first:
// undated tasks last, then by due date, priority and creation, which is n
// order.
func (s *shape) firstInDefaultOrder() uuid.UUID {
	live := slices.DeleteFunc(slices.Clone(s.tasks), func(c callerTask) bool { return c.deleted })
	slices.SortFunc(live, func(a, b callerTask) int {
		switch {
		case (a.due == nil) != (b.due == nil):
			if a.due == nil {
				return 1
			}
			return -1
		case a.due != nil && *a.due != *b.due:
			return cmp.Compare(*a.due, *b.due)
		case a.priority != b.priority:
			return cmp.Compare(a.priority, b.priority)
		}
		return cmp.Compare(a.n, b.n)
	})
	return live[0].id
}

// bounds are the most rows-read counts a request of the caller's may reach
// in each table: 6 reads of each of the caller's rows, deleted ones
// included, as TestShortIDsReadOnlyTheCallersTasks bounds its rows, and 12
// in counter units, since the counters count a row read through an index
// twice, as an index entry and as the row fetched. A labels subplan may
// read each of the caller's labels once for each task it builds labels
// for, so gray.labels' bound is per task.
func (s *shape) bounds() map[string]int64 {
	return map[string]int64{
		"gray.tasks":       int64(12 * s.callerRows["gray.tasks"]),
		"gray.task_labels": int64(12 * s.callerRows["gray.task_labels"]),
		"gray.labels":      int64(12 * s.callerRows["gray.labels"] * s.callerRows["gray.tasks"]),
	}
}

// rowsReadSQL is how many rows the transaction has read so far from a
// table and its indexes: those its sequential scans returned, the index
// entries its index scans returned, and the rows its index and bitmap
// scans fetched. Postgres keeps these counters for the transaction, and
// they survive a rollback to a savepoint, so they count a filter's reads.
const rowsReadSQL = `SELECT coalesce(sum(pg_stat_get_xact_tuples_returned(r) + pg_stat_get_xact_tuples_fetched(r)), 0)::bigint
FROM (SELECT $1::text::regclass::oid AS r
      UNION ALL SELECT indexrelid FROM pg_index WHERE indrelid = $1::text::regclass) x`

func rowsRead(t *testing.T, ctx context.Context, tx pgx.Tx) map[string]int64 {
	t.Helper()
	out := map[string]int64{}
	for _, table := range []string{"gray.tasks", "gray.task_labels", "gray.labels"} {
		var n int64
		require.NoError(t, tx.QueryRow(ctx, rowsReadSQL, table).Scan(&n))
		out[table] = n
	}
	return out
}

// markerPlaces reads where marker appears in a filter's plan: how many
// nodes are the fence, in how many nodes beneath a fence the marker
// appears, and in how many in all.
func markerPlaces(root map[string]any, marker string) (fences, below, anywhere int) {
	walkPlan(root, false, func(n map[string]any, belowFence bool) {
		if isFence(n) {
			fences++
		}
		if strings.Contains(nodeText(n), marker) {
			anywhere++
			if belowFence {
				below++
			}
		}
	})
	return fences, below, anywhere
}

// shapeRequest is one of the server's statements on gray.tasks, as a
// request makes it.
type shapeRequest struct {
	name string
	// run makes it through the store's own function and returns the ids of
	// the tasks it answers.
	run func(ctx context.Context, tx pgx.Tx) ([]uuid.UUID, error)
	// explain returns its plan: EXPLAIN (ANALYZE, VERBOSE, FORMAT JSON).
	explain func(ctx context.Context, tx pgx.Tx) map[string]any
	want    []uuid.UUID
	filter  bool // a filter, whose expressions must stay above the fence
}

func taskIDs(list []wire.Task, err error) ([]uuid.UUID, error) {
	var ids []uuid.UUID
	for _, task := range list {
		ids = append(ids, task.ID)
	}
	return ids, err
}

// shapeRequests are the list (a page of 200 and of 1), a get, a resolve,
// roll-forward's read, and the filters of design 7.2(a), each carrying
// fenceMarker.
func shapeRequests(t *testing.T, s *shape) []shapeRequest {
	t.Helper()
	ctx := context.Background()
	var today wire.Date
	require.NoError(t, s.pool.WithUser(ctx, s.caller, func(tx pgx.Tx) error {
		me, err := GetMe(ctx, tx)
		today = me.Today
		return err
	}))
	target := s.tasks[10].id
	lo, hi, err := prefixRange(hexOf(target)[:8])
	require.NoError(t, err)
	explain := func(sql string, args ...any) func(context.Context, pgx.Tx) map[string]any {
		return func(ctx context.Context, tx pgx.Tx) map[string]any { return explainPlan(t, ctx, tx, sql, args...) }
	}
	list := func(limit int) shapeRequest {
		return shapeRequest{
			name: fmt.Sprintf("the list, a page of %d", limit),
			run: func(ctx context.Context, tx pgx.Tx) ([]uuid.UUID, error) {
				return taskIDs(ListTasks(ctx, tx, s.live, nil, Page{Limit: limit}))
			},
			explain: explain(listTasksSQL, s.live, (*uuid.UUID)(nil), "", false, limit, 0),
		}
	}
	page200, page1 := list(200), list(1)
	page200.want, page1.want = s.live, []uuid.UUID{s.firstInDefaultOrder()}
	requests := []shapeRequest{page200, page1,
		{
			name: "a get",
			run: func(ctx context.Context, tx pgx.Tx) ([]uuid.UUID, error) {
				task, err := GetTask(ctx, tx, target)
				return []uuid.UUID{task.ID}, err
			},
			explain: explain(getTaskSQL, target),
			want:    []uuid.UUID{target},
		},
		{
			name: "a resolve",
			run: func(ctx context.Context, tx pgx.Tx) ([]uuid.UUID, error) {
				id, err := ResolveTask(ctx, tx, hexOf(target)[:8])
				return []uuid.UUID{id}, err
			},
			explain: explain(resolveTaskSQL, lo, hi),
			want:    []uuid.UUID{target},
		},
		{
			name: "roll-forward's read",
			run: func(ctx context.Context, tx pgx.Tx) ([]uuid.UUID, error) {
				tasks, err := OverdueToRoll(ctx, tx, today, nil, 1000)
				var ids []uuid.UUID
				for _, o := range tasks {
					ids = append(ids, o.ID)
				}
				return ids, err
			},
			explain: explain(overdueToRollSQL, today, (*wire.Date)(nil), 1000, uuid.Nil),
			want:    s.liveWhere(func(c callerTask) bool { return c.recurring && c.overdue() }),
		},
	}
	everyColumn := `id IS NOT NULL AND title IS NOT NULL AND description IS NOT NULL AND project IS NOT NULL
		AND labels IS NOT NULL AND priority IS NOT NULL AND (due_date IS NULL OR due_date IS NOT NULL)
		AND (due_time IS NULL OR due_time IS NOT NULL) AND is_overdue IS NOT NULL AND is_ready IS NOT NULL
		AND is_recurring IS NOT NULL AND (completed_at IS NULL OR completed_at IS NOT NULL)
		AND created_at IS NOT NULL AND updated_at IS NOT NULL`
	for _, f := range []struct {
		name, where string
		match       func(callerTask) bool
	}{
		{"the default filter", filter.DefaultTaskFilter, func(c callerTask) bool { return !c.completed }},
		{"true", `true`, func(callerTask) bool { return true }},
		{"a label", `'x' = ANY(labels)`, func(c callerTask) bool { return c.labelX }},
		{"a title", `title >= 'a'`, func(callerTask) bool { return true }},
		{"a priority", `priority = 1`, func(c callerTask) bool { return c.priority == 1 }},
		{"overdue", `is_overdue`, func(c callerTask) bool { return c.overdue() }},
		{"an ordering on the description", `description < 'desc 10'`, func(c callerTask) bool { return c.n < 10 }},
		{"every column", everyColumn, func(callerTask) bool { return true }},
	} {
		expr := parseFilter(t, `(`+f.where+`) AND title <> '`+fenceMarker+`'`)
		requests = append(requests, shapeRequest{
			name: "the filter " + f.name,
			run: func(ctx context.Context, tx pgx.Tx) ([]uuid.UUID, error) {
				return TaskIDsMatching(ctx, tx, expr, "UTC")
			},
			explain: func(ctx context.Context, tx pgx.Tx) map[string]any {
				return planRoot(t, explainFilter(t, ctx, tx, "ANALYZE, VERBOSE, FORMAT JSON", expr))
			},
			want:   s.liveWhere(f.match),
			filter: true,
		})
	}
	return requests
}

// No request reads another user's rows, in either shape or statistics
// state (membership design, 7.2(a), (b) and (c)).
func TestRequestsReadOnlyTheCallersRows(t *testing.T) {
	t.Parallel()
	for _, few := range []bool{true, false} {
		for _, analyzed := range []bool{false, true} {
			name := map[bool]string{true: "few projects", false: "many projects"}[few] + ", " +
				map[bool]string{false: "unanalyzed", true: "analyzed"}[analyzed]
			t.Run(name, func(t *testing.T) {
				s := buildShape(t, few, analyzed)
				t.Run("reads only the caller's rows", func(t *testing.T) { readsOnlyTheCallersRows(t, s) })
				t.Run("the fence holds under a scan", func(t *testing.T) { fenceHoldsUnderAScan(t, s) })
				t.Run("the policy function runs once a statement", func(t *testing.T) { policyFunctionRunsOnce(t, s) })
				if few {
					t.Run("the control scans", func(t *testing.T) { controlScans(t, s, analyzed) })
				}
			})
		}
	}
}

// Each request, through the store's own function, reads no more of
// gray.tasks, gray.task_labels and gray.labels than bounds allows, far
// below the other user's rows; its plan has no sequential scan of
// gray.tasks; a filter's own expressions sit on the fence or above it; and
// it answers exactly the caller's expected tasks.
func readsOnlyTheCallersRows(t *testing.T, s *shape) {
	ctx := context.Background()
	for _, r := range shapeRequests(t, s) {
		require.NoError(t, s.pool.WithUser(ctx, s.caller, func(tx pgx.Tx) error {
			before := rowsRead(t, ctx, tx)
			got, err := r.run(ctx, tx)
			require.NoError(t, err, r.name)
			after := rowsRead(t, ctx, tx)
			for table, bound := range s.bounds() {
				read := after[table] - before[table]
				t.Logf("%s: %d of %s", r.name, read, table)
				assert.LessOrEqual(t, read, bound, "%s read more of %s than the caller has", r.name, table)
			}
			assert.ElementsMatch(t, r.want, got, r.name)

			root := r.explain(ctx, tx)
			assert.Zero(t, seqScansOfTasks(root), "%s: a sequential scan of gray.tasks", r.name)
			if r.filter {
				fences, below, anywhere := markerPlaces(root, fenceMarker)
				assert.Equal(t, 1, fences, "%s: the fence", r.name)
				assert.Zero(t, below, "%s: the filter is evaluated beneath the fence", r.name)
				assert.Positive(t, anywhere, "%s: the marker is nowhere in the plan", r.name)
			}
			return nil
		}))
	}
}

// Under a plan forced to scan gray.tasks whole, in the filter's own
// savepoint, the filter's expressions still run only on the fence or above
// it: the fence, not the choice of scan, keeps them off other users' rows
// (7.2(b)).
func fenceHoldsUnderAScan(t *testing.T, s *shape) {
	ctx := context.Background()
	expr := parseFilter(t, `title >= 'a' AND title <> '`+fenceMarker+`'`)
	require.NoError(t, s.pool.WithUser(ctx, s.caller, func(tx pgx.Tx) error {
		root := planRoot(t, explainFilterWith(t, ctx, tx, "ANALYZE, VERBOSE, FORMAT JSON", expr,
			`SET LOCAL enable_indexscan = off`, `SET LOCAL enable_indexonlyscan = off`,
			`SET LOCAL enable_bitmapscan = off`, `SET LOCAL enable_seqscan = on`))
		assert.Positive(t, seqScansOfTasks(root), "the scan was not forced")
		fences, below, anywhere := markerPlaces(root, fenceMarker)
		assert.Equal(t, 1, fences)
		assert.Zero(t, below, "the filter is evaluated beneath the fence")
		assert.Positive(t, anywhere)
		return nil
	}))
}

// gray.member_project_ids() runs once a statement, as an InitPlan, and no
// condition evaluated row by row calls it: for a list of 1,000, a filter,
// a get and a resolve (7.2(c)). Every node that shows a call is the root
// of an InitPlan run at most once.
func policyFunctionRunsOnce(t *testing.T, s *shape) {
	ctx := context.Background()
	target := s.tasks[10].id
	lo, hi, err := prefixRange(hexOf(target)[:8])
	require.NoError(t, err)
	require.NoError(t, s.pool.WithUser(ctx, s.caller, func(tx pgx.Tx) error {
		plans := map[string]map[string]any{
			"the list": explainPlan(t, ctx, tx, listTasksSQL, s.live, (*uuid.UUID)(nil), "", false, 1000, 0),
			"a get":    explainPlan(t, ctx, tx, getTaskSQL, target),
			"a resolve": explainPlan(t, ctx, tx, resolveTaskSQL, lo, hi),
			"a filter": planRoot(t, explainFilter(t, ctx, tx, "ANALYZE, VERBOSE, FORMAT JSON", parseFilter(t, "true"))),
		}
		for name, root := range plans {
			calls, ran := 0, 0
			walkPlan(root, false, func(n map[string]any, _ bool) {
				if !strings.Contains(nodeText(n), "member_project_ids(") {
					return
				}
				calls++
				assert.Equal(t, "InitPlan", n["Parent Relationship"], "%s: a %v calls gray.member_project_ids()", name, n["Node Type"])
				loops, _ := n["Actual Loops"].(float64)
				assert.LessOrEqual(t, loops, 1.0, "%s: %v ran %v times", name, n["Subplan Name"], loops)
				if loops == 1 {
					ran++
				}
			})
			assert.Positive(t, calls, "%s: nothing calls gray.member_project_ids()", name)
			assert.Positive(t, ran, "%s: no InitPlan of gray.member_project_ids() ran", name)
		}
		return nil
	}))
}

// The control: with sequential scans back on after the first statement,
// the list and roll-forward's read scan gray.tasks in the few-projects
// shape once it has statistics, as they did before D6 (W1, W3). If they do
// not, the shape tempts no scan and the tests above prove nothing about
// the setting: raise otherTasks, keeping every table under 30,000 rows,
// until they do. Without statistics it is logged, not asserted.
func controlScans(t *testing.T, s *shape, analyzed bool) {
	ctx := context.Background()
	require.NoError(t, s.pool.WithUser(ctx, s.caller, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `SET LOCAL enable_seqscan = on`)
		require.NoError(t, err)
		me, err := GetMe(ctx, tx)
		require.NoError(t, err)
		scans := map[string]int{
			"the list": seqScansOfTasks(explainPlan(t, ctx, tx, listTasksSQL, s.live, (*uuid.UUID)(nil), "", false, 200, 0)),
			"roll-forward's read": seqScansOfTasks(explainPlan(t, ctx, tx, overdueToRollSQL,
				me.Today, (*wire.Date)(nil), 1000, uuid.Nil)),
		}
		for name, n := range scans {
			t.Logf("%s, sequential scans on: %d sequential scans of gray.tasks", name, n)
			if analyzed {
				assert.Positive(t, n, "%s does not scan gray.tasks without the setting: the shape tempts no scan", name)
			}
		}
		return nil
	}))
}
```

- [ ] **Step 3: Run** `gofmt -l .`, `go vet ./...`, `GRAY_REQUIRE_DOCKER=1 go test -count=1 -run '^TestRequestsReadOnlyTheCallersRows$' -v ./internal/store/`. Expect PASS, and read the logs: every request's counts far below the other user's (tens to hundreds, against tens of thousands), and the control's scans in "few projects, analyzed". If the control fails, raise `otherTasks` (up to 29,000, with `otherLinks` and `otherLabels` unchanged) until it scans; if it never scans under 30,000 rows a table, stop and report: the design's claim that W1 and W3 reproduce in a test-sized shape does not hold.

- [ ] **Step 4: Show the test can fail.** Temporarily delete `, set_config('enable_seqscan', 'off', true)` from `firstStatement` (`api/internal/db/db.go`) and `filterSeqScanSQL`'s `Exec` from `setUpFilter`, and re-run step 3's command. Expect "reads only the caller's rows" to fail in "few projects, analyzed" for the list and roll-forward's read, with counts in the tens of thousands of `gray.tasks` and a sequential scan. Restore both and re-run; expect PASS. Do not commit the temporary change.

- [ ] **Step 5: Run** `GRAY_REQUIRE_DOCKER=1 go test -count=1 ./...` and `GRAY_REQUIRE_DOCKER=1 go test -race -count=1 ./internal/store/`; expect PASS.

- [ ] **Step 6: Commit** `git commit -m "test: requests read only the caller's rows, one database per shape"`.

---

### Task 7: Documentation

**Context.** The design (section 8, "Documentation, in the same pull request") lists what each document gains. Three standing rules change on purpose: `CLAUDE.md`'s list of `SECURITY DEFINER` functions, the functions `gray_filter` may execute, and the quoted `firstStatement`. This task changes only Markdown.

**Files:**
- Modify: `CLAUDE.md`, `docs/superpowers/specs/2026-11-30-schema-design.md`, `docs/superpowers/specs/2026-11-30-server-design.md`, `docs/superpowers/specs/2026-12-03-membership-performance-design.md` (`README.md`'s "When a migration fails" changed with the review fixes of Task 1)

- [ ] **Step 1: `CLAUDE.md`.**
  1. In "Database", the short-ids bullet becomes: "Short ids and task references read `gray.tasks` one of the caller's projects at a time, through the index on `(project_id, id)` (migration 0009), so their cost depends on the caller's own tasks, never on other users'. A get and a resolve find a task's neighbours by probes whose row comparisons with the project only that index can serve (`internal/store/tasks.go`): written as a bound on `id` alone, Postgres may walk the primary key through other users' tasks. A list finds its page's by one window over the caller's tasks, read project by project by equality on `project_id`; that read has no bound on the id, and goes through the index only because every transaction turns sequential scans off (`firstStatement`). Without the setting it scanned every user's tasks; `TestRequestsReadOnlyTheCallersRows` pins it, one database per shape."
  2. The current-user bullet quotes the new statement: `SELECT set_config('app.current_user_id', $1, true), set_config('role', 'none', true), set_config('statement_timeout', '9s', true), set_config('lock_timeout', '5s', true), set_config('jit', 'off', true), set_config('enable_seqscan', 'off', true)`.
  3. The definer bullet: "The `SECURITY DEFINER` functions are exactly `gray.member_project_ids`, `gray.ensure_user` and `gray.create_project`, each with `SET search_path = gray, pg_temp`. ..." (the rest unchanged).
  4. The `EXECUTE` bullet: "`gray_filter` may execute only `gray.current_user_id` and `gray.member_project_ids`, which the views and the policies call."
  5. In "Server", the filter-limits bullet gains: "The plan-size bound (`maxPlanNodes`, 40,000) counts each column the filter names at its weight once (`columnWeights`, `internal/filter/allowlist.go`), the expression the fence in `api.tasks` computes for it once a row, and every reference and copy at `plainColumnWeight`, besides what Postgres adds that the parse tree lacks (a simple CASE's comparisons, a missing ELSE, a date keyword's cast, a gating Result). A weight is the most its first reference measured in `TestColumnsMatchTheView`'s databases, an empty one and three seeded shapes in both statistics states, plus a quarter; the same test holds that a second reference or a copy adds at most 2 nodes, and that the model never counts fewer nodes than the plan. Given `maxExpandedNodes`, no filter counts more than 8,273, so the plan budget binds nothing while the fence stands; `FuzzParse` holds the count to 4 times the evaluated size plus 273. Never raise a weight or `maxExpandedNodes`, or remove the fence, without re-deriving that bound (the comment on `columnWeights`)."
  6. The trap "**Filters run with JIT off.**" becomes: "**JIT is off in every transaction, and again in every filter.** Postgres compiles a plan before it reads the first row, and checks the statement timeout only once the compiler returns; an accepted filter compiled for 10 to 18 seconds. `firstStatement` turns JIT off for every request transaction, and the filter turns it off again, first in its savepoint, so that its settings are whole in themselves and a transaction that turned it back on, as `TestFilterNeverCompilesWithJIT` does, still runs no filter compiled. Remove neither: `TestFirstStatement` and `TestFilterSequence` pin them."
  7. The trap "**A query outside `db.WithUser` or `db.WithNobody` is impossible by design**": "Each is one transaction whose first statement sets the current user, resets the role, sets the timeouts and turns JIT and sequential scans off, ...".
  8. Four new traps, after the JIT trap:
     - "**The fence in `api.tasks` is what keeps a filter's expressions off other users' rows.** `api.tasks` reads `gray.tasks_computed` through a sub-query aliased `fence` that ends in `OFFSET 0`, which Postgres never pushes a condition into, so a filter's expressions run only on rows the policies have passed, whatever the plan. Never remove it, and keep its inner column list explicit, so that a column added to `gray.tasks_computed` cannot reach `api.tasks` by accident. It costs every filter a read of all the caller's tasks, selective ones too. `TestAPITasksIsFenced` and `TestRequestsReadOnlyTheCallersRows` pin it."
     - "**Every request transaction runs with sequential scans off.** `firstStatement` turns `enable_seqscan` off for the transaction, and the filter turns it off again in its savepoint (`TestFilterSequence`). It only steers: a query no index can serve still scans, silently. The list's short-id window and roll-forward's read reach `gray.tasks` through `(project_id, id)` only because of it; without it both read every user's tasks in a database with few projects. `TestRequestsReadOnlyTheCallersRows` catches a regression for the task routes, one database per shape, and its control shows the shape tempts a scan; a new statement elsewhere has no such test unless you add one."
     - "**A policy tests membership as `X = ANY ((SELECT gray.member_project_ids())::uuid[])`.** Both the scalar sub-select and the cast are required. The sub-select makes Postgres call the function once a statement, as an InitPlan; a bare call runs once a row again. The cast makes `= ANY` compare with the array; without it, `= ANY ((SELECT ...))` is a sub-query comparison and fails with \"operator does not exist: uuid = uuid[]\". `TestPoliciesTestMembershipByArray` checks every policy."
     - "**A migration that changes policies on several tables locks them all first, all at once or none, and never queues.** As 0011 does (`TestMembershipMigrationLocksItsTablesFirst`): a `DO` block asks for every such table in one `LOCK TABLE ... IN ACCESS EXCLUSIVE MODE NOWAIT`, and, while a request holds one, again every 50 ms, giving up after 30 seconds; a failed attempt's subtransaction rolls back and releases what it took, and `SET LOCAL statement_timeout` sits above the deadline. A plain `LOCK` queues: it can deadlock with a request that holds one table and waits for another, and every request queues behind it. The migrating role cannot lock a view `gray_views` owns, so a migration that also replaces one keeps a small deadlock window. A migration that fails on a lock (55P03, 40P01) is rolled back whole, and `migrate.Up` records the previous version again, not dirty, so the migrate Job's retry starts it over (`TestUpUndoesOnlyALockFailure`)."
     - "**A label is looked up by key, one link at a time.** `gray.tasks_computed`'s `labels` and `label_ids`, and the store's `removeTaskLabelsSQL`, find each live link's label in a `LATERAL` sub-query ending in `OFFSET 0` (migration 0011, step 7). Written as a join, Postgres planned it, in small databases with statistics, as a merge join that read `gray.labels` whole along `labels_pkey`, the policy only a filter, every user's labels, whatever the sequential-scan setting. Never join links to labels, or any table to another, where a whole-index walk could serve the join; `TestEveryStatementReadsOnlyTheCallersRows` catches it."
     - "**Find `task_labels` rows by task.** Since migration 0011 every index on `task_labels` but the primary key leads with `task_id`, so a statement that names links only by `label_id` or `project_id` reaches them by skip scanning or reading a whole index, every user's entries. Deleting a label names its links by `task_id = ANY` of its project's tasks (`unlinkLabelSQL`)."
     - In "Tests": "A new kind of request, or a new statement in one, goes in `everyRequest` (`internal/store/statements_db_test.go`), which replays every statement of every kind in 40 small databases in each statistics state and requires every scan of a table of `gray` to be bounded by an equality on its index's leading column."
     - In "Database", after the migrations bullet: "A migration file holds no transaction control: no `BEGIN`, `COMMIT` or other statement that ends its transaction, and function bodies dollar-quoted, not `BEGIN ATOMIC`. golang-migrate sends each file as one string, which Postgres runs as one transaction, and `migrate.Up` relies on it when it undoes the dirty mark of a migration that failed on a lock (`TestMigrationsAreOneTransaction`)."

- [ ] **Step 2: The schema design** (`2026-11-30-schema-design.md`).
  - 5.3: the first definer item becomes "`gray.member_project_ids()` *(migration 0011; it replaced `gray.is_project_member(project_id)`)*: the current user's live memberships as a `uuid[]`, `'{}'` when there is no current user or no live membership. Every policy that tests membership compares `X = ANY ((SELECT gray.member_project_ids())::uuid[])`, which Postgres evaluates once a statement and can use as an index condition. A policy on `project_members` that queried `project_members` would recurse, so membership is read here." The grants bullet: "...: `gray_filter` gets only `current_user_id` and `member_project_ids` (`is_project_member` before migration 0011); `gray_app` gets all of them."
  - 6.6: a paragraph "*Changed in migration 0011:* the live unique index on `task_labels` is `task_labels_task_id_project_id_label_id_live_key`, on `(task_id, project_id, label_id) WHERE deleted_at IS NULL`, so a task's links are one index descent however many projects the caller has. 0003's `(task_id, project_id)` index stays for the foreign key's cascade, which must reach deleted links. No index leads with `label_id` or `project_id` now, so links are found by task: deleting a label names its links by `task_id = ANY` of its project's tasks."
  - 7: a paragraph "*Changed in migration 0011:* `api.tasks` reads `gray.tasks_computed` through a sub-query aliased `fence` that ends in `OFFSET 0`, with an explicit column list, so a filter's expressions run only on rows the policies have passed. Its columns, names, types and order are unchanged. `gray.tasks_computed`'s `labels` and `label_ids` look each live link's label up by its id in a `LATERAL` sub-query ending in `OFFSET 0` (step 7), which no plan can turn into a walk of every user's labels."
  - 12: the item "Policy cost grows with the number of projects" ends "*Resolved in migration 0011:* the policies compare with `gray.member_project_ids()`'s array, once a statement and as an index condition; sequential scans are off in every request transaction; and `api.tasks` is fenced (the membership design, 2026-12-03)."
  - 14: an entry "- **2026-12-03, membership as an array (5.3, 6.6, 7, 12).** Migration 0011 replaces `gray.is_project_member` with `gray.member_project_ids()` in all 17 policies and drops it, so the definers are still three; leads the live label index with `task_id`; and fences `api.tasks`. Why: the policy cost per row made plans follow the whole database and gave filters a timing side channel (the membership design, section 1)."

- [ ] **Step 3: The server design** (`2026-11-30-server-design.md`).
  - 5.2: the first bullet quotes the new first statement, and gains "It also turns JIT and sequential scans off for the transaction: JIT gained no request anything, and with sequential scans off a statement on `gray.tasks` reaches it through `(project_id, id)`, where the policies' membership array is the index condition (migration 0011)."
  - 9.2: the weights sentence becomes "...at 40,000 nodes, counting each column the filter names once at its weight, what its first reference adds to the plan behind the fence, measured with data and without statistics and with, plus a quarter (`labels` 115, `is_overdue` 75, `is_ready` 37, `due_date` 20, `project` 8, `is_recurring` 4, every other column 3), and every reference and copy at 3; no filter within the expanded-size budget counts more than 8,273, so the plan budget binds nothing while the fence stands...". "**Known limitation: other users' rows.**" and its three bullets and the paragraph after them become: "**Other users' rows** *(resolved in migration 0011, 2026-12-03)*. Every policy once called `gray.is_project_member` for each row read, so a plan could read every user's tasks, run a filter's cheap parts on them before the policy, and build labels slowly. Now the policies compare `project_id = ANY ((SELECT gray.member_project_ids())::uuid[])`, an array computed once a statement that can be an index condition; every request transaction runs with sequential scans off (5.2); and `api.tasks` reads `gray.tasks_computed` behind a fence, `OFFSET 0`, so a filter's expressions run only on rows the policies passed, whatever the plan. A filter reads none of another user's rows in the measured shapes, its time depends on the caller's data, and it pays a floor of about 1 ms per 1,000 of the caller's tasks. `TestRequestsReadOnlyTheCallersRows` holds it, one database per shape, in both statistics states." The short-ids paragraph gains: "Since migration 0011 a list finds its page's short ids by one window over the caller's tasks, read project by project, which reaches the index only because sequential scans are off."
  - 9.3: step 3.1 begins "`SET LOCAL jit = off`, first, then `SET LOCAL enable_seqscan = off`, so that none of the statements after them is compiled and the filter reads `gray.tasks` through an index; ...", and step 3.5 becomes "As `gray_app`, choose the page from the ids and the sort keys, applying `project_id`, the sort, `limit` and `offset`; then read the page's tasks from `gray.tasks_computed` by id, so labels are built for the page alone." "**JIT is off for filters.**" becomes "**JIT is off in every transaction (5.2) and again for filters.**".
  - 10: the intro ends "...item 17 is `0010_user_username` and item 18 is `0011_membership_array`." and a new item: "18. **Membership as an array** (2026-12-03): `gray.member_project_ids()` replaces `gray.is_project_member` in all 17 policies, which test `X = ANY ((SELECT gray.member_project_ids())::uuid[])`; the live unique index on `task_labels` becomes `(task_id, project_id, label_id)`; `api.tasks` reads `gray.tasks_computed` behind an `OFFSET 0` fence; and `gray.tasks_computed` looks a task's labels up one link at a time, by key. The migration locks its seven tables first, all at once or none, asking with `NOWAIT` every 50 ms for up to 30 seconds; a migration that fails on a lock is recorded at the previous version again, not dirty, so that the next run starts it over."
  - 13: a bullet "- **Every statement:** `TestEveryStatementReadsOnlyTheCallersRows` records every statement of 27 kinds of request, the writes included, in 40 small databases in each statistics state, replays them with `EXPLAIN (ANALYZE)`, and requires every scan of a table of `gray` to be bounded by an equality on its index's leading column. `TestColumnsMatchTheView` measures the plan model's weights in an empty database and three seeded shapes in both statistics states, and checks a second reference, copies, and that the model bounds the plan of 366 filters."
  - 13: a bullet "- **Plans:** `TestRequestsReadOnlyTheCallersRows` builds one database per shape (a caller beside another user's 14,000 tasks in one project or over 200) and statistics state, and checks rows read, sequential scans, the fence and the InitPlans for the list, a get, a resolve, roll-forward's read and eight filters, with a control that scans without the setting; `TestListMatchesTheOldList` holds the list to its earlier statement; `TestListBuildsLabelsForThePageOnly`, `TestPoliciesTestMembershipByArray`, `TestMemberProjectIDs`, `TestFilterRoleFailsClosed` and `TestAPITasksIsFenced`. Measurements by hand carry the `measure` build tag."
  - 15: an entry "- **2026-12-03, membership and list performance (5.2, 9.2, 9.3, 10, 13).** Migration 0011, JIT and sequential scans off in every transaction, the list's page first and its short ids in one pass, and first-reference column weights, as the membership design says. Why: plans followed the whole database, filters had a timing side channel, and a list built every match's labels."

- [ ] **Step 4: The membership design.** The status line becomes "**Status:** built on branch `perf` for the recommended answers to D2 and D6, with D6's measurement in section 12; D10 is the owner's, by hand, at rollout. Changes made while building are in section 13." Add, after section 12 and before the appendices:

```markdown
## 13. Changes during the build

- **The fence's alias.** The fenced sub-query is aliased `fence`, not `c`, so that plans and tests name it (`"Alias": "fence"` in `EXPLAIN (FORMAT JSON)`).
- **0011 in two commits.** Steps 0 to 5 came first and step 6 with the column weights, on the branch, before anything was pushed; the file is appendix A with the alias above.
- **First-reference weights** (Task 4), **and the model that charges them once** (the fix round after Task 6). Task 4 set each weight to its first reference in an empty database and charged it to every reference and copy, which refused six shapes `main` accepts. The fix round charges each distinct column once a filter and every reference and copy `plainColumnWeight`, counts what Postgres adds that the parse tree lacks, and measures the weights in seeded databases in both statistics states, plus a quarter (problems 16 to 18; D12; 5.5). The densest filter of the old model counts 1,423; none `main` accepts is refused.
- **Labels and label links read by key** (the fix round, problems 19 and 20). Migration 0011 gained step 7, which replaces `gray.tasks_computed` to look each link's label up by key; `removeTaskLabelsSQL` and `unlinkLabelSQL` changed with it; `TestEveryStatementReadsOnlyTheCallersRows` holds every statement of 27 kinds of request to scans bounded by their index's leading column, and the small shape of `TestRequestsReadOnlyTheCallersRows` has the other user's labels, links, comments and events again.
- **Rows read in counter units.** The counters count a row read through an index twice, so 7.2(a)'s bound is 12 times the caller's rows of a table in counter units (6 reads a row), and gray.labels' bound is per task the labels are built for.
- **One database per shape and state, shared.** 7.2(a), (b), (c) and the control are subtests of `TestRequestsReadOnlyTheCallersRows`, which builds each shape once per statistics state; all four only read.
- **`track_functions` left out of 7.2(c).** `testdb` does not expose the superuser that could set it; the InitPlan assertions stand alone.
- **Step 0 never queues, and a lock failure is not left dirty** (the review of Task 1). Step 0 is a `DO` block retrying `LOCK ... NOWAIT` every 50 ms for up to 30 seconds, not one queued `LOCK` with a lock timeout, which deadlocked with an ordinary request and, failing, left version 11 dirty, so that no retry could run. `migrate.Up` records the previous version again, not dirty, after a migration fails with 55P03 or 40P01, and every migration file must be one transaction (5.1, step 0).
- **Tests the design did not list:** `TestPoliciesTestMembershipByArray`, `TestMembershipMigrationLocksItsTablesFirst`, `TestMembershipMigrationWaitsOutARequest`, `TestMembershipMigrationAndARequestBothComplete`, `TestMembershipMigrationGivesUpAndIsRetried`, `TestUpUndoesOnlyALockFailure`, `TestMigrationsAreOneTransaction`, `TestMemberProjectIDs`, `TestAPITasksIsFenced`, `TestSetUpFilterTurnsSequentialScansOff`, `testdb`'s `Unanalyzed`, `Analyze`, `LimitCPU` and `AtVersion`, and `migrate.UpTo`.
```

plus one line on D8 from section 12.3 (fallback in or not), and any deviation the build made that this list does not name.

- [ ] **Step 5: Check** that nothing still names the old function or index outside history: `grep -rn "is_project_member\|task_labels_project_id_task_id_label_id_live_key" CLAUDE.md README.md api/internal api/cmd` prints nothing (the applied migrations 0003 to 0006 keep their text; the older plans and specs are history and keep theirs, except the sections changed above).

- [ ] **Step 6: Commit** `git commit -m "docs: membership as an array, the fence and sequential scans off"`.

---

### Task 8: Full verification

**Context.** Everything `CLAUDE.md`'s "Commands" lists, the deploy tests with `kustomize`, the image's smoke test, and the whole suite once under a CPU limit, because CI is slow and timing-sensitive tests have failed there before.

**Files:** none, unless a check fails.

- [ ] **Step 1: The commands, from `api/`:**

```sh
gofmt -l .                     # prints nothing
go vet ./...
go vet -tags measure ./...
GRAY_REQUIRE_DOCKER=1 go test -count=1 ./...
GRAY_REQUIRE_DOCKER=1 go test -race -count=1 ./...
go test -count=1 -run '^$' -fuzz '^FuzzParse$' -fuzztime 30s ./internal/filter/
```

and from the repository root, `make types-check` (unchanged: no `wire` change).

- [ ] **Step 2: The deploy tests.** Install `kustomize` 5.8.2, the version the `Go` job pins: download `kustomize_v5.8.2_darwin_arm64.tar.gz` (or your platform's) from `https://github.com/kubernetes-sigs/kustomize/releases/download/kustomize%2Fv5.8.2/`, check it against that release's `checksums.txt` with `shasum -a 256`, and put `kustomize` on `PATH`. Then `GRAY_REQUIRE_KUSTOMIZE=1 go test -count=1 ./internal/deploytest/`. Nothing under `k8s/` changed, so every test should pass as on `main`. The design reports that `TestEnvironmentConfig` ("each environment has its own CLI client") failed on the unmodified branch in the independent check. If it fails here, run the same command in a worktree of `origin/main` (`git worktree add /tmp/gray-main origin/main`): if it fails there too, it is not this change's to fix; say so in the pull request, do not fix it here, and remove the worktree. If it passes on `main`, this branch broke it: fix it.

- [ ] **Step 3: Under a CPU limit.** From `api/`, with every Postgres container this run starts held to half a CPU, and four test binaries sharing a single core of Go:

```sh
docker events --filter type=container --filter event=start --filter image=postgres:18-alpine \
    --format '{{.ID}}' | while read -r id; do docker update --cpus 0.5 "$id" >/dev/null; done &
throttle=$!
GOMAXPROCS=1 GRAY_REQUIRE_DOCKER=1 go test -p 4 -count=1 -timeout 30m ./...
kill $throttle
```

Expect PASS. A test that fails only here is timing-sensitive: fix it by asserting counts or plan shapes instead of time, or by widening a deadline that only bounds a hang, never by skipping it.

- [ ] **Step 4: The image.** From the root, `make smoke-image`; expect PASS: the image migrates a fresh database to version 11, and `serve`'s start-up safety check accepts `gray.member_project_ids()`.

- [ ] **Step 5: Report.** List each command and its result, the D6 and D8 measurements (design section 12), and any `TestEnvironmentConfig` finding. If nothing needed fixing, there is nothing to commit; if something did, commit it as `fix: <what>`. Push and open the pull request only when told to; its description names D2, D6 and D10 as the owner's, links the design's sections 12 and 13, and says that the server and migration 0011 must ship together.

---

## Plan's calls

Decisions the design leaves open or does not mention, each the smallest consistent with it:

1. **0011 in two tasks.** Steps 0 to 5 in Task 1 and step 6 in Task 4, so that every commit leaves the tree green: the fence breaks `TestColumnsMatchTheView`, whose rewrite needs the fence to measure. The file is edited only on this branch, before anything is pushed or previewed; its final text is appendix A's.
2. **The fence's alias is `fence`**, not appendix A's `c`, so that plans name it and tests can find it. It changes nothing a caller sees.
3. **The first-reference measurement** is `nodes(c IS NULL) - nodes(id IS NULL)`, at least 1, as the cost model counts the filter's NullTest and the column's name separately. Verified while writing this plan to reproduce the check's numbers, which a variant with `+ 1` (the design's "baseline's own weight added back") would overstate by one.
4. **Rows-read bounds** are 12 times the caller's rows in counter units (the design's 6 reads a row; the counters count an index read twice), and `gray.labels`' bound is per task, since a labels subplan may read each of the caller's labels for each task. The other user's tables are sized far above every bound.
5. **One database per shape and statistics state**, shared by 7.2(a), (b), (c) and the control as subtests of one test, since `testdb` ties a database's pools to the test that made it.
6. **7.2(c)'s optional `track_functions` check is left out**: `testdb` does not expose the superuser.
7. **`testdb` gains `Unanalyzed`, `RequireNoStatistics`, `Analyze` and `LimitCPU`**, so the plan tests and both measurements share them.
8. **Measurements are tests behind a `measure` build tag**, committed, with their results in the design's new section 12.
9. **D6's criterion** is a median at most 25% plus 1 ms above the setting's absence, for each operation in each state, failing only when an operation fails two runs. Disabled nodes are reported, not failed.
10. **Tests the design did not list**: the policies' form, the migration's lock, the function's fail-closed answers as `gray_app`, the view's fence text, and the filter's sequential-scan setting.
11. **`listPage`** is a constant shared by the list and, if D8's fallback is needed, the probes' statement.
12. **D8's fallback**, if needed, chooses by `page.Limit <= 20` with two constant `Query` calls, which `TestSQLIsNotBuiltFromInput` requires.

## Requirements coverage

| Design | Where |
|---|---|
| Problems 1 and 15, D12, 5.5 | Task 4 |
| Problem 2 | Task 1, step 2 |
| Problem 3 (no psql line) | Task 1, step 4 |
| Problems 4, 7, 13 | Tasks 1 and 7 |
| Problems 5 and 6 | Task 1 (0003's index kept); Task 6 (labels bound) |
| Problems 8, 9, 10, 14 (W1, W6, W3, W4) | Tasks 3, 5 and 6 (shapes, control, step 4) |
| Problem 11 (the fence's floor) | Accepted cost; Task 7 documents it |
| Problem 12, D11, 5.1 step 0 | Task 1 and its review fixes (`TestMembershipMigrationLocksItsTablesFirst`, `TestMembershipMigrationWaitsOutARequest`, `TestMembershipMigrationAndARequestBothComplete`, `TestMembershipMigrationGivesUpAndIsRetried`, `TestUpUndoesOnlyALockFailure`, `TestMigrationsAreOneTransaction`); Task 4 (step 6's comment) |
| D1, D2, 5.1 steps 1 to 4 | Task 1 |
| D3, D4, 5.1 step 5, 5.6 | Task 1 |
| D5, 5.1 step 6 | Task 4 |
| D6, D9, D13, 5.3, 5.4 | Task 2 (measurement), Task 3 |
| D7, D8, 5.2 | Task 5 |
| D10, rollout | The owner's, at rollout (design section 8); no task |
| 5.7 (rules kept) | Global Constraints; Tasks 1, 3, 4 |
| 6 (the timing channel) | Tasks 4 and 6 |
| 7.1 | Tasks 2 and 6 (`Unanalyzed`, `Analyze`, under 30,000 rows, both states, one database per shape) |
| 7.2(a) | Task 6, "reads only the caller's rows" and "the control scans" |
| 7.2(b) | Task 6, "the fence holds under a scan" |
| 7.2(c) | Task 6, "the policy function runs once a statement" |
| 7.2(d) | Task 5, `TestListBuildsLabelsForThePageOnly` |
| 7.2(e) | Task 5, `TestListMatchesTheOldList` |
| 7.2(f) | Task 1, `TestFilterRoleFailsClosed`, `TestMemberProjectIDs` |
| 7.2(g) | Task 1, `filterRoleCannotTouchTables` and `filtertest.Rejected` |
| 7.2(h) | Task 3, `TestTransactionsTurnOffJITAndSequentialScans` |
| 7.3 | Task 1 (definers, grants, index, worst task), Task 3 (`TestFilterSequence`, `TestFirstStatement`), Task 4 (`TestColumnsMatchTheView`, `kinds_test`) |
| 7.4 | Tasks 2 and 5 (measurements); Task 8 (commands, `make smoke-image`) |
| 8 (documentation) | Task 7 |
| 10 | Tasks 1 (header), 2, 4, 5, 6 |

## Open questions

1. **Without D6, the page's scan (W6) stays open.** The design's fallback for a declined D6 names roll-forward and the short ids, not the list's `page` CTE, which W6 saw scanning. Closing it without D6 would put the list statement in a savepoint with the setting too, which is D6 for one more statement. The owner should decide it with D6.
2. **The densest filter's count.** The design estimates the densest accepted filter at about 24,100 nodes after D12; by the model's own arithmetic, `is_overdue` named 164 times under a BETWEEN goes from 19,687 to 20,015. Filters that already sit near 40,000 through an IN the model cannot prove is one `= ANY` are the ones heavier weights refuse: with `GREATEST` of `is_overdue` under a five-item integer IN, 131 references are accepted before and after, and 132 only before.
3. **`TestEnvironmentConfig`.** The design reports it failing on the unmodified branch; it could not be checked here without `kustomize`. Task 8 step 2 settles whether it fails on `main`.
4. **The control without statistics.** The design asks that the control scan, without saying in which state; W1 and W3 were seen with statistics, so the control asserts in that state and logs the other.
5. **D6's criterion is this plan's.** The design asks to report "any statement that gets measurably slower"; the 25%-plus-1-ms rule, two runs, and medians of 15 at one CPU are this plan's reading of "measurably". The owner may want a different threshold before Task 2 runs.
