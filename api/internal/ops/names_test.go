package ops_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/ops"
	"github.com/eswan18/gray/api/wire"
)

// softDelete soft-deletes a row of a table of gray as user, through gray_app.
func (e *env) softDelete(user uuid.UUID, table string, id uuid.UUID) {
	e.t.Helper()
	e.asUser(user, func(tx pgx.Tx) error {
		tag, err := tx.Exec(e.ctx, `UPDATE gray.`+table+` SET deleted_at = now() WHERE id = $1`, id)
		if err == nil && tag.RowsAffected() != 1 {
			e.t.Fatalf("softDelete %s: %d rows", table, tag.RowsAffected())
		}
		return err
	})
}

// labelIDs are the ids of ls, in order.
func labelIDs(ls []wire.Label) []uuid.UUID {
	ids := make([]uuid.UUID, len(ls))
	for i, l := range ls {
		ids[i] = l.ID
	}
	return ids
}

// A project is found by name, ignoring case, or by its full id, among the
// caller's live projects only: another user's is never found, by either.
func TestResolveProject(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	work := e.newProject(e.a, "Work")
	theirs := e.newProject(e.b, "Work")
	secret := e.newProject(e.b, "Secret")

	for _, given := range []string{"Work", " work\t", "WORK", work.String(), strings.ToUpper(hex(work))} {
		p, err := e.ops.ResolveProject(e.ctx, e.a, given)
		require.NoError(t, err, given)
		assert.Equal(t, work, p.ID, given)
		assert.Equal(t, "Work", p.Name)
		assert.False(t, p.IsPersonal)
	}
	p, err := e.ops.ResolveProject(e.ctx, e.a, "personal")
	require.NoError(t, err)
	assert.Equal(t, e.personal(e.a), p.ID)
	assert.True(t, p.IsPersonal)

	// Another user's project, by its name or its id, is none of A's.
	_, err = e.ops.ResolveProject(e.ctx, e.a, "Secret")
	f := requireField(t, err, "project")
	assert.Equal(t, []string{`no project is named "Secret"`}, f.Fields["project"])
	for _, id := range []uuid.UUID{secret, theirs, e.personal(e.b)} {
		_, err = e.ops.ResolveProject(e.ctx, e.a, id.String())
		f = requireField(t, err, "project")
		assert.Equal(t, []string{"no project has the id " + id.String()}, f.Fields["project"])
	}
	// B's own resolve finds B's Work, not A's.
	p, err = e.ops.ResolveProject(e.ctx, e.b, "work")
	require.NoError(t, err)
	assert.Equal(t, theirs, p.ID)

	// Two of A's named alike, in any case: each is listed, by id, in the
	// order made, and either is found by its id.
	again := e.newProject(e.a, "WORK")
	_, err = e.ops.ResolveProject(e.ctx, e.a, "work")
	f = requireField(t, err, "project")
	assert.Equal(t, "That name matches more than one project", f.Message)
	assert.Equal(t, []string{"that name matches 2 projects; give the id:", work.String() + ` "Work"`, again.String() + ` "WORK"`},
		f.Fields["project"])
	p, err = e.ops.ResolveProject(e.ctx, e.a, again.String())
	require.NoError(t, err)
	assert.Equal(t, again, p.ID)

	// A deleted project is found by neither.
	e.softDelete(e.a, "projects", again)
	p, err = e.ops.ResolveProject(e.ctx, e.a, "work")
	require.NoError(t, err)
	assert.Equal(t, work, p.ID)
	_, err = e.ops.ResolveProject(e.ctx, e.a, again.String())
	requireField(t, err, "project", "no project has the id")
}

// Labels are found within one project only, in the order given, each once;
// every name that finds none, or several, is reported together.
func TestResolveLabels(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	work := e.newProject(e.a, "Work")
	errand := e.label(e.a, work, "errand")
	home := e.label(e.a, work, "Home")
	personal := e.label(e.a, e.personal(e.a), "chores")
	sameName := e.label(e.a, e.personal(e.a), "errand")
	theirProject := e.newProject(e.b, "Theirs")
	theirs := e.label(e.b, theirProject, "errand")

	got, err := e.ops.ResolveLabels(e.ctx, e.a, work, []string{"HOME", errand.ID.String(), " Errand ", home.ID.String()})
	require.NoError(t, err)
	assert.Equal(t, []wire.Label{home, errand}, got, "in the order given, each once")

	got, err = e.ops.ResolveLabels(e.ctx, e.a, work, nil)
	require.NoError(t, err)
	assert.NotNil(t, got)
	assert.Empty(t, got)

	// The same name in A's other project, a label of that project by id or
	// by name, B's label by id: none is a label of this project.
	got, err = e.ops.ResolveLabels(e.ctx, e.a, e.personal(e.a), []string{"errand"})
	require.NoError(t, err)
	assert.Equal(t, []uuid.UUID{sameName.ID}, labelIDs(got))
	_, err = e.ops.ResolveLabels(e.ctx, e.a, work, []string{"errand", personal.ID.String(), "chores", "nope",
		theirs.ID.String(), "nope"})
	f := requireField(t, err, "labels")
	assert.Equal(t, "Invalid request", f.Message)
	assert.Equal(t, []string{
		"no label of the project has the id " + personal.ID.String(),
		`no label of the project is named "chores"`,
		`no label of the project is named "nope"`,
		"no label of the project has the id " + theirs.ID.String(),
	}, f.Fields["labels"])

	// Two labels of one project cannot differ only in case (migration
	// 0014), so a name in any case finds the one label.
	got, err = e.ops.ResolveLabels(e.ctx, e.a, work, []string{"ERRAND"})
	require.NoError(t, err)
	assert.Equal(t, []uuid.UUID{errand.ID}, labelIDs(got))
	upper := e.label(e.a, work, "zebra crossing")
	got, err = e.ops.ResolveLabels(e.ctx, e.a, work, []string{upper.ID.String(), errand.ID.String()})
	require.NoError(t, err)
	assert.Equal(t, []uuid.UUID{upper.ID, errand.ID}, labelIDs(got))

	// A deleted label is not found.
	e.softDelete(e.a, "labels", upper.ID)
	_, err = e.ops.ResolveLabels(e.ctx, e.a, work, []string{"Zebra Crossing"})
	f = requireField(t, err, "labels")
	assert.Equal(t, []string{`no label of the project is named "Zebra Crossing"`}, f.Fields["labels"])
	got, err = e.ops.ResolveLabels(e.ctx, e.a, work, []string{"Errand"})
	require.NoError(t, err)
	assert.Equal(t, []uuid.UUID{errand.ID}, labelIDs(got))

	// More than a task may have is refused before anything is looked up,
	// even for a project the caller cannot see; an id given twice counts
	// twice.
	many := make([]string, ops.MaxLabelsPerTask+1)
	for i := range many {
		many[i] = errand.ID.String()
	}
	for _, project := range []uuid.UUID{work, theirProject} {
		_, err = e.ops.ResolveLabels(e.ctx, e.a, project, many)
		f = requireField(t, err, "labels")
		assert.Equal(t, []string{fmt.Sprintf("a task may have at most %d labels", ops.MaxLabelsPerTask)}, f.Fields["labels"])
	}
	got, err = e.ops.ResolveLabels(e.ctx, e.a, work, many[:ops.MaxLabelsPerTask])
	require.NoError(t, err)
	assert.Equal(t, []uuid.UUID{errand.ID}, labelIDs(got))

	// A project the caller cannot see, or a deleted one, is not found, as
	// the store answers it, whatever is asked of it.
	for _, names := range [][]string{nil, {"errand"}, {theirs.ID.String()}} {
		_, err = e.ops.ResolveLabels(e.ctx, e.a, theirProject, names)
		requireNotFound(t, err)
	}
	_, err = e.ops.ResolveLabels(e.ctx, e.b, work, []string{errand.ID.String()})
	requireNotFound(t, err)
	e.softDelete(e.a, "projects", work)
	_, err = e.ops.ResolveLabels(e.ctx, e.a, work, []string{"errand"})
	requireNotFound(t, err)
}

// A saved filter is the caller's own: found by name or id, never another
// user's.
func TestResolveFilter(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	save := func(user uuid.UUID, name string) wire.SavedFilter {
		t.Helper()
		f, err := e.ops.CreateFilter(e.ctx, user, wire.FilterCreate{Name: name, Where: "priority = 1"})
		require.NoError(t, err)
		return f
	}
	urgent := save(e.a, "Urgent")
	mine := save(e.b, "Mine")
	theirs := save(e.b, "Urgent")

	for _, given := range []string{"urgent", "  URGENT ", urgent.ID.String()} {
		got, err := e.ops.ResolveFilter(e.ctx, e.a, given)
		require.NoError(t, err, given)
		assert.Equal(t, urgent, got, given)
	}
	_, err := e.ops.ResolveFilter(e.ctx, e.a, "Mine")
	f := requireField(t, err, "filter")
	assert.Equal(t, []string{`no saved filter is named "Mine"`}, f.Fields["filter"])
	for _, id := range []uuid.UUID{mine.ID, theirs.ID} {
		_, err = e.ops.ResolveFilter(e.ctx, e.a, id.String())
		f = requireField(t, err, "filter")
		assert.Equal(t, []string{"no saved filter has the id " + id.String()}, f.Fields["filter"])
	}
	got, err := e.ops.ResolveFilter(e.ctx, e.b, "urgent")
	require.NoError(t, err)
	assert.Equal(t, theirs.ID, got.ID)

	upper := save(e.a, "URGENT")
	_, err = e.ops.ResolveFilter(e.ctx, e.a, "urgent")
	f = requireField(t, err, "filter")
	assert.Equal(t, "That name matches more than one saved filter", f.Message)
	assert.Equal(t, []string{"that name matches 2 saved filters; give the id:",
		urgent.ID.String() + ` "Urgent"`, upper.ID.String() + ` "URGENT"`}, f.Fields["filter"])

	e.softDelete(e.a, "filters", urgent.ID)
	got, err = e.ops.ResolveFilter(e.ctx, e.a, "urgent")
	require.NoError(t, err)
	assert.Equal(t, upper.ID, got.ID)
	_, err = e.ops.ResolveFilter(e.ctx, e.a, urgent.ID.String())
	requireField(t, err, "filter", "no saved filter has the id")
}

// Every page of a list is read, however many there are: with pages of two,
// the last of five is found, and two alike on different pages are both
// listed. Not parallel: the page size is the package's (SetNamePageSize).
func TestResolveReadsEveryPage(t *testing.T) {
	ops.SetNamePageSize(t, 2)
	e := newEnv(t)

	first := e.newProject(e.a, "Twin")
	for i := range 2 {
		e.newProject(e.a, fmt.Sprintf("p%d", i))
	}
	second := e.newProject(e.a, "twin")
	last := e.newProject(e.a, "Last")
	p, err := e.ops.ResolveProject(e.ctx, e.a, "last")
	require.NoError(t, err)
	assert.Equal(t, last, p.ID)
	_, err = e.ops.ResolveProject(e.ctx, e.a, "TWIN")
	f := requireField(t, err, "project")
	assert.Equal(t, []string{"that name matches 2 projects; give the id:", first.String() + ` "Twin"`, second.String() + ` "twin"`},
		f.Fields["project"])

	var made []wire.Label
	for i := range 5 {
		made = append(made, e.label(e.a, last, fmt.Sprintf("l%d", i)))
	}
	got, err := e.ops.ResolveLabels(e.ctx, e.a, last, []string{"L4", "l0", made[2].ID.String()})
	require.NoError(t, err)
	assert.Equal(t, []uuid.UUID{made[4].ID, made[0].ID, made[2].ID}, labelIDs(got))

	var filters []wire.SavedFilter
	for i := range 4 {
		f, err := e.ops.CreateFilter(e.ctx, e.a, wire.FilterCreate{Name: fmt.Sprintf("f%d", i), Where: "priority = 1"})
		require.NoError(t, err)
		filters = append(filters, f)
	}
	sf, err := e.ops.ResolveFilter(e.ctx, e.a, "F3")
	require.NoError(t, err)
	assert.Equal(t, filters[3].ID, sf.ID)
	_, err = e.ops.ResolveFilter(e.ctx, e.a, "f4")
	requireField(t, err, "filter", `no saved filter is named "f4"`)
}
