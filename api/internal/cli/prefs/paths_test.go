package prefs_test

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/prefs"
)

func TestConfigDir(t *testing.T) {
	t.Run("GRAY_CONFIG_DIR", func(t *testing.T) {
		dir := t.TempDir()
		got, err := prefs.ConfigDir(func(k string) string {
			if k == "GRAY_CONFIG_DIR" {
				return dir
			}
			return ""
		})
		require.NoError(t, err)
		assert.Equal(t, dir, got)
	})

	t.Run("a relative GRAY_CONFIG_DIR is refused", func(t *testing.T) {
		for _, rel := range []string{"gray", "./gray", "../x/gray"} {
			_, err := prefs.ConfigDir(func(k string) string {
				if k == "GRAY_CONFIG_DIR" {
					return rel
				}
				return ""
			})
			require.Error(t, err, rel)
			assert.Contains(t, err.Error(), "GRAY_CONFIG_DIR must be an absolute path")
		}
	})

	t.Run("the user's configuration directory", func(t *testing.T) {
		base, err := os.UserConfigDir()
		if err != nil {
			t.Skipf("this machine has no user configuration directory: %v", err)
		}
		got, err := prefs.ConfigDir(func(string) string { return "" })
		require.NoError(t, err)
		assert.Equal(t, filepath.Join(base, "gray"), got)
	})
}

func TestServerDirIsStablePerServer(t *testing.T) {
	configDir := t.TempDir()
	dir := func(raw string) string {
		t.Helper()
		u, err := prefs.ParseServer(raw)
		require.NoError(t, err)
		return prefs.ServerDir(configDir, u)
	}

	base := dir("https://x.test")
	for _, same := range []string{"https://X.test", "https://x.test/", "https://x.test:443", "HTTPS://x.TEST:443/"} {
		assert.Equal(t, base, dir(same), "%s is the same server as https://x.test", same)
	}
	for _, other := range []string{"https://x.test:8443", "https://y.test", "http://localhost", "https://localhost"} {
		assert.NotEqual(t, base, dir(other), "%s is another server", other)
	}
	assert.NotEqual(t, dir("http://localhost:3000"), dir("https://localhost:3000"), "another scheme")
	assert.NotEqual(t, dir("http://localhost:3000"), dir("http://localhost:3001"), "another port")
	assert.Equal(t, dir("http://[::1]:3000"), dir("http://[0:0:0:0:0:0:0:1]:3000"))

	assert.Equal(t, filepath.Join(configDir, "servers"), filepath.Dir(base))
	assert.Regexp(t, regexp.MustCompile(`^[0-9a-f]{16}$`), filepath.Base(base))
}
