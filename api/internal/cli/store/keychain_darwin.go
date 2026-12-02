package store

import (
	"errors"
	"os/exec"
)

// probeKeychain finds nothing to check on macOS: every user has a keychain,
// and go-keyring runs /usr/bin/security, whose absence it reports.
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
			"unlock it with `security unlock-keychain` and try again"
	}
	return "security: " + err.Error()
}

// noKeychainService finds no more ways of saying there is no keychain than
// keychainError's own.
func noKeychainService(error) bool { return false }
