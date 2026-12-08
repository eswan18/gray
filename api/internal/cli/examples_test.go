package cli

import (
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The examples every command's help gives. clitest's
// TestEveryExampleWorks runs them against the real server; these tests
// need none.

// commandTree is gray's commands, as CommandPaths walks them.
func commandTree() []*cobra.Command {
	root := newRootCmd(&app{env: Env{}.withDefaults()})
	finishTree(root)
	var out []*cobra.Command
	var walk func(*cobra.Command)
	walk = func(c *cobra.Command) {
		if c.Hidden {
			return
		}
		out = append(out, c)
		for _, sub := range c.Commands() {
			walk(sub)
		}
	}
	walk(root)
	return out
}

// Every command's help has examples (docs/cli.md says so), each a line that
// runs gray, and at least one of them runs the command itself, or for a
// group one of its commands.
func TestEveryCommandHasExamples(t *testing.T) {
	for _, c := range commandTree() {
		t.Run(c.CommandPath(), func(t *testing.T) {
			lines := ExampleLines(c.Example)
			require.NotEmpty(t, lines, "%s --help gives no example", c.CommandPath())
			names := false
			for _, line := range lines {
				assert.True(t, strings.HasPrefix(line, "gray"), "%q", line)
				args, err := ExampleArgs(line)
				require.NoError(t, err, "%q", line)
				found, _, err := c.Root().Find(args)
				if err == nil && strings.HasPrefix(found.CommandPath()+" ", c.CommandPath()+" ") {
					names = true
				}
			}
			assert.True(t, names, "no example of %s runs it:\n%s", c.CommandPath(), c.Example)
		})
	}
}

// Every example parses as gray would parse it, through its command's
// flags and argument rules.
func TestEveryExampleParses(t *testing.T) {
	for _, c := range commandTree() {
		for _, line := range ExampleLines(c.Example) {
			args, err := ExampleArgs(line)
			require.NoError(t, err, "%q", line)
			assert.NoError(t, CheckArgs(args), "%s: %q", c.CommandPath(), line)
		}
	}
}

// CheckArgs refuses what gray would refuse before running anything, and
// CheckFlagNames only a command or a flag gray does not have.
func TestCheckArgs(t *testing.T) {
	for _, args := range [][]string{
		{"ls", "--where"}, {"ls", "--nope"}, {"nope"}, {"done", "--json", "-x"}, {"config", "set", "color"},
		{"project", "nope"},
	} {
		assert.Error(t, CheckArgs(args), "%q", args)
	}
	for _, args := range [][]string{{"ls", "--where", "x"}, {"ls"}, {"done", "a3f9", "--json"}, {"help", "add"}} {
		assert.NoError(t, CheckArgs(args), "%q", args)
	}
	assert.NoError(t, CheckFlagNames([]string{"ls", "--where"}))
	assert.NoError(t, CheckFlagNames([]string{"ls", "-P", "--project=x"}))
	assert.NoError(t, CheckFlagNames([]string{"show", "[REF]"}))
	assert.Error(t, CheckFlagNames([]string{"ls", "--nope"}))
	assert.Error(t, CheckFlagNames([]string{"ls", "-Z"}))
	assert.Error(t, CheckFlagNames([]string{"nope"}))
}

// ExampleArgs reads an example's line as a POSIX shell would, leaving out
// a redirection or a pipe after gray's arguments.
func TestExampleArgs(t *testing.T) {
	for line, want := range map[string][]string{
		`gray add "Pay rent" --due 2027-01-01`:                        {"add", "Pay rent", "--due", "2027-01-01"},
		`gray ls --where "title ILIKE '%milk%'"`:                      {"ls", "--where", "title ILIKE '%milk%'"},
		`gray project rename 'home office' Home`:                      {"project", "rename", "home office", "Home"},
		`gray settings set display_name ""`:                           {"settings", "set", "display_name", ""},
		`gray completion zsh > "${fpath[1]}/_gray"`:                   {"completion", "zsh"},
		`gray completion powershell | Out-String | Invoke-Expression`: {"completion", "powershell"},
	} {
		got, err := ExampleArgs(line)
		require.NoError(t, err, "%q", line)
		assert.Equal(t, want, got, "%q", line)
	}
	for _, line := range []string{`gray add "open`, "gray add $HOME", "make cli", "gray add `id`"} {
		_, err := ExampleArgs(line)
		assert.Error(t, err, "%q", line)
	}
}
