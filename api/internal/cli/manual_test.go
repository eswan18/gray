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

// manual is gray's manual, docs/cli.md, whole.
func manual(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "docs", "cli.md"))
	require.NoError(t, err)
	return string(data)
}

// The manual documents every command gray has, every environment variable
// it reads, and every exit status, so that a new one cannot ship
// undocumented.
func TestManualDocumentsEveryCommand(t *testing.T) {
	section := manual(t)
	for _, path := range CommandPaths() {
		assert.Contains(t, section, "`"+path, "docs/cli.md does not name %s", path)
	}
	for _, v := range []string{"GRAY_SERVER", "GRAY_OUTPUT", "GRAY_COLOR", "GRAY_CONFIG_DIR", "GRAY_TOKEN_STORE",
		"NO_COLOR", "TERM", "TZ"} {
		assert.Contains(t, section, "`"+v+"`", "docs/cli.md does not name the environment variable %s", v)
	}
	for _, code := range []string{"| `0` |", "| `1` |", "| `2` |"} {
		assert.Contains(t, section, code, "docs/cli.md has no row for the exit status %s", code)
	}
}

// inlineCode matches a span of inline code, which may wrap onto the next
// line.
var inlineCode = regexp.MustCompile("`([^`]+)`")

// Every gray command the manual names in its prose, as inline code, is a
// command gray has, with flags it has: a renamed command or flag cannot
// linger in the manual. Its sh blocks are run against the real server by
// clitest's TestManualExamplesWork.
func TestManualNamesOnlyRealCommandsAndFlags(t *testing.T) {
	section := manual(t)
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
			assert.NoError(t, CheckFlagNames(args), "docs/cli.md names %q", span)
			n++
		}
	}
	assert.GreaterOrEqual(t, n, 40, "the manual's mentions of gray commands were not found")
}
