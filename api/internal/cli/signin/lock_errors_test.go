//go:build darwin || linux

package signin_test

import (
	"errors"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/eswan18/gray/api/internal/cli/signin"
)

// What flock's errors mean: a lock held elsewhere is waited for; a file
// system without locks is ErrLockUnsupported, never a reason to refresh
// without one; anything else is reported.
func TestFlockErrors(t *testing.T) {
	for _, e := range []syscall.Errno{syscall.ENOLCK, syscall.EOPNOTSUPP, syscall.ENOTSUP, syscall.EINVAL} {
		assert.ErrorIs(t, signin.FlockError(e), signin.ErrLockUnsupported, "%v", e)
	}
	busy := signin.FlockError(syscall.EWOULDBLOCK)
	assert.NotErrorIs(t, busy, signin.ErrLockUnsupported)
	other := signin.FlockError(syscall.EBADF)
	assert.NotErrorIs(t, other, signin.ErrLockUnsupported)
	assert.True(t, errors.Is(other, syscall.EBADF))
}
