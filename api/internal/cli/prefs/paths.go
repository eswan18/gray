package prefs

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
)

// EnvConfigDir overrides the configuration directory.
const EnvConfigDir = "GRAY_CONFIG_DIR"

// ConfigDir returns gray's configuration directory: GRAY_CONFIG_DIR when it
// is set, and otherwise "gray" in the user's configuration directory
// (os.UserConfigDir: ~/Library/Application Support on macOS,
// $XDG_CONFIG_HOME or ~/.config on Linux).
func ConfigDir(getenv func(string) string) (string, error) {
	if dir := getenv(EnvConfigDir); dir != "" {
		return dir, nil
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("finding the configuration directory (set %s to choose one): %w", EnvConfigDir, err)
	}
	return filepath.Join(base, "gray"), nil
}

// ServerDir returns the directory of one server's local state:
// configDir/servers/<the first 16 hex digits of SHA-256(ServerKey(u))>. It
// holds the files `server` (the ServerKey, so that a person can tell the
// directories apart), `store`, `tokens.json` and `lock`. Equivalent spellings
// of one server give one directory. ServerDir does not create it.
func ServerDir(configDir string, u *url.URL) string {
	sum := sha256.Sum256([]byte(ServerKey(u)))
	return filepath.Join(configDir, "servers", hex.EncodeToString(sum[:])[:16])
}
