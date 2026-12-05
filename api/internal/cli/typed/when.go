package typed

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/eswan18/gray/api/internal/cli/dates"
	"github.com/eswan18/gray/api/wire"
)

// A due phrase, a relative date and a repeat are each read in two steps.
// Scan finds their words by shape alone (design 5.4, 5.6): which words
// would be a date, a time or a period, whether or not they name one, so
// that what a marker spans never depends on today. Resolve then checks
// them, in text order, and the first that names nothing makes the whole
// marker text, with one note whose span is the marker's; reading has gone
// on after its last word either way.

// timeRead is a time a phrase reads, by its shape.
type timeRead struct {
	t     wire.TimeOfDay
	shape dates.TimeShape
	word  int // its word
}

// plain reports whether w is a plain word (design 5.2): neither quoted nor
// a quoted name.
func plain(w word) bool { return !w.quoted && !w.named }

// plainTexts are the texts of ws[j:], at most three, up to the first word
// that is not plain: a date's words (a quoted word is never part of one).
func plainTexts(ws []word, j int) []string {
	var texts []string
	for k := j; k < len(ws) && k < j+3 && plain(ws[k]); k++ {
		texts = append(texts, ws[k].text)
	}
	return texts
}

// isWord reports whether ws[k] is the plain word kw, ignoring ASCII case.
func isWord(ws []word, k int, kw string) bool {
	if k >= len(ws) || !plain(ws[k]) {
		return false
	}
	s, ok := keyword(ws[k].text)
	return ok && s == kw
}

// timeAt reads ws[k] as a time by its shape, or nil.
func timeAt(ws []word, k int) *timeRead {
	if k >= len(ws) || !plain(ws[k]) {
		return nil
	}
	t, shape, _ := dates.TimeWord(ws[k].text)
	if shape == dates.NotATime {
		return nil
	}
	return &timeRead{t: t, shape: shape, word: k}
}

// atTime reads an at-time at ws[k] (design 5.4): at and a time, or a time,
// and how many words it takes. at followed by anything else takes nothing.
func atTime(ws []word, k int) (*timeRead, int) {
	if isWord(ws, k, "at") {
		if t := timeAt(ws, k+1); t != nil {
			return t, 2
		}
		return nil, 0
	}
	if t := timeAt(ws, k); t != nil {
		return t, 1
	}
	return nil, 0
}

// dateAt reads a date at ws[k] by its shape, setting seg's date and its
// words, or reports false.
func dateAt(ws []word, k int, seg *segment) bool {
	dr := dates.DateWords(plainTexts(ws, k))
	if dr.Shape == dates.NotADate {
		return false
	}
	seg.date, seg.dateFirst, seg.dateLast = &dr, k, k+dr.Words-1
	seg.last = seg.dateLast
	return true
}

// dueAt reads a due phrase at ws[i], which is due (design 5.4): a date,
// then an at-time; or an at-time, then a date. False when neither follows:
// due is then text.
func dueAt(ws []word, i int) (segment, bool) {
	seg := segment{kind: KindDue, first: i, last: i}
	if dateAt(ws, i+1, &seg) {
		if t, n := atTime(ws, seg.last+1); n > 0 {
			seg.time, seg.last = t, seg.last+n
		}
		return seg, true
	}
	t, n := atTime(ws, i+1)
	if n == 0 {
		return segment{}, false
	}
	seg.time, seg.last, seg.timeFirst = t, i+n, true
	dateAt(ws, seg.last+1, &seg)
	return seg, true
}

// relativeAt reads a relative date at ws[i], a word of design 5.3's row 4,
// and the at-time after it (design 5.4, Q6).
func relativeAt(ws []word, i int) segment {
	seg := segment{kind: KindDate, first: i, last: i}
	dateAt(ws, i, &seg)
	if t, n := atTime(ws, i+1); n > 0 {
		seg.time, seg.last = t, i+n
	}
	return seg
}

// unitWords are the unit words of a period, each to its unit letter.
var unitWords = map[string]string{"day": "d", "days": "d", "week": "w", "weeks": "w", "month": "m", "months": "m",
	"year": "y", "years": "y"}

// fixedPeriods are the periods of one fixed word, each its own preset.
var fixedPeriods = map[string]bool{"day": true, "week": true, "month": true, "year": true, "weekday": true,
	"month-end": true}

// number reads s, one or more ASCII digits, as a number, leading zeros
// ignored and anything over dates.MaxInterval read as dates.MaxInterval+1.
func number(s string) (int, bool) {
	if s == "" {
		return 0, false
	}
	n := 0
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
		n = min(n*10+int(s[i]-'0'), dates.MaxInterval+1)
	}
	return n, true
}

// everyAt reads a repeat at ws[i], which is every (design 5.6): the first
// period that applies to the words after it, or false when none does and
// every is text.
func everyAt(ws []word, i int) (segment, bool) {
	j := i + 1
	if j >= len(ws) || !plain(ws[j]) {
		return segment{}, false
	}
	s, ok := keyword(ws[j].text)
	if !ok {
		return segment{}, false
	}
	seg := segment{kind: KindRepeat, first: i, last: j, periodFirst: j}
	if fixedPeriods[s] {
		return seg.withPreset(s)
	}
	// N and a unit letter.
	if len(s) >= 2 && strings.ContainsRune("dwmy", rune(s[len(s)-1])) {
		if n, ok := number(s[:len(s)-1]); ok {
			return seg.withInterval(n, s[len(s)-1:])
		}
	}
	// N, then a unit word.
	if n, ok := number(s); ok {
		if j+1 < len(ws) && plain(ws[j+1]) {
			if u, ok := keyword(ws[j+1].text); ok && unitWords[u] != "" {
				seg.last = j + 1
				return seg.withInterval(n, unitWords[u])
			}
		}
		return segment{}, false
	}
	// A weekday list: the first word, and while what is taken ends with a
	// comma and another word follows, that word too, joined without the
	// white space between: built once, so that a long list is read in time
	// proportional to its length (TestWeekdayListIsLinear).
	k := j
	var list strings.Builder
	list.WriteString(ws[j].text)
	for strings.HasSuffix(ws[k].text, ",") && k+1 < len(ws) {
		k++
		list.WriteString(ws[k].text)
	}
	preset, ok := weekdayList(list.String())
	if !ok {
		return segment{}, false
	}
	seg.last = k
	return seg.withPreset(preset)
}

// withInterval is seg with the preset N and unit, or, when N is outside 1
// to dates.MaxInterval, shaped but naming no period (design 5.6).
func (seg segment) withInterval(n int, unit string) (segment, bool) {
	switch {
	case n < 1:
		seg.badPeriod = WhyTooSmall
		return seg, true
	case n > dates.MaxInterval:
		seg.badPeriod = WhyTooLarge
		return seg, true
	}
	return seg.withPreset(strconv.Itoa(n) + unit)
}

// withPreset is seg with preset and the rule dates.Every writes for it.
func (seg segment) withPreset(preset string) (segment, bool) {
	rule, none, err := dates.Every(preset)
	if err != nil || none {
		return segment{}, false // no preset typed entry builds is refused
	}
	seg.preset, seg.rule = preset, rule
	return seg, true
}

// weekdayShort are the weekdays' three-letter names, Monday first, as a
// weekday list's preset writes them.
var weekdayShort = []string{"mon", "tue", "wed", "thu", "fri", "sat", "sun"}

// weekdayList reads list as weekday names separated by single commas, with
// no empty name, and returns its preset: each day named once, Monday
// first, in three letters (design 5.6). Every writes the same rule for it
// as for the list as typed, and the preset is never too long for Every.
func weekdayList(list string) (string, bool) {
	var on [7]bool
	for _, name := range strings.Split(list, ",") {
		wd, ok := dates.WeekdayName(name)
		if !ok {
			return "", false
		}
		on[(int(wd)+6)%7] = true // Monday first
	}
	var names []string
	for i, set := range on {
		if set {
			names = append(names, weekdayShort[i])
		}
	}
	return strings.Join(names, ","), true
}

// inRange reports whether d is a date a task may have, 1900-01-01 to
// 2200-12-31 (design 5.4).
func inRange(d wire.Date) bool {
	return !d.Time().Before(dates.FirstDate.Time()) && !d.Time().After(dates.LastDate.Time())
}

// when checks a due phrase's or a relative date's date and time, in text
// order, setting p's: or returns the note about the first that names
// nothing (design 5.4). today is zero when it is not known.
func (r *resolver) when(seg segment, p *Part, today wire.Date) *Note {
	checkDate := func() *Note {
		if seg.date == nil {
			return nil
		}
		why, reason := "", ""
		switch dr := seg.date; {
		case dr.Shape == dates.NoSuchDate && dr.Why == dates.TooFar:
			why, reason = WhyTooFar, ReasonTooFar
		case dr.Shape == dates.NoSuchDate:
			why, reason = WhyNoSuchDay, dr.Detail
		case dr.Date.Relative() && today.IsZero():
			why = WhyNoToday
		default:
			d, err := dr.Date.On(today)
			if err != nil || !inRange(d) {
				why, reason = WhyOutOfRange, ReasonOutOfRange
				break
			}
			p.Date = &d
		}
		if why == "" {
			return nil
		}
		return &Note{Kind: NoteNotADate, Text: r.s.between(seg.dateFirst, seg.dateLast), Why: why, Reason: reason}
	}
	checkTime := func() *Note {
		if seg.time == nil {
			return nil
		}
		if seg.time.shape == dates.NoSuchTime {
			return &Note{Kind: NoteNotATime, Text: r.s.words[seg.time.word].text}
		}
		t := seg.time.t
		p.Time = &t
		return nil
	}
	checks := []func() *Note{checkDate, checkTime}
	if seg.timeFirst {
		checks = []func() *Note{checkTime, checkDate}
	}
	for _, check := range checks {
		if n := check(); n != nil {
			n.Span = p.Span
			return n
		}
	}
	return nil
}

// landing is the days a rule lands on (design 5.11).
type landing struct {
	on func(wire.Date) bool
	// namedDays is true when the rule names weekdays (BYDAY).
	namedDays bool
}

// anyDay is every day: the landing days with no repeat.
var anyDay = landing{on: func(wire.Date) bool { return true }}

// plainRule is the shape of a rule whose landing days typed entry works
// out (design 5.11, which states this expression verbatim for the
// TypeScript port to hold too): wider than what dates.Every writes, since
// INTERVAL may stand beside BYDAY and BYMONTHDAY=-1, be 1 or any size, and
// BYDAY name any days in any order. It compares with case. landsOn adds
// the two constraints it does not hold: BYDAY only with WEEKLY, and
// BYMONTHDAY=-1 only with MONTHLY. Groups: 1 FREQ, 2 INTERVAL, 3 BYDAY, 4
// BYMONTHDAY.
var plainRule = regexp.MustCompile(`^FREQ=(DAILY|WEEKLY|MONTHLY|YEARLY)(;INTERVAL=[1-9][0-9]*)?` +
	`(;BYDAY=(?:MO|TU|WE|TH|FR|SA|SU)(?:,(?:MO|TU|WE|TH|FR|SA|SU))*)?(;BYMONTHDAY=-1)?$`)

// byDayCodes are the weekdays' codes in a rule, Sunday first, as
// time.Weekday numbers them.
var byDayCodes = [7]string{"SU", "MO", "TU", "WE", "TH", "FR", "SA"}

// landsOn is the days rule lands on (design 5.11), or false for a rule of
// another shape, whose days typed entry cannot work out.
func landsOn(rule string) (landing, bool) {
	m := plainRule.FindStringSubmatch(rule)
	if m == nil || (m[3] != "" && m[1] != "WEEKLY") || (m[4] != "" && m[1] != "MONTHLY") {
		return landing{}, false
	}
	switch {
	case m[3] != "":
		days := strings.Split(strings.TrimPrefix(m[3], ";BYDAY="), ",")
		return landing{on: func(d wire.Date) bool { return slices.Contains(days, byDayCodes[d.Time().Weekday()]) },
			namedDays: true}, true
	case m[4] != "":
		return landing{on: func(d wire.Date) bool { return d.Time().AddDate(0, 0, 1).Day() == 1 }}, true
	}
	return anyDay, true
}

// namedDaysStartToday is design Q1's answer, the one place it lives: a
// typed repeat with no date starts on the first day on or after today that
// it lands on, so "every mon,wed,fri" typed on a Friday starts that Friday
// (the cases' 5.4). Were it false, a repeat on named weekdays would never
// start today, as draft 2 of the cases had it (5.4 on Monday 7 December,
// 8.18 on Monday at 14:00), while "due fri" on a Friday keeps meaning next
// week's either way.
const namedDaysStartToday = true

// implied is the first day from today on which l lands, passing over
// today when at is set and earlier than now, compared in whole minutes, or
// when l names weekdays and namedDaysStartToday is false (design 5.11).
// ok is false only when no such day can be written.
func implied(l landing, today wire.Date, at *wire.TimeOfDay, now int) (wire.Date, bool) {
	d := today
	if (at != nil && at.Hour()*60+at.Minute() < now) || (l.namedDays && !namedDaysStartToday) {
		d, _ = nextDay(d)
	}
	// A weekday lands within 7 days, a month's last day within 31.
	for range 32 {
		if d.IsZero() {
			return wire.Date{}, false
		}
		if l.on(d) {
			return d, true
		}
		d, _ = nextDay(d)
	}
	return wire.Date{}, false
}

// nextDay is the day after d, on the civil calendar: midnight UTC, where
// every day has 24 hours.
func nextDay(d wire.Date) (wire.Date, error) {
	t := d.Time().AddDate(0, 0, 1)
	return wire.NewDate(t.Year(), t.Month(), t.Day())
}
