package cli

import (
	"os"
	"path/filepath"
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
