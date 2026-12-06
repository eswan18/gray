package ops

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/eswan18/gray/api/internal/store"
	"github.com/eswan18/gray/api/internal/webwire"
	"github.com/eswan18/gray/api/wire"
)

// homeLimit is the most tasks a home section lists (web design 5).
const homeLimit = 50

// Home is GET /api/internal/home, the web app's home screen, the Overview
// (web design 5 and 8.2): the four sections of store.HomeSections that are
// not a project's alone, in order, each with its rule as SQL, how many
// tasks it holds and the first homeLimit of them, and Coming up's days;
// each project's open count (web phase 2 design 10.1); and whether the
// account has ever had a task (web design 5, "A first visit"). It is the
// web app's own, not the public API.
//
// As a task list does (ListTasks), it first rolls the caller's overdue
// tasks forward in a short transaction of its own, which commits; then it
// reads every section, and the counts, in a second, ordinary transaction
// as the user, so that both describe the same moment. A project that holds
// an open task proves the account has had one, so only when none does is
// the store asked (store.EverHadTask), in the same transaction: the home of
// an account with an open task sends no statement more for it. There is no
// filter, so it takes no filter turn and runs no role switch, and nothing
// caps the matches: the rules are the server's constants, not a user's
// text, and each section's tasks are capped by homeLimit.
func (o *Ops) Home(ctx context.Context, userID uuid.UUID) (webwire.Home, error) {
	if err := o.rollForHome(ctx, userID); err != nil {
		return webwire.Home{}, o.fail(ctx, "home", err)
	}
	var home webwire.Home
	err := o.pool.WithUser(ctx, userID, func(tx pgx.Tx) error {
		// Read in this transaction, so that Today is the date the sections
		// were read with: both are the transaction's now() in the caller's
		// zone.
		me, err := store.GetMe(ctx, tx)
		if err != nil {
			return err
		}
		rows, days, err := store.HomeTasks(ctx, tx, homeLimit, nil)
		if err != nil {
			return err
		}
		counts, err := store.OpenCounts(ctx, tx)
		if err != nil {
			return err
		}
		home = buildHome(me.Today, rows, days, counts)
		home.EverHadTask = len(counts) > 0
		if !home.EverHadTask {
			home.EverHadTask, err = store.EverHadTask(ctx, tx)
		}
		return err
	})
	if err != nil {
		return webwire.Home{}, o.fail(ctx, "home", err)
	}
	return home, nil
}

// ProjectHome is GET /api/internal/projects/{id}/home, a project's home
// screen (web phase 2 design 10.2): the Overview's sections, each holding
// the project's tasks alone, and Later, which holds the project's other
// open tasks, so that the five hold every one. It is composed as Home is:
// the roll in a transaction of its own, then, in a second, the project and
// its sections. A project the caller cannot see, because it never was, is
// another user's or was deleted, is NOT_FOUND, as GET /projects/{id} is:
// row-level security decides. The roll is made first all the same.
func (o *Ops) ProjectHome(ctx context.Context, userID, projectID uuid.UUID) (webwire.ProjectHome, error) {
	if err := o.rollForHome(ctx, userID); err != nil {
		return webwire.ProjectHome{}, o.fail(ctx, "project home", err)
	}
	var home webwire.ProjectHome
	err := o.pool.WithUser(ctx, userID, func(tx pgx.Tx) error {
		me, err := store.GetMe(ctx, tx)
		if err != nil {
			return err
		}
		project, err := store.GetProject(ctx, tx, projectID)
		if err != nil {
			return err
		}
		rows, days, err := store.HomeTasks(ctx, tx, homeLimit, &projectID)
		if err != nil {
			return err
		}
		home = webwire.ProjectHome{Today: me.Today, Project: project, Sections: buildSections(true, rows, days)}
		return nil
	})
	if err != nil {
		return webwire.ProjectHome{}, o.fail(ctx, "project home", err)
	}
	return home, nil
}

// rollForHome rolls the caller's overdue tasks forward, in a transaction of
// its own, which commits before a home is read.
func (o *Ops) rollForHome(ctx context.Context, userID uuid.UUID) error {
	return o.pool.WithUser(ctx, userID, func(tx pgx.Tx) error {
		me, err := store.GetMe(ctx, tx)
		if err != nil {
			return err
		}
		_, err = o.roll(ctx, tx, me.Today)
		return err
	})
}

// buildHome is the Overview's home: its sections (buildSections) and the
// open counts, [] when there are none.
func buildHome(today wire.Date, rows []store.HomeRow, days []store.HomeDay, counts []store.ProjectOpenCount) webwire.Home {
	h := webwire.Home{Today: today, Sections: buildSections(false, rows, days), OpenCounts: []webwire.OpenCount{}}
	for _, c := range counts {
		h.OpenCounts = append(h.OpenCounts, webwire.OpenCount{ProjectID: c.ProjectID, Count: c.Count})
	}
	return h
}

// buildSections lays rows out as the screen's sections: every section
// present, in store.HomeSections' order, an empty one with Count 0, and
// days on the section grouped by day; a project's home's when project, else
// the Overview's, without the sections that are a project's alone. Those
// come last in store.HomeSections, so a row's section, its index there, is
// its index here too.
func buildSections(project bool, rows []store.HomeRow, days []store.HomeDay) []webwire.HomeSection {
	var sections []webwire.HomeSection
	for _, s := range store.HomeSections {
		if s.ProjectOnly && !project {
			continue
		}
		section := webwire.HomeSection{Key: s.Key, Name: s.Name, SQL: s.SQL, Limit: homeLimit,
			HideWhenEmpty: s.HideWhenEmpty, GroupByDay: s.GroupByDay,
			Tasks: []wire.Task{}, Days: []webwire.HomeDay{}}
		if s.GroupByDay {
			for _, d := range days {
				section.Days = append(section.Days, webwire.HomeDay{Date: d.Date, Count: d.Count})
			}
		}
		sections = append(sections, section)
	}
	for _, r := range rows {
		s := &sections[r.Section]
		s.Count = r.SectionCount
		s.Tasks = append(s.Tasks, r.Task)
	}
	return sections
}
