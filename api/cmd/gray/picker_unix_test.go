//go:build darwin || linux

package main

import (
	"bytes"
	"errors"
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

// closeTerminal closes the terminal's master side, as a terminal window
// closing does.
func (p *ptyGray) closeTerminal(t *testing.T) {
	t.Helper()
	p.stop.Store(true)
	<-p.reading
	require.NoError(t, p.master.Close()) // a second Close at cleanup does nothing
}

// waterID is the second task of the list the picker offers.
const waterID = "7c210000-0000-4000-8000-000000000002"

// startPicking starts gray, the built binary, with args on a pseudo-terminal of 80 by
// 24, signed in to a fake API whose task list holds Buy milk and Water
// plants, and returns once the picker is drawn. before queues what the
// command asks after the pick.
func startPicking(t *testing.T, gray string, before func(*fakeapi.Server), args ...string) *ptyGray {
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
	require.NoError(t, cmd.Start())
	go func() { p.exited <- cmd.Wait() }()
	p.reading = make(chan struct{})
	go p.read()
	// The reader stops before the master closes: a read left running would
	// take the next test's terminal, which reuses the descriptor.
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		p.stop.Store(true)
		<-p.reading
		_ = master.Close()
		_ = slave.Close()
	})
	if !p.screen.WaitFor("Enter picks", deadline) {
		_ = cmd.Process.Kill()
		t.Fatalf("the picker was never drawn:\n%q", p.screen.String())
	}
	return p
}

// press writes keys to the terminal, as a person typing them.
func (p *ptyGray) press(t *testing.T, keys string) {
	t.Helper()
	_, err := p.master.WriteString(keys)
	require.NoError(t, err)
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
		t.Fatalf("gray did not end\n%q", p.screen.String())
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
	require.True(t, p.screen.WaitFor(erased, deadline), "the drawing was not erased: %q", p.screen.String())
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
				require.NoError(t, p.cmd.Process.Signal(syscall.SIGTERM))
				require.NoError(t, p.cmd.Process.Signal(syscall.SIGHUP))
			}, code: 1},
		{name: "an API error after the pick", args: []string{"done"},
			before: func(f *fakeapi.Server) {
				f.Reply(http.MethodPost, "/api/v1/tasks/"+waterID+"/complete",
					fakeapi.Err(http.StatusInternalServerError, "DATABASE_ERROR", "Database error", nil))
			},
			act: func(t *testing.T, p *ptyGray) { p.press(t, "j\r") }, code: 1, screen: "error: Database error"},
		{name: "a pasted burst", args: []string{"rm"},
			act: func(t *testing.T, p *ptyGray) {
				// The pick and a yes pasted with it, in one burst: the yes
				// may not answer the question. (A key typed between the
				// pick and the question is internal/cli's
				// TestRmPicksThenAsks: on a real terminal, when it lands is
				// a matter of timing.)
				p.press(t, "\x1b[B\ry\n")
				require.True(t, p.screen.WaitFor("[y/N] ", deadline), "no question: %q", p.screen.String())
				p.press(t, "n\n")
			}, code: 1, screen: `Delete "Water plants" (7c21)? [y/N]`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := startPicking(t, gray, tt.before, tt.args...)
			tt.act(t, p)
			assert.Equal(t, tt.code, p.wait(t), "%q", p.screen.String())
			p.assertRestored(t)
			if tt.screen != "" {
				assert.True(t, p.screen.WaitFor(tt.screen, deadline), "%q", p.screen.String())
			}
			assert.Contains(t, p.stdout.String(), tt.stdout)
			if tt.name == "a pasted burst" {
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
