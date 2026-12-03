package store

import (
	"errors"
	"os/exec"
)

// probeKeychain finds nothing to check on macOS: every user has a keychain,
// and go-keyring runs /usr/bin/security, whose absence it reports. Whether
// the keychain is locked where macOS cannot ask for its password (over
// SSH) shows only when an item is read or written: looking up an item that
// is not there succeeds on a locked keychain, since only a secret needs it
// unlocked, and go-keyring has no call that asks without a prompt. So
// login says so in its help, and a locked keychain's error says what to do.
func probeKeychain() error { return nil }

// errSecInteractionNotAllowed is the exit status of security when the
// keychain is locked and cannot ask for its password, as over SSH: security
// exits with the low byte of its OSStatus, here -25308.
const errSecInteractionNotAllowed = 36

// describeKeychainError explains a refusal of security's.
func describeKeychainError(err error) string {
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == errSecInteractionNotAllowed {
		return "the keychain is locked, and macOS cannot ask for its password here (as over SSH); " +
			"unlock it with `security unlock-keychain` and try again, or set GRAY_TOKEN_STORE=file " +
			"to keep the sign-in in a file that only you can read"
	}
	return "security: " + err.Error()
}

// noKeychainService finds no more ways of saying there is no keychain than
// keychainError's own.
func noKeychainService(error) bool { return false }
