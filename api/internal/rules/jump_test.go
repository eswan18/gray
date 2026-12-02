package rules

import (
	"math/rand/v2"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The search moves its anchor forward by whole periods of the rule before it
// walks (jumpAnchor), so that a rule anchored long before its lower bound is
// not walked occurrence by occurrence from the anchor. That must change no
// answer: on random rules, anchors and lower bounds decades apart, the
// jumped search gives what the plain walk from the original anchor gives.
func TestJumpChangesNoAnswer(t *testing.T) {
	want := 3000
	if raceSlowdown > 1 {
		want = 300
	}
	rng := rand.New(rand.NewPCG(20261201, 9))
	span := dayNumber(maxDate) - dayNumber(minDate)
	accepted, jumped := 0, 0
	for tries := 0; accepted < want && tries < 20*want; tries++ {
		anchor := minDate.AddDate(0, 0, rng.IntN(span))
		rule := randomRule(rng, anchor)
		p, err := parseRule(rule)
		if err != nil {
			continue
		}
		accepted++
		// Lower bounds from days to decades after the anchor; the walk from
		// the anchor is bounded by maxYields, so the far ones stay within
		// about 60 years.
		for _, days := range []int{0, 1, 6, 30 + rng.IntN(400), 365*3 + rng.IntN(3000), 365*20 + rng.IntN(365*40)} {
			lower := anchor.AddDate(0, 0, days)
			if lower.After(maxDate) {
				continue
			}
			if !jumpAnchor(p.opt, anchor, lower).Equal(anchor) {
				jumped++
			}
			got, ok, err := searchUpTo(p.opt, anchor, lower, p.last, maxYields)
			require.NoError(t, err, rule)
			wantDate, wantOK, err := walk(p.opt, anchor, lower, p.last, maxYields)
			require.NoError(t, err, rule)
			if ok != wantOK || !got.Equal(wantDate) {
				t.Fatalf("%s anchor %s after %s: jumped %s %v, walked %s %v (jumped to %s)", rule,
					anchor.Format(time.DateOnly), lower.Format(time.DateOnly), got.Format(time.DateOnly), ok,
					wantDate.Format(time.DateOnly), wantOK, jumpAnchor(p.opt, anchor, lower).Format(time.DateOnly))
			}
			// And the naive reading of RFC 5545, which shares nothing with
			// the library, within six years of the lower bound.
			end := lower.AddDate(6, 0, 0)
			if p.last.Before(end) {
				end = p.last
			}
			got, ok, err = searchUpTo(p.opt, anchor, lower, end, maxYields)
			require.NoError(t, err, rule)
			naiveDate, naiveOK := newNaiveEval(rule, anchor).next(lower, end)
			if ok != naiveOK || !got.Equal(naiveDate) {
				t.Fatalf("%s anchor %s after %s: jumped %s %v, RFC 5545 gives %s %v", rule,
					anchor.Format(time.DateOnly), lower.Format(time.DateOnly), got.Format(time.DateOnly), ok,
					naiveDate.Format(time.DateOnly), naiveOK)
			}
		}
	}
	require.Equal(t, want, accepted)
	assert.Greater(t, jumped, want, "most searches jump")
	t.Logf("%d rules, %d searches that jumped", accepted, jumped)
}

// The jump keeps what a rule takes from its anchor: the weekday of a weekly
// rule, the day of the month of a monthly one and the day and month of a
// yearly one, with the interval's phase. Where the anchor's day does not
// exist in the period it would land in, it lands in an earlier period that
// has it.
func TestJumpAnchor(t *testing.T) {
	cases := []struct {
		rule        string
		anchor, low time.Time
		want        time.Time
	}{
		{"FREQ=DAILY", Date(1900, 1, 1), Date(2200, 12, 30), Date(2200, 12, 30)},
		{"FREQ=DAILY;INTERVAL=3", Date(2026, 1, 1), Date(2026, 1, 11), Date(2026, 1, 10)},
		{"FREQ=WEEKLY;INTERVAL=2", Date(2026, 12, 2), Date(2027, 1, 12), Date(2026, 12, 30)},
		{"FREQ=WEEKLY;BYDAY=MO,FR", Date(2026, 12, 2), Date(2026, 12, 9), Date(2026, 12, 9)},
		{"FREQ=MONTHLY", Date(2026, 1, 31), Date(2026, 5, 10), Date(2026, 3, 31)},
		{"FREQ=MONTHLY", Date(2026, 1, 31), Date(2026, 5, 31), Date(2026, 5, 31)},
		{"FREQ=MONTHLY;INTERVAL=3", Date(2026, 1, 15), Date(2026, 12, 20), Date(2026, 10, 15)},
		{"FREQ=MONTHLY;INTERVAL=3", Date(2026, 1, 15), Date(2026, 10, 14), Date(2026, 7, 15)},
		{"FREQ=YEARLY", Date(2000, 2, 29), Date(2026, 12, 1), Date(2024, 2, 29)},
		{"FREQ=YEARLY", Date(2096, 2, 29), Date(2103, 12, 31), Date(2096, 2, 29)},
		{"FREQ=YEARLY;INTERVAL=5", Date(1900, 6, 1), Date(2026, 5, 31), Date(2025, 6, 1)},
		{"FREQ=YEARLY;INTERVAL=5", Date(1900, 6, 1), Date(2025, 5, 31), Date(2020, 6, 1)},
		// Nothing to jump.
		{"FREQ=DAILY", Date(2026, 12, 1), Date(2026, 12, 1), Date(2026, 12, 1)},
		{"FREQ=YEARLY", Date(2026, 12, 1), Date(2027, 11, 30), Date(2026, 12, 1)},
	}
	for _, c := range cases {
		p, err := parseRule(c.rule)
		require.NoError(t, err, c.rule)
		got := jumpAnchor(p.opt, c.anchor, c.low)
		assert.Equal(t, c.want, got, "%s from %s to %s", c.rule, c.anchor.Format(time.DateOnly), c.low.Format(time.DateOnly))
		assert.False(t, got.After(c.low))
		assert.False(t, got.Before(c.anchor))
	}
}

// With the jump, even the densest rule anchored at the start of the range
// finds its occurrence at the end quickly, and roll-forward's search no
// longer gives up on a task that is merely long overdue.
func TestFirstOnOrAfterFromLongAgo(t *testing.T) {
	got, ok, err := FirstOnOrAfter("FREQ=DAILY", Date(1950, 1, 1), Date(1950, 1, 1).AddDate(0, 0, maxRollOccurrences+5))
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, Date(1950, 1, 1).AddDate(0, 0, maxRollOccurrences+5), got)

	for rule, want := range map[string]time.Time{
		"FREQ=DAILY":                             maxDate,
		"FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR,SA,SU": maxDate,
		"FREQ=MONTHLY;BYDAY=MO,TU,WE,TH,FR,SA,SU;BYMONTHDAY=" + seq(1, 31, "") + ";BYSETPOS=" + seq(1, 31, ""): maxDate,
		"FREQ=MONTHLY;BYMONTHDAY=-1":           maxDate,
		"FREQ=YEARLY;BYMONTH=12;BYMONTHDAY=31": maxDate,
	} {
		elapsed := fastest(3, func() {
			got, ok, err = FirstOnOrAfter(rule, minDate, maxDate)
			require.NoError(t, err, rule)
		})
		require.True(t, ok, rule)
		assert.Equal(t, want, got, rule)
		assert.Less(t, elapsed, time.Duration(raceSlowdown)*5*time.Millisecond, rule)
	}
}

// The limit on the occurrences one FirstOnOrAfter search reads stays, as a
// backstop behind the jump: a search that reads its limit before passing
// its lower bound gives up.
func TestTheSearchLimitIsABackstop(t *testing.T) {
	p, err := parseRule("FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR,SA,SU")
	require.NoError(t, err)
	// Ten weeks on, the jump lands on the Monday of the lower bound's week,
	// and the walk reads Monday to Thursday before Friday passes it.
	anchor, lower := Date(2026, 11, 30), Date(2027, 2, 11) // a Monday, a Thursday
	require.Equal(t, time.Monday, anchor.Weekday())
	require.Equal(t, time.Thursday, lower.Weekday())
	_, _, err = searchUpTo(p.opt, anchor, lower, maxDate, 4)
	assert.ErrorIs(t, err, errSearchLimit)
	got, ok, err := searchUpTo(p.opt, anchor, lower, maxDate, 5)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, Date(2027, 2, 12), got)
}
