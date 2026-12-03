package signin_test

import (
	"bytes"
	"crypto/rand"
	"errors"
	"regexp"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/auth/idptest"
	"github.com/eswan18/gray/api/internal/cli/signin"
)

func TestPKCE(t *testing.T) {
	unreserved := regexp.MustCompile(`^[A-Za-z0-9._~-]{43}$`)
	v1, c1, err := signin.NewPKCE(rand.Reader)
	require.NoError(t, err)
	assert.Regexp(t, unreserved, v1)
	assert.Equal(t, idptest.PKCEChallenge(v1), c1)
	assert.Len(t, c1, 43)

	v2, c2, err := signin.NewPKCE(nil) // nil is crypto/rand
	require.NoError(t, err)
	assert.Regexp(t, unreserved, v2)
	assert.NotEqual(t, v1, v2)
	assert.NotEqual(t, c1, c2)

	// 32 bytes of randomness: the verifier is exactly their encoding.
	fixed := bytes.Repeat([]byte{0xfb}, 32)
	v3, _, err := signin.NewPKCE(bytes.NewReader(fixed))
	require.NoError(t, err)
	assert.Equal(t, "-_v7-_v7-_v7-_v7-_v7-_v7-_v7-_v7-_v7-_v7-_s", v3)

	_, _, err = signin.NewPKCE(iotest.ErrReader(errors.New("no entropy")))
	require.Error(t, err)
	_, _, err = signin.NewPKCE(bytes.NewReader(make([]byte, 31)))
	require.Error(t, err, "too few random bytes is an error, not a short verifier")
}
