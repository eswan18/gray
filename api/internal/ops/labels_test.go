package ops_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/ops"
	"github.com/eswan18/gray/api/internal/rules"
	"github.com/eswan18/gray/api/wire"
)

func labelNames(ls []wire.Label) []string {
	names := make([]string, len(ls))
	for i, l := range ls {
		names[i] = l.Name
	}
	return names
}

func TestLabelRoundTrip(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	project := e.personal(e.a)

	created, err := e.ops.CreateLabel(e.ctx, e.a, project, wire.LabelCreate{Name: "  urgent  "})
	require.NoError(t, err)
	assert.Equal(t, "urgent", created.Name)
	assert.Equal(t, project, created.ProjectID)
	assert.Equal(t, time.UTC, created.CreatedAt.Location())

	got, err := e.getLabel(e.a, created.ID)
	require.NoError(t, err)
	assert.Equal(t, created, got)

	list, err := e.ops.ListLabels(e.ctx, e.a, project, wire.ListParams{})
	require.NoError(t, err)
	assert.Equal(t, []wire.Label{created}, list)

	updated, err := e.ops.UpdateLabel(e.ctx, e.a, created.ID, wire.LabelPatch{Name: wire.Some("later")})
	require.NoError(t, err)
	assert.Equal(t, "later", updated.Name)
	assert.Equal(t, project, updated.ProjectID)
	assert.False(t, updated.UpdatedAt.Before(created.UpdatedAt))

	same, err := e.ops.UpdateLabel(e.ctx, e.a, created.ID, wire.LabelPatch{})
	require.NoError(t, err)
	assert.Equal(t, updated, same)

	deleted, err := e.ops.DeleteLabel(e.ctx, e.a, created.ID)
	require.NoError(t, err)
	assert.Equal(t, ops.DeletedLabel{ID: created.ID, Name: "later", Project: "Personal"}, deleted)
	_, err = e.getLabel(e.a, created.ID)
	requireNotFound(t, err)
	_, err = e.ops.UpdateLabel(e.ctx, e.a, created.ID, wire.LabelPatch{Name: wire.Some("x")})
	requireNotFound(t, err)
	deleted, err = e.ops.DeleteLabel(e.ctx, e.a, created.ID)
	requireNotFound(t, err)
	assert.Zero(t, deleted)
	list, err = e.ops.ListLabels(e.ctx, e.a, project, wire.ListParams{})
	require.NoError(t, err)
	assert.NotNil(t, list)
	assert.Empty(t, list)
	assert.Equal(t, 1, e.ownerCount(`SELECT count(*) FROM gray.labels WHERE id = $1 AND deleted_at IS NOT NULL`, created.ID))

	// A deleted label's name is free again.
	again, err := e.ops.CreateLabel(e.ctx, e.a, project, wire.LabelCreate{Name: "later"})
	require.NoError(t, err)
	assert.NotEqual(t, created.ID, again.ID)
}

func TestLabelIsolation(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	pa := e.personal(e.a)
	pb := e.personal(e.b)

	la, err := e.ops.CreateLabel(e.ctx, e.a, pa, wire.LabelCreate{Name: "A's"})
	require.NoError(t, err)

	_, err = e.getLabel(e.b, la.ID)
	requireNotFound(t, err)
	_, err = e.ops.UpdateLabel(e.ctx, e.b, la.ID, wire.LabelPatch{Name: wire.Some("B was here")})
	requireNotFound(t, err)
	_, err = e.ops.UpdateLabel(e.ctx, e.b, la.ID, wire.LabelPatch{})
	requireNotFound(t, err)
	deleted, err := e.ops.DeleteLabel(e.ctx, e.b, la.ID)
	requireNotFound(t, err)
	assert.Zero(t, deleted)

	// A's project is not found for B, whether listing or creating in it.
	_, err = e.ops.ListLabels(e.ctx, e.b, pa, wire.ListParams{})
	requireNotFound(t, err)
	_, err = e.ops.CreateLabel(e.ctx, e.b, pa, wire.LabelCreate{Name: "sneaky"})
	requireNotFound(t, err)
	_, err = e.ops.ListLabels(e.ctx, e.b, uuid.New(), wire.ListParams{})
	requireNotFound(t, err)

	// B's own list is unaffected by A's labels.
	list, err := e.ops.ListLabels(e.ctx, e.b, pb, wire.ListParams{})
	require.NoError(t, err)
	assert.Empty(t, list)

	// And A's label is untouched.
	got, err := e.getLabel(e.a, la.ID)
	require.NoError(t, err)
	assert.Equal(t, la, got)
	list, err = e.ops.ListLabels(e.ctx, e.a, pa, wire.ListParams{})
	require.NoError(t, err)
	assert.Equal(t, []wire.Label{la}, list)
	assert.Zero(t, e.ownerCount(`SELECT count(*) FROM gray.labels WHERE name = 'sneaky'`))
}

func TestLabelNames(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	project := e.personal(e.a)
	l, err := e.ops.CreateLabel(e.ctx, e.a, project, wire.LabelCreate{Name: "L"})
	require.NoError(t, err)

	for name, bad := range map[string]string{
		"empty": "", "blank": "   ", "long": strings.Repeat("x", 101), "NUL": "\x00", "invalid UTF-8": "a\xc3",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := e.ops.CreateLabel(e.ctx, e.a, project, wire.LabelCreate{Name: bad})
			requireField(t, err, "name")
			_, err = e.ops.UpdateLabel(e.ctx, e.a, l.ID, wire.LabelPatch{Name: wire.Some(bad)})
			requireField(t, err, "name")
		})
	}
	_, err = e.ops.UpdateLabel(e.ctx, e.a, l.ID, wire.LabelPatch{Name: wire.Null[string]()})
	requireField(t, err, "name", "null")

	got, err := e.ops.CreateLabel(e.ctx, e.a, project, wire.LabelCreate{Name: strings.Repeat("ü", 100)})
	require.NoError(t, err)
	assert.Equal(t, strings.Repeat("ü", 100), got.Name)

	// A name shaped like a date shortcut's body, such as the 3d of +3d, in
	// either case and with any number of digits, trimmed first (the shared
	// table is internal/dbtest's TestLabelNameRuleAgrees).
	for _, bad := range []string{"3d", "10W", " 1m ", "2Y", "0d", "12345d"} {
		_, err := e.ops.CreateLabel(e.ctx, e.a, project, wire.LabelCreate{Name: bad})
		ve := requireField(t, err, "name")
		assert.Equal(t, map[string][]string{"name": {rules.DateShortcutNameMessage}}, ve.Fields, "%q", bad)
		_, err = e.ops.UpdateLabel(e.ctx, e.a, l.ID, wire.LabelPatch{Name: wire.Some(bad)})
		ve = requireField(t, err, "name")
		assert.Equal(t, map[string][]string{"name": {rules.DateShortcutNameMessage}}, ve.Fields, "%q", bad)
	}
	for _, good := range []string{"+3d", "3 d", "3days", "3h", "d3"} {
		_, err := e.ops.CreateLabel(e.ctx, e.a, project, wire.LabelCreate{Name: good})
		require.NoError(t, err, "%q", good)
	}
	renamed, err := e.ops.UpdateLabel(e.ctx, e.a, l.ID, wire.LabelPatch{Name: wire.Some("y2k")})
	require.NoError(t, err)
	assert.Equal(t, "y2k", renamed.Name)
}

// A label's name is unique among its project's live labels ignoring case
// (migration 0014): a name that another live label of the project has, in
// any case, is refused on the field name with a message naming that label
// as it is spelled, in the same words whether the two are spelled alike or
// not.
func TestLabelNameInUse(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	project := e.personal(e.a)
	_, err := e.ops.CreateLabel(e.ctx, e.a, project, wire.LabelCreate{Name: "Dup"})
	require.NoError(t, err)
	taken := map[string][]string{"name": {`a label named "Dup" already exists in this project`}}

	for _, name := range []string{" Dup ", "dup", "DUP", "dUp"} {
		_, err = e.ops.CreateLabel(e.ctx, e.a, project, wire.LabelCreate{Name: name})
		ve := requireField(t, err, "name")
		assert.Equal(t, taken, ve.Fields, "%q", name)
		assert.Equal(t, "Invalid request", ve.Message)
	}

	other, err := e.ops.CreateLabel(e.ctx, e.a, project, wire.LabelCreate{Name: "other"})
	require.NoError(t, err)
	for _, name := range []string{"Dup", "dup", " DUP"} {
		_, err = e.ops.UpdateLabel(e.ctx, e.a, other.ID, wire.LabelPatch{Name: wire.Some(name)})
		ve := requireField(t, err, "name")
		assert.Equal(t, taken, ve.Fields, "%q", name)
	}

	// A label may be renamed to its own name in another case, or to itself.
	for _, name := range []string{"Other", "OTHER", "OTHER", "other"} {
		got, err := e.ops.UpdateLabel(e.ctx, e.a, other.ID, wire.LabelPatch{Name: wire.Some(name)})
		require.NoError(t, err, "%q", name)
		assert.Equal(t, name, got.Name)
	}

	// A deleted label's name, in any case, may be taken again.
	require.NoError(t, errOf(e.ops.DeleteLabel(e.ctx, e.a, other.ID)))
	again, err := e.ops.CreateLabel(e.ctx, e.a, project, wire.LabelCreate{Name: "OTHER"})
	require.NoError(t, err)
	assert.NotEqual(t, other.ID, again.ID)

	// The same name, in any case, in another project, or another user's, is
	// fine.
	p2, err := e.ops.CreateProject(e.ctx, e.a, wire.ProjectCreate{Name: "P2"})
	require.NoError(t, err)
	_, err = e.ops.CreateLabel(e.ctx, e.a, p2.ID, wire.LabelCreate{Name: "dup"})
	require.NoError(t, err)
	_, err = e.ops.CreateLabel(e.ctx, e.b, e.personal(e.b), wire.LabelCreate{Name: "DUP"})
	require.NoError(t, err)

	// Another user's project, or label, is not found, whatever its labels
	// are named: the check reads no label the caller cannot see.
	_, err = e.ops.CreateLabel(e.ctx, e.b, project, wire.LabelCreate{Name: "dup"})
	requireNotFound(t, err)
	_, err = e.ops.UpdateLabel(e.ctx, e.b, again.ID, wire.LabelPatch{Name: wire.Some("dup")})
	requireNotFound(t, err)

	// Nor is a deleted project's label in the way of anything: its project
	// is not found.
	gone, err := e.ops.CreateLabel(e.ctx, e.a, p2.ID, wire.LabelCreate{Name: "gone"})
	require.NoError(t, err)
	require.NoError(t, errOf(e.ops.DeleteProject(e.ctx, e.a, p2.ID)))
	_, err = e.ops.CreateLabel(e.ctx, e.a, p2.ID, wire.LabelCreate{Name: "DUP"})
	requireNotFound(t, err)
	_, err = e.ops.UpdateLabel(e.ctx, e.a, gone.ID, wire.LabelPatch{Name: wire.Some("DUP")})
	requireNotFound(t, err)
}

// The message names the label as it is spelled, quoted as Go quotes it, so
// that a name with a quote or a control character in it still reads as one
// name. Names fold as the live unique index folds them: Unicode's simple
// case folding, composed form, and runs of white space one space.
func TestLabelNameInUseQuotesTheName(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	project := e.personal(e.a)
	for _, name := range []string{`say "hi"`, "tab\there", "Stra\U000000DFe", "Caf\U000000E9"} {
		_, err := e.ops.CreateLabel(e.ctx, e.a, project, wire.LabelCreate{Name: name})
		require.NoError(t, err)
	}
	for typed, existing := range map[string]string{
		`SAY "HI"`:            `say "hi"`,
		"TAB\tHERE":           "tab\there",
		"tab \U00003000 here": "tab\there",       // a run of white space is one space
		"STRA\U00001E9EE":     "Stra\U000000DFe", // capital sharp s folds to sharp s
		"stra\U000000DFe":     "Stra\U000000DFe",
		"CAFE\U00000301":      "Caf\U000000E9", // an accent typed as a combining mark
	} {
		_, err := e.ops.CreateLabel(e.ctx, e.a, project, wire.LabelCreate{Name: typed})
		ve := requireField(t, err, "name")
		assert.Equal(t, map[string][]string{"name": {fmt.Sprintf("a label named %q already exists in this project", existing)}},
			ve.Fields, "%q", typed)
	}
	// Simple folding only: STRASSE is not Straße, nor İ i.
	for _, name := range []string{"STRASSE", "\U00000130", "i"} {
		_, err := e.ops.CreateLabel(e.ctx, e.a, project, wire.LabelCreate{Name: name})
		require.NoError(t, err, "%q", name)
	}
}

// The trap: a live task_labels row pointing at a deleted label is invisible
// in gray.tasks_computed but still pins its task to the project, so deleting
// a label must retire its links in the same transaction.
func TestDeletingALabelRemovesItFromTasks(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	project := e.personal(e.a)

	doomed, err := e.ops.CreateLabel(e.ctx, e.a, project, wire.LabelCreate{Name: "doomed"})
	require.NoError(t, err)
	kept, err := e.ops.CreateLabel(e.ctx, e.a, project, wire.LabelCreate{Name: "kept"})
	require.NoError(t, err)
	t1 := e.seedTask(e.a, project, "one")
	t2 := e.seedTask(e.a, project, "two")
	e.attachLabel(e.a, t1, doomed.ID, project)
	e.attachLabel(e.a, t1, kept.ID, project)
	e.attachLabel(e.a, t2, doomed.ID, project)
	// A link already taken off is not counted again.
	t3 := e.seedTask(e.a, project, "three")
	e.attachLabel(e.a, t3, doomed.ID, project)
	_, err = e.ops.SetTaskLabels(e.ctx, e.a, t3.String(), nil)
	require.NoError(t, err)
	// Nor is the link of a task deleted since, which keeps its links: the
	// label is taken off it too, but it is no task the label came off.
	t4 := e.seedTask(e.a, project, "four")
	e.attachLabel(e.a, t4, doomed.ID, project)
	_, err = e.ops.DeleteTask(e.ctx, e.a, t4.String())
	require.NoError(t, err)

	names, ids := e.taskLabels(e.a, t1)
	assert.Equal(t, []string{"doomed", "kept"}, names)
	assert.Equal(t, []uuid.UUID{doomed.ID, kept.ID}, ids)

	// The delete reports the label, its project and the tasks it came off.
	deleted, err := e.ops.DeleteLabel(e.ctx, e.a, doomed.ID)
	require.NoError(t, err)
	assert.Equal(t, ops.DeletedLabel{ID: doomed.ID, Name: "doomed", Project: "Personal", Tasks: 2}, deleted)

	names, ids = e.taskLabels(e.a, t1)
	assert.Equal(t, []string{"kept"}, names)
	assert.Equal(t, []uuid.UUID{kept.ID}, ids)
	names, ids = e.taskLabels(e.a, t2)
	assert.Empty(t, names)
	assert.Empty(t, ids)

	// No live link to the deleted label remains, read as the owner, which
	// sees every row; the other label's link is untouched.
	assert.Zero(t, e.ownerCount(`SELECT count(*) FROM gray.task_labels WHERE label_id = $1 AND deleted_at IS NULL`, doomed.ID))
	assert.Equal(t, 4, e.ownerCount(`SELECT count(*) FROM gray.task_labels WHERE label_id = $1 AND deleted_at IS NOT NULL`, doomed.ID))
	assert.Equal(t, 1, e.ownerCount(`SELECT count(*) FROM gray.task_labels WHERE label_id = $1 AND deleted_at IS NULL`, kept.ID))

	// So t2, which now has no live label, can move to another project.
	p2, err := e.ops.CreateProject(e.ctx, e.a, wire.ProjectCreate{Name: "P2"})
	require.NoError(t, err)
	e.asUser(e.a, func(tx pgx.Tx) error {
		_, err := tx.Exec(e.ctx, `UPDATE gray.tasks SET project_id = $1 WHERE id = $2`, p2.ID, t2)
		return err
	})
}

// A request body is decoded into LabelPatch, which has only a name: a
// project_id member is ignored, and a label never changes project.
func TestLabelIgnoresOtherMembers(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	project := e.personal(e.a)
	other, err := e.ops.CreateProject(e.ctx, e.a, wire.ProjectCreate{Name: "Other"})
	require.NoError(t, err)

	body := `{"id":"` + uuid.NewString() + `","project_id":"` + other.ID.String() + `","name":"N",
		"created_at":"2000-01-01T00:00:00Z","deleted_at":"2000-01-01T00:00:00Z"}`
	var create wire.LabelCreate
	require.NoError(t, json.Unmarshal([]byte(body), &create))
	l, err := e.ops.CreateLabel(e.ctx, e.a, project, create)
	require.NoError(t, err)
	assert.Equal(t, project, l.ProjectID)

	var patch wire.LabelPatch
	require.NoError(t, json.Unmarshal([]byte(strings.Replace(body, `"N"`, `"M"`, 1)), &patch))
	got, err := e.ops.UpdateLabel(e.ctx, e.a, l.ID, patch)
	require.NoError(t, err)
	assert.Equal(t, project, got.ProjectID)
	assert.Equal(t, l.CreatedAt, got.CreatedAt)
	assert.Equal(t, 1, e.ownerCount(`
		SELECT count(*) FROM gray.labels WHERE id = $1 AND project_id = $2 AND name = 'M' AND deleted_at IS NULL`,
		l.ID, project))
}
