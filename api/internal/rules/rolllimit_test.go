package rules

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// FirstOnOrAfter, which roll-forward calls for many tasks in one request,
// reads at most maxRollOccurrences occurrences, so that no rule, however
// dense and however old its due date, makes one search long. A search that
// reaches the limit has no occurrence. Since the search jumps its anchor
// forward by whole periods first (jumpAnchor), an old due date no longer
// reaches it: the limit is a backstop (TestTheSearchLimitIsABackstop), and
// the densest rules from the start of the range find its end.
func TestFirstOnOrAfterReadsABoundedNumberOfOccurrences(t *testing.T) {
	assert.Equal(t, 20_000, maxRollOccurrences)
	due := Date(1950, 1, 1)

	// A daily rule moves however far past the limit's worth of days today is.
	for _, today := range []time.Time{due.AddDate(0, 0, maxRollOccurrences-1), due.AddDate(0, 0, maxRollOccurrences+1), maxDate} {
		got, ok, err := FirstOnOrAfter("FREQ=DAILY", due, today)
		require.NoError(t, err)
		require.True(t, ok)
		assert.Equal(t, today, got)
	}

	for _, rule := range []string{
		"FREQ=DAILY",
		"FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR,SA,SU",
		"FREQ=MONTHLY;BYDAY=MO,TU,WE,TH,FR,SA,SU;BYMONTHDAY=" + seq(1, 31, "") + ";BYSETPOS=" + seq(1, 31, ""),
	} {
		got, ok, err := FirstOnOrAfter(rule, minDate, maxDate)
		require.NoError(t, err, rule)
		require.True(t, ok, rule)
		assert.Equal(t, maxDate, got, rule)
	}

	// A sparse rule: a yearly rule from 1900 finds 2200.
	got, ok, err := FirstOnOrAfter("FREQ=YEARLY", minDate, Date(2200, 1, 1))
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, Date(2200, 1, 1), got)

	// The other searches keep their own, larger bound.
	got, ok, err = NextAfterCompletion("FREQ=DAILY", RepeatAfterToday, minDate, Date(2200, 12, 30))
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, maxDate, got)
}

// One bounded search is quick next to roll-forward's 100ms budget: the
// densest rule over the whole range takes well under it.
func TestFirstOnOrAfterIsQuick(t *testing.T) {
	rule := "FREQ=MONTHLY;BYDAY=MO,TU,WE,TH,FR,SA,SU;BYMONTHDAY=" + seq(1, 31, "") + ";BYSETPOS=" + seq(1, 31, "")
	elapsed := fastest(3, func() {
		_, _, err := FirstOnOrAfter(rule, minDate, maxDate)
		require.NoError(t, err)
	})
	t.Logf("densest bounded search: %v", elapsed)
	assert.Less(t, elapsed, time.Duration(raceSlowdown)*20*time.Millisecond)
}
