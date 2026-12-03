package store

import (
	"errors"
	"os/exec"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/zalando/go-keyring"
)

func TestLockedKeychainIsExplained(t *testing.T) {
	// security exits with the low byte of its OSStatus: 36 is
	// errSecInteractionNotAllowed (-25308), a locked keychain that cannot
	// ask for its password, as over SSH.
	err := exec.Command("/bin/sh", "-c", "exit 36").Run()
	var exit *exec.ExitError
	require.True(t, errors.As(err, &exit))
	keyring.MockInitWithError(err)
	setErr := systemKeychain{}.Set(KeychainService, "https://x.test", "v")
	require.Error(t, setErr)
	assert.NotErrorIs(t, setErr, ErrKeychainUnavailable)
	assert.Contains(t, setErr.Error(), "security unlock-keychain")
	assert.Contains(t, setErr.Error(), "GRAY_TOKEN_STORE=file", "how to sign in over SSH without the keychain")
}
