package ops

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/store"
	"github.com/eswan18/gray/api/internal/webwire"
	"github.com/eswan18/gray/api/wire"
)

// The home takes no filter turn: with the caller's one turn held, Home
// still answers. Were it to wait for the turn it would be BUSY after the
// limiter's 2 seconds; the 30-second context only bounds a hang. Nor does a
// project's home.
func TestHomeTakesNoFilterTurn(t *testing.T) {
	t.Parallel()
	env := newOpsEnv(t)
	release, err := env.o.limiter().acquire(context.Background(), env.a)
	require.NoError(t, err)
	defer release()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_, err = env.o.Home(ctx, env.a)
	require.NoError(t, err)
	me, err := env.o.Me(ctx, env.a)
	require.NoError(t, err)
	_, err = env.o.ProjectHome(ctx, env.a, me.PersonalProjectID)
	require.NoError(t, err)
}

// store.HomeSections' ProjectOnly sections come last, so that a section's
// number in either statement is its index in HomeSections, and in the
// sections either home lays out.
func TestProjectOnlySectionsComeLast(t *testing.T) {
	seen := false
	for _, s := range store.HomeSections {
		if s.ProjectOnly {
			seen = true
			continue
		}
		assert.False(t, seen, "%s, for every home, comes after a section for a project's alone", s.Key)
	}
	assert.True(t, seen, "no section is a project's home's alone")
}

// buildSections lays rows out as the screen's sections: every section
// present, in store.HomeSections' order, an empty one with Count 0 and no
// null array, each row in the section its number names, and the days on
// the section grouped by day alone; the Overview's four sections, or a
// project's five. buildHome sends the open counts as the store read them,
// [] when there are none.
func TestBuildSections(t *testing.T) {
	d := func(day int) wire.Date {
		date, err := wire.NewDate(2026, 12, day)
		require.NoError(t, err)
		return date
	}
	task := func(title string) wire.Task { return wire.Task{ID: uuid.New(), Title: title} }
	overdue, soon, later := task("overdue"), task("soon"), task("later")
	rows := []store.HomeRow{
		{Section: 0, SectionCount: 3, Task: overdue},
		{Section: 2, SectionCount: 2, Task: soon},
		{Section: 4, SectionCount: 7, Task: later},
	}
	days := []store.HomeDay{{Date: d(7), Count: 1}, {Date: d(9), Count: 1}}

	project := buildSections(true, rows, days)
	require.Len(t, project, 5)
	for i, s := range project {
		assert.Equal(t, store.HomeSections[i].Key, s.Key)
		assert.Equal(t, store.HomeSections[i].SQL, s.SQL)
		assert.Equal(t, homeLimit, s.Limit, s.Key)
		assert.NotNil(t, s.Tasks, s.Key)
		assert.NotNil(t, s.Days, s.Key)
	}
	assert.Equal(t, 3, project[0].Count)
	assert.Equal(t, []wire.Task{overdue}, project[0].Tasks)
	assert.Zero(t, project[1].Count)
	assert.Equal(t, "coming_up", project[2].Key)
	assert.Equal(t, 2, project[2].Count)
	assert.Equal(t, []wire.Task{soon}, project[2].Tasks)
	assert.Equal(t, []webwire.HomeDay{{Date: d(7), Count: 1}, {Date: d(9), Count: 1}}, project[2].Days)
	assert.Equal(t, "ready", project[3].Key)
	assert.Zero(t, project[3].Count)
	assert.Equal(t, "later", project[4].Key)
	assert.Equal(t, 7, project[4].Count)
	assert.Equal(t, []wire.Task{later}, project[4].Tasks)
	assert.True(t, project[4].HideWhenEmpty)
	assert.False(t, project[4].GroupByDay)
	for _, i := range []int{0, 1, 3, 4} {
		assert.Equal(t, []webwire.HomeDay{}, project[i].Days, project[i].Key)
	}

	overview := buildSections(false, rows[:2], days)
	require.Len(t, overview, 4)
	assert.Equal(t, project[:4], overview, "the Overview's sections are a project's but Later")

	today := d(5)
	home := buildHome(today, rows[:2], days, nil)
	assert.Equal(t, today, home.Today)
	assert.Equal(t, overview, home.Sections)
	assert.Equal(t, []webwire.OpenCount{}, home.OpenCounts)
	p := uuid.New()
	home = buildHome(today, nil, nil, []store.ProjectOpenCount{{ProjectID: p, Count: 4}})
	assert.Equal(t, []webwire.OpenCount{{ProjectID: p, Count: 4}}, home.OpenCounts)
}
