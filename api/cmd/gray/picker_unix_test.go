//go:build darwin || linux

package main

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
	"golang.org/x/term"

	"github.com/eswan18/gray/api/internal/cli"
	"github.com/eswan18/gray/api/internal/cli/fakeapi"
	"github.com/eswan18/gray/api/internal/cli/picker/pickertest"
	"github.com/eswan18/gray/api/internal/cli/prefs"
	"github.com/eswan18/gray/api/internal/cli/store"
	"github.com/eswan18/gray/api/internal/cli/store/storetest"
	"github.com/eswan18/gray/api/wire"
)

// The picker in the built gray, on a real pseudo-terminal: whatever ends
// it, the terminal's settings are what they were before gray ran, the
// cursor is shown, and the picker's drawing is erased.
//
// No wait here is without a bound: every wait on gray or on the terminal
// fails the test within deadline (30 s), naming what it waited for, and
// gray is killed when a test ends, however it ends. A wait that could not
// end once hung CI for ten minutes (pickertest's waitUntil).

// The picker's last bytes: its drawing erased and the cursor shown.
const erased = "\r\x1b[J\x1b[?25h"

// ptyGray is the built gray running on a pseudo-terminal: its stdin and
// stderr are the terminal, its controlling terminal too, and its stdout a
// buffer.
type ptyGray struct {
	cmd    *exec.Cmd
	master *os.File
	slave  *os.File
	before *term.State // the terminal's settings before gray ran
	screen *pickertest.Buffer
	stdout *bytes.Buffer
	exited chan error
	fake   *fakeapi.Server
	// stop ends read, which has ended when reading is closed.
	stop    atomic.Bool
	reading chan struct{}
}

// read copies what gray writes on the terminal to screen until stop: a
// moment at most between reads, so that the master can then be closed for
// real, with no read of it pending.
func (p *ptyGray) read() {
	defer close(p.reading)
	fd := int(p.master.Fd())
	buf := make([]byte, 4096)
	for !p.stop.Load() {
		var readable unix.FdSet
		readable.Set(fd)
		wait := unix.NsecToTimeval((50 * time.Millisecond).Nanoseconds())
		if n, err := unix.Select(fd+1, &readable, nil, nil, &wait); err != nil || n == 0 {
			continue
		}
		n, err := unix.Read(fd, buf)
		if n > 0 {
			_, _ = p.screen.Write(buf[:n])
		}
		if err != nil && err != unix.EINTR && err != unix.EAGAIN || n == 0 && err == nil {
			return
		}
	}
}

// stopReading stops read and waits for it to end, at most deadline: it
// waits at most 50 ms for each read, so it ends at once.
func (p *ptyGray) stopReading() error {
	p.stop.Store(true)
	select {
	case <-p.reading:
		return nil
	case <-time.After(deadline):
		return errors.New("the terminal's reader did not stop")
	}
}

// closeTerminal closes the terminal's master side, as a terminal window
// closing does.
func (p *ptyGray) closeTerminal(t *testing.T) {
	t.Helper()
	require.NoError(t, p.stopReading())
	require.NoError(t, p.master.Close()) // a second Close at cleanup does nothing
}

// writeTerminal writes s to the terminal's master side, as keys typed, or
// fails within deadline: a terminal whose input nobody reads fills, and a
// plain write would then wait for ever. Each write is made only when the
// terminal can take it, so none is left pending.
func writeTerminal(master *os.File, s string) error {
	fd := int(master.Fd())
	end := time.Now().Add(deadline)
	for b := []byte(s); len(b) > 0; {
		if !time.Now().Before(end) {
			return fmt.Errorf("the terminal took %d of %d bytes in %s: nobody reads it", len(s)-len(b), len(s), deadline)
		}
		var writable unix.FdSet
		writable.Set(fd)
		wait := unix.NsecToTimeval((50 * time.Millisecond).Nanoseconds())
		if n, err := unix.Select(fd+1, nil, &writable, nil, &wait); err != nil || n == 0 {
			continue
		}
		n, err := unix.Write(fd, b)
		if err != nil && err != unix.EINTR && err != unix.EAGAIN {
			return fmt.Errorf("writing to the terminal: %w", err)
		}
		b = b[max(n, 0):]
	}
	return nil
}

// waterID is the second task of the list the picker offers.
const waterID = "7c210000-0000-4000-8000-000000000002"

// startPicking starts gray, the built binary, with args on a pseudo-terminal of 80 by
// 24, signed in to a fake API whose task list holds Buy milk and Water
// plants, and returns once the picker is drawn. before queues what the
// command asks after the pick.
func startPicking(t *testing.T, gray string, before func(*fakeapi.Server), args ...string) *ptyGray {
	t.Helper()
	return startPickingTyped(t, gray, "", before, args...)
}

// startPickingTyped is startPicking with typed written to the terminal
// before gray starts: keys typed ahead, waiting in the terminal's queue.
func startPickingTyped(t *testing.T, gray, typed string, before func(*fakeapi.Server), args ...string) *ptyGray {
	t.Helper()
	master, slave, err := pickertest.OpenPTY()
	if err != nil {
		t.Skipf("no pseudo-terminal here: %v", err)
	}
	size := struct{ rows, cols, x, y uint16 }{24, 80, 0, 0}
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, slave.Fd(), syscall.TIOCSWINSZ, uintptr(unsafe.Pointer(&size))); errno != 0 {
		t.Fatalf("setting the terminal's size: %v", errno)
	}
	state, err := term.GetState(int(slave.Fd()))
	require.NoError(t, err)

	fake := fakeapi.New(t)
	water := fakeapi.Task(func(tk *wire.Task) {
		tk.ID = uuid.MustParse(waterID)
		tk.ShortID, tk.Title = "7c21", "Water plants"
	}, fakeapi.Due("2026-12-05"), fakeapi.Repeating("FREQ=WEEKLY;BYDAY=SA", "schedule"))
	fake.Reply(http.MethodGet, "/api/v1/tasks", fakeapi.OK([]wire.Task{fakeapi.Task(fakeapi.Due("2026-12-02")), water}))
	fake.Reply(http.MethodGet, "/api/v1/me", fakeapi.OK(fakeapi.Me()))
	if before != nil {
		before(fake)
	}

	configDir := filepath.Join(t.TempDir(), "config")
	server, err := prefs.ParseServer(fake.URL)
	require.NoError(t, err)
	st := store.Open(store.Options{ConfigDir: configDir, Dir: prefs.ServerDir(configDir, server),
		Account: prefs.ServerKey(server), Keychain: storetest.NewMemoryKeychain(), Choice: store.ChooseFile})
	require.NoError(t, st.Save(store.Tokens{Access: store.NewSecret("acc-" + uuid.NewString()), Refresh: store.NewSecret("ref-" + uuid.NewString()),
		ExpiresAt: time.Now().Add(time.Hour), Scope: "gray:read gray:write", ClientID: "gray-cli",
		TokenURL: "http://127.0.0.1:9/oauth/token"}))

	cmd := exec.Command(gray, args...)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "GRAY_CONFIG_DIR=" + configDir,
		"GRAY_SERVER=" + fake.URL, "GRAY_TOKEN_STORE=file", "TERM=xterm-256color"}
	p := &ptyGray{cmd: cmd, master: master, slave: slave, before: state, screen: pickertest.NewBuffer(),
		stdout: &bytes.Buffer{}, exited: make(chan error, 1), fake: fake}
	cmd.Stdin, cmd.Stderr, cmd.Stdout = slave, slave, p.stdout
	// A session of its own, so that nothing typed at the terminal running
	// the tests reaches it. The pseudo-terminal is not its controlling
	// terminal: a session leader's exit would revoke the terminal, and
	// the test reads its settings afterwards.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if typed != "" {
		require.NoError(t, writeTerminal(master, typed))
	}
	require.NoError(t, cmd.Start())
	go func() { p.exited <- cmd.Wait() }()
	p.reading = make(chan struct{})
	go p.read()
	// gray is killed whenever the test ends, passed or failed. The reader
	// stops before the master closes: a read left running would take the
	// next test's terminal, which reuses the descriptor.
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		if err := p.stopReading(); err != nil {
			t.Error(err)
		}
		_ = master.Close()
		_ = slave.Close()
	})
	if !p.screen.WaitFor("Enter picks", deadline) {
		t.Fatalf("the picker was not drawn within %s:\n%q", deadline, p.screen.String())
	}
	return p
}

// settled returns once the picker takes keys, its settle window over
// (picker.Settle): it presses ↓ until the selection moves to Water plants,
// then ↑, and waits for that frame, which leaves Buy milk selected.
func (p *ptyGray) settled(t *testing.T) {
	t.Helper()
	end := time.Now().Add(deadline)
	for !p.screen.WaitFor("› 7c21", 20*time.Millisecond) {
		require.True(t, time.Now().Before(end), "the picker took no key within %s:\n%q", deadline, p.screen.String())
		p.press(t, "\x1b[B")
	}
	frames := strings.Count(p.screen.String(), "Enter picks")
	p.press(t, "\x1b[A")
	require.True(t, p.screen.WaitForCount("Enter picks", frames+1, deadline), "↑ drew nothing within %s:\n%q",
		deadline, p.screen.String())
}

// press writes keys to the terminal, as a person typing them.
func (p *ptyGray) press(t *testing.T, keys string) {
	t.Helper()
	require.NoError(t, writeTerminal(p.master, keys), "%q", p.screen.String())
}

// idle returns once no draw of the picker's is under way, nor will one
// begin: it presses Ctrl-A, which the picker ignores and which draws
// nothing, and waits until gray has read it. A frame's bytes are on the
// terminal before its draw is over, so a frame seen is no draw ended; but
// the picker reads keys only between draws. A test needs it before a stop
// that goes through picker.Abandon (a second stop signal, SIGQUIT) when it
// asserts the erase, which Abandon writes only when no draw is under way.
func (p *ptyGray) idle(t *testing.T) {
	t.Helper()
	p.press(t, "\x01")
	end := time.Now().Add(deadline)
	for unread(t, p.slave) {
		require.True(t, time.Now().Before(end), "gray read no key within %s:\n%q", deadline, p.screen.String())
		time.Sleep(time.Millisecond)
	}
}

// unread reports whether the terminal holds a key gray has not read. It
// asks select(2), not FIONREAD: Linux hands a key written to the master to
// the terminal later, from a work queue, which select waits for and
// FIONREAD does not, so FIONREAD can count a key on its way as read.
func unread(t *testing.T, slave *os.File) bool {
	t.Helper()
	fd := int(slave.Fd())
	var readable unix.FdSet
	readable.Set(fd)
	var now unix.Timeval // a zero wait: what is there now
	n, err := unix.Select(fd+1, &readable, nil, nil, &now)
	if err == unix.EINTR {
		return true // interrupted: the caller asks again
	}
	require.NoError(t, err)
	return n > 0
}

// wait returns gray's exit status once it ends.
func (p *ptyGray) wait(t *testing.T) int {
	t.Helper()
	select {
	case err := <-p.exited:
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return exit.ExitCode()
		}
		require.NoError(t, err)
		return 0
	case <-time.After(deadline):
		_ = p.cmd.Process.Kill()
		t.Fatalf("gray did not end within %s\n%q", deadline, p.screen.String())
		return -1
	}
}

// assertRestored asserts that the terminal's settings are what they were
// before gray ran, and that the picker erased its drawing and showed the
// cursor.
func (p *ptyGray) assertRestored(t *testing.T) {
	t.Helper()
	after, err := term.GetState(int(p.slave.Fd()))
	require.NoError(t, err)
	assert.Equal(t, p.before, after, "the terminal's settings differ from before gray ran")
	require.True(t, p.screen.WaitFor(erased, deadline), "the drawing was not erased within %s: %q", deadline, p.screen.String())
}

func TestThePickerRestoresTheTerminal(t *testing.T) {
	gray := buildGray(t)
	for _, tt := range []struct {
		name   string
		args   []string
		before func(*fakeapi.Server)
		act    func(t *testing.T, p *ptyGray)
		code   int
		screen string // a part of what the terminal shows after the picker
		stdout string
	}{
		{name: "a choice", args: []string{"show"},
			before: func(f *fakeapi.Server) {
				f.Reply(http.MethodGet, "/api/v1/tasks/"+strings.ReplaceAll(waterID, "-", ""), fakeapi.OK(fakeapi.Task(func(tk *wire.Task) {
					tk.ID, tk.ShortID, tk.Title = uuid.MustParse(waterID), "7c21", "Water plants"
				})))
				f.Reply(http.MethodGet, "/api/v1/me", fakeapi.OK(fakeapi.Me()))
			},
			act: func(t *testing.T, p *ptyGray) { p.press(t, "\x1b[B\r") }, code: 0, stdout: "7c21  Water plants"},
		{name: "Escape", args: []string{"done"},
			act: func(t *testing.T, p *ptyGray) { p.press(t, "\x1b") }, code: 1, screen: "Nothing picked."},
		{name: "q", args: []string{"done"},
			act: func(t *testing.T, p *ptyGray) { p.press(t, "q") }, code: 1, screen: "Nothing picked."},
		{name: "Ctrl-C", args: []string{"done"},
			act: func(t *testing.T, p *ptyGray) { p.press(t, "\x03") }, code: 1, screen: "Nothing picked."},
		{name: "SIGTERM", args: []string{"done"},
			act:  func(t *testing.T, p *ptyGray) { require.NoError(t, p.cmd.Process.Signal(syscall.SIGTERM)) },
			code: 1, screen: "interrupted"},
		{name: "SIGHUP", args: []string{"done"},
			act:  func(t *testing.T, p *ptyGray) { require.NoError(t, p.cmd.Process.Signal(syscall.SIGHUP)) },
			code: 1, screen: "interrupted"},
		{name: "SIGINT from outside", args: []string{"done"},
			act:  func(t *testing.T, p *ptyGray) { require.NoError(t, p.cmd.Process.Signal(os.Interrupt)) },
			code: 1, screen: "interrupted"},
		{name: "two stop signals at once", args: []string{"done"},
			act: func(t *testing.T, p *ptyGray) {
				p.idle(t)
				require.NoError(t, p.cmd.Process.Signal(syscall.SIGTERM))
				require.NoError(t, p.cmd.Process.Signal(syscall.SIGHUP))
			}, code: 1},
		{name: "an API error after the pick", args: []string{"done"},
			before: func(f *fakeapi.Server) {
				f.Reply(http.MethodPost, "/api/v1/tasks/"+waterID+"/complete",
					fakeapi.Err(http.StatusInternalServerError, "DATABASE_ERROR", "Database error", nil))
			},
			act: func(t *testing.T, p *ptyGray) { p.press(t, "j\r") }, code: 1, screen: "error: Database error"},
		{name: "SIGQUIT", args: []string{"done"},
			act: func(t *testing.T, p *ptyGray) {
				p.idle(t)
				require.NoError(t, p.cmd.Process.Signal(syscall.SIGQUIT))
			}, code: 2, screen: "SIGQUIT"},
		{name: "a pasted burst", args: []string{"rm"},
			act: func(t *testing.T, p *ptyGray) {
				// The pick and a yes pasted with it, in one burst: the yes
				// may not answer the question. (A key typed between the
				// pick and the question is internal/cli's
				// TestRmIgnoresWhatComesJustAfterThePick, with
				// TestSystemEnvActsOnStdin below: on a real terminal,
				// whether a key lands in that moment is a matter of timing.)
				p.press(t, "\x1b[B\ry\n")
				require.True(t, p.screen.WaitFor("[y/N] ", deadline), "no question: %q", p.screen.String())
				p.press(t, "n\n")
			}, code: 1, screen: `Delete "Water plants" (7c21)? [y/N]`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := startPicking(t, gray, tt.before, tt.args...)
			p.settled(t)
			tt.act(t, p)
			assert.Equal(t, tt.code, p.wait(t), "%q", p.screen.String())
			p.assertRestored(t)
			if tt.screen != "" {
				assert.True(t, p.screen.WaitFor(tt.screen, deadline), "%q", p.screen.String())
			}
			assert.Contains(t, p.stdout.String(), tt.stdout)
			if strings.HasPrefix(tt.name, "a pasted burst") {
				assert.True(t, p.screen.WaitFor("Nothing was deleted.", deadline), "%q", p.screen.String())
			}
		})
	}
}

// The terminal closing under the picker ends gray, which does not wait.
func TestThePickerEndsWhenTheTerminalCloses(t *testing.T) {
	p := startPicking(t, buildGray(t), nil, "done")
	p.closeTerminal(t)
	assert.Equal(t, 1, p.wait(t))
}

// Keys typed before gray started, waiting in the terminal's queue (an
// Enter, which would choose Buy milk, and more), are discarded: the
// picker acts only on keys pressed once it is drawn and settled, here ↓
// and Enter, which choose Water plants.
func TestThePickerIgnoresKeysTypedBeforeIt(t *testing.T) {
	gray := buildGray(t)
	water := fakeapi.Task(func(tk *wire.Task) { tk.ID, tk.ShortID, tk.Title = uuid.MustParse(waterID), "7c21", "Water plants" })
	for _, tt := range []struct {
		name   string
		args   []string
		before func(*fakeapi.Server)
		stdout string
	}{
		{"done", []string{"done"}, func(f *fakeapi.Server) {
			f.Reply(http.MethodPost, "/api/v1/tasks/"+waterID+"/complete", fakeapi.OK(water))
		}, "Water plants"},
		{"skip", []string{"skip"}, func(f *fakeapi.Server) {
			f.Reply(http.MethodPost, "/api/v1/tasks/"+waterID+"/skip", fakeapi.OK(water))
		}, "Water plants skipped"},
		{"move", []string{"move", "--project", "work"}, func(f *fakeapi.Server) {
			f.Reply(http.MethodGet, "/api/v1/projects", fakeapi.OK([]wire.Project{fakeapi.Inbox, fakeapi.Work}))
			moved := water
			moved.ProjectID, moved.ProjectName = fakeapi.Work.ID, fakeapi.Work.Name
			f.Reply(http.MethodPost, "/api/v1/tasks/"+waterID+"/move", fakeapi.OK(wire.MoveResult{Task: moved, RemovedLabels: []string{}}))
		}, "Water plants moved to Work"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := startPickingTyped(t, gray, "\r\r"+"j"+"\x1b[B", tt.before, tt.args...)
			p.settled(t)
			p.press(t, "\x1b[B\r")
			require.Equal(t, 0, p.wait(t), "%q", p.screen.String())
			p.assertRestored(t)
			assert.Contains(t, p.stdout.String(), tt.stdout)
		})
	}
}

// gray's own Env (cli.SystemEnv, which main runs) acts on stdin, the
// terminal: its MakeRaw puts it in raw mode for the picker and restores it,
// and its DiscardInput drops what was typed on it and not read
// (picker.Discard). A delete's question relies on that discard, made after
// its settle wait, to drop a y typed between the pick and the question:
// internal/cli's TestRmIgnoresWhatComesJustAfterThePick holds that rule,
// and the tests of the built gray above type no key in that moment, since
// on a real terminal whether one lands there is a matter of timing.
func TestSystemEnvActsOnStdin(t *testing.T) {
	master, slave, err := pickertest.OpenPTY()
	if err != nil {
		t.Skipf("no pseudo-terminal here: %v", err)
	}
	t.Cleanup(func() { _ = master.Close(); _ = slave.Close() })
	stdin := os.Stdin
	os.Stdin = slave
	t.Cleanup(func() { os.Stdin = stdin })
	t.Setenv("GRAY_CONFIG_DIR", t.TempDir())
	env, err := cli.SystemEnv("test")
	require.NoError(t, err)
	assert.True(t, env.StdinTerminal)

	// A whole line, readable in line mode until it is discarded.
	require.NoError(t, writeTerminal(master, "y\n"))
	end := time.Now().Add(deadline)
	for !unread(t, slave) {
		require.True(t, time.Now().Before(end), "the line did not arrive within %s", deadline)
		time.Sleep(time.Millisecond)
	}
	require.NoError(t, env.DiscardInput())
	assert.False(t, unread(t, slave), "DiscardInput drops what stdin holds")

	fd := int(slave.Fd())
	before, err := term.GetState(fd)
	require.NoError(t, err)
	_, restore, err := env.MakeRaw()
	require.NoError(t, err)
	raw, err := term.GetState(fd)
	require.NoError(t, err)
	assert.NotEqual(t, before, raw, "MakeRaw puts stdin in raw mode")
	require.NoError(t, restore())
	after, err := term.GetState(fd)
	require.NoError(t, err)
	assert.Equal(t, before, after, "and restore puts it back")
}
