//go:build !darwin && !linux

package pickertest

import (
	"errors"
	"os"
)

// OpenPTY has no pseudo-terminal to open here: the tests that need one
// build only on macOS and Linux.
func OpenPTY() (master, slave *os.File, err error) {
	return nil, nil, errors.New("no pseudo-terminal on this operating system")
}
