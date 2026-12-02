package ops

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/eswan18/gray/api/internal/rules"
	"github.com/eswan18/gray/api/internal/store"
	"github.com/eswan18/gray/api/wire"
)

// Limits on one roll-forward, so that one request cannot do unbounded work:
// it moves at most rollMax tasks, and looks at most at rollLookMax, a page
// of rollPage at a time. A task it looks at and cannot move, because its
// rule has no occurrence left, counts against rollLookMax but not rollMax,
// so such tasks cannot stop the others from moving unless there are more
// than rollLookMax - rollMax of them. What is left moves on the next call.
const (
	rollMax     = 200
	rollLookMax = 1000
	rollPage    = 200
)

// rollBudget is how long one roll-forward may spend searching rules. It is
// checked before each search but the first, so every roll moves something
// when something can move; when it runs out, the moves found so far are
// applied and the rest wait for the next roll. Together with the bound on
// each search (rules.FirstOnOrAfter) it bounds a roll's work.
//
// Only the searches count against it, not the time spent waiting for the
// database between them: that is bounded by rollLookMax and rollMax and by
// the transaction's statement timeout. When the database's time counted, a
// slow first page (over 100 ms on a busy CI runner) used up the budget
// before the second search, so every roll moved one task.
const rollBudget = 100 * time.Millisecond

// RollOverdue rolls the caller's overdue bump_next tasks forward (design
// section 8.4) and returns how many it moved: each incomplete, live task in
// a live project whose due date is before the caller's today moves to the
// first occurrence of its rule on or after today, with one skipped event
// for the occurrence it was due on. A task whose rule has no such
// occurrence, or which another transaction holds, is left as it is. It is
// safe to run concurrently and repeatedly. ListTasks and GetTask do the same
// first, in their own transactions.
func (o *Ops) RollOverdue(ctx context.Context, userID uuid.UUID) (int, error) {
	var n int
	err := o.pool.WithUser(ctx, userID, func(tx pgx.Tx) error {
		me, err := store.GetMe(ctx, tx)
		if err != nil {
			return err
		}
		// TODO(#2): in a shared project, the caller's today decides when
		// the other members' tasks are overdue; settle this with sharing.
		n, err = o.roll(ctx, tx, me.Today)
		return err
	})
	if err != nil {
		return 0, o.fail(ctx, "roll overdue", err)
	}
	return n, nil
}

// roll is RollOverdue inside tx, with today the caller's today as the
// database gives it (TODO(#2): the caller's, even for another member's task
// in a shared project). A task whose rule cannot be read is skipped, not an
// error, so that one bad row cannot stop a list. It locks only the tasks it
// moves (store.RollForward); one whose rule has ended is not even read
// (store.OverdueToRoll).
func (o *Ops) roll(ctx context.Context, tx pgx.Tx, today wire.Date) (int, error) {
	budget := o.rollBudget
	if budget == 0 {
		budget = rollBudget
	}
	search := o.rollSearch
	if search == nil {
		search = rules.FirstOnOrAfter
	}
	// spent is the time the searches have taken so far.
	var spent time.Duration

	rolled, looked, searched := 0, 0, 0
	outOfTime := false
	var after *store.OverdueTask
	for !outOfTime && rolled < rollMax && looked < rollLookMax {
		limit := min(rollPage, rollLookMax-looked)
		page, err := store.OverdueToRoll(ctx, tx, today, after, limit)
		if err != nil {
			return rolled, err
		}
		looked += len(page)
		var moves []store.Move
		for _, t := range page {
			if rolled+len(moves) >= rollMax {
				break
			}
			if searched > 0 && spent >= budget {
				outOfTime = true
				break
			}
			searched++
			start := time.Now()
			next, ok, err := search(t.RRule, t.DueDate.Time(), today.Time())
			spent += time.Since(start)
			if err != nil {
				o.logger().DebugContext(ctx, "ops: an overdue task's rule cannot be read", "task_id", t.ID)
				continue
			}
			if !ok || !next.After(t.DueDate.Time()) {
				continue
			}
			to, err := wire.NewDate(next.Date())
			if err != nil {
				continue
			}
			moves = append(moves, store.Move{TaskID: t.ID, From: t.DueDate, To: to})
		}
		n, err := store.RollForward(ctx, tx, moves)
		if err != nil {
			return rolled, err
		}
		rolled += n
		if len(page) < limit {
			break
		}
		after = &page[len(page)-1]
	}
	return rolled, nil
}
