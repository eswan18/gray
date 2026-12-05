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

// Home is GET /api/internal/home, the web app's home screen (web design 5
// and 8.2): the four sections of store.HomeSections, in order, each with
// its rule as SQL, how many tasks it holds and the first homeLimit of
// them, and Coming up's days. It is the web app's own, not the public API.
//
// As a task list does (ListTasks), it first rolls the caller's overdue
// tasks forward in a short transaction of its own, which commits; then one
// statement reads every section in a second, ordinary transaction as the
// user. There is no filter, so it takes no filter turn and runs no role
// switch, and nothing caps the matches: the rules are the server's
// constants, not a user's text, and each section's tasks are capped by
// homeLimit.
func (o *Ops) Home(ctx context.Context, userID uuid.UUID) (webwire.Home, error) {
	err := o.pool.WithUser(ctx, userID, func(tx pgx.Tx) error {
		me, err := store.GetMe(ctx, tx)
		if err != nil {
			return err
		}
		_, err = o.roll(ctx, tx, me.Today)
		return err
	})
	if err != nil {
		return webwire.Home{}, o.fail(ctx, "home", err)
	}
	var home webwire.Home
	err = o.pool.WithUser(ctx, userID, func(tx pgx.Tx) error {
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
		home = buildHome(me.Today, rows, days)
		return nil
	})
	if err != nil {
		return webwire.Home{}, o.fail(ctx, "home", err)
	}
	return home, nil
}

// buildHome lays rows out as the screen's sections: every section present,
// in store.HomeSections' order, an empty one with Count 0, and days on the
// section grouped by day.
func buildHome(today wire.Date, rows []store.HomeRow, days []store.HomeDay) webwire.Home {
	h := webwire.Home{Today: today, Sections: make([]webwire.HomeSection, len(store.HomeSections)),
		OpenCounts: []webwire.OpenCount{}}
	for i, s := range store.HomeSections {
		h.Sections[i] = webwire.HomeSection{Key: s.Key, Name: s.Name, SQL: s.SQL, Limit: homeLimit,
			HideWhenEmpty: s.HideWhenEmpty, GroupByDay: s.GroupByDay,
			Tasks: []wire.Task{}, Days: []webwire.HomeDay{}}
		if s.GroupByDay {
			for _, d := range days {
				h.Sections[i].Days = append(h.Sections[i].Days, webwire.HomeDay{Date: d.Date, Count: d.Count})
			}
		}
	}
	for _, r := range rows {
		s := &h.Sections[r.Section]
		s.Count = r.SectionCount
		s.Tasks = append(s.Tasks, r.Task)
	}
	return h
}
