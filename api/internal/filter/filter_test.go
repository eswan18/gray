package filter_test

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/filter"
	"github.com/eswan18/gray/api/internal/filter/filtertest"
	"github.com/eswan18/gray/api/internal/filter/pgparse"
)

// The tables of filters to accept and refuse, which internal/store and
// internal/ops share; see filtertest.
var (
	accepted  = filtertest.Accepted
	rejected  = filtertest.Rejected
	longNames = filtertest.LongNames
)

const notAllowed = filter.KindNotAllowed

// requireError checks that err is a *filter.Error of the given kind and
// returns it.
func requireError(t *testing.T, err error, kind filter.ErrorKind) *filter.Error {
	t.Helper()
	require.Error(t, err)
	var fe *filter.Error
	require.True(t, errors.As(err, &fe), "want a *filter.Error, got %T: %v", err, err)
	assert.Equal(t, kind, fe.Kind, "message: %s", fe.Message)
	return fe
}

func TestParseAccepts(t *testing.T) {
	for _, input := range accepted {
		t.Run(input, func(t *testing.T) {
			e, err := filter.Parse(input)
			require.NoError(t, err)
			sql := e.SQL()
			require.NotEmpty(t, sql)
			requireSafeSQL(t, sql)
			// Rebuilding is idempotent: the rebuilt text, less the
			// COLLATE "C" that Parse adds, is accepted and rebuilds to
			// itself.
			again, err := filter.ParseRebuilt(sql)
			require.NoError(t, err, "SQL() is %q", sql)
			assert.Equal(t, sql, again.SQL())
		})
	}
}

func TestParseRejects(t *testing.T) {
	for _, r := range rejected {
		name := r.Input
		if len(name) > 80 {
			name = name[:80]
		}
		t.Run(name, func(t *testing.T) {
			e, err := filter.Parse(r.Input)
			fe := requireError(t, err, r.Kind)
			assert.Contains(t, fe.Message, r.Message)
			assert.Contains(t, err.Error(), fe.Message)
			assert.Empty(t, e.SQL())
		})
	}
}

// Every comparison that orders text is rebuilt with COLLATE "C" on one
// operand, so that Postgres compares bytes rather than calling the
// locale's strcoll; nothing else gets one. The database tests in
// internal/store run each of these and read the collation from the plan.
func TestOrderingsCompareBytes(t *testing.T) {
	for input, want := range map[string]string{
		// A binary comparison: on the text operand, else on the left.
		`title < 'A'`:                             `title COLLATE "C" < 'A'`,
		`'A' > title`:                             `'A' > title COLLATE "C"`,
		`'a' <= 'b'`:                              `'a' COLLATE "C" <= 'b'`,
		`NULL >= title`:                           `NULL >= title COLLATE "C"`,
		`title < description`:                     `title COLLATE "C" < description`,
		`labels < ARRAY['a']`:                     `labels COLLATE "C" < ARRAY['a']`,
		`labels > '{a}'`:                          `labels COLLATE "C" > '{a}'`,
		`(title || 'x') < 'y'`:                    `(title || 'x') COLLATE "C" < 'y'`,
		`coalesce(description, '') > 'a'`:         `COALESCE(description, '') COLLATE "C" > 'a'`,
		`lower(title) < 'a'`:                      `lower(title) COLLATE "C" < 'a'`,
		`labels[1] < 'a'`:                         `labels[1] COLLATE "C" < 'a'`,
		`priority::text < '5'`:                    `priority::text COLLATE "C" < '5'`,
		`NULLIF(title, '') < 'a'`:                 `(NULLIF(title, '')) COLLATE "C" < 'a'`,
		`CASE WHEN is_ready THEN title END < 'a'`: `CASE WHEN is_ready THEN title END COLLATE "C" < 'a'`,
		`CASE WHEN 'a' < 'b' THEN 1 END = 1`:      `CASE WHEN 'a' COLLATE "C" < 'b' THEN 1 END = 1`,
		// BETWEEN: on the tested operand, which Postgres copies into both
		// comparisons.
		`title BETWEEN 'a' AND 'b'`:             `title COLLATE "C" BETWEEN 'a' AND 'b'`,
		`'m' NOT BETWEEN title AND description`: `'m' COLLATE "C" NOT BETWEEN title AND description`,
		// GREATEST and LEAST: on the first text argument, else the first.
		`GREATEST(title, 'a') = 'b'`:                        `GREATEST(title COLLATE "C", 'a') = 'b'`,
		`LEAST('a', description) <> ''`:                     `LEAST('a', description COLLATE "C") <> ''`,
		`GREATEST('a', 'b') = 'b'`:                          `GREATEST('a' COLLATE "C", 'b') = 'b'`,
		`upper(GREATEST(title, 'a')) = 'A'`:                 `upper(GREATEST(title COLLATE "C", 'a')) = 'A'`,
		`GREATEST(GREATEST(title, 'a'), description) < 'z'`: `GREATEST(GREATEST(title COLLATE "C", 'a') COLLATE "C", description) COLLATE "C" < 'z'`,
		// ANY and ALL: on the scalar side.
		`'x' < ANY(labels)`:             `'x' COLLATE "C" < ANY(labels)`,
		`title >= ALL(ARRAY['a', 'b'])`: `title COLLATE "C" >= ALL(ARRAY['a', 'b'])`,
		`title > SOME('{a,b}'::text[])`: `title COLLATE "C" > ANY('{a,b}'::text[])`,
		// Orderings of other types are left alone.
		`priority < 1`:                          `priority < 1`,
		`'1' < priority`:                        `'1' < priority`,
		`due_date < CURRENT_DATE`:               `due_date < current_date`,
		`priority BETWEEN 1 AND 2`:              `priority BETWEEN 1 AND 2`,
		`GREATEST(priority, 1) < 2`:             `GREATEST(priority, 1) < 2`,
		`COALESCE(priority, 4) <= 2`:            `COALESCE(priority, 4) <= 2`,
		`priority < ANY(ARRAY[1, 2])`:           `priority < ANY(ARRAY[1, 2])`,
		`created_at > now() - interval '1 day'`: `created_at > (now() - '1 day'::interval)`,
		`length(title) > 3`:                     `length(title) > 3`,
		`(title < 'a') < (title > 'b')`:         `(title COLLATE "C" < 'a') < (title COLLATE "C" > 'b')`,
		// An ARRAY[...] of numbers has none, nor a comparison with one.
		`title>(ARRAY[0])`:    `title > ARRAY[0]`,
		`ARRAY[0] < ARRAY[1]`: `ARRAY[0] < ARRAY[1]`,
		// Equality, and everything else that does not order, is left
		// alone: for a deterministic collation it compares bytes.
		`title = 'a' AND title <> 'b'`:           `title = 'a' AND title <> 'b'`,
		`title IN ('a', 'b')`:                    `title IN ('a', 'b')`,
		`NULLIF(title, 'a') IS NULL`:             `NULLIF(title, 'a') IS NULL`,
		`CASE title WHEN 'a' THEN 1 END = 1`:     `CASE title WHEN 'a' THEN 1 END = 1`,
		`title IS DISTINCT FROM 'a'`:             `title IS DISTINCT FROM 'a'`,
		`'a' = ANY(labels)`:                      `'a' = ANY(labels)`,
		`labels @> ARRAY['a'] OR labels = '{a}'`: `labels @> ARRAY['a'] OR labels = '{a}'`,
		`title LIKE 'a%' OR title ILIKE 'b%'`:    `title LIKE 'a%' OR title ILIKE 'b%'`,
		`array_position(labels, 'a') IS NULL`:    `array_position(labels, 'a') IS NULL`,
	} {
		t.Run(input, func(t *testing.T) {
			e, err := filter.Parse(input)
			require.NoError(t, err)
			assert.Equal(t, want, e.SQL())
			again, err := filter.ParseRebuilt(e.SQL())
			require.NoError(t, err)
			assert.Equal(t, e.SQL(), again.SQL())
		})
	}
	// The shared constructs and the review's attacks each get one.
	for _, input := range filtertest.OrderingConstructs {
		e, err := filter.Parse(input)
		require.NoError(t, err, input)
		assert.Contains(t, e.SQL(), `COLLATE "C"`, input)
	}
	for _, a := range filtertest.OrderingAttacks {
		e, err := filter.Parse(a.Filter)
		require.NoError(t, err, a.Name)
		assert.Contains(t, e.SQL(), `COLLATE "C"`, a.Name)
	}
	// An ordering of an array that is not of text gets none: Postgres
	// refuses COLLATE on one.
	for _, o := range filtertest.ArrayOrderingsNotOfText {
		e, err := filter.Parse(o.Filter)
		require.NoError(t, err, o.Filter)
		assert.NotContains(t, e.SQL(), `COLLATE`, o.Filter)
	}
	// The user may not write COLLATE, not even the one Parse adds.
	for _, input := range []string{`title COLLATE "C" < 'A'`, `title < 'A' COLLATE "C"`, `title COLLATE "en_US" < 'A'`} {
		_, err := filter.Parse(input)
		fe := requireError(t, err, notAllowed)
		assert.Contains(t, fe.Message, "a filter cannot use COLLATE")
	}
	// And the test's own parser takes back only COLLATE "C".
	_, err := filter.ParseRebuilt(`title COLLATE "en_US" < 'A'`)
	assert.Error(t, err)
}

// The SQL is rebuilt from the tree: comments, spacing, case, quoting and
// the user's spelling of names and casts are not echoed.
func TestSQLIsRebuilt(t *testing.T) {
	for input, want := range map[string]string{
		"TITLE   =   'x' -- comment":                      `title = 'x'`,
		`"title" = 'x' /* c */ AND true`:                  `title = 'x' AND true`,
		`title != 'x'`:                                    `title <> 'x'`,
		`CAST(priority AS integer) = 1`:                   `priority::int = 1`,
		`created_at::timestamp without time zone = now()`: `created_at::timestamp = now()`,
		`trim(title) = 'x'`:                               `TRIM (BOTH  FROM title) = 'x'`,
		`trim(title, 'x') = ''`:                           `TRIM (BOTH 'x' FROM title) = ''`,
		`extract(year FROM due_date) = 2026`:              `extract ('year' FROM due_date) = 2026`,
		`position('a' IN title) > 0`:                      `POSITION('a' IN title) > 0`,
		`substring(title, 1, 3) = ''`:                     `"substring"(title, 1, 3) = ''`,
		`interval '2 days' > age(due_date)`:               `'2 days'::interval > age(due_date)`,
		`priority = 0x1F`:                                 `priority = 31`,
		`title = $$it's$$`:                                `title = 'it''s'`,
		`title = 'a\b'`:                                   `title = E'a\\b'`,
		`true) OR (false`:                                 `true OR false`,
	} {
		t.Run(input, func(t *testing.T) {
			e, err := filter.Parse(input)
			require.NoError(t, err)
			assert.Equal(t, want, e.SQL())
		})
	}
}

// requireSafeSQL checks that sql is safe to place inside
// "SELECT id FROM api.tasks WHERE (" ... ")" with search_path set to
// "pg_catalog, pg_temp".
func requireSafeSQL(t *testing.T, sql string) {
	t.Helper()
	assert.Empty(t, sqlProblems(sql), "SQL %q", sql)
}

// sqlProblems lists what makes sql unsafe to embed: outside its string
// literals and quoted identifiers, a comment, a statement separator, a
// parameter or dollar quote, a backslash, unbalanced parentheses, or a name
// qualified by a schema other than pg_catalog.
func sqlProblems(sql string) []string {
	code, ok := stripLiterals(sql)
	if !ok {
		return []string{"unterminated literal or identifier"}
	}
	var problems []string
	for _, bad := range []string{"--", "/*", "*/", ";", "$", `\`} {
		if strings.Contains(code, bad) {
			problems = append(problems, "contains "+bad)
		}
	}
	depth := 0
	for _, r := range code {
		switch r {
		case '(':
			depth++
		case ')':
			depth--
		}
		if depth < 0 {
			break
		}
	}
	if depth != 0 {
		problems = append(problems, "unbalanced parentheses")
	}
	for _, m := range qualifier.FindAllStringSubmatch(code, -1) {
		if m[1] != "pg_catalog" {
			problems = append(problems, "qualified by "+m[1])
		}
	}
	return problems
}

// qualifier finds a name followed by a dot and another name: a qualified
// name. stripLiterals has replaced each quoted identifier by I.
var qualifier = regexp.MustCompile(`([A-Za-z_][A-Za-z0-9_$]*|I)\s*\.\s*[A-Za-z_"I]`)

// stripLiterals replaces each string literal in sql with L and each quoted
// identifier with I, so what remains is the SQL's code. It reports false
// for an unterminated literal or identifier.
func stripLiterals(sql string) (string, bool) {
	var b strings.Builder
	for i := 0; i < len(sql); {
		c := sql[i]
		switch c {
		case '\'', '"':
			// An E'' literal treats backslash as an escape.
			escapes := c == '\'' && i > 0 && (sql[i-1] == 'E' || sql[i-1] == 'e') &&
				(i == 1 || !isIdentChar(sql[i-2]))
			if escapes {
				s := b.String()
				b.Reset()
				b.WriteString(s[:len(s)-1])
			}
			j := i + 1
			for ; j < len(sql); j++ {
				if escapes && sql[j] == '\\' {
					j++
					continue
				}
				if sql[j] == c {
					if j+1 < len(sql) && sql[j+1] == c {
						j++
						continue
					}
					break
				}
			}
			if j >= len(sql) {
				return "", false
			}
			if c == '\'' {
				b.WriteByte('L')
			} else {
				b.WriteByte('I')
			}
			i = j + 1
		default:
			b.WriteByte(c)
			i++
		}
	}
	return b.String(), true
}

func isIdentChar(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}

// The safety check itself finds what it must.
func TestSQLProblemsFindsUnsafeSQL(t *testing.T) {
	for _, sql := range []string{
		`title = 'x' -- c`,
		`title = 'x' /* c */`,
		`true; SELECT 1`,
		`(title = 'x'`,
		`title = 'x')`,
		`) OR (`,
		`gray.f(1)`,
		`"gray".f(1)`,
		`api . tasks.title = 'x'`,
		`x = $1`,
		`x = $$a$$`,
		`title = 'x`,
		`title = E'x\'`,
		`"title = 'x'`,
	} {
		assert.NotEmpty(t, sqlProblems(sql), "%q", sql)
	}
	for _, sql := range []string{
		`title = '-- /* ; $ \ ) ('`,
		`title = E'it\'s -- \\'`,
		`"a "" ; -- (" = 'x'`,
		`pg_catalog.like_escape('a', 'b') = 'x'`,
		`x = 1.5 AND 'a.b' = title`,
	} {
		assert.Empty(t, sqlProblems(sql), "%q", sql)
	}
}

func TestColumns(t *testing.T) {
	assert.Equal(t, []string{"id", "title", "description", "project", "labels", "priority",
		"due_date", "due_time", "is_overdue", "is_ready", "is_recurring",
		"completed_at", "created_at", "updated_at"}, filter.Columns)
	assert.Equal(t, "is_ready AND completed_at IS NULL", filter.DefaultTaskFilter)
}

// positionCase is an input Parse refuses, with the position its error
// must give.
type positionCase struct {
	input    string
	position int
}

// positions are the positions Parse's errors give: the 1-based character
// position in the input of the construct refused, or of the first thing
// inside it that has one, or 0.
var positions = []positionCase{
	{`due_date <`, 11},
	{`due_date < < 1`, 12},
	{`pg_sleep(1) IS NULL`, 1},
	{`title = 'x' AND pg_sleep(1) IS NULL`, 17},
	// Multibyte characters before the refused construct: positions count
	// characters, not bytes.
	{`'é' = title AND pg_sleep(1) IS NULL`, 17},
	{`'日本' = title AND pg_sleep(1) IS NULL`, 18},
	{`'😀' = title AND nope = 1`, 17},
	{`secret_column = 1`, 1},
	{`title = 'x' OR secret_column = 1`, 16},
	{`priority ^ 2 = 4`, 10},
	{`title::regclass IS NULL`, 8},
	{`title = 'x' AND CURRENT_USER = 'x'`, 17},
	{`title = $1`, 9},
	{`title = 'x' AND EXISTS (SELECT 1)`, 17},
	{`title = 'x' AND count(*) > 1`, 17},
	{`title = 'x' AND B'1' = B'1'`, 17},
	{`title = 'x' AND tasks.title = 'x'`, 17},
	{`created_at AT TIME ZONE 'UTC' > now()`, 12},
	// The argument or operand at fault, not the call or operator.
	{`to_char(due_date, title) = ''`, 19},
	{`title LIKE description`, 12},
	{`labels[priority] = 'x'`, 8},
	{`description || description || description || description || description = ''`, 61},
	// A subscript has no location of its own, so the first thing inside it
	// that has one gives the position.
	{`title = 'x' AND (title).x = 1`, 18},
	{`(ARRAY['a'])[1] = 'a'`, 2},
	// The parser gives AT LOCAL's call no location, so its operand gives
	// the position.
	{`created_at AT LOCAL > now()`, 1},
	// Limits on the whole filter have no one position.
	{strings.Repeat("NOT ", 60) + "true", 0},
	{strings.Repeat("x", 2001), 0},
}

func TestErrorPositions(t *testing.T) {
	for _, tc := range positions {
		t.Run(tc.input[:min(len(tc.input), 60)], func(t *testing.T) {
			_, err := filter.Parse(tc.input)
			require.Error(t, err)
			var fe *filter.Error
			require.True(t, errors.As(err, &fe))
			assert.Equal(t, tc.position, fe.Position, "message: %s", fe.Message)
			if tc.position > 0 {
				assert.Contains(t, err.Error(), "at character")
			}
		})
	}
}

// A message names the refused construct and never quotes the rest of the
// input.
func TestMessagesDoNotEchoInput(t *testing.T) {
	const secret = "a confidential string"
	for _, input := range []string{
		`title = '` + secret + `' AND pg_sleep(1) IS NULL`,
		`title = '` + secret + `' AND nope = 1`,
		`title = '` + secret + `' AND (SELECT 1) = 1`,
		`title = '` + secret + `' AND title::regclass IS NULL`,
		`title = '` + secret + `' AND`,
		`title = '` + secret + `' AND 't'::boolean`,
	} {
		_, err := filter.Parse(input)
		require.Error(t, err)
		assert.NotContains(t, err.Error(), secret)
		assert.NotContains(t, err.Error(), "confidential")
	}
	// Every refusal in every table is short.
	var inputs []string
	for _, r := range slices.Concat(rejected, longNames) {
		inputs = append(inputs, r.Input)
	}
	for _, p := range positions {
		inputs = append(inputs, p.input)
	}
	for _, input := range inputs {
		_, err := filter.Parse(input)
		require.Error(t, err)
		assert.LessOrEqual(t, len(err.Error()), 300, "%q gives %q", input, err)
	}
	// A message about a name of many parts quotes the last part only, and
	// at most 63 bytes of it.
	last := strings.Repeat("n", 40) // the 40th part of filtertest.LongName(40)
	for _, r := range longNames {
		t.Run(r.Message, func(t *testing.T) {
			_, err := filter.Parse(r.Input)
			fe := requireError(t, err, r.Kind)
			assert.Contains(t, fe.Message, r.Message)
			assert.NotContains(t, fe.Message, strings.Repeat("a", 40), "quotes the first part")
			assert.NotContains(t, fe.Message, strings.Repeat("b", 40), "quotes the second part")
			assert.LessOrEqual(t, len(fe.Message), 120)
			if !strings.Contains(r.Input, "OPERATOR") {
				assert.Contains(t, fe.Message, `"`+last+`"`)
			}
		})
	}
}

func TestLimits(t *testing.T) {
	t.Run("size", func(t *testing.T) {
		quoted := func(n int) string { return `title = '` + strings.Repeat("x", n) + `'` }
		_, err := filter.Parse(quoted(pgparse.MaxInputBytes - 10))
		require.NoError(t, err, "exactly %d bytes", pgparse.MaxInputBytes)
		_, err = filter.Parse(quoted(pgparse.MaxInputBytes - 9))
		fe := requireError(t, err, filter.KindTooLarge)
		assert.Equal(t, "the filter is longer than 2000 bytes", fe.Message)
		// The limit is in bytes, not characters.
		_, err = filter.Parse(`title = '` + strings.Repeat("é", 996) + `'`)
		requireError(t, err, filter.KindTooLarge)
	})
	t.Run("depth", func(t *testing.T) {
		// Each NOT is one level, and true one more.
		nots := func(n int) string {
			return strings.Repeat("(", 60) + strings.Repeat("NOT ", n) + "true" + strings.Repeat(")", 60)
		}
		_, err := filter.Parse(nots(filter.MaxDepth - 1))
		require.NoError(t, err, "depth %d", filter.MaxDepth)
		_, err = filter.Parse(nots(filter.MaxDepth))
		fe := requireError(t, err, filter.KindTooLarge)
		assert.Equal(t, "the filter is nested more than 50 levels deep", fe.Message)
		assert.Zero(t, fe.Position)
	})
	t.Run("nodes", func(t *testing.T) {
		// priority IN (...) is 5 nodes (A_Expr, its operator name,
		// ColumnRef, its name, List) and one per item.
		in := func(items int) string {
			return "priority IN (" + strings.Repeat("1,", items-1) + "1)"
		}
		_, err := filter.Parse(in(filter.MaxNodes - 5))
		require.NoError(t, err, "%d nodes", filter.MaxNodes)
		_, err = filter.Parse(in(filter.MaxNodes - 4))
		fe := requireError(t, err, filter.KindTooLarge)
		assert.Equal(t, "the filter has more than 500 parts", fe.Message)
	})
	t.Run("references to the long text columns", func(t *testing.T) {
		refs := func(column string, n int) string {
			return strings.Repeat(column+" = 'x' OR ", n-1) + column + " = 'x'"
		}
		for column, limit := range map[string]int{
			"description": filter.MaxDescriptionRefs,
			"title":       filter.MaxTitleRefs,
			"labels":      filter.MaxLabelsRefs,
			"project":     filter.MaxProjectRefs,
		} {
			_, err := filter.Parse(refs(column, limit))
			require.NoError(t, err, "%d references to %s", limit, column)
			_, err = filter.Parse(refs(column, limit+1))
			fe := requireError(t, err, filter.KindTooLarge)
			assert.Equal(t, fmt.Sprintf("a filter may refer to %s at most %d times", column, limit), fe.Message)
			assert.NotZero(t, fe.Position)
		}
		// Other columns have no limit.
		_, err := filter.Parse(refs("priority", 30))
		require.NoError(t, err)
	})
	t.Run("rebuilt size", func(t *testing.T) {
		// Each backslash is doubled in the rebuilt E'' literal, so the
		// rebuilt text would be longer than any input may be.
		input := `title = '` + strings.Repeat(`\`, 1500) + `'`
		require.LessOrEqual(t, len(input), pgparse.MaxInputBytes)
		_, err := filter.Parse(input)
		fe := requireError(t, err, filter.KindTooLarge)
		assert.Contains(t, fe.Message, "longer than 2000 bytes once rebuilt")
		_, err = filter.Parse(`title = '` + strings.Repeat(`\`, 900) + `'`)
		require.NoError(t, err)
	})
}

// A syntax error's message comes from Postgres, without the text pgparse
// wraps the input in.
func TestSyntaxErrors(t *testing.T) {
	_, err := filter.Parse(`due_date <`)
	fe := requireError(t, err, filter.KindSyntax)
	assert.Equal(t, "syntax error at end of input", fe.Message)
	assert.Equal(t, 11, fe.Position)
	assert.Equal(t, "syntax error at end of input (at character 11)", err.Error())

	_, err = filter.Parse(`title = 'x' ANDD true`)
	fe = requireError(t, err, filter.KindSyntax)
	assert.Equal(t, utf8.RuneCountInString(`title = 'x' `)+1, fe.Position)
}

func TestErrorWithoutPosition(t *testing.T) {
	e := &filter.Error{Kind: filter.KindTooLarge, Message: "m"}
	assert.Equal(t, "m", e.Error())
	e.Position = 3
	assert.Equal(t, "m (at character 3)", e.Error())
}
