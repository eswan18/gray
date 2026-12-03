package picker

import (
	"os"

	"golang.org/x/sys/unix"
)

// Discard drops whatever was typed on the terminal in and not yet read
// (tcflush(TCIFLUSH): on macOS the TIOCFLUSH ioctl with FREAD, which is
// TCIFLUSH's value, 1).
func Discard(in *os.File) error {
	return unix.IoctlSetPointerInt(int(in.Fd()), unix.TIOCFLUSH, unix.TCIFLUSH)
}
