//go:build !darwin && !linux

package picker

import "os"

// Discard does nothing where gray cannot yet reach a terminal's input
// queue.
func Discard(*os.File) error { return nil }
