package wire_test

import (
	"encoding/json"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/wire"
)

// keys decodes a JSON object and returns its members.
func keys(t *testing.T, data []byte) map[string]json.RawMessage {
	t.Helper()
	var m map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(data, &m))
	return m
}

var (
	id1 = uuid.MustParse("11111111-1111-4111-8111-111111111111")
	id2 = uuid.MustParse("22222222-2222-4222-8222-222222222222")
	ts  = time.Date(2026, 12, 1, 9, 30, 0, 123000000, time.UTC)
)

// Every member of a response is present, null when it has no value, and the
// ids, dates and timestamps are in the wire's forms.
func TestResponsesHaveEveryMember(t *testing.T) {
	cases := []struct {
		name string
		v    any
		want string
	}{
		{"user", wire.User{ID: id1, Timezone: "UTC", PersonalProjectID: id2, NewTaskRepeatMode: "schedule", NewTaskOverdueMode: "stay",
			Today: mustDate(t, 2026, 12, 1)},
			`{"id":"11111111-1111-4111-8111-111111111111","username":"","display_name":null,"timezone":"UTC",
			  "personal_project_id":"22222222-2222-4222-8222-222222222222",
			  "new_task_repeat_mode":"schedule","new_task_overdue_mode":"stay","today":"2026-12-01","owner":false}`},
		{"project", wire.Project{ID: id1, Name: "P", IsPersonal: true, CreatedAt: ts, UpdatedAt: ts},
			`{"id":"11111111-1111-4111-8111-111111111111","name":"P","is_personal":true,
			  "created_at":"2026-12-01T09:30:00.123Z","updated_at":"2026-12-01T09:30:00.123Z"}`},
		{"label", wire.Label{ID: id1, ProjectID: id2, Name: "L", CreatedAt: ts, UpdatedAt: ts},
			`{"id":"11111111-1111-4111-8111-111111111111","project_id":"22222222-2222-4222-8222-222222222222",
			  "name":"L","created_at":"2026-12-01T09:30:00.123Z","updated_at":"2026-12-01T09:30:00.123Z"}`},
		{"comment", wire.Comment{ID: id1, TaskID: id2, AuthorID: id1, Body: "B", CreatedAt: ts, UpdatedAt: ts},
			`{"id":"11111111-1111-4111-8111-111111111111","task_id":"22222222-2222-4222-8222-222222222222",
			  "author_id":"11111111-1111-4111-8111-111111111111","body":"B",
			  "created_at":"2026-12-01T09:30:00.123Z","updated_at":"2026-12-01T09:30:00.123Z"}`},
		{"task event", wire.TaskEvent{ID: id1, TaskID: id2, ActorID: id1, Kind: "completed", OccurredAt: ts},
			`{"id":"11111111-1111-4111-8111-111111111111","task_id":"22222222-2222-4222-8222-222222222222",
			  "actor_id":"11111111-1111-4111-8111-111111111111","kind":"completed","occurrence_date":null,
			  "occurred_at":"2026-12-01T09:30:00.123Z"}`},
		{"saved filter", wire.SavedFilter{ID: id1, Name: "F", Where: "true", CreatedAt: ts, UpdatedAt: ts},
			`{"id":"11111111-1111-4111-8111-111111111111","name":"F","where":"true","position":null,
			  "created_at":"2026-12-01T09:30:00.123Z","updated_at":"2026-12-01T09:30:00.123Z"}`},
		{"filter validation", wire.FilterValidation{Valid: true}, `{"valid":true,"error":null}`},
		{"filter error", wire.FilterError{Kind: "syntax", Message: "m"}, `{"kind":"syntax","message":"m","position":null}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := json.Marshal(tc.v)
			require.NoError(t, err)
			assert.JSONEq(t, tc.want, string(got))
		})
	}
}

// A task's lists encode as [] when empty, never null, and every member of
// gray.tasks_computed but today is present.
func TestTaskEncodesEmptyListsAndEveryMember(t *testing.T) {
	got, err := json.Marshal(wire.Task{ID: id1, ProjectID: id2, CreatedBy: id1, CreatedAt: ts, UpdatedAt: ts})
	require.NoError(t, err)
	m := keys(t, got)
	assert.Equal(t, "[]", string(m["labels"]))
	assert.Equal(t, "[]", string(m["label_ids"]))
	for _, k := range []string{
		"id", "project_id", "project_name", "title", "description", "priority", "due_date", "display_due_date",
		"due_time", "ready_date", "ready_lead_days", "rrule", "repeat_mode", "overdue_mode", "completed_at",
		"labels", "label_ids", "is_overdue", "is_ready", "is_recurring", "is_expired", "parent_task_id",
		"assignee_id", "position", "created_by", "created_at", "updated_at", "short_id",
	} {
		assert.Contains(t, m, k)
	}
	assert.Len(t, m, 28)
	assert.NotContains(t, m, "today")
	assert.Equal(t, "null", string(m["due_date"]))

	due := mustDate(t, 2026, 12, 24)
	at := mustTime(t, 9, 0)
	got, err = json.Marshal(wire.Task{DueDate: &due, DueTime: &at, Labels: []string{"a"}, LabelIDs: []uuid.UUID{id1}})
	require.NoError(t, err)
	m = keys(t, got)
	assert.Equal(t, `"2026-12-24"`, string(m["due_date"]))
	assert.Equal(t, `"09:00"`, string(m["due_time"]))
	assert.Equal(t, `["a"]`, string(m["labels"]))
	assert.Equal(t, `["11111111-1111-4111-8111-111111111111"]`, string(m["label_ids"]))

	got, err = json.Marshal(wire.MoveResult{Task: wire.Task{ID: id1}})
	require.NoError(t, err)
	m = keys(t, got)
	assert.Equal(t, "[]", string(m["removed_labels"]))
	assert.Equal(t, "[]", string(keys(t, m["task"])["labels"]))
}

// A request body's unknown members are ignored: id, created_by and the like
// never reach a create or patch type.
func TestRequestTypesIgnoreUnknownMembers(t *testing.T) {
	body := []byte(`{"id":"` + id1.String() + `","created_by":"` + id1.String() + `","project_id":"` + id2.String() +
		`","author_id":"` + id1.String() + `","is_personal":false,"personal_project_id":"` + id2.String() + `",
		"name":"n","body":"b","display_name":"d"}`)

	var pc wire.ProjectCreate
	require.NoError(t, json.Unmarshal(body, &pc))
	assert.Equal(t, wire.ProjectCreate{Name: "n"}, pc)

	var pp wire.ProjectPatch
	require.NoError(t, json.Unmarshal(body, &pp))
	assert.Equal(t, wire.ProjectPatch{Name: wire.Some("n")}, pp)

	var lc wire.LabelCreate
	require.NoError(t, json.Unmarshal(body, &lc))
	assert.Equal(t, wire.LabelCreate{Name: "n"}, lc)

	var cc wire.CommentCreate
	require.NoError(t, json.Unmarshal(body, &cc))
	assert.Equal(t, wire.CommentCreate{Body: "b"}, cc)

	var up wire.UserPatch
	require.NoError(t, json.Unmarshal(body, &up))
	assert.Equal(t, wire.UserPatch{DisplayName: wire.Some("d")}, up)
}

// wire is imported by the command-line client, so it may import only the
// standard library and uuid: nothing from internal/, and so nothing that
// pulls in pgx or the Postgres parser. Checking direct imports is enough,
// since neither the standard library nor uuid imports either.
func TestWireImports(t *testing.T) {
	files, err := filepath.Glob("*.go")
	require.NoError(t, err)
	fset := token.NewFileSet()
	checked := 0
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		require.NoError(t, err)
		f, err := parser.ParseFile(fset, name, src, parser.ImportsOnly)
		require.NoError(t, err)
		for _, imp := range f.Imports {
			path, err := strconv.Unquote(imp.Path.Value)
			require.NoError(t, err)
			first, _, _ := strings.Cut(path, "/")
			stdlib := !strings.Contains(first, ".")
			assert.Truef(t, stdlib || path == "github.com/google/uuid",
				"%s imports %s: wire may import only the standard library and github.com/google/uuid", name, path)
			assert.NotEqualf(t, "database/sql", path, "%s imports database/sql", name)
		}
		checked++
	}
	assert.Positive(t, checked)
}
