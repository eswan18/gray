package picker

import (
	"os"

	"golang.org/x/sys/unix"
)

// Discard drops whatever was typed on the terminal in and not yet read
// (tcflush(TCIFLUSH): on Linux the TCFLSH ioctl).
func Discard(in *os.File) error {
	return unix.IoctlSetInt(int(in.Fd()), unix.TCFLSH, unix.TCIFLUSH)
}
