//go:build darwin || linux

package store

import "os"

// SetChmod replaces the chmod that makes a server's directory private.
func SetChmod(f func(string, os.FileMode) error) (restore func()) {
	old := chmod
	chmod = f
	return func() { chmod = old }
}
