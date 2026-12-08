package clitest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/auth/idptest"
	"github.com/eswan18/gray/api/internal/cli"
)

// manualExamples are the gray commands of the sh blocks of gray's manual,
// docs/cli.md, in order, one to a line, each as its words
// (cli.ExampleArgs); a block's lines that do not run gray, such as make's,
// are left out.
func manualExamples(t *testing.T) [][]string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "docs", "cli.md"))
	require.NoError(t, err)
	rest := string(data)
	var out [][]string
	for _, block := range strings.Split(rest, "```sh\n")[1:] {
		block, _, _ = strings.Cut(block, "```")
		for _, line := range strings.Split(strings.TrimSpace(block), "\n") {
			if !strings.HasPrefix(line, "gray ") {
				continue
			}
			words, err := cli.ExampleArgs(line)
			require.NoError(t, err)
			out = append(out, words)
		}
	}
	require.GreaterOrEqual(t, len(out), 15)
	return out
}

// Every example of the manual's sh blocks works against the real server,
// in order, a3f9 standing for the first task the examples add. (Its prose
// names commands and flags too: internal/cli's
// TestManualNamesOnlyRealCommandsAndFlags checks those.)
func TestManualExamplesWork(t *testing.T) {
	h := New(t)
	h.Login(t, idptest.NewSub(), "readme")
	require.Equal(t, cli.ExitOK, h.Run("project", "add", "Home").Code)
	require.Equal(t, cli.ExitOK, h.Run("label", "add", "home").Code)
	// The first task's id: a3f9 is its reference as gray prints it when the
	// example runs, since a task added after it may lengthen it.
	var first uuid.UUID
	for _, args := range manualExamples(t) {
		for i, a := range args {
			if a == "a3f9" {
				require.NotEqual(t, uuid.Nil, first, "an example names a3f9 before one adds a task")
				args[i] = refOf(t, h, first)
			}
		}
		mod := func(*cli.Env) {}
		if args[0] == "rm" {
			// gray rm asks; the example is answered yes on a terminal.
			mod = func(e *cli.Env) {
				e.StdinTerminal, e.StderrTerminal = true, true
				e.Stdin = strings.NewReader("y\n")
			}
		}
		r := h.RunEnv(mod, args...)
		assert.Equal(t, cli.ExitOK, r.Code, "gray %s: %s", strings.Join(args, " "), r.Stderr)
		if first == uuid.Nil && args[0] == "add" {
			m := added.FindStringSubmatch(r.Stdout)
			require.NotNil(t, m, "%q", r.Stdout)
			first = idOf(t, h, m[2])
		}
	}
}
