package rules

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"
)

// This file reads a track record a second, deliberately slow way, from the
// track record design's section 3 alone, and compares Record with it. It
// shares nothing with record.go: it finds the dates an action passed over
// by asking of each day, one at a time, whether it is an occurrence of the
// rule anchored at the action's date (refEval, reference_test.go), never
// by a search, a jump or a walk kept from one action to the next; and it
// reads which events a reopen undoes, which skips were rolls and which
// date stands from the design's words.

// refMark is one settled occurrence, as the reference finds it.
type refMark struct {
	on      time.Time
	outcome string
}

func (m refMark) String() string { return m.on.Format(time.DateOnly) + " " + m.outcome }

// refWindow is a window as the reference counts it.
type refWindow struct {
	from                  time.Time
	done, skipped, missed int
}

// refRecord is the reference's record: every settled occurrence of the
// current repeat in date order, the two windows and the last day done.
func refRecord(task RecordTask, events []RecordEvent) (marks []refMark, last30, last365 refWindow, lastDone time.Time) {
	// A reopen undoes the completion written just before it; both drop.
	type kept struct {
		e     RecordEvent
		index int
	}
	var acts []kept
	for i, e := range events {
		if e.Kind == "reopened" {
			if i > 0 && events[i-1].Kind == "completed" && len(acts) > 0 && acts[len(acts)-1].index == i-1 {
				acts = acts[:len(acts)-1]
			}
			continue
		}
		acts = append(acts, kept{e, i})
	}
	for i := len(acts) - 1; i >= 0; i-- {
		if acts[i].e.Kind == "completed" {
			lastDone = acts[i].e.Day
			break
		}
	}

	rolled := func(e RecordEvent) bool {
		if e.Rolled != nil {
			return *e.Rolled
		}
		return task.OverdueMode == "bump_next" && e.On.Before(e.Day)
	}
	type how struct {
		outcome  string
		byAction bool
	}
	settled := map[time.Time]how{}
	// Actions first, each later one standing over an earlier one.
	for _, a := range acts {
		if !a.e.Current || a.e.On.IsZero() {
			continue
		}
		switch {
		case a.e.Kind == "completed":
			settled[a.e.On] = how{"done", true}
		case rolled(a.e):
			settled[a.e.On] = how{"missed", true}
		default:
			settled[a.e.On] = how{"skipped", true}
		}
	}
	// Then the dates passed over, from the day the count began, where no
	// action stands.
	jumps := task.Mode == RepeatAfterToday || task.Mode == RepeatFromCompletion && refHasBy(task.Rule)
	for _, a := range acts {
		if !a.e.Current || a.e.On.IsZero() {
			continue
		}
		var last time.Time
		switch {
		case a.e.Kind == "completed" && jumps:
			last = a.e.Day // up to the day it was done
		case a.e.Kind == "skipped" && rolled(a.e):
			last = a.e.Day.AddDate(0, 0, -1) // up to the day before the roll
		default:
			continue
		}
		ev := newRefEval(task.Rule, a.e.On)
		first := a.e.On.AddDate(0, 0, 1)
		if first.Before(task.Since) {
			first = task.Since
		}
		for d := first; !d.After(last); d = d.AddDate(0, 0, 1) {
			if got, ok := ev.afterUpTo(d.AddDate(0, 0, -1), d); !ok || !got.Equal(d) {
				continue
			}
			if !settled[d].byAction {
				settled[d] = how{"missed", false}
			}
		}
	}
	if task.Expired && !task.Due.IsZero() && !task.Due.Before(task.Since) {
		if _, ok := settled[task.Due]; !ok {
			settled[task.Due] = how{"missed", false}
		}
	}

	for on, h := range settled {
		marks = append(marks, refMark{on, h.outcome})
	}
	slices.SortFunc(marks, func(a, b refMark) int { return a.on.Compare(b.on) })

	count := func(days int) refWindow {
		w := refWindow{from: task.Today.AddDate(0, 0, 1-days)}
		whole := !task.Since.Before(w.from)
		if whole {
			w.from = task.Since
		}
		for _, m := range marks {
			if !whole && m.on.Before(w.from) {
				continue
			}
			switch m.outcome {
			case "done":
				w.done++
			case "skipped":
				w.skipped++
			case "missed":
				w.missed++
			}
		}
		return w
	}
	return marks, count(30), count(365), lastDone
}

// refHistory makes a random task and history: a rule of a random shape,
// the count begun up to 500 days before today, and up to 14 events whose
// dates are mostly the rule's occurrences around the count, now and then
// another date or none, written in order on days from before the count
// began to today, marked as rolls or not, or not marked at all.
func refHistory(rng *rand.Rand, shapes []refShape) (RecordTask, []RecordEvent) {
	today := Date(2026, 1, 1).AddDate(0, 0, rng.IntN(1100))
	since := today.AddDate(0, 0, -rng.IntN(500))
	anchor := since.AddDate(0, 0, -rng.IntN(60))
	rule := refRuleOf(rng, shapes[rng.IntN(len(shapes))], anchor)
	modes := []RepeatMode{RepeatSchedule, RepeatAfterToday, RepeatFromCompletion}
	overdue := []string{OverdueStay, OverdueBumpToday, OverdueBumpNext, OverdueExpire}
	task := RecordTask{Rule: rule, Mode: modes[rng.IntN(3)], OverdueMode: overdue[rng.IntN(4)],
		Due: anchor.AddDate(0, 0, rng.IntN(600)), Expired: rng.IntN(4) == 0, Since: since, Today: today}

	// The rule's occurrences from the anchor, up to a little past today.
	var occurrences []time.Time
	ev := newRefEval(rule, anchor)
	for d, n := anchor.AddDate(0, 0, -1), 0; n < 40; n++ {
		next, ok := ev.afterUpTo(d, today.AddDate(0, 0, 30))
		if !ok {
			break
		}
		occurrences = append(occurrences, next)
		d = next
	}
	kinds := []EventKind{EventCompleted, EventCompleted, EventCompleted, EventSkipped, EventSkipped, EventReopened}
	var events []RecordEvent
	written := anchor.AddDate(0, 0, -rng.IntN(30))
	for range rng.IntN(15) {
		written = written.AddDate(0, 0, rng.IntN(1+int(today.Sub(written).Hours()/24)/4+1))
		if written.After(today) {
			written = today
		}
		e := RecordEvent{Kind: kinds[rng.IntN(len(kinds))], Day: written}
		switch {
		case written.Before(since):
		case written.After(since):
			e.Current = true
		default:
			e.Current = rng.IntN(2) == 0 // the day the count began: either side of the instant
		}
		switch r := rng.IntN(10); {
		case r < 7 && len(occurrences) > 0:
			e.On = occurrences[rng.IntN(len(occurrences))]
		case r < 9:
			e.On = written.AddDate(0, 0, rng.IntN(60)-50)
		}
		switch rng.IntN(3) {
		case 1:
			e.Rolled = new(bool)
			*e.Rolled = true
		case 2:
			e.Rolled = new(bool)
		}
		events = append(events, e)
	}
	return task, events
}

// TestRecordAgainstTheReference compares Record, and every settled
// occurrence behind it, with the reference over random tasks and
// histories of every shape of rule.
func TestRecordAgainstTheReference(t *testing.T) {
	n := 4000
	if raceSlowdown > 1 {
		n = 400
	}
	rng := rand.New(rand.NewPCG(20261206, 15))
	shapes := refShapes()
	failures := 0
	for i := range n {
		task, events := refHistory(rng, shapes)
		if err := compareRecord(task, events); err != nil {
			failures++
			t.Errorf("history %d: %v", i, err)
			if failures > 10 {
				t.FailNow()
			}
		}
	}
}

// compareRecord is Record's answer for task and events beside the
// reference's, or nil when they agree.
func compareRecord(task RecordTask, events []RecordEvent) error {
	describe := func() string {
		var b strings.Builder
		fmt.Fprintf(&b, "rule %q, %s, %s, due %s, expired %v, since %s, today %s; events:", task.Rule, task.Mode,
			task.OverdueMode, task.Due.Format(time.DateOnly), task.Expired, task.Since.Format(time.DateOnly),
			task.Today.Format(time.DateOnly))
		for _, e := range events {
			rolled := "unmarked"
			if e.Rolled != nil {
				rolled = fmt.Sprint("rolled ", *e.Rolled)
			}
			fmt.Fprintf(&b, "\n  %s %s on %s, current %v, %s", e.Kind, e.On.Format(time.DateOnly),
				e.Day.Format(time.DateOnly), e.Current, rolled)
		}
		return b.String()
	}
	marks, lastDone, err := settle(task, events)
	if err != nil {
		return fmt.Errorf("%v\n%s", err, describe())
	}
	r, err := Record(task, events)
	if err != nil {
		return fmt.Errorf("%v\n%s", err, describe())
	}
	wantMarks, want30, want365, wantLast := refRecord(task, events)
	got := make([]string, len(marks))
	for i, m := range marks {
		got[i] = refMark{m.On, string(m.Outcome)}.String()
	}
	want := make([]string, len(wantMarks))
	for i, m := range wantMarks {
		want[i] = m.String()
	}
	window := func(w Window) refWindow { return refWindow{w.From, w.Done, w.Skipped, w.Missed} }
	switch {
	case !slices.Equal(got, want):
		return fmt.Errorf("settled %v, the reference %v\n%s", got, want, describe())
	case window(r.Last30) != want30 || window(r.Last365) != want365:
		return fmt.Errorf("windows %v %v, the reference %v %v\n%s", r.Last30, r.Last365, want30, want365, describe())
	case !lastDone.Equal(wantLast) || !r.LastDone.Equal(wantLast):
		return fmt.Errorf("last done %s, the reference %s\n%s", r.LastDone, wantLast, describe())
	case len(r.Recent) != min(len(want), RecentMarks):
		return fmt.Errorf("%d recent marks of %d settled\n%s", len(r.Recent), len(want), describe())
	}
	for i, m := range r.Recent {
		if s := (refMark{m.On, string(m.Outcome)}).String(); s != want[len(want)-len(r.Recent)+i] {
			return fmt.Errorf("recent %d is %s, the reference %s\n%s", i, s, want[len(want)-len(r.Recent)+i], describe())
		}
	}
	return nil
}
