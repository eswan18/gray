package ops_test

import (
	"bytes"
	"encoding/json"
	"maps"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/ops"
	"github.com/eswan18/gray/api/wire"
)

// lister lists one kind of row for e.a and returns the ids, so the list
// rules can be tested once for each kind.
type lister struct {
	name string
	keys []string // every sort key the list accepts
	// unique are the keys no two of the list's live rows can share (a
	// label's name in its project, a filter's name for its user), so no tie
	// on them is left for the id to break.
	unique []string
	list   func(e *env, p ops.ListParams) ([]uuid.UUID, error)
}

func listers(project, task uuid.UUID) []lister {
	return []lister{
		{name: "projects", keys: []string{"name", "created_at", "updated_at"}, list: func(e *env, p ops.ListParams) ([]uuid.UUID, error) {
			ps, err := e.ops.ListProjects(e.ctx, e.a, p)
			return projectIDs(ps), err
		}},
		{name: "labels", keys: []string{"name", "created_at", "updated_at"}, unique: []string{"name"}, list: func(e *env, p ops.ListParams) ([]uuid.UUID, error) {
			ls, err := e.ops.ListLabels(e.ctx, e.a, project, p)
			ids := make([]uuid.UUID, len(ls))
			for i, l := range ls {
				ids[i] = l.ID
			}
			return ids, err
		}},
		{name: "filters", keys: []string{"name", "position", "created_at", "updated_at"}, unique: []string{"name"}, list: func(e *env, p ops.ListParams) ([]uuid.UUID, error) {
			fs, err := e.ops.ListFilters(e.ctx, e.a, p)
			ids := make([]uuid.UUID, len(fs))
			for i, f := range fs {
				ids[i] = f.ID
			}
			return ids, err
		}},
		{name: "comments", keys: []string{"created_at", "updated_at"}, list: func(e *env, p ops.ListParams) ([]uuid.UUID, error) {
			cs, err := e.ops.ListComments(e.ctx, e.a, task.String(), p)
			ids := make([]uuid.UUID, len(cs))
			for i, c := range cs {
				ids[i] = c.ID
			}
			return ids, err
		}},
		{name: "events", keys: []string{"occurred_at"}, list: func(e *env, p ops.ListParams) ([]uuid.UUID, error) {
			evs, err := e.ops.ListTaskEvents(e.ctx, e.a, task.String(), p)
			ids := make([]uuid.UUID, len(evs))
			for i, ev := range evs {
				ids[i] = ev.ID
			}
			return ids, err
		}},
	}
}

// byID is ids in the order the id alone gives them, Postgres's order of
// uuid (bytewise), ascending, or descending when desc.
func byID(ids []uuid.UUID, desc bool) []uuid.UUID {
	sorted := slices.SortedFunc(slices.Values(ids), func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	if desc {
		slices.Reverse(sorted)
	}
	return sorted
}

func TestListParamsAreValidated(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	project := e.personal(e.a)
	task := e.seedTask(e.a, project, "T")

	for _, l := range listers(project, task) {
		t.Run(l.name, func(t *testing.T) {
			for _, tc := range []struct {
				p     ops.ListParams
				field string
			}{
				{ops.ListParams{Limit: 1001}, "limit"},
				{ops.ListParams{Limit: -1}, "limit"},
				{ops.ListParams{Offset: -1}, "offset"},
				{ops.ListParams{Order: "up"}, "order"},
				{ops.ListParams{Order: "ASC"}, "order"},
				{ops.ListParams{Sort: "bogus"}, "sort"},
				{ops.ListParams{Sort: "id"}, "sort"},
				{ops.ListParams{Sort: "deleted_at"}, "sort"},
				{ops.ListParams{Sort: "name; DROP TABLE gray.users"}, "sort"},
				{ops.ListParams{Sort: "Name"}, "sort"},
			} {
				_, err := l.list(e, tc.p)
				ve := requireField(t, err, tc.field)
				if tc.field == "sort" {
					assert.Equal(t, "Unknown sort key", ve.Message)
				}
			}

			// Every allowed key, in both orders, and the limits' edges.
			for _, key := range l.keys {
				for _, order := range []string{"", "asc", "desc"} {
					_, err := l.list(e, ops.ListParams{Sort: key, Order: order})
					require.NoError(t, err, "%s %s", key, order)
				}
			}
			for _, limit := range []int{0, 1, 1000} {
				_, err := l.list(e, ops.ListParams{Limit: limit})
				require.NoError(t, err, limit)
			}
		})
	}
	// Comments have no name to sort by.
	_, err := e.ops.ListComments(e.ctx, e.a, task.String(), ops.ListParams{Sort: "name"})
	requireField(t, err, "sort")

	// Validation comes before the lookup, so B learns nothing from it.
	_, err = e.ops.ListLabels(e.ctx, e.b, project, ops.ListParams{Sort: "bogus"})
	requireField(t, err, "sort")
}

// Paging is stable even when every row has the same sort key: the id breaks
// ties, so pages neither repeat nor skip rows. The id runs in the list's
// direction, as a task list reverses every term: rows with equal keys come
// in ascending order of id under order=asc and descending under
// order=desc. Each list's rows tie on every key that two of them can share,
// and there are five or more, so an order the id does not decide matches
// by luck at most one time in 120.
func TestListPagingIsStable(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	project, err := e.ops.CreateProject(e.ctx, e.a, wire.ProjectCreate{Name: "Same"})
	require.NoError(t, err)
	all := map[uuid.UUID]bool{e.personal(e.a): true, project.ID: true}
	for range 6 {
		p, err := e.ops.CreateProject(e.ctx, e.a, wire.ProjectCreate{Name: "Same"})
		require.NoError(t, err)
		all[p.ID] = true
	}
	// The personal project named alike, and every project given the same
	// timestamps, as the owner, so that they tie on every key.
	_, err = e.tdb.Owner.Exec(e.ctx, `UPDATE gray.projects SET name = 'Same', created_at = '2026-01-01', updated_at = '2026-01-01' WHERE id = ANY($1)`,
		slices.Collect(maps.Keys(all)))
	require.NoError(t, err)
	filters := map[uuid.UUID]bool{}
	for _, name := range []string{"a", "b", "c", "d", "e"} {
		f, err := e.ops.CreateFilter(e.ctx, e.a, wire.FilterCreate{Name: name, Where: "true"})
		require.NoError(t, err)
		filters[f.ID] = true
	}
	_, err = e.tdb.Owner.Exec(e.ctx, `UPDATE gray.filters SET created_at = '2026-01-01', updated_at = '2026-01-01' WHERE user_id = $1`, e.a)
	require.NoError(t, err)
	labels := map[uuid.UUID]bool{}
	for _, name := range []string{"a", "b", "c", "d", "e"} {
		l, err := e.ops.CreateLabel(e.ctx, e.a, project.ID, wire.LabelCreate{Name: name})
		require.NoError(t, err)
		labels[l.ID] = true
	}
	task := e.seedTask(e.a, project.ID, "T")
	comments := map[uuid.UUID]bool{}
	for range 5 {
		c, err := e.ops.CreateComment(e.ctx, e.a, task.String(), wire.CommentCreate{Body: "same"})
		require.NoError(t, err)
		comments[c.ID] = true
	}
	// Give every label and comment the same timestamps, as rows written in
	// one transaction would have.
	_, err = e.tdb.Owner.Exec(e.ctx, `UPDATE gray.labels SET created_at = '2026-01-01', updated_at = '2026-01-01' WHERE project_id = $1`, project.ID)
	require.NoError(t, err)
	_, err = e.tdb.Owner.Exec(e.ctx, `UPDATE gray.comments SET created_at = '2026-01-01', updated_at = '2026-01-01' WHERE task_id = $1`, task)
	require.NoError(t, err)
	// Five events of one moment, seeded as the owner, which may set
	// occurred_at.
	rows, err := e.tdb.Owner.Query(e.ctx, `
		INSERT INTO gray.task_events (task_id, project_id, kind, occurrence_date, actor_id, occurred_at)
		SELECT $1, $2, 'skipped', DATE '2026-01-01', $3, TIMESTAMPTZ '2026-01-01 00:00:00Z' FROM generate_series(1, 5)
		RETURNING id`, task, project.ID, e.a)
	require.NoError(t, err)
	eventIDs, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	require.NoError(t, err)
	events := map[uuid.UUID]bool{}
	for _, id := range eventIDs {
		events[id] = true
	}

	wants := map[string]map[uuid.UUID]bool{"projects": all, "labels": labels, "filters": filters, "comments": comments, "events": events}
	for _, l := range listers(project.ID, task) {
		want := wants[l.name]
		for _, key := range l.keys {
			for _, order := range []string{"asc", "desc"} {
				full, err := l.list(e, ops.ListParams{Sort: key, Order: order})
				require.NoError(t, err)
				require.Len(t, full, len(want))
				if !slices.Contains(l.unique, key) {
					assert.Equal(t, byID(full, order == "desc"), full,
						"%s by %s %s: rows with equal keys are ordered by id, in the list's direction", l.name, key, order)
				}

				var paged []uuid.UUID
				for offset := 0; offset < len(want)+2; offset += 2 {
					page, err := l.list(e, ops.ListParams{Sort: key, Order: order, Limit: 2, Offset: offset})
					require.NoError(t, err)
					assert.LessOrEqual(t, len(page), 2)
					paged = append(paged, page...)
				}
				assert.Equal(t, full, paged, "%s by %s %s", l.name, key, order)
				seen := map[uuid.UUID]bool{}
				for _, id := range paged {
					assert.False(t, seen[id], "%s repeated", id)
					seen[id] = true
				}
				assert.Equal(t, want, seen, "%s by %s %s", l.name, key, order)
			}
		}
	}
}

func TestListSortsAndOrders(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	project := e.personal(e.a)
	for _, name := range []string{"beta", "alpha", "gamma"} {
		_, err := e.ops.CreateLabel(e.ctx, e.a, project, wire.LabelCreate{Name: name})
		require.NoError(t, err)
	}

	// Labels default to name ascending.
	ls, err := e.ops.ListLabels(e.ctx, e.a, project, ops.ListParams{})
	require.NoError(t, err)
	assert.Equal(t, []string{"alpha", "beta", "gamma"}, labelNames(ls))
	ls, err = e.ops.ListLabels(e.ctx, e.a, project, ops.ListParams{Order: "desc"})
	require.NoError(t, err)
	assert.Equal(t, []string{"gamma", "beta", "alpha"}, labelNames(ls))
	ls, err = e.ops.ListLabels(e.ctx, e.a, project, ops.ListParams{Sort: "created_at"})
	require.NoError(t, err)
	assert.Equal(t, []string{"beta", "alpha", "gamma"}, labelNames(ls))
	ls, err = e.ops.ListLabels(e.ctx, e.a, project, ops.ListParams{Sort: "created_at", Order: "desc", Limit: 2, Offset: 1})
	require.NoError(t, err)
	assert.Equal(t, []string{"alpha", "beta"}, labelNames(ls))

	// Projects default to oldest first; by name on request.
	_, err = e.ops.CreateProject(e.ctx, e.a, wire.ProjectCreate{Name: "Zed"})
	require.NoError(t, err)
	_, err = e.ops.CreateProject(e.ctx, e.a, wire.ProjectCreate{Name: "Abe"})
	require.NoError(t, err)
	ps, err := e.ops.ListProjects(e.ctx, e.a, ops.ListParams{})
	require.NoError(t, err)
	assert.Equal(t, []string{"Personal", "Zed", "Abe"}, projectNames(ps))
	ps, err = e.ops.ListProjects(e.ctx, e.a, ops.ListParams{Sort: "name"})
	require.NoError(t, err)
	assert.Equal(t, []string{"Abe", "Personal", "Zed"}, projectNames(ps))
	ps, err = e.ops.ListProjects(e.ctx, e.a, ops.ListParams{Order: "desc"})
	require.NoError(t, err)
	assert.Equal(t, []string{"Abe", "Zed", "Personal"}, projectNames(ps))

	// Comments default to oldest first.
	task := e.seedTask(e.a, project, "T")
	for _, body := range []string{"1", "2", "3"} {
		_, err := e.ops.CreateComment(e.ctx, e.a, task.String(), wire.CommentCreate{Body: body})
		require.NoError(t, err)
	}
	cs, err := e.ops.ListComments(e.ctx, e.a, task.String(), ops.ListParams{})
	require.NoError(t, err)
	require.Len(t, cs, 3)
	assert.Equal(t, []string{"1", "2", "3"}, []string{cs[0].Body, cs[1].Body, cs[2].Body})
	cs, err = e.ops.ListComments(e.ctx, e.a, task.String(), ops.ListParams{Order: "desc", Limit: 1})
	require.NoError(t, err)
	require.Len(t, cs, 1)
	assert.Equal(t, "3", cs[0].Body)
}

func projectNames(ps []wire.Project) []string {
	names := make([]string, len(ps))
	for i, p := range ps {
		names[i] = p.Name
	}
	return names
}

// The limit is 200 when none is given and at most 1000; more is refused,
// not clamped.
func TestListLimits(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	project := e.personal(e.a)
	// Seeded as the owner for speed; the lists read them as A.
	_, err := e.tdb.Owner.Exec(e.ctx, `
		INSERT INTO gray.labels (project_id, name) SELECT $1, 'l' || lpad(g::text, 4, '0') FROM generate_series(1, 1005) g`,
		project)
	require.NoError(t, err)

	ls, err := e.ops.ListLabels(e.ctx, e.a, project, ops.ListParams{})
	require.NoError(t, err)
	assert.Len(t, ls, 200)
	assert.Equal(t, "l0001", ls[0].Name)

	ls, err = e.ops.ListLabels(e.ctx, e.a, project, ops.ListParams{Limit: 1000})
	require.NoError(t, err)
	assert.Len(t, ls, 1000)

	ls, err = e.ops.ListLabels(e.ctx, e.a, project, ops.ListParams{Limit: 1000, Offset: 1000})
	require.NoError(t, err)
	assert.Equal(t, []string{"l1001", "l1002", "l1003", "l1004", "l1005"}, labelNames(ls))

	ls, err = e.ops.ListLabels(e.ctx, e.a, project, ops.ListParams{Offset: 5000})
	require.NoError(t, err)
	assert.NotNil(t, ls)
	assert.Empty(t, ls)
	out, err := json.Marshal(ls)
	require.NoError(t, err)
	assert.Equal(t, "[]", string(out))

	_, err = e.ops.ListLabels(e.ctx, e.a, project, ops.ListParams{Limit: 1001})
	requireField(t, err, "limit")
}
