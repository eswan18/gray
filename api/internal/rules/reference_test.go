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

// This file holds a second, deliberately naive reading of repeat rules, and
// compares the package's public functions with it: NextOnSchedule,
// NextAfterCompletion in each mode and FirstOnOrAfter, the arithmetic that
// complete, skip and roll-forward use. TestAgainstNaiveEvaluator compares
// only search() with naiveEval; this compares what callers get, so the
// modes, the anchor each uses, UNTIL, the range of dates and which rules
// count as having a BY part are under test too, each decided here from the
// rule's text and the spec (design section 8), never from parseRule.
//
// The reference finds an occurrence by walking the calendar a day at a time
// from the lower bound and asking of each day whether it is one: the day's
// period (its day, week, month or year) must be a whole number of
// intervals after the anchor's, and the day must be in that period's set,
// which is every day of the period that the BY parts, with what the rule
// leaves out taken from the anchor, select, cut by BYSETPOS. It never jumps
// or computes an occurrence. It shares nothing with naiveEval but Date,
// dayNumber and daysInMonth.

// refRule is a rule's parts by name, as its text gives them.
type refRule map[string]string

func refParse(rule string) refRule {
	r := refRule{}
	for _, part := range strings.Split(rule, ";") {
		name, value, _ := strings.Cut(part, "=")
		r[name] = value
	}
	return r
}

func (r refRule) has(name string) bool { _, ok := r[name]; return ok }

// ints is a list part's numbers.
func (r refRule) ints(name string) []int {
	if !r.has(name) {
		return nil
	}
	var out []int
	for _, s := range strings.Split(r[name], ",") {
		n, err := strconv.Atoi(s)
		if err != nil {
			panic(fmt.Sprintf("reference: %s=%s", name, r[name]))
		}
		out = append(out, n)
	}
	return out
}

var refWeekdays = map[string]time.Weekday{
	"SU": time.Sunday, "MO": time.Monday, "TU": time.Tuesday, "WE": time.Wednesday,
	"TH": time.Thursday, "FR": time.Friday, "SA": time.Saturday,
}

// refHasBy is design 8.2's "a rule pinned to calendar days (any BY* part)":
// from_completion re-anchors only a rule with none. WKST, INTERVAL and
// UNTIL are not BY parts.
func refHasBy(rule string) bool {
	r := refParse(rule)
	return r.has("BYDAY") || r.has("BYMONTHDAY") || r.has("BYMONTH") || r.has("BYSETPOS")
}

// refLast is the last date a rule may occur on: its UNTIL's calendar date,
// which is inclusive whether UNTIL is a date or a UTC date-time, or else
// the end of the range of dates.
func refLast(rule string) time.Time {
	r := refParse(rule)
	last := Date(2200, 12, 31)
	if r.has("UNTIL") {
		u := r["UNTIL"]
		y, _ := strconv.Atoi(u[0:4])
		m, _ := strconv.Atoi(u[4:6])
		d, _ := strconv.Atoi(u[6:8])
		if until := Date(y, time.Month(m), d); until.Before(last) {
			last = until
		}
	}
	return last
}

// refWeekday is one value of BYDAY: n is 0 for every such weekday, else
// which one, counted from the end when negative.
type refWeekday struct {
	n  int
	wd time.Weekday
}

// refEval answers, for one rule and one anchor, whether a day is an
// occurrence. Its parts are read from the rule's text once, and what the
// rule leaves out is taken from the anchor (RFC 5545 3.3.10): a weekly
// rule's weekday, a monthly rule's day of the month, and a yearly rule's
// day of the month and, without BYMONTH, its month.
type refEval struct {
	freq                          string
	interval                      int
	wkst                          time.Weekday
	byMonth, byMonthDay, bySetPos []int
	byDay                         []refWeekday
	anchor, anchorPeriod, last    time.Time
	// The set of the last period asked about: days are asked about in
	// order, so one is enough.
	setOf time.Time
	set   []int
}

func newRefEval(rule string, anchor time.Time) *refEval {
	r := refParse(rule)
	e := &refEval{freq: r["FREQ"], interval: 1, wkst: time.Monday, anchor: anchor, last: refLast(rule),
		byMonth: r.ints("BYMONTH"), byMonthDay: r.ints("BYMONTHDAY"), bySetPos: r.ints("BYSETPOS")}
	if r.has("INTERVAL") {
		e.interval, _ = strconv.Atoi(r["INTERVAL"])
	}
	if r.has("WKST") {
		e.wkst = refWeekdays[r["WKST"]]
	}
	if r.has("BYDAY") {
		for _, item := range strings.Split(r["BYDAY"], ",") {
			w := refWeekday{wd: refWeekdays[item[len(item)-2:]]}
			if len(item) > 2 {
				w.n, _ = strconv.Atoi(item[:len(item)-2])
			}
			e.byDay = append(e.byDay, w)
		}
	}
	if len(e.byMonthDay) == 0 && len(e.byDay) == 0 {
		switch e.freq {
		case "WEEKLY":
			e.byDay = []refWeekday{{wd: anchor.Weekday()}}
		case "MONTHLY":
			e.byMonthDay = []int{anchor.Day()}
		case "YEARLY":
			e.byMonthDay = []int{anchor.Day()}
			if len(e.byMonth) == 0 {
				e.byMonth = []int{int(anchor.Month())}
			}
		}
	}
	e.anchorPeriod = e.periodStart(anchor)
	return e
}

// periodStart is the first day of the period of the rule's frequency that
// holds d: d itself, the week from WKST, the month or the year.
func (e *refEval) periodStart(d time.Time) time.Time {
	switch e.freq {
	case "WEEKLY":
		for d.Weekday() != e.wkst {
			d = d.AddDate(0, 0, -1)
		}
		return d
	case "MONTHLY":
		return Date(d.Year(), d.Month(), 1)
	case "YEARLY":
		return Date(d.Year(), 1, 1)
	}
	return d
}

// nextPeriod is the first day of the period after the one starting at p.
func (e *refEval) nextPeriod(p time.Time) time.Time {
	switch e.freq {
	case "WEEKLY":
		return p.AddDate(0, 0, 7)
	case "MONTHLY":
		return p.AddDate(0, 1, 0)
	case "YEARLY":
		return p.AddDate(1, 0, 0)
	}
	return p.AddDate(0, 0, 1)
}

// inPhase reports whether the period starting at p is a whole number of
// intervals after the anchor's, counting periods.
func (e *refEval) inPhase(p time.Time) bool {
	var n int
	switch e.freq {
	case "WEEKLY":
		n = (dayNumber(p) - dayNumber(e.anchorPeriod)) / 7
	case "MONTHLY":
		n = (p.Year()-e.anchorPeriod.Year())*12 + int(p.Month()) - int(e.anchorPeriod.Month())
	case "YEARLY":
		n = p.Year() - e.anchorPeriod.Year()
	default:
		n = dayNumber(p) - dayNumber(e.anchorPeriod)
	}
	return n%e.interval == 0
}

// periodSet is the occurrences of the period starting at p, as day
// numbers in order, before the anchor and UNTIL take any away: every day of
// the period the BY parts select, then BYSETPOS's picks among them.
func (e *refEval) periodSet(p time.Time) []int {
	if e.set != nil && e.setOf.Equal(p) {
		return e.set
	}
	// A numbered weekday counts within the month in a monthly rule and in a
	// yearly rule with BYMONTH, and within the year in a yearly rule
	// without; each day's place among its weekday's days, from the start
	// and from the end, is counted by walking the month or year.
	numbered := slices.ContainsFunc(e.byDay, func(w refWeekday) bool { return w.n != 0 })
	inMonth := e.freq == "MONTHLY" || e.freq == "YEARLY" && len(e.byMonth) > 0
	fromStart, fromEnd := map[int]int{}, map[int]int{}
	counted := map[int]bool{}
	count := func(d time.Time) {
		first, end := Date(d.Year(), 1, 1), Date(d.Year()+1, 1, 1)
		if inMonth {
			first, end = Date(d.Year(), d.Month(), 1), Date(d.Year(), d.Month()+1, 1)
		}
		if counted[dayNumber(first)] {
			return
		}
		counted[dayNumber(first)] = true
		var seen [7][]int
		for x := first; x.Before(end); x = x.AddDate(0, 0, 1) {
			seen[x.Weekday()] = append(seen[x.Weekday()], dayNumber(x))
		}
		for _, days := range seen {
			for i, n := range days {
				fromStart[n], fromEnd[n] = i+1, len(days)-i
			}
		}
	}

	var days []int
	for d := p; d.Before(e.nextPeriod(p)); d = d.AddDate(0, 0, 1) {
		if len(e.byMonth) > 0 && !slices.Contains(e.byMonth, int(d.Month())) {
			continue
		}
		if len(e.byMonthDay) > 0 {
			length := daysInMonth(d.Year(), d.Month())
			if !slices.Contains(e.byMonthDay, d.Day()) && !slices.Contains(e.byMonthDay, d.Day()-length-1) {
				continue
			}
		}
		n := dayNumber(d)
		if len(e.byDay) > 0 {
			if numbered {
				count(d)
			}
			if !slices.ContainsFunc(e.byDay, func(w refWeekday) bool {
				return w.wd == d.Weekday() && (w.n == 0 || w.n == fromStart[n] || w.n == -fromEnd[n])
			}) {
				continue
			}
		}
		days = append(days, n)
	}
	set := days
	if len(e.bySetPos) > 0 {
		set = nil
		for _, k := range e.bySetPos {
			switch {
			case k > 0 && k <= len(days):
				set = append(set, days[k-1])
			case k < 0 && -k <= len(days):
				set = append(set, days[len(days)+k])
			}
		}
		slices.Sort(set)
	}
	if set == nil {
		set = []int{}
	}
	e.setOf, e.set = p, set
	return set
}

// after is the first occurrence strictly after lower and not after the
// rule's last date.
func (e *refEval) after(lower time.Time) (time.Time, bool) {
	return e.afterUpTo(lower, e.last)
}

// afterUpTo is the first occurrence strictly after lower and not after end
// or the rule's last date. It asks of each day in turn whether it is one:
// after the anchor, in a period the interval selects, and in that
// period's set. Every day of a period the interval does not select gets
// the same answer, so the walk goes on from the next period.
func (e *refEval) afterUpTo(lower, end time.Time) (time.Time, bool) {
	if e.last.Before(end) {
		end = e.last
	}
	d := lower.AddDate(0, 0, 1)
	for !d.After(end) {
		p := e.periodStart(d)
		if !e.inPhase(p) {
			d = e.nextPeriod(p)
			continue
		}
		if !d.Before(e.anchor) && slices.Contains(e.periodSet(p), dayNumber(d)) {
			return d, true
		}
		d = d.AddDate(0, 0, 1)
	}
	return time.Time{}, false
}

// refOutcome is what one of the public functions returned, or what the
// reference says it should.
type refOutcome struct {
	next time.Time
	ok   bool
	err  bool
}

func (o refOutcome) String() string {
	switch {
	case o.err:
		return "an error"
	case !o.ok:
		return "none"
	}
	return o.next.Format(time.DateOnly)
}

func outcome(next time.Time, ok bool, err error) refOutcome {
	if err != nil {
		return refOutcome{err: true}
	}
	return refOutcome{next: next, ok: ok}
}

func refInRange(d time.Time) bool { return !d.Before(Date(1900, 1, 1)) && !d.After(Date(2200, 12, 31)) }

// The reference's answers, from design sections 8.2 to 8.4.

func refNextOnSchedule(rule string, due time.Time) refOutcome {
	if !refInRange(due) {
		return refOutcome{err: true}
	}
	next, ok := newRefEval(rule, due).after(due)
	return refOutcome{next: next, ok: ok}
}

func refNextAfterCompletion(rule string, mode RepeatMode, due, today time.Time) refOutcome {
	if !refInRange(due) || !refInRange(today) {
		return refOutcome{err: true}
	}
	later := due
	if today.After(due) {
		later = today
	}
	var next time.Time
	var ok bool
	switch {
	case mode == RepeatSchedule:
		next, ok = newRefEval(rule, due).after(due)
	case mode == RepeatAfterToday, mode == RepeatFromCompletion && refHasBy(rule):
		next, ok = newRefEval(rule, due).after(later)
	case mode == RepeatFromCompletion:
		// Re-anchored at today: may be before due.
		next, ok = newRefEval(rule, today).after(today)
	default:
		return refOutcome{err: true}
	}
	return refOutcome{next: next, ok: ok}
}

func refFirstOnOrAfter(rule string, due, today time.Time) refOutcome {
	if !refInRange(due) || !refInRange(today) {
		return refOutcome{err: true}
	}
	if !today.After(due) {
		return refOutcome{next: due, ok: true}
	}
	next, ok := newRefEval(rule, due).after(today.AddDate(0, 0, -1))
	return refOutcome{next: next, ok: ok}
}

// refShape is one combination of parts a rule may have.
type refShape struct {
	freq                                    string
	interval, byMonth, byMonthDay, bySetPos bool
	byDay                                   string // "", "plain" or "numbered"
	wkst                                    bool
	until                                   string // "", "date" or "datetime"
}

func (s refShape) String() string {
	parts := []string{s.freq}
	for name, on := range map[string]bool{"INTERVAL": s.interval, "BYMONTH": s.byMonth, "BYMONTHDAY": s.byMonthDay,
		"BYSETPOS": s.bySetPos, "WKST": s.wkst} {
		if on {
			parts = append(parts, name)
		}
	}
	slices.Sort(parts[1:])
	if s.byDay != "" {
		parts = append(parts, "BYDAY "+s.byDay)
	}
	if s.until != "" {
		parts = append(parts, "UNTIL "+s.until)
	}
	return strings.Join(parts, " ")
}

// refShapes is every combination of parts the server accepts, by
// ValidateRule's documented rules: BYMONTHDAY in any frequency but weekly;
// numbered weekdays only in monthly and yearly rules, never mixed with
// plain ones; BYSETPOS only in monthly and yearly rules, with another BY
// part to choose from.
func refShapes() []refShape {
	var out []refShape
	for _, freq := range []string{"DAILY", "WEEKLY", "MONTHLY", "YEARLY"} {
		monthlyOrYearly := freq == "MONTHLY" || freq == "YEARLY"
		for bits := range 1 << 4 {
			for _, byDay := range []string{"", "plain", "numbered"} {
				for _, until := range []string{"", "date", "datetime"} {
					s := refShape{freq: freq, interval: bits&1 != 0, byMonth: bits&2 != 0, byMonthDay: bits&4 != 0,
						bySetPos: bits&8 != 0, byDay: byDay, until: until}
					switch {
					case s.byMonthDay && freq == "WEEKLY",
						byDay == "numbered" && !monthlyOrYearly,
						s.bySetPos && !monthlyOrYearly,
						s.bySetPos && !s.byMonth && !s.byMonthDay && byDay == "":
						continue
					}
					out = append(out, s)
					if s.freq == "WEEKLY" || bits == 0 {
						// WKST changes a weekly rule's periods; elsewhere one
						// combination with it is enough.
						w := s
						w.wkst = true
						out = append(out, w)
					}
				}
			}
		}
	}
	return out
}

// refRuleOf makes a rule of shape s, its values chosen by rng within what
// ValidateRule accepts, around anchor.
func refRuleOf(rng *rand.Rand, s refShape, anchor time.Time) string {
	distinct := func(n int, pick func() int) []int {
		var out []int
		for len(out) < n {
			if v := pick(); v != 0 && !slices.Contains(out, v) {
				out = append(out, v)
			}
		}
		return out
	}
	join := func(vs []int, suffix func(i int) string) string {
		var out []string
		for i, v := range vs {
			out = append(out, strconv.Itoa(v)+suffix(i))
		}
		return strings.Join(out, ",")
	}
	none := func(int) string { return "" }
	codes := []string{"MO", "TU", "WE", "TH", "FR", "SA", "SU"}
	parts := []string{"FREQ=" + s.freq}
	if s.interval {
		parts = append(parts, "INTERVAL="+strconv.Itoa([]int{1, 2, 3, 4, 5, 7, 12, 13, 52, 100, 1000}[rng.IntN(11)]))
	}
	if s.byMonth {
		parts = append(parts, "BYMONTH="+join(distinct(1+rng.IntN(4), func() int { return 1 + rng.IntN(12) }), none))
	}
	if s.byMonthDay {
		parts = append(parts, "BYMONTHDAY="+join(distinct(1+rng.IntN(3), func() int {
			return []int{1 + rng.IntN(31), 28, 29, 30, 31, -1, -2, -(1 + rng.IntN(31))}[rng.IntN(8)]
		}), none))
	}
	switch s.byDay {
	case "plain":
		var picked []string
		for _, i := range rng.Perm(7)[:1+rng.IntN(4)] {
			picked = append(picked, codes[i])
		}
		parts = append(parts, "BYDAY="+strings.Join(picked, ","))
	case "numbered":
		limit := 5
		if s.freq == "YEARLY" && !s.byMonth {
			limit = 53
		}
		var items []string
		seen := map[string]bool{}
		for len(items) < 1+rng.IntN(3) {
			n := 1 + rng.IntN(limit)
			if rng.IntN(3) == 0 {
				n = 1 + rng.IntN(min(limit, 5))
			}
			if rng.IntN(2) == 0 {
				n = -n
			}
			item := strconv.Itoa(n) + codes[rng.IntN(7)]
			if !seen[item] {
				seen[item] = true
				items = append(items, item)
			}
		}
		parts = append(parts, "BYDAY="+strings.Join(items, ","))
	}
	if s.bySetPos {
		parts = append(parts, "BYSETPOS="+join(distinct(1+rng.IntN(2), func() int {
			return []int{1, 2, 3, 4, 5, -1, -2, -3, 10, -10, 31, 366, -366}[rng.IntN(13)]
		}), none))
	}
	if s.wkst {
		parts = append(parts, "WKST="+codes[rng.IntN(7)])
	}
	if s.until != "" {
		// Around the anchor, before it too, and now and then the last
		// day of the range.
		until := anchor.AddDate(0, 0, rng.IntN(4000)-500)
		switch {
		case rng.IntN(10) == 0, until.After(Date(2200, 12, 31)):
			until = Date(2200, 12, 31)
		case until.Before(Date(1900, 1, 1)):
			until = Date(1900, 1, 1)
		}
		v := until.Format("20060102")
		if s.until == "datetime" {
			v += fmt.Sprintf("T%02d%02d%02dZ", rng.IntN(24), rng.IntN(60), rng.IntN(60))
		}
		parts = append(parts, "UNTIL="+v)
	}
	rng.Shuffle(len(parts), func(i, j int) { parts[i], parts[j] = parts[j], parts[i] })
	return strings.Join(parts, ";")
}

// refAnchor picks a date of interest: anywhere in the range, a month's last
// days, a leap day, or the first or last days of the range.
func refAnchor(rng *rand.Rand) time.Time {
	first, last := Date(1900, 1, 1), Date(2200, 12, 31)
	switch rng.IntN(6) {
	case 0:
		// The 28th to the 31st of some month (normalised when the month is
		// shorter).
		return clampRange(Date(1900+rng.IntN(301), time.Month(1+rng.IntN(12)), 28+rng.IntN(4)))
	case 1:
		leap := []int{1904, 1996, 2000, 2024, 2028, 2096, 2104, 2196}[rng.IntN(8)]
		return Date(leap, 2, 29)
	case 2:
		return first.AddDate(0, 0, rng.IntN(60))
	case 3:
		return last.AddDate(0, 0, -rng.IntN(60))
	case 4:
		// Around the turn of a year that is not a leap year though
		// divisible by four.
		y := []int{1900, 2100, 2200}[rng.IntN(3)]
		return clampRange(Date(y, 2, 20).AddDate(0, 0, rng.IntN(20)))
	}
	return first.AddDate(0, 0, rng.IntN(dayNumber(last)-dayNumber(first)+1))
}

func clampRange(d time.Time) time.Time {
	switch {
	case d.Before(Date(1900, 1, 1)):
		return Date(1900, 1, 1)
	case d.After(Date(2200, 12, 31)):
		return Date(2200, 12, 31)
	}
	return d
}

// refToday picks a today for a due date: the same day, a little before or
// after, a long time after, or an end of the range.
func refToday(rng *rand.Rand, due time.Time) time.Time {
	switch rng.IntN(8) {
	case 0:
		return due
	case 1:
		return Date(2200, 12, 31)
	case 2:
		return Date(1900, 1, 1)
	case 3:
		return clampRange(due.AddDate(rng.IntN(40), 0, rng.IntN(365)))
	}
	return clampRange(due.AddDate(0, 0, rng.IntN(800)-200))
}

// TestPublicFunctionsAgainstTheReference runs every shape of rule the
// server accepts, several times each with values and dates chosen at
// random, through each public function, and compares the answers with the
// reference's. Every rule made is one ValidateRule must accept, so the test
// also checks validation against its documented rules in that direction.
func TestPublicFunctionsAgainstTheReference(t *testing.T) {
	// Under the race detector, which slows the walks twentyfold and has no
	// goroutines to watch here, one rule of every third shape.
	perShape, every := 3, 1
	if raceSlowdown > 1 {
		perShape, every = 1, 3
	}
	rng := rand.New(rand.NewPCG(20261204, 5))
	shapes := refShapes()
	compared, failures := 0, 0
	for i, shape := range shapes {
		if i%every != 0 {
			continue
		}
		for range perShape {
			due := refAnchor(rng)
			rule := refRuleOf(rng, shape, due)
			if err := ValidateRule(rule); err != nil {
				failures++
				t.Errorf("ValidateRule refused %q (%s), a rule of a shape it accepts: %v", rule, shape, err)
				continue
			}
			today := refToday(rng, due)
			compared += compareWithReference(t, rule, due, today, &failures)
			// UNTIL on the very occurrence a function answers, which a
			// random UNTIL seldom is: its own date is still one.
			if shape.until != "" {
				if next := refNextOnSchedule(rule, due); next.ok {
					suffix := ""
					if shape.until == "datetime" {
						suffix = "T000000Z"
					}
					bounded := withUntil(rule, next.next.Format("20060102")+suffix)
					compared += compareWithReference(t, bounded, due, today, &failures)
					compared += compareWithReference(t, bounded, due, next.next, &failures)
				}
			}
			if failures > 20 {
				t.FailNow()
			}
		}
	}
	t.Logf("%d shapes, %d comparisons", len(shapes), compared)
}

// withUntil is rule with its UNTIL, which it has, replaced by until.
func withUntil(rule, until string) string {
	parts := strings.Split(rule, ";")
	for i, p := range parts {
		if strings.HasPrefix(p, "UNTIL=") {
			parts[i] = "UNTIL=" + until
		}
	}
	return strings.Join(parts, ";")
}

// compareWithReference compares each public function's answer for rule,
// due and today with the reference's, counting failures, and returns how
// many answers it compared.
func compareWithReference(t *testing.T, rule string, due, today time.Time, failures *int) int {
	t.Helper()
	compared := 0
	check := func(name string, got, want refOutcome) {
		t.Helper()
		compared++
		if got != want {
			*failures++
			t.Errorf("%s(%q, due %s, today %s) = %s, the reference gives %s", name, rule,
				due.Format(time.DateOnly), today.Format(time.DateOnly), got, want)
		}
	}
	check("NextOnSchedule", outcome(NextOnSchedule(rule, due)), refNextOnSchedule(rule, due))
	for _, mode := range []RepeatMode{RepeatSchedule, RepeatAfterToday, RepeatFromCompletion} {
		check("NextAfterCompletion "+string(mode), outcome(NextAfterCompletion(rule, mode, due, today)),
			refNextAfterCompletion(rule, mode, due, today))
	}
	check("FirstOnOrAfter", outcome(FirstOnOrAfter(rule, due, today)), refFirstOnOrAfter(rule, due, today))
	return compared
}

// sweepWindow is how far past each search's lower bound
// TestMonthEndsAndLeapDaysAgainstTheReference asks the reference to look:
// past the eight years between 29 February 2096 and 2104.
const sweepWindow = 9 * 366

// compareWithin is compareWithReference for answers up to window days past
// each search's lower bound, so that a rule that never occurs again does
// not walk the reference to 2200: what the reference finds there must be
// the answer, and when it finds nothing, so must the function, or a later
// date.
func compareWithin(t *testing.T, rule string, due, today time.Time, window int, failures *int) int {
	t.Helper()
	later := due
	if today.After(due) {
		later = today
	}
	fcAnchor, fcLower := today, today
	if refHasBy(rule) {
		fcAnchor, fcLower = due, later
	}
	type call struct {
		name          string
		got           refOutcome
		anchor, lower time.Time
	}
	calls := []call{
		{"NextOnSchedule", outcome(NextOnSchedule(rule, due)), due, due},
		{"NextAfterCompletion schedule", outcome(NextAfterCompletion(rule, RepeatSchedule, due, today)), due, due},
		{"NextAfterCompletion after_today", outcome(NextAfterCompletion(rule, RepeatAfterToday, due, today)), due, later},
		{"NextAfterCompletion from_completion", outcome(NextAfterCompletion(rule, RepeatFromCompletion, due, today)), fcAnchor, fcLower},
	}
	if today.After(due) {
		calls = append(calls, call{"FirstOnOrAfter", outcome(FirstOnOrAfter(rule, due, today)), due, today.AddDate(0, 0, -1)})
	}
	for _, c := range calls {
		end := c.lower.AddDate(0, 0, window)
		want, found := newRefEval(rule, c.anchor).afterUpTo(c.lower, end)
		if c.got.err || found && (!c.got.ok || !c.got.next.Equal(want)) || !found && c.got.ok && !c.got.next.After(end) {
			*failures++
			t.Errorf("%s(%q, due %s, today %s) = %s, the reference gives %s up to %s", c.name, rule,
				due.Format(time.DateOnly), today.Format(time.DateOnly), c.got,
				refOutcome{next: want, ok: found}, end.Format(time.DateOnly))
		}
	}
	return len(calls)
}

// Month ends and leap days, every way the rules that keep the anchor's day
// meet them: the 28th to the 31st of every month and 29 February of leap
// years, under plain monthly and yearly rules with several intervals and
// with BYMONTH, from the next day to a century later. A monthly rule on the
// 31st skips the months without one, and a yearly rule on 29 February
// recurs only in leap years, 2100 not among them (design 8.2).
func TestMonthEndsAndLeapDaysAgainstTheReference(t *testing.T) {
	rules := []string{"FREQ=MONTHLY", "FREQ=MONTHLY;INTERVAL=2", "FREQ=MONTHLY;INTERVAL=5", "FREQ=MONTHLY;INTERVAL=12",
		"FREQ=YEARLY", "FREQ=YEARLY;INTERVAL=2", "FREQ=YEARLY;INTERVAL=3", "FREQ=YEARLY;INTERVAL=4",
		"FREQ=YEARLY;BYMONTH=2", "FREQ=YEARLY;BYMONTH=2,3", "FREQ=MONTHLY;BYMONTHDAY=-1", "FREQ=MONTHLY;BYMONTHDAY=29,30,31"}
	var anchors []time.Time
	for _, y := range []int{2027, 2028} {
		for m := time.January; m <= time.December; m++ {
			for d := 28; d <= daysInMonth(y, m); d++ {
				anchors = append(anchors, Date(y, m, d))
			}
		}
	}
	for _, y := range []int{1904, 1996, 2000, 2096, 2196} {
		anchors = append(anchors, Date(y, 2, 29))
	}
	// Under the race detector, every sixth anchor, and fewer todays.
	step, laters := 1, [][3]int{{0, 0, 1}, {0, 1, 0}, {1, 0, 0}, {3, 0, 0}, {4, 0, 1}, {7, 2, 0}, {100, 0, 0}}
	if raceSlowdown > 1 {
		step, laters = 6, [][3]int{{0, 0, 1}, {4, 0, 1}, {100, 0, 0}}
	}
	failures, compared := 0, 0
	for _, rule := range rules {
		for i, due := range anchors {
			if i%step != 0 {
				continue
			}
			for _, l := range laters {
				later := due.AddDate(l[0], l[1], l[2])
				compared += compareWithin(t, rule, due, clampRange(later), sweepWindow, &failures)
			}
			if failures > 20 {
				t.FailNow()
			}
		}
	}
	t.Logf("%d comparisons", compared)
}

// The bounds of the range: a date outside it is an error, in every function
// and in the reference alike, and nothing is ever answered past its end.
func TestPublicFunctionsAtTheEndsOfTheRange(t *testing.T) {
	before, after := Date(1899, 12, 31), Date(2201, 1, 1)
	first, last := Date(1900, 1, 1), Date(2200, 12, 31)
	for _, rule := range []string{"FREQ=DAILY", "FREQ=YEARLY", "FREQ=MONTHLY;BYMONTHDAY=-1", "FREQ=WEEKLY;INTERVAL=1000",
		"FREQ=YEARLY;BYMONTH=2;BYMONTHDAY=29", "FREQ=DAILY;UNTIL=22001231", "FREQ=DAILY;UNTIL=19000101T235959Z"} {
		for _, due := range []time.Time{before, first, last, after} {
			for _, today := range []time.Time{before, first, last, after} {
				name := fmt.Sprintf("%s due %s today %s", rule, due.Format(time.DateOnly), today.Format(time.DateOnly))
				if got, want := outcome(NextOnSchedule(rule, due)), refNextOnSchedule(rule, due); got != want {
					t.Errorf("NextOnSchedule %s: %s, the reference gives %s", name, got, want)
				}
				for _, mode := range []RepeatMode{RepeatSchedule, RepeatAfterToday, RepeatFromCompletion} {
					got, want := outcome(NextAfterCompletion(rule, mode, due, today)), refNextAfterCompletion(rule, mode, due, today)
					if got != want {
						t.Errorf("NextAfterCompletion %s %s: %s, the reference gives %s", mode, name, got, want)
					}
				}
				if got, want := outcome(FirstOnOrAfter(rule, due, today)), refFirstOnOrAfter(rule, due, today); got != want {
					t.Errorf("FirstOnOrAfter %s: %s, the reference gives %s", name, got, want)
				}
			}
		}
	}
}

// The reference itself, on answers worked out by hand: month ends, leap
// days, intervals, the modes and UNTIL.
func TestTheReference(t *testing.T) {
	d := Date
	cases := []struct {
		name string
		got  refOutcome
		want time.Time // zero for none
	}{
		{"31st skips short months", refNextOnSchedule("FREQ=MONTHLY", d(2027, 1, 31)), d(2027, 3, 31)},
		{"last day of February", refNextOnSchedule("FREQ=MONTHLY;BYMONTHDAY=-1", d(2027, 1, 31)), d(2027, 2, 28)},
		{"leap day every four years", refNextOnSchedule("FREQ=YEARLY", d(2028, 2, 29)), d(2032, 2, 29)},
		{"2100 is not a leap year", refNextOnSchedule("FREQ=YEARLY", d(2096, 2, 29)), d(2104, 2, 29)},
		{"every other week from Sunday", refNextOnSchedule("FREQ=WEEKLY;INTERVAL=2;BYDAY=TU,SU;WKST=SU", d(1997, 8, 5)), d(1997, 8, 17)},
		{"every other week from Monday", refNextOnSchedule("FREQ=WEEKLY;INTERVAL=2;BYDAY=TU,SU", d(1997, 8, 5)), d(1997, 8, 10)},
		{"second-to-last weekday", refNextOnSchedule("FREQ=MONTHLY;BYDAY=MO,TU,WE,TH,FR;BYSETPOS=-2", d(1997, 9, 29)), d(1997, 10, 30)},
		{"20th Monday of the year", refNextOnSchedule("FREQ=YEARLY;BYDAY=20MO", d(1997, 5, 19)), d(1998, 5, 18)},
		{"Thanksgiving", refNextOnSchedule("FREQ=YEARLY;BYMONTH=11;BYDAY=4TH", d(2026, 1, 1)), d(2026, 11, 26)},
		{"BYMONTH keeps the anchor's day", refNextOnSchedule("FREQ=YEARLY;BYMONTH=3", d(2026, 3, 10)), d(2027, 3, 10)},
		{"UNTIL is inclusive", refNextOnSchedule("FREQ=DAILY;UNTIL=20261205", d(2026, 12, 4)), d(2026, 12, 5)},
		{"UNTIL's time is ignored", refNextOnSchedule("FREQ=DAILY;UNTIL=20261205T000000Z", d(2026, 12, 4)), d(2026, 12, 5)},
		{"after UNTIL, none", refNextOnSchedule("FREQ=DAILY;UNTIL=20261205", d(2026, 12, 5)), time.Time{}},
		{"none after the range", refNextOnSchedule("FREQ=YEARLY", d(2200, 3, 1)), time.Time{}},
		{"schedule may stay in the past", refNextAfterCompletion("FREQ=WEEKLY;INTERVAL=2", RepeatSchedule, d(2026, 11, 1), d(2026, 12, 10)), d(2026, 11, 15)},
		{"after_today", refNextAfterCompletion("FREQ=WEEKLY;INTERVAL=2", RepeatAfterToday, d(2026, 11, 1), d(2026, 12, 10)), d(2026, 12, 13)},
		{"from_completion re-anchors", refNextAfterCompletion("FREQ=DAILY;INTERVAL=14", RepeatFromCompletion, d(2026, 12, 20), d(2026, 12, 1)), d(2026, 12, 15)},
		{"from_completion with BYMONTH", refNextAfterCompletion("FREQ=YEARLY;BYMONTH=3", RepeatFromCompletion, d(2026, 3, 10), d(2026, 12, 3)), d(2027, 3, 10)},
		{"from_completion keeps UNTIL", refNextAfterCompletion("FREQ=DAILY;INTERVAL=14;UNTIL=20261214", RepeatFromCompletion, d(2026, 11, 1), d(2026, 12, 1)), time.Time{}},
		{"roll to today", refFirstOnOrAfter("FREQ=DAILY", d(2026, 11, 1), d(2026, 12, 4)), d(2026, 12, 4)},
		{"roll past today", refFirstOnOrAfter("FREQ=WEEKLY", d(2026, 11, 2), d(2026, 12, 4)), d(2026, 12, 7)},
		{"not overdue: no move", refFirstOnOrAfter("FREQ=WEEKLY;UNTIL=20200101", d(2026, 12, 4), d(2026, 12, 4)), d(2026, 12, 4)},
	}
	for _, c := range cases {
		want := refOutcome{next: c.want, ok: !c.want.IsZero()}
		if c.got != want {
			t.Errorf("%s: the reference gives %s, want %s", c.name, c.got, want)
		}
	}
}
