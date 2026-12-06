package ops

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/eswan18/gray/api/internal/rules"
	"github.com/eswan18/gray/api/internal/store"
	"github.com/eswan18/gray/api/wire"
)

// The task actions (design sections 7.3, 8.2 and 8.3). Each resolves its
// task reference, locks the task's row (store.LockTaskState: SELECT ... FOR
// UPDATE on gray.tasks, waiting for any other action, edit or roll holding
// it), decides from the row as it then is, makes its change and appends its
// event, all in one transaction. So two actions on one task are applied one
// after the other, and the second sees what the first did.

// The refusals of the task actions, all VALIDATION_ERRORs.
const (
	// The task is completed, or a request named an occurrence that is no
	// longer its due date, or another request changed it first.
	msgChanged = "This occurrence was already completed or the task has changed"
	// Another request that began after this one changed the task first.
	msgChangedTryAgain = "The task has changed since this request began; try again"
	msgOnlyRepeating   = "Only a repeating task can be skipped"
	msgNoLater         = "This task's rule has no later occurrence to skip to; complete or delete the task instead"
	msgNotCompleted    = "Nothing to undo: the task is not completed"
	msgNotACompletion  = "Nothing to undo: the task's most recent change was not a completion"
	// A CONFLICT, not a VALIDATION_ERROR: the task was edited after the
	// completion a reopen would undo.
	msgEditedAfterCompletion = "This task was edited after it was completed; reopen is no longer possible"
)

// ActionOption changes how CompleteTask or SkipTask decides.
type ActionOption func(*actionOptions)

// actionOptions are the ActionOptions given to one action.
type actionOptions struct {
	// named: a task with a due date must be given its occurrence.
	named bool
}

// NamedOccurrence makes CompleteTask and SkipTask refuse a null occurrence
// date for a task that has a due date, so that the occurrence guard (msgChanged)
// cannot be passed by: the same call sent twice then completes or skips one
// occurrence, never two (MCP design 9). It is refused after the task is
// locked and after the guard, with a VALIDATION_ERROR on occurrence_date,
// "this task is due YYYY-MM-DD; give it as occurrence_date", and nothing
// changes. An undated task, always a one-off, has no occurrence to name,
// and null still completes it. Without it, as on the API, null is the
// task's current occurrence.
func NamedOccurrence() ActionOption {
	return func(o *actionOptions) { o.named = true }
}

// options is opts applied.
func options(opts []ActionOption) actionOptions {
	var o actionOptions
	for _, opt := range opts {
		opt(&o)
	}
	return o
}

// unnamed refuses, when the action was given NamedOccurrence, a null
// occurrence date for a task that has a due date.
func (l locked) unnamed(o actionOptions, on *wire.Date) error {
	if o.named && on == nil && l.state.DueDate != nil {
		msg := "this task is due " + l.state.DueDate.String() + "; give it as occurrence_date"
		return Validation(invalid, map[string][]string{"occurrence_date": {msg}})
	}
	return nil
}

// errNoDue is the error, the server's, of a repeating task without a due
// date or a repeat mode, which the schema's constraints forbid.
var errNoDue = errors.New("ops: a repeating task has no due date or repeat mode")

// locked is a task an action has locked: its id, its state, and its most
// recent event, read after the lock so that it is the newest.
type locked struct {
	id      uuid.UUID
	state   store.TaskState
	last    store.LastEvent
	hasLast bool
}

// lockTask resolves ref in tx and locks the task it names.
func lockTask(ctx context.Context, tx pgx.Tx, ref string) (locked, error) {
	id, err := resolveTask(ctx, tx, ref)
	if err != nil {
		return locked{}, err
	}
	state, err := store.LockTaskState(ctx, tx, id)
	if err != nil {
		return locked{}, err
	}
	last, hasLast, err := store.LatestEvent(ctx, tx, id)
	if err != nil {
		return locked{}, err
	}
	return locked{id: id, state: state, last: last, hasLast: hasLast}, nil
}

// editedSinceCompletion reports whether the task's most recent event is a
// completion and the task's row has been updated since, by an edit or a
// move, which log no event. Undoing the completion would restore dates the
// edit may have changed, so a reopen is refused.
func (l locked) editedSinceCompletion() bool {
	return l.hasLast && l.last.Kind == store.EventCompleted && l.last.RowChangedSince
}

// newer reports whether the task has an event that a request which began
// after this one wrote. Appending another event would put this one's before
// it in the history, so the action is refused (store/events.go).
func (l locked) newer() bool { return l.hasLast && l.last.Newer }

// current refuses an action on an occurrence that is not the task's to act
// on: the task is completed, on names a date that is not its due date, or a
// later request changed it first.
func (l locked) current(on *wire.Date) error {
	switch {
	case l.newer(), l.state.CompletedAt != nil:
		return Validation(msgChanged, nil)
	case on != nil && (l.state.DueDate == nil || *l.state.DueDate != *on):
		return Validation(msgChanged, nil)
	}
	return nil
}

// completedAgain reports whether completing the task, which would move its
// due date to next, would complete again what its last completion already
// did: next is the due date it has now, and its most recent event is a
// completion with no edit since. Only from_completion can give that, which
// re-anchors at today: completed twice on one day, the second completion
// would move nothing and log a completion of no occurrence. A task never
// completed, or reopened since, has another latest event, and an edited
// one has changed since, so a completion that leaves either where it is
// still counts.
func (l locked) completedAgain(next wire.Date) bool {
	return l.state.DueDate != nil && *l.state.DueDate == next &&
		l.hasLast && l.last.Kind == store.EventCompleted && !l.last.RowChangedSince
}

// repeat is the rule, repeat mode and due date of a repeating task.
func (l locked) repeat() (rule string, mode rules.RepeatMode, due wire.Date, err error) {
	s := l.state
	if s.RRule == nil || s.RepeatMode == nil || s.DueDate == nil {
		return "", "", wire.Date{}, errNoDue
	}
	return *s.RRule, rules.RepeatMode(*s.RepeatMode), *s.DueDate, nil
}

// unusableRule is the refusal for a stored rule that the rules package
// cannot read, as one written by other means could be.
func unusableRule() error {
	msg := "this task's repeat rule cannot be used; change it first"
	return Validation(invalid, map[string][]string{"rrule": {msg}})
}

// CompleteTask completes the current occurrence of the task ref names
// (design section 8.2). A one-off gets completed_at. A repeating task's due
// date moves by its repeat mode, from the caller's today as the database
// gives it; if its rule has no further occurrence, it gets completed_at
// instead. Either way one completed event is logged, by the caller, whose
// occurrence date is the due date completed (none for an undated one-off).
// The due time, ready lead and modes are unchanged.
//
// in.OccurrenceDate, when given, must be the task's due date at the moment
// the row is locked. A completed task, a date that is not the due date, and
// a task another request has changed first are each refused with
// VALIDATION_ERROR "This occurrence was already completed or the task has
// changed", and nothing changes: so the same completion sent twice at once
// completes one occurrence, not two. So is a completion that would leave
// the due date where the task's last completion put it (completedAgain):
// a from_completion task completed twice in a day. With NamedOccurrence, a
// null in.OccurrenceDate is refused for a task with a due date.
func (o *Ops) CompleteTask(ctx context.Context, userID uuid.UUID, ref string, in wire.CompleteRequest, opts ...ActionOption) (wire.Task, error) {
	opt := options(opts)
	var t wire.Task
	err := o.pool.WithUser(ctx, userID, func(tx pgx.Tx) error {
		task, err := lockTask(ctx, tx, ref)
		if err != nil {
			return err
		}
		if err := task.current(in.OccurrenceDate); err != nil {
			return err
		}
		if err := task.unnamed(opt, in.OccurrenceDate); err != nil {
			return err
		}
		on := task.state.DueDate
		if task.state.RRule == nil {
			if err := store.MarkCompleted(ctx, tx, task.id); err != nil {
				return err
			}
		} else {
			rule, mode, due, err := task.repeat()
			if err != nil {
				return err
			}
			me, err := store.GetMe(ctx, tx)
			if err != nil {
				return err
			}
			next, ok, err := rules.NextAfterCompletion(rule, mode, due.Time(), me.Today.Time())
			switch {
			case err != nil:
				return unusableRule()
			case ok:
				to, err := wire.NewDate(next.Date())
				if err != nil {
					return fmt.Errorf("ops: the next occurrence: %w", err)
				}
				if task.completedAgain(to) {
					return Validation(msgChanged, nil)
				}
				if err := store.SetDueDate(ctx, tx, task.id, to); err != nil {
					return err
				}
			default:
				if err := store.MarkCompleted(ctx, tx, task.id); err != nil {
					return err
				}
			}
		}
		if err := store.AddEvent(ctx, tx, task.id, store.EventCompleted, on); err != nil {
			return err
		}
		t, err = store.GetTask(ctx, tx, task.id)
		return err
	})
	if err != nil {
		return wire.Task{}, o.failTask(ctx, "complete task", err)
	}
	return t, nil
}

// SkipTask skips the current occurrence of the repeating task ref names
// (design section 8.3): its due date moves to the next occurrence on its
// schedule, whatever its repeat mode, and one skipped event is logged for
// the occurrence skipped. A one-off is refused, and so is a task whose rule
// has no later occurrence: it is to be completed or deleted instead.
// in.OccurrenceDate is checked as CompleteTask checks it, NamedOccurrence
// included.
func (o *Ops) SkipTask(ctx context.Context, userID uuid.UUID, ref string, in wire.CompleteRequest, opts ...ActionOption) (wire.Task, error) {
	opt := options(opts)
	var t wire.Task
	err := o.pool.WithUser(ctx, userID, func(tx pgx.Tx) error {
		task, err := lockTask(ctx, tx, ref)
		if err != nil {
			return err
		}
		if task.state.RRule == nil {
			return Validation(msgOnlyRepeating, nil)
		}
		if err := task.current(in.OccurrenceDate); err != nil {
			return err
		}
		if err := task.unnamed(opt, in.OccurrenceDate); err != nil {
			return err
		}
		rule, _, due, err := task.repeat()
		if err != nil {
			return err
		}
		next, ok, err := rules.NextOnSchedule(rule, due.Time())
		switch {
		case err != nil:
			return unusableRule()
		case !ok:
			return Validation(msgNoLater, nil)
		}
		to, err := wire.NewDate(next.Date())
		if err != nil {
			return fmt.Errorf("ops: the next occurrence: %w", err)
		}
		if err := store.SetDueDate(ctx, tx, task.id, to); err != nil {
			return err
		}
		if err := store.AddEvent(ctx, tx, task.id, store.EventSkipped, &due); err != nil {
			return err
		}
		t, err = store.GetTask(ctx, tx, task.id)
		return err
	})
	if err != nil {
		return wire.Task{}, o.failTask(ctx, "skip task", err)
	}
	return t, nil
}

// ReopenTask undoes one completion of the task ref names (design section
// 8.3). A task with completed_at set, a one-off or a repeating task whose
// rule ended, loses it. An active repeating task whose most recent event is
// a completed event returns to that event's occurrence date. Either way one
// reopened event is logged, whose occurrence date is the restored due date.
// Anything else, including a repeating task whose most recent event is a
// skip, a roll-forward or an earlier reopen, is refused with "Nothing to
// undo", so a reopen undoes exactly one completion and never steps further
// back. A completion followed by an edit or a move of the task, which log
// no event, cannot be undone either: that is a CONFLICT, "This task was
// edited after it was completed; reopen is no longer possible", since the
// edit may have changed what the reopen would restore.
func (o *Ops) ReopenTask(ctx context.Context, userID uuid.UUID, ref string) (wire.Task, error) {
	var t wire.Task
	err := o.pool.WithUser(ctx, userID, func(tx pgx.Tx) error {
		task, err := lockTask(ctx, tx, ref)
		if err != nil {
			return err
		}
		if task.newer() {
			return Validation(msgChangedTryAgain, nil)
		}
		var restored *wire.Date
		switch s := task.state; {
		case s.CompletedAt != nil:
			if task.editedSinceCompletion() {
				return Conflict(msgEditedAfterCompletion)
			}
			if err := store.MarkIncomplete(ctx, tx, task.id); err != nil {
				return err
			}
			restored = s.DueDate
		case s.RRule == nil:
			return Validation(msgNotCompleted, nil)
		case !task.hasLast || task.last.Kind != store.EventCompleted || task.last.OccurrenceDate == nil:
			return Validation(msgNotACompletion, nil)
		case task.editedSinceCompletion():
			return Conflict(msgEditedAfterCompletion)
		default:
			restored = task.last.OccurrenceDate
			if err := store.SetDueDate(ctx, tx, task.id, *restored); err != nil {
				return err
			}
		}
		if err := store.AddEvent(ctx, tx, task.id, store.EventReopened, restored); err != nil {
			return err
		}
		t, err = store.GetTask(ctx, tx, task.id)
		return err
	})
	if err != nil {
		return wire.Task{}, o.failTask(ctx, "reopen task", err)
	}
	return t, nil
}

// MoveTask moves the task ref names to the project in.ProjectID, which must
// be a live project the caller is a member of, else NOT_FOUND (design
// section 7.3). Labels belong to a project, so every live label link of the
// task is retired first, links to deleted labels included; the result names
// the live labels removed. Its comments and history move with it. Moving a
// task to the project it is in changes nothing and removes nothing.
func (o *Ops) MoveTask(ctx context.Context, userID uuid.UUID, ref string, in wire.MoveRequest) (wire.MoveResult, error) {
	if in.ProjectID == uuid.Nil {
		return wire.MoveResult{}, Validation(invalid, map[string][]string{"project_id": {"project_id is required"}})
	}
	var res wire.MoveResult
	err := o.pool.WithUser(ctx, userID, func(tx pgx.Tx) error {
		id, err := resolveTask(ctx, tx, ref)
		if err != nil {
			return err
		}
		state, err := store.LockTaskState(ctx, tx, id)
		if err != nil {
			return err
		}
		res.RemovedLabels = []string{}
		if state.ProjectID != in.ProjectID {
			if err := store.CheckProject(ctx, tx, in.ProjectID); err != nil {
				return err
			}
			if res.RemovedLabels, err = store.RemoveTaskLabels(ctx, tx, id); err != nil {
				return err
			}
			if err := store.MoveTask(ctx, tx, id, in.ProjectID); err != nil {
				return err
			}
		}
		res.Task, err = store.GetTask(ctx, tx, id)
		return err
	})
	if err != nil {
		return wire.MoveResult{}, o.failTask(ctx, "move task", err)
	}
	return res, nil
}

// SetTaskLabels makes labelIDs exactly the labels of the task ref names
// (design section 7.3): a label not in the list is taken off, one not yet on
// the task is put on, and one already on it stays. An id given twice counts
// once, but every id counts against MaxLabelsPerTask, checked before
// anything is looked up. Each label must be a live label of the task's
// project, else a VALIDATION_ERROR on label_ids and nothing changes. An
// empty or nil list takes every label off.
func (o *Ops) SetTaskLabels(ctx context.Context, userID uuid.UUID, ref string, labelIDs []uuid.UUID) (wire.Task, error) {
	if len(labelIDs) > MaxLabelsPerTask {
		return wire.Task{}, tooManyLabels()
	}
	ids := uniqueIDs(labelIDs)
	var t wire.Task
	err := o.pool.WithUser(ctx, userID, func(tx pgx.Tx) error {
		id, err := resolveTask(ctx, tx, ref)
		if err != nil {
			return err
		}
		state, err := store.LockTaskState(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := store.SetTaskLabels(ctx, tx, id, state.ProjectID, ids); err != nil {
			return err
		}
		t, err = store.GetTask(ctx, tx, id)
		return err
	})
	if err != nil {
		return wire.Task{}, o.failTask(ctx, "set task labels", err)
	}
	return t, nil
}

// tooManyLabels is the refusal of a request that gives a task more than
// MaxLabelsPerTask labels, on label_ids.
func tooManyLabels() error {
	return Validation(invalid, map[string][]string{"label_ids": {tooManyLabelsMsg()}})
}

func tooManyLabelsMsg() string {
	return fmt.Sprintf("a task may have at most %d labels", MaxLabelsPerTask)
}
