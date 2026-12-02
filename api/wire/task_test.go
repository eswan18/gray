package wire_test

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/wire"
)

// A task patch tells each field's absent, null and value apart, for every
// field type it has.
func TestTaskPatchDecodesAbsentNullAndValue(t *testing.T) {
	var p wire.TaskPatch
	require.NoError(t, json.Unmarshal([]byte(`{}`), &p))
	assert.Equal(t, wire.TaskPatch{}, p)

	body := `{"title":"t","description":null,"priority":2,"due_date":"2026-12-24","due_time":"09:30",
		"ready_date":null,"ready_lead_days":3,"rrule":"FREQ=DAILY","repeat_mode":null,"overdue_mode":"stay"}`
	p = wire.TaskPatch{}
	require.NoError(t, json.Unmarshal([]byte(body), &p))
	assert.Equal(t, wire.TaskPatch{
		Title:         wire.Some("t"),
		Description:   wire.Null[string](),
		Priority:      wire.Some(2),
		DueDate:       wire.Some(mustDate(t, 2026, 12, 24)),
		DueTime:       wire.Some(mustTime(t, 9, 30)),
		ReadyDate:     wire.Null[wire.Date](),
		ReadyLeadDays: wire.Some(3),
		RRule:         wire.Some("FREQ=DAILY"),
		RepeatMode:    wire.Null[string](),
		OverdueMode:   wire.Some("stay"),
	}, p)

	// Encoding leaves out what is absent and keeps null.
	got, err := json.Marshal(wire.TaskPatch{Description: wire.Null[string](), Priority: wire.Some(1)})
	require.NoError(t, err)
	assert.JSONEq(t, `{"description":null,"priority":1}`, string(got))

	// A malformed value is refused, not taken as absent.
	assert.Error(t, json.Unmarshal([]byte(`{"due_date":"2026-2-3"}`), &p))
	assert.Error(t, json.Unmarshal([]byte(`{"priority":"high"}`), &p))
}

func TestTaskCreateDecodesLabelIDs(t *testing.T) {
	var c wire.TaskCreate
	require.NoError(t, json.Unmarshal([]byte(`{"title":"t","label_ids":["`+id1.String()+`","`+id2.String()+`"]}`), &c))
	assert.Equal(t, wire.TaskCreate{Title: "t", LabelIDs: []uuid.UUID{id1, id2}}, c)
	c = wire.TaskCreate{}
	require.NoError(t, json.Unmarshal([]byte(`{"title":"t"}`), &c))
	assert.Nil(t, c.LabelIDs)
	assert.Error(t, json.Unmarshal([]byte(`{"label_ids":["nope"]}`), &c))
}

// TaskListParams carries ListParams' members at its own level, as a query
// string would, and leaves out what is nil.
func TestTaskListParamsShape(t *testing.T) {
	where := "true"
	got, err := json.Marshal(wire.TaskListParams{
		ListParams: wire.ListParams{Limit: 5, Offset: 10, Sort: "priority", Order: "desc"},
		Where:      &where, ProjectID: &id1,
	})
	require.NoError(t, err)
	assert.JSONEq(t, `{"limit":5,"offset":10,"sort":"priority","order":"desc","where":"true",
		"project_id":"11111111-1111-4111-8111-111111111111"}`, string(got))
}

func TestFilterRequestTypes(t *testing.T) {
	var c wire.FilterCreate
	require.NoError(t, json.Unmarshal([]byte(`{"name":"n","where":"  priority = 1 ","position":"a0"}`), &c))
	pos := "a0"
	assert.Equal(t, wire.FilterCreate{Name: "n", Where: "  priority = 1 ", Position: &pos}, c)

	var p wire.FilterPatch
	require.NoError(t, json.Unmarshal([]byte(`{"where":"true","position":null}`), &p))
	assert.Equal(t, wire.FilterPatch{Where: wire.Some("true"), Position: wire.Null[string]()}, p)
	got, err := json.Marshal(wire.FilterPatch{Name: wire.Some("x")})
	require.NoError(t, err)
	assert.JSONEq(t, `{"name":"x"}`, string(got))
}

// The new request types ignore unknown members too, so a body naming id,
// created_by, project_id, completed_at or the like changes none of them
// through a patch.
func TestTaskAndFilterRequestsIgnoreUnknownMembers(t *testing.T) {
	body := []byte(`{"id":"` + id1.String() + `","created_by":"` + id1.String() + `","project_id":"` + id2.String() +
		`","completed_at":"2026-01-01T00:00:00Z","user_id":"` + id1.String() + `","short_id":"abcd",
		"title":"t","name":"n","where":"true","created_at":"2026-01-01T00:00:00Z","deleted_at":"2026-01-01T00:00:00Z"}`)

	var tp wire.TaskPatch
	require.NoError(t, json.Unmarshal(body, &tp))
	assert.Equal(t, wire.TaskPatch{Title: wire.Some("t")}, tp)

	var fc wire.FilterCreate
	require.NoError(t, json.Unmarshal(body, &fc))
	assert.Equal(t, wire.FilterCreate{Name: "n", Where: "true"}, fc)

	var fp wire.FilterPatch
	require.NoError(t, json.Unmarshal(body, &fp))
	assert.Equal(t, wire.FilterPatch{Name: wire.Some("n"), Where: wire.Some("true")}, fp)
}
