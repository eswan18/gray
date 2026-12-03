package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Every notice is cleaned where it is written, whoever passes it: a
// keychain's error, a path from the environment, a store's message (review
// M2).
func TestANoticeIsCleaned(t *testing.T) {
	var stderr strings.Builder
	a := &app{env: Env{Stderr: &stderr}}
	a.notice("note: the keychain refused (\x1b]0;pwned\x07\nerror: forged \U0000202Eevil \U0000200Bhidden)")
	assert.Equal(t, "note: the keychain refused (\U0000FFFD]0;pwned\U0000FFFD error: forged \U0000FFFDevil \U0000FFFDhidden)\n",
		stderr.String())
}

// config get shows a value from config.toml quoted and cleaned: a quoted
// string alone leaves marks, selectors and fillers raw (review M2).
func TestConfigGetCleansWhatItQuotes(t *testing.T) {
	e := newTestEnv(t)
	require.NoError(t, os.MkdirAll(e.env.ConfigDir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(e.env.ConfigDir, "config.toml"),
		[]byte("server = \"https://a\U00003164b\U0000FE0F.test\U0000200B\"\n"), 0o600))
	r := e.run("config", "get")
	for _, hidden := range []string{"\U00003164", "\U0000FE0F", "\U0000200B"} {
		assert.NotContains(t, r.stdout+r.stderr, hidden)
	}
}
