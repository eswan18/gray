package ops

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/eswan18/gray/api/internal/rules"
	"github.com/eswan18/gray/api/internal/store"
	"github.com/eswan18/gray/api/wire"
)

// msgNoRecord refuses the track record of a one-off.
const msgNoRecord = "Only a repeating task has a track record"

// TaskRecord is the track record of the live repeating task ref names
// (track record design): how many of its occurrences were done, skipped
// and missed in the last 30 and 365 days, since its current repeat began,
// its last 14 settled occurrences, and when it was last done. It is
// composed as GetTask is, in one transaction: the reference resolved (a
// task the caller cannot see is NOT_FOUND, a deleted one "That task was
// deleted"), the caller's overdue bump_next tasks rolled forward, then the
// task and every one of its events read, which row-level security holds
// to the caller's projects, and counted by rules.Record. A one-off is
// refused, as SkipTask refuses one.
func (o *Ops) TaskRecord(ctx context.Context, userID uuid.UUID, ref string) (wire.TrackRecord, error) {
	var out wire.TrackRecord
	err := o.pool.WithUser(ctx, userID, func(tx pgx.Tx) error {
		id, err := resolveTask(ctx, tx, ref)
		if err != nil {
			return err
		}
		me, err := store.GetMe(ctx, tx)
		if err != nil {
			return err
		}
		if _, err := o.roll(ctx, tx, me.Today); err != nil {
			return err
		}
		task, err := store.GetRecordTask(ctx, tx, id)
		if err != nil {
			return err
		}
		if task.RRule == nil || task.RepeatMode == nil {
			return Validation(msgNoRecord, nil)
		}
		if rules.ValidateRule(*task.RRule) != nil {
			return unusableRule()
		}
		events, err := store.ListRecordEvents(ctx, tx, id, task.SinceAt)
		if err != nil {
			return err
		}
		r, err := countRecord(task, events)
		if err == nil {
			out, err = recordOnWire(id, task, r)
		}
		if err != nil {
			o.logger().ErrorContext(ctx, "ops: a task's track record could not be counted", "task_id", id)
			return Unknown()
		}
		return nil
	})
	if err != nil {
		return wire.TrackRecord{}, o.failTask(ctx, "task record", err)
	}
	return out, nil
}

// countRecord is rules.Record of what the store read.
func countRecord(task store.RecordTask, events []store.RecordEvent) (rules.TrackRecord, error) {
	in := rules.RecordTask{Rule: *task.RRule, Mode: rules.RepeatMode(*task.RepeatMode), OverdueMode: task.OverdueMode,
		Expired: task.Expired, Since: task.Since.Time(), Today: task.Today.Time()}
	if task.DueDate != nil {
		in.Due = task.DueDate.Time()
	}
	list := make([]rules.RecordEvent, len(events))
	for i, e := range events {
		list[i] = rules.RecordEvent{Kind: rules.EventKind(e.Kind), Day: e.Day.Time(), Current: e.Current,
			Rolled: e.RolledForward}
		if e.OccurrenceDate != nil {
			list[i].On = e.OccurrenceDate.Time()
		}
	}
	return rules.Record(in, list)
}

// recordOnWire is r as GET /tasks/{ref}/record answers it.
func recordOnWire(id uuid.UUID, task store.RecordTask, r rules.TrackRecord) (wire.TrackRecord, error) {
	out := wire.TrackRecord{TaskID: id, Today: task.Today, Since: task.Since, SinceReason: wire.SinceCreated,
		Recent: make([]wire.RecordMark, len(r.Recent))}
	if task.RepeatChanged {
		out.SinceReason = wire.SinceRepeatChanged
	}
	var err error
	if out.Last30, err = windowOnWire(r.Last30); err != nil {
		return wire.TrackRecord{}, err
	}
	if out.Last365, err = windowOnWire(r.Last365); err != nil {
		return wire.TrackRecord{}, err
	}
	for i, m := range r.Recent {
		d, err := wire.NewDate(m.On.Date())
		if err != nil {
			return wire.TrackRecord{}, fmt.Errorf("ops: a settled occurrence: %w", err)
		}
		out.Recent[i] = wire.RecordMark{Date: d, Outcome: string(m.Outcome)}
	}
	if !r.LastDone.IsZero() {
		d, err := wire.NewDate(r.LastDone.Date())
		if err != nil {
			return wire.TrackRecord{}, fmt.Errorf("ops: the day last done: %w", err)
		}
		out.LastDone = &d
	}
	return out, nil
}

func windowOnWire(w rules.Window) (wire.RecordWindow, error) {
	from, err := wire.NewDate(w.From.Date())
	if err != nil {
		return wire.RecordWindow{}, fmt.Errorf("ops: a window's first day: %w", err)
	}
	return wire.RecordWindow{From: from, Done: w.Done, Skipped: w.Skipped, Missed: w.Missed}, nil
}
