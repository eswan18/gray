package filter

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/filter/pgparse"
)

// estimateOf is the model's estimate of expr, which must parse.
func estimateOf(t *testing.T, expr string) estimate {
	t.Helper()
	n, err := pgparse.ParseWhere(expr)
	require.NoError(t, err, expr)
	require.NoError(t, castArrayLiterals(n))
	return (&costModel{}).of(n)
}

// The model, pinned for each family of function and operator. Every value
// is worked out by hand from the definitions: a column's work is its size
// plus one, a constant's is nothing, and a node's own cost is its inputs'
// sizes times its factor, plus its result's size, plus one.
func TestCostModel(t *testing.T) {
	for _, tc := range []struct {
		expr       string
		size, work int64
	}{
		{`title`, 2000, 2001},
		{`description`, 80000, 80001},
		{`labels`, 20000, 20001},
		{`'abc'`, 3, 0},
		{`42`, smallBytes, 0},
		// upper at 6 (25.5 ns), lower at 5 (20.5 ns), both 3× as long.
		{`upper(title)`, 6000, 2001 + 2000*6 + 6000 + 1},
		{`lower(title)`, 6000, 2001 + 2000*5 + 6000 + 1},
		// || is as long as both sides, at 1.
		{`title || 'x'`, 2001, 2001 + 2001 + 2001 + 1},
		// LIKE at ⌈(0.94 + 0.65·m)/5⌉: 1 for 3 bytes, 17 for 128.
		{`title LIKE '%x%'`, smallBytes, 2001 + 2000*1 + smallBytes + 1 + 3},
		{`title LIKE '%` + strings.Repeat("a", 125) + `b%'`, smallBytes, 2001 + 2000*17 + smallBytes + 1 + 128},
		// ILIKE: lower (5) and three times LIKE's factor.
		{`title ILIKE '%x%'`, smallBytes, 2001 + 2000*8 + smallBytes + 1 + 3},
		// Equality of text compares bytes, at 1; ordering may call strcoll,
		// at 6, unless an operand has a type that is not text.
		{`title = 'x'`, smallBytes, 2001 + 2001*1 + smallBytes + 1},
		{`title < 'x'`, smallBytes, 2001 + 2001*6 + smallBytes + 1},
		{`priority < 1`, smallBytes, (smallBytes + 1) + (smallBytes+smallBytes)*1 + smallBytes + 1},
		{`GREATEST(title, 'x')`, 2000, 2001 + 2001*6 + 2000 + 1},
		{`'x' < ANY(labels)`, smallBytes, 20001 + 50*(1+labelBytes)*6 + smallBytes + 1},
		{`'x' = ANY(labels)`, smallBytes, 20001 + 50*(1+labelBytes)*1 + smallBytes + 1},
		// strpos at ⌈(0.41 + 0.31·m)/5⌉: 1 for 3 bytes.
		{`strpos(title, 'abc')`, smallBytes, 2001 + 2003*1 + smallBytes + 1},
		// left with a constant count keeps 4 bytes a character.
		{`left(title, 10)`, 40, 2001 + (2000 + smallBytes) + 40 + 1},
		{`left(title, -10)`, 2000, 2001 + (2000 + smallBytes) + 2000 + 1},
		// to_char: 12 bytes for each byte of its format.
		{`to_char(due_date, 'YYYY')`, 48, (smallBytes + 1) + (smallBytes + 4) + 48 + 1},
		// BETWEEN evaluates its left side twice and orders it twice.
		{`title BETWEEN 'a' AND 'b'`, smallBytes, 2*2001 + (2001+2001)*6 + smallBytes + 1},
		{`priority BETWEEN 1 AND 2`, smallBytes, 2*(smallBytes+1) + (2*smallBytes+2*smallBytes)*1 + smallBytes + 1},
		// IN proven a single = ANY: its left side once.
		{`priority IN (1, 2)`, smallBytes, (smallBytes + 1) + 2*(smallBytes+smallBytes) + smallBytes + 1},
		// IN not proven (a number and a string beside a text): once per item.
		{`upper(title) IN (1, 'a')`, smallBytes,
			2*(2001+2000*6+6000+1) + ((6000 + smallBytes) + (6000 + 1)) + smallBytes + 1},
		// = ANY(labels) compares the left side with each of 50 labels.
		{`'urgent' = ANY(labels)`, smallBytes, 20001 + 50*(6+labelBytes) + smallBytes + 1},
		// @> compares each element of one side with the other side.
		{`labels @> ARRAY['a', 'b']`, smallBytes, 20001 + (2 + 2 + 1) + (50*2 + 2*20000) + smallBytes + 1},
		// An untyped string beside labels is cast to text[], and counted
		// as at most one element for every two bytes.
		{`labels @> '{a}'`, smallBytes, 20001 + (3 + 3 + 1) + (50*3 + 2*20000) + smallBytes + 1},
		// A simple CASE evaluates its test once and compares it with each
		// WHEN.
		{`CASE priority WHEN 1 THEN 'a' ELSE 'bb' END`, smallBytes,
			(smallBytes + 1) + (smallBytes + smallBytes + 1) + smallBytes + 1},
		// The largest ordinary filter's part.
		{`lower(description) LIKE '%x%'`, smallBytes,
			(80000 + 1) + (80000*5 + 240000 + 1) + (240000 + smallBytes + 1) + 3},
	} {
		t.Run(tc.expr[:min(len(tc.expr), 60)], func(t *testing.T) {
			e := estimateOf(t, tc.expr)
			assert.Equal(t, tc.size, e.size, "size")
			assert.Equal(t, tc.work, e.work, "work")
		})
	}
}

// Sizes and work saturate rather than overflow.
func TestCostSaturates(t *testing.T) {
	e := estimateOf(t, strings.Repeat("upper(", 45)+"description"+strings.Repeat(")", 45))
	assert.Equal(t, saturation, e.size)
	assert.Equal(t, saturation, e.work)
	assert.Equal(t, saturation, plus(saturation, saturation))
	assert.Equal(t, saturation, times(saturation, 3))
	assert.Equal(t, int64(0), times(0, saturation))
}

func TestValueType(t *testing.T) {
	for expr, want := range map[string]string{
		`priority`:                      "int2",
		`due_time`:                      "time",
		`1`:                             "int4",
		`1.5`:                           "numeric",
		`'a'`:                           "unknown",
		`NULL`:                          "unknown",
		`true`:                          "bool",
		`TIME '09:00'`:                  "time",
		`'1'::integer`:                  "int4",
		`'x'::timestamp with time zone`: "timestamptz",
		`CURRENT_DATE`:                  "date",
		`CURRENT_DATE + 1`:              "date",
		`CURRENT_TIME`:                  "timetz",
		`LOCALTIME`:                     "time",
		`title || 'x'`:                  "text",
		`priority = 1`:                  "bool",
		`priority + 1`:                  "",
		`lower(title)`:                  "text",
		`date_trunc('day', created_at)`: "",
		`CASE WHEN true THEN due_time ELSE TIME '09:00' END`: "time",
		`CASE WHEN true THEN due_time ELSE due_date END`:     "",
	} {
		n, err := pgparse.ParseWhere(expr)
		require.NoError(t, err)
		assert.Equal(t, want, valueType(n), expr)
	}
}

func TestProvenSingleAny(t *testing.T) {
	proven := func(t *testing.T, expr string) bool {
		t.Helper()
		n, err := pgparse.ParseWhere(expr)
		require.NoError(t, err)
		a := n.GetAExpr()
		require.NotNil(t, a, expr)
		return provenSingleAny(a.GetLexpr(), a.GetRexpr().GetList().GetItems())
	}
	for _, expr := range []string{
		`priority IN (1, 2)`, `priority IN (1, 2.5)`, `priority IN ('1', '2')`,
		`title IN ('a', 'b')`, `title IN ('a'::text, 'b')`,
		`due_date IN (CURRENT_DATE, CURRENT_DATE + 1, DATE '2026-01-01', '2026-01-02')`,
		`due_time IN ('09:00', '17:00')`, `due_time IN (TIME '09:00', LOCALTIME)`,
		`created_at IN (CURRENT_TIMESTAMP, '2026-01-01')`, `is_ready IN (true, false)`,
		`id IN ('00000000-0000-0000-0000-000000000001', 'x')`, `due_time IN (TIME '09:00')`,
	} {
		assert.True(t, proven(t, expr), expr)
	}
	for _, expr := range []string{
		`due_time IN (TIME '09:00', DATE '2026-01-01')`,
		`due_time IN (CURRENT_TIME, TIME '09:00')`,
		`created_at IN (CURRENT_DATE, TIMESTAMP '2026-01-01')`,
		`title IN (1, 'a')`,
		`'a' IN ('a', 1)`,
		`(priority + 1) IN (1, 2)`,
	} {
		assert.False(t, proven(t, expr), expr)
	}
}

// Parse refuses a filter exactly when its work is over MaxRowWork: a
// series of filters whose work grows across the budget is accepted up to
// it and refused past it, at the node where the total crossed.
func TestWorkBudgetBoundary(t *testing.T) {
	base := strings.Repeat(`lower(description) LIKE '%x%' OR `, MaxDescriptionRefs)
	var lastUnder, firstOver string
	var underWork, overWork int64
	for titles := 1; titles <= MaxTitleRefs && firstOver == ""; titles++ {
		for m := 3; m <= maxPatternBytes; m++ {
			pattern := "%" + strings.Repeat("a", m-2) + "%"
			expr := base + strings.TrimSuffix(strings.Repeat(`title ILIKE '`+pattern+`' OR `, titles), " OR ")
			work := estimateOf(t, expr).work
			if work <= MaxRowWork {
				lastUnder, underWork = expr, work
				continue
			}
			firstOver, overWork = expr, work
			break
		}
	}
	require.NotEmpty(t, lastUnder)
	require.NotEmpty(t, firstOver, "the series never crossed the budget")
	t.Logf("just under: %d units; just over: %d units (budget %d)", underWork, overWork, MaxRowWork)
	assert.Less(t, MaxRowWork-underWork, int64(MaxRowWork/20), "the last accepted filter is near the budget")
	_, err := Parse(lastUnder)
	require.NoError(t, err)
	_, err = Parse(firstOver)
	var fe *Error
	require.True(t, errors.As(err, &fe), "%v", err)
	assert.Equal(t, KindTooLarge, fe.Kind)
	assert.Contains(t, fe.Message, "too much work on long text")
	assert.NotZero(t, fe.Position)
}

// The refusal points at the node where the running total crossed the
// budget: here the third case mapping from the inside.
func TestWorkBudgetPosition(t *testing.T) {
	input := `title = 'x' OR upper(upper(upper(upper(upper(upper(description)))))) = 'x'`
	_, err := Parse(input)
	var fe *Error
	require.True(t, errors.As(err, &fe), "%v", err)
	assert.Equal(t, KindTooLarge, fe.Kind)
	assert.Equal(t, strings.Index(input, "upper(upper(upper(description")+1, fe.Position)
}
