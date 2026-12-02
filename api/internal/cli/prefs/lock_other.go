//go:build !darwin && !linux

package prefs

import (
	"context"
	"os"
)

// lockFile takes no lock here yet: two gray commands changing config.toml at
// once may lose one change.
func lockFile(context.Context, *os.File) error { return nil }

// unlockFile releases nothing.
func unlockFile(*os.File) error { return nil }
