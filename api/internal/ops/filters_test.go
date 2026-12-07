package ops_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/ops"
	"github.com/eswan18/gray/api/internal/store"
	"github.com/eswan18/gray/api/wire"
)

func asTime(d *wire.Date) *time.Time {
	if d == nil {
		return nil
	}
	t := d.Time()
	return &t
}

func taskIDs(list []wire.Task) []uuid.UUID {
	ids := make([]uuid.UUID, len(list))
	for i, t := range list {
		ids[i] = t.ID
	}
	return ids
}

// list runs ListTasks as user with where, and fails the test on error.
func (e *env) list(user uuid.UUID, p wire.TaskListParams) []wire.Task {
	e.t.Helper()
	list, err := e.ops.ListTasks(e.ctx, user, p)
	require.NoError(e.t, err)
	require.NotNil(e.t, list)
	return list
}

func TestDefaultListIsReadyAndIncomplete(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	today := e.today(e.a)
	ready := e.mustCreate(e.a, wire.TaskCreate{Title: "ready"})
	readyToday := e.mustCreate(e.a, wire.TaskCreate{Title: "ready today", ReadyDate: &today})
	later := e.mustCreate(e.a, wire.TaskCreate{Title: "not yet ready", ReadyDate: datep(addDays(t, today, 1))})
	done := time.Now().Add(-time.Minute)
	completed := e.mustCreate(e.a, wire.TaskCreate{Title: "completed", CompletedAt: &done})
	e.mustCreate(e.b, wire.TaskCreate{Title: "B's"})

	want := []uuid.UUID{ready.ID, readyToday.ID}
	for _, where := range []*string{nil, strp(""), strp("   "), strp("\n\t ")} {
		got := e.list(e.a, wire.TaskListParams{Where: where})
		assert.ElementsMatch(t, want, taskIDs(got))
	}
	got := e.list(e.a, wire.TaskListParams{Where: strp("true")})
	assert.ElementsMatch(t, []uuid.UUID{ready.ID, readyToday.ID, later.ID, completed.ID}, taskIDs(got))

	// A saved filter in place of where.
	f, err := e.ops.CreateFilter(e.ctx, e.a, wire.FilterCreate{Name: "done", Where: "completed_at IS NOT NULL"})
	require.NoError(t, err)
	got = e.list(e.a, wire.TaskListParams{FilterID: &f.ID})
	assert.Equal(t, []uuid.UUID{completed.ID}, taskIDs(got))
}

func TestListWithProjectAppliesTheLimitAfterTheProject(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	first := e.newProject(e.a, "First")
	second := e.newProject(e.a, "Second")
	// The second project's tasks are made last, so that a limit applied
	// before the project would return the first project's.
	var want []uuid.UUID
	for i := range 5 {
		e.mustCreate(e.a, wire.TaskCreate{Title: "f", ProjectID: &first, Priority: intp(1 + i%4)})
	}
	for i := range 5 {
		task := e.mustCreate(e.a, wire.TaskCreate{Title: "s", ProjectID: &second, Priority: intp(1 + i%4)})
		want = append(want, task.ID)
	}
	got := e.list(e.a, wire.TaskListParams{
		ListParams: wire.ListParams{Limit: 3}, Where: strp("title IN ('f', 's')"), ProjectID: &second,
	})
	require.Len(t, got, 3)
	for _, task := range got {
		assert.Equal(t, second, task.ProjectID)
		assert.Contains(t, want, task.ID)
	}
	// The rest, by offset.
	rest := e.list(e.a, wire.TaskListParams{
		ListParams: wire.ListParams{Limit: 3, Offset: 3}, Where: strp("true"), ProjectID: &second,
	})
	assert.ElementsMatch(t, want, append(taskIDs(got), taskIDs(rest)...))

	// B's project, a deleted one and a random id are not found.
	gone := e.newProject(e.a, "Gone")
	require.NoError(t, errOf(e.ops.DeleteProject(e.ctx, e.a, gone)))
	for _, p := range []uuid.UUID{e.personal(e.b), gone, uuid.New()} {
		_, err := e.ops.ListTasks(e.ctx, e.a, wire.TaskListParams{ProjectID: &p})
		requireNotFound(t, err)
	}
}

func TestListSortAndPaging(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	today := e.today(e.a)
	done := time.Now().Add(-time.Hour)
	done2 := time.Now().Add(-2 * time.Hour)
	tasks := []wire.TaskCreate{
		{Title: "b", Priority: intp(2), DueDate: datep(addDays(t, today, 2))},
		{Title: "a", Priority: intp(2), DueDate: datep(addDays(t, today, 2))},
		{Title: "c", Priority: intp(1)},
		{Title: "d", Priority: intp(3), DueDate: datep(addDays(t, today, -1)), CompletedAt: &done},
		{Title: "e", Priority: intp(4), DueDate: datep(addDays(t, today, 5)), CompletedAt: &done2},
		{Title: "a", Priority: intp(1)},
		{Title: "f", Priority: intp(2), DueDate: datep(addDays(t, today, 2))},
	}
	for _, in := range tasks {
		e.mustCreate(e.a, in)
	}
	all := wire.TaskListParams{Where: strp("true")}

	// The default order: displayed due date, undated last, then due time
	// (none here has one; internal/store's TestListOrdersADayByItsDueTimes
	// orders by it), then priority, then creation.
	got := e.list(e.a, all)
	titles := func(list []wire.Task) string {
		var s []string
		for _, task := range list {
			s = append(s, task.Title)
		}
		return strings.Join(s, "")
	}
	assert.Equal(t, "dbafeca", titles(got))

	// Dates, each way, with undated and uncompleted tasks last both ways;
	// ties are broken by id, which is random here, so only the dates are
	// compared.
	dueKey := func(task wire.Task) *time.Time { return asTime(task.DisplayDueDate) }
	doneKey := func(task wire.Task) *time.Time { return task.CompletedAt }
	for key, of := range map[string]func(wire.Task) *time.Time{"due_date": dueKey, "completed_at": doneKey} {
		for _, desc := range []bool{false, true} {
			lp := wire.ListParams{Sort: key}
			if desc {
				lp.Order = "desc"
			}
			got := e.list(e.a, wire.TaskListParams{Where: all.Where, ListParams: lp})
			for i := 1; i < len(got); i++ {
				prev, cur := of(got[i-1]), of(got[i])
				switch {
				case prev == nil:
					assert.Nil(t, cur, "%s desc=%v: a dated task after an undated one", key, desc)
				case cur == nil:
				case desc:
					assert.False(t, cur.After(*prev), "%s desc", key)
				default:
					assert.False(t, cur.Before(*prev), key)
				}
			}
			assert.NotNil(t, of(got[0]), key)
		}
	}
	byPriority := e.list(e.a, wire.TaskListParams{Where: all.Where, ListParams: wire.ListParams{Sort: "priority"}})
	for i := 1; i < len(byPriority); i++ {
		assert.LessOrEqual(t, byPriority[i-1].Priority, byPriority[i].Priority)
	}
	byTitleDesc := e.list(e.a, wire.TaskListParams{Where: all.Where, ListParams: wire.ListParams{Sort: "title", Order: "desc"}})
	assert.Equal(t, "fedcbaa", titles(byTitleDesc))

	// Paging two at a time gives the full list, for every key and order.
	for _, key := range []string{"", "due_date", "priority", "created_at", "updated_at", "title", "completed_at"} {
		for _, order := range []string{"", "desc"} {
			lp := wire.ListParams{Sort: key, Order: order}
			full := e.list(e.a, wire.TaskListParams{Where: all.Where, ListParams: lp})
			var paged []uuid.UUID
			for off := 0; off < len(full)+2; off += 2 {
				lp.Limit, lp.Offset = 2, off
				paged = append(paged, taskIDs(e.list(e.a, wire.TaskListParams{Where: all.Where, ListParams: lp}))...)
			}
			assert.Equal(t, taskIDs(full), paged, "sort %q order %q", key, order)
		}
	}
}

func TestListParamsAreCheckedTogether(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	_, err := e.ops.ListTasks(e.ctx, e.a, wire.TaskListParams{ListParams: wire.ListParams{Limit: 1001, Offset: -1, Sort: "bogus", Order: "up"}})
	ve := requireCode(t, err, ops.CodeValidation)
	for _, f := range []string{"limit", "offset", "sort", "order"} {
		assert.Contains(t, ve.Fields, f)
	}
	assert.Contains(t, ve.Fields["sort"][0], "completed_at, created_at, due_date, priority, title, updated_at")
	for _, key := range []string{"id", "display_due_date", "Due_date", "today", "title; DROP TABLE x"} {
		_, err := e.ops.ListTasks(e.ctx, e.a, wire.TaskListParams{ListParams: wire.ListParams{Sort: key}})
		requireField(t, err, "sort")
	}
	_, err = e.ops.ListFilters(e.ctx, e.a, wire.ListParams{Limit: -1, Sort: "bogus"})
	ve = requireCode(t, err, ops.CodeValidation)
	assert.Contains(t, ve.Fields, "limit")
	assert.Contains(t, ve.Fields, "sort")

	id := uuid.New()
	_, err = e.ops.ListTasks(e.ctx, e.a, wire.TaskListParams{Where: strp("true"), FilterID: &id})
	ve = requireField(t, err, "where")
	assert.Contains(t, ve.Fields, "filter_id")
}

func TestListFilterErrors(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.mustCreate(e.a, wire.TaskCreate{Title: "t"})
	cases := []struct {
		where, contains string
	}{
		// Parse's refusals carry its own message; a run's failure, the
		// server's fixed message for its SQLSTATE, never Postgres's.
		{"due_date <", "at position"},
		{"nope = 1", `column "nope" does not exist`},
		{"1/0 = 1", "division by zero"},
		{"due_date = 'not a date'", "could not be read as a date"},
		{"title ~ '('", "regular expressions are not supported"},
		{"lower(priority) = 'x'", "function or operator does not exist for these types"},
		{"due_time + 1 = due_time", "function or operator does not exist for these types"},
		{"CASE WHEN true THEN 1 ELSE CURRENT_DATE END IS NULL", "types of the values do not match"},
		{"NULL + NULL IS NULL", "is ambiguous"},
		{"ARRAY[] IS NULL", "could not be determined"},
		{"pg_sleep(1) IS NULL", `function "pg_sleep" is not allowed`},
		{strings.Repeat("true AND ", 300), "longer than 2000 bytes"},
		{"title = 'a\xffb'", "valid UTF-8"},
	}
	for _, tc := range cases {
		_, err := e.ops.ListTasks(e.ctx, e.a, wire.TaskListParams{Where: &tc.where})
		requireField(t, err, "where", tc.contains)
		// The next list works: a failed filter leaves nothing behind.
		require.Len(t, e.list(e.a, wire.TaskListParams{}), 1)
	}
	_, err := e.ops.ListTasks(e.ctx, e.a, wire.TaskListParams{Where: strp("due_date <")})
	ve := requireField(t, err, "where")
	assert.Contains(t, ve.Fields["where"][0], "(at position 11)")
}

// A user in Pacific/Kiritimati (UTC+14) and one in Etc/GMT+12 (UTC-12) are
// never on the same date, so CURRENT_DATE in a filter must be each user's
// own: each finds the task due on their today and not the one due on the
// other's.
func TestFilterUsesTheUsersTimeZone(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	kiritimati := e.tdb.NewUser(t, "Pacific/Kiritimati")
	west := e.tdb.NewUser(t, "Etc/GMT+12")
	kToday, wToday := e.today(kiritimati), e.today(west)
	require.NotEqual(t, kToday, wToday)
	// Me's today is the database's date in the user's zone.
	var want string
	require.NoError(t, e.tdb.Owner.QueryRow(e.ctx, `SELECT (now() AT TIME ZONE 'Pacific/Kiritimati')::date::text`).Scan(&want))
	assert.Equal(t, want, kToday.String())
	moved, err := e.ops.UpdateMe(e.ctx, e.a, wire.UserPatch{Timezone: wire.Some("Etc/GMT+12")})
	require.NoError(t, err)
	assert.Equal(t, wToday, moved.Today)

	kTask := e.mustCreate(kiritimati, wire.TaskCreate{Title: "k", DueDate: &kToday})
	e.mustCreate(kiritimati, wire.TaskCreate{Title: "k other", DueDate: &wToday})
	wTask := e.mustCreate(west, wire.TaskCreate{Title: "w", DueDate: &wToday})
	e.mustCreate(west, wire.TaskCreate{Title: "w other", DueDate: &kToday})

	where := strp("due_date = CURRENT_DATE")
	assert.Equal(t, []uuid.UUID{kTask.ID}, taskIDs(e.list(kiritimati, wire.TaskListParams{Where: where})))
	assert.Equal(t, []uuid.UUID{wTask.ID}, taskIDs(e.list(west, wire.TaskListParams{Where: where})))
	// now()::date too.
	where = strp("due_date = now()::date")
	assert.Equal(t, []uuid.UUID{kTask.ID}, taskIDs(e.list(kiritimati, wire.TaskListParams{Where: where})))
	assert.Equal(t, []uuid.UUID{wTask.ID}, taskIDs(e.list(west, wire.TaskListParams{Where: where})))
}

// A where that matches more than store.MaxFilterMatches tasks is the
// caller's VALIDATION_ERROR on where. The runner answers ErrTooManyMatches
// at once: store's TestTaskIDsMatchingCapsTheMatches reaches the cap with
// 50,001 real tasks, under timeouts long enough for any machine. Run here,
// under the production timeouts, a slow machine timed out before it read
// them all, and this test saw the other limit.
func TestFilterMatchingTooManyTasks(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ops.FailFilterRuns(e.ops, store.ErrTooManyMatches)
	_, err := e.ops.ListTasks(e.ctx, e.a, wire.TaskListParams{Where: strp("true")})
	ve := requireField(t, err, "where")
	assert.Equal(t, []string{"This filter matches too many tasks; narrow it"}, ve.Fields["where"])
}

func TestSavedFilterRoundTrip(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	created, err := e.ops.CreateFilter(e.ctx, e.a, wire.FilterCreate{Name: "  Urgent ", Where: "  priority = 1 ", Position: strp("a0")})
	require.NoError(t, err)
	assert.Equal(t, "Urgent", created.Name)
	assert.Equal(t, "  priority = 1 ", created.Where, "the text is stored as written")
	assert.Equal(t, "a0", *created.Position)
	assert.Equal(t, time.UTC, created.CreatedAt.Location())

	got, err := e.ops.GetFilter(e.ctx, e.a, created.ID)
	require.NoError(t, err)
	assert.Equal(t, created, got)
	list, err := e.ops.ListFilters(e.ctx, e.a, wire.ListParams{})
	require.NoError(t, err)
	assert.Equal(t, []wire.SavedFilter{created}, list)

	updated, err := e.ops.UpdateFilter(e.ctx, e.a, created.ID, wire.FilterPatch{Where: wire.Some("priority <= 2"), Position: wire.Null[string]()})
	require.NoError(t, err)
	assert.Equal(t, "Urgent", updated.Name)
	assert.Equal(t, "priority <= 2", updated.Where)
	assert.Nil(t, updated.Position)
	same, err := e.ops.UpdateFilter(e.ctx, e.a, created.ID, wire.FilterPatch{})
	require.NoError(t, err)
	assert.Equal(t, updated, same)
	renamed, err := e.ops.UpdateFilter(e.ctx, e.a, created.ID, wire.FilterPatch{Name: wire.Some("Soon")})
	require.NoError(t, err)
	assert.Equal(t, "Soon", renamed.Name)

	// Running it.
	p1 := e.mustCreate(e.a, wire.TaskCreate{Title: "p1", Priority: intp(1)})
	p2 := e.mustCreate(e.a, wire.TaskCreate{Title: "p2", Priority: intp(2)})
	e.mustCreate(e.a, wire.TaskCreate{Title: "p3", Priority: intp(3)})
	got2 := e.list(e.a, wire.TaskListParams{FilterID: &created.ID})
	assert.ElementsMatch(t, []uuid.UUID{p1.ID, p2.ID}, taskIDs(got2))

	deleted, err := e.ops.DeleteFilter(e.ctx, e.a, created.ID)
	require.NoError(t, err)
	assert.Equal(t, ops.DeletedFilter{ID: created.ID, Name: "Soon"}, deleted)
	_, err = e.ops.GetFilter(e.ctx, e.a, created.ID)
	requireNotFound(t, err)
	_, err = e.ops.UpdateFilter(e.ctx, e.a, created.ID, wire.FilterPatch{Name: wire.Some("x")})
	requireNotFound(t, err)
	deleted, err = e.ops.DeleteFilter(e.ctx, e.a, created.ID)
	requireNotFound(t, err)
	assert.Zero(t, deleted)
	_, err = e.ops.ListTasks(e.ctx, e.a, wire.TaskListParams{FilterID: &created.ID})
	requireNotFound(t, err)
	list, err = e.ops.ListFilters(e.ctx, e.a, wire.ListParams{})
	require.NoError(t, err)
	assert.NotNil(t, list)
	assert.Empty(t, list)
	assert.Equal(t, 1, e.ownerCount(`SELECT count(*) FROM gray.filters WHERE id = $1 AND deleted_at IS NOT NULL`, created.ID))

	// A deleted filter's name is free again; a live one's is not.
	again, err := e.ops.CreateFilter(e.ctx, e.a, wire.FilterCreate{Name: "Soon", Where: "true"})
	require.NoError(t, err)
	_, err = e.ops.CreateFilter(e.ctx, e.a, wire.FilterCreate{Name: "Soon", Where: "false"})
	requireField(t, err, "name", "already in use")
	other, err := e.ops.CreateFilter(e.ctx, e.a, wire.FilterCreate{Name: "Other", Where: "false"})
	require.NoError(t, err)
	_, err = e.ops.UpdateFilter(e.ctx, e.a, other.ID, wire.FilterPatch{Name: wire.Some("Soon")})
	requireField(t, err, "name", "already in use")
	// B may use the same name.
	_, err = e.ops.CreateFilter(e.ctx, e.b, wire.FilterCreate{Name: "Soon", Where: "true"})
	require.NoError(t, err)
	assert.NotEqual(t, created.ID, again.ID)
}

func TestSavedFilterValidation(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	cases := []struct {
		in       wire.FilterCreate
		field    string
		contains string
	}{
		{wire.FilterCreate{Name: "", Where: "true"}, "name", "required"},
		{wire.FilterCreate{Name: strings.Repeat("n", 101), Where: "true"}, "name", "at most 100"},
		{wire.FilterCreate{Name: "n", Where: ""}, "where", "syntax error"},
		{wire.FilterCreate{Name: "n", Where: "   "}, "where", "syntax error"},
		{wire.FilterCreate{Name: "n", Where: "pg_sleep(1) IS NULL"}, "where", `function "pg_sleep" is not allowed in a filter (at position 1)`},
		{wire.FilterCreate{Name: "n", Where: "id IN (SELECT id FROM gray.tasks)"}, "where", "subquery"},
		{wire.FilterCreate{Name: "n", Where: "due_date <"}, "where", "at position 11"},
		{wire.FilterCreate{Name: "n", Where: "a\xff"}, "where", "UTF-8"},
		{wire.FilterCreate{Name: "n", Where: "true", Position: strp("")}, "position", "empty"},
		{wire.FilterCreate{Name: "n", Where: "true", Position: strp(strings.Repeat("p", 101))}, "position", "at most 100"},
		{wire.FilterCreate{Name: "n", Where: "true", Position: strp("a\x00")}, "position", "NUL"},
	}
	for _, tc := range cases {
		_, err := e.ops.CreateFilter(e.ctx, e.a, tc.in)
		requireField(t, err, tc.field, tc.contains)
	}
	assert.Equal(t, 0, e.ownerCount(`SELECT count(*) FROM gray.filters`))

	f, err := e.ops.CreateFilter(e.ctx, e.a, wire.FilterCreate{Name: "f", Where: "true"})
	require.NoError(t, err)
	for field, patch := range map[string]wire.FilterPatch{
		"name":  {Name: wire.Null[string]()},
		"where": {Where: wire.Null[string]()},
	} {
		_, err := e.ops.UpdateFilter(e.ctx, e.a, f.ID, patch)
		requireField(t, err, field, "cannot be null")
	}
	_, err = e.ops.UpdateFilter(e.ctx, e.a, f.ID, wire.FilterPatch{Where: wire.Some("set_config('a','b',true) IS NULL")})
	requireField(t, err, "where", "set_config")
	got, err := e.ops.GetFilter(e.ctx, e.a, f.ID)
	require.NoError(t, err)
	assert.Equal(t, "true", got.Where)
}

func TestSavedFilterIsolation(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	fa, err := e.ops.CreateFilter(e.ctx, e.a, wire.FilterCreate{Name: "A's", Where: "true"})
	require.NoError(t, err)
	e.mustCreate(e.a, wire.TaskCreate{Title: "A's task"})

	_, err = e.ops.GetFilter(e.ctx, e.b, fa.ID)
	requireNotFound(t, err)
	_, err = e.ops.UpdateFilter(e.ctx, e.b, fa.ID, wire.FilterPatch{Name: wire.Some("B's")})
	requireNotFound(t, err)
	_, err = e.ops.UpdateFilter(e.ctx, e.b, fa.ID, wire.FilterPatch{})
	requireNotFound(t, err)
	deleted, err := e.ops.DeleteFilter(e.ctx, e.b, fa.ID)
	requireNotFound(t, err)
	assert.Zero(t, deleted)
	list, err := e.ops.ListFilters(e.ctx, e.b, wire.ListParams{})
	require.NoError(t, err)
	assert.Empty(t, list)
	// Nor may B run A's filter.
	_, err = e.ops.ListTasks(e.ctx, e.b, wire.TaskListParams{FilterID: &fa.ID})
	requireNotFound(t, err)

	got, err := e.ops.GetFilter(e.ctx, e.a, fa.ID)
	require.NoError(t, err)
	assert.Equal(t, fa, got)
}

// A saved filter is checked again every time it runs, so one that the
// allowlist no longer accepts is refused, by name, and never run.
func TestSavedFilterThatBecameInvalid(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	runs := ops.CountFilterRuns(e.ops)
	f, err := e.ops.CreateFilter(e.ctx, e.a, wire.FilterCreate{Name: "Sleepy", Where: "true"})
	require.NoError(t, err)
	_, err = e.tdb.Owner.Exec(e.ctx, `UPDATE gray.filters SET where_clause = 'pg_sleep(1) IS NULL' WHERE id = $1`, f.ID)
	require.NoError(t, err)

	_, err = e.ops.ListTasks(e.ctx, e.a, wire.TaskListParams{FilterID: &f.ID})
	ve := requireField(t, err, "filter_id", "no longer valid", "pg_sleep")
	assert.Contains(t, ve.Message, `"Sleepy"`)
	assert.Equal(t, 1, strings.Count(shown(ve), "Sleepy"), "the name once")
	assert.Zero(t, runs.Load())
}

func TestValidateFilter(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()
	assert.Equal(t, wire.FilterValidation{Valid: true}, e.ops.ValidateFilter(ctx, e.a, "priority = 1 AND NOT is_overdue"))

	v := e.ops.ValidateFilter(ctx, e.a, "priority = 1 AND pg_sleep(1) IS NULL")
	assert.False(t, v.Valid)
	require.NotNil(t, v.Error)
	assert.Equal(t, "not_allowed", v.Error.Kind)
	assert.Equal(t, `function "pg_sleep" is not allowed in a filter`, v.Error.Message)
	require.NotNil(t, v.Error.Position)
	assert.Equal(t, 18, *v.Error.Position)

	v = e.ops.ValidateFilter(ctx, e.a, "due_date <")
	assert.Equal(t, "syntax", v.Error.Kind)
	require.NotNil(t, v.Error.Position)
	assert.Equal(t, 11, *v.Error.Position)

	v = e.ops.ValidateFilter(ctx, e.a, strings.Repeat("x", 2001))
	assert.Equal(t, "too_large", v.Error.Kind)
	assert.Nil(t, v.Error.Position)

	v = e.ops.ValidateFilter(ctx, e.a, "")
	assert.False(t, v.Valid)
	assert.Equal(t, "syntax", v.Error.Kind)

	// It runs nothing: a valid filter that would fail when run is valid.
	assert.True(t, e.ops.ValidateFilter(ctx, e.a, "1/0 = 1").Valid)
}

// A filter's ids are only ever the caller's: with B's tasks present that
// would match, A's list holds only A's.
func TestListShowsOnlyTheCallersTasks(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var mine []uuid.UUID
	for _, title := range []string{"x", "y"} {
		mine = append(mine, e.mustCreate(e.a, wire.TaskCreate{Title: title}).ID)
		e.mustCreate(e.b, wire.TaskCreate{Title: title})
	}
	got := taskIDs(e.list(e.a, wire.TaskListParams{Where: strp("title IN ('x', 'y')")}))
	assert.ElementsMatch(t, mine, got)
	for _, id := range got {
		assert.True(t, slices.Contains(mine, id))
	}
}

// The ops tests run filters with a generous time (review M8): a test that
// is not about the filter's timeout must not see it on a busy machine.
// timeouts_internal_test.go holds the production timeout to its value.
func TestTestsRunFiltersWithAGenerousTime(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	assert.True(t, ops.FilterTimeIsGenerous(e.ops))
}
