package cli

import (
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/pflag"
)

// The examples gray's help and docs/cli.md give, for the tests that check
// them: internal/cli's parse every one, and clitest's run every one
// against the real server.

// ExampleLines are the lines of a command's Example, each trimmed, the
// empty ones left out.
func ExampleLines(example string) []string {
	var out []string
	for _, line := range strings.Split(example, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			out = append(out, line)
		}
	}
	return out
}

// ExampleArgs reads line, a gray command as an example writes it, as a
// POSIX shell would: words apart by spaces, in single quotes, or in
// double quotes holding nothing a shell would expand. It returns gray's
// arguments, without gray, and leaves out a redirection or a pipe after
// them (> FILE, | ...), which are the shell's. A line that does not run
// gray, or that needs anything else of a shell, is an error.
func ExampleArgs(line string) ([]string, error) {
	var words []string
	var word strings.Builder
	inWord := false
	end := func() {
		if inWord {
			words = append(words, word.String())
			word.Reset()
			inWord = false
		}
	}
scan:
	for i := 0; i < len(line); i++ {
		switch c := line[i]; c {
		case ' ', '\t':
			end()
		case '>', '|':
			break scan
		case '\'', '"':
			closing := strings.IndexByte(line[i+1:], c)
			if closing < 0 {
				return nil, fmt.Errorf("an unclosed quote in %q", line)
			}
			quoted := line[i+1 : i+1+closing]
			if c == '"' && strings.ContainsAny(quoted, "$`\\") {
				return nil, fmt.Errorf("%q needs a shell to expand %q", line, quoted)
			}
			word.WriteString(quoted)
			i += closing + 1
			inWord = true
		case '$', '`', '\\', ';', '&', '<', '(', ')':
			return nil, fmt.Errorf("%q holds %q, which an example should not need", line, c)
		default:
			word.WriteByte(c)
			inWord = true
		}
	}
	end()
	if len(words) == 0 || words[0] != "gray" {
		return nil, fmt.Errorf("%q does not run gray", line)
	}
	return words[1:], nil
}

// CheckArgs parses args as gray would, through the command they name, its
// flags and its rules for arguments, and returns what gray would refuse
// before running anything. It runs nothing, and sends nothing.
func CheckArgs(args []string) error {
	root := newRootCmd(&app{env: Env{}.withDefaults()})
	finishTree(root)
	c, rest, err := root.Find(args)
	if err != nil {
		return err
	}
	if err := c.ParseFlags(rest); err != nil {
		return err
	}
	if err := c.ValidateArgs(c.Flags().Args()); err != nil {
		return err
	}
	if err := c.ValidateRequiredFlags(); err != nil {
		return err
	}
	return c.ValidateFlagGroups()
}

// CheckFlagNames checks only that args name a command gray has, and flags
// it has, for a mention of a command in prose (gray ls --where), whose
// flags may stand without their values.
func CheckFlagNames(args []string) error {
	root := newRootCmd(&app{env: Env{}.withDefaults()})
	finishTree(root)
	c, rest, err := root.Find(args)
	if err != nil {
		return err
	}
	// Parsing nothing takes in the flags c inherits.
	if err := c.ParseFlags(nil); err != nil {
		return err
	}
	for _, a := range rest {
		if c.HasSubCommands() && !strings.HasPrefix(a, "-") {
			// A word after a group that is none of its commands.
			if err := c.ValidateArgs([]string{a}); err != nil {
				return err
			}
		}
		var f *pflag.Flag
		switch {
		case a == "--":
			return nil
		case strings.HasPrefix(a, "--"):
			name, _, _ := strings.Cut(a[2:], "=")
			f = c.Flags().Lookup(name)
		case strings.HasPrefix(a, "-") && len(a) > 1:
			f = c.Flags().ShorthandLookup(a[1:2])
		default:
			continue
		}
		if f == nil {
			return errors.New(c.CommandPath() + " has no flag " + a)
		}
	}
	return nil
}
