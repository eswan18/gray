//go:build !darwin && !linux

package signin

import "errors"

// OpenBrowser opens no browser here yet; gray login prints the address
// instead.
func OpenBrowser(string) error {
	return errors.New("opening a browser is not supported on this operating system yet")
}
