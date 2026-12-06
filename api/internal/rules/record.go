package rules

import (
	"errors"
	"fmt"
	"slices"
	"time"

	rrule "github.com/teambition/rrule-go"
)

// A repeating task's track record (track record design, section 3): how
// its occurrences went since its current repeat began, which is when the
// task was made or when how it repeats last changed. Each occurrence, a
// date the task was due on, is settled once it is done, skipped or missed;
// the current one, until something happens to it, is open, overdue or
// not, and is counted nowhere.
//
//   - Done: a completion, not undone, settles its date.
//   - Skipped: the person's own Skip settles its date.
//   - Missed: an occurrence that passed with neither. Roll-forward's skip
//     settles its date as missed, and the dates it passed on its way to
//     today; a completion under after_today, or from_completion with a BY
//     part, which acts as after_today, done after its date, passes over
//     the dates between that date and the day it was done; and an expired
//     task's current date is missed. A task that stays overdue under the
//     schedule repeat mode never misses: each date stays owed until it is
//     done or skipped. A due date moved by hand counts as nothing.
//
// Every action of the current repeat counts, whatever its date: one done
// after the repeat changed, for a date due before, is the current
// repeat's. The dates the app passed over are counted only from the day
// the count began, so that no date from before the task existed, or
// before its repeat changed, which the present rule cannot speak for, is
// called missed. When two actions settle one date (a skip, the date moved
// back by hand, then a completion), the later stands; and an action's own
// outcome stands over a date the app passed over.

// EventKind is the kind of a task's event, as gray.task_events keeps it
// (the task_events_kind_check constraint).
type EventKind string

const (
	EventCompleted EventKind = "completed"
	EventSkipped   EventKind = "skipped"
	EventReopened  EventKind = "reopened"
)

// Outcome is how a settled occurrence went.
type Outcome string

const (
	Done    Outcome = "done"
	Skipped Outcome = "skipped"
	Missed  Outcome = "missed"
)

// RecordTask is what Record reads of a repeating task as it is now. Every
// date is a date as this package represents it.
type RecordTask struct {
	Rule        string
	Mode        RepeatMode
	OverdueMode string
	// Due is the task's due date, its current occurrence; zero for none.
	Due time.Time
	// Expired is the view's is_expired: the overdue mode is expire and Due
	// has passed, so the task no longer comes up.
	Expired bool
	// Since is the day, in the account's zone, the current repeat began.
	Since time.Time
	// Today is the account's today.
	Today time.Time
}

// RecordEvent is one of a task's events, every one of them, given to
// Record in the order they were written.
type RecordEvent struct {
	Kind EventKind
	// On is the occurrence it was for; zero for none, as for an undated
	// one-off's completion.
	On time.Time
	// Day is the day, in the account's zone, it was written.
	Day time.Time
	// Current is whether it was written at or after the instant the
	// current repeat began.
	Current bool
	// Rolled is task_events.rolled_forward: whether roll-forward wrote it;
	// nil for an event written by a server that did not record it, which
	// is read from its shape.
	Rolled *bool
}

// Window counts the settled occurrences of the current repeat dated on or
// after From, or every one of them when From is the day the repeat began.
type Window struct {
	From                  time.Time
	Done, Skipped, Missed int
}

// Mark is one settled occurrence.
type Mark struct {
	On      time.Time
	Outcome Outcome
}

// TrackRecord is a repeating task's record.
type TrackRecord struct {
	// Last30 and Last365 count the last 30 and 365 days: from today less
	// 29 or 364 days, or from the day the repeat began when that is later,
	// and then every settled occurrence of the current repeat.
	Last30, Last365 Window
	// Recent is the last RecentMarks settled occurrences, oldest first.
	Recent []Mark
	// LastDone is the day, in the account's zone, of the newest completion
	// not undone, under any repeat; zero if it was never done.
	LastDone time.Time
}

// RecentMarks is how many settled occurrences TrackRecord.Recent holds.
const RecentMarks = 14

// maxRecordOccurrences bounds the occurrences one walk of a rule reads, as
// roll-forward's search is bounded (maxRollOccurrences): every walk starts
// near the day the count began, so it reads one occurrence a day at most
// from then to today, and the bound is far past any count's length.
const maxRecordOccurrences = maxRollOccurrences

// Record is a repeating task's track record, from the task as it is now
// and its events, oldest first. It is an error for the rule not to be
// one ValidateRule accepts, for a date not to be a date in the range, and
// for an event to be of another kind.
func Record(task RecordTask, events []RecordEvent) (TrackRecord, error) {
	marks, lastDone, err := settle(task, events)
	if err != nil {
		return TrackRecord{}, err
	}
	r := TrackRecord{
		Last30:   window(marks, task, 30),
		Last365:  window(marks, task, 365),
		Recent:   marks[max(len(marks)-RecentMarks, 0):],
		LastDone: lastDone,
	}
	return r, nil
}

// window counts marks over the last days days, ending today.
func window(marks []Mark, task RecordTask, days int) Window {
	w := Window{From: task.Today.AddDate(0, 0, -(days - 1))}
	all := !task.Since.Before(w.From)
	if all {
		w.From = task.Since
	}
	for _, m := range marks {
		if !all && m.On.Before(w.From) {
			continue
		}
		switch m.Outcome {
		case Done:
			w.Done++
		case Skipped:
			w.Skipped++
		case Missed:
			w.Missed++
		}
	}
	return w
}

// action is a completion or a skip that no reopen undid.
type action struct {
	RecordEvent
	completed bool
}

// settled is how a date was settled, and by what: an action, or a date
// the app passed over; seq orders actions, the later standing.
type settled struct {
	outcome Outcome
	action  bool
	seq     int
}

// span is the dates of the rule anchored at anchor that lie strictly after
// lower and on or before upper, which an action passed over.
type span struct {
	anchor, lower, upper time.Time
}

// settle is every settled occurrence of the current repeat, in date order,
// and the day of the newest completion not undone.
func settle(task RecordTask, events []RecordEvent) ([]Mark, time.Time, error) {
	p, err := ruleForSearch(task.Rule)
	if err != nil {
		return nil, time.Time{}, err
	}
	switch task.Mode {
	case RepeatSchedule, RepeatAfterToday, RepeatFromCompletion:
	default:
		return nil, time.Time{}, fmt.Errorf("rules: unknown repeat mode %q", task.Mode)
	}
	if _, err := civilDate("since", task.Since); err != nil {
		return nil, time.Time{}, err
	}
	if _, err := civilDate("today", task.Today); err != nil {
		return nil, time.Time{}, err
	}
	if !task.Due.IsZero() {
		if _, err := civilDate("due", task.Due); err != nil {
			return nil, time.Time{}, err
		}
	}

	// A reopen undoes the completion just before it, and both drop out:
	// the server reopens only when the newest event is the completion it
	// undoes. A reopen after anything else undoes nothing.
	var actions []action
	lastWasCompletion := false
	for _, e := range events {
		if !e.On.IsZero() {
			if _, err := civilDate("an event's occurrence", e.On); err != nil {
				return nil, time.Time{}, err
			}
		}
		if _, err := civilDate("an event's day", e.Day); err != nil {
			return nil, time.Time{}, err
		}
		switch e.Kind {
		case EventCompleted:
			actions = append(actions, action{RecordEvent: e, completed: true})
			lastWasCompletion = true
		case EventSkipped:
			actions = append(actions, action{RecordEvent: e})
			lastWasCompletion = false
		case EventReopened:
			if lastWasCompletion {
				actions = actions[:len(actions)-1]
			}
			lastWasCompletion = false
		default:
			return nil, time.Time{}, fmt.Errorf("rules: unknown kind of event %q", e.Kind)
		}
	}

	var lastDone time.Time
	for _, a := range slices.Backward(actions) {
		if a.completed {
			lastDone = a.Day
			break
		}
	}

	// passes over dates when done late: after_today, and from_completion
	// with a BY part, which acts as after_today.
	stepsOver := task.Mode == RepeatAfterToday || task.Mode == RepeatFromCompletion && p.hasBy
	// The app's passes count from the day the count began.
	floor := task.Since.AddDate(0, 0, -1)
	dates := map[time.Time]settled{}
	var spans []span
	put := func(on time.Time, s settled) {
		old, ok := dates[on]
		if !ok || s.action && (!old.action || s.seq > old.seq) {
			dates[on] = s
		}
	}
	pass := func(anchor, upper time.Time) {
		lower := anchor
		if floor.After(lower) {
			lower = floor
		}
		if upper.After(lower) {
			spans = append(spans, span{anchor: anchor, lower: lower, upper: upper})
		}
	}
	for i, a := range actions {
		if !a.Current || a.On.IsZero() {
			continue
		}
		switch {
		case a.completed:
			put(a.On, settled{outcome: Done, action: true, seq: i})
			if stepsOver {
				pass(a.On, a.Day)
			}
		case isRoll(a.RecordEvent, task):
			put(a.On, settled{outcome: Missed, action: true, seq: i})
			pass(a.On, a.Day.AddDate(0, 0, -1))
		default:
			put(a.On, settled{outcome: Skipped, action: true, seq: i})
		}
	}
	if task.Expired && !task.Due.IsZero() && !task.Due.Before(task.Since) {
		put(task.Due, settled{outcome: Missed})
	}
	passed, err := passedOver(p, spans)
	if err != nil {
		return nil, time.Time{}, err
	}
	for _, d := range passed {
		put(d, settled{outcome: Missed})
	}

	marks := make([]Mark, 0, len(dates))
	for on, s := range dates {
		marks = append(marks, Mark{On: on, Outcome: s.outcome})
	}
	slices.SortFunc(marks, func(a, b Mark) int { return a.On.Compare(b.On) })
	return marks, lastDone, nil
}

// isRoll reports whether a skipped event was roll-forward's: as it says,
// or, for an event written before the server said (Rolled nil), when the
// task moves to the next occurrence now and the date skipped had passed
// when it was skipped, the shape a roll has. A person's skip of an
// overdue date on such a task reads as a roll, and a roll on a task whose
// overdue mode has changed since as a person's skip: the past's limit.
func isRoll(e RecordEvent, task RecordTask) bool {
	if e.Rolled != nil {
		return *e.Rolled
	}
	return task.OverdueMode == OverdueBumpNext && e.On.Before(e.Day)
}

// passedOver is the dates of every span, in one walk of the rule for each
// run of spans anchored on one series: spans are taken in order of their
// anchors, and one anchored on a date the current walk has read is
// answered from it, since a rule anchored at one of its own occurrences
// has the same occurrences from there on (jumpAnchor's argument). A span
// anchored off the walk, as after a due date moved by hand, begins a walk
// of its own.
func passedOver(p *parsedRule, spans []span) ([]time.Time, error) {
	slices.SortFunc(spans, func(a, b span) int {
		if c := a.anchor.Compare(b.anchor); c != 0 {
			return c
		}
		return a.lower.Compare(b.lower)
	})
	var out []time.Time
	var s *series
	for _, sp := range spans {
		if s == nil || !s.holds(sp.anchor) {
			var err error
			if s, err = newSeries(p, jumpAnchor(p.opt, sp.anchor, sp.lower)); err != nil {
				return nil, err
			}
		}
		within, err := s.between(sp.lower, sp.upper)
		if err != nil {
			return nil, err
		}
		out = append(out, within...)
	}
	return out, nil
}

// series is a rule's occurrences from an anchor, read in order as they are
// needed and kept.
type series struct {
	start time.Time
	dates []time.Time
	next  rrule.Next
	ended bool
}

func newSeries(p *parsedRule, anchor time.Time) (s *series, err error) {
	defer func() {
		if r := recover(); r != nil {
			s, err = nil, fmt.Errorf("rules: the recurrence library failed: %v", r)
		}
	}()
	opt := p.opt
	opt.Dtstart = anchor.AddDate(shiftYears, 0, 0)
	opt.Until = p.last.AddDate(shiftYears, 0, 0)
	r, err := rrule.NewRRule(opt)
	if err != nil {
		return nil, fmt.Errorf("rules: %w", err)
	}
	return &series{start: anchor, next: r.Iterator()}, nil
}

// errRecordWalk is a walk that read maxRecordOccurrences occurrences.
var errRecordWalk = errors.New("rules: a walk of the rule read its limit of occurrences")

// readPast reads occurrences until one is after d, or there are no more.
func (s *series) readPast(d time.Time) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("rules: the recurrence library failed: %v", r)
		}
	}()
	for !s.ended && (len(s.dates) == 0 || !s.dates[len(s.dates)-1].After(d)) {
		if len(s.dates) >= maxRecordOccurrences {
			return errRecordWalk
		}
		v, more := s.next()
		if !more {
			s.ended = true
			break
		}
		y, m, day := v.AddDate(-shiftYears, 0, 0).Date()
		s.dates = append(s.dates, Date(y, m, day))
	}
	return nil
}

// holds reports whether d is one of the series' occurrences. A date it
// cannot read up to is not.
func (s *series) holds(d time.Time) bool {
	if d.Before(s.start) || s.readPast(d) != nil {
		return false
	}
	_, found := slices.BinarySearchFunc(s.dates, d, func(a, b time.Time) int { return a.Compare(b) })
	return found
}

// between is the series' occurrences strictly after lower and on or before
// upper.
func (s *series) between(lower, upper time.Time) ([]time.Time, error) {
	if err := s.readPast(upper); err != nil {
		return nil, err
	}
	cmp := func(a, b time.Time) int { return a.Compare(b) }
	i, found := slices.BinarySearchFunc(s.dates, lower, cmp)
	if found {
		i++
	}
	var out []time.Time
	for ; i < len(s.dates) && !s.dates[i].After(upper); i++ {
		out = append(out, s.dates[i])
	}
	return out, nil
}
