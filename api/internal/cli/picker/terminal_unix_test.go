//go:build darwin || linux

package picker

import (
	"errors"
	"io"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
	"golang.org/x/term"

	"github.com/eswan18/gray/api/internal/cli/picker/pickertest"
)

// openTerminal opens a pseudo-terminal, or skips where there is none.
func openTerminal(t *testing.T) (master, slave *os.File) {
	t.Helper()
	master, slave, err := pickertest.OpenPTY()
	if err != nil {
		t.Skipf("no pseudo-terminal here: %v", err)
	}
	t.Cleanup(func() { _ = master.Close(); _ = slave.Close() })
	return master, slave
}

// readable reports whether f has input waiting, within wait.
func readable(t *testing.T, f *os.File, wait time.Duration) bool {
	t.Helper()
	var set unix.FdSet
	set.Set(int(f.Fd()))
	tv := unix.NsecToTimeval(wait.Nanoseconds())
	n, err := unix.Select(int(f.Fd())+1, &set, nil, nil, &tv)
	require.NoError(t, err)
	return n > 0
}

// MakeRaw on a real terminal: raw mode on, its keys read as they come,
// and restore puts back exactly the settings it found and discards what
// was typed and not read, once, however often it is called.
func TestMakeRawOnATerminal(t *testing.T) {
	master, slave := openTerminal(t)
	before, err := term.GetState(int(slave.Fd()))
	require.NoError(t, err)

	keys, restore, err := MakeRaw(slave)
	require.NoError(t, err)
	raw, err := term.GetState(int(slave.Fd()))
	require.NoError(t, err)
	assert.NotEqual(t, before, raw, "raw mode is on")

	_, err = master.WriteString("\x1b[B")
	require.NoError(t, err)
	require.True(t, readable(t, slave, deadline))
	buf := make([]byte, readSize)
	n, err := keys.Read(buf)
	require.NoError(t, err)
	assert.Equal(t, "\x1b[B", string(buf[:n]), "a key arrives whole, not echoed or cooked")

	// A whole line, which stays readable once the terminal is back in
	// line mode, unless it is discarded.
	_, err = master.WriteString("typed ahead\n")
	require.NoError(t, err)
	require.True(t, readable(t, slave, deadline))
	require.NoError(t, restore())
	after, err := term.GetState(int(slave.Fd()))
	require.NoError(t, err)
	assert.Equal(t, before, after, "restore puts back the settings it found")
	// Whatever line mode makes of input left in the queue, raw mode sees
	// every byte: none may be left.
	again, err := term.MakeRaw(int(slave.Fd()))
	require.NoError(t, err)
	assert.False(t, readable(t, slave, 0), "restore discards what was typed and not read")
	require.NoError(t, term.Restore(int(slave.Fd()), again))
	require.NoError(t, restore(), "a second restore does nothing")
}

// MakeRaw discards what was typed before it, in line mode: a whole line,
// and a part of one, which raw mode would otherwise hand to the picker as
// keys.
func TestMakeRawDiscardsWhatWasTypedBefore(t *testing.T) {
	master, slave := openTerminal(t)
	// One write: once its whole line is readable, the rest has arrived too.
	_, err := master.WriteString("\r" + "j")
	require.NoError(t, err)
	require.True(t, readable(t, slave, deadline), "the line arrives")
	keys, restore, err := MakeRaw(slave)
	require.NoError(t, err)
	defer func() { _ = restore() }()
	assert.False(t, readable(t, slave, 50*time.Millisecond), "MakeRaw discards what was typed before it")
	n, err := keys.Read(make([]byte, readSize))
	require.NoError(t, err)
	assert.Zero(t, n, "no key")
}

// A read of the keys returns no byte and no error when none comes for a
// moment, so that the picker can notice an interrupt; and io.EOF once the
// terminal has closed.
func TestTerminalKeysWaitAMomentAtMost(t *testing.T) {
	master, slave := openTerminal(t)
	keys, restore, err := MakeRaw(slave)
	require.NoError(t, err)
	defer func() { _ = restore() }()
	start := time.Now()
	n, err := keys.Read(make([]byte, readSize))
	require.NoError(t, err)
	assert.Zero(t, n)
	assert.Less(t, time.Since(start), deadline, "the read returned")

	require.NoError(t, master.Close())
	for range 50 {
		n, err = keys.Read(make([]byte, readSize))
		if err != nil {
			break
		}
	}
	require.Error(t, err, "a closed terminal reads as an end")
	assert.True(t, errors.Is(err, io.EOF) || errors.Is(err, unix.EIO), "%v", err)
}

// Discard drops what was typed and not read.
func TestDiscardOnATerminal(t *testing.T) {
	master, slave := openTerminal(t)
	_, err := master.WriteString("y\n")
	require.NoError(t, err)
	require.True(t, readable(t, slave, deadline))
	require.NoError(t, Discard(slave))
	assert.False(t, readable(t, slave, 0))
}
