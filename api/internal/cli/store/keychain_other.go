//go:build !darwin && !linux

package store

// probeKeychain finds nothing to check: go-keyring reports a platform it does
// not support itself.
func probeKeychain() error { return nil }

// describeKeychainError is the keychain's own message.
func describeKeychainError(err error) string { return err.Error() }

// noKeychainService finds no more ways of saying there is no keychain than
// keychainError's own.
func noKeychainService(error) bool { return false }
