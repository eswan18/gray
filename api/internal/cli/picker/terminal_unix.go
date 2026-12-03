//go:build darwin || linux

package picker

import (
	"io"
	"os"
	"sync"
	"time"

	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

// idle is how long a read of the terminal's keys waits for one before it
// returns none, so that Pick notices an interrupt, and takes a lone ESC for
// the Escape key, within this long.
const idle = 100 * time.Millisecond

// MakeRaw puts the terminal on in, gray's stdin, into raw mode for Pick
// (golang.org/x/term), and returns its keys and how to restore it.
//
// The keys are read by Pick, in its own goroutine and in no other, so that
// no read outlives the picker to take a key typed for what follows it.
// Each read waits at most idle for a byte (select(2), which unlike poll(2)
// works on a terminal on macOS) and returns none when none came. A
// terminal that has closed reads as io.EOF.
//
// Entering raw mode discards what was typed before it (Discard): a key
// typed while gray loaded the list, or an Enter pressed twice, is not
// handed to the picker, as raw mode would otherwise do even with a part
// of a line.
//
// restore puts back the terminal's settings and then discards whatever was
// typed and not read (Discard), the rest of a pasted burst among it. It
// does so once, however often it is called.
func MakeRaw(in *os.File) (keys io.Reader, restore func() error, err error) {
	fd := int(in.Fd())
	state, err := term.MakeRaw(fd)
	if err != nil {
		return nil, nil, err
	}
	if err := Discard(in); err != nil {
		_ = term.Restore(fd, state)
		return nil, nil, err
	}
	var once sync.Once
	var restoreErr error
	restore = func() error {
		once.Do(func() {
			restoreErr = term.Restore(fd, state)
			if err := Discard(in); restoreErr == nil {
				restoreErr = err
			}
		})
		return restoreErr
	}
	return terminalKeys{fd: fd}, restore, nil
}

// terminalKeys reads a terminal's bytes, waiting at most idle for each.
type terminalKeys struct{ fd int }

func (k terminalKeys) Read(p []byte) (int, error) {
	var readable unix.FdSet
	readable.Set(k.fd)
	wait := unix.NsecToTimeval(idle.Nanoseconds())
	n, err := unix.Select(k.fd+1, &readable, nil, nil, &wait)
	switch {
	case err == unix.EINTR:
		return 0, nil
	case err != nil:
		return 0, err
	case n == 0:
		return 0, nil // a moment with no key
	}
	n, err = unix.Read(k.fd, p)
	switch {
	case err == unix.EINTR || err == unix.EAGAIN:
		return 0, nil
	case err != nil:
		return 0, err
	case n == 0:
		return 0, io.EOF
	}
	return n, nil
}
