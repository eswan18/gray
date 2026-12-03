package clitest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/auth/idptest"
	"github.com/eswan18/gray/api/internal/cli"
)

// readmeExamples are the gray commands of README.md's sh blocks under
// heading, one to a line, each as its words.
func readmeExamples(t *testing.T, heading string) [][]string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "README.md"))
	require.NoError(t, err)
	_, rest, ok := strings.Cut(string(data), "\n"+heading+"\n")
	require.True(t, ok, "README.md has no %q", heading)
	rest, _, _ = strings.Cut(rest, "\n### ")
	var out [][]string
	for _, block := range strings.Split(rest, "```sh\n")[1:] {
		block, _, _ = strings.Cut(block, "```")
		for _, line := range strings.Split(strings.TrimSpace(block), "\n") {
			words := shellWords(t, line)
			require.Equal(t, "gray", words[0], "%q", line)
			out = append(out, words[1:])
		}
	}
	require.NotEmpty(t, out)
	return out
}

// Every example README.md gives under "Everyday use" and "Filters" works
// against the real server, in order, a3f9 standing for the first task the
// examples add.
func TestReadmeExamplesWork(t *testing.T) {
	h := New(t)
	h.Login(t, idptest.NewSub(), "readme")
	require.Equal(t, cli.ExitOK, h.Run("project", "add", "Home").Code)
	require.Equal(t, cli.ExitOK, h.Run("label", "add", "home").Code)
	short := ""
	for _, heading := range []string{"### Everyday use", "### Filters"} {
		for _, args := range readmeExamples(t, heading) {
			for i, a := range args {
				if a == "a3f9" {
					require.NotEmpty(t, short, "an example names a3f9 before one adds a task")
					args[i] = short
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
			if short == "" && args[0] == "add" {
				m := added.FindStringSubmatch(r.Stdout)
				require.NotNil(t, m, "%q", r.Stdout)
				short = m[2]
			}
		}
	}
}
