package wire_test

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/wire"
)

// The request types the HTTP API added, and the public configuration, have
// the members their routes document.
func TestHTTPTypesShapes(t *testing.T) {
	b, err := json.Marshal(wire.TaskLabelsRequest{})
	require.NoError(t, err)
	assert.JSONEq(t, `{"label_ids":null}`, string(b), "nil encodes as null, which the server refuses")
	var labels wire.TaskLabelsRequest
	require.NoError(t, json.Unmarshal([]byte(`{"label_ids":[]}`), &labels))
	assert.NotNil(t, labels.LabelIDs, "[] decodes as an empty list, not nil")

	b, err = json.Marshal(wire.FilterValidateRequest{Where: "priority = 1"})
	require.NoError(t, err)
	assert.JSONEq(t, `{"where":"priority = 1"}`, string(b))

	b, err = json.Marshal(wire.PublicConfig{Environment: "prod", IDPPublicURL: "https://id.example"})
	require.NoError(t, err)
	assert.JSONEq(t, `{"environment":"prod","idp_public_url":"https://id.example",
		"cli_client_id":null,"api_resource_url":null,"feedback":false}`, string(b))

	b, err = json.Marshal(wire.FeedbackCreate{Kind: "bug", Message: "x"})
	require.NoError(t, err)
	assert.JSONEq(t, `{"kind":"bug","message":"x"}`, string(b), "no context is no member")
	client := "cli"
	b, err = json.Marshal(wire.FeedbackCreate{Kind: "idea", Message: "y", Context: &wire.FeedbackContext{Client: &client}})
	require.NoError(t, err)
	assert.JSONEq(t, `{"kind":"idea","message":"y","context":{"client":"cli"}}`, string(b))
}

// A request type with optional members marshals only those that are set,
// so that a client building one, as the command-line client does, never
// sends null for a member it left out: a zero value marshals to its
// required members alone.
func TestRequestsOmitAbsentMembers(t *testing.T) {
	for _, tc := range []struct {
		v    any
		want string
	}{
		{wire.TaskCreate{}, `{"title":""}`},
		{wire.TaskCreate{Title: "t"}, `{"title":"t"}`},
		{wire.FilterCreate{}, `{"name":"","where":""}`},
		{wire.CompleteRequest{}, `{}`},
		{wire.TaskListParams{}, `{"limit":0,"offset":0,"sort":"","order":""}`},
	} {
		b, err := json.Marshal(tc.v)
		require.NoError(t, err)
		assert.JSONEq(t, tc.want, string(b), "%T", tc.v)
	}
}

// Every member that is set survives a round trip, as before, and an empty
// label list stays [] rather than being left out. Decoding is unchanged:
// an explicit null decodes as the member's absence.
func TestRequestsRoundTrip(t *testing.T) {
	str := func(s string) *string { return &s }
	num := func(n int) *int { return &n }
	due := mustDate(t, 2026, time.December, 1)
	at := mustTime(t, 9, 30)
	done := time.Date(2026, time.November, 30, 12, 0, 0, 0, time.UTC)
	full := wire.TaskCreate{Title: "t", ProjectID: &id1, Description: str(""), Priority: num(1),
		DueDate: &due, DueTime: &at, ReadyDate: &due, ReadyLeadDays: num(0), RRule: str("FREQ=DAILY"),
		RepeatMode: str("schedule"), OverdueMode: str("stay"), CompletedAt: &done,
		LabelIDs: []uuid.UUID{id1, id2}}
	pos := "a0"
	for _, tc := range []struct {
		v       any
		back    any
		members int
	}{
		{full, &wire.TaskCreate{}, 13},
		{wire.TaskCreate{Title: "t", LabelIDs: []uuid.UUID{}}, &wire.TaskCreate{}, 2},
		{wire.FilterCreate{Name: "n", Where: "true", Position: &pos}, &wire.FilterCreate{}, 3},
		{wire.CompleteRequest{OccurrenceDate: &due}, &wire.CompleteRequest{}, 1},
		{wire.TaskListParams{Where: str("true"), FilterID: &id1, ProjectID: &id2, Q: str("50%")}, &wire.TaskListParams{}, 8},
	} {
		b, err := json.Marshal(tc.v)
		require.NoError(t, err)
		var members map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(b, &members))
		assert.Len(t, members, tc.members, "%s", b)
		require.NoError(t, json.Unmarshal(b, tc.back))
		assert.Equal(t, tc.v, reflect.ValueOf(tc.back).Elem().Interface())
	}

	var c wire.TaskCreate
	require.NoError(t, json.Unmarshal([]byte(`{"title":"t","project_id":null,"description":null,
		"priority":null,"due_date":null,"due_time":null,"ready_date":null,"ready_lead_days":null,
		"rrule":null,"repeat_mode":null,"overdue_mode":null,"completed_at":null,"label_ids":null}`), &c))
	assert.Equal(t, wire.TaskCreate{Title: "t"}, c)
	var f wire.FilterCreate
	require.NoError(t, json.Unmarshal([]byte(`{"name":"n","where":"w","position":null}`), &f))
	assert.Equal(t, wire.FilterCreate{Name: "n", Where: "w"}, f)
	var r wire.CompleteRequest
	require.NoError(t, json.Unmarshal([]byte(`{"occurrence_date":null}`), &r))
	assert.Equal(t, wire.CompleteRequest{}, r)
}
