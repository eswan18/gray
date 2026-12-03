package cli

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// readmeSection is the README's section on the command-line client: from
// its heading to the next of the same level.
func readmeSection(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "README.md"))
	require.NoError(t, err)
	const heading = "\n## The command-line client\n"
	text := string(data)
	start := strings.Index(text, heading)
	require.GreaterOrEqual(t, start, 0, "README.md has no %q section", strings.TrimSpace(heading))
	section := text[start+len(heading):]
	if end := strings.Index(section, "\n## "); end >= 0 {
		section = section[:end]
	}
	return section
}

// README.md documents every command gray has, every environment variable
// it reads, and every exit status, so that a new one cannot ship
// undocumented.
func TestReadmeDocumentsEveryCommand(t *testing.T) {
	section := readmeSection(t)
	for _, path := range CommandPaths() {
		assert.Contains(t, section, "`"+path, "README.md's CLI section does not name %s", path)
	}
	for _, v := range []string{"GRAY_SERVER", "GRAY_OUTPUT", "GRAY_COLOR", "GRAY_CONFIG_DIR", "GRAY_TOKEN_STORE",
		"NO_COLOR", "TERM", "TZ"} {
		assert.Contains(t, section, "`"+v+"`", "README.md's CLI section does not name the environment variable %s", v)
	}
	for _, code := range []string{"| `0` |", "| `1` |", "| `2` |"} {
		assert.Contains(t, section, code, "README.md's CLI section has no row for the exit status %s", code)
	}
}

// inlineCode matches a span of inline code, which may wrap onto the next
// line.
var inlineCode = regexp.MustCompile("`([^`]+)`")

// Every gray command README.md's CLI section names in its prose, as
// inline code, is a command gray has, with flags it has: a renamed
// command or flag cannot linger in the README. Its sh blocks are run
// against the real server by clitest's TestReadmeExamplesWork.
func TestReadmeNamesOnlyRealCommandsAndFlags(t *testing.T) {
	section := readmeSection(t)
	parts := strings.Split(section, "```")
	n := 0
	for i := 0; i < len(parts); i += 2 { // the parts between fenced blocks
		for _, m := range inlineCode.FindAllStringSubmatch(parts[i], -1) {
			span := strings.Join(strings.Fields(m[1]), " ")
			if span != "gray" && !strings.HasPrefix(span, "gray ") {
				continue
			}
			args, err := ExampleArgs(span)
			if !assert.NoError(t, err, "%q", span) {
				continue
			}
			assert.NoError(t, CheckFlagNames(args), "README.md names %q", span)
			n++
		}
	}
	assert.GreaterOrEqual(t, n, 40, "the README's mentions of gray commands were not found")
}
