package rules

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// recToday is the today of the table's tasks: Sunday 6 December 2026.
var recToday = Date(2026, 12, 6)

// day is the date n days from recToday.
func day(n int) time.Time { return recToday.AddDate(0, 0, n) }

// done, skip and so on are the events of the table: an occurrence date
// and the day the event was written, both as days from recToday, in the
// current repeat unless before is used.
func done(on, at int) RecordEvent {
	return RecordEvent{Kind: EventCompleted, On: day(on), Day: day(at), Current: true}
}
func skip(on, at int) RecordEvent {
	return marked(RecordEvent{Kind: EventSkipped, On: day(on), Day: day(at), Current: true}, false)
}
func roll(on, at int) RecordEvent {
	return marked(RecordEvent{Kind: EventSkipped, On: day(on), Day: day(at), Current: true}, true)
}
func reopen(on, at int) RecordEvent {
	return RecordEvent{Kind: EventReopened, On: day(on), Day: day(at), Current: true}
}

// unmarked is e as a server before migration 0015 wrote it.
func unmarked(e RecordEvent) RecordEvent { e.Rolled = nil; return e }

// marked is e with rolled_forward set to rolled.
func marked(e RecordEvent, rolled bool) RecordEvent { e.Rolled = &rolled; return e }

// before is e written before the current repeat began.
func before(e RecordEvent) RecordEvent { e.Current = false; return e }

// marks is a record's settled occurrences as "+3 done" and so on: each
// date as days from recToday, which reads more easily than the dates.
func marksOf(ms []Mark) []string {
	var out []string
	for _, m := range ms {
		out = append(out, fmt.Sprintf("%+d %s", int(m.On.Sub(recToday).Hours()/24), m.Outcome))
	}
	return out
}

// task is a daily task due today, made 400 days ago, on schedule and
// staying overdue, changed by mods.
func task(mods ...func(*RecordTask)) RecordTask {
	t := RecordTask{Rule: "FREQ=DAILY", Mode: RepeatSchedule, OverdueMode: OverdueStay, Due: recToday,
		Since: day(-400), Today: recToday}
	for _, m := range mods {
		m(&t)
	}
	return t
}

func rule(r string) func(*RecordTask)     { return func(t *RecordTask) { t.Rule = r } }
func mode(m RepeatMode) func(*RecordTask) { return func(t *RecordTask) { t.Mode = m } }
func overdue(m string) func(*RecordTask)  { return func(t *RecordTask) { t.OverdueMode = m } }
func since(n int) func(*RecordTask)       { return func(t *RecordTask) { t.Since = day(n) } }
func dueOn(n int) func(*RecordTask)       { return func(t *RecordTask) { t.Due = day(n) } }
func expired() func(*RecordTask)          { return func(t *RecordTask) { t.Expired = true } }
func noDue() func(*RecordTask)            { return func(t *RecordTask) { t.Due = time.Time{} } }
func allDays(from, to int) (out []string) { // "from" to "to" as missed
	for n := from; n <= to; n++ {
		out = append(out, fmt.Sprintf("%+d missed", n))
	}
	return out
}

// The table: each of design 3.5's rows and section 10's cases, by its
// settled occurrences.
func TestRecordSettles(t *testing.T) {
	cases := []struct {
		name   string
		task   RecordTask
		events []RecordEvent
		want   []string
	}{
		{"nothing yet", task(), nil, nil},
		{"done on time, each day", task(), []RecordEvent{done(-3, -3), done(-2, -2), done(-1, -1)},
			[]string{"-3 done", "-2 done", "-1 done"}},
		{"done early: its own date, after today", task(dueOn(3)), []RecordEvent{done(2, 0)}, []string{"+2 done"}},
		{"done late on schedule: its own date and nothing more", task(dueOn(-6)), []RecordEvent{done(-7, 0)},
			[]string{"-7 done"}},
		{"done late after today: the dates it jumped are missed", task(mode(RepeatAfterToday), dueOn(1)),
			[]RecordEvent{done(-7, 0)}, append([]string{"-7 done"}, allDays(-6, 0)...)},
		{"done late from completion, a plain interval: nothing jumped", task(rule("FREQ=DAILY;INTERVAL=14"),
			mode(RepeatFromCompletion)), []RecordEvent{done(-19, 0)}, []string{"-19 done"}},
		{"done late from completion with a BY part, which acts as after today",
			task(rule("FREQ=WEEKLY;BYDAY=MO,WE,FR"), mode(RepeatFromCompletion)),
			// Due Monday 23 November, done Sunday 6 December: it jumped
			// Wed 25, Fri 27, Mon 30, Wed 2 and Fri 4.
			[]RecordEvent{done(-13, 0)}, []string{"-13 done", "-11 missed", "-9 missed", "-6 missed", "-4 missed", "-2 missed"}},
		{"done late after today the day after: the day it was due is all", task(mode(RepeatAfterToday)),
			[]RecordEvent{done(-1, 0)}, []string{"-1 done", "+0 missed"}},
		{"done, then undone: nothing", task(), []RecordEvent{done(-1, -1), reopen(-1, -1)}, nil},
		{"done, undone, done again: done once", task(), []RecordEvent{done(-1, -1), reopen(-1, -1), done(-1, 0)},
			[]string{"-1 done"}},
		{"undone after another event: nothing undone", task(), []RecordEvent{done(-2, -2), skip(-1, -1), reopen(-1, -1)},
			[]string{"-2 done", "-1 skipped"}},
		{"a reopen of a skip undoes nothing", task(), []RecordEvent{skip(-1, -1), reopen(-1, -1)}, []string{"-1 skipped"}},
		{"skipped", task(), []RecordEvent{skip(-1, -1)}, []string{"-1 skipped"}},
		{"skipped, then the same date done: the later stands", task(), []RecordEvent{skip(-1, -1), done(-1, 0)},
			[]string{"-1 done"}},
		{"done, then the same date skipped: the later stands", task(), []RecordEvent{done(-1, -1), skip(-1, 0)},
			[]string{"-1 skipped"}},
		{"a roll: its date and those it passed are missed", task(overdue(OverdueBumpNext)),
			[]RecordEvent{roll(-7, 0)}, allDays(-7, -1)},
		{"a roll unmarked, on a task that rolls now: read as a roll", task(overdue(OverdueBumpNext)),
			[]RecordEvent{unmarked(roll(-3, 0))}, allDays(-3, -1)},
		{"an unmarked skip of an overdue date, on a task that stays overdue: a skip", task(),
			[]RecordEvent{unmarked(skip(-3, 0))}, []string{"-3 skipped"}},
		{"an unmarked skip on its own day, on a task that rolls: a skip", task(overdue(OverdueBumpNext)),
			[]RecordEvent{unmarked(skip(0, 0))}, []string{"+0 skipped"}},
		{"a person's skip of an overdue date, marked, on a task that rolls: a skip", task(overdue(OverdueBumpNext)),
			[]RecordEvent{skip(-3, 0)}, []string{"-3 skipped"}},
		{"a roll marked, on a task that no longer rolls: still a roll", task(),
			[]RecordEvent{roll(-2, 0)}, allDays(-2, -1)},
		{"a roll of one day: its date only", task(overdue(OverdueBumpNext)), []RecordEvent{roll(-1, 0)},
			[]string{"-1 missed"}},
		{"a step-over stops at UNTIL", task(rule("FREQ=DAILY;UNTIL="+day(-3).Format("20060102")), mode(RepeatAfterToday)),
			[]RecordEvent{done(-6, 0)}, []string{"-6 done", "-5 missed", "-4 missed", "-3 missed"}},
		{"an expired current date is missed", task(overdue(OverdueExpire), dueOn(-4), expired()), nil,
			[]string{"-4 missed"}},
		{"an expired date before the count began is not", task(overdue(OverdueExpire), dueOn(-4), expired(), since(-2)), nil, nil},
		{"an expired date a person skipped keeps the skip", task(overdue(OverdueExpire), dueOn(-4), expired()),
			[]RecordEvent{skip(-4, -5)}, []string{"-4 skipped"}},
		{"an open overdue date is counted nowhere", task(dueOn(-3)), []RecordEvent{done(-4, -4)}, []string{"-4 done"}},
		{"a date moved by hand counts as nothing", task(rule("FREQ=WEEKLY"), dueOn(2)), nil, nil},
		{"a weekly task moved by hand to Tuesday is read on Tuesdays",
			task(rule("FREQ=WEEKLY"), mode(RepeatAfterToday)),
			// Due Tuesday 17 November, done Sunday 6 December: it jumped
			// Tuesdays 24 November and 1 December, not the Mondays.
			[]RecordEvent{done(-19, 0)}, []string{"-19 done", "-12 missed", "-5 missed"}},
		{"what was done before the repeat changed is not counted", task(since(-2)),
			[]RecordEvent{before(done(-4, -4)), before(skip(-3, -3)), done(-2, -2)}, []string{"-2 done"}},
		{"an action of the current repeat counts whatever its date", task(since(-2), mode(RepeatAfterToday)),
			// Due 10 days ago, the repeat changed 2 days ago, done today:
			// done for its date, and missed only from the day the count
			// began.
			[]RecordEvent{done(-10, 0)}, []string{"-10 done", "-2 missed", "-1 missed", "+0 missed"}},
		{"no date before the task was made is missed", task(since(0), mode(RepeatAfterToday), overdue(OverdueBumpNext)),
			[]RecordEvent{done(-30, 0)}, []string{"-30 done", "+0 missed"}},
		{"a roll's passes count from the count's start", task(since(-2), overdue(OverdueBumpNext)),
			[]RecordEvent{roll(-9, 0)}, []string{"-9 missed", "-2 missed", "-1 missed"}},
		{"an undated completion settles nothing", task(noDue()),
			[]RecordEvent{{Kind: EventCompleted, Day: day(-1), Current: true}}, nil},

		// A daily task ignored for a week, due 29 November and today 6
		// December, under each overdue mode (design 3.5).
		{"ignored a week, staying overdue on schedule: each date done or skipped", task(dueOn(1)),
			[]RecordEvent{done(-7, 0), done(-6, 0), skip(-5, 0), done(-4, 0), done(-3, 0), skip(-2, 0), done(-1, 0), done(0, 0)},
			[]string{"-7 done", "-6 done", "-5 skipped", "-4 done", "-3 done", "-2 skipped", "-1 done", "+0 done"}},
		{"ignored a week, staying overdue after today: done 1, missed 7", task(mode(RepeatAfterToday), dueOn(1)),
			[]RecordEvent{done(-7, 0)}, append([]string{"-7 done"}, allDays(-6, 0)...)},
		{"ignored a week, moving to today after today: done 1, missed 7",
			task(mode(RepeatAfterToday), overdue(OverdueBumpToday), dueOn(1)),
			[]RecordEvent{done(-7, 0)}, append([]string{"-7 done"}, allDays(-6, 0)...)},
		{"ignored a week, from completion: done 1, missed 0", task(mode(RepeatFromCompletion), dueOn(1)),
			[]RecordEvent{done(-7, 0)}, []string{"-7 done"}},
		{"ignored a week, rolled on the eighth day: missed 7", task(overdue(OverdueBumpNext)),
			[]RecordEvent{roll(-7, 0)}, allDays(-7, -1)},
		{"ignored a week, expiring: missed 1, nothing after", task(overdue(OverdueExpire), dueOn(-7), expired()), nil,
			[]string{"-7 missed"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			marks, _, err := settle(c.task, c.events)
			require.NoError(t, err)
			assert.Equal(t, c.want, marksOf(marks))
		})
	}
}

func TestRecordWindows(t *testing.T) {
	// Done each day of the last 400, skipped every tenth, missed (rolled)
	// every 25th, and 3 days ahead done early.
	var events []RecordEvent
	for n := -399; n <= 3; n++ {
		switch {
		case n%25 == 0:
			events = append(events, roll(n, n+1))
		case n%10 == 0:
			events = append(events, skip(n, n))
		default:
			events = append(events, done(n, min(n, 0)))
		}
	}
	r, err := Record(task(since(-400), overdue(OverdueBumpNext)), events)
	require.NoError(t, err)
	count := func(from, to int) Window {
		w := Window{From: day(from)}
		for n := from; n <= to; n++ {
			switch {
			case n%25 == 0:
				w.Missed++
			case n%10 == 0:
				w.Skipped++
			default:
				w.Done++
			}
		}
		return w
	}
	assert.Equal(t, count(-29, 3), r.Last30, "the last 30 days, and the three done early")
	assert.Equal(t, count(-364, 3), r.Last365)
	assert.Equal(t, day(0), r.LastDone, "done today, for a date to come")
	require.Len(t, r.Recent, RecentMarks)
	assert.Equal(t, day(-10), r.Recent[0].On, "the last 14, oldest first")
	assert.Equal(t, day(3), r.Recent[13].On)
	assert.Equal(t, Skipped, r.Recent[0].Outcome)
	assert.Equal(t, Missed, r.Recent[10].Outcome, "today, the 25th of the series")

	// A count younger than a window: the window is every settled
	// occurrence of the current repeat, from its first day.
	r, err = Record(task(since(-12)), []RecordEvent{before(done(-20, -20)), done(-15, -11), done(-11, -11), skip(-1, -1)})
	require.NoError(t, err)
	assert.Equal(t, Window{From: day(-12), Done: 2, Skipped: 1}, r.Last30,
		"the date carried over from before the change counts in a window that starts with the change")
	assert.Equal(t, r.Last30, r.Last365)
	assert.Equal(t, day(-11), r.LastDone, "the newest completion not undone")

	// A count that began exactly 29 days ago is all of the 30-day window.
	r, err = Record(task(since(-29)), []RecordEvent{done(-29, -29)})
	require.NoError(t, err)
	assert.Equal(t, Window{From: day(-29), Done: 1}, r.Last30)
	assert.Equal(t, Window{From: day(-29), Done: 1}, r.Last365)
	r, err = Record(task(since(-30)), []RecordEvent{done(-30, -30)})
	require.NoError(t, err)
	assert.Equal(t, Window{From: day(-29)}, r.Last30, "a day older than the window")
	assert.Equal(t, Window{From: day(-30), Done: 1}, r.Last365)
}

// Last done is the task's, under any repeat, and the newest by when it
// was written, not by its date; an undone completion is not it.
func TestRecordLastDone(t *testing.T) {
	r, err := Record(task(since(-2)), []RecordEvent{before(done(-5, -5)), before(done(-4, -3)), skip(-1, -1)})
	require.NoError(t, err)
	assert.Equal(t, day(-3), r.LastDone, "done before the repeat changed")
	assert.Equal(t, []Mark{{day(-1), Skipped}}, r.Recent, "the current repeat's only")
	assert.Equal(t, Window{From: day(-2), Skipped: 1}, r.Last30)

	r, err = Record(task(), []RecordEvent{done(-5, -5), done(3, -4), done(-6, -2), reopen(-6, -2)})
	require.NoError(t, err)
	assert.Equal(t, day(-4), r.LastDone, "the completion undone is not the last")

	r, err = Record(task(), []RecordEvent{skip(-1, -1)})
	require.NoError(t, err)
	assert.True(t, r.LastDone.IsZero(), "never done")
	assert.Equal(t, []Mark{{day(-1), Skipped}}, r.Recent)
}

func TestRecordRefuses(t *testing.T) {
	for name, c := range map[string]struct {
		task   RecordTask
		events []RecordEvent
		want   string
	}{
		"a rule ValidateRule refuses": {task(rule("FREQ=DAILY;COUNT=3")), nil, "invalid repeat rule"},
		"an unknown repeat mode":      {task(mode("sometimes")), nil, "unknown repeat mode"},
		"an unknown kind of event":    {task(), []RecordEvent{{Kind: "edited", On: day(0), Day: day(0), Current: true}}, "unknown kind"},
		"a today that is not a date":  {task(func(t *RecordTask) { t.Today = time.Now() }), nil, "today"},
		"an event's day out of range": {task(), []RecordEvent{{Kind: EventSkipped, On: day(0), Day: Date(2201, 1, 1)}}, "day"},
	} {
		_, err := Record(c.task, c.events)
		if assert.Error(t, err, name) {
			assert.Contains(t, err.Error(), c.want, name)
		}
	}
}

// One walk of the rule answers every span that falls on it: the spans of
// many late completions, each anchored on the date the one before moved
// the task to, are answered exactly as a search per span answers them.
func TestRecordWalksOnce(t *testing.T) {
	for _, r := range []string{"FREQ=DAILY", "FREQ=WEEKLY;BYDAY=MO", "FREQ=WEEKLY;INTERVAL=2;BYDAY=TU,TH",
		"FREQ=MONTHLY;BYMONTHDAY=31", "FREQ=MONTHLY;BYDAY=-1FR", "FREQ=YEARLY;BYMONTH=2;BYMONTHDAY=29"} {
		p, err := parseRule(r)
		require.NoError(t, err)
		// Each a day or more late: anchored on an occurrence, passing
		// those up to the day it was done, the next anchored after it.
		var spans []span
		anchor := Date(2020, 1, 1)
		if next, ok, err := p.firstAfter(anchor, anchor); err == nil && ok {
			anchor = next
		}
		for range 300 {
			doneOn := anchor.AddDate(0, 0, 1+len(spans)%9)
			spans = append(spans, span{anchor: anchor, lower: anchor, upper: doneOn})
			next, ok, err := p.firstAfter(anchor, doneOn)
			require.NoError(t, err)
			if !ok {
				break
			}
			anchor = next
		}
		// A date moved by hand, off the series, among them.
		spans = append(spans, span{anchor: Date(2021, 6, 2), lower: Date(2021, 6, 2), upper: Date(2021, 8, 1)})
		got, err := passedOver(p, spans)
		require.NoError(t, err)
		var want []time.Time
		for _, sp := range spans {
			s, err := newSeries(p, sp.anchor)
			require.NoError(t, err)
			within, err := s.between(sp.lower, sp.upper)
			require.NoError(t, err)
			want = append(want, within...)
		}
		assert.ElementsMatch(t, want, got, r)
	}
}
