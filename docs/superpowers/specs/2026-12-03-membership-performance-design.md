# Gray Tasks: Membership and List Performance — Design

**Date:** 2026-12-03
**Status:** draft, revised the same day after an independent check (section
11). Three decisions await the owner (D2, D6 and D10 in section 3). Calls
marked *(writer's call)* were made while writing this.

**Sources.** Three, marked where it matters:

- *The report*: a performance investigation of `main` at `c3984d1`
  (`.superpowers/perf/investigation.md` in the owner's main checkout, not
  committed). Its candidate SQL is beside it in `.superpowers/perf/cand/`.
  Its harness, raw plans and timings are under `/tmp/gray-perf-harness/`
  and `/tmp/gray-perf-investigation/`, which will not survive a restart, so
  the SQL this design depends on is copied into appendices A and B. Unless
  marked otherwise, a number is the report's.
- *The check*: an independent check of the first draft. It applied appendix
  A to `postgres:18-alpine` as a non-superuser owner, compared row sets,
  ran the repository's tests and timed filters and lists. Its scripts and
  outputs are in `/tmp/gray-perfcheck/`, also temporary. As far as its
  scripts show, it set no CPU limit.
- *My reproduction*: while revising, I reproduced the check's two most
  consequential findings (W1 and W3, section 11) on `postgres:18-alpine`
  18.7. Autovacuum was off, migrations 0001–0010 were applied as a
  non-superuser owner, then appendix A, then the check's 53,000-row shape.
  No CPU limit.

## Problems found

### While writing the first draft

None of these changes the recommendation. Each changes the work. The check
ran the tests and confirmed 1 and 2.

1. **The fence breaks `TestColumnsMatchTheView`, and changes the premise of
   the filter's plan-size weights.** The weights
   (`api/internal/filter/allowlist.go`, `columnWeights`) rest on "Postgres
   replaces each reference to one of its computed columns with the whole
   expression that defines it". Behind `OFFSET 0` it does not. The fenced
   sub-query computes a column the filter names once per row, and each
   reference above the fence is a plain column reference. The test
   (`api/internal/store/filterquery_db_test.go`) measures a weight as what a
   *second* reference adds, which fell to 1 node for every column, so it
   failed for `labels`, `due_date`, `is_overdue` and `is_ready`. D12 and
   section 5.5 say what replaces it.
2. **`TestFilterModelOnTheWorstTask` fails.** It counts every `= ANY` in a
   filter's `EXPLAIN (VERBOSE)` text and expects only the filter's own. Each
   policy now adds `project_id = ANY ((InitPlan n).col1)`; the check got 10
   where the test expected 7. It must count only the filter's own.
3. **The candidate migration was a psql script.**
   `R_0011_membership_initplan.sql` starts with `\set ON_ERROR_STOP 1`, a
   psql command. golang-migrate's pgx driver sends a file to Postgres as
   one SQL string (`api/internal/migrate`, multi-statement mode off), where
   that line is a syntax error. Appendix A leaves it out.
4. **The report counts 19 policies; there are 17.** They hold 22 calls,
   because five `UPDATE` policies have both `USING` and `WITH CHECK`
   (`api/migrations/0003_access.up.sql`; `0006_server_schema.up.sql`, step
   4). The report's SQL alters all 17, and its three `INSERT` policies keep
   0006's who-did-it terms. The prose was wrong; the SQL is right.
5. **The report does not mention `task_labels_task_id_project_id_idx`.**
   0003 created this index on `(task_id, project_id)`, and it already leads
   with `task_id`. Candidate 6 gains by giving the planner an index-only
   scan of a *partial* index that also holds `label_id`. 0003's index must
   stay: it serves the foreign key's `ON UPDATE CASCADE` when a task moves,
   which must reach soft-deleted links too, and a partial index cannot. The
   evidence for candidate 6 is one shape, the 200-project caller (labels
   filter 373 → 21–24 ms).
6. **The fence removes short-circuiting for `labels`.** Behind the fence, a
   filter that names `labels` builds the labels of every task the fence
   returns before any of the filter's other terms run. The check measured
   it: `priority = 1 AND 'urgent' = ANY(labels)` built labels 4,845 times
   for a 5,000-task caller, where today's analyzed plan built them 1,218
   times. It is still faster than today in both states: 15,211 → 20.5 ms
   un-analyzed and 46 → 15.7 ms analyzed.
7. **Three standing rules change on purpose.** These are CLAUDE.md's list of
   the `SECURITY DEFINER` functions, the list of functions `gray_filter` may
   execute, and the text of `firstStatement`, which CLAUDE.md quotes and
   `TestFirstStatement` pins. The first two are D2; the third is D6 and D9.
   They need the owner's approval, and each is a documentation change in
   the same pull request (section 8).

### By the check (details and evidence in section 11)

8. **The list's short-id window reads other users' rows** (W1). That breaks
   CLAUDE.md's short-id rule, which the first draft claimed to keep. When
   the caller's projects look like a large share of `gray.tasks`, the
   window's per-project read becomes a sequential scan of the whole table.
   For a caller with 1 task beside one user with 53,000 tasks in a single
   project, the list read 53,003 rows of `gray.tasks`, against 1 today (the
   check; I reproduced it). `TestShortIDsReadOnlyTheCallersTasks` did not
   catch it. An `ORDER BY` in the window did not help; turning off
   sequential scans did, reading 3 rows.
9. **The list's page also scanned** (W6). The `page` CTE was seen in a
   sequential scan that read another user's row. Turning off sequential
   scans removes it.
10. **Roll-forward's read regresses** (W3). It runs on every list and get.
    In the 53,000-row shape, analyzed, the check saw it read 1 row today and
    53,001 under 0011. In my reproduction, today's schema scanned after 2 of
    7 analyses and the new one after all 7. So the scan is possible today,
    but 0011 makes it the rule. This change causes it, and section 5.4 fixes
    it here.
11. **The fence puts a floor under every filter** (missing from the first
    draft). A filter's own selective conditions can no longer reach an
    index, so every filter reads all of the caller's tasks. For a
    5,000-task caller, `id = '<uuid>'` went from 0.19 to 4.6 ms un-analyzed
    and from 0.21 to 1.5 ms analyzed. See section 1's second table.
12. **The migration can deadlock with a live request.** It takes `ACCESS
    EXCLUSIVE` table by table, so a request holding one of those tables and
    waiting for another can deadlock with it. Appendix A now locks all seven
    tables in one statement first, with a lock timeout (section 5.1). The
    check proposed this, but the migrating role cannot lock `api.tasks`
    itself, because `gray_views` owns it (I tried: "permission denied for
    view tasks"). So a small window remains, and the migrate Job's one retry
    covers it.
13. **D1's reasoning was wrong** (W5). The first draft said the policy's
    comparison could be an index condition because it is leakproof. A
    policy's condition may always become an index condition. What matters is
    that `project_id = ANY (...)` is an indexable comparison on an indexed
    column, where `gray.is_project_member(project_id)` was a function call.
    Leakproofness decides only whether the *filter's* conditions may run
    before the policy.
14. **The first draft's central test could not fail** (W4). With the
    200-project user in the same database, the planner used the index
    anyway. Section 7.2 now uses one database per shape, and requires a
    control showing that the plan does scan without the setting.
15. **D12's premise was false** (W2). The first draft said the weights
    would overcount. Measured on the first reference, most columns cost
    more than their weights: `labels` 82 against 66, `is_overdue` 60 against
    59, `is_ready` 29 against 24, `is_recurring` 3 against 2, and seven plain
    columns 2 against 1. Only `due_date` cost less, 16 against 17. D12 now
    sets each weight to its measurement.

Not ours: `TestEnvironmentConfig` (`api/internal/deploytest`, "each
environment has its own CLI client") fails on the unmodified branch too.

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

The report's numbers (milliseconds; un-analyzed / analyzed). "Proposed" is
the report's recommendation (R), measured on local `postgres:18-alpine`
containers with one CPU, or with 0.25 of one CPU to imitate Neon's smallest
compute. R put the sequential-scan setting in the filter's savepoint only,
not in every transaction as D6 now does.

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

The check's numbers, for one caller with 5,000 tasks among 45,000 in all
(milliseconds; filters are the filter step alone). They show the fence's
cost beside its gains. A filter that today reaches a selective index of the
caller's own now reads all of the caller's tasks.

| Measured | State | Today | Proposed |
|---|---|---|---|
| Filter `true` | analyzed | 247 | 2.1 |
| `'urgent' = ANY(labels)` | un-analyzed | over 20 s | 20 |
| `priority = 1 AND 'urgent' = ANY(labels)` | un-analyzed | 15,211 | 20.5 |
| `id = '<uuid>'` | un-analyzed / analyzed | 0.19 / 0.21 | 4.6 / 1.5 |
| `title >= 'zz'` (no match) | un-analyzed | 1.1 | 4.7 |
| `project = 'Project 2' AND priority = 1` | un-analyzed | 1.6 | 4.7 |
| `completed_at > now() - interval '7 days'` | un-analyzed | 1.6 | 4.9 |
| List, page of 1 | un-analyzed / analyzed | 136.9 s / 671 | 37 / 17 |
| List, page of 1,000 | as the check reported it | 709 | 157 |

Three more facts frame the rest:

- One list of 200, for 3,000 tasks in 5 projects in the state autovacuum
  leaves a small database in, called `is_project_member` 250,748 times and
  took 2,083 ms. Analyzing `gray.labels` alone took it to 195 ms. Under the
  proposal, a list calls the new function 9 times, however many rows it
  reads.
- Under the report's R, every measured operation took under 0.34 s at one
  CPU, in both statistics states. At 0.25 CPU the slowest was 1.2 s: the
  60,000-task caller's labels filter, un-analyzed. That is inside the
  filter's 2-second limit.
- The fence's floor is about 1 ms per 1,000 of the caller's tasks
  un-analyzed, and about a third of that analyzed, on the check's machine.
  At 0.25 CPU it is several times that (the report's 60,000-task caller:
  default filter 308 / 110 ms).

## 2. Goals, non-goals, anti-goals

**Goals**

- A filter reads none of another user's rows. Its time depends on the
  caller's own data. It never depends on the content of other users' rows,
  and, in every measured shape, not on their number either.
- No request statement on `gray.tasks` reads another user's row in the
  measured shapes: the list, the short ids, roll-forward and the filter.
- Membership is computed once per statement, as an array the planner can
  use as an index condition, not by a function call per row.
- A list's cost is bounded by its page (labels) and by the caller's own
  tasks (short ids), and does not depend on whether `gray.labels` has
  statistics.
- Every security property stays: three `SECURITY DEFINER` functions,
  policies that fail closed, no new privilege for `gray_views` or
  `gray_filter`, and the same columns in `api.tasks`.
- Tests that pin all of the above in both statistics states, one database
  per shape, without wall-clock assertions that a slow runner would break.

**Non-goals**

- Denormalised labels (candidate 4c). Revisit only if label filters over
  tens of thousands of tasks become common.
- Sharing (TODO #2). Nothing here changes for many members per project.
- Any change to the API, the wire types or the filter language.
  `make types-check` is unaffected.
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
- Any setting that outlives its transaction.

## 3. Decisions

| # | Decision | Status | Choice | Why |
|---|---|---|---|---|
| D1 | How policies test membership | Proposed (the report's candidate 1; the owner agreed in principle to a new privileged function) | `project_id = ANY ((SELECT gray.member_project_ids())::uuid[])` in all 17 policies | The scalar sub-select runs once per statement (an InitPlan). `= ANY` on the indexed `project_id` is an indexable comparison, so it can be the index condition of `tasks (project_id, id)`; the function call it replaces could never be. D6 makes the planner use it |
| D2 | Replace `gray.is_project_member` with `gray.member_project_ids`, or add a fourth definer | **Awaiting the owner** | **Recommend: replace.** Drop `is_project_member` in the same migration | Nothing calls it once the policies change, and `DROP FUNCTION` fails if anything still does. The allowlist stays at three. The new function answers one question about the caller, where the old one answered "is the caller a member of p?" for any p |
| D3 | Index for a task's label links | Proposed (candidate 6) | The live unique index on `task_labels` becomes `(task_id, project_id, label_id) WHERE deleted_at IS NULL` | Same columns, so the same uniqueness. A task's links are one index descent however many projects the caller has: 373 → 21–24 ms for the 200-project labels filter |
| D4 | Rename that index and its entry in `ops/errors.go` | *(writer's call)* | Rename it `task_labels_task_id_project_id_label_id_live_key`, and change `uniqueFields` in `api/internal/ops/errors.go` and its test | An index whose name lists its columns in the wrong order invites someone to "fix" it back. `TestMappedConstraintsExist` fails if the map and the schema disagree. Cost: for the seconds between the migration and the new pods, an old pod reports this one race as `DATABASE_ERROR` instead of a field error |
| D5 | Fence in `api.tasks` | Proposed (candidate 3) | `api.tasks` reads `gray.tasks_computed` behind `OFFSET 0`; same columns | Postgres never pushes a condition into a sub-query with `OFFSET`, so a filter's expressions see only rows that passed the policies, whatever the plan. Cost: a floor of about 1 ms per 1,000 of the caller's tasks un-analyzed, paid by every filter, selective ones included (section 1). The owner should see this trade |
| D6 | Turn off sequential scans: in every request transaction, only in the filter's savepoint, or nowhere | **Awaiting the owner** | **Recommend: every request transaction.** `firstStatement` gains `set_config('enable_seqscan', 'off', true)`, and the filter's savepoint keeps its own `SET LOCAL enable_seqscan = off` | Widened after the check. In the savepoint alone, the filter read only the caller's rows, but the list's window (W1), its page (W6) and roll-forward (W3) still scanned the whole table in shapes with few distinct projects. With the setting in every transaction, the check found every list reading only the caller's rows, and in my reproduction roll-forward read 1 row instead of 53,001 and the list 3 instead of 53,003. The setting lasts for the transaction only. It was not measured on the write paths: the builder must measure them, with roll-forward, before this is accepted (section 5.4). If the owner declines, D8 must fall back to the probes, roll-forward needs its own setting, and the filter keeps the savepoint's |
| D7 | The list picks its page before it builds labels | Proposed (candidate 5, part 1) | Choose the page from the ids and sort keys only, then read the page's rows by id | Labels and label ids are built for the page, not for every match |
| D8 | Short ids by one window pass for every list, or only for large pages | *(writer's call)* | **Every list**, with D6. `GetTask` and `ResolveTask` keep the probes | At a page of 200 the window was at least as fast as the probes in every measured shape: with 200 projects, both on candidate 1 alone, 140 / 74 ms against 741 / 372. A page of 1 at 5,000 tasks took 36.6 / 16.7 ms in all, against 136.9 s / 671 ms today (the check). How much of that is the window was not separated; section 10 gives the condition that would bring back the probes for small pages. Without D6 the window breaks the short-id rule (W1), so D8 depends on D6 |
| D9 | JIT off for every request transaction, or only for filters | *(writer's call)* | **Every transaction**: `firstStatement` gains `set_config('jit', 'off', true)`. The filter keeps its own `SET LOCAL jit = off` | JIT helped in no measured cell beyond run-to-run noise of a few ms. Some analyzed lists of 1,000 got faster without it (73 → 43 ms; 130 → 95 ms). Under candidates 1 and 2, analyzed plans past `jit_above_cost` spent 33–72 ms of 85–245 ms compiling, and the statement timeout does not interrupt the compiler. If Neon has no JIT, the setting does nothing. The check confirmed a transaction-local `jit` is safe behind the pooler |
| D10 | Does production's statistics state call for a one-off `ANALYZE`? | **Awaiting the owner** | **Recommend: check now, and if `gray.labels`, `projects`, `project_members` or `users` has never been analyzed, run `ANALYZE` on those tables once, by hand** | Today, production lists are in the slow state of section 1 whenever `labels` has no statistics. An `ANALYZE` changes no data and is portable. After this change, plans depend much less on statistics, so it is a stopgap, never a scheduled task (section 8) |
| D11 | One migration or several | *(writer's call)* | One, `0011_membership_array.up.sql`, which first locks its seven tables in one statement with a 5-second lock timeout | The server checks for the newest version only, so three files give no useful midpoint. One file is one transaction, so a failure leaves nothing half done. The lock comes first because the migration could otherwise deadlock with a live request (problem 12) |
| D12 | The filter's column weights once the fence is in | *(writer's call, revised after the check)* | Set each weight to its first-reference measurement: `labels` 82, `is_overdue` 60, `is_ready` 29, `due_date` 16, `is_recurring` 3, and every plain column 2 (today 1). `TestColumnsMatchTheView` measures the first reference | Behind the fence a column's first reference brings its expression once, and each later reference costs one node. Weights set to the first reference bound it and overcount the rest. Most filters get heavier in the model, so filters near `maxPlanNodes` that are accepted today may be refused. The densest accepted filter is about 19,400 nodes today and an estimated 24,100 after, under 40,000; the builder checks this against `kinds_test` (section 5.5) |
| D13 | Roll-forward's read | *(writer's call, revised after the check)* | Closed by D6, in this change | The first draft left it for later as a cost, not a channel. The check showed this change makes the scan the rule (problem 10), so it is fixed here. Section 6.2 says what remains |

## 4. Approaches considered

Measurements are at one CPU, un-analyzed / analyzed, from the report's
section 6.7, unless marked.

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
  another user's project. Revocation would no longer be enforced by the
  database. The server would compute an authorization in Go, which the
  rules forbid.

**Labels.**

- *One lateral aggregate for both arrays (4b).* Rejected. Postgres
  evaluates it for every row whether or not the filter names `labels`: the
  default filter went from 1.9 to 11 ms, and `true` from 1.7 to 15 ms
  (3,000 tasks beside 50,000, analyzed).
- *Labels stored on the task (4c).* The fastest labels filter (1.7–2.8 ms,
  against 17–22 ms under candidate 1). Deferred. It needs triggers on
  `task_labels` and `labels`. Renaming one label used by 3,000 tasks
  rewrites 3,000 task rows, and changes their public `updated_at` unless
  `set_updated_at` learns to ignore the cache. The trigger needs either an
  `UPDATE` grant on the cache for `gray_app`, where one mass-assignment bug
  could write any labels, or a fourth definer. And a task's move must
  rebuild them.
- *Candidate 1 alone (4a).* Removes the policy call per label, but with 200
  projects a task's links cost 200 index descents, because the live index
  leads with `project_id`. Candidate 6 fixes that.

**The fence: `OFFSET 0`, not a `MATERIALIZED` CTE.** Both stop Postgres
pushing conditions inward. `OFFSET 0` streams rows; a CTE would store them.

**No fence, relying on D1 and D6 alone.** With sequential scans off in every
transaction, the policy's index condition already keeps other users' rows
from being fetched in every measured shape. Without the fence, a selective
filter on the caller's own columns could still use another index (`id =
'<uuid>'` at 0.19 ms rather than 4.6, the check). Rejected: that guarantee
would rest on plan choice alone. The fence makes the part that matters most
structural. No filter expression ever runs on another user's row, whatever
plan a future Postgres or a future schema produces. For that, every filter
pays a floor of about 1 ms per 1,000 of the caller's own tasks.

**Sequential scans off only in the filter's savepoint** (the report's R, and
the first draft). Rejected after the check (W1, W3, W6): the list and
roll-forward run outside the savepoint and still scanned.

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
ids, so no estimate can do that. An `ORDER BY` inside the window's
per-project read did not stop it scanning the table (the check); D6 did.

**Doing nothing until sharing.** Rejected. Symptom 4 needs no other user: a
single 3,000-task account in 20 projects, un-analyzed, took 9.3 s for a
page of 200, past the 9-second statement timeout.

## 5. The design

### 5.1 Migration 0011

The newest migration is `0010_user_username`, so this one is
`api/migrations/0011_membership_array.up.sql`. No applied migration
changes. golang-migrate sends the file as one string, which Postgres runs as
one implicit transaction. So the policies, the index and the view change
together, or not at all. Appendix A has the whole file. The check applied
the first draft's version as a non-superuser owner. I tested the added lock
statements the same way, in an implicit transaction. Its steps, in order:

0. **Lock first** (D11). `SET LOCAL lock_timeout = '5s'`, then one `LOCK
   TABLE gray.projects, gray.project_members, gray.tasks, gray.task_events,
   gray.labels, gray.task_labels, gray.comments IN ACCESS EXCLUSIVE MODE`.
   Taking every table at the start, rather than one per `ALTER POLICY`,
   narrows the time in which a request holding one of them can deadlock
   with the migration. The timeout makes the migration give up after 5
   seconds rather than queue its locks while every new request waits
   behind them. `api.tasks` cannot be in the statement: the migrating role
   neither owns it nor holds a privilege that allows `LOCK` ("permission
   denied for view tasks"). A filter statement that holds `api.tasks` and
   waits for a table can therefore still deadlock with step 6. Postgres
   detects it and ends one of the two. If it ends the migration, the Job
   fails and retries once (`backoffLimit: 1` in
   `k8s/{staging,prod}/migrate-job.yaml`), and ArgoCD's sync retry follows
   that. `SET LOCAL` works in golang-migrate's implicit transaction (tested),
   and the setting ends with it.
1. **Create `gray.member_project_ids()`.** It is `LANGUAGE sql STABLE
   SECURITY DEFINER SET search_path = gray, pg_temp`, takes no argument,
   writes nothing, and returns the current user's live memberships as a
   `uuid[]`. Its rule is `is_project_member`'s exactly: a `project_members`
   row of `gray.current_user_id()` whose `deleted_at` is null. The project's
   own `deleted_at` is not consulted, as before, because the views and
   queries filter deleted projects. With no current user, a malformed one,
   or no live membership, it returns `'{}'`, and `= ANY ('{}')` is false,
   so every policy fails closed (the check confirmed it). It is a definer
   for `is_project_member`'s two reasons. `project_members`' own policy
   calls it, and a policy that read `project_members` itself would recurse.
   And `gray_filter`, which reaches it through the views' policies, holds
   nothing in `gray`. Being a definer with a `SET` clause also means
   Postgres never inlines it, which would run its body as the caller.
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
   "operator does not exist: uuid = uuid[]". The check found reads of 11
   relations identical under 7 caller settings, and 756 write attempts
   identical in counts and SQLSTATEs, before and after.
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
   refuse a changed column; `security_barrier` is restated because it
   replaces a view's options. The check confirmed the columns, the option,
   the owner and the grants. Only `api.tasks` changes, so `gray_app`'s
   reads of `gray.tasks_computed` by id keep their index lookups.

The locks last until the migration commits. At today's sizes that is well
under a second. A request in that moment waits, up to its own 5-second lock
timeout.

### 5.2 Store: the list

`listTasksSQL` (`api/internal/store/tasks.go`) is replaced by appendix B's
statement. It returns the same rows, every column equal, in the same order:
the report found no difference over 3 filters, 2 page sizes and 4 sort keys
on 4 databases, and the check none in 3,360 comparisons. It relies on D6:
without it, both its CTEs can scan `gray.tasks` whole (W1, W6).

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
  the caller's projects at a time (`x.project_id = m.project_id`), deleted
  tasks and tasks of deleted projects included, which is exactly the set
  the probes read. The window's result is then filtered to the page's ids by
  an array. Both CTEs are `MATERIALIZED`, and the short id's formula is
  `shortID`'s. The cost is the caller's task count, once per list, not two
  probes per project per row. The per-project read has no bound on the id,
  so the planner is free to scan the table for it; with D6 it reads each
  project through `(project_id, id)`. In the 53,000-row shape that was 3
  rows, against 53,003 without the setting (my reproduction, analyzed).
- `getTaskSQL` and `resolveTaskSQL` keep `shortID`'s probes: they read one
  task, or eleven.
- The comment above `myProjects` and `shortID` (`tasks.go`, top of the file)
  names `gray.is_project_member`; it should name the policy's array
  instead.

### 5.3 Store: the filter's savepoint

`setUpFilter` (`api/internal/store/filterquery.go`) runs one more statement,
`filterSeqScanSQL = SET LOCAL enable_seqscan = off`. It goes second, after
`filterJITSQL`, and before the role, as a setting of the server's. The
savepoint's rollback undoes it with the other five, and the package comment
that says "all five" says six. It repeats what `firstStatement` already
sets (D6), as the filter's `jit` setting does, so the filter's settings are
whole in themselves. It also has a practical reason: the plan tests
(`planReader` in `filterquery_db_test.go`) run `setUpFilter` on a
transaction that `firstStatement` did not start.

The setting only steers. Postgres 18 prefers the plan with the fewest
disabled nodes, and still finds one when every path is disabled. Under
candidate 1 the policy is an indexable condition on `gray.tasks
(project_id, id)`, so Postgres reaches `gray.tasks` through it even where
its estimate would scan. The setting is not a boundary by itself; the fence
is (section 6).

### 5.4 Every transaction: JIT and sequential scans off

`firstStatement` (`api/internal/db/db.go`) gains two calls, in the same
round trip: `set_config('jit', 'off', true)` (D9) and
`set_config('enable_seqscan', 'off', true)` (D6). It becomes:

```sql
SELECT set_config('app.current_user_id', $1, true), set_config('role', 'none', true),
       set_config('statement_timeout', '9s', true), set_config('lock_timeout', '5s', true),
       set_config('jit', 'off', true), set_config('enable_seqscan', 'off', true)
```

Both last for the transaction only, as CLAUDE.md requires of every setting,
so they cannot reach the next user of a pooled connection. The filter keeps
its own `SET LOCAL jit = off` first in its savepoint, because CLAUDE.md
forbids removing it, and because a test may turn JIT back on inside a
transaction (`TestFilterNeverCompilesWithJIT` does).

With sequential scans off in every transaction, roll-forward's read
(`overdueToRollSQL`) reaches `gray.tasks` through `(project_id, id)`. In the
53,000-row shape, analyzed, it read 1 row instead of 53,001, under both
schemas (my reproduction). The list's page and window read only the
caller's rows (W1, W6).

**Before this is accepted, the builder measures what it costs.** The write
paths, which nobody measured under the setting, with it and without it, at
one CPU, in both statistics states:

- create, edit, complete, reopen, skip, delete and move a task (a move with
  labels too, whose `ON UPDATE CASCADE` reads `task_labels`, `comments` and
  `task_events`);
- set a task's labels, which fires both label triggers;
- create and delete a label and a project;
- add a comment;
- sign-in's `gray.ensure_user`;
- roll-forward with tasks to move;
- the start-up safety check, which reads catalogs inside `db.WithNobody`,
  where some queries have no index path.

Most of these are lookups by key, where the setting should change nothing.
A small table read by index rather than one page scanned costs
microseconds. Any statement that gets measurably slower is reported to the
owner with D6.

### 5.5 The filter package

The fence changes what a reference to a computed column costs (D12). Behind
`OFFSET 0`, Postgres computes a named column once per row in the sub-query,
and leaves out the columns the filter does not name; each later reference
is one node.

- `columnWeights` (`api/internal/filter/allowlist.go`) takes the check's
  first-reference measurements: `labels` 82, `is_overdue` 60, `is_ready`
  29, `due_date` 16, `is_recurring` 3. A column not listed, a plain one,
  weighs 2, not 1 (`filter.go`, where a column without a weight is
  counted). The builder re-reads each from `TestColumnsMatchTheView` rather
  than copying these.
- The comment on `columnWeights` says what the weights now are: each bounds
  a column's first reference, and charging it to every reference
  overcounts the rest. The same comment names
  `TestColumnWeightsMatchTheView`, which does not exist; the test is
  `TestColumnsMatchTheView`.
- `TestColumnsMatchTheView` measures a column's first reference against a
  plain baseline, for example `nodes(c IS NULL) - nodes(id IS NULL)` with
  the baseline's own weight added back, and keeps both its checks: never
  less than the measurement, and within a tenth of it.
- `maxPlanNodes` stays at 40,000. Heavier weights mean filters near the
  limit, accepted today, may be refused. The densest filter the 2,000-byte
  input allows plans at about 19,400 nodes today and an estimated 24,100
  after, under the limit. That is an estimate. The builder recomputes the
  exact counts that `kinds_test.go` asserts (for example
  `2*(1+160*60)+5`, and the filter built to land on `maxPlanNodes+1`),
  rebuilds that boundary case for the new weights, and confirms that no
  filter in `filtertest.Accepted` is newly refused.
- The per-row work bound (`MaxRowWork`) is unaffected: behind the fence a
  column is computed at most once per row, which the model, charging every
  reference, already bounds.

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
| Replacing a view owned by `gray_views`; restate `security_barrier` | Step 6 follows the procedure; `TestViewOptions` is unchanged and passes (the check) |
| `api.tasks` is a compatibility promise | Same 14 columns, names, types and order; `CREATE OR REPLACE` would refuse otherwise; the inner list is explicit |
| `EXECUTE` revoked from `PUBLIC` on every new function, granted per role; `gray_views` executes none | Step 2; `TestFunctionGrants` gains the row `{true, false, true, false}` |
| A new definer goes in `allowedDefiners` and schema design 5.3, with `SET search_path = gray, pg_temp` | It replaces `is_project_member` in both (D2), in the same commit as the migration (section 7.3); declared in step 1 |
| Policies must not filter on `deleted_at` | No policy mentions it; the function filters the membership's own `deleted_at`, as `is_project_member` did |
| Functions in a view or policy run as the caller | That is why it stays a definer: `gray_filter` needs no table privilege |
| `gray_filter` reads only through `api`, with no `USAGE` on `gray` | Unchanged; it cannot name the function (section 7.2) |
| No Neon-only feature | InitPlans, `OFFSET 0`, `LOCK TABLE`, `enable_seqscan` and `jit` are standard Postgres 18 |
| Settings are transaction-local; never set one for a session | `set_config(..., true)` in `firstStatement`; `SET LOCAL` in the savepoint and the migration |
| Short ids read one of the caller's projects at a time through `(project_id, id)` | Get and resolve keep their row comparisons. The list's window reads each project by equality on `project_id`, and reads it through that index **only because of D6**; without D6 it scanned the table (W1). The tests in 7.2 pin it per shape |
| The filter's sequence, pinned by `TestFilterSequence` | Updated to six statements, JIT still first |
| Transactions that write `task_labels` stay at `READ COMMITTED` | Unchanged |
| No authorization in Go | Membership stays in the database (candidate 2c rejected) |
| `42501` from a policy is `NOT_FOUND` | A `WITH CHECK` refusal is still raised by `ExecWithCheckOptions`, which `db.AsViolation` reads; the check found every refusal's SQLSTATE unchanged |
| Nothing touches the database on a timer or at idle | No scheduled `ANALYZE` (D10) |

## 6. The timing channel

### 6.1 How it is closed

Today a filter's time is 4.4 ms plus about 8.5 µs for each other user's row
that passes the filter's cheap conditions. Three layers remove that. Each
is measured, and the third does not depend on plan choice.

1. **The policy is an index condition** (D1). `project_id = ANY (<array>)`
   is an indexable comparison on `project_id`. A policy's condition may
   always be used in an index, so Postgres can put it in the `Index Cond`
   of `tasks_project_id_id_idx`, and of the label indexes in the label
   sub-selects. An index scan then fetches no row of another user's
   project. (Leakproofness plays no part here. It decides only whether the
   filter's own conditions may run before the policy, which the fence makes
   moot.) With candidate 1 alone, the rows of `gray.tasks` a filter read
   equalled the caller's own in every multi-user database but one.
2. **No sequential scans** (D6). The one exception was a table with few
   distinct projects: one other user's 53,000 tasks in a single project.
   Postgres estimates `= ANY (<array>)` as ten elements of one-in-ndistinct
   each, and with two projects in the table it chose to scan all 53,001
   rows. With the setting, it read the caller's one task, and the timing
   went flat (0.4–1.0 ms). D6 now applies to every request transaction, not
   only the filter.
3. **The fence** (D5). A filter's expressions run above `OFFSET 0`, on rows
   that have already passed the policies. Whatever scan Postgres chooses,
   no part of a filter is evaluated on another user's row. In the
   53,000-row shape, candidate 1 with the fence kept the scan, and its time
   no longer followed the other user's data (4.0–4.7 ms, no trend).

Across 12 scenarios, both statistics states and every filter, the rows of
`gray.tasks` a filter read under the report's R never exceeded the
caller's own. Section 7.2 turns that into tests, one database per shape.

### 6.2 What remains open

- **Plan choice.** That no statement *fetches* another user's row rests on
  the index condition and the setting, not on a guarantee. The setting only
  steers: a statement with no usable index path still scans. In the task
  routes every statement has one. Elsewhere it need not: reading
  `gray.filters` including deleted ones finds no use in the partial index
  `filters_user_id_name_live_key`, for example. Such statements carry only
  the server's conditions and ids, never a user's expression.
- **Index depth.** A B-tree descent costs the logarithm of the whole index.
  No user can steer it.
- **The routes not measured.** Labels, comments, projects and saved filters
  were not measured, under the old schema or the new. Their conditions are
  ids and server constants.

Roll-forward's read, which the first draft left open, is closed by D6 in
the measured shape. The list's page and short ids, which the first draft
did not know were open, are closed the same way.

### 6.3 Why the remainder is acceptable

A timing channel matters when a user can choose the condition that other
users' rows are tested against. Only the filter lets a user do that. The
filter is now closed by structure (the fence), and, in every measured
shape, by plan as well. What remains is plan choice for statements whose
conditions the server writes. At worst such a statement reads more rows
than it needs, and its time can show the size of a table, not the content
of any row. The tests of section 7.2 hold the plans for the shapes known to
tempt a scan, so a regression in Postgres's choices, or in the schema,
fails CI rather than reaching production.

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
  larger ones at random. Keep every table in a plan test under 30,000 rows,
  other users' `task_labels` included. My reproduction saw the cost of
  breaking this: at 53,001 rows, today's roll-forward plan changed between
  analyses of the same data.
- **Control the un-analyzed state.** Before seeding, turn autovacuum off on
  that database's tables, as the owner (`ALTER TABLE ... SET
  (autovacuum_enabled = false)`). This changes one test database, not a
  role. Then assert the state before measuring (no `pg_stats` rows for the
  table) rather than assume it.
- **Run every plan test in both states**, never analyzed and fully
  analyzed. The plans that went wrong did so in one state or the other.
- **One database per shape.** A shape that tempts a scan can be hidden by
  data that does not, as the first draft's combined fixture was (W4).

### 7.2 New tests

a. **`TestRequestsReadOnlyTheCallersRows`** (`internal/store`), the one that
   pins the channel shut and the short-id rule kept. It runs over shapes,
   each in its own database, each in both statistics states:
   - *Few projects*: a caller with 1 or 2 projects (24 tasks, 4 deleted,
     with labels) beside one user with at least 14,000 tasks in a single
     project. This is W1's and W3's shape. Give that user some overdue
     `bump_next` tasks, so that roll-forward's predicate matches rows.
   - *Many projects*: the same caller beside a user with 14,000 tasks over
     200 projects, the shape that started from every project.

   In each, run through the server's own code: the list (`ListTasks`, a
   page of 200 and a page of 1), a get and a resolve (the short ids),
   roll-forward's read (`OverdueToRoll`), and the filters default, `true`,
   `'x' = ANY(labels)`, `title >= 'a'`, `priority = 1`, `is_overdue`, an
   ordering on `description`, and one that names every column, each through
   `TaskIDsMatching`. For each statement:
   - Rows read: the sum of `pg_stat_get_xact_tuples_returned` and
     `pg_stat_get_xact_tuples_fetched` over `gray.tasks` and each of its
     indexes, and the same for `gray.task_labels` and `gray.labels`, read as
     `gray_app` before and after in the same transaction. The check found
     these counters deterministic, and found that they survive `ROLLBACK TO
     SAVEPOINT`, so they work around a filter. The difference must be at
     most 6 times the caller's own rows of that table, deleted ones included,
     as `TestShortIDsReadOnlyTheCallersTasks` bounds its count. That is far
     below the other user's 14,000.
   - Plan: from `EXPLAIN (ANALYZE, VERBOSE, FORMAT JSON)`, no `Seq Scan`
     reads `gray.tasks`. For a filter, its own marker constant appears only
     in nodes above the fence's `Subquery Scan`.
   - Answers: the ids returned are exactly the caller's expected ones.

   **And a control that proves the setting matters.** In the few-projects
   shape, run the same statements in a transaction that turns sequential
   scans back on after `firstStatement` (`SET LOCAL enable_seqscan = on`),
   and assert that at least the list's window and roll-forward's read do
   scan `gray.tasks`. If the control does not scan, the fixture does not
   test what it claims, and its sizes must change until it does, still
   under 30,000 rows a table.
b. **`TestTheFenceHoldsUnderAScan`.** The few-projects shape. After
   `setUpFilter`, in the test's own savepoint, force a scan
   (`enable_indexscan` and `enable_bitmapscan` off; `enable_seqscan` on).
   Assert from the `VERBOSE` plan that the filter's marker still appears
   only above the fence. This shows that the fence, not the scan choice,
   keeps a filter's expressions off other users' rows.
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
   in `shortid_db_test.go` shows how). The check's 3,360 comparisons found
   no difference; this keeps it so.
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
h. **`firstStatement`'s settings hold for the transaction and end with
   it.** After `db.WithUser` begins, `current_setting('enable_seqscan')` and
   `current_setting('jit')` are `off`; on the same connection afterwards,
   outside a request, they are back to the server's defaults.

### 7.3 Tests that change

These fail unless `allowedDefiners` changes in the same commit as the
migration. The check ran the migration alone and saw them fail:
`TestSafetyCheckStillPasses` (`internal/dbtest/server_schema_test.go`),
`TestSchemaCheckPassesInsideWithNobody` (`internal/db/db_test.go`), every
serve test in `cmd/gray-server` (`TestServeServesAndDrains`,
`TestASecondSignalStopsAtOnce`, `TestRunServeStopsAtOnceOnASecondSignal`),
and nearly every test in `internal/schemacheck`. Each runs the start-up
safety check, which refuses a definer not on the allowlist.

| Test | Change |
|---|---|
| `allowedDefiners` (`internal/schemacheck/check.go`) | `"gray.member_project_ids()"` replaces `"gray.is_project_member(uuid)"` |
| `TestFunctionGrants` (`internal/dbtest/privileges_test.go`) | The `is_project_member` row becomes `"gray.member_project_ids()": {true, false, true, false}`. Otherwise `has_function_privilege` fails on the dropped function |
| `TestOnlyThreeDefinerFunctions` (`internal/dbtest/functions_test.go`) | `gray.create_project`, `gray.ensure_user`, `gray.member_project_ids` |
| `TestCheckDefinerWithoutSearchPath`, `TestCheckDefinerSearchPathSpelling` (`internal/schemacheck/check_test.go`) | Alter `gray.member_project_ids()` in place of `gray.is_project_member(uuid)` |
| `TestDeletedMembershipGrantsNothing`'s comment (`internal/dbtest/isolation_test.go`) | Names the policy's array |
| `TestFilterSequence` (`internal/store/source_test.go`) | Pins `filterSeqScanSQL` and the order JIT, seqscan, timeout, time zone, search path, role |
| `TestFirstStatement` (`internal/db/enforce_test.go`) | Pins the two new calls, `set_config('jit', 'off', true)` and `set_config('enable_seqscan', 'off', true)` |
| `TestColumnsMatchTheView` (`internal/store/filterquery_db_test.go`) | Measures the first reference (problem 1, D12) |
| `TestFilterModelOnTheWorstTask` | Counts only the filter's own `= ANY`, for example by leaving out those whose right side is `((InitPlan` (problem 2) |
| `kinds_test.go` (`internal/filter`) | Its exact plan-node counts follow the new weights; the case built to land on `maxPlanNodes+1` is rebuilt (section 5.5) |
| `TestErrorTranslation` (`internal/ops/errors_internal_test.go`) | The new index name |
| Unchanged, and must pass | `TestViewOptions`, `TestShortIDsReadOnlyTheCallersTasks`, `TestShortIDsAndReferencesMatchTheDefinition`, `TestMappedConstraintsExist`, `TestCheckPassesOnMigratedDatabase`, the collation tests, `TestFilterNeverCompilesWithJIT` |
| Failing before this change | `TestEnvironmentConfig` (`internal/deploytest`) fails on the unmodified branch; not this change's to fix |

### 7.4 Benchmarks, by hand

Go benchmarks (`Benchmark...`, run only with `-bench`, so never in CI's
`go test`) over smaller copies of the report's shapes, for a person to
compare before and after. Two measurements must be made once, by hand,
before merging: section 5.4's write paths under D6, and D8's open case
(section 10).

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
2. **One pull request** holds the migration, the store, `db`, `filter` and
   `ops` changes, the tests, and the documentation below. The server and the
   migration must ship together, because the server refuses any version but
   its own, and the allowlist must change in the same commit (section 7.3).
   CI's four checks pass; `make smoke-image` passes. A bifrost preview
   migrates its copy of staging.
3. **Staging.** Merging to `main` lets the Image Updater move staging. The
   migrate Job applies 0011 in the `Sync` phase, before the Deployment
   changes. If the migration's lock times out or loses a deadlock, the Job
   fails and retries once; if that fails too, ArgoCD's sync retries with
   backoff and the old pod keeps serving. For the seconds between the Job
   and the new pod, the old pod serves against 0011. That works: no Go code
   calls `is_project_member`, and the policies and the view return the same
   rows. The one difference is D4's, an unlikely race reported as
   `DATABASE_ERROR`. If the old pod restarts in that window, it refuses to
   start, as with any migration.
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
   prefix, a task's view, an edit and a completion.
5. **Production.** Repeat step 1's query. Then `bif promote`. ArgoCD's sync
   runs the Job, then the Deployment. Repeat step 4's checks.
6. **Afterwards.** Read step 1's query again a week later, to see whether
   autovacuum has analyzed `labels`. The design no longer depends on it;
   this is only to know.

Production today is the owner's own data, so any moment will do for the
migration's locks.

**Documentation, in the same pull request:**

- **CLAUDE.md.**
  - The definer list (`gray.member_project_ids`, `gray.ensure_user`,
    `gray.create_project`).
  - `gray_filter`'s `EXECUTE` list (`gray.current_user_id` and
    `gray.member_project_ids`).
  - The quoted `firstStatement`, which gains two settings:
    `set_config('jit', 'off', true)` and `set_config('enable_seqscan',
    'off', true)`.
  - The short-id paragraph: the list's window, alongside get and resolve's
    probes, and that the window reads one project at a time through
    `(project_id, id)` only because sequential scans are off.
  - The filter limits: the column weights bound a column's first
    reference behind the fence.
  - The JIT trap: every transaction now turns JIT off, and the filter keeps
    its own.
  - Four new traps:
    - The fence in `api.tasks` is what keeps a filter's expressions off
      other users' rows. Never remove it, and keep its inner column list
      explicit. It costs every filter a read of all the caller's tasks.
    - Every request transaction runs with sequential scans off
      (`firstStatement`), and the filter sets it again in its savepoint
      (`TestFilterSequence`). A query written so that no index can serve it
      will still scan, and the per-shape tests are what catch one.
    - A new policy tests membership as `X = ANY ((SELECT
      gray.member_project_ids())::uuid[])`. Both the sub-select and the cast
      are required; a bare call runs per row.
    - A migration that changes policies on several tables locks them all in
      one statement first, with a lock timeout (0011).
- **Schema design** (`2026-11-30-schema-design.md`).
  - 5.3: the definer list and the grants.
  - 6.6: the index.
  - 7: `api.tasks` reads `gray.tasks_computed` behind a fence, with its
    columns unchanged.
  - 12: the item "Policy cost grows with the number of projects" is
    resolved in 0011.
  - 14: an entry for this change.
- **Server design** (`2026-11-30-server-design.md`).
  - 5.2: the first statement, with its two new settings.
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
  That no statement even fetches another user's row rests on plan choice:
  the index condition and the setting. Postgres guarantees no plan. The
  tests in 7.2 hold it, in both statistics states, for the shapes they
  build.
- **The fence rests on planner behaviour, not a documented guarantee.**
  Postgres has long refused to push conditions into a sub-query with
  `OFFSET`, which is why `OFFSET 0` is the fence everyone uses. Test 7.2(b)
  would catch a change.
- **The fence's floor.** Every filter reads all of the caller's tasks,
  however selective it is. That is about 1 ms per 1,000 tasks un-analyzed on
  the check's machine, and several times that at 0.25 CPU: a 5,000-task
  caller's `id = '<uuid>'` went from 0.19 to 4.6 ms. It grows with the
  caller's own tasks only.
- **Sequential scans off everywhere is unmeasured on the writes.** Section
  5.4 requires that measurement before D6 is accepted. A statement with no
  usable index path still scans, and the setting can stop helping silently
  if a later schema change removes the path a query relies on. The per-shape
  tests would catch it for the task routes, not elsewhere.
- **Labels still cost per task.** Under the proposal a labels filter costs
  about 0.035 ms per task with 50 labels at one CPU, and more without
  statistics (333 ms un-analyzed against 32 ms analyzed for the 10,000-task,
  20-project account). At 0.25 CPU the 3,000 × 50-label account took 801 /
  407 ms. By linear extrapolation, which was not measured, an un-analyzed
  account of about 7,500 tasks with 50 labels each would reach the 2-second
  filter limit at 0.25 CPU. Accounts with a few labels per task go much
  further: the 60,000-task caller, with 0 to 5, took 1.2 s. Behind the fence
  a filter that names `labels` builds them for every task, even when its
  other terms are selective (problem 6), though that was still faster than
  today where measured. Denormalised labels (candidate 4c) are the way out
  if this binds.
- **Short ids cost the caller's whole task count on every list,** deleted
  tasks included, whatever the page. For very large accounts the window's
  sort may exceed `work_mem` (the measured containers had the default,
  4 MB) and use temporary files; this is inferred from the sizes, not
  observed.
- **Filters near the plan-size limit may now be refused** (D12). This is
  estimated, not shown, until `kinds_test` is recomputed.
- **The migration can still lose a deadlock to a live filter,** since the
  view cannot be locked first (problem 12). The Job's retry covers it.
- **Many projects.** The membership array grows with the caller's projects,
  and so do the policy's comparisons; measured up to 200 projects. Sharing
  changes nothing here until a user has many more.
- **Not measured on Neon.** The CPU quota imitated Neon's smallest compute,
  but not its storage, whose page server adds I/O latency a warm container
  does not have. Whether Neon has JIT is unknown. Each measurement used one
  connection, so concurrency was not measured.
- **Some evidence is thin.** The reviewers' original numbers are explained
  by inference, not reproduction (section 1). Part of the report's 1-CPU
  numbers come from rebuilt containers with the same seeds but different
  uuids. Two baselines measured again there differed by about 9× from the
  first containers in some analyzed cells (default filter beside 50,000
  tasks: 28 against 256 ms), because `ANALYZE` samples at random. Some
  smaller un-analyzed cells at 0.25 CPU may be inflated by checkpoint work
  after cloning; they were not repeated. The check's timings and mine had
  no CPU limit, as far as the scripts show, and are comparable only within
  each table.

## 10. Left to the builder

- **Section 5.4's measurement** of the write paths, roll-forward and the
  safety check under D6, reported to the owner before D6 is accepted.
- The migration's header comment, in the style of 0006.
- The final text of `listTasksSQL`. Appendix B is what was measured. Keep
  both `MATERIALIZED` CTEs and the array filter, which is what stopped the
  first version's nested loop, and keep 7.2(e) passing.
- **D8's condition.** Measure a page of 1 for a 10,000-task, 20-project
  account, at one CPU, in both states, with the window and with page-first
  probes (the window's sid CTE replaced by `shortID`). If the window costs
  more than 20 ms beyond the probes, add the fallback: probes for pages of
  at most 20 rows, the window above that, chosen in Go from the page size,
  with 7.2(e) and 7.2(a) run over both paths. (The check's page of 1 at
  5,000 tasks, 36.6 / 16.7 ms in all, did not separate the window from
  choosing the page.)
- The new `columnWeights` from `TestColumnsMatchTheView`'s first-reference
  measurement; `kinds_test.go`'s counts and its boundary case; confirming
  no accepted filter is newly refused (section 5.5).
- How `TestFilterModelOnTheWorstTask` leaves out the policies' `= ANY`.
- The fixtures' exact sizes: under 30,000 rows a table, and large enough
  that 7.2(a)'s control scans.

## 11. Changes after the independent check

The check applied the first draft to `postgres:18-alpine` and found the
security core sound. These held:

- Appendix A applies as the non-superuser owner.
- Reads were identical for 11 relations under 7 caller settings, and 756
  write attempts were identical in counts and SQLSTATEs.
- The function is truthfully `STABLE`, returns `'{}'` and fails closed, and
  its InitPlans run once.
- The view keeps its 14 columns, `security_barrier`, owner and grants.
- Appendix B equals today's list in 3,360 comparisons.
- The `pg_stat_get_xact_tuples_*` counters survive `ROLLBACK TO SAVEPOINT`
  and are deterministic.
- A transaction-local `jit` is safe behind the pooler.

It also found six things wrong, and some missing. Each is now folded into
the sections named:

| Finding | What changed |
|---|---|
| W1: the list's short-id window scans other users' rows, breaking the short-id rule the first draft claimed to keep | Problem 8; D6 widened to every transaction; D8 now depends on D6; 5.2; 5.7; 7.2(a) |
| W2: first-reference node counts exceed most weights | Problem 15; D12 revised; 5.5; `kinds_test` in 7.3 |
| W3: roll-forward regresses because of D1 | Problem 10; D13 revised (closed here by D6); 5.4; 6.2 |
| W4: the first draft's central test could not fail | Problem 14; 7.1; 7.2(a), now one database per shape, with a control |
| W5: the leakproof reasoning in D1 and 6.1 was wrong | Problem 13; D1; 6.1 |
| W6: the list's page CTE also scanned | Problem 9; 5.2; D6 |
| The fence's floor cost on every filter | Problem 11; section 1's second table; D5; section 4; section 9 |
| D8 data (page of 1 at 5,000 tasks: 36.6 / 16.7 ms) | D8; section 10's condition, now relative to the probes |
| Tests that fail unless `allowedDefiners` changes in the same commit; the definer-list test is `TestOnlyThreeDefinerFunctions` | 7.3; rollout step 2 |
| The migration can deadlock with a live request | Problem 12; D11; 5.1 step 0; appendix A |
| `TestEnvironmentConfig` fails on the unmodified branch | Noted as not ours (problems; 7.3) |

**What I checked myself, and where I differ.**

- *W1*: reproduced. With appendix B as the list, a 1-task caller beside one
  user's 53,000 tasks in a single project read 53,003 rows of `gray.tasks`
  by sequential scan (analyzed); with `enable_seqscan` off, 3. Today's list
  read 1.
- *W3*: reproduced in substance, with one difference. Over seven analyses
  of the same data, today's roll-forward read scanned after 2 and read 1
  row after 5; the new one scanned after all 7. So "1 row today" is today's
  usual plan, not its only one: the scan is possible today, and 0011 makes
  it certain in this shape. Both schemas read 1 row with sequential scans
  off. The design treats it as a regression this change causes, as asked,
  because in this shape it is one.
- *Lock first*: I agree, with one correction. The migrating role cannot
  lock `api.tasks` ("permission denied for view tasks", tested), so the lock
  covers the seven tables, and a narrower deadlock window with a live
  filter remains, which the Job's one retry covers. `SET LOCAL lock_timeout`
  and the seven-table `LOCK` both work in golang-migrate's implicit
  transaction as the non-superuser owner (tested).
- *W5*: I agree. A policy's quals sit at the lowest security level, so
  Postgres may always use them in an index condition. Leakproofness only
  decides whether a higher-level qual, such as the filter's, may run before
  them.
- *W2, W4, W6 and the rest*: I did not re-measure them. W2 and the test
  failures match what the first draft predicted for the two store tests,
  and the check's test outputs show both failures as predicted.

## Appendix A. Migration 0011

The report's `R_0011_membership_initplan.sql`, without its psql line, with
the index named as D4 says, with step 0 added, and with its comments
shortened. The builder writes the file's header comment.

```sql
-- 0. Every table whose policy changes, locked at once, giving up after 5 s.
-- api.tasks cannot be locked here: gray_views owns it.
SET LOCAL lock_timeout = '5s';
LOCK TABLE gray.projects, gray.project_members, gray.tasks, gray.task_events,
           gray.labels, gray.task_labels, gray.comments
    IN ACCESS EXCLUSIVE MODE;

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
numbers measured and the check compared with today's list. `myProjects`,
`taskColumns` and `taskListOrder` are today's constants in `tasks.go`, and
the short id's formula is `shortID`'s. It reads only the caller's rows when
sequential scans are off (D6), and not otherwise (W1, W6).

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
