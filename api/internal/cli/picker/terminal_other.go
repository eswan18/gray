//go:build !darwin && !linux

package picker

import (
	"errors"
	"io"
	"os"
)

// MakeRaw refuses: the picker reads keys only on macOS and Linux so far,
// so a command given no task reference elsewhere says so rather than wait.
func MakeRaw(*os.File) (io.Reader, func() error, error) {
	return nil, nil, errors.New("the picker is not supported on this operating system yet; pass a task reference")
}
