package pgparse_test

import (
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
				t.Log(resultLine(out))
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

	var result string
	pgparse.OnNonMainThread(func() {
		parse := pgparse.ParseWhere
		if n > pgparse.MaxInputBytes {
			parse = pgparse.ParseWhereUnlimited
		}
		node, err := parse(expr)
		if err != nil {
			result = "parse: " + short(err)
			return
		}
		nodes, depth := 0, 0
		require.NoError(t, pgparse.Walk(node, func(_ *pgparse.Node, d int) error {
			nodes++
			depth = max(depth, d)
			return nil
		}))
		result = fmt.Sprintf("parsed, %d nodes, depth %d; deparse: ", nodes, depth)
		if _, err := pgparse.Deparse(node); err != nil {
			result += short(err)
		} else {
			result += "ok"
		}
	})
	fmt.Printf("RESULT %s at %d bytes: %s\n", name, n, result)
}

func short(err error) string {
	s := err.Error()
	if len(s) > 100 {
		s = s[:100] + "..."
	}
	return s
}

func resultLine(out []byte) string {
	for _, line := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(line, "RESULT ") {
			return line
		}
	}
	return "no result line"
}

// head returns the start of a child's output, where a crash names its
// signal.
func head(out []byte) string {
	if len(out) > 2000 {
		return string(out[:2000]) + "..."
	}
	return string(out)
}
