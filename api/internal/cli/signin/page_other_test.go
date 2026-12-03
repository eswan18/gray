//go:build !darwin && !linux

package signin_test

import (
	"os"
	"testing"
)

// assertOwnedByMe has nothing to check where gray opens no browser.
func assertOwnedByMe(*testing.T, os.FileInfo) {}
