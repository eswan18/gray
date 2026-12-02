package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/db"
	"github.com/eswan18/gray/api/internal/testdb"
)

// hexOf is a task id as its 32 lower-case hex digits.
func hexOf(id uuid.UUID) string { return strings.ReplaceAll(id.String(), "-", "") }

// seenTask is a task the caller can see, as the reference takes it.
type seenTask struct {
	id    uuid.UUID
	hex   string
	live  bool // in gray.tasks_computed: not deleted, in a live project
	title string
}

// referenceShortID is the definition, computed the plain way: the shortest
// prefix of the task's hex, at least 4 digits, that no other task in seen
// starts with.
func referenceShortID(hex string, seen []seenTask) string {
	for n := 4; n < 32; n++ {
		shared := false
		for _, s := range seen {
			if s.hex != hex && strings.HasPrefix(s.hex, hex[:n]) {
				shared = true
				break
			}
		}
		if !shared {
			return hex[:n]
		}
	}
	return hex
}

// resolved is what ResolveTask answered, in a form to compare.
type resolved struct {
	id         uuid.UUID
	err        string // "", "not found", "deleted" or "ambiguous"
	matches    int
	candidates []TaskMatch
}

func resolvedOf(id uuid.UUID, err error) resolved {
	var amb *AmbiguousTaskError
	switch {
	case err == nil:
		return resolved{id: id}
	case errors.Is(err, ErrNotFound):
		return resolved{err: "not found"}
	case errors.Is(err, ErrTaskDeleted):
		return resolved{err: "deleted"}
	case errors.As(err, &amb):
		return resolved{err: "ambiguous", matches: amb.Matches, candidates: amb.Candidates}
	}
	return resolved{err: "unexpected: " + err.Error()}
}

// referenceResolve is ResolveTask's definition over seen, the plain way.
func referenceResolve(prefix string, seen []seenTask) resolved {
	var matches []seenTask
	for _, s := range seen {
		if strings.HasPrefix(s.hex, prefix) {
			matches = append(matches, s)
		}
	}
	slices.SortFunc(matches, func(a, b seenTask) int { return strings.Compare(a.hex, b.hex) })
	switch {
	case len(matches) == 0:
		return resolved{err: "not found"}
	case len(matches) == 1 && matches[0].live:
		return resolved{id: matches[0].id}
	case len(matches) == 1:
		return resolved{err: "deleted"}
	}
	r := resolved{err: "ambiguous", matches: len(matches)}
	for _, m := range matches[:min(len(matches), 10)] {
		c := TaskMatch{ShortID: referenceShortID(m.hex, seen)}
		if m.live {
			title := m.title
			c.Title = &title
		}
		r.candidates = append(r.candidates, c)
	}
	return r
}

// idMaker makes task ids for one set: random, or a sibling of an id made
// before that shares its first n hex digits and differs in the next, for
// n anywhere from 1 to 31, so that short ids of every length and
// neighbours that differ only in the last digit all occur.
type idMaker struct {
	rng  *rand.Rand
	made []string
	used map[string]bool
}

const hexDigits = "0123456789abcdef"

func (m *idMaker) next() uuid.UUID {
	for {
		b := []byte{}
		for range 32 {
			b = append(b, hexDigits[m.rng.IntN(16)])
		}
		if len(m.made) > 0 && m.rng.IntN(2) == 0 {
			src := m.made[m.rng.IntN(len(m.made))]
			n := 1 + m.rng.IntN(31)
			if m.rng.IntN(3) == 0 {
				n = 24 + m.rng.IntN(8) // late digits, often
			}
			copy(b, src[:n])
			for b[n] == src[n] {
				b[n] = hexDigits[m.rng.IntN(16)]
			}
		}
		h := string(b)
		if m.used[h] {
			continue
		}
		m.used[h] = true
		m.made = append(m.made, h)
		return uuid.MustParse(h)
	}
}

// The short ids of GetTask and ListTasks, and ResolveTask's answers, are
// those of the plain definitions over the tasks each user can see, as
// row-level security shows them, over several hundred random sets of
// tasks: two users with a personal project each, sometimes a project they
// share, sometimes a project of one in which the other's membership is
// deleted, sometimes a deleted project; tasks deleted at random; and ids
// that share prefixes of every length, across users too. Every earlier
// set's tasks stay in the table as other users' tasks.
func TestShortIDsAndReferencesMatchTheDefinition(t *testing.T) {
	t.Parallel()
	tdb := testdb.Fresh(t)
	ctx := context.Background()
	pool, err := db.Open(ctx, tdb.AppURL)
	require.NoError(t, err)
	t.Cleanup(pool.Close)

	seed := uint64(time.Now().UnixNano())
	t.Logf("seed %d", seed)
	rng := rand.New(rand.NewPCG(seed, 2026))
	ids := &idMaker{rng: rng, used: map[string]bool{}}
	for set := range 300 {
		ids.made = nil
		checkTaskSet(t, ctx, tdb, pool, rng, ids, set)
		if t.Failed() {
			t.Fatalf("set %d of seed %d failed", set, seed)
		}
	}
}

func checkTaskSet(t *testing.T, ctx context.Context, tdb *testdb.DB, pool *db.Pool, rng *rand.Rand, ids *idMaker, set int) {
	t.Helper()
	a, b := tdb.NewUser(t, "UTC"), tdb.NewUser(t, "UTC")
	projects := []uuid.UUID{tdb.PersonalProject(t, a), tdb.PersonalProject(t, b)}
	owner := tdb.Owner
	newProject := func(members map[uuid.UUID]bool) uuid.UUID {
		var p uuid.UUID
		require.NoError(t, owner.QueryRow(ctx, `INSERT INTO gray.projects (name, created_by) VALUES ('p', $1) RETURNING id`, a).Scan(&p))
		for user, live := range members {
			_, err := owner.Exec(ctx, `INSERT INTO gray.project_members (project_id, user_id, role, deleted_at)
				VALUES ($1, $2, 'member', CASE WHEN $3::boolean THEN NULL ELSE now() END)`, p, user, live)
			require.NoError(t, err)
		}
		return p
	}
	if rng.IntN(3) > 0 {
		projects = append(projects, newProject(map[uuid.UUID]bool{a: true, b: true}))
	}
	if rng.IntN(4) == 0 {
		projects = append(projects, newProject(map[uuid.UUID]bool{a: true, b: false}))
	}

	n := 1 + rng.IntN(16)
	var taskIDs, taskProjects []uuid.UUID
	var titles []string
	var deleted []uuid.UUID
	for i := range n {
		id := ids.next()
		taskIDs = append(taskIDs, id)
		taskProjects = append(taskProjects, projects[rng.IntN(len(projects))])
		titles = append(titles, fmt.Sprintf("set %d task %d", set, i))
		if rng.IntN(5) == 0 {
			deleted = append(deleted, id)
		}
	}
	_, err := owner.Exec(ctx, `INSERT INTO gray.tasks (id, project_id, title, overdue_mode)
		SELECT i, p, t, 'stay' FROM unnest($1::uuid[], $2::uuid[], $3::text[]) AS u(i, p, t)`,
		taskIDs, taskProjects, titles)
	require.NoError(t, err)
	_, err = owner.Exec(ctx, `UPDATE gray.tasks SET deleted_at = now() WHERE id = ANY($1)`, deleted)
	require.NoError(t, err)
	if len(projects) > 2 && rng.IntN(5) == 0 {
		_, err = owner.Exec(ctx, `UPDATE gray.projects SET deleted_at = now() WHERE id = $1`, projects[2])
		require.NoError(t, err)
	}

	for _, user := range []uuid.UUID{a, b} {
		// What the user can see, as row-level security shows it.
		var seen []seenTask
		require.NoError(t, tdb.AsUser(t, user, func(tx pgx.Tx) error {
			rows, err := tx.Query(ctx, `SELECT t.id, t.title,
				EXISTS (SELECT 1 FROM gray.tasks_computed c WHERE c.id = t.id) FROM gray.tasks t`)
			if err != nil {
				return err
			}
			seen, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (seenTask, error) {
				var s seenTask
				err := row.Scan(&s.id, &s.title, &s.live)
				s.hex = hexOf(s.id)
				return s, err
			})
			return err
		}))
		var live []uuid.UUID
		for _, s := range seen {
			if s.live {
				live = append(live, s.id)
			}
		}

		// Prefixes to resolve: of each task the user can see, its short id,
		// one digit less, its whole id, and a prefix of random length; of
		// each task of this set, which the user may not see, its whole id
		// and its first 4 to 8 digits; and random digits.
		var prefixes []string
		for _, s := range seen {
			short := referenceShortID(s.hex, seen)
			prefixes = append(prefixes, short, s.hex, s.hex[:4+rng.IntN(29)])
			if len(short) > 4 {
				prefixes = append(prefixes, short[:len(short)-1])
			}
		}
		for _, id := range taskIDs {
			h := hexOf(id)
			prefixes = append(prefixes, h, h[:4+rng.IntN(5)])
		}
		prefixes = append(prefixes, ids.next().String()[:4])

		require.NoError(t, pool.WithUser(ctx, user, func(tx pgx.Tx) error {
			list, err := ListTasks(ctx, tx, live, nil, Page{Limit: 1000})
			require.NoError(t, err)
			require.Len(t, list, len(live))
			got := map[uuid.UUID]string{}
			for _, task := range list {
				got[task.ID] = task.ShortID
			}
			for _, s := range seen {
				if s.live {
					assert.Equal(t, referenceShortID(s.hex, seen), got[s.id], "list, set %d, task %s", set, s.hex)
				}
			}

			// A page of a list in another order, and a get, agree.
			page, err := ListTasks(ctx, tx, live, nil, Page{Limit: 2, Offset: 1, Sort: "title", Desc: true})
			require.NoError(t, err)
			for _, task := range page {
				assert.Equal(t, got[task.ID], task.ShortID, "page, set %d", set)
			}
			if len(live) > 0 {
				id := live[rng.IntN(len(live))]
				task, err := GetTask(ctx, tx, id)
				require.NoError(t, err)
				assert.Equal(t, got[id], task.ShortID, "get, set %d", set)
			}

			for _, p := range prefixes {
				want := referenceResolve(p, seen)
				assert.Equal(t, want, resolvedOf(ResolveTask(ctx, tx, p)), "resolve %s, set %d", p, set)
			}
			return nil
		}))
	}
}

// planNode is the part of EXPLAIN (ANALYZE, FORMAT JSON)'s plan this reads.
type planNode struct {
	NodeType       string     `json:"Node Type"`
	Relation       string     `json:"Relation Name"`
	Index          string     `json:"Index Name"`
	ActualRows     float64    `json:"Actual Rows"`
	ActualLoops    float64    `json:"Actual Loops"`
	RemovedFilter  float64    `json:"Rows Removed by Filter"`
	RemovedRecheck float64    `json:"Rows Removed by Index Recheck"`
	Plans          []planNode `json:"Plans"`
}

// tasksRead is what a plan read of gray.tasks: each scan's node type, and
// every row its scans examined, those they returned and those a filter
// (row-level security among them) dropped, over every loop.
func tasksRead(n planNode, scans *[]string) float64 {
	examined := 0.0
	switch {
	case n.Relation == "tasks":
		*scans = append(*scans, n.NodeType+" "+n.Index)
		examined += (n.ActualRows + n.RemovedFilter + n.RemovedRecheck) * n.ActualLoops
	case n.NodeType == "Bitmap Index Scan" && strings.HasPrefix(n.Index, "tasks_"):
		// Its Bitmap Heap Scan above counts the rows.
		*scans = append(*scans, n.NodeType+" "+n.Index)
	}
	for _, c := range n.Plans {
		examined += tasksRead(c, scans)
	}
	return examined
}

// explainAsUser runs EXPLAIN (ANALYZE, BUFFERS, FORMAT JSON) of sql with
// args as user, the way the server runs sql, and returns the plan's root.
func explainAsUser(t *testing.T, ctx context.Context, pool *db.Pool, user uuid.UUID, sql string, args ...any) (planNode, float64) {
	t.Helper()
	var out []struct {
		Plan          planNode `json:"Plan"`
		ExecutionTime float64  `json:"Execution Time"`
	}
	require.NoError(t, pool.WithUser(ctx, user, func(tx pgx.Tx) error {
		var raw string
		if err := tx.QueryRow(ctx, "EXPLAIN (ANALYZE, BUFFERS, FORMAT JSON) "+sql, args...).Scan(&raw); err != nil {
			return err
		}
		return json.Unmarshal([]byte(raw), &out)
	}))
	require.Len(t, out, 1)
	return out[0].Plan, out[0].ExecutionTime
}

// The short ids and references read only the caller's tasks, however many
// another user has. The other user's 20,000 tasks are where they cost a
// whole-table reading most: half of them share the first four digits of
// one of the caller's tasks, so a scan along the primary key, for a
// neighbour or for that prefix, would pass through thousands of them. They
// are all in one project of the 200 that user is a member of, a shape that
// made Postgres join gray.tasks_computed to a reference's matches by
// reading the whole table, until the lookup was made one per match. With
// statistics gathered, the get, the list and the resolve each read
// gray.tasks only through an index, never a sequential scan, and examine a
// few rows for each of the caller's tasks.
func TestShortIDsReadOnlyTheCallersTasks(t *testing.T) {
	t.Parallel()
	tdb := testdb.Fresh(t)
	ctx := context.Background()
	pool, err := db.Open(ctx, tdb.AppURL)
	require.NoError(t, err)
	t.Cleanup(pool.Close)

	a, b := tdb.NewUser(t, "UTC"), tdb.NewUser(t, "UTC")
	pa := tdb.PersonalProject(t, a)
	var second uuid.UUID
	require.NoError(t, tdb.AsUser(t, a, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT gray.create_project('second')`).Scan(&second)
	}))
	// The caller's 24 tasks in two projects, 4 of them deleted. Each id is
	// random but for its first four hex digits, which are g * 2730 (0aaa,
	// 1554, … fff0): spread over the whole range, and different for each
	// task, so that the four digits resolved below match the target alone
	// among the caller's tasks. With all 32 digits random, another of the
	// 24 shared the target's four now and then (about once in 2,800 runs),
	// and the reference was ambiguous.
	_, err = tdb.Owner.Exec(ctx, `INSERT INTO gray.tasks (id, project_id, title, overdue_mode, created_by)
		SELECT (lpad(to_hex(g * 2730), 4, '0') || substr(replace(gen_random_uuid()::text, '-', ''), 5))::uuid,
		       CASE WHEN g % 2 = 0 THEN $1 ELSE $2 END::uuid, 'a' || g, 'stay', $3
		FROM generate_series(1, 24) g`, pa, second, a)
	require.NoError(t, err)
	_, err = tdb.Owner.Exec(ctx, `UPDATE gray.tasks SET deleted_at = now()
		WHERE id IN (SELECT id FROM gray.tasks WHERE created_by = $1 ORDER BY id LIMIT 4)`, a)
	require.NoError(t, err)
	var target uuid.UUID
	require.NoError(t, tdb.Owner.QueryRow(ctx, `SELECT id FROM gray.tasks
		WHERE created_by = $1 AND deleted_at IS NULL ORDER BY id OFFSET 10 LIMIT 1`, a).Scan(&target))
	prefix := hexOf(target)[:4]
	// The precondition of resolving by prefix below: no other task of the
	// caller's, deleted ones included, starts with it.
	var sharing int
	require.NoError(t, tdb.Owner.QueryRow(ctx, `SELECT count(*) FROM gray.tasks
		WHERE created_by = $1 AND left(replace(id::text, '-', ''), 4) = $2`, a, prefix).Scan(&sharing))
	require.Equal(t, 1, sharing, "the caller's tasks starting with %s", prefix)
	// The other user's 20,000, in one of 200 projects: half random, half
	// sharing target's first four digits.
	_, err = tdb.Owner.Exec(ctx, `WITH p AS (
			INSERT INTO gray.projects (name, created_by) SELECT 'b' || g, $1 FROM generate_series(1, 199) g
			RETURNING id)
		INSERT INTO gray.project_members (project_id, user_id, role) SELECT id, $1, 'owner' FROM p`, b)
	require.NoError(t, err)
	_, err = tdb.Owner.Exec(ctx, `
		INSERT INTO gray.tasks (id, project_id, title, overdue_mode, created_by)
		SELECT CASE WHEN g % 2 = 0 THEN gen_random_uuid()
		            ELSE ($1 || substr(replace(gen_random_uuid()::text, '-', ''), 5))::uuid END,
		       $3, 'b' || g, 'stay', $2
		FROM generate_series(1, 20000) g`, prefix, b, tdb.PersonalProject(t, b))
	require.NoError(t, err)
	for _, table := range []string{"gray.tasks", "gray.projects", "gray.project_members", "gray.users",
		"gray.labels", "gray.task_labels"} {
		_, err = tdb.Owner.Exec(ctx, "ANALYZE "+table)
		require.NoError(t, err)
	}

	var live []uuid.UUID
	require.NoError(t, tdb.AsUser(t, a, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id FROM gray.tasks_computed`)
		if err != nil {
			return err
		}
		live, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		return err
	}))
	require.Len(t, live, 20)
	const callers = 24 // the caller's tasks, deleted ones included
	var bTask uuid.UUID
	require.NoError(t, tdb.Owner.QueryRow(ctx, `SELECT id FROM gray.tasks WHERE created_by = $1 LIMIT 1`, b).Scan(&bTask))

	lo, hi, err := prefixRange(prefix)
	require.NoError(t, err)
	bLo, bHi, err := prefixRange(hexOf(bTask))
	require.NoError(t, err)
	tLo, tHi, err := prefixRange(hexOf(target))
	require.NoError(t, err)
	queries := []struct {
		name string
		sql  string
		args []any
	}{
		{"get", getTaskSQL, []any{target}},
		{"list", listTasksSQL, []any{live, (*uuid.UUID)(nil), "", false, 1000, 0}},
		{"list by title, a page", listTasksSQL, []any{live, &pa, "title", true, 5, 2}},
		{"resolve a crowded prefix", resolveTaskSQL, []any{lo, hi}},
		{"resolve a whole id", resolveTaskSQL, []any{tLo, tHi}},
		{"resolve another user's task", resolveTaskSQL, []any{bLo, bHi}},
	}
	for _, q := range queries {
		plan, ms := explainAsUser(t, ctx, pool, a, q.sql, q.args...)
		var scans []string
		examined := tasksRead(plan, &scans)
		t.Logf("%s: %.0f rows of gray.tasks examined in %.2f ms, by %v", q.name, examined, ms, scans)
		for _, s := range scans {
			assert.False(t, strings.HasPrefix(s, "Seq Scan"), "%s: %s of gray.tasks", q.name, s)
		}
		assert.LessOrEqual(t, examined, float64(6*callers), "%s examined more of gray.tasks than its caller has", q.name)
	}

	// And the answers are right: the crowded prefix is the target alone.
	require.NoError(t, pool.WithUser(ctx, a, func(tx pgx.Tx) error {
		id, err := ResolveTask(ctx, tx, prefix)
		require.NoError(t, err)
		assert.Equal(t, target, id)
		_, err = ResolveTask(ctx, tx, hexOf(bTask))
		assert.ErrorIs(t, err, ErrNotFound)
		task, err := GetTask(ctx, tx, target)
		require.NoError(t, err)
		var seen []seenTask
		rows, err := tx.Query(ctx, `SELECT id FROM gray.tasks`)
		require.NoError(t, err)
		visible, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		require.NoError(t, err)
		for _, id := range visible {
			seen = append(seen, seenTask{id: id, hex: hexOf(id)})
		}
		assert.Len(t, seen, callers)
		assert.Equal(t, referenceShortID(hexOf(target), seen), task.ShortID)
		return nil
	}))
}
