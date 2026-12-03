# Gray Tasks: Membership and List Performance — Design

**Date:** 2026-12-03
**Status:** draft. Three decisions await the owner (D2, D6 and D10 in
section 3). Calls marked *(writer's call)* were made while writing this.

**Source.** A performance investigation of `main` at `c3984d1` ("the
report": `.superpowers/perf/investigation.md` in the owner's main checkout,
which is not committed). Its candidate SQL is beside it in
`.superpowers/perf/cand/`; its harness, raw plans and timings are under
`/tmp/gray-perf-harness/` and `/tmp/gray-perf-investigation/`, which will
not survive a restart, so the SQL this design depends on is copied into
appendices A and B. Every number below is the report's. None was measured
again for this design, and no repository test was run against the change.

## Problems found while writing

None of these changes the recommendation. Each changes the work, and the
first two will break CI if missed. The report changed no file and ran none
of the repository's tests, so it did not see 1 and 2. I did not run them
either: 1 and 2 are inferred from how Postgres plans a sub-query it cannot
flatten, and from the tests' code.

1. **The fence will break `TestColumnsMatchTheView`, and it changes the
   premise of the filter's plan-size weights.** The weights
   (`api/internal/filter/allowlist.go`, `columnWeights`) rest on "Postgres
   replaces each reference to one of its computed columns with the whole
   expression that defines it". Behind `OFFSET 0` it does not. The fenced
   sub-query computes a column the filter names once per row, and each
   reference above the fence is a plain column reference. The test
   (`api/internal/store/filterquery_db_test.go`) measures a weight as what
   a *second* reference adds. That falls to one or two nodes, so its check
   that each weight is within a tenth of the measurement fails for `labels`
   (66), `is_overdue` (59), `is_ready` (24) and `due_date` (17). The weights
   stay safe: they now overcount. D12 keeps them and changes what the test
   measures (section 5.5).
2. **`TestFilterModelOnTheWorstTask` will fail.** It counts every `= ANY` in
   a filter's `EXPLAIN (VERBOSE)` text and expects exactly the filter's own
   (`filterquery_db_test.go`, the `strings.Count(plan, "= ANY")` assertion).
   Every policy becomes `project_id = ANY ((InitPlan n).col1)`, so the plan
   gains at least two (the `tasks` and `projects` policies). The test must
   count only the filter's own.
3. **The candidate migration is a psql script.**
   `R_0011_membership_initplan.sql` starts with `\set ON_ERROR_STOP 1`.
   golang-migrate's pgx driver sends a file to Postgres as one SQL string
   (`api/internal/migrate`, multi-statement mode off), and Postgres reads
   that line as a syntax error. Appendix A is the file without it.
4. **The report counts 19 policies; there are 17.** They hold 22 calls,
   because five `UPDATE` policies have both `USING` and `WITH CHECK`
   (`api/migrations/0003_access.up.sql`, the policies;
   `0006_server_schema.up.sql`, step 4). The report's SQL alters all 17, and
   its three `INSERT` policies keep 0006's who-did-it terms. The prose is
   wrong; the SQL is right.
5. **The report does not mention `task_labels_task_id_project_id_idx`.**
   0003 created this index on `(task_id, project_id)`
   (`0003_access.up.sql`, last lines), and it already leads with `task_id`.
   Candidate 6's gain comes from an index-only scan of a *partial* index
   that also holds `label_id`, which the planner preferred to 0003's index.
   0003's index must stay. It is the one that serves the foreign key's
   `ON UPDATE CASCADE` when a task moves, which must reach soft-deleted
   links too, and a partial index cannot. The evidence for candidate 6 is
   one shape, the 200-project caller (labels filter 373 → 21–24 ms).
6. **The fence removes short-circuiting for `labels`.** Behind the fence, a
   filter that names `labels` builds the labels of every task the fence
   returns before any of the filter's other terms run. Today
   `priority = 1 AND 'x' = ANY(labels)` builds them only for priority-1
   tasks. The report measured `labels` named alone, where every task's
   labels are built either way. A selective filter that also names labels
   was not measured (section 9). A column the filter does not name is not
   computed (measured: the default filter of the 3,000 × 50-label caller
   takes 3.5 / 1.9 ms under candidate 1 and 4.3 / 2.4 ms with the fence
   added, where building those labels would take about 100 ms).
7. **Three standing rules change on purpose.** These are CLAUDE.md's list of
   the `SECURITY DEFINER` functions, the list of functions `gray_filter` may
   execute, and the text of `firstStatement`, which CLAUDE.md quotes and
   `TestFirstStatement` pins. The first two are D2; the third is D9. They
   need the owner's approval, and each is a documentation change in the
   same pull request (section 8).

## 1. What and why

Gray's database is its security boundary: row-level security decides what
each user sees. The investigation set out to explain four symptoms that
reviewers reported. All four have one shape. Each is a cost per row, and the
plan multiplies it by data the caller does not own.

1. **Plans read every user's tasks.** Every policy decides whether a row is
   visible by calling `gray.is_project_member(project_id)` once for each row
   read. Postgres cannot estimate how many rows that keeps, and cannot use
   an index for it. So the plan follows the shape of the whole database. It
   starts from every project, or scans every task, and calls the function
   each time. A call costs about 6.5 µs at one CPU. Over 188 plans with more
   than 1,000 calls each, a statement's time tracked that cost times its
   number of calls (correlation 0.978).
2. **A timing side channel.** In such a scan, Postgres runs the cheap parts
   of a user's filter, such as `title >= 'M'`, before the policy, on other
   users' rows. Nothing is returned. But the filter takes about 8.5 µs
   longer for each *other user's* row that passes. So by timing filters, a
   user can learn how other users' titles, priorities or dates are
   distributed, and can test whether some task's title starts with a given
   string.
3. **Label filters are slow.** `labels` is a correlated sub-select per task.
   It calls the policy for each link and each label it reads.
4. **The task list is slow, and its time follows statistics, not task
   count.** The list builds `labels` and `label_ids` for every task the
   filter matched, and only then keeps a page. While `gray.labels` has no
   statistics, Postgres plans each label lookup as a read of every live
   label in the database, with the policy called on each. Autovacuum
   analyzes a table only after more than 50 of its rows change, so an
   account with 50 labels or fewer stays in that state. The reviewers saw
   125 ms at 2,000 tasks and seconds at 3,000. That fits two runs that
   differed in statistics. It is inferred from the mechanism; their seed was
   not available. The short ids are not the cause, except with many
   projects: they take two index probes per project for each row of the
   page, so 80,000 probes for a page of 200 at 200 projects.

The owner expects accounts of 1,000 tasks and more, and wants this fixed
before the web app is built. The web app will list tasks often.

The numbers that matter (milliseconds; un-analyzed / analyzed). "Proposed"
is the report's recommendation (R), which this design adopts. All numbers
come from local `postgres:18-alpine` containers, with one CPU, or with 0.25
of one CPU to imitate Neon's smallest compute.

| Measured | CPU | Today | Proposed |
|---|---|---|---|
| List of 200, 3,000 tasks in 5 projects | 1 | 1,731 / 134 | 13 / 8.3 |
| The same | 0.25 | 8,807 / 617 | 93 / 87 |
| List of 200, 10,000 tasks in 20 projects | 1 | over 20 s / 520 | 62 / 26 |
| List after `true` (50,001 ids), a 60,000-task caller beside 50,000 others | 1 | over 20 s / 5,128 | 195 / 107 |
| `'urgent' = ANY(labels)`, 3,000 tasks beside 50,000 others | 1 | 7,999 / 136 | 13 / 10 |
| Default filter, a 1-task caller beside 50,000 others | 0.25 | 11 / 85 | 0.6 / 0.9 |
| Default filter, 3,000 tasks in 200 projects beside 50,000 others | 0.25 | 102 / 1,198 | 7.5 / 5.9 |
| `title >= 'A'` against `title >= 'zz'` (48,491 against 0 other users' rows pass), 200-project database | 1 | 415.8 against 4.4 | 2.4 against 2.1 |

Two more facts frame the rest:

- One list of 200, for 3,000 tasks in 5 projects in the state autovacuum
  leaves a small database in, called `is_project_member` 250,748 times and
  took 2,083 ms. Analyzing `gray.labels` alone took it to 195 ms. Under the
  proposal, a list calls the new function 9 times, however many rows it
  reads.
- Under the proposal, every measured operation took under 0.34 s at one
  CPU, in both statistics states. At 0.25 CPU the slowest was 1.2 s: the
  60,000-task caller's labels filter, un-analyzed. That is inside the
  filter's 2-second limit.

## 2. Goals, non-goals, anti-goals

**Goals**

- A filter reads none of another user's rows. Its time depends on the
  caller's own data, never on the content of other users' rows, and, in
  every measured shape, not on their number either.
- Membership is computed once per statement, as an array the planner can
  use as an index condition, not by a function call per row.
- A list's cost is bounded by its page (labels) and by the caller's own
  tasks (short ids), and does not depend on whether `gray.labels` has
  statistics.
- Every security property stays: three `SECURITY DEFINER` functions,
  policies that fail closed, no new privilege for `gray_views` or
  `gray_filter`, and the same columns in `api.tasks`.
- Tests that pin all of the above in both statistics states, without
  wall-clock assertions that a slow runner would break.

**Non-goals**

- Denormalised labels (candidate 4c). Revisit only if label filters over
  tens of thousands of tasks become common.
- Sharing (TODO #2). Nothing here changes for many members per project.
- Roll-forward's read (section 6.3), left for a follow-up.
- Any change to the API, the wire types, the filter language or the cost
  model's limits. `make types-check` is unaffected.
- Tuning for Neon. Every setting here is standard Postgres 18.

**Anti-goals**

- A fourth `SECURITY DEFINER` function, if replacing one will do (D2).
- Membership computed in Go, or trusted from a session setting (candidate
  2c).
- Any grant on `gray` tables to `gray_views` or `gray_filter` beyond what
  they hold now.
- A change to `api.tasks`' columns, their names, types or order.
- Anything scheduled or idle that touches the database, such as a periodic
  `ANALYZE` (CLAUDE.md, Deployment).

## 3. Decisions

| # | Decision | Status | Choice | Why |
|---|---|---|---|---|
| D1 | How policies test membership | Proposed (the report's candidate 1; the owner agreed in principle to a new privileged function) | `project_id = ANY ((SELECT gray.member_project_ids())::uuid[])` in all 17 policies | The scalar sub-select runs once per statement (an InitPlan); `= ANY` on uuids is leakproof, so it can be an index condition and other users' rows need not be fetched (D6 and D5 make sure of it) |
| D2 | Replace `gray.is_project_member` with `gray.member_project_ids`, or add a fourth definer | **Awaiting the owner** | **Recommend: replace.** Drop `is_project_member` in the same migration | Nothing calls it once the policies change, and `DROP FUNCTION` fails if anything still does. The allowlist stays at three. The new function answers one question about the caller, where the old one answered "is the caller a member of p?" for any p |
| D3 | Index for a task's label links | Proposed (candidate 6) | The live unique index on `task_labels` becomes `(task_id, project_id, label_id) WHERE deleted_at IS NULL` | Same columns, so the same uniqueness. A task's links are one index descent however many projects the caller has: 373 → 21–24 ms for the 200-project labels filter |
| D4 | Rename that index and its entry in `ops/errors.go` | *(writer's call)* | Rename it `task_labels_task_id_project_id_label_id_live_key`, and change `uniqueFields` in `api/internal/ops/errors.go` and its test | An index whose name lists its columns in the wrong order invites someone to "fix" it back. `TestMappedConstraintsExist` fails if the map and the schema disagree. Cost: for the seconds between the migration and the new pods, an old pod reports this one race as `DATABASE_ERROR` instead of a field error |
| D5 | Fence in `api.tasks` | Proposed (candidate 3) | `api.tasks` reads `gray.tasks_computed` behind `OFFSET 0`; same columns | Postgres never pushes a condition into a sub-query with `OFFSET`, so a filter's expressions see only rows that passed the policies, whatever the plan |
| D6 | `SET LOCAL enable_seqscan = off` in the filter's savepoint, or accept that the filter's time can show the size of the table | **Awaiting the owner** | **Recommend: adopt the setting.** | With few distinct projects in the table, candidate 1 alone chose a sequential scan (the 53,000-row shape: 3.4–6.6 ms, growing with the other user's rows). The setting made it an index scan of the caller's one task at 0.4–1.0 ms, flat. It is one transaction-local `SET`, rolled back with the savepoint, and cost the 60,000-task caller nothing (29–60 ms for `true`, against 32–76 ms without it). Early production, with few users and few projects, is exactly the shape where it matters |
| D7 | The list picks its page before it builds labels | Proposed (candidate 5, part 1) | Choose the page from the ids and sort keys only, then read the page's rows by id | Labels and label ids are built for the page, not for every match |
| D8 | Short ids by one window pass for every list, or only for large pages | *(writer's call)* | **Every list.** `GetTask` and `ResolveTask` keep the probes | At a page of 200 the window was at least as fast as the probes in every measured shape. With 200 projects, both on candidate 1 alone, it took 140 / 74 ms against 741 / 372. With one project the proposal took 7.1 / 6.1 ms against 12 / 10 for page-first probes, though the proposal also has candidate 6. One list path is one thing to test. A small page of a large account was not measured: section 10 gives the condition that would bring back the probes |
| D9 | JIT off for every request transaction, or only for filters | *(writer's call)* | **Every transaction**: `firstStatement` gains `set_config('jit', 'off', true)`. The filter keeps its own `SET LOCAL jit = off` | JIT helped in no measured cell beyond run-to-run noise of a few ms. Some analyzed lists of 1,000 got faster without it (73 → 43 ms; 130 → 95 ms). Under candidates 1 and 2, analyzed plans past `jit_above_cost` spent 33–72 ms of 85–245 ms compiling, and the statement timeout does not interrupt the compiler. If Neon has no JIT, the setting does nothing. It changes text that CLAUDE.md quotes, so the owner should see it |
| D10 | Does production's statistics state call for a one-off `ANALYZE`? | **Awaiting the owner** | **Recommend: check now, and if `gray.labels`, `projects`, `project_members` or `users` has never been analyzed, run `ANALYZE` on those tables once, by hand** | Today, production lists are in the slow state of section 1 whenever `labels` has no statistics. An `ANALYZE` changes no data and is portable. After this change, plans depend much less on statistics, so it is a stopgap, never a scheduled task (section 8) |
| D11 | One migration or several | *(writer's call)* | One, `0011_membership_array.up.sql` | The server checks for the newest version only, so three files give no useful midpoint. One file is one transaction, so a failure leaves nothing half done |
| D12 | The filter's column weights once the fence is in | *(writer's call)* | Keep `columnWeights`. `TestColumnsMatchTheView` measures a column's *first* reference instead of its second | Behind the fence the first reference brings the whole expression, once, and later references are nearly free. The weights then overcount, which keeps every bound the cost model rests on, and no filter accepted today is refused |
| D13 | Roll-forward's read, which can still scan other users' rows | *(writer's call)* | Leave it for a follow-up (section 6.3) | It runs only the server's conditions, so it is a cost, not a channel a user can steer. The fix was not measured |

## 4. Approaches considered

Measurements are at one CPU, un-analyzed / analyzed, from the report's
section 6.7.

**Membership, chosen: an array from a definer function, once per statement
(candidate 1).** The alternatives that avoid a new definer function:

- *A sub-select on `project_members` in each policy (2a).* As fast as
  candidate 1 (3,000 tasks beside 50,000: list of 200 at 53 / 46 ms, against
  53 / 53). Rejected. The policy on `project_members` cannot be written this
  way: it recurses ("infinite recursion detected in policy"), so
  `is_project_member` must stay for that one policy, and no definer goes
  away. It also needs `GRANT SELECT ON gray.project_members TO gray_views`,
  since a policy's sub-select is checked against the view owner. That is one
  more privilege on the boundary.
- *A `SECURITY INVOKER` helper (2b).* As `gray_filter` it fails with
  "permission denied for schema gray". Making it work would give
  `gray_filter` `USAGE` on `gray` and `SELECT` on `project_members`, against
  the rule that `gray_filter` reads only through `api`. Rejected.
- *The project ids in a transaction-local setting (2c).* As fast as
  candidate 1. Rejected. The database would stop consulting
  `project_members`, so the filter parser would become the only check of
  membership. A filter that reached `set_config` could forge access with a
  project id alone: measured, a caller who owned 1 task saw 49 by naming
  another user's project.
  Revocation would no longer be enforced by the database. The server would
  compute an authorization in Go, which the rules forbid.

**Labels.**

- *One lateral aggregate for both arrays (4b).* Rejected. Postgres
  evaluates it for every row whether or not the filter names `labels`: the
  default filter went from 1.9 to 11 ms, and `true` from 1.7 to 15 ms
  (3,000 tasks beside 50,000, analyzed).
- *Labels stored on the task (4c).* The fastest labels filter (1.7–2.8 ms,
  against 17–22 ms under candidate 1). Deferred. It needs triggers on `task_labels` and
  `labels`. Renaming one label used by 3,000 tasks rewrites 3,000 task rows,
  and changes their public `updated_at` unless `set_updated_at` learns to
  ignore the cache. The trigger needs either an `UPDATE` grant on the cache
  for `gray_app`, where one mass-assignment bug could write any labels, or a
  fourth definer. And a task's move must rebuild them.
- *Candidate 1 alone (4a).* Removes the policy call per label, but with 200
  projects a task's links cost 200 index descents, because the live index
  leads with `project_id`. Candidate 6 fixes that.

**The fence: `OFFSET 0`, not a `MATERIALIZED` CTE.** Both stop Postgres
pushing conditions inward. `OFFSET 0` streams rows; a CTE would store them.

**Statistics alone (`ANALYZE`, or a lower per-table autovacuum
threshold).** Rejected as the fix, and kept as a stopgap (D10). Analyzing
`gray.labels` took the 3,000-task list from 2,083 to 195 ms. But the policy
cost per row, the plans over other users' rows and the timing channel all
remain. Plans stay unstable too: three analyses of the same data put the
default filter at 28 ms on one container and 256–299 ms on two others,
because `ANALYZE` samples at random. And an analyzed list still costs time
in proportion to its matches: 826 ms for the default list of a
10,000-task, one-project account.

**The store alone (candidate 5 without 1).** Takes the un-analyzed
3,000-task list from 1.7 s to 356 ms, but cannot touch the filter step or
the labels filter, which still call the policy per row. Not enough alone.

**Short ids by a window joined to the page (the report's first version).**
Un-analyzed estimates put the window inside a nested loop: 146–687 ms, and
over 20 s for the 60,000-task caller, analyzed. The chosen version
materialises both CTEs and filters the window by an array of the page's
ids, so no estimate can do that.

**Doing nothing until sharing.** Rejected. Symptom 4 needs no other user: a
single 3,000-task account in 20 projects, un-analyzed, took 9.3 s for a
page of 200, past the 9-second statement timeout.

## 5. The design

### 5.1 Migration 0011

The newest migration is `0010_user_username`, so this one is
`api/migrations/0011_membership_array.up.sql`. No applied migration
changes. golang-migrate sends the file as one string, which Postgres runs as
one implicit transaction. So the policies, the index and the view change
together, or not at all. Appendix A has the whole file. Its steps, in order:

1. **Create `gray.member_project_ids()`.** It is `LANGUAGE sql STABLE
   SECURITY DEFINER SET search_path = gray, pg_temp`, takes no argument,
   writes nothing, and returns the current user's live memberships as a
   `uuid[]`. Its rule is `is_project_member`'s exactly: a `project_members`
   row of `gray.current_user_id()` whose `deleted_at` is null. The project's
   own `deleted_at` is not consulted, as before, because the views and
   queries filter deleted projects. With no current user, a malformed one,
   or no live membership, it returns `'{}'`, and `= ANY ('{}')` is false.
   So every policy fails closed. It is a definer for `is_project_member`'s
   two reasons. `project_members`' own policy calls it, and a policy that
   read `project_members` itself would recurse. And `gray_filter`, which
   reaches it through the views' policies, holds nothing in `gray`. Being a
   definer with a `SET` clause also means Postgres never inlines it, which
   would run its body as the caller.
2. **Grant it per role.** `REVOKE EXECUTE ... FROM PUBLIC`, then `GRANT
   EXECUTE ... TO gray_app, gray_filter`, the roles that read through the
   policies. `gray_views` gets nothing, since a function in a policy runs as
   the caller.
3. **Alter the 17 policies.** In each, every `gray.is_project_member(X)`
   becomes `X = ANY ((SELECT gray.member_project_ids())::uuid[])`, and
   nothing else changes. `ALTER POLICY` keeps each policy's name and
   command. The policies are `projects_select`, `projects_update`,
   `project_members_select`, `tasks_select`, `tasks_insert`,
   `tasks_update`, `task_events_select`, `task_events_insert`,
   `labels_select`, `labels_insert`, `labels_update`, `task_labels_select`,
   `task_labels_insert`, `task_labels_update`, `comments_select`,
   `comments_insert` and `comments_update`. The three `INSERT` policies keep
   their who-did-it terms (`created_by`, `actor_id`, `author_id` equal to
   `gray.current_user_id()`). The `users` and `filters` policies do not test
   membership and are untouched. Both parts of the new expression are
   required. The scalar sub-select is what makes Postgres evaluate the
   function once per statement, as an InitPlan; a bare call would run per
   row again. The `::uuid[]` makes `= ANY` compare with an array; without
   it, `= ANY ((SELECT ...))` parses as a sub-query comparison and fails with
   "operator does not exist: uuid = uuid[]".
4. **Drop `gray.is_project_member(uuid)`** (D2), without `CASCADE`. Policy
   expressions record their dependencies, so the drop fails if any policy
   was missed.
5. **Rebuild the live unique index on `task_labels`** (D3, D4). Create
   `task_labels_task_id_project_id_label_id_live_key ON gray.task_labels
   (task_id, project_id, label_id) WHERE deleted_at IS NULL`, then drop
   `task_labels_project_id_task_id_label_id_live_key`. Create first, so the
   uniqueness is never absent. It keeps 0006's reason for including
   `project_id`: an insert into the caller's own project cannot collide
   with another user's row. Keep `task_labels_task_id_project_id_idx`
   (problem 5). The label-count trigger's count (`task_id = ... AND
   deleted_at IS NULL`, migration 0008) can use the new index too. The
   tables are small in every database this runs on, so the index is built
   without `CONCURRENTLY`, which a transaction does not allow anyway, as
   0009 did.
6. **Fence `api.tasks`** (D5), by CLAUDE.md's procedure for replacing a view
   owned by `gray_views`: `GRANT CREATE ON SCHEMA api TO gray_views`; `SET
   ROLE gray_views`; `CREATE OR REPLACE VIEW api.tasks WITH
   (security_barrier = true) AS ...`; `RESET ROLE`; `REVOKE CREATE ON SCHEMA
   api FROM gray_views`. The new body selects the same 14 columns, in the
   same order and with the same names and types, from a sub-query of
   `gray.tasks_computed` that ends in `OFFSET 0`. `WHERE NOT is_expired`
   stays outside it. The sub-query names its 15 columns explicitly, so a
   column added to `gray.tasks_computed` later cannot reach `api.tasks` by
   accident. `CREATE OR REPLACE` keeps the view's grants and owner, and would
   refuse a changed column. `security_barrier` is restated because `CREATE
   OR REPLACE` replaces a view's options. Only `api.tasks` changes, so
   `gray_app`'s reads of `gray.tasks_computed` by id keep their index
   lookups.

The migration takes `ACCESS EXCLUSIVE` locks on seven tables and on
`api.tasks` until it commits. At today's sizes that is well under a second.
A request in that moment waits, up to its 5-second lock timeout.

### 5.2 Store: the list

`listTasksSQL` (`api/internal/store/tasks.go`) is replaced by appendix B's
statement. It returns the same rows, every column equal, in the same order.
The report checked this over 3 filters, 2 page sizes and 4 sort keys, on 4
databases, before and after the schema change, with no difference
(`verify_variants.txt`).

- **Page first** (D7). The `page` CTE selects only the id and the sort keys
  from `gray.tasks_computed`, sorts, and applies `limit` and `offset`. The
  view's two label sub-selects are not in its target list, so they are not
  computed. The page's rows are then read by id, one `LATERAL` lookup each,
  so `labels` and `label_ids` are built for the page alone. Today's comment
  says "the page is chosen first, so short ids are computed for its tasks
  alone". That is true of the short ids, but the inner `SELECT t.*`
  computes both label arrays for every match before the `LIMIT`. The
  report's plans show the label sub-plan running 2,003 times, once per
  match, for a page of 200.
- **Short ids by one window pass** (D8). `lag` and `lead` over the caller's
  tasks in id order give each task's neighbours. The tasks are read one of
  the caller's projects at a time (`x.project_id = m.project_id`, which the
  `(project_id, id)` index serves), deleted tasks and tasks of deleted
  projects included, exactly the set the probes read. The window's result
  is then filtered to the page's ids by an array. Both CTEs are
  `MATERIALIZED`. The short id's formula is `shortID`'s, unchanged. The cost
  is the caller's task count, once per list, not two probes per project per
  row.
- `getTaskSQL` and `resolveTaskSQL` keep `shortID`'s probes: they read one
  task, or eleven.
- The comment above `myProjects` and `shortID` (`tasks.go`, top of the file)
  names `gray.is_project_member`; it should name the policy's array
  instead.

### 5.3 Store: the filter's savepoint

`setUpFilter` (`api/internal/store/filterquery.go`) runs one more statement,
`filterSeqScanSQL = SET LOCAL enable_seqscan = off` (D6). It goes second,
after `filterJITSQL`, and before the role, as a setting of the server's. The
savepoint's rollback undoes it with the other five, and the package comment
that says "all five" says six. The setting only steers: Postgres 18 prefers
the plan with the fewest disabled nodes, and still finds one when every path
is disabled. Under candidate 1 the policy is always an indexable
condition on `gray.tasks (project_id, id)`, so Postgres reaches
`gray.tasks` through it even where its estimate would scan. The setting is
not a boundary by itself; the fence is (section 6).

### 5.4 Every transaction: JIT off

`firstStatement` (`api/internal/db/db.go`) gains `set_config('jit', 'off',
true)` as its fifth call, in the same round trip (D9). It lasts for the
transaction only, as CLAUDE.md requires of every setting. The filter keeps
its own `SET LOCAL jit = off` first in its savepoint, because CLAUDE.md
forbids removing it, and because a test may turn JIT back on inside a
transaction (`TestFilterNeverCompilesWithJIT` does).

### 5.5 The filter package

No limit changes (D12). The fence changes what a reference to a computed
column costs. Behind `OFFSET 0`, Postgres computes a named column once per
row in the sub-query, and leaves out the columns the filter does not name.
Later references cost one node each. So:

- `columnWeights` and `maxPlanNodes` stay. They now overcount repeated
  references, which keeps the plan-size bound and the per-row work bound
  that CLAUDE.md's filter limits rest on.
- The comment on `columnWeights` (`api/internal/filter/allowlist.go`) is
  corrected: each weight is what a column's first reference brings, and
  charging it to every reference is an upper bound. The same comment names
  `TestColumnWeightsMatchTheView`, which does not exist; the test is
  `TestColumnsMatchTheView`.
- `TestColumnsMatchTheView` measures a column's first reference, for
  example `nodes(c IS NULL) - nodes(id IS NULL)` with `id` as the
  plain-column baseline, and keeps both its checks: never less than the
  measurement, and within a tenth of it.

### 5.6 `ops`

`uniqueFields` in `api/internal/ops/errors.go` maps
`task_labels_task_id_project_id_label_id_live_key` in place of the old
name, and `TestErrorTranslation`'s case changes with it
(`errors_internal_test.go`). `TestMappedConstraintsExist` checks the name
against the migrated schema.

### 5.7 The rules this keeps

| Rule (CLAUDE.md) | How |
|---|---|
| Never edit an applied migration | New 0011; 0003, 0005 and 0006 are untouched |
| Replacing a view owned by `gray_views`; restate `security_barrier` | Step 6 follows the procedure; `TestViewOptions` is unchanged and must pass |
| `api.tasks` is a compatibility promise | Same 14 columns, names, types and order; `CREATE OR REPLACE` would refuse otherwise; the inner list is explicit |
| `EXECUTE` revoked from `PUBLIC` on every new function, granted per role; `gray_views` executes none | Step 2; `TestFunctionGrants` gains the row `{true, false, true, false}` |
| A new definer goes in `allowedDefiners` and schema design 5.3, with `SET search_path = gray, pg_temp` | It replaces `is_project_member` in both (D2); declared in step 1 |
| Policies must not filter on `deleted_at` | No policy mentions it; the function filters the membership's own `deleted_at`, as `is_project_member` did |
| Functions in a view or policy run as the caller | That is why it stays a definer: `gray_filter` needs no table privilege |
| `gray_filter` reads only through `api`, with no `USAGE` on `gray` | Unchanged; it cannot name the function (section 7.2) |
| No Neon-only feature | InitPlans, `OFFSET 0`, `enable_seqscan` and `jit` are standard Postgres 18 |
| Settings are transaction-local | `SET LOCAL` in the savepoint; `set_config(..., true)` in `firstStatement` |
| Short ids read one of the caller's projects at a time through `(project_id, id)` | Get and resolve keep their row comparisons; the list's window reads each project by equality on `project_id`, with no bound on the id to mis-serve; `TestShortIDsReadOnlyTheCallersTasks` still pins it |
| The filter's sequence, pinned by `TestFilterSequence` | Updated to six statements, JIT still first |
| Transactions that write `task_labels` stay at `READ COMMITTED` | Unchanged |
| No authorization in Go | Membership stays in the database (candidate 2c rejected) |
| `42501` from a policy is `NOT_FOUND` | A `WITH CHECK` refusal is still raised by `ExecWithCheckOptions`, which `db.AsViolation` reads; the `ops` tests that reach a refusal show it |
| Nothing touches the database on a timer or at idle | No scheduled `ANALYZE` (D10) |

## 6. The timing channel

### 6.1 How it is closed

Today a filter's time is 4.4 ms plus about 8.5 µs for each other user's row
that passes the filter's cheap conditions. Three layers remove that. Each
is measured, and the third does not depend on plan choice.

1. **The policy is an index condition** (candidate 1). `project_id = ANY
   (<array>)` is leakproof, so Postgres puts it in the `Index Cond` of
   `tasks_project_id_id_idx`, and of the label indexes in the label
   sub-selects, and an index scan then fetches no row of another user's
   project. With candidate 1 alone, in every multi-user database but one,
   the rows of `gray.tasks` a filter read equalled the caller's own.
2. **No sequential scan inside the filter** (D6). The one exception was a
   table with few distinct projects: one other user's 53,000 tasks in a
   single project. Postgres estimates `= ANY (<array>)` as ten elements of
   one-in-ndistinct each, and with two projects in the table it chose to
   scan all 53,001 rows. With the setting, it read the caller's one task,
   and the oracle went flat (0.4–1.0 ms).
3. **The fence** (D5). A filter's expressions run above `OFFSET 0`, on rows
   that have already passed the policies. Whatever scan Postgres chooses,
   no part of a filter is evaluated on another user's row. In the
   53,000-row shape, candidate 1 with the fence kept the scan, and its time
   no longer followed the other user's data (4.0–4.7 ms, no trend).

Across 12 scenarios, both statistics states and every filter, the rows of
`gray.tasks` a filter read under the proposal never exceeded the caller's
own. Section 7.2's first test makes that a test.

### 6.2 What remains open

- **Roll-forward's read** (`overdueToRollSQL`, `tasks.go`). Every list and
  get runs it as `gray_app`, before the filter and outside its savepoint, so
  neither the setting nor the fence applies. Its conditions are the
  server's: live, not completed, `bump_next`, a rule, a due date before the
  caller's today, the rule's `UNTIL` not passed, and the paging key. Under
  the proposal it can still choose a sequential scan. In the 53,000-row
  shape it read all of the other user's rows (6 ms, analyzed). It was the
  only plan under the proposal, in any multi-user database, that read
  another user's row.
- **The list's read by ids.** `listTasksSQL` reads `t.id = ANY($1)`, where
  `$1` is up to 50,000 of the caller's own ids. Postgres could plan that as
  a scan. Its condition is the caller's ids, which no other user's row
  matches, so the most it could show is the table's size. This was not
  observed.
- **Index depth.** A B-tree descent costs the logarithm of the whole index.
  No user can steer it.
- **The routes not measured.** Labels, comments, projects and saved filters
  were not measured. Their conditions are ids and server constants, never a
  user's expression.

### 6.3 Why that is acceptable, and what would close it

A timing channel matters when a user can choose the condition that other
users' rows are tested against. Only the filter lets a user do that, and
the filter is now closed by structure (the fence), not just by plan choice.

Roll-forward's conditions are fixed. The user influences one value, today,
and only by choosing a time zone (about one day either way) or by waiting.
The most its time could reveal is an aggregate over every user: roughly how
many live, open, repeating `bump_next` tasks are overdue. It reveals no
row's content, and the signal is a few cheap comparisons per row (6 ms for
53,000 rows in all), inside a list request whose own time varies by
milliseconds. So it is a cost, not a channel worth the risk of an
unmeasured fix in this change (D13).

What would close it, as a follow-up with its own measurement and a test
like 7.2(a) for the roll: run step 1 of a list with `SET LOCAL
enable_seqscan = off`, whose statements are all lookups by id or by user
anyway; or add a partial index on the roll's predicate, led by
`project_id`, such as `(project_id, due_date) WHERE overdue_mode =
'bump_next' AND completed_at IS NULL AND deleted_at IS NULL`. The second
helps only if the planner prefers it, so the first is the surer fix.

## 7. Tests

### 7.1 Reliable on a slow runner

The checks must hold on a runner as slow as 0.25 CPU and with four test
binaries sharing a core. So:

- **Assert counts and plan shapes, never time.** Rows read, loops, node
  types and where an expression sits in the plan are the same on any
  machine. The existing backstops at a statement timeout stay as they are.
  This change adds no wall-clock bound.
- **Make the statistics deterministic.** `ANALYZE` reads every row of a
  table under 30,000 rows (300 × the default statistics target) and samples
  larger ones at random. The report saw re-analyzing 53,000 rows move a plan
  from 28 ms to 256–299 ms. Keep every table in a plan test under 30,000
  rows.
- **Control the un-analyzed state.** Before seeding, turn autovacuum off on
  that database's tables, as the owner (`ALTER TABLE ... SET
  (autovacuum_enabled = false)`; this changes one test database, not a
  role). Then assert the state before measuring (no `pg_stats` rows for the
  table) rather than assume it.
- **Run every plan test in both states**, never analyzed and fully
  analyzed. The plans that went wrong did so in one state or the other.

### 7.2 New tests

a. **`TestFiltersReadOnlyTheCallersRows`** (`internal/store`), the one that
   pins the channel shut. The caller has 24 tasks in two projects, 4 of them
   deleted, with labels. One other user has 14,000 tasks in a single
   project, the shape that tempted a scan. A third has 14,000 tasks over 200
   projects, the shape that started from every project. Every table stays
   under 30,000 rows. The filters are the default, `true`, `'x' =
   ANY(labels)`, `title >= 'a'`, `priority = 1`, `is_overdue`, an ordering
   on `description`, and one that names every column. Each runs through the
   real `TaskIDsMatching`. Around each, in the same transaction and as
   `gray_app`, read the sum of `pg_stat_get_xact_tuples_returned` and
   `pg_stat_get_xact_tuples_fetched` over `gray.tasks` and each of its
   indexes, and the same for `gray.task_labels` and `gray.labels`. The
   difference must be at most 6 times the caller's own rows of that table
   (deleted ones included), as `TestShortIDsReadOnlyTheCallersTasks` bounds
   its count. That is far below the 14,000 of either other user, so the
   test is decisive without depending on how Postgres splits index entries
   from heap fetches. Then, from `EXPLAIN (ANALYZE, VERBOSE, FORMAT JSON)`
   run through `explainFilter`, assert that no `Seq Scan` reads `gray.tasks`,
   and that the filter's own marker constant appears only in nodes above
   the fence's `Subquery Scan`. The ids returned must be exactly the
   caller's expected ones. To confirm while building: that those counters
   keep what a rolled-back savepoint read. Postgres tracks inserts and
   updates per subtransaction, and I believe it does not do so for rows
   read, but this was not checked. If they do not keep it, count inside the
   savepoint from `EXPLAIN ANALYZE`, as `tasksRead` does.
b. **`TestTheFenceHoldsUnderAScan`.** The same fixture. After `setUpFilter`,
   in the test's own savepoint, force a scan (`enable_indexscan`,
   `enable_bitmapscan` off; `enable_seqscan` on). Assert from the `VERBOSE`
   plan that the filter's marker still appears only above the fence. This
   shows that the fence, not the scan choice, keeps a filter's expressions
   off other users' rows.
c. **`TestPolicyFunctionRunsOncePerStatement`.** For a list of 1,000, a
   filter, a get and a resolve, read `EXPLAIN (ANALYZE, VERBOSE, FORMAT
   JSON)`. Every node whose output calls `gray.member_project_ids()` must be
   an InitPlan with actual loops 1, and no `Filter` or `Index Cond` may call
   it directly. Optionally, the superuser that creates the test database can
   set `track_functions = 'all'` on it (`ALTER DATABASE ... SET`), and then
   `pg_stat_get_xact_function_calls` must be at most the number of
   InitPlans.
d. **`TestListBuildsLabelsForThePageOnly`.** A caller with 600 tasks of 5
   labels each, filter `true`, a page of 10. The labels and label-id
   sub-plans run at most 10 times each (actual loops), in both states. This
   replaces the report's suggestion of a time bound ("under 200 ms at 1
   CPU"), which a slow runner would break: the report measured 294 ms at
   0.25 CPU for a case of that kind.
e. **`TestListMatchesTheOldList`.** Today's `listTasksSQL`, kept verbatim in
   the test as the reference. It still runs after the migration, since it
   never named the function. Compare every column of every row, in order,
   over every sort key, both directions, page sizes 1, 7 and 200, several
   offsets, with and without `project_id`, in both states, over random task
   sets with deleted tasks and deleted projects (`checkTaskSet`'s generator
   in `shortid_db_test.go` shows how).
   `TestShortIDsAndReferencesMatchTheDefinition` already checks the list's
   short ids against the definition and must pass unchanged.
f. **Fail closed through `api.tasks` as `gray_filter`.** With
   `app.current_user_id` unset, malformed, or naming a user whose only
   memberships are soft-deleted, `api.tasks` shows nothing
   (`internal/dbtest/filter_role_test.go`).
   `TestDeletedMembershipGrantsNothing` covers the same through `gray_app`.
g. **`gray_filter` cannot call the function by name.** `SELECT
   gray.member_project_ids()` as `gray_filter` is refused with 42501
   ("permission denied for schema gray"), and `filter.Parse` refuses it.

### 7.3 Tests that change

| Test | Change |
|---|---|
| `TestFunctionGrants` (`internal/dbtest/privileges_test.go`) | The `is_project_member` row becomes `"gray.member_project_ids()": {true, false, true, false}`. The function's absence would otherwise fail `has_function_privilege` |
| The definer list in `internal/dbtest/functions_test.go` | `gray.create_project`, `gray.ensure_user`, `gray.member_project_ids` |
| `TestCheckDefinerWithoutSearchPath`, `TestCheckDefinerSearchPathSpelling` (`internal/schemacheck/check_test.go`) | Alter `gray.member_project_ids()` in place of `gray.is_project_member(uuid)` |
| `allowedDefiners` (`internal/schemacheck/check.go`) | `"gray.member_project_ids()"` replaces `"gray.is_project_member(uuid)"` |
| `TestDeletedMembershipGrantsNothing`'s comment (`internal/dbtest/isolation_test.go`) | Names the policy's array |
| `TestFilterSequence` (`internal/store/source_test.go`) | Pins `filterSeqScanSQL` and the order JIT, seqscan, timeout, time zone, search path, role |
| `TestFirstStatement` (`internal/db/enforce_test.go`) | Pins the fifth call, `set_config('jit', 'off', true)` |
| `TestColumnsMatchTheView` | Measures the first reference (problem 1, D12) |
| `TestFilterModelOnTheWorstTask` | Counts only the filter's own `= ANY`, for example by excluding those whose right side is `((InitPlan` (problem 2) |
| `TestErrorTranslation` (`internal/ops/errors_internal_test.go`) | The new index name |
| Unchanged, and must pass | `TestViewOptions`, `TestShortIDsReadOnlyTheCallersTasks`, `TestShortIDsAndReferencesMatchTheDefinition`, `TestMappedConstraintsExist`, `TestCheckPassesOnMigratedDatabase`, the collation tests (the view's sort of a task's labels is in the plan as before), `TestFilterNeverCompilesWithJIT` |

### 7.4 Benchmarks, by hand

Go benchmarks (`Benchmark...`, run only with `-bench`, so never in CI's
`go test`) over smaller copies of the report's shapes, for a person to
compare before and after. One measurement must be made once, by hand,
before merging: a page of 1 for a 10,000-task, 20-project account, at one
CPU, in both states. That is D8's open case (section 10).

The commands are CLAUDE.md's, with `GRAY_REQUIRE_DOCKER=1`. Also run `make
smoke-image`: the server's start-up safety check changes with
`allowedDefiners`, and the smoke test migrates a database with the image
and starts it.

## 8. Rollout

There are no down migrations. Once 0011 runs, rollback is forward-only: an
earlier image refuses to start against it (the `migration:` rule), as the
deploy design accepts for every migration. A problem is fixed by 0012. Even
restoring `is_project_member` would be a release, since the allowlist is in
the binary.

1. **Before anything else** (D10): as the owner, read-only, on production:
   `SELECT relname, n_live_tup, n_mod_since_analyze, last_analyze,
   last_autoanalyze FROM pg_stat_user_tables WHERE schemaname = 'gray'`. If
   `labels`, `projects`, `project_members` or `users` show both
   `last_analyze` and `last_autoanalyze` null, run `ANALYZE gray.labels,
   gray.projects, gray.project_members, gray.users` once, by hand, on the
   direct host. Do not schedule it. Also record `SELECT pg_jit_available(),
   current_setting('jit')`, for D9's record.
2. **One pull request** holds the migration, the store, `db` and `ops`
   changes, the tests, and the documentation below. The server and the
   migration must ship together, because the server refuses any version
   but its own. CI's four checks pass; `make smoke-image` passes. A bifrost
   preview migrates its copy of staging.
3. **Staging.** Merging to `main` lets the Image Updater move staging. The
   migrate Job applies 0011 in the `Sync` phase, before the Deployment
   changes. For the seconds between the Job and the new pod, the old pod
   serves against 0011. That works: no Go code calls `is_project_member`,
   and the policies and the view return the same rows. The one difference
   is D4's, an unlikely race reported as `DATABASE_ERROR`. If the old pod
   restarts in that window, it refuses to start, as with any migration.
4. **Check staging.** As the owner, read-only:
   - `SELECT version, dirty FROM public.schema_migrations` gives 11, false.
   - The definer functions in `gray` are `create_project(text)`,
     `ensure_user(text, text, text)` and `member_project_ids()`.
   - `SELECT count(*) FROM pg_policies WHERE schemaname = 'gray' AND (qual
     LIKE '%is_project_member%' OR with_check LIKE '%is_project_member%')`
     gives 0.
   - `pg_indexes` for `task_labels` shows the new live index and 0003's
     `(task_id, project_id)` index.
   - `api.tasks` has `reloptions` `{security_barrier=true}`, and
     `pg_get_viewdef` shows the `OFFSET 0`.

   Then the new pod is ready, which means its start-up safety check passed.
   With the CLI: a default list, a `where` with a label, a reference by
   prefix and a task's view.
5. **Production.** Repeat step 1's query. Then `bif promote`. ArgoCD's sync
   runs the Job, then the Deployment. Repeat step 4's checks.
6. **Afterwards.** Read step 1's query again a week later, to see whether
   autovacuum has analyzed `labels`. The design no longer depends on it;
   this is only to know.

The migration takes `ACCESS EXCLUSIVE` locks for its transaction (section
5.1). Production today is the owner's own data, so any moment will do.

**Documentation, in the same pull request:**

- **CLAUDE.md.**
  - The definer list (`gray.member_project_ids`, `gray.ensure_user`,
    `gray.create_project`).
  - `gray_filter`'s `EXECUTE` list (`gray.current_user_id` and
    `gray.member_project_ids`).
  - The quoted `firstStatement`, with `jit`.
  - The short-id paragraph: the list's window, alongside get and resolve's
    probes.
  - The filter limits: the column weights overcount behind the fence.
  - The JIT trap: every transaction now turns JIT off, and the filter keeps
    its own.
  - Three new traps:
    - The fence in `api.tasks` is what keeps a filter's expressions off
      other users' rows. Never remove it, and keep its inner column list
      explicit.
    - Filters run with sequential scans off (`TestFilterSequence`).
    - A new policy tests membership as `X = ANY ((SELECT
      gray.member_project_ids())::uuid[])`. Both the sub-select and the cast
      are required; a bare call runs per row.
- **Schema design** (`2026-11-30-schema-design.md`).
  - 5.3: the definer list and the grants.
  - 6.6: the index.
  - 7: `api.tasks` reads `gray.tasks_computed` behind a fence, with its
    columns unchanged.
  - 12: the item "Policy cost grows with the number of projects" is
    resolved in 0011.
  - 14: an entry for this change.
- **Server design** (`2026-11-30-server-design.md`).
  - 5.2: the first statement.
  - 9.2: "Known limitation: other users' rows" is resolved, and the
    column-weights paragraph changes.
  - 9.3: the seqscan setting.
  - 10: item 18, migration 0011.
  - 13: the new tests.
  - 15: an entry.
- **This design**: status, and any change made while building.

## 9. Known limits

- **The guarantee has two parts, and only one is structural.** The fence
  keeps a filter's expressions off other users' rows, whatever the plan.
  That other users' rows are not even fetched rests on plan choice: the
  index condition and the seqscan setting. Postgres guarantees no plan. The
  tests in 7.2 hold it, in both statistics states, for the shapes they
  build.
- **The fence rests on planner behaviour, not a documented guarantee.**
  Postgres has long refused to push conditions into a sub-query with
  `OFFSET`, which is why `OFFSET 0` is the fence everyone uses. Test 7.2(b)
  would catch a change.
- **The seqscan setting can stop helping silently.** It never refuses a
  plan, so if a later schema change left no index path, a scan would
  return and only the size of the table would show, not its contents. Test
  7.2(a) would catch it.
- **Roll-forward's read** (section 6.3).
- **Labels still cost per task.** Under the proposal a labels filter costs
  about 0.035 ms per task with 50 labels at one CPU, and more without
  statistics (333 ms un-analyzed against 32 ms analyzed for the 10,000-task,
  20-project account). At 0.25 CPU the 3,000 × 50-label account took 801 /
  407 ms. By linear extrapolation, which was not measured, an un-analyzed
  account of about 7,500 tasks with 50 labels each would reach the 2-second
  filter limit at 0.25 CPU. Accounts with a few labels per task go much
  further: the 60,000-task caller, with 0 to 5, took 1.2 s. The fence
  (problem 6) can make a selective filter that names `labels` costlier than
  today. Denormalised labels (candidate 4c) are the way out if this binds.
- **Short ids cost the caller's whole task count on every list,** deleted
  tasks included, whatever the page. A small page of a large account was
  not measured (D8). For very large accounts the window's sort may exceed
  `work_mem` (the measured containers had the default, 4 MB) and use
  temporary files; this is inferred from the sizes, not observed.
- **Many projects.** The membership array grows with the caller's projects,
  and so do the policy's comparisons; measured up to 200 projects. Sharing
  changes nothing here until a user has many more.
- **Not measured on Neon.** The CPU quota imitated Neon's smallest compute,
  but not its storage, whose page server adds I/O latency a warm container
  does not have. Whether Neon has JIT is unknown. Each measurement used one
  connection, so concurrency was not measured.
- **Some of the report's evidence is thin.** The reviewers' original numbers
  are explained by inference, not reproduction (section 1). Part of the
  1-CPU numbers come from rebuilt containers with the same seeds but
  different uuids. Two baselines measured again there differed by about 9×
  from the first containers in some analyzed cells (default filter beside
  50,000 tasks: 28 against 256 ms), because `ANALYZE` samples at random.
  Some smaller un-analyzed cells at 0.25 CPU may be inflated by checkpoint
  work after cloning; they were not repeated.

## 10. Left to the builder

- The migration's header comment, in the style of 0006; whether to set a
  `lock_timeout` inside it.
- The final text of `listTasksSQL`. Appendix B is what was measured. Keep
  both `MATERIALIZED` CTEs and the array filter, which is what stopped the
  first version's nested loop, and keep 7.2(e) passing.
- **D8's condition.** If the one-off measurement in 7.4 shows a page of 1
  costing more than 50 ms at one CPU, add the fallback: the probes for
  pages of at most 20 rows, the window above that, chosen in Go from the
  page size, with 7.2(e) run over both paths.
- How `TestColumnsMatchTheView` measures the first reference, and how
  `TestFilterModelOnTheWorstTask` excludes the policies' `= ANY`.
- Counters or `EXPLAIN ANALYZE` in 7.2(a), depending on what the savepoint
  rollback keeps.
- The fixtures' exact sizes, under 30,000 rows a table.
- The roll-forward follow-up (section 6.3), as its own change, with its own
  measurement.

## Appendix A. Migration 0011

The report's `R_0011_membership_initplan.sql`, without its psql line, with
the index named as D4 says and its comments shortened. The builder writes
the file's header comment.

```sql
-- 1-2. Membership as one array, evaluated once per statement.
CREATE FUNCTION gray.member_project_ids() RETURNS uuid[]
LANGUAGE sql STABLE SECURITY DEFINER
SET search_path = gray, pg_temp
AS $$
    SELECT coalesce(array_agg(pm.project_id ORDER BY pm.project_id), '{}')
    FROM gray.project_members pm
    WHERE pm.user_id = gray.current_user_id()
      AND pm.deleted_at IS NULL
$$;

REVOKE EXECUTE ON FUNCTION gray.member_project_ids() FROM PUBLIC;
GRANT EXECUTE ON FUNCTION gray.member_project_ids() TO gray_app, gray_filter;

-- 3. The 17 policies. Only the membership test changes.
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

-- 4. Nothing calls it now; without CASCADE this fails if anything does.
DROP FUNCTION gray.is_project_member(uuid);

-- 5. The live unique index, led by task_id. 0003's
-- task_labels_task_id_project_id_idx stays: it serves the foreign key's
-- cascade over deleted links too.
CREATE UNIQUE INDEX task_labels_task_id_project_id_label_id_live_key
    ON gray.task_labels (task_id, project_id, label_id) WHERE deleted_at IS NULL;
DROP INDEX gray.task_labels_project_id_task_id_label_id_live_key;

-- 6. The fence, replaced as gray_views; security_barrier restated; the
-- columns, their names, types and order unchanged.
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
) AS c
WHERE NOT is_expired;
RESET ROLE;
REVOKE CREATE ON SCHEMA api FROM gray_views;
```

## Appendix B. The list

`listPageFirstWindow2SQL` from the report's harness
(`/tmp/gray-perf-harness/variants.go`), which section 1's "Proposed"
numbers measured. `myProjects`, `taskColumns` and `taskListOrder` are
today's constants in `tasks.go`, and the short id's formula is `shortID`'s.

```go
listTasksSQL = `WITH ` + myProjects + `,
page AS MATERIALIZED (
    SELECT t.id, t.display_due_date, t.priority, t.created_at, t.updated_at, t.title, t.completed_at
    FROM gray.tasks_computed t
    WHERE t.id = ANY($1::uuid[]) AND ($2::uuid IS NULL OR t.project_id = $2::uuid)
    ORDER BY ` + taskListOrder + `
    LIMIT $5 OFFSET $6
),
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

The page's filter on the window's output cannot be pushed below the
window, which has no `PARTITION BY`, so each task's neighbours are found
among all of the caller's tasks, as the probes find them. The `page` CTE
and the lookup by id run in one statement, so they share one snapshot and
one `now()`. The final `ORDER BY` repeats the page's order, which ends in
the id and so is total.
