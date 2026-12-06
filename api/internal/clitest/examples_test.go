package clitest

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/auth/idptest"
	"github.com/eswan18/gray/api/internal/cli"
	"github.com/eswan18/gray/api/wire"
)

// Every example gray's help gives runs against the real server (CLI
// design, section 12, "Examples"). README.md's are
// TestReadmeExamplesWork's, which runs them in order, as they are written
// to be read.

// helpExample is one line of a command's Examples.
type helpExample struct {
	line string
	args []string
}

// helpExamples are the examples of every command's help, as gray --help
// prints them, each once, in the order of the command tree.
func helpExamples(t *testing.T, h *Harness) []helpExample {
	t.Helper()
	var out []helpExample
	seen := map[string]bool{}
	for _, path := range cli.CommandPaths() {
		r := h.Run(append(strings.Fields(path)[1:], "--help")...)
		require.Equal(t, cli.ExitOK, r.Code, "%s --help: %s", path, r.Stderr)
		_, examples, ok := strings.Cut(r.Stdout, "\nExamples:\n")
		require.True(t, ok, "%s --help gives no example:\n%s", path, r.Stdout)
		examples, _, _ = strings.Cut(examples, "\n\n")
		for _, line := range cli.ExampleLines(examples) {
			if seen[line] {
				continue
			}
			seen[line] = true
			args, err := cli.ExampleArgs(line)
			require.NoError(t, err)
			out = append(out, helpExample{line: line, args: args})
		}
	}
	return out
}

// The ids the examples use, which each example's world stands in for.
const (
	exampleTask       = "a3f9"                                 // Buy milk
	exampleRepeating  = "7c21"                                 // Water plants, every week
	exampleWorkProjID = "3c0a0000-0000-4000-8000-000000000002" // the project Work
)

// noServer are the commands whose examples need no sign-in: they read and
// write only this machine's files, or print.
var noServer = map[string]bool{"config": true, "completion": true, "help": true, "version": true}

// exampleWorld is what every example may name, made afresh for each, for a
// new user: the projects Work, Home and Home Office; the label home in the
// personal project and errand in Work; the saved filter weekly; and two
// tasks, Buy milk (a3f9) and Water plants (7c21), which repeats every week.
// Where an example needs the world otherwise, its arrangement says so.
type exampleWorld struct {
	noWeekly     bool // no saved filter weekly: the example saves one
	milkLabelled bool // errand in the personal project too, and Buy milk labelled home
	milkDone     bool // Buy milk completed
}

// arrangement is the world args need, beyond the usual one.
func arrangement(args []string) exampleWorld {
	line := strings.Join(args, " ")
	return exampleWorld{
		noWeekly:     strings.HasPrefix(line, "filter save weekly"),
		milkLabelled: strings.Contains(line, "--add-label errand --rm-label home"),
		milkDone:     args[0] == "reopen",
	}
}

// make signs m in as a new user and makes w for it, and returns what the
// examples' ids stand for.
func (w exampleWorld) make(t *testing.T, m *Harness) map[string]string {
	t.Helper()
	m.Login(t, idptest.NewSub(), "examples")
	u := me(t, m)
	var work wire.Project
	post(t, m, "/api/v1/projects", `{"name":"Work"}`, &work)
	for _, name := range []string{"Home", "Home Office"} {
		post(t, m, "/api/v1/projects", `{"name":"`+name+`"}`, nil)
	}
	addLabel(t, m, u.PersonalProjectID, "home")
	addLabel(t, m, work.ID, "errand")
	milkArgs := []string{"Buy milk", "--due", "tomorrow"}
	if w.milkLabelled {
		addLabel(t, m, u.PersonalProjectID, "errand")
		milkArgs = append(milkArgs, "-l", "home")
	}
	milk := addJSON(t, m, milkArgs...)
	water := addJSON(t, m, "Water plants", "--due", "sat", "--every", "week")
	if !w.noWeekly {
		post(t, m, "/api/v1/filters", `{"name":"weekly","where":"due_date < CURRENT_DATE + 7"}`, nil)
	}
	// Each task's reference as gray prints it now: water, made after milk,
	// may share milk's first digits and lengthen its reference.
	if w.milkDone {
		require.Equal(t, cli.ExitOK, m.Run("done", refOf(t, m, milk.ID)).Code)
	}
	return map[string]string{exampleTask: refOf(t, m, milk.ID), exampleRepeating: refOf(t, m, water.ID),
		exampleWorkProjID: work.ID.String()}
}

// asks reports whether args delete without --yes, and so ask first.
func asks(args []string) bool {
	deleting := args[0] == "rm" || len(args) > 1 && args[1] == "rm"
	for _, a := range args {
		if a == "-y" || a == "--yes" || a == "--force" {
			return false
		}
	}
	return deleting
}

// TestEveryExampleWorks runs each example of every command's help, in a
// world of its own (exampleWorld) for a new user, and fails on any that
// gray refuses. A delete's question is answered yes on a terminal; gray
// login signs in through the harness's browser. gray login --no-browser
// reads back an address a person pastes, which no test here can give: it
// is parsed and checked (cli.CheckArgs) and not run.
func TestEveryExampleWorks(t *testing.T) {
	h := New(t)
	start := time.Now()
	examples := helpExamples(t, h)
	require.GreaterOrEqual(t, len(examples), 60)
	for _, ex := range examples {
		t.Run(ex.line, func(t *testing.T) {
			m := h.Machine(t)
			args := append([]string(nil), ex.args...)
			switch {
			case len(args) > 1 && args[0] == "login" && args[1] == "--no-browser":
				require.NoError(t, cli.CheckArgs(args))
				return
			case args[0] == "login":
				sub := idptest.NewSub()
				h.w.browserMu.Lock()
				defer h.w.browserMu.Unlock()
				m.IDP.SignInAs(sub, "examples")
				r := m.RunEnv(onTerminal(""), args...)
				require.Equal(t, cli.ExitOK, r.Code, "%s: %s", ex.line, r.Stderr)
				return
			case noServer[args[0]]:
			default:
				ids := arrangement(args).make(t, m)
				for i, a := range args {
					if id, ok := ids[a]; ok {
						args[i] = id
					}
				}
			}
			mod := func(*cli.Env) {}
			if asks(args) {
				mod = onTerminal("y\n")
			}
			r := m.RunEnv(mod, args...)
			assert.Equal(t, cli.ExitOK, r.Code, "%s\nstdout: %s\nstderr: %s", ex.line, r.Stdout, r.Stderr)
		})
	}
	t.Logf("%d examples in %s", len(examples), time.Since(start).Round(time.Millisecond))
}
