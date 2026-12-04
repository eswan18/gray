# Gray Tasks: Membership and List Performance — Design

**Date:** 2026-12-03
**Status:** built on branch `perf`, for the recommended answers to D2 and
D6, which the owner approved on 2026-12-03 after D6's measurement (section
12). D10 is the owner's, by hand, at rollout (section 8). The draft was
revised the same day after an independent check (section 11); changes made
while building are in section 13. Calls marked *(writer's call)* were made
while writing this.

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
   They needed the owner's approval, given on 2026-12-03, and each is a
   documentation change in the same pull request (section 8).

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
    tables first, all at once or none, and never queues for them (section
    5.1). The check proposed one `LOCK` statement with a lock timeout; the
    review of the build found that it still deadlocked, and that a lock
    failure left the migration recorded as dirty, which no retry could get
    past, so step 0 retries with `NOWAIT` and `migrate.Up` undoes the dirty
    mark of a lock failure. The migrating role cannot lock `api.tasks`
    itself, because `gray_views` owns it (I tried: "permission denied for
    view tasks"). So a small window remains with step 6; a migration that
    loses it is rolled back whole and run again by the Job's retry.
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

### By the review of the build (the fix round after Task 6)

16. **The plan model refused filters `main` accepts** (D12, revised).
    Task 4 set each weight to a column's first reference but kept charging
    it to every reference and to every copy an IN the model cannot prove is
    one `= ANY` makes, once per item. Behind the fence a later reference or
    copy is one reference to the fence's output, so the model refused
    filters whose plans were tiny: `GREATEST(is_overdue x15, NULL) IN (41
    items)` planned 79 nodes and counted 37,641, and six shapes `main`
    accepts went to `filtertest.Rejected`. The model now charges each
    distinct column its weight once a filter and every reference and copy
    `plainColumnWeight` (`internal/filter`, `planSize`). Over 36,347
    filters through `origin/main`'s `Parse` and this tree's, none `main`
    accepts is refused; 1,374 that `main` refused on the plan budget alone
    are accepted, and the largest of them planned 71 to 264 nodes and ran
    in under 30 ms on a 5,000-task caller (section 5.5).
17. **The model undercounted what Postgres adds that the parse tree
    lacks.** A simple CASE plans each WHEN as a comparison of a
    placeholder, which may be coerced, two or three nodes the tree does not
    have, and a CASE with no ELSE gains a NULL default: `CASE
    priority WHEN 1 THEN 1` x120 planned 607 nodes against 367. A date
    keyword that meets another type is cast: `COALESCE(CURRENT_DATE` x60`,
    CURRENT_TIMESTAMP) > created_at` planned 126 against 68. And a
    condition that names no column, beside one that does, puts a gating
    Result above the fence that repeats its outputs (19 nodes more). All
    three are counted now; over 366 filters in seven databases the plan
    never exceeds the model (worst ratio 0.961).
18. **The weights held only in an empty database.** A plan's shape, and so
    its nodes, follow the statistics: the review measured `labels`' first
    reference at 86 unanalyzed and 87 analyzed beside data (weight 82), and
    `project`'s at 6 (weight 2). `TestColumnsMatchTheView` now measures in
    an empty database and three seeded shapes in both statistics states,
    and each weight is the most it measured plus a quarter.
19. **Labels were read across users in small databases** (section 6.2). With
    statistics and sequential scans off, `gray.tasks_computed`'s label
    sub-selects joined a task's links to `gray.labels` by a merge join along
    `labels_pkey`, an index scan with no condition and the policy a filter,
    reading every user's labels: in a table of a few dozen rows that costs
    less than a probe per link, and which plan won varied between
    databases and between test runs. The build recorded it in 22 to 31 of
    40 databases; the final review, in four runs, saw it in 2 to 5 of 40 a
    run. Neither is a rate to rely on. At 2 in 40, a run of 40 databases
    misses it altogether with probability (38/40)^40, about 13%, one run in
    eight; at 5 in 40, about 0.5%; at 22 in 40, never in practice. So
    `TestEveryStatementReadsOnlyTheCallersRows` catches a regression of
    this kind in most runs, not in every run: one failure is real, and a
    pass is evidence, not proof. Task 6 had hidden it
    by leaving the other user's labels out of its small shape. Migration
    0011's step 7 replaces `gray.tasks_computed` so that each link looks its
    label up in a `LATERAL` sub-query ending in `OFFSET 0`, which cannot
    become a join; `removeTaskLabelsSQL`, which had the same join, does the
    same (section 5.1).
20. **Deleting a label read every user's label links** (D3's cost). Every
    index on `task_labels` but the primary key leads with `task_id` since
    step 5, and the unlink named its links by `label_id` alone, so
    Postgres skip scanned the live unique index, or read 0003's whole in a
    bitmap scan, the policy's array a condition on a later column, in every
    database tried. It now names them by task: `task_id = ANY` of the
    label's project's tasks.
21. **A check that could never fail.** `TestAPITasksIsFenced` asserted
    that the view's text has no `c.*`, which `pg_get_viewdef` never prints;
    it now compares the fenced sub-query's column list with the 15 named.

Not ours: `TestEnvironmentConfig` (`api/internal/deploytest`, "each
environment has its own CLI client") failed on the unmodified branch too,
without `kustomize`. *Since fixed on `main`* (#23, `14dfdd1`), on which
this branch was rebased before its final verification; it passes there
with `kustomize` 5.8.2 and skips without it (section 13).

### By the final review of the branch

Migration 0011's SQL and the server's code stood; these are in the
recovery, the tests, CI and the documents.

22. **The recovery could mark a partly committed migration clean.**
    `undoLockFailure` trusted `TestMigrationsAreOneTransaction` that each
    file is one transaction, but the test read only each statement's first
    word. Postgres runs a file of one statement outside a transaction
    block, so a lone `DO` block can `COMMIT` partway: the review's
    one-statement file left its table behind after the 55P03, and a 0012
    of one `DO` loop committing a batch at a time passed the test; a lone
    `CREATE INDEX CONCURRENTLY` leaves an invalid index (checked by hand on
    18.7). A file of two statements or more runs as one implicit
    transaction, in which those fail with 2D000 or 25001 and roll the whole
    file back (`TestSeveralStatementsCannotCommitPartway`). So the
    recovery now undoes only a file of two statements or more with no
    transaction control and nothing that commits as it goes
    (`oneTransaction`), the test refuses a one-statement migration after
    0011, `CALL`, `VACUUM`, `REINDEX` and `CONCURRENTLY`, and
    `TestMigrationsLockTheirTablesFirst` holds every migration from 0011 on
    to the lock loop's rule (CLAUDE.md). The recovery's guards were also
    held by no test: adding 57014 to the lock failures, or dropping the
    check that the error is the recorded file's own, left
    `TestUpUndoesOnlyALockFailure` passing. It and
    `TestUndoLockFailureActsOnlyOnItsFilesOwnError` now fail on each.
    Migrations 0001 to 0010 meet the new statement rules; 0007 is one
    statement, and 0003, 0006 and 0008 change policies or lock several
    tables without the loop. All are applied everywhere, so the rules
    start after them.
23. **The statement test did not run every request.** `everyRequest`
    left out ten functions `ops` calls (`CreateFilter`, `UpdateFilter`,
    `DeleteFilter`, `GetFilter`, `CreateProject`, `UpdateMe`,
    `GetOwnComment`, `MarkIncomplete`, `SetDueDate`, `CheckProject`), a
    list by project, `Now`, and `auth`'s sign-in. It now has a request
    for each, as `ops` composes it, and
    `TestEveryRequestCallsEveryStoreFunction` reads store's source and
    fails on an exported function that takes a `pgx.Tx` and that no
    request calls, unless `notInEveryRequest` gives the reason. Sign-in's
    statements are `auth`'s, which store's tests may not import, so
    `TestSignInReadsOnlyByKey` holds them in `auth`, with the plan checks
    shared through `testdb`. Both now also read the plans Postgres reports
    as each statement runs (`auto_explain`, `testdb.ExplainNested`), which
    show what `EXPLAIN` shows as one node: the bodies of
    `gray.member_project_ids`, `gray.create_project` and
    `gray.ensure_user`, triggers' queries and foreign keys' checks. They
    found one walk, in `gray.member_project_ids()` itself, which every
    policy calls once a statement: its `array_agg(... ORDER BY
    project_id)` makes Postgres, with statistics and in a small table,
    skip scan `project_members_project_id_user_id_key` on `user_id`, in
    project order, one descent per project in the database through other
    users' index entries, though fetching none of their rows. It did so in
    all 40 analyzed databases of a run and in none of 40 unanalyzed;
    without the `ORDER BY` the same statement reads
    `project_members_user_id_idx`. It is a cost of a descent a project,
    not a channel: the function runs as its owner, returns the caller's
    memberships alone, and its condition is the server's (6.2). *Fixed in
    0011 itself*, which no database has run, since it exists only on this
    branch: the function's `array_agg` has no `ORDER BY`, the array being
    only ever compared with `= ANY` (no test, policy or Go code reads its
    order). Everything else about the function is as it was. Its body now
    reads `project_members` through `project_members_user_id_idx` by
    `user_id` in every database and shape, both statistics states: an
    index scan with statistics in the small and few-project shapes, a
    bitmap scan otherwise, where before it had been the skip scan, or the
    same bitmap scan and a sort. The test accepts no exception, and
    requires that index of the body each time it runs, in the 40 small
    databases and in `TestRequestsReadOnlyTheCallersRows`' shapes
    (`readsMembershipsByUser`).
24. **CI's time, and a plan test that failed under load.** Under the race
    detector, with CPU limits, `internal/store` was still running after 628
    s, against `go test`'s default package timeout of 10 minutes (the `Go`
    job then passed in 14m54s in all: margin, not a failure). Its plan and
    rows-read tests test Postgres's plans, not Go's concurrency, so
    `statements_db_test.go`, `requests_db_test.go`, `weights_db_test.go` and
    the list's shape tests, moved to `list_plans_db_test.go`, are built
    `//go:build !race`, and the plain run alone holds them; what they share
    with the other tests, `readTables` among it, stays in
    `plans_db_test.go`. The store test binary alone, on a 10-core laptop,
    before and after: under the race detector 145 to 148 s before and 34 to
    35 s after; with GOMAXPROCS=2, 253 to 275 s and 37 to 43 s; with
    GOMAXPROCS=1 and its Postgres held to half a CPU, 506 s and 92 s; and in
    the plain run 37 s and 41 s, or 125 s and 140 s so held, the plain run
    now carrying the plan tests and problem 23's requests. Both `go test`
    steps now give an explicit `-timeout`, sized from those numbers (the
    workflow says how). `TestFilterModelOnTheWorstTask` failed once under
    load with "the filter took too long" on a filter of 3 ms, because it ran
    its filters under the filter's own 2 seconds, as did
    `TestReviewAttacksAreRefusedOrFast`, `TestFilterNeverCompilesWithJIT`,
    the collation tests and every `EXPLAIN` of a filter
    (`explainFilterWith`, which `TestRequestsReadOnlyTheCallersRows` uses
    over 14,000 tasks). They now run and explain filters under
    `planTestTimeout`, a minute, through `TaskIDsMatchingWithin`, keep every
    plan assertion, and log the time each filter took instead of asserting
    it under 2 seconds: JIT's compile, which that bound was for, shows in
    the plan, and a cost the model missed shows in the counts. A lock held
    for 2.5 seconds reproduced the failure before the change, and the test
    passes with it after.
25. **The documents said more than was so.** CLAUDE.md's trap "A label is
    looked up by key, one link at a time" held only with statistics: while
    `gray.labels` has never been analyzed, Postgres reaches a link's label
    through `labels_project_id_name_live_key`, the membership array the
    index condition and the id a filter, and reads all of the caller's
    labels for each link (on 18.7: 5 read and 4 removed for each of 6
    links, none of another user's 20). That is only the caller's rows, and
    bounded, so the trap now says so, as step 7 does (5.1). CLAUDE.md said
    the statement test runs every kind of request, which problem 23 made
    true; it now names `TestEveryRequestCallsEveryStoreFunction`, and says
    what a walk seen in few databases means for a run (problem 19). And
    section 8's rollout had no commands: the runbook now has them, with a
    restore point before production, which holds the owner's own data, and
    every check written as a command, tried on a database at version 10
    and at 11.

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
| D2 | Replace `gray.is_project_member` with `gray.member_project_ids`, or add a fourth definer | **Approved by the owner, 2026-12-03** | **Recommend: replace.** Drop `is_project_member` in the same migration | Nothing calls it once the policies change, and `DROP FUNCTION` fails if anything still does. The allowlist stays at three. The new function answers one question about the caller, where the old one answered "is the caller a member of p?" for any p |
| D3 | Index for a task's label links | Proposed (candidate 6) | The live unique index on `task_labels` becomes `(task_id, project_id, label_id) WHERE deleted_at IS NULL` | Same columns, so the same uniqueness. A task's links are one index descent however many projects the caller has: 373 → 21–24 ms for the 200-project labels filter |
| D4 | Rename that index and its entry in `ops/errors.go` | *(writer's call)* | Rename it `task_labels_task_id_project_id_label_id_live_key`, and change `uniqueFields` in `api/internal/ops/errors.go` and its test | An index whose name lists its columns in the wrong order invites someone to "fix" it back. `TestMappedConstraintsExist` fails if the map and the schema disagree. Cost: for the seconds between the migration and the new pods, an old pod reports this one race as `DATABASE_ERROR` instead of a field error |
| D5 | Fence in `api.tasks` | Proposed (candidate 3) | `api.tasks` reads `gray.tasks_computed` behind `OFFSET 0`; same columns | Postgres never pushes a condition into a sub-query with `OFFSET`, so a filter's expressions see only rows that passed the policies, whatever the plan. Cost: a floor of about 1 ms per 1,000 of the caller's tasks un-analyzed, paid by every filter, selective ones included (section 1). The owner should see this trade |
| D6 | Turn off sequential scans: in every request transaction, only in the filter's savepoint, or nowhere | **Approved by the owner, 2026-12-03**, after section 12's measurement | **Recommend: every request transaction.** `firstStatement` gains `set_config('enable_seqscan', 'off', true)`, and the filter's savepoint keeps its own `SET LOCAL enable_seqscan = off` | Widened after the check. In the savepoint alone, the filter read only the caller's rows, but the list's window (W1), its page (W6) and roll-forward (W3) still scanned the whole table in shapes with few distinct projects. With the setting in every transaction, the check found every list reading only the caller's rows, and in my reproduction roll-forward read 1 row instead of 53,001 and the list 3 instead of 53,003. The setting lasts for the transaction only. It was not measured on the write paths: the builder must measure them, with roll-forward, before this is accepted (section 5.4). If the owner declines, D8 must fall back to the probes, roll-forward needs its own setting, and the filter keeps the savepoint's |
| D7 | The list picks its page before it builds labels | Proposed (candidate 5, part 1) | Choose the page from the ids and sort keys only, then read the page's rows by id | Labels and label ids are built for the page, not for every match |
| D8 | Short ids by one window pass for every list, or only for large pages | *(writer's call)* | **Every list**, with D6. `GetTask` and `ResolveTask` keep the probes | At a page of 200 the window was at least as fast as the probes in every measured shape: with 200 projects, both on candidate 1 alone, 140 / 74 ms against 741 / 372. A page of 1 at 5,000 tasks took 36.6 / 16.7 ms in all, against 136.9 s / 671 ms today (the check). How much of that is the window was not separated; section 10 gives the condition that would bring back the probes for small pages. Without D6 the window breaks the short-id rule (W1), so D8 depends on D6 |
| D9 | JIT off for every request transaction, or only for filters | *(writer's call)* | **Every transaction**: `firstStatement` gains `set_config('jit', 'off', true)`. The filter keeps its own `SET LOCAL jit = off` | JIT helped in no measured cell beyond run-to-run noise of a few ms. Some analyzed lists of 1,000 got faster without it (73 → 43 ms; 130 → 95 ms). Under candidates 1 and 2, analyzed plans past `jit_above_cost` spent 33–72 ms of 85–245 ms compiling, and the statement timeout does not interrupt the compiler. If Neon has no JIT, the setting does nothing. The check confirmed a transaction-local `jit` is safe behind the pooler |
| D10 | Does production's statistics state call for a one-off `ANALYZE`? | **Awaiting the owner** | **Recommend: check now, and if `gray.labels`, `projects`, `project_members` or `users` has never been analyzed, run `ANALYZE` on those tables once, by hand** | Today, production lists are in the slow state of section 1 whenever `labels` has no statistics. An `ANALYZE` changes no data and is portable. After this change, plans depend much less on statistics, so it is a stopgap, never a scheduled task (section 8) |
| D11 | One migration or several | *(writer's call)* | One, `0011_membership_array.up.sql`, which first locks its seven tables, all at once or none, asking with `NOWAIT` every 50 ms for up to 30 seconds (revised after the review of the build) | The server checks for the newest version only, so three files give no useful midpoint. One file is one transaction, so a failure leaves nothing half done, and `migrate.Up` then records the previous version again, so the next run starts over. The lock comes first because the migration could otherwise deadlock with a live request (problem 12); it never queues, so it cannot deadlock in that step |
| D12 | The filter's column weights once the fence is in | *(writer's call, revised after the check, and again after the review of the build: problems 16 to 18)* | Charge each distinct column its weight once a filter, and every reference and every copy `plainColumnWeight`; set each weight to the most its first reference added in `TestColumnsMatchTheView`'s databases (empty, and three seeded shapes in both statistics states), plus a quarter: `labels` 115, `is_overdue` 75, `is_ready` 37, `due_date` 20, `project` 8, `is_recurring` 4, every other column 3 | Behind the fence a column's first reference brings its expression once, and each later reference or copy is one reference to the fence's output, at most 2 nodes (measured). Charging the weight to every reference, as Task 4 first did, refused filters `main` accepts. Counted so, each expanded node counts at most 4 times, and no accepted filter counts more than 8,273, a fifth of `maxPlanNodes`: the plan budget no longer refuses anything (section 5.5). The densest filter of the old model, `is_overdue` named 164 times under a BETWEEN, counts 1,423 (20,015 under Task 4's weights, 19,687 under `main`'s; the first draft estimated 24,100) |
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

0. **Lock first, never queueing** (D11; revised after the review of the
   build). `SET LOCAL lock_timeout = '5s'` and `SET LOCAL statement_timeout
   = '60s'`, then a `DO` block that asks for `gray.projects,
   gray.project_members, gray.tasks, gray.task_events, gray.labels,
   gray.task_labels, gray.comments` in one `LOCK TABLE ... IN ACCESS
   EXCLUSIVE MODE NOWAIT`. When a request holds any of them the attempt
   fails at once with 55P03; the block's exception handler, which runs
   after the attempt's subtransaction has rolled back and so released every
   table the attempt had taken, sleeps 50 ms and tries again. After 30
   seconds of attempts it raises 55P03 itself ("gave up locking the tables
   after 30 seconds: could not obtain lock on relation ..."), at most one
   sleep and one attempt past the deadline (30.02 to 30.04 s measured).

   So the step never waits in a lock queue: it cannot be part of a
   deadlock, and no request ever queues behind a lock it is waiting for.
   Between attempts it holds none of the seven, so requests run as usual
   while it retries. The cost is that traffic which always holds one of the
   tables, with no gap of 50 ms, would make every attempt fail; one user's
   requests leave such gaps. A request that reads any of the tables holds
   `gray.project_members` too, which the membership function reads, so
   against live traffic an attempt usually fails on the second table.
   `ACCESS EXCLUSIVE` is the mode `ALTER POLICY` and `DROP INDEX` take, so
   no later step asks for more on these tables. The statement timeout sits
   above the deadline so that the migrating connection's own, shorter one
   cannot end the attempts early, and the lock timeout bounds any wait a
   later step makes; both end with the transaction.

   *The first version* queued for the seven in one plain `LOCK` with a
   5-second lock timeout. The review of Task 1 reproduced two failures: a
   55P03 lock timeout behind a `gray_app` transaction that held
   `gray.comments`, and a 40P01 deadlock with an ordinary request that read
   `gray.tasks` and then `gray.projects` (the `LOCK` held `gray.projects`
   and waited for `gray.tasks`). golang-migrate records a version as dirty,
   in a transaction of its own, before it runs the file, and clears the
   mark only after. So either failure left `public.schema_migrations` at
   11, dirty, although the file had rolled back whole: the Job's retry then
   failed with "Dirty database version 11", and a pod that restarted failed
   the safety check's `migration:` rule, until a person repaired it.

   **Recovery.** If the migration still fails on a lock (this step giving
   up, or, once step 6 is in, a deadlock over `api.tasks`), the file has
   rolled back whole, being one transaction, and `migrate.Up` records
   version 10 again, not dirty, and returns the error. The Job's attempt
   fails; its retry (`backoffLimit: 1` in
   `k8s/{staging,prod}/migrate-job.yaml`), or ArgoCD's sync retry after it,
   runs 0011 from the start. Meanwhile the database is exactly 10's, so
   the running pod, built for 10, keeps serving and can restart. `Up` does
   this only for an error from running the file itself, with SQLSTATE 55P03
   or 40P01, while the record is that file's version and dirty, and only
   when the file is one transaction: two statements or more, which
   Postgres runs as one implicit transaction, none of which ends the
   transaction or commits as it goes (`oneTransaction`; revised after the
   final review, problem 22). `TestMigrationsAreOneTransaction` holds every
   migration after 0011 to that. Any other failure keeps golang-migrate's
   dirty mark, for a person to repair (README, "When a migration fails").

   The tests: `TestMembershipMigrationWaitsOutARequest` (a request holds
   `gray.comments` for a second; another reading the other six meanwhile
   is not held up, which it would be had a failed attempt kept them; then
   11, not dirty); `TestMembershipMigrationAndARequestBothComplete` (the
   review's interleaving, with a control in which a queued `LOCK`
   deadlocks); `TestMembershipMigrationGivesUpAndIsRetried` (the lock never
   released, on a connection with a 2-second statement timeout: 55P03 after
   30 s; recorded 10, not dirty; `member_project_ids` and the new index
   absent, `is_project_member`, the old index and the 17 old policies
   present; then the retry completes); and `TestUpUndoesOnlyALockFailure`
   (synthetic migrations: 55P03 and 40P01 undone, the first migration's
   leaving no version, a division by zero left dirty).

   `api.tasks` cannot be in the `LOCK`: the migrating role neither owns it
   nor holds a privilege that allows `LOCK` ("permission denied for view
   tasks"). A filter statement that holds `api.tasks` and waits for one of
   the seven can therefore still deadlock with step 6. Postgres detects it
   after `deadlock_timeout` (1 s) and ends one of the two: if the filter,
   its request fails; if the migration, the recovery above runs it again.
   `SET LOCAL` and the `DO` block work in golang-migrate's implicit
   transaction (tested).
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

7. **A task's labels by key** *(added after the review of the build,
   problem 19)*. `gray.tasks_computed` is replaced, by the same procedure
   in schema `gray`, so that its `labels` and `label_ids` sub-selects look
   each live link's label up in a `LATERAL` sub-query ending in `OFFSET 0`,
   rather than joining the links to `gray.labels`: by the label's id once
   `gray.labels` has statistics, and before that through the caller's
   labels, the membership array the index condition and the id a filter
   (corrected after the final review, problem 25). The
   columns, their order and every row are unchanged; `security_barrier` is
   restated. The view cannot be locked in step 0 either, so it shares step
   6's deadlock window and recovery. In the same change, the store's
   `removeTaskLabelsSQL` looks labels up the same way, and `unlinkLabelSQL`
   names a deleted label's links by task (`task_id = ANY` of the label's
   project's tasks), since every index on `task_labels` but the primary key
   now leads with `task_id` (problem 20).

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
and leaves out the columns the filter does not name; each later reference,
and each copy BETWEEN, IN or CASE makes, is one reference to the
sub-query's output.

*Revised after the review of the build (problems 16 to 18).* As built:

- `planSize` (`api/internal/filter/filter.go`) counts each node at its plan
  weight, each reference to a column at `plainColumnWeight` (3), and then,
  once for each column the filter names, the rest of that column's weight.
  It also counts what Postgres adds that the parse tree lacks: 3 nodes for
  each WHEN of a simple CASE and 1 for a missing ELSE, 2 for a date keyword
  (its cast), and 32 for any filter (the gating Result a condition that
  names no column puts above the fence, which repeats the fence's outputs).
- `columnWeights` (`allowlist.go`) are each the most a column's first
  reference measured in `TestColumnsMatchTheView`'s databases, plus a
  quarter: `labels` 115 (measured 72 to 92 with step 7), `is_overdue` 75
  (58 to 60), `is_ready` 37 (23 to 29), `due_date` 20 (16), `project` 8 (2
  to 6), `is_recurring` 4 (1 to 3), every other column 3 (at most 2).
- `TestColumnsMatchTheView` (`api/internal/store/weights_db_test.go`)
  measures `nodes(c IS NULL) - nodes(id IS NULL)` in an empty database and
  in three seeded shapes (Task 6's few projects, a caller with 20 labels a
  task, and the review's few labels beside a larger user), each in both
  statistics states; each weight is at least every measurement and at most
  half again the largest. In the same databases it checks that a second
  reference adds at most 2 nodes, and so does each copy a BETWEEN, NOT
  BETWEEN, IN or simple CASE makes; that the model never counts fewer
  nodes than Postgres plans, over 366 filters (worst ratio of plan to
  model 0.961); and, as a control, that without `OFFSET 0` a second
  reference adds 81, 60, 25 and 18 nodes (`labels`, `is_overdue`,
  `is_ready`, `due_date`).
- `maxPlanNodes` stays at 40,000, and binds nothing: each node of the
  expanded tree counts at most 4 times, so no filter within
  `maxExpandedNodes` counts more than 8,273 (8,000 + 241 for the columns'
  weights + 32). It stays as the stated bound, checked where it is cheap,
  which would bind again if `maxExpandedNodes` rose past about 9,900, the
  weights grew, or the fence went. `FuzzParse` and
  `TestPlanNodesAreBoundedByTheEvaluatedSize` hold every count to 4 times
  the evaluated size plus 273.
- Nothing `main` accepts is refused: 36,347 filters (near-limit families,
  nested and mixed INs, BETWEEN and CASE around hundreds of references, the
  `filtertest` tables of both trees, 6,835 generated) through both
  `Parse`s. 1,374 that `main` refused on the plan budget alone are now
  accepted; on a 5,000-task caller beside 5,000 the largest and most
  varied 29 planned 71 to 264 nodes beyond the plan of `true`, in 0.3 to
  3.5 ms, and ran in 3.6 to 29 ms (one CPU, JIT off, as `gray_filter`);
  those with integer items against a boolean do not plan (42883).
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
  ids and server constants. *Since checked* (problems 19, 20 and 23):
  `TestEveryStatementReadsOnlyTheCallersRows` replays every statement of 40
  kinds of request, the writes included, which call every function of the
  store that sends one (`TestEveryRequestCallsEveryStoreFunction`), in 40
  small databases in each statistics state, and checks the plans Postgres
  reports for the statements that functions, triggers and foreign keys run
  inside them too; `TestSignInReadsOnlyByKey` does the same for sign-in.
  Every scan of a table of `gray` must be bounded by an equality on its
  index's leading column. Three walks were found and closed: the labels'
  merge join, the label unlink, and `gray.member_project_ids()`'s skip
  scan (problem 23). Its time is not measured, and a walk that shows in
  few databases can pass a run (problem 19).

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
| Failing before this change | `TestEnvironmentConfig` (`internal/deploytest`) failed on the unmodified branch; not this change's to fix, and fixed on `main` since (#23) |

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

*Since the final review*, `docs/deploy-runbook.md` holds this rollout as
commands: "A migration that changes policies", the checklist for any such
migration, and "Migration 11: membership as an array", its values and
checks (problem 25). Where the two differ, the runbook is the later.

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
   changes. Its first step waits up to 30 seconds for a moment when no
   request holds its seven tables (5.1, step 0). If it gives up, or loses a
   deadlock over `api.tasks` to a filter, nothing of 0011 is applied,
   `migrate.Up` records version 10 again, not dirty, and the Job's attempt
   fails. Its retry runs 0011 again from the start; if that fails too,
   ArgoCD's sync retries with backoff, and the old pod keeps serving, and
   can restart, meanwhile. Any other failure leaves version 11 recorded as
   dirty, which README's "When a migration fails" repairs by hand. After a
   failed Job, `SELECT version, dirty FROM public.schema_migrations` tells
   the two apart: 10, false after a lock failure; 11, true otherwise. For
   the seconds between the Job and the new pod, the old pod serves against
   0011. That works: no Go code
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
    - A migration that changes policies on several tables locks them all
      first, all at once or none and never queueing: a `DO` block that asks
      for them with `NOWAIT` every 50 ms for up to 30 seconds, as 0011
      does.
  - A new standing rule: a migration file holds no transaction control
    (`TestMigrationsAreOneTransaction`), since `migrate.Up` relies on each
    file being one transaction when it undoes the dirty mark of a migration
    that failed on a lock (55P03, 40P01).
- **README.md.** "When a migration fails" says that the runner undoes a
  lock failure itself (done with the review fixes of Task 1).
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
  5.4 requires that measurement before D6 is accepted. *Since measured:*
  12.1 for the writes, and 12.2 for a caller who owns most of the table,
  where it costs roll-forward's read, and so every list and get, about
  2 ms at 60,000 tasks on one CPU. A statement with no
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
- **The plan budget refuses nothing** (D12, revised). The model charges a
  column's expression once a filter, so every accepted filter counts under
  a fifth of `maxPlanNodes`; the bound now rests on `maxExpandedNodes` and
  on the fence computing a column once a row, which only
  `TestColumnsMatchTheView`'s second-reference check, and its control
  without `OFFSET 0`, hold. No filter `main` accepts is refused (problem
  16).
- **The migration can still lose a deadlock to a live filter,** since the
  view cannot be locked first (problem 12). It is then rolled back whole,
  `migrate.Up` records version 10 again, not dirty, and the Job's retry
  runs it over (5.1, step 0). Traffic that always held one of its seven
  tables would make step 0 give up every time, after 30 seconds each.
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
  transaction as the non-superuser owner (tested). *Corrected after the
  review of the build:* the retry covered nothing. golang-migrate leaves a
  migration that failed recorded as dirty, and the retry refused to run;
  and the queued `LOCK` could still deadlock with a request. Step 0 now
  never queues, and `migrate.Up` undoes the dirty mark of a lock failure
  (5.1, step 0).
- *W5*: I agree. A policy's quals sit at the lowest security level, so
  Postgres may always use them in an index condition. Leakproofness only
  decides whether a higher-level qual, such as the filter's, may run before
  them.
- *W2, W4, W6 and the rest*: I did not re-measure them. W2 and the test
  failures match what the first draft predicted for the two store tests,
  and the check's test outputs show both failures as predicted.

## 12. Measured while building

### 12.1 D6 on the writes, sign-in, roll-forward and the safety check (section 5.4)

Measured with `TestMeasureSequentialScansOff` (`api/internal/ops/measure_seqscan_test.go`, build tag `measure`) at commit `f3b5df6` (`143d3d0` before the branch was rebased, section 13), migration 0011 without its fence and `firstStatement` as on `main`: postgres:18-alpine limited to one CPU, `GOMAXPROCS=1`, each operation 15 times with each setting, alternating, the setting given as a session parameter. Median milliseconds through `ops`, or through the statements `internal/auth` and the safety check send.

The host was a Mac (Apple silicon) running Docker in OrbStack, client and
database on the same machine. Beyond the plan's columns, the tables give
the ratio of the medians, the spread of the 15 calls with each setting
(interquartile range, then the extremes), and how many of the statements
the operation sends had a different plan under the two settings. That last
column comes from one recorded call per operation whose statements were
replayed with `EXPLAIN (ANALYZE, FORMAT JSON)` under each setting, each in
a transaction rolled back, on the state the recorded call left: a plan is
compared node by node (type, relation, index, join). A statement that
collides when replayed (an insert of a name already taken) was explained
without `ANALYZE`; one in "create a label" and one in "create a task with
two labels". `EXPLAIN` shows no plan for a statement run inside a function
or a trigger (`gray.ensure_user`, `gray.create_project`, the label
triggers, the foreign keys' cascades), so those count in the times only.

Run 1, with nothing else running on the host (the whole test took 8 s):

**Unanalyzed**

| Operation | On (ms) | Off (ms) | Off/on | On p25–p75 (min–max) | Off p25–p75 (min–max) | Plans changed | Verdict |
|---|---|---|---|---|---|---|---|
| create a task | 1.66 | 1.60 | 0.96 | 1.60–1.71 (1.57–1.79) | 1.55–1.64 (1.50–1.74) | 0 of 3 | pass |
| create a task with two labels | 2.10 | 2.08 | 0.99 | 2.07–2.19 (2.01–2.44) | 2.03–2.28 (1.98–2.48) | 0 of 5 | pass |
| edit a task | 2.70 | 2.74 | 1.01 | 2.61–2.82 (2.58–3.00) | 2.60–2.83 (2.56–2.91) | 0 of 4 | pass |
| complete a task | 3.25 | 3.24 | 1.00 | 3.19–3.29 (3.03–3.39) | 3.07–3.34 (3.01–3.44) | 0 of 6 | pass |
| reopen a task | 3.46 | 3.48 | 1.01 | 3.35–3.58 (3.12–3.72) | 3.40–3.52 (3.31–3.62) | 0 of 6 | pass |
| skip a task | 3.57 | 3.50 | 0.98 | 3.33–3.62 (3.24–3.63) | 3.14–3.59 (3.01–3.65) | 0 of 6 | pass |
| delete a task | 1.64 | 1.59 | 0.97 | 1.61–1.73 (1.48–2.20) | 1.51–1.63 (1.44–1.67) | 0 of 2 | pass |
| move a task | 3.48 | 3.23 | 0.93 | 3.39–3.55 (3.23–3.84) | 3.18–3.26 (3.00–3.53) | 0 of 6 | pass |
| move a task with labels, a comment and an event | 3.62 | 3.57 | 0.99 | 3.58–3.68 (3.40–3.72) | 3.51–3.63 (3.32–3.69) | 0 of 6 | pass |
| set a task's labels | 3.67 | 3.65 | 1.00 | 3.61–3.71 (3.51–3.79) | 3.62–3.77 (3.50–3.90) | 0 of 6 | pass |
| create a label | 0.58 | 0.58 | 1.00 | 0.57–0.59 (0.56–0.64) | 0.57–0.59 (0.55–0.68) | 0 of 1 | pass |
| delete a label on 20 tasks | 1.33 | 1.32 | 0.99 | 1.30–1.42 (1.26–1.56) | 1.28–1.34 (1.27–1.41) | 0 of 2 | pass |
| create a project | 0.85 | 0.87 | 1.02 | 0.80–0.87 (0.71–0.93) | 0.78–0.88 (0.71–0.92) | 0 of 2 | pass |
| delete a project | 0.75 | 0.75 | 1.00 | 0.74–0.77 (0.69–0.81) | 0.73–0.76 (0.71–0.80) | 0 of 2 | pass |
| add a comment | 1.88 | 1.90 | 1.01 | 1.85–1.93 (1.82–2.09) | 1.88–1.94 (1.82–1.97) | 0 of 2 | pass |
| sign in, a returning user | 0.89 | 0.89 | 1.01 | 0.83–0.95 (0.59–1.11) | 0.81–0.95 (0.60–1.01) | 0 of 2 | pass |
| sign in, a new user | 7.63 | 7.71 | 1.01 | 7.60–7.91 (7.56–7.98) | 7.57–7.77 (7.51–7.95) | 0 of 2 | pass |
| roll forward, 200 to move | 7.79 | 7.82 | 1.00 | 7.28–9.23 (6.87–10.35) | 7.28–8.98 (6.74–9.95) | 1 of 3 | pass |
| roll forward, none to move | 1.21 | 1.25 | 1.04 | 1.17–1.28 (1.14–1.32) | 1.19–1.29 (1.16–1.39) | 0 of 2 | pass |
| the start-up safety check | 4.23 | 4.18 | 0.99 | 4.14–4.30 (3.85–4.57) | 4.13–4.24 (3.96–4.49) | 9 of 10 | pass |

**Analyzed**

| Operation | On (ms) | Off (ms) | Off/on | On p25–p75 (min–max) | Off p25–p75 (min–max) | Plans changed | Verdict |
|---|---|---|---|---|---|---|---|
| create a task | 1.98 | 1.86 | 0.94 | 1.95–2.04 (1.85–2.56) | 1.79–1.90 (1.72–2.42) | 3 of 3 | pass |
| create a task with two labels | 2.59 | 2.38 | 0.92 | 2.35–2.65 (2.29–2.78) | 2.15–2.46 (2.06–2.63) | 4 of 5 | pass |
| edit a task | 3.12 | 2.90 | 0.93 | 3.09–3.13 (3.04–3.31) | 2.87–2.93 (2.81–3.07) | 4 of 4 | pass |
| complete a task | 3.59 | 3.35 | 0.93 | 3.55–3.65 (3.44–3.71) | 3.31–3.39 (3.14–3.64) | 6 of 6 | pass |
| reopen a task | 3.47 | 3.15 | 0.91 | 3.41–3.59 (3.33–4.12) | 3.09–3.42 (3.01–3.75) | 6 of 6 | pass |
| skip a task | 3.55 | 3.50 | 0.99 | 3.52–3.66 (3.42–3.89) | 3.42–3.59 (3.25–3.87) | 6 of 6 | pass |
| delete a task | 1.58 | 1.64 | 1.04 | 1.56–1.62 (1.47–1.65) | 1.61–1.66 (1.57–1.67) | 2 of 2 | pass |
| move a task | 3.63 | 3.63 | 1.00 | 3.58–3.69 (3.53–4.35) | 3.58–3.68 (3.46–3.78) | 6 of 6 | pass |
| move a task with labels, a comment and an event | 3.80 | 3.75 | 0.99 | 3.46–3.87 (3.41–4.08) | 3.50–3.81 (3.37–3.83) | 6 of 6 | pass |
| set a task's labels | 3.73 | 3.52 | 0.94 | 3.59–3.84 (3.56–4.05) | 3.41–3.72 (3.28–3.80) | 3 of 6 | pass |
| create a label | 0.52 | 0.59 | 1.14 | 0.48–0.59 (0.45–0.82) | 0.58–0.64 (0.54–0.66) | 1 of 1 | pass |
| delete a label on 20 tasks | 1.45 | 1.31 | 0.91 | 1.42–1.49 (1.40–1.52) | 1.29–1.34 (1.28–1.42) | 2 of 2 | pass |
| create a project | 0.80 | 0.86 | 1.08 | 0.74–0.81 (0.71–0.86) | 0.81–0.90 (0.76–0.93) | 1 of 2 | pass |
| delete a project | 0.84 | 0.86 | 1.02 | 0.83–0.86 (0.81–0.91) | 0.85–0.88 (0.83–0.93) | 2 of 2 | pass |
| add a comment | 2.23 | 2.03 | 0.91 | 2.20–2.26 (2.11–2.28) | 1.98–2.06 (1.97–2.14) | 2 of 2 | pass |
| sign in, a returning user | 1.08 | 1.06 | 0.98 | 1.04–1.12 (0.77–1.21) | 1.04–1.09 (0.74–1.21) | 1 of 2 | pass |
| sign in, a new user | 7.99 | 7.97 | 1.00 | 7.89–8.05 (7.71–8.19) | 7.90–8.08 (7.74–8.17) | 1 of 2 | pass |
| roll forward, 200 to move | 7.74 | 7.79 | 1.01 | 7.47–8.32 (7.09–10.26) | 7.63–8.15 (7.23–9.34) | 2 of 3 | pass |
| roll forward, none to move | 1.06 | 1.03 | 0.97 | 1.05–1.07 (1.03–1.11) | 1.01–1.05 (0.94–1.09) | 2 of 2 | pass |
| the start-up safety check | 3.99 | 3.85 | 0.96 | 3.93–4.07 (3.86–4.33) | 3.81–3.95 (3.77–4.08) | 9 of 10 | pass |

**Disabled nodes with sequential scans off**, the same in both states and
in every run:

- the start-up safety check: Seq Scan on schema_migrations: `SELECT version, dirty FROM public.schema_migrations`

**What the plans show.** The plan-change counts were the same in every run.

- *Unanalyzed.* 18 of the 20 operations send exactly the same plans under
  both settings: every table is read through an index by key (`users_pkey`,
  `projects_pkey`, `project_members_project_id_user_id_key`, `tasks_pkey`,
  `tasks_project_id_id_idx` for the short ids, the live index on
  `task_labels`, `labels_project_id_name_live_key`,
  `task_events_task_id_project_id_idx`). For them the two columns are the
  same plans timed twice, so their ratios, 0.93 to 1.04, are this
  machine's noise, not the setting's cost. The two that change: roll-forward
  with tasks to move, whose update reads `task_events` by a Seq Scan with
  the setting on and through `task_events_task_id_project_id_idx` with it
  off; and the safety check, whose catalog queries scan `pg_authid`,
  `pg_class`, `pg_namespace`, `pg_database`, `pg_shdepend`, `pg_policy`,
  `pg_depend`, `pg_proc` and `pg_attribute` with it on and use their
  indexes with it off.
- *Analyzed.* With the setting on, Postgres scans the small tables it now
  knows are small: `users`, `projects`, `project_members`, `labels`,
  `task_events` (complete, reopen, skip) and `task_labels` (delete a
  label). With it off it reads each through its key's index. That is every
  changed plan outside the safety check. With it off the operation was as
  fast or faster, except "create a label" (+0.07 ms), "delete a task" and
  "create a project" (+0.06 ms each), roll-forward with tasks to move
  (+0.05 ms) and "delete a project" (+0.02 ms), each less than the
  0.25 ms by which identical plans differed above ("move a task",
  unanalyzed).
- *`gray.tasks`.* No operation read it by a sequential scan under either
  setting in either state, and every operation read the same rows of it
  under both settings. Rows read (returned, plus removed by a filter, over
  every loop), run 1, unanalyzed / analyzed: create a task 72 / 73; with
  two labels 72 / 73; edit 91 / 97; complete 103 / 101; reopen 104 / 102;
  skip 95 / 111; delete 51 / 53; move 93 / 81; move with labels 95 / 99;
  set labels 98 / 82; add a comment 46 / 49; roll forward with 200 to move
  5,064 / 5,716; with none 2,448 / 2,758; the label, project, sign-in and
  safety-check operations 0. The task operations' rows are the short ids'
  probes, two for each of the caller's 36 memberships (5 projects and 31 to
  delete), which vary a little between runs with the random ids.
  Roll-forward's read reaches the caller's tasks through
  `tasks_project_id_id_idx` under both settings, and so does its update,
  which joins its 200 moves to all of the caller's tasks (2,632 rows read
  in run 1, unanalyzed) rather than looking each up by id; that is 0011's
  plan, not D6's, and the same under both settings.

**Repeat runs.** Four more runs of the same test, each on a fresh
container and database. Runs 2 and 3 were made while another session's
three `go test ./...` suites ran on the same host (about 36 other Postgres
containers, load average 6 to 12), against the plan's condition that
nothing else runs. Their medians were 1.5 to 28 times run 1's, and run 3
failed one cell: "create a project", unanalyzed, 4.11 ms on against
7.31 ms off, an operation whose plans are identical under both settings.
By the plan's rule a cell fails D6 only if it fails twice, so run 4, on a
quiet host again (no other container, load under 3), is the rerun; run 5
followed it under the same conditions. Off/on, the ratio of the medians,
in each run (2 and 3 under load):

| Operation | Unanalyzed: 1 | 2 | 3 | 4 | 5 | Analyzed: 1 | 2 | 3 | 4 | 5 |
|---|---|---|---|---|---|---|---|---|---|---|
| create a task | 0.96 | 1.07 | 0.95 | 1.00 | 1.01 | 0.94 | 0.82 | 0.94 | 0.93 | 0.94 |
| create a task with two labels | 0.99 | 0.87 | 1.04 | 0.99 | 1.01 | 0.92 | 1.15 | 0.99 | 0.94 | 1.01 |
| edit a task | 1.01 | 0.97 | 1.10 | 1.01 | 0.99 | 0.93 | 1.03 | 0.86 | 0.93 | 0.93 |
| complete a task | 1.00 | 0.81 | 1.04 | 1.00 | 1.04 | 0.93 | 0.97 | 0.80 | 0.94 | 0.93 |
| reopen a task | 1.01 | 0.93 | 1.11 | 1.00 | 0.98 | 0.91 | 1.09 | 1.03 | 0.93 | 0.93 |
| skip a task | 0.98 | 1.15 | 0.90 | 1.00 | 1.00 | 0.99 | 1.16 | 1.14 | 0.97 | 0.94 |
| delete a task | 0.97 | 0.97 | 1.03 | 1.00 | 1.02 | 1.04 | 0.98 | 0.92 | 1.00 | 0.94 |
| move a task | 0.93 | 1.19 | 0.83 | 0.99 | 1.03 | 1.00 | 1.05 | 0.98 | 0.95 | 0.92 |
| move a task with labels, a comment and an event | 0.99 | 0.94 | 0.94 | 1.02 | 1.00 | 0.99 | 1.02 | 0.92 | 0.92 | 0.91 |
| set a task's labels | 1.00 | 0.86 | 1.03 | 1.01 | 1.00 | 0.94 | 1.07 | 0.92 | 0.92 | 0.91 |
| create a label | 1.00 | 1.11 | 0.78 | 0.99 | 1.00 | 1.14 | 1.30 | 0.98 | 0.95 | 0.96 |
| delete a label on 20 tasks | 0.99 | 0.95 | 0.81 | 1.00 | 1.01 | 0.91 | 0.91 | 1.00 | 0.83 | 0.80 |
| create a project | 1.02 | 1.52 | 1.78 FAIL | 1.00 | 1.01 | 1.08 | 1.12 | 1.38 | 1.00 | 1.00 |
| delete a project | 1.00 | 1.04 | 0.87 | 1.17 | 0.99 | 1.02 | 0.90 | 0.71 | 0.91 | 0.94 |
| add a comment | 1.01 | 0.93 | 1.13 | 1.03 | 0.99 | 0.91 | 0.93 | 1.06 | 0.88 | 0.91 |
| sign in, a returning user | 1.01 | 1.08 | 0.95 | 1.04 | 0.97 | 0.98 | 1.05 | 0.97 | 0.92 | 1.01 |
| sign in, a new user | 1.01 | 0.93 | 0.88 | 1.00 | 1.02 | 1.00 | 0.84 | 1.00 | 0.99 | 1.01 |
| roll forward, 200 to move | 1.00 | 0.89 | 1.25 | 0.96 | 0.98 | 1.01 | 1.12 | 1.02 | 1.00 | 1.06 |
| roll forward, none to move | 1.04 | 0.84 | 1.07 | 1.00 | 1.00 | 0.97 | 0.86 | 1.12 | 0.81 | 1.07 |
| the start-up safety check | 0.99 | 1.10 | 1.01 | 0.97 | 0.96 | 0.96 | 1.16 | 0.92 | 0.89 | 1.07 |

In the three quiet runs, plans identical under both settings gave off/on
from 0.93 to 1.17, at most 0.14 ms apart; that is the noise floor. Where
the plans changed (every analyzed operation, and roll-forward with tasks
to move and the safety check unanalyzed), off/on ran from 0.80 to 1.14,
at most 0.48 ms slower (roll-forward with 200 to move, analyzed, run 5:
8.35 against 8.83 ms). Under load, identical plans gave 0.78 to 1.78, a
noise larger than the criterion's 25%: a run made beside other test
binaries cannot decide D6 either way. The plan-change counts and the
disabled nodes were the same in all five runs.

**What this measurement cannot show.**

- *A scan of `gray.tasks` that the setting forbids.* In this fixture
  Postgres never chose one, with the setting on, for any of the 20
  operations, so nothing here measures what turning it off costs where the
  planner would rather scan `gray.tasks`: a caller who owns most of the
  table, as the owner does in production today. Roll-forward's read did
  not scan either, in either state: the fixture's caller has 36
  memberships and about 2,700 tasks beside the other user's 14,000 in one
  project, not W3's caller of one task, so the read it measures used the
  index under both settings. W3's shape is measured only by section 11's
  reproduction (1 row against 53,001). The comparison on `gray.tasks` is
  therefore of identical plans.
- *The plans inside functions and triggers*, as above.
- *Small differences.* Every operation takes 0.5 to 10 ms end to end,
  several round trips between the test and the container included, and
  the plan changes measured here moved one by at most half a millisecond
  either way. The criterion's 1 ms allowance is as large as many of these
  operations whole, so the test catches a gross regression, not a fine
  one.
- *Neon, and concurrency.* As section 9 says of the other measurements.

**Changes to the plan's harness.** `withSeqScan` writes the space in
`-c enable_seqscan=...` as `%20`: `url.Values.Encode` writes it as `+`,
which pgx passes to Postgres unchanged, and every connection failed
(`unrecognized configuration parameter "+enable_seqscan"`). The
ratio, spread and plan-change columns, the replay with `EXPLAIN (ANALYZE)`
and the second log (plans, and rows read from `gray.tasks`) were added to
read the times against the plans. Nothing else changed: the fixture, the
runs, the alternation and the criterion are the plan's.

D6 passes the plan's criterion (off at most 25% plus 1 ms above on, in both states), in run 1 and in run 4, the rerun on a quiet host. The one cell that failed, in run 3 under another session's load ("create a project", unanalyzed: 4.11 ms on, 7.31 ms off; run 4: 0.69 and 0.69), failed once, and its plans are the same under both settings.

### 12.2 D6 for a caller who owns most of the table

**Why.** Section 12.1 compared identical plans of `gray.tasks`: in its
fixture Postgres never chose a sequential scan of the table under either
setting. The risk of the setting is the opposite shape to the one it was
made for: a caller who owns most of `gray.tasks`, for whom a sequential
scan is the right plan. That is production today: one user, soon thousands
of tasks, nobody else.

**How.** `TestMeasureDominantCaller`
(`api/internal/ops/measure_dominant_test.go`, build tag `measure`), at
commit `780fb04` (`7634094` before the rebase): migration 0011 steps 0 to 5, `firstStatement` as on
`main`, Tasks 3 to 5 not built.

- *The shape.* One user owns 95% of `gray.tasks`: 2,000, 20,000 or 60,000
  tasks, deleted ones included, in three projects (a half, a third and a
  sixth), each project with 15 labels. Five other users have 105, 1,050 or
  3,155 tasks between them. Every user's tasks are 60% completed, 8%
  overdue, 10% repeating, 12% due later, 7% undated and 3% not ready yet,
  with priorities 1 to 4 in turn; a third carry one or two labels, and 3%
  are deleted. 200 more of the caller's are overdue `bump_next` tasks, for
  roll-forward. The default filter matched about 850, 7,280 and 21,600 of
  the caller's tasks; `api.tasks` showed about 1,950, 19,400 and 58,200, so
  at 60,000 `true` is the 50,001-id fetch (too many), and the list "after
  `true`" was given 50,000 ids.
- *The method.* As 12.1: `postgres:18-alpine` held to one CPU,
  `GOMAXPROCS=1`, each operation 15 times with each setting, alternating,
  the setting given as a session parameter; one recorded call's statements
  replayed with `EXPLAIN (ANALYZE)` under each setting for the plans and
  the rows read from `gray.tasks` (returned plus filtered, over every
  loop). Two differences. Both pools run with JIT off, as every request
  transaction will once Task 3 is in (D9), so that a plan crossing
  `jit_above_cost` under one setting only is not taken for the scan's cost
  (`pg_jit_available()` is true in this image). And "analyzed" here is
  `VACUUM (ANALYZE)`, so that autovacuum, which the seeding would wake, has
  nothing to do during the timings; it also sets the visibility map, as in a
  database autovacuum looks after. "Unanalyzed" is 12.1's: autovacuum off,
  no statistics, no vacuum. One database per size and state; each size in
  its own test binary and container.
- *The code.* Through `ops`: roll-forward, a get, and the list (the roll,
  the default filter and today's list statement). Today's list statement
  alone (`store.ListTasks`), and appendix B run directly, given the default
  filter's ids or every id `true` returns up to 50,000; appendix B's window
  alone, for one page of 200. Four filters as `store.TaskIDsMatching` runs
  them, against today's `api.tasks` and again behind the fence, which the
  harness adds with appendix A's step 6 as Task 4 will. Then 12.1's writes
  (its two rolls are the ones above). Last, an option the design does not
  include: a partial index of roll-forward's candidates.
- *The host.* The Mac of 12.1 (10 cores, OrbStack). Three runs of every
  size, one after another, with no other test binary running: load average
  1.5 to 3.1 throughout, and no container but each run's own.

**Results.** Medians in milliseconds, run 1, with the analyzed
difference in each of the three runs. Unanalyzed, the plans of
`gray.tasks` were the same under both settings in every read at every size
and in every run, and the differences were noise (−4.3 to +5.6 ms on lists
of 140 to 1,250 ms, within 1%), so only run 1 is shown. The last column
names the scans of `gray.tasks` that the setting changes; a list
statement's "same" can still change its plan elsewhere (below). Between
runs, the only plan that varied was which of two indexes led by `id`
(`tasks_pkey`, `tasks_id_project_id_key`) served `id = ANY (...)`; the
choice between a sequential scan and an index was the same in all three.

**2,000 tasks.**

| Operation | Unanalyzed, on / off | Analyzed, on / off | Analyzed, off − on, runs 1, 2, 3 | Analyzed, rows of `gray.tasks` read, on / off | Analyzed, scans of `gray.tasks` that change, on → off |
|---|---|---|---|---|---|
| roll forward, 200 to move | 7.2 / 7.1 | 6.2 / 6.8 | +0.6, +0.3, +0.8 | 4,410 / 4,200 | seq scan ×2 → bitmap (project_id, id) ×2 |
| roll forward, none to move | 0.9 / 1.0 | 0.7 / 0.8 | +0.0, +0.0, +0.1 | 2,105 / 2,000 | seq scan → bitmap (project_id, id) |
| list through `ops`, default filter, page 200 | 24.7 / 24.4 | 25.4 / 21.0 | −4.3, −5.7, −4.0 | 6,255 / 6,045 | seq scan ×2 → bitmap (project_id, id) ×2 |
| list through `ops`, default filter, page 1,000 | 59.2 / 59.9 | 61.3 / 57.4 | −3.9, −4.3, −4.1 | 10,167 / 9,957 | seq scan ×2 → bitmap (project_id, id) ×2 |
| get a task through `ops` | 2.7 / 2.5 | 2.5 / 2.6 | +0.1, +0.1, +0.1 | 2,120 / 2,015 | seq scan → bitmap (project_id, id) |
| list statement today, default filter's ids, page 200 | 18.9 / 19.4 | 21.1 / 17.3 | −3.8, −3.5, −3.6 | 2,045 / 2,045 | same |
| list statement today, default filter's ids, page 1,000 | 55.1 / 54.9 | 56.6 / 52.9 | −3.7, −3.5, −2.9 | 5,957 / 5,957 | same |
| list statement, appendix B, default filter's ids, page 200 | 10.6 / 9.3 | 9.2 / 8.3 | −0.9, −0.7, −1.3 | 3,051 / 3,051 | same |
| list statement, appendix B, default filter's ids, page 1,000 | 39.1 / 38.8 | 41.6 / 36.0 | −5.6, −4.1, −2.9 | 3,702 / 3,702 | same |
| short-id window (appendix B's), a page of 200 | 1.8 / 1.8 | 1.8 / 1.8 | +0.0, −0.1, +0.0 | 2,000 / 2,000 | same |
| list statement today after `true`, page 200 | 27.1 / 27.0 | 30.2 / 21.7 | −8.5, −8.8, −9.2 | 3,147 / 3,147 | same |
| list statement, appendix B, after `true`, page 200 | 11.0 / 11.0 | 10.4 / 9.6 | −0.8, −0.4, −1.0 | 4,153 / 4,153 | same |
| filter `true` | 3.6 / 3.8 | 2.4 / 2.4 | −0.0, +0.0, −0.1 | 2,105 / 2,000 | seq scan → bitmap (project_id, id) |
| filter `priority <= 2` (about half) | 2.5 / 2.8 | 1.9 / 2.0 | +0.0, −0.0, +0.1 | 2,105 / 2,000 | seq scan → bitmap (project_id, id) |
| filter `id = '<a task>'` | 1.7 / 1.8 | 1.7 / 1.7 | +0.0, −0.2, +0.1 | 1 / 1 | same |
| filter `'l03' = ANY(labels)` | 6.5 / 6.3 | 8.3 / 4.5 | −3.8, −4.0, −3.8 | 2,000 / 2,000 | same |
| filter `true`, fenced | 3.9 / 4.0 | 2.4 / 2.4 | +0.0, +0.1, +0.2 | 2,105 / 2,000 | seq scan → bitmap (project_id, id) |
| filter `priority <= 2`, fenced | 3.6 / 3.7 | 2.2 / 2.2 | +0.0, +0.0, +0.0 | 2,105 / 2,000 | seq scan → bitmap (project_id, id) |
| filter `id = '<a task>'`, fenced | 3.5 / 3.5 | 2.1 / 2.1 | +0.0, +0.0, +0.0 | 2,105 / 2,000 | seq scan → bitmap (project_id, id) |
| filter `'l03' = ANY(labels)`, fenced | 8.0 / 8.1 | 8.9 / 4.8 | −4.2, −4.1, −4.0 | 2,105 / 2,000 | seq scan → index scan (project_id, id) |

**20,000 tasks.**

| Operation | Unanalyzed, on / off | Analyzed, on / off | Analyzed, off − on, runs 1, 2, 3 | Analyzed, rows of `gray.tasks` read, on / off | Analyzed, scans of `gray.tasks` that change, on → off |
|---|---|---|---|---|---|
| roll forward, 200 to move | 11.2 / 11.1 | 7.9 / 9.6 | +1.7, −0.2, +0.9 | 42,300 / 20,400 | seq scan ×2 → bitmap (project_id, id), index scan `tasks_pkey` |
| roll forward, none to move | 2.2 / 2.2 | 1.6 / 2.1 | +0.6, +0.5, +0.3 | 21,050 / 20,000 | seq scan → bitmap (project_id, id) |
| list through `ops`, default filter, page 200 | 142.3 / 142.2 | 125.4 / 116.5 | −8.9, −10.4, −9.1 | 50,582 / 48,482 | seq scan ×2 → bitmap (project_id, id) ×2 |
| list through `ops`, default filter, page 1,000 | 436.5 / 432.2 | 410.0 / 399.4 | −10.6, −9.5, −5.9 | 55,382 / 53,282 | seq scan ×2 → bitmap (project_id, id) ×2 |
| get a task through `ops` | 5.3 / 5.4 | 4.7 / 5.2 | +0.5, +0.5, +0.5 | 21,065 / 20,015 | seq scan → bitmap (project_id, id) |
| list statement today, default filter's ids, page 200 | 129.9 / 128.5 | 115.2 / 106.8 | −8.4, −7.9, −9.3 | 8,482 / 8,482 | same |
| list statement today, default filter's ids, page 1,000 | 419.9 / 421.2 | 398.5 / 390.4 | −8.1, −7.9, −9.8 | 13,282 / 13,282 | same |
| list statement, appendix B, default filter's ids, page 200 | 37.5 / 37.4 | 31.4 / 30.4 | −1.0, +0.1, −0.5 | 27,482 / 27,482 | same |
| list statement, appendix B, default filter's ids, page 1,000 | 96.7 / 97.3 | 88.1 / 87.8 | −0.3, −1.1, −1.1 | 28,282 / 28,282 | same |
| short-id window (appendix B's), a page of 200 | 7.6 / 7.7 | 7.8 / 8.0 | +0.2, +0.2, +0.0 | 20,000 / 20,000 | same |
| list statement today after `true`, page 200 | 207.1 / 207.7 | 178.3 / 155.2 | −23.1, −22.3, −21.1 | 22,250 / 20,637 | seq scan → bitmap on an index led by `id` |
| list statement, appendix B, after `true`, page 200 | 62.2 / 61.6 | 44.1 / 44.9 | +0.9, +1.4, +1.6 | 41,250 / 39,637 | seq scan → bitmap on an index led by `id` |
| filter `true` | 20.9 / 21.0 | 8.0 / 8.2 | +0.2, +0.1, +0.5 | 21,050 / 20,000 | seq scan → bitmap (project_id, id) |
| filter `priority <= 2` (about half) | 11.6 / 11.6 | 5.5 / 5.1 | −0.4, +0.1, +0.8 | 21,050 / 20,000 | seq scan → bitmap (project_id, id) |
| filter `id = '<a task>'` | 1.0 / 1.0 | 1.5 / 1.7 | +0.2, +0.2, −0.2 | 1 / 1 | same |
| filter `'l03' = ANY(labels)` | 46.5 / 47.1 | 39.6 / 28.4 | −11.2, −11.0, −11.3 | 20,000 / 20,000 | same |
| filter `true`, fenced | 21.7 / 21.8 | 8.1 / 7.5 | −0.5, −0.6, +0.7 | 21,050 / 20,000 | seq scan → bitmap (project_id, id) |
| filter `priority <= 2`, fenced | 20.3 / 20.6 | 6.3 / 6.5 | +0.1, +0.2, +0.6 | 21,050 / 20,000 | seq scan → bitmap (project_id, id) |
| filter `id = '<a task>'`, fenced | 18.4 / 18.5 | 4.8 / 5.0 | +0.3, +0.4, −0.0 | 21,050 / 20,000 | seq scan → bitmap (project_id, id) |
| filter `'l03' = ANY(labels)`, fenced | 63.4 / 64.5 | 45.4 / 31.2 | −14.2, −12.1, −12.8 | 21,050 / 20,000 | seq scan → index scan (project_id, id) |

**60,000 tasks.**

| Operation | Unanalyzed, on / off | Analyzed, on / off | Analyzed, off − on, runs 1, 2, 3 | Analyzed, rows of `gray.tasks` read, on / off | Analyzed, scans of `gray.tasks` that change, on → off |
|---|---|---|---|---|---|
| roll forward, 200 to move | 20.2 / 20.4 | 11.2 / 14.7 | +3.5, +3.2, +3.2 | 63,555 / 60,400 | seq scan → bitmap (project_id, id) |
| roll forward, none to move | 6.5 / 6.5 | 3.6 / 5.5 | **+1.8, +1.8, +2.0** | 63,155 / 60,000 | seq scan → bitmap (project_id, id) |
| list through `ops`, default filter, page 200 | 417.6 / 421.3 | 350.9 / 324.8 | −26.1, −24.8, −25.6 | 149,131 / 142,821 | seq scan ×2 → bitmap (project_id, id) ×2 |
| list through `ops`, default filter, page 1,000 | 1,243.3 / 1,244.2 | 1,133.3 / 1,104.7 | −28.6, −27.3, −19.5 | 153,931 / 147,621 | seq scan ×2 → bitmap (project_id, id) ×2 |
| get a task through `ops` | 12.4 / 12.5 | 9.5 / 11.2 | +1.7, +1.8, +2.0 | 63,170 / 60,015 | seq scan → bitmap (project_id, id) |
| list statement today, default filter's ids, page 200 | 382.8 / 384.2 | 331.3 / 302.1 | −29.2, −28.4, −24.0 | 22,821 / 22,821 | same |
| list statement today, default filter's ids, page 1,000 | 1,201.5 / 1,198.0 | 1,125.5 / 1,097.7 | −27.8, −34.6, −24.4 | 27,621 / 27,621 | same |
| list statement, appendix B, default filter's ids, page 200 | 107.2 / 107.3 | 83.7 / 82.7 | −0.9, +0.3, −0.5 | 81,821 / 81,821 | same |
| list statement, appendix B, default filter's ids, page 1,000 | 218.1 / 214.9 | 191.1 / 189.3 | −1.8, +0.1, −2.0 | 82,621 / 82,621 | same |
| short-id window (appendix B's), a page of 200 | 22.3 / 22.0 | 21.3 / 21.5 | +0.2, −0.0, +0.3 | 60,000 / 60,000 | same |
| list statement today after `true`, page 200 | 579.1 / 581.8 | 468.8 / 411.5 | −57.4, −56.8, −60.5 | 64,355 / 51,200 | seq scan → bitmap (project_id, id) |
| list statement, appendix B, after `true`, page 200 | 156.6 / 157.5 | 110.1 / 112.8 | +2.7, +0.4, +2.4 | 123,355 / 110,200 | seq scan → bitmap (project_id, id) |
| filter `true` (the 50,001-id fetch) | 53.3 / 53.7 | 17.3 / 18.5 | +1.2, +1.4, +1.3 | 50,028 / 50,026 | seq scan → bitmap (project_id, id) |
| filter `priority <= 2` (about half) | 35.0 / 35.4 | 10.8 / 13.4 | +2.6, +1.4, +2.4 | 63,155 / 60,000 | seq scan → bitmap (project_id, id) |
| filter `id = '<a task>'` | 1.0 / 1.0 | 1.2 / 1.0 | −0.2, +0.2, +0.0 | 1 / 1 | same |
| filter `'l03' = ANY(labels)` | 164.2 / 167.2 | 126.0 / 90.2 | −35.8, −36.4, −36.2 | 59,999 / 59,999 | same |
| filter `true` (the 50,001-id fetch), fenced | 55.8 / 56.5 | 18.3 / 19.8 | +1.5, +1.4, +1.8 | 50,028 / 50,026 | seq scan → bitmap (project_id, id) |
| filter `priority <= 2`, fenced | 60.2 / 60.5 | 16.6 / 18.8 | +2.1, +1.4, +1.5 | 63,155 / 60,000 | seq scan → bitmap (project_id, id) |
| filter `id = '<a task>'`, fenced | 53.3 / 53.6 | 12.2 / 13.4 | +1.1, +0.7, +1.2 | 63,155 / 60,000 | seq scan → bitmap (project_id, id) |
| filter `'l03' = ANY(labels)`, fenced | 213.9 / 215.7 | 135.7 / 102.0 | −33.8, −34.7, −37.4 | 63,155 / 60,000 | seq scan → index scan (project_id, id) |

**The writes** of 12.1, at every size, in both states and all three runs:
off/on 0.76 to 1.31, off − on between −0.63 and +0.38 ms. No write reads
the caller's tasks whole, and their scans of `gray.tasks` were the same
under both settings.

**What the plans show.**

- *Unanalyzed*, the setting changes no plan of `gray.tasks`: without
  statistics Postgres does not know the caller owns most of the table, and
  reaches it through `tasks_project_id_id_idx` either way. Every
  difference is noise.
- *Analyzed*, with the setting on, the statements that read all of the
  caller's tasks (roll-forward's read, the `true` and half filters, every
  filter behind the fence, and from 20,000 the lists given every id) scan
  the whole table, the other users' 5% included: 63,155 rows at 60,000
  against the caller's 60,000. With it off, each reads the caller's rows alone through a bitmap
  scan of `(project_id, id)`. That costs a little, in proportion to the
  caller's tasks: about 0.5 ms at 20,000 and 1.2 to 2.6 ms at 60,000, some
  30 µs per 1,000 of them at one CPU.
- The setting also makes some statements faster, by more than it costs
  anywhere. With it on, the label sub-plans of `gray.tasks_computed` scan
  `gray.labels` (a small table, 70 to 100 rows here) once for every task
  whose labels they build; with it off, they look each label up by
  `labels_pkey`. So the labels filter is 25% to 47% faster with it off
  (−34 to −37 ms at 60,000), and today's list statement 2% to 29% (−20 to
  −60 ms at 60,000). Appendix B builds labels for its page alone and moves
  by −5.6 to +2.7 ms.

**The criterion** (off at most 25% plus 1 ms above on). One cell fails it,
once: roll-forward with nothing to move, 60,000 tasks, analyzed, run 3,
5.57 ms off against 3.60 on, where the bound is 5.50. Runs 1 and 2 pass by
0.08 and 0.11 ms (5.45 against 3.62; 5.38 against 3.59). Its spreads are
tight (run 1: on 3.51–3.69, off 5.37–5.66 between the quartiles), so the
cost, +1.8 to +2.0 ms, ×1.50 to ×1.55, is real, not noise. Every other
cell, in every run, is within the bound; the nearest are the same roll
with 200 to move (+3.2 to +3.5 ms, ×1.29 to ×1.31, bound 14.96 against
14.66) and the get, which rolls first (+1.7 to +2.0 ms, ×1.18 to ×1.22).
By the plan's rule, a cell fails D6 only if it fails twice, so this one
passes; but it is on the line, and it grows with the caller's tasks.

**The timeouts.** Nothing approaches them. The slowest filter, the labels
filter behind the fence, unanalyzed, at 60,000, took 202 to 216 ms (one
call 222 ms) of its 2 seconds. The slowest statement was today's list statement with a page
of 1,000 at 60,000 tasks, 1.10 to 1.25 s under both settings (one call
1.38 s), of its 9 seconds; Task 5 replaces it, and appendix B took 0.19 to
0.22 s for the same page. The setting moves none of these by more than
3%.

**Conclusion for the owner.**

- *2,000 tasks*: the setting costs nothing measurable: no operation more
  than 0.8 ms slower; today's lists 3 to 9 ms faster and the labels filter
  4 ms.
- *20,000 tasks*: roll-forward's read 0.3 to 0.6 ms slower, and so every
  list and get; a roll with 200 to move −0.2 to +1.7 ms between runs;
  appendix B after `true` +0.9 to +1.6 ms; a filter that reads all the
  caller's tasks at most +0.8 ms. Today's lists are 6 to 23 ms faster and
  the labels filter 11 to 14 ms.
- *60,000 tasks*: roll-forward's read is 1.8 to 2.0 ms slower, and every
  list and get pays it; a roll with 200 to move 3.2 to 3.5 ms; a filter
  that reads all the caller's tasks, which behind the fence is every
  filter, 0.7 to 2.6 ms; appendix B after `true` 0.4 to 2.7 ms. Today's
  lists are 20 to 60 ms faster and the labels filter 34 to 37 ms.
- Nothing is slower by more than 25% plus 1 ms except roll-forward with
  nothing to move at 60,000, once in three runs and by 0.07 ms; nothing
  comes near the 2-second filter timeout or the 9-second statement
  timeout.
- What the cost buys, in this shape: with the setting on, each of those
  statements reads the other users' rows too (3,155 of them at 60,000),
  which is what D6 exists to stop.

**Options, if the roll-forward cost matters.** Nothing here is fixed; these
are measured options only.

1. *Accept it.* About 2 ms a list or get at 60,000 tasks on one CPU; the
   same setting saves more than that on every list today.
2. *A partial index of roll-forward's candidates*, `ON gray.tasks
   (project_id, due_date) WHERE deleted_at IS NULL AND completed_at IS NULL
   AND overdue_mode = 'bump_next' AND rrule IS NOT NULL`. Measured last in
   run 3, on the same databases (the harness creates it as
   `measure_roll_candidates`): roll-forward with nothing to move took 0.67
   to 0.91 ms under either setting, at every size and in both states, and
   read no row of `gray.tasks` (60,000 tasks, on / off: 0.74 / 0.70
   analyzed and 0.78 / 0.81 unanalyzed, against 3.6 / 5.5 and 6.5 / 6.5
   without it); the get at 60,000 took 7.8 / 7.1 analyzed and 7.2 / 7.2
   unanalyzed, against 9.5 / 11.2 and 12.4 / 12.5. It is faster than today's
   sequential scan, keeps the read off other users' rows, and makes the
   setting cost nothing here. The roll with 200 to move kept most of its
   time (60,000, analyzed: 11.3 / 12.5 ms), because the update that moves
   them, `store.RollForward`, still reads all of the caller's tasks
   unanalyzed (60,678 rows) and its 200 targets analyzed (600 rows); that
   is migration 0011's plan for the update, the same under both settings
   (12.1 saw it too). The index would be a new migration (0012). It holds
   only open, live, repeating `bump_next` tasks, but its columns and its
   predicate's make every update of `due_date`, `completed_at`,
   `deleted_at`, `rrule` or `overdue_mode` a non-HOT update; the writes
   were not measured with it.
3. *The setting only where other users' rows are at stake* does not
   separate here: every statement that scans the table reads them. Leaving
   roll-forward's read out of the setting would bring back W3 (section
   11), its read of every user's tasks in a shape with few projects.

**What cannot be trusted.**

- *One CPU on this Mac, not Neon.* Section 1 saw the 0.25-CPU container
  run about five to seven times slower than one CPU (13 against 93 ms;
  1,731 against 8,807 ms). By that ratio, which was not measured here, the
  roll-forward cost would be about 9 to 14 ms a list or get at 60,000, and
  today's list with a page of 1,000 would take about 5.5 to 8.7 s, near the
  statement timeout, under either setting; appendix B's would take about
  1 to 1.5 s. Neon's
  storage latency is not imitated at all.
- *The statistics state of production is unknown* (D10). Unanalyzed, the
  setting changed nothing here; the costs and gains above are the analyzed
  state's, after a `VACUUM`, which also sets the visibility map; 12.1's
  "analyzed" ran `ANALYZE` only. At 60,000 rows `ANALYZE` samples, so
  another analysis could plan differently; three databases per size gave
  the same choice of scan each time.
- *The data are invented.* The mix, the label counts and the 95% share
  are guesses at a real account. A caller with more labels per task would
  gain more from the setting on label sub-plans; a share nearer 100% would
  make the sequential scan cheaper still against the bitmap.
- *Not the built code.* The list is today's or appendix B run directly;
  the fence was added by the harness; JIT was off in both pools, as it
  will be. Tasks 3 to 5 may change what a list sends.
- *One connection, no concurrency*, and medians of 15 calls. Each run is
  a fresh database with new ids, and an operation's median differed
  between runs by up to 18% (most within 5%). What the tables compare is
  on against off within a run, and its sign and size held across the
  three runs, except roll-forward with 200 to move at 20,000, analyzed
  (+1.7, −0.2, +0.9 ms).

### 12.3 D8: a page of 1 (section 10)

**How.** `TestMeasureListShortIDs` (`api/internal/store/measure_list_test.go`,
build tag `measure`), on `394a1c6` (`1d086d0` before the rebase) with Task 5's list: `listTasksSQL` as
Task 5 commits it (appendix B's statement, its page chosen by `listPage`)
against `listTasksProbesSQL`, the same page with `shortID`'s probes in
place of the window. A page of 1, default order, every live id given, for
one user with 10,000 tasks over 20 projects; `postgres:18-alpine` held to
one CPU, `GOMAXPROCS=1`; 15 calls of each, alternating, each timed as
`EXPLAIN (ANALYZE)`'s planning plus execution time; one database per
statistics state. The Mac of 12.1 (OrbStack), three runs one after
another, no container but each run's own, load average 2.8 to 3.2.

**Results.** Run 1, as logged:

    a page of 1, 10,000 tasks in 20 projects, unanalyzed: window 35.7 ms, probes 31.9 ms
    a page of 1, 10,000 tasks in 20 projects, analyzed: window 11.7 ms, probes 7.7 ms

Medians in milliseconds, with the window's cost beyond the probes:

| Run | Unanalyzed: window / probes | Window − probes | Analyzed: window / probes | Window − probes |
|---|---|---|---|---|
| 1 | 35.7 / 31.9 | +3.8 | 11.7 / 7.7 | +4.0 |
| 2 | 36.5 / 33.2 | +3.3 | 11.7 / 7.7 | +4.0 |
| 3 | 36.1 / 32.7 | +3.4 | 11.5 / 7.7 | +3.8 |

The spreads were tight: between the quartiles, at most 1.3 ms for the
window and 1.6 ms for the probes, unanalyzed, and 0.3 ms for either,
analyzed. Both columns include choosing the page, which reads all 10,000
of the user's tasks from `gray.tasks_computed` to sort them; that is most
of each time, and its cost without statistics is most of the gap between
the states. The difference is the window's pass over the user's 10,000
tasks against 40 probes (two for each of 20 projects), with
`EXPLAIN (ANALYZE)`'s per-node timing in both.

**Decision.** The window is within 20 ms of the probes, by 16 ms or more
in every run and state; no fallback. Every list finds its short ids by
the window (D8 as written); `GetTask` and `ResolveTask` keep the probes.

**Also measured while building it.** The window reaches `gray.tasks`
through `tasks_project_id_id_idx` only because sequential scans are off.
With them back on and statistics gathered, a caller with one project and
24 tasks (4 deleted) beside one user with 14,000 tasks in a single
project had the list scan the table: 14,104 rows of `gray.tasks` read
(counter units: table and indexes, a row read through an index counted
twice) for a page of 200, against 128 with the setting, and 14,066
against 90 for a page of 1. Without statistics it used the index either
way. A caller with two projects did not tempt the scan with the setting
off or on, beside 14,000 or 29,000 tasks, analyzed or not. So the shape
that shows W1 at this size is the one-project caller;
`TestListReadsOnlyTheCallersTasks` is built on it, with a control that
asserts the scan without the setting.

## 13. Changes during the build

- **The owner's decisions.** D2 and D6 were approved on 2026-12-03, D6
  after section 12.1's and 12.2's measurements; D10 remains the owner's,
  by hand, at rollout.
- **The fence's alias.** The fenced sub-query is aliased `fence`, not `c`,
  so that plans and tests name it (`"Alias": "fence"` in `EXPLAIN (FORMAT
  JSON)`).
- **0011 in stages.** Steps 0 to 5 came first (step 0 rewritten after the
  review of Task 1), step 6 with the column weights, and step 7 in the fix
  round, all on the branch before anything was pushed; the file is
  appendix A with the alias above and step 7 in full.
- **First-reference weights** (Task 4), **and the model that charges them
  once** (the fix round after Task 6). Task 4 set each weight to its first
  reference in an empty database and charged it to every reference and
  copy, which refused six shapes `main` accepts. The fix round charges
  each distinct column once a filter and every reference and copy
  `plainColumnWeight`, counts what Postgres adds that the parse tree lacks,
  and measures the weights in seeded databases in both statistics states,
  plus a quarter (problems 16 to 18; D12; 5.5). The densest filter of the
  old model counts 1,423; none `main` accepts is refused.
- **Labels and label links read by key** (the fix round, problems 19 and
  20). Migration 0011 gained step 7, which replaces `gray.tasks_computed`
  to look each link's label up by key; `removeTaskLabelsSQL` and
  `unlinkLabelSQL` changed with it; `TestEveryStatementReadsOnlyTheCallersRows`
  holds every statement of 27 kinds of request to scans bounded by their
  index's leading column, and the small shape of
  `TestRequestsReadOnlyTheCallersRows` has the other user's labels, links,
  comments and events again.
- **A third shape, and more tables counted.** Beside 7.2(a)'s few and many
  projects, `TestRequestsReadOnlyTheCallersRows` builds a small table (two
  users with little, as in a new database), where every request scanned
  `gray.tasks` without the setting, a get and a resolve too. It counts the
  rows read of `gray.projects`, `gray.comments` and `gray.task_events` as
  well as 7.2(a)'s three, applies the leading-column check to every
  request's plan, and runs each filter a second time with the
  transaction's setting turned back on, so that the savepoint's setting
  alone holds it.
- **The controls, per shape.** In the few-projects shape (a two-project
  caller) the control asserts that roll-forward's read and every filter
  scan without the setting; the list does not scan there, with the setting
  or without. Its scan (W1) needs a one-project caller, so the list's
  control is `TestListReadsOnlyTheCallersTasks`'s, built on that shape
  (12.3). In the small table every request scans without it.
- **Rows read in counter units.** The counters count a row read through an
  index twice, so 7.2(a)'s bound is 12 times the caller's rows of a table
  in counter units (6 reads a row), and `gray.labels`' bound is per task
  the labels are built for.
- **One database per shape and state, shared.** 7.2(a), (b), (c) and the
  control are subtests of `TestRequestsReadOnlyTheCallersRows` ("reads
  only the caller's rows", "the fence holds under a scan", "the policy
  function runs once a statement", "the control scans"), which builds each
  shape once per statistics state; all four only read.
- **`track_functions` left out of 7.2(c).** `testdb` does not expose the
  superuser that could set it; the InitPlan assertions stand alone.
- **Step 0 never queues, and a lock failure is not left dirty** (the
  review of Task 1). Step 0 is a `DO` block retrying `LOCK ... NOWAIT`
  every 50 ms for up to 30 seconds, not one queued `LOCK` with a lock
  timeout, which deadlocked with an ordinary request and, failing, left
  version 11 dirty, so that no retry could run. `migrate.Up` records the
  previous version again, not dirty, after a migration fails with 55P03
  or 40P01, and every migration file must be one transaction (5.1, step
  0).
- **D6 measured twice.** Beside section 5.4's writes (12.1), D6 was
  measured for a caller who owns most of `gray.tasks` (12.2), the shape
  the setting could hurt: about 2 ms a list or get at 60,000 tasks on one
  CPU, while today's lists got faster. The partial index of roll-forward's
  candidates measured there is an option, not built.
- **D8: no fallback.** A page of 1 at 10,000 tasks in 20 projects cost the
  window 3.3 to 4.0 ms beyond the probes (12.3), within the 20 ms section
  10 allowed, so every list finds its short ids by the window, and
  `GetTask` and `ResolveTask` keep the probes. `listTasksProbesSQL` exists
  only in the measurement.
- **Plan tests through `db.WithUser`.** Every test that checks a plan or
  the rows read runs its statements through `internal/db`'s `WithUser`, so
  under the first statement's settings, except `planReader`, which reads
  plans from a connection's notices and says why that changes no plan.
- **Rebased before the final verification** onto `main` at `14dfdd1`, which
  brought the command-line client (#22) and two test fixes (#23), among
  them `TestEnvironmentConfig`'s, so that no test is known to fail. The
  commits named in section 12 are given as rebased, with their earlier
  ids beside them.
- **Tests the design did not list:** `TestPoliciesTestMembershipByArray`,
  `TestMembershipMigrationLocksItsTablesFirst`,
  `TestMembershipMigrationWaitsOutARequest`,
  `TestMembershipMigrationAndARequestBothComplete`,
  `TestMembershipMigrationGivesUpAndIsRetried`,
  `TestUpUndoesOnlyALockFailure`, `TestMigrationsAreOneTransaction`,
  `TestMemberProjectIDs`, `TestAPITasksIsFenced`,
  `TestSetUpFilterTurnsSequentialScansOff`,
  `TestTransactionsTurnOffJITAndSequentialScans`,
  `TestListReadsOnlyTheCallersTasks`,
  `TestEveryStatementReadsOnlyTheCallersRows`, `testdb`'s `Unanalyzed`,
  `RequireNoStatistics`, `Analyze`, `LimitCPU` and `AtVersion`, and
  `migrate.UpTo`.

## Appendix A. Migration 0011

The report's `R_0011_membership_initplan.sql`, without its psql line, with
the index named as D4 says, with step 0 added (revised after the review of
the build), with step 7 summarised at its end (added after the review of
the build, problem 19), with the function's `ORDER BY` dropped (after
the final review, problem 23), and with its comments shortened. The
builder writes the file's header comment.

```sql
-- 0. Every table whose policy changes, all locked at once or none, never
-- queueing: NOWAIT, again every 50 ms, giving up after 30 s. A failed
-- attempt's subtransaction rolls back, releasing what it took. The
-- statement timeout sits above the deadline. api.tasks cannot be locked
-- here: gray_views owns it.
SET LOCAL lock_timeout = '5s';
SET LOCAL statement_timeout = '60s';
DO $$
DECLARE
    deadline timestamptz := clock_timestamp() + interval '30 seconds';
BEGIN
    LOOP
        BEGIN
            LOCK TABLE gray.projects, gray.project_members, gray.tasks, gray.task_events,
                       gray.labels, gray.task_labels, gray.comments
                IN ACCESS EXCLUSIVE MODE NOWAIT;
            RETURN;
        EXCEPTION WHEN lock_not_available THEN
            IF clock_timestamp() >= deadline THEN
                RAISE lock_not_available USING
                    MESSAGE = 'gave up locking the tables after 30 seconds: ' || SQLERRM;
            END IF;
            PERFORM pg_sleep(0.05);
        END;
    END LOOP;
END
$$;

-- 1-2. Membership as one array, evaluated once per statement, in no
-- order: it is only compared with = ANY, and an ORDER BY made Postgres skip
-- scan the (project_id, user_id) key (problem 23).
CREATE FUNCTION gray.member_project_ids() RETURNS uuid[]
LANGUAGE sql STABLE SECURITY DEFINER
SET search_path = gray, pg_temp
AS $$
    SELECT coalesce(array_agg(pm.project_id), '{}')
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

-- 7. A task's labels, one link at a time (added after the review of the
-- build): gray.tasks_computed as 0006 left it, but for its two label
-- sub-selects, which became:
--     ARRAY(
--         SELECT l.name
--         FROM gray.task_labels tl
--         CROSS JOIN LATERAL (
--             SELECT l.id, l.name FROM gray.labels l
--             WHERE l.id = tl.label_id AND l.deleted_at IS NULL
--             OFFSET 0
--         ) l
--         WHERE tl.task_id = t.id
--           AND tl.deleted_at IS NULL
--         ORDER BY l.name, l.id
--     ) AS labels,
-- and the same selecting l.id AS label_ids; replaced as gray_views, between
-- GRANT CREATE ON SCHEMA gray TO gray_views and its REVOKE.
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
