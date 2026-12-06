package ops_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/filter"
	"github.com/eswan18/gray/api/internal/ops"
	"github.com/eswan18/gray/api/wire"
)

// shown is everything of e a caller sees.
func shown(e *ops.Error) string {
	fields, _ := json.Marshal(e.Fields)
	return e.Message + string(fields)
}

// A filter that fails in the database answers with a short message of the
// server's own, never Postgres's, which would quote the values it could not
// read: here a 20,000-character description, read as a date, an integer, an
// interval, a boolean, a time and a timestamp, alone and joined to itself.
// Every case is one filter.Parse accepts, so that each reaches the database.
func TestFilterRunErrorsQuoteNothing(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	wheres := []string{
		"description::date IS NULL",
		"description::integer = 1",
		"description::interval IS NULL",
		"description::boolean",
		"description::time IS NULL",
		"description::timestamp IS NULL",
		"(description || description)::integer = 1",
		"(description || description || description || description)::date IS NULL",
	}
	for _, where := range wheres {
		_, err := filter.Parse(where)
		require.NoError(t, err, where)
	}
	for _, desc := range []string{strings.Repeat("qx", 10_000), strings.Repeat("😀", 20_000)} {
		task := e.mustCreate(e.a, wire.TaskCreate{Title: "t", Description: &desc})
		fragment := desc[:8]
		for _, where := range wheres {
			_, err := e.ops.ListTasks(e.ctx, e.a, wire.TaskListParams{Where: &where})
			ve := requireField(t, err, "where")
			s := shown(ve)
			assert.Less(t, len(s), 300, where)
			assert.NotContains(t, s, fragment, where)
		}
		require.NoError(t, errOf(e.ops.DeleteTask(e.ctx, e.a, task.ID.String())))
	}
}

// The ordinary mistakes a valid filter can make at run time are the
// filter's own errors, each with its fixed message, not a DATABASE_ERROR.
func TestFilterRunMistakesAreValidationErrors(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.mustCreate(e.a, wire.TaskCreate{Title: "t", DueDate: datep(e.today(e.a))})
	cases := map[string]string{
		"due_date::integer = 1":  "a value cannot be cast to that type",
		"is_ready::date IS NULL": "a value cannot be cast to that type",
		"id::integer = 1":        "a value cannot be cast to that type",
		"priority::boolean":      "a value cannot be cast to that type",
		"date_trunc('week', make_interval(0,0,0,1)) IS NULL": "the filter uses something the database does not support there",
		"1/0 = 1":                 "division by zero",
		"make_date(0,1,1)<now()":  "a date or time is out of range",
		"due_date = 'not a date'": "a value could not be read as a date, time or interval",
		"title::integer = 1":      "a value could not be converted to the type it is cast or compared to",
		"lower(priority) = 'x'":   "a function or operator does not exist for these types; add a cast",
		"CASE WHEN true THEN 1 ELSE CURRENT_DATE END IS NULL": "the types of the values do not match",
		"NULL + NULL IS NULL": "a function or operator call is ambiguous; add a cast",
		"ARRAY[] IS NULL":     "the type of a value could not be determined; add a cast",
	}
	for where, want := range cases {
		_, err := e.ops.ListTasks(e.ctx, e.a, wire.TaskListParams{Where: &where})
		ve := requireField(t, err, "where")
		assert.Equal(t, []string{want}, ve.Fields["where"], where)
	}
}

// A saved filter's failures are reported on filter_id, naming the filter
// once: a name may be 100 emoji, 400 bytes.
func TestSavedFilterRunErrorsNameTheFilter(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.mustCreate(e.a, wire.TaskCreate{Title: "t"})
	for _, name := range []string{"Broken", strings.Repeat("😀", 100)} {
		f, err := e.ops.CreateFilter(e.ctx, e.a, wire.FilterCreate{Name: name, Where: "1/0 = 1"})
		require.NoError(t, err)
		_, err = e.ops.ListTasks(e.ctx, e.a, wire.TaskListParams{FilterID: &f.ID})
		ve := requireField(t, err, "filter_id", "division by zero")
		assert.NotContains(t, ve.Fields, "where")
		assert.Contains(t, ve.Message, `"`+name+`"`)
		assert.Equal(t, 1, strings.Count(shown(ve), name), shown(ve))
		assert.Less(t, len(shown(ve)), 600)
	}
}

func TestTooManyLabelsOnCreate(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	assert.Equal(t, 50, ops.MaxLabelsPerTask)
	l, err := e.ops.CreateLabel(e.ctx, e.a, e.personal(e.a), wire.LabelCreate{Name: "l"})
	require.NoError(t, err)

	// Counted before repeats are dropped: 51 copies of one label are refused.
	ids := make([]uuid.UUID, ops.MaxLabelsPerTask+1)
	for i := range ids {
		ids[i] = l.ID
	}
	_, err = e.ops.CreateTask(e.ctx, e.a, wire.TaskCreate{Title: "t", LabelIDs: ids})
	requireField(t, err, "label_ids", "at most 50")
	assert.Equal(t, 0, e.ownerCount(`SELECT count(*) FROM gray.tasks`))

	task := e.mustCreate(e.a, wire.TaskCreate{Title: "t", LabelIDs: ids[:ops.MaxLabelsPerTask]})
	assert.Equal(t, []uuid.UUID{l.ID}, task.LabelIDs)
}

func TestCompletedAtLowerBound(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var early time.Time
	require.NoError(t, json.Unmarshal([]byte(`"0000-01-01T00:00:00+23:00"`), &early))
	for _, at := range []time.Time{
		early,
		time.Date(1899, 12, 31, 23, 59, 59, 999_999_000, time.UTC),
		time.Date(1900, 1, 1, 0, 30, 0, 0, time.FixedZone("+01", 3600)), // 1899-12-31T23:30Z
	} {
		_, err := e.ops.CreateTask(e.ctx, e.a, wire.TaskCreate{Title: "t", CompletedAt: &at})
		requireField(t, err, "completed_at", "1900")
	}
	assert.Equal(t, 0, e.ownerCount(`SELECT count(*) FROM gray.tasks`))
	first := time.Date(1900, 1, 1, 0, 0, 0, 0, time.UTC)
	task := e.mustCreate(e.a, wire.TaskCreate{Title: "t", CompletedAt: &first})
	assert.True(t, first.Equal(*task.CompletedAt))

	// The database holds the same bound, by a named CHECK.
	_, err := e.tdb.Owner.Exec(e.ctx, `UPDATE gray.tasks SET completed_at = '1899-12-31 23:59:59Z' WHERE id = $1`, task.ID)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "tasks_completed_at_range")
}

// Every check that needs no row is made before the transaction, so it is a
// VALIDATION_ERROR even for a task the caller cannot see.
func TestUpdateTaskChecksFieldsBeforeLookingUp(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	task := e.mustCreate(e.a, wire.TaskCreate{Title: "A's"})
	for field, patch := range map[string]wire.TaskPatch{
		"title":           {Title: wire.Some(strings.Repeat("x", 501))},
		"description":     {Description: wire.Some(strings.Repeat("x", 20_001))},
		"priority":        {Priority: wire.Some(9)},
		"rrule":           {RRule: wire.Some("FREQ=HOURLY")},
		"repeat_mode":     {RepeatMode: wire.Some("whenever")},
		"overdue_mode":    {OverdueMode: wire.Some("ignore")},
		"ready_lead_days": {ReadyLeadDays: wire.Some(-1)},
		"due_date":        {DueDate: wire.Some(mustDate(t, 2201, 1, 1))},
		"ready_date":      {ReadyDate: wire.Some(mustDate(t, 1899, 1, 1))},
	} {
		for _, ref := range []string{task.ID.String(), uuid.NewString()} {
			_, err := e.ops.UpdateTask(e.ctx, e.b, ref, patch)
			requireField(t, err, field)
		}
	}
	got, err := e.ops.GetTask(e.ctx, e.a, task.ShortID)
	require.NoError(t, err)
	assert.Equal(t, "A's", got.Title)
}

// A where that is present, blank or not, beside a filter_id is "both".
func TestBlankWhereWithFilterIDIsBoth(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	f, err := e.ops.CreateFilter(e.ctx, e.a, wire.FilterCreate{Name: "f", Where: "true"})
	require.NoError(t, err)
	for _, where := range []string{"", "   ", "true"} {
		_, err := e.ops.ListTasks(e.ctx, e.a, wire.TaskListParams{Where: &where, FilterID: &f.ID})
		ve := requireField(t, err, "where")
		assert.Contains(t, ve.Fields, "filter_id", fmt.Sprintf("where %q", where))
	}
	_, err = e.ops.ListTasks(e.ctx, e.a, wire.TaskListParams{FilterID: &f.ID})
	require.NoError(t, err)
}
