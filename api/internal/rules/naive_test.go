package rules

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// naiveRule is a repeat rule read the slow, literal way: day by day,
// applying RFC 5545's definitions of the parts ValidateRule accepts. It
// shares nothing with the library or with parseRule, so the differential
// test below compares two independent readings of the standard.
type naiveRule struct {
	freq       string
	interval   int
	until      time.Time // zero for none
	byMonth    []int
	byMonthDay []int
	byDay      []naiveWeekday
	bySetPos   []int
	wkst       time.Weekday
}

type naiveWeekday struct {
	n  int // 0 for every such weekday, else the nth (from the end if negative)
	wd time.Weekday
}

var naiveWeekdays = map[string]time.Weekday{
	"SU": time.Sunday, "MO": time.Monday, "TU": time.Tuesday, "WE": time.Wednesday,
	"TH": time.Thursday, "FR": time.Friday, "SA": time.Saturday,
}

// parseNaive reads a rule ValidateRule has accepted.
func parseNaive(rule string) naiveRule {
	r := naiveRule{interval: 1, wkst: time.Monday}
	ints := func(v string) []int {
		var out []int
		for _, s := range strings.Split(v, ",") {
			n, _ := strconv.Atoi(s)
			out = append(out, n)
		}
		return out
	}
	for _, part := range strings.Split(rule, ";") {
		name, value, _ := strings.Cut(part, "=")
		switch name {
		case "FREQ":
			r.freq = value
		case "INTERVAL":
			r.interval, _ = strconv.Atoi(value)
		case "UNTIL":
			// The date part of a date, or of a UTC date-time: inclusive.
			r.until, _ = time.Parse("20060102", value[:8])
		case "BYMONTH":
			r.byMonth = ints(value)
		case "BYMONTHDAY":
			r.byMonthDay = ints(value)
		case "BYSETPOS":
			r.bySetPos = ints(value)
		case "WKST":
			r.wkst = naiveWeekdays[value]
		case "BYDAY":
			for _, item := range strings.Split(value, ",") {
				d := naiveWeekday{wd: naiveWeekdays[item[len(item)-2:]]}
				if len(item) > 2 {
					d.n, _ = strconv.Atoi(item[:len(item)-2])
				}
				r.byDay = append(r.byDay, d)
			}
		}
	}
	return r
}

// dayNumber counts days from 1970-01-01. (time.Duration cannot span the
// whole range of dates: it ends after about 292 years.)
func dayNumber(t time.Time) int {
	return int(t.Unix() / 86400)
}

func daysInMonth(y int, m time.Month) int {
	return Date(y, m+1, 0).Day()
}

// naiveEval finds occurrences of one rule anchored at one date.
type naiveEval struct {
	r      naiveRule
	anchor time.Time
	// numberedInMonth is whether a numbered weekday counts within the
	// month (a monthly rule, or a yearly rule with BYMONTH) rather than
	// within the year.
	numberedInMonth bool
	sets            map[int][]int // a period's first day number -> its matching day numbers
}

func newNaiveEval(rule string, anchor time.Time) *naiveEval {
	r := parseNaive(rule)
	e := &naiveEval{
		r:               r,
		anchor:          anchor,
		numberedInMonth: r.freq == "MONTHLY" || r.freq == "YEARLY" && len(r.byMonth) > 0,
		sets:            map[int][]int{},
	}
	// What the rule leaves out is taken from DTSTART (RFC 5545 3.3.10):
	// the anchor's weekday for a weekly rule, its day for a monthly one, and
	// its month and day for a yearly one.
	if len(r.byMonthDay) == 0 && len(r.byDay) == 0 {
		switch r.freq {
		case "WEEKLY":
			e.r.byDay = []naiveWeekday{{wd: anchor.Weekday()}}
		case "MONTHLY":
			e.r.byMonthDay = []int{anchor.Day()}
		case "YEARLY":
			if len(r.byMonth) == 0 {
				e.r.byMonth = []int{int(anchor.Month())}
			}
			e.r.byMonthDay = []int{anchor.Day()}
		}
	}
	return e
}

// period returns the first day of the interval period that holds d, and its
// length in days: the day, the week from WKST, the month or the year.
func (e *naiveEval) period(d time.Time) (time.Time, int) {
	switch e.r.freq {
	case "WEEKLY":
		back := (int(d.Weekday()) - int(e.r.wkst) + 7) % 7
		return d.AddDate(0, 0, -back), 7
	case "MONTHLY":
		return Date(d.Year(), d.Month(), 1), daysInMonth(d.Year(), d.Month())
	case "YEARLY":
		return Date(d.Year(), 1, 1), Date(d.Year(), 12, 31).YearDay()
	default:
		return d, 1
	}
}

// inPhase is whether the period starting at start is one INTERVAL selects:
// a whole number of intervals after the anchor's period.
func (e *naiveEval) inPhase(start time.Time) bool {
	a, _ := e.period(e.anchor)
	var n int
	switch e.r.freq {
	case "DAILY":
		n = dayNumber(start) - dayNumber(a)
	case "WEEKLY":
		n = (dayNumber(start) - dayNumber(a)) / 7
	case "MONTHLY":
		n = (start.Year()*12 + int(start.Month())) - (a.Year()*12 + int(a.Month()))
	case "YEARLY":
		n = start.Year() - a.Year()
	}
	return n%e.r.interval == 0
}

// matches applies the BY parts other than BYSETPOS: each part present must
// match, and within a part any one value may.
func (e *naiveEval) matches(d time.Time) bool {
	r := e.r
	if len(r.byMonth) > 0 && !slices.Contains(r.byMonth, int(d.Month())) {
		return false
	}
	if len(r.byMonthDay) > 0 {
		dim := daysInMonth(d.Year(), d.Month())
		if !slices.ContainsFunc(r.byMonthDay, func(v int) bool {
			return v > 0 && d.Day() == v || v < 0 && d.Day() == dim+v+1
		}) {
			return false
		}
	}
	if len(r.byDay) > 0 {
		if !slices.ContainsFunc(r.byDay, func(w naiveWeekday) bool {
			if d.Weekday() != w.wd {
				return false
			}
			if w.n == 0 {
				return true
			}
			// Which of its weekday d is, counted from the start and from
			// the end of the month or year.
			var fromStart, fromEnd int
			if e.numberedInMonth {
				fromStart = (d.Day()-1)/7 + 1
				fromEnd = (daysInMonth(d.Year(), d.Month())-d.Day())/7 + 1
			} else {
				fromStart = (d.YearDay()-1)/7 + 1
				fromEnd = (Date(d.Year(), 12, 31).YearDay()-d.YearDay())/7 + 1
			}
			return w.n > 0 && fromStart == w.n || w.n < 0 && fromEnd == -w.n
		}) {
			return false
		}
	}
	return true
}

func (e *naiveEval) isOccurrence(d time.Time) bool {
	if d.Before(e.anchor) || !e.r.until.IsZero() && d.After(e.r.until) {
		return false
	}
	start, length := e.period(d)
	if !e.inPhase(start) {
		return false
	}
	if len(e.r.bySetPos) == 0 {
		return e.matches(d)
	}
	// BYSETPOS picks positions in the whole period's set, before DTSTART
	// and UNTIL remove anything.
	key := dayNumber(start)
	set, ok := e.sets[key]
	if !ok {
		for i := range length {
			if x := start.AddDate(0, 0, i); e.matches(x) {
				set = append(set, dayNumber(x))
			}
		}
		e.sets[key] = set
	}
	for _, p := range e.r.bySetPos {
		i := p - 1
		if p < 0 {
			i = len(set) + p
		}
		if i >= 0 && i < len(set) && set[i] == dayNumber(d) {
			return true
		}
	}
	return false
}

// next returns the first occurrence strictly after lower and not after end.
func (e *naiveEval) next(lower, end time.Time) (time.Time, bool) {
	for d := lower.AddDate(0, 0, 1); !d.After(end); d = d.AddDate(0, 0, 1) {
		if e.isOccurrence(d) {
			return d, true
		}
	}
	return time.Time{}, false
}

// randomRule makes a rule from the parts ValidateRule accepts, and some
// combinations it should refuse, so that both kinds are exercised.
func randomRule(rng *rand.Rand, anchor time.Time) string {
	freq := []string{"DAILY", "WEEKLY", "MONTHLY", "YEARLY"}[rng.IntN(4)]
	parts := []string{"FREQ=" + freq}
	distinct := func(n int, pick func() string) string {
		var out []string
		for len(out) < n {
			if v := pick(); !slices.Contains(out, v) {
				out = append(out, v)
			}
		}
		return strings.Join(out, ",")
	}
	codes := []string{"MO", "TU", "WE", "TH", "FR", "SA", "SU"}

	if rng.IntN(2) == 0 {
		parts = append(parts, fmt.Sprintf("INTERVAL=%d", []int{1, 2, 2, 3, 4, 5, 7, 13}[rng.IntN(8)]))
	}
	byMonth := rng.IntN(3) == 0
	if byMonth {
		parts = append(parts, "BYMONTH="+distinct(1+rng.IntN(3), func() string { return strconv.Itoa(1 + rng.IntN(12)) }))
	}
	if rng.IntN(3) == 0 {
		parts = append(parts, "BYMONTHDAY="+distinct(1+rng.IntN(3), func() string {
			v := []int{1 + rng.IntN(28), 29, 30, 31, -1, -2, -(1 + rng.IntN(31))}[rng.IntN(7)]
			return strconv.Itoa(v)
		}))
	}
	if rng.IntN(2) == 0 {
		numbered := func() string {
			n := 1 + rng.IntN(5)
			if freq == "YEARLY" && !byMonth && rng.IntN(2) == 0 {
				n = 1 + rng.IntN(53)
			}
			if rng.IntN(2) == 0 {
				n = -n
			}
			return strconv.Itoa(n) + codes[rng.IntN(7)]
		}
		plain := func() string { return codes[rng.IntN(7)] }
		switch rng.IntN(5) {
		case 0, 1:
			parts = append(parts, "BYDAY="+distinct(1+rng.IntN(3), plain))
		case 2, 3:
			parts = append(parts, "BYDAY="+distinct(1+rng.IntN(2), numbered))
		default: // mixed, which ValidateRule refuses
			parts = append(parts, "BYDAY="+plain()+","+numbered())
		}
	}
	if rng.IntN(4) == 0 {
		parts = append(parts, "BYSETPOS="+distinct(1+rng.IntN(2), func() string {
			return strconv.Itoa([]int{1, 2, 3, 4, -1, -2, -3, 5, 10, -10, 31}[rng.IntN(11)])
		}))
	}
	if rng.IntN(5) == 0 {
		parts = append(parts, "WKST="+codes[rng.IntN(7)])
	}
	if rng.IntN(5) == 0 {
		until := anchor.AddDate(0, 0, rng.IntN(3000))
		if until.After(maxDate) {
			until = maxDate
		}
		if rng.IntN(2) == 0 {
			parts = append(parts, "UNTIL="+until.Format("20060102"))
		} else {
			parts = append(parts, "UNTIL="+until.Format("20060102")+"T"+fmt.Sprintf("%02d%02d%02d", rng.IntN(24), rng.IntN(60), rng.IntN(60))+"Z")
		}
	}
	rng.Shuffle(len(parts), func(i, j int) { parts[i], parts[j] = parts[j], parts[i] })
	return strings.Join(parts, ";")
}

// TestAgainstNaiveEvaluator compares the search with the naive evaluator on
// thousands of random rules, anchors and lower bounds, each search limited
// to a few years so that the naive walk stays quick.
func TestAgainstNaiveEvaluator(t *testing.T) {
	want := 4000
	if raceSlowdown > 1 {
		want = 400
	}
	rng := rand.New(rand.NewPCG(20261201, 3))
	span := dayNumber(Date(2195, 12, 31)) - dayNumber(minDate)
	accepted, compared, failures := 0, 0, 0
	for tries := 0; accepted < want && tries < 20*want; tries++ {
		anchor := minDate.AddDate(0, 0, rng.IntN(span))
		rule := randomRule(rng, anchor)
		p, err := parseRule(rule)
		if err != nil {
			continue
		}
		accepted++
		naive := newNaiveEval(rule, anchor)
		end := anchor.AddDate(6, 0, 0)
		if p.last.Before(end) {
			end = p.last
		}

		lowers := []time.Time{anchor}
		if extra := anchor.AddDate(0, 0, rng.IntN(2000)); extra.Before(end) {
			lowers = append(lowers, extra)
		}
		for _, lower := range lowers {
			for step := 0; step < 6; step++ {
				got, ok, err := search(p.opt, anchor, lower, end)
				if err != nil {
					t.Fatalf("%s anchor %s: %v", rule, anchor.Format(time.DateOnly), err)
				}
				wantDate, wantOK := naive.next(lower, end)
				compared++
				if ok != wantOK || !got.Equal(wantDate) {
					failures++
					t.Errorf("%s anchor %s after %s: got %s %v, RFC 5545 gives %s %v",
						rule, anchor.Format(time.DateOnly), lower.Format(time.DateOnly),
						got.Format(time.DateOnly), ok, wantDate.Format(time.DateOnly), wantOK)
					if failures >= 20 {
						t.FailNow()
					}
					break
				}
				if !ok {
					break
				}
				lower = got
			}
		}
	}
	if accepted < want {
		t.Fatalf("only %d of the random rules were valid", accepted)
	}
	t.Logf("%d rules, %d comparisons", accepted, compared)
}

// The naive evaluator itself, on dates worked out by hand.
func TestNaiveEvaluator(t *testing.T) {
	cases := []struct {
		rule          string
		anchor, lower time.Time
		want          time.Time
	}{
		{"FREQ=MONTHLY;BYDAY=SU,-1FR", Date(2026, 12, 1), Date(2026, 12, 1), Date(2026, 12, 6)},
		{"FREQ=MONTHLY;BYDAY=SU,-1FR", Date(2026, 12, 1), Date(2026, 12, 20), Date(2026, 12, 25)},
		{"FREQ=YEARLY;BYMONTH=11;BYDAY=4TH,FR", Date(2026, 12, 1), Date(2026, 12, 1), Date(2027, 11, 5)},
		{"FREQ=MONTHLY;BYDAY=MO,1MO", Date(2026, 12, 1), Date(2026, 12, 7), Date(2026, 12, 14)},
		{"FREQ=YEARLY;BYDAY=20MO", Date(1997, 5, 19), Date(1997, 5, 19), Date(1998, 5, 18)},
		{"FREQ=YEARLY;BYMONTH=11;BYDAY=4TH", Date(2026, 1, 1), Date(2026, 1, 1), Date(2026, 11, 26)},
		{"FREQ=MONTHLY;BYDAY=MO,TU,WE,TH,FR;BYSETPOS=-2", Date(1997, 9, 29), Date(1997, 9, 29), Date(1997, 10, 30)},
		{"FREQ=WEEKLY;INTERVAL=2;BYDAY=TU,SU;WKST=SU", Date(1997, 8, 5), Date(1997, 8, 5), Date(1997, 8, 17)},
		{"FREQ=MONTHLY", Date(2027, 1, 31), Date(2027, 1, 31), Date(2027, 3, 31)},
		{"FREQ=YEARLY", Date(2028, 2, 29), Date(2028, 2, 29), Date(2032, 2, 29)},
	}
	for _, c := range cases {
		got, ok := newNaiveEval(c.rule, c.anchor).next(c.lower, maxDate)
		if ok != !c.want.IsZero() || !got.Equal(c.want) {
			t.Errorf("%s from %s: got %s %v, want %s", c.rule, c.lower.Format(time.DateOnly), got.Format(time.DateOnly), ok, c.want.Format(time.DateOnly))
		}
	}
}
