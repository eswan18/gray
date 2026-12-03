//go:build darwin || linux

package signin_test

import (
	"os"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
)

// assertOwnedByMe checks that fi, from Lstat, is owned by this process's
// user.
func assertOwnedByMe(t *testing.T, fi os.FileInfo) {
	t.Helper()
	st, ok := fi.Sys().(*syscall.Stat_t)
	if assert.True(t, ok) {
		assert.Equal(t, uint32(os.Getuid()), st.Uid, "%s's owner", fi.Name())
	}
}
