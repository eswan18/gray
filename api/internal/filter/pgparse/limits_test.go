package pgparse_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/filter/pgparse"
)

func TestParseWhereRejectsTooLong(t *testing.T) {
	// Exactly the limit is accepted.
	_, err := pgparse.ParseWhere("true" + strings.Repeat(" ", pgparse.MaxInputBytes-4))
	require.NoError(t, err)

	for _, expr := range []string{
		"true" + strings.Repeat(" ", pgparse.MaxInputBytes-3),
		// The parser would take minutes over this, so the test also shows
		// that the length is checked before the parser runs.
		strings.Repeat("/*", 1<<19) + strings.Repeat("*/", 1<<19) + "x",
	} {
		start := time.Now()
		_, err := pgparse.ParseWhere(expr)
		se := requireSyntaxError(t, err)
		assert.Equal(t, "the expression is longer than 2000 bytes", se.Message)
		assert.Zero(t, se.Position)
		assert.Less(t, time.Since(start), time.Second)
	}
}

func TestDeparseRefusesTooDeep(t *testing.T) {
	// Each NOT is one level, and the constant at the bottom one more.
	n, err := pgparse.ParseWhere(strings.Repeat("NOT ", pgparse.MaxDepth-1) + "true")
	require.NoError(t, err)
	_, err = pgparse.Deparse(n)
	require.NoError(t, err)

	n, err = pgparse.ParseWhere(strings.Repeat("NOT ", pgparse.MaxDepth) + "true")
	require.NoError(t, err)
	_, err = pgparse.Deparse(n)
	require.ErrorIs(t, err, pgparse.ErrTooDeep)
}

func TestCheckStack(t *testing.T) {
	require.NoError(t, pgparse.CheckStack())

	pgparse.OnNonMainThread(func() {
		assert.False(t, pgparse.IsMainThread())
		size := pgparse.ThreadStackSize()
		t.Logf("a thread the Go runtime made has a %d-byte C stack", size)
		assert.GreaterOrEqual(t, size, int64(pgparse.MinThreadStack))
	})

	t.Logf("the main thread's stack limit is %d bytes (0: none)", pgparse.MainStackLimit())

	assert.ErrorContains(t, pgparse.CheckStackSize("a thread's C stack", 128<<10),
		"a thread's C stack is 131072 bytes")
	assert.Error(t, pgparse.CheckStackSize("a thread's C stack", -1))
	assert.NoError(t, pgparse.CheckStackSize("a thread's C stack", pgparse.MinThreadStack))
}

// shapes are the inputs that drive the parser's C code deepest for their
// length. Each makes an expression of exactly n bytes.
var shapes = []struct {
	name  string
	build func(n int) string
}{
	{"-+-+x", func(n int) string { return strings.Repeat("-+", n)[:n-1] + "x" }},
	{"1+1+1", func(n int) string { return pad("1"+strings.Repeat("+1", (n-1)/2), n) }},
	{"- - x", func(n int) string { return pad(strings.Repeat("- ", (n-1)/2)+"x", n) }},
	{"f(f(x))", nest("f(", "x", ")")},
	{"NOT NOT true", func(n int) string { return pad(strings.Repeat("NOT ", (n-4)/4)+"true", n) }},
	{"x::int::int", func(n int) string { return pad("x"+strings.Repeat("::int", (n-1)/5), n) }},
	{"ROW(ROW(1))", nest("ROW(", "1", ")")},
	{"((x))", nest("(", "x", ")")},
	{"CASE in CASE", nest("CASE WHEN x THEN ", "1", " END")},
	{"ARRAY[ARRAY[1]]", nest("ARRAY[", "1", "]")},
	// The deparser's deepest recursion per level of tree.
	{"JSON_OBJECT", nest("JSON_OBJECT('a': ", "1", ")")},
	{"IN list", func(n int) string { return pad("x IN ("+strings.Repeat("1,", (n-8)/2)+"1)", n) }},
	{"string literal", func(n int) string { return "x = '" + strings.Repeat("a", n-6) + "'" }},
	{"nested comments", func(n int) string {
		k := (n - 1) / 4
		return pad("x"+strings.Repeat("/*", k)+strings.Repeat("*/", k), n)
	}},
}

func nest(open, inner, close string) func(int) string {
	return func(n int) string {
		k := (n - len(inner)) / (len(open) + len(close))
		return pad(strings.Repeat(open, k)+inner+strings.Repeat(close, k), n)
	}
}

func pad(s string, n int) string { return s + strings.Repeat(" ", n-len(s)) }

// shapeEnv, set to "name:bytes", makes the test binary a child that runs
// one shape and exits.
const shapeEnv = "PGPARSE_TEST_SHAPE"

// A stack overflow in C kills the process, so each shape runs in a child
// process: the child running is what the test checks. Each runs on a
// thread the Go runtime made, as a request would, not on the main thread,
// whose stack is the process's own. At MaxInputBytes every shape must
// parse, walk and deparse, or fail with an ordinary error. At four times
// that, past the limit, the process must still survive: that is the
// margin the limits keep.
func TestWorstCaseShapes(t *testing.T) {
	if spec := os.Getenv(shapeEnv); spec != "" {
		runShape(t, spec)
		return
	}
	for _, s := range shapes {
		for _, n := range []int{pgparse.MaxInputBytes, 4 * pgparse.MaxInputBytes} {
			t.Run(fmt.Sprintf("%s/%d", s.name, n), func(t *testing.T) {
				t.Parallel()
				cmd := exec.Command(os.Args[0], "-test.run=^TestWorstCaseShapes$", "-test.count=1", "-test.v")
				cmd.Env = append(os.Environ(), fmt.Sprintf("%s=%s:%d", shapeEnv, s.name, n))
				out, err := cmd.CombinedOutput()
				require.NoError(t, err, "the child running %s at %d bytes failed:\n%s", s.name, n, head(out))
				r := requireResult(t, out, s.name, n)
				t.Logf("%+v", r)
			})
		}
	}
}

func runShape(t *testing.T, spec string) {
	i := strings.LastIndex(spec, ":")
	require.Positive(t, i, spec)
	name := spec[:i]
	n, err := strconv.Atoi(spec[i+1:])
	require.NoError(t, err, spec)
	var build func(int) string
	for _, s := range shapes {
		if s.name == name {
			build = s.build
		}
	}
	require.NotNil(t, build, "no shape %q", name)
	expr := build(n)
	require.Len(t, expr, n)

	r := shapeResult{Shape: name, Bytes: len(expr)}
	pgparse.OnNonMainThread(func() {
		// Nothing here may stop the test: FailNow must be called from the
		// test's own goroutine, so this only records what happens.
		parse := pgparse.ParseWhere
		if n > pgparse.MaxInputBytes {
			parse = pgparse.ParseWhereUnlimited
		}
		node, err := parse(expr)
		r.Parse = parseOutcome(err)
		if err != nil {
			r.Walk, r.Deparse, r.Detail = "skipped", "skipped", short(err)
			return
		}
		err = pgparse.Walk(node, func(_ *pgparse.Node, d int) error {
			r.Nodes++
			r.Depth = max(r.Depth, d)
			return nil
		})
		if err != nil {
			r.Walk, r.Deparse, r.Detail = "error", "skipped", short(err)
			return
		}
		r.Walk = "ok"
		_, err = pgparse.Deparse(node)
		r.Deparse = deparseOutcome(err)
		if err != nil {
			r.Detail = short(err)
		}
	})
	line, err := json.Marshal(r)
	require.NoError(t, err)
	fmt.Printf("RESULT %s\n", line)
}

// shapeResult is what a child reports, as one line of JSON after "RESULT ".
type shapeResult struct {
	Shape   string `json:"shape"`
	Bytes   int    `json:"bytes"`
	Parse   string `json:"parse"` // ok, too long, syntax error or error
	Walk    string `json:"walk"`  // ok, error or skipped
	Nodes   int    `json:"nodes"`
	Depth   int    `json:"depth"`
	Deparse string `json:"deparse"` // ok, too deep, cannot rebuild, error or skipped
	Detail  string `json:"detail,omitempty"`
}

func parseOutcome(err error) string {
	var se *pgparse.SyntaxError
	switch {
	case err == nil:
		return "ok"
	case errors.As(err, &se) && se.Position == 0 && strings.Contains(se.Message, "longer than"):
		return "too long"
	case errors.As(err, &se):
		return "syntax error"
	default:
		return "error"
	}
}

func deparseOutcome(err error) string {
	switch {
	case err == nil:
		return "ok"
	case errors.Is(err, pgparse.ErrTooDeep):
		return "too deep"
	case errors.Is(err, pgparse.ErrCannotRebuild):
		return "cannot rebuild"
	default:
		return "error"
	}
}

// requireResult requires the child's output to hold exactly one RESULT
// line, for the shape and size asked for, whose stages all ran and ended
// in a value or an ordinary error. At MaxInputBytes the shape must parse,
// so that the walk and the deparser are exercised at the limit.
func requireResult(t *testing.T, out []byte, shape string, n int) shapeResult {
	t.Helper()
	var lines []string
	for _, line := range strings.Split(string(out), "\n") {
		if rest, ok := strings.CutPrefix(line, "RESULT "); ok {
			lines = append(lines, rest)
		}
	}
	require.Len(t, lines, 1, "want one RESULT line from the child:\n%s", head(out))
	var r shapeResult
	require.NoError(t, json.Unmarshal([]byte(lines[0]), &r), lines[0])
	require.Equal(t, shape, r.Shape, lines[0])
	require.Equal(t, n, r.Bytes, lines[0])
	if n <= pgparse.MaxInputBytes {
		require.Equal(t, "ok", r.Parse, lines[0])
	}
	switch r.Parse {
	case "ok":
		require.Equal(t, "ok", r.Walk, lines[0])
		require.Positive(t, r.Nodes, lines[0])
		require.Positive(t, r.Depth, lines[0])
		require.Contains(t, []string{"ok", "too deep", "cannot rebuild"}, r.Deparse, lines[0])
	case "syntax error", "error":
		require.Equal(t, "skipped", r.Walk, lines[0])
		require.Equal(t, "skipped", r.Deparse, lines[0])
	default:
		require.Failf(t, "unexpected parse outcome", "%s", lines[0])
	}
	return r
}

func short(err error) string {
	s := err.Error()
	if len(s) > 100 {
		s = s[:100] + "..."
	}
	return s
}

// head returns the start of a child's output, where a crash names its
// signal.
func head(out []byte) string {
	if len(out) > 2000 {
		return string(out[:2000]) + "..."
	}
	return string(out)
}
