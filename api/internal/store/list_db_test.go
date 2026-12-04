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
	deleted  []uuid.UUID // the user's deleted tasks
}

// The list returns what the list before it returned: every column of every
// row, in order, for every sort key in both directions, pages of 1, 5, 7
// and 200 at offsets from 0 to past the end, with and without a project,
// given every live task or a part of them with ids the list must leave
// out, over random sets of tasks with labels, deleted tasks, links and
// labels, a deleted project, and ties on every sort key, before and after
// the tables are analyzed. Every user's tasks stay in the table as other
// users' tasks.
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
	ids := &idMaker{rng: rng, used: map[string]bool{}}
	var users []listUser
	for range 6 {
		users = append(users, seedListUser(t, ctx, tdb, rng, ids))
	}
	for _, state := range []string{"unanalyzed", "analyzed"} {
		if state == "analyzed" {
			tdb.Analyze(t)
		}
		var seen listSeen
		for i, u := range users {
			other := users[(i+1)%len(users)]
			compareLists(t, ctx, pool, rng, u, other, fmt.Sprintf("%s, user %d, seed %d", state, i, seed), &seen)
		}
		// Rows that only a right window and right labels get right.
		t.Logf("%s: %d rows compared, %d with a short id longer than 4 digits, %d with labels",
			state, seen.rows, seen.longShortIDs, seen.labelled)
		assert.Positive(t, seen.longShortIDs, "%s: no short id longer than 4 digits was compared", state)
		assert.Positive(t, seen.labelled, "%s: no task with labels was compared", state)
	}
}

// listSeen counts the rows compareLists compared.
type listSeen struct{ rows, longShortIDs, labelled int }

// seedListUser makes a user with a personal and a second project, labels Z,
// w, x and y in each, and 10 to 60 tasks over them, as the owner, with ids
// from ids, which share prefixes of every length with ids made before, the
// other users' too, so that short ids of every length occur; with titles,
// priorities, due dates and times, modes and completions drawn from small
// sets, and several tasks made in each transaction, so that every sort key
// has ties. Each task is linked to some of its project's labels.
// Then it deletes about a fifth of the links, relinking some of their
// labels, as a user who takes a label off and puts it back does; about a
// fifth of the tasks; one label in two users, with its links, as the server
// deletes one; and the second project one time in four.
func seedListUser(t *testing.T, ctx context.Context, tdb *testdb.DB, rng *rand.Rand, ids *idMaker) listUser {
	t.Helper()
	u := listUser{id: tdb.NewUser(t, "UTC")}
	u.projects = []uuid.UUID{tdb.PersonalProject(t, u.id)}
	require.NoError(t, tdb.AsUser(t, u.id, func(tx pgx.Tx) error {
		var p uuid.UUID
		err := tx.QueryRow(ctx, `SELECT gray.create_project('second')`).Scan(&p)
		u.projects = append(u.projects, p)
		return err
	}))
	labels := map[uuid.UUID][]uuid.UUID{}
	for _, p := range u.projects {
		rows, err := tdb.Owner.Query(ctx, `INSERT INTO gray.labels (project_id, name)
			SELECT $1, n FROM unnest(ARRAY['Z', 'w', 'x', 'y']) n RETURNING id`, p)
		require.NoError(t, err)
		labels[p], err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		require.NoError(t, err)
	}

	titles := []string{"alpha", "beta", "Gamma", "delta"}
	modes := []string{"stay", "bump_today", "expire"}
	var tasks []uuid.UUID
	for remaining := 10 + rng.IntN(51); remaining > 0; {
		// One transaction, one now(): its tasks share created_at.
		batch := min(remaining, 1+rng.IntN(6))
		remaining -= batch
		tx, err := tdb.Owner.Begin(ctx)
		require.NoError(t, err)
		for range batch {
			var due *int
			if rng.IntN(3) > 0 {
				d := rng.IntN(21) - 10
				due = &d
			}
			project := u.projects[rng.IntN(2)]
			id := ids.next()
			_, err := tx.Exec(ctx, `
				INSERT INTO gray.tasks (id, project_id, title, priority, due_date, due_time, overdue_mode,
				    completed_at, created_by)
				VALUES ($10, $1, $2, $3, current_date + $4::integer,
				    CASE WHEN $5::boolean AND $4::integer IS NOT NULL THEN time '09:00' END, $6,
				    CASE WHEN $7::boolean THEN now() - make_interval(hours => $8::integer) END, $9)`,
				project, titles[rng.IntN(len(titles))], 1+rng.IntN(4), due, rng.IntN(3) == 0,
				modes[rng.IntN(len(modes))], rng.IntN(3) == 0, rng.IntN(4), u.id, id)
			require.NoError(t, err)
			for _, l := range labels[project] {
				if rng.IntN(2) == 0 {
					_, err := tx.Exec(ctx, `INSERT INTO gray.task_labels (task_id, label_id, project_id)
						VALUES ($1, $2, $3)`, id, l, project)
					require.NoError(t, err)
				}
			}
			tasks = append(tasks, id)
		}
		require.NoError(t, tx.Commit(ctx))
	}

	// Links taken off, and some put back as new links.
	rows, err := tdb.Owner.Query(ctx, `SELECT id, task_id, label_id, project_id FROM gray.task_labels
		WHERE task_id = ANY($1)`, tasks)
	require.NoError(t, err)
	type link struct{ id, task, label, project uuid.UUID }
	links, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (link, error) {
		var l link
		return l, row.Scan(&l.id, &l.task, &l.label, &l.project)
	})
	require.NoError(t, err)
	for _, l := range links {
		if rng.IntN(5) > 0 {
			continue
		}
		_, err := tdb.Owner.Exec(ctx, `UPDATE gray.task_labels SET deleted_at = now() WHERE id = $1`, l.id)
		require.NoError(t, err)
		if rng.IntN(2) == 0 {
			_, err := tdb.Owner.Exec(ctx, `INSERT INTO gray.task_labels (task_id, label_id, project_id)
				VALUES ($1, $2, $3)`, l.task, l.label, l.project)
			require.NoError(t, err)
		}
	}
	if rng.IntN(2) == 0 {
		l := labels[u.projects[rng.IntN(2)]][rng.IntN(4)]
		_, err := tdb.Owner.Exec(ctx, `UPDATE gray.task_labels SET deleted_at = now()
			WHERE label_id = $1 AND deleted_at IS NULL`, l)
		require.NoError(t, err)
		_, err = tdb.Owner.Exec(ctx, `UPDATE gray.labels SET deleted_at = now() WHERE id = $1`, l)
		require.NoError(t, err)
	}

	var touched []uuid.UUID
	for _, id := range tasks {
		if rng.IntN(4) == 0 {
			touched = append(touched, id)
		}
		if rng.IntN(5) == 0 {
			u.deleted = append(u.deleted, id)
		}
	}
	_, err = tdb.Owner.Exec(ctx, `UPDATE gray.tasks SET title = title WHERE id = ANY($1)`, touched)
	require.NoError(t, err)
	_, err = tdb.Owner.Exec(ctx, `UPDATE gray.tasks SET deleted_at = now() WHERE id = ANY($1)`, u.deleted)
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

// compareLists runs the list and the list before it over u's tasks for
// every sort, direction, page and project, in one transaction, so that both
// see one now(), and requires their rows to be equal. The ids are u's live
// tasks, and then about half of them with u's deleted tasks and other's
// live ones, which the list leaves out, as a filter's ids are a part of the
// caller's tasks while every short id is still found among all of them.
func compareLists(t *testing.T, ctx context.Context, pool *db.Pool, rng *rand.Rand, u, other listUser, name string,
	seen *listSeen) {
	t.Helper()
	var part []uuid.UUID
	for _, id := range u.live {
		if rng.IntN(2) == 0 {
			part = append(part, id)
		}
	}
	part = append(append(part, u.deleted...), other.live...)
	rng.Shuffle(len(part), func(i, j int) { part[i], part[j] = part[j], part[i] })
	idSets := map[string][]uuid.UUID{"every live task": u.live, "a part": part}
	pages := []Page{{Limit: 1}, {Limit: 5, Offset: 40}, {Limit: 7, Offset: 3}, {Limit: 200}}
	projects := []*uuid.UUID{nil, &u.projects[1]}
	require.NoError(t, pool.WithUser(ctx, u.id, func(tx pgx.Tx) error {
		for setName, ids := range idSets {
			for _, sort := range append([]string{""}, taskSortKeys...) {
				for _, desc := range []bool{false, true} {
					for _, pg := range pages {
						for _, project := range projects {
							pg.Sort, pg.Desc = sort, desc
							rows, err := tx.Query(ctx, listTasksBeforeSQL, ids, project, pg.Sort, pg.Desc, pg.Limit, pg.Offset)
							require.NoError(t, err)
							want, err := collect(rows, scanTask)
							require.NoError(t, err)
							got, err := ListTasks(ctx, tx, ids, project, pg)
							require.NoError(t, err)
							require.Equal(t, want, got, "%s, %s: sort %q, desc %v, limit %d, offset %d, project %v",
								name, setName, sort, desc, pg.Limit, pg.Offset, project != nil)
							for _, task := range got {
								seen.rows++
								if len(task.ShortID) > 4 {
									seen.longShortIDs++
								}
								if len(task.Labels) > 0 {
									seen.labelled++
								}
							}
						}
					}
				}
			}
		}
		return nil
	}))
}
