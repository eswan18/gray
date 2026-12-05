package typed

import (
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// The parser's work grows with the text and the caller's lists, never with
// their product or the text's square: a line pasted into quick add can be
// long, and a person's projects and labels many. These measure the bytes a
// parse allocates (runtime.MemStats, which does not depend on the machine's
// speed) at two sizes: four times the input is about four times the bytes
// when the work is linear, sixteen when it is quadratic.

// allocated is the bytes f allocates.
func allocated(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// TestWeekdayListIsLinear: a weekday list is read in work proportional to
// its length, however long (review I3: repeated concatenation took 6.3 s
// for a megabyte of "every a, a, a, ...").
func TestWeekdayListIsLinear(t *testing.T) {
	for _, item := range []string{"a, ", "mon, ", "mon,"} {
		text := func(n int) string { return "x every " + strings.Repeat(item, n) + "tue" }
		small := allocated(func() { parseWorld(t, text(5000)) })
		large := allocated(func() { parseWorld(t, text(20000)) })
		require.Less(t, float64(large)/float64(small), 8.0, "%q: %d bytes, then %d at four times the length", item, small, large)
	}
	r := parseWorld(t, "x every "+strings.Repeat("a, ", 350000)+"a")
	require.Empty(t, r.Parts, "a megabyte of a list that is none is read, as text")
	r = parseWorld(t, "x every "+strings.Repeat("mon, ", 200000)+"fri")
	require.Equal(t, "FREQ=WEEKLY;BYDAY=MO,FR", r.Parts[0].Rule, "and one that is a list, as a repeat")
}

// TestNamesAreKeyedOnce: each name of the caller's is keyed once a parse,
// not once for each name word (review M3: a megabyte of "/x +y" against 100
// projects and labels took 11 s).
func TestNamesAreKeyedOnce(t *testing.T) {
	names := func(n int, what string) []Name {
		out := make([]Name, n)
		for i := range out {
			out[i] = Name{ID: uuid.New(), Name: fmt.Sprintf("%s number %d, with a longer name than most", what, i)}
		}
		return out
	}
	text := strings.Repeat("/x +y ", 2000) + "z"
	run := func(n int) uint64 {
		in := Input{Today: worldToday, Now: worldNow, Default: worldDefault, Projects: names(n, "Project")}
		labels := names(n, "Label")
		return allocated(func() { Parse(text, nil, in, func(uuid.UUID) []Name { return labels }) })
	}
	small, large := run(25), run(100)
	require.Less(t, float64(large)/float64(small), 2.0,
		"%d bytes with 25 projects and labels, %d with 100: the names were keyed for each word", small, large)
}
