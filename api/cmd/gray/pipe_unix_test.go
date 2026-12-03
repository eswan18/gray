//go:build darwin || linux

package main

import (
	"bytes"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/eswan18/gray/api/internal/cli/fakeapi"
	"github.com/eswan18/gray/api/internal/cli/prefs"
	"github.com/eswan18/gray/api/internal/cli/store"
	"github.com/eswan18/gray/api/internal/cli/store/storetest"
	"github.com/eswan18/gray/api/wire"
)

// gray ls | head -1: when whoever reads gray's output has gone, gray stops
// without a word on stderr, as a Unix program does, killed by SIGPIPE.
func TestABrokenPipeEndsGrayQuietly(t *testing.T) {
	gray := buildGray(t)
	fake := fakeapi.New(t)
	tasks := make([]wire.Task, 50)
	for i := range tasks {
		tasks[i] = fakeapi.Task()
	}

	configDir := filepath.Join(t.TempDir(), "config")
	server, err := prefs.ParseServer(fake.URL)
	require.NoError(t, err)
	st := store.Open(store.Options{ConfigDir: configDir, Dir: prefs.ServerDir(configDir, server),
		Account: prefs.ServerKey(server), Keychain: storetest.NewMemoryKeychain(), Choice: store.ChooseFile})
	require.NoError(t, st.Save(store.Tokens{Access: store.NewSecret("acc-" + strconv.FormatInt(time.Now().UnixNano(), 36)),
		Refresh: store.NewSecret("ref-" + strconv.FormatInt(time.Now().UnixNano()+1, 36)), ExpiresAt: time.Now().Add(time.Hour), Scope: "gray:read gray:write",
		ClientID: "gray-cli", TokenURL: "http://127.0.0.1:9/oauth/token"}))

	for _, args := range [][]string{{"ls"}, {"ls", "--json"}} {
		fake.Reply(http.MethodGet, "/api/v1/tasks", fakeapi.Reply{Status: http.StatusOK, Body: tasks, Optional: true})
		fake.Reply(http.MethodGet, "/api/v1/me", fakeapi.Reply{Status: http.StatusOK, Body: fakeapi.Me(), Optional: true})
		r, w, err := os.Pipe()
		require.NoError(t, err)
		require.NoError(t, r.Close()) // the reader has gone before gray writes
		cmd := exec.Command(gray, args...)
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "GRAY_CONFIG_DIR=" + configDir,
			"GRAY_SERVER=" + fake.URL, "GRAY_TOKEN_STORE=file"}
		var stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = w, &stderr
		err = cmd.Run()
		require.NoError(t, w.Close())
		var exit *exec.ExitError
		require.True(t, errors.As(err, &exit), "%v: %v", args, err)
		status, ok := exit.Sys().(syscall.WaitStatus)
		require.True(t, ok)
		assert.True(t, status.Signaled() && status.Signal() == syscall.SIGPIPE || status.ExitStatus() == 1,
			"%v: ended by SIGPIPE, or exit 1 where the signal is not delivered: %v", args, status)
		assert.Empty(t, stderr.String(), "%v: nothing on stderr", args)
	}
}
