package store

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/zalando/go-keyring"
)

func TestNoSessionBusMeansNoKeychainAndNoAutolaunch(t *testing.T) {
	// Without a session bus, godbus would start one by running dbus-launch,
	// found through PATH, leaving a bus daemon behind. SystemKeychain looks
	// for a bus without starting one, and finding none, says there is no
	// keychain without asking go-keyring, so the store uses its file.
	// os.Getuid, not user.Current: without cgo, user.Current needs a
	// passwd entry, which a container's uid may not have.
	uid := strconv.Itoa(os.Getuid())
	for _, name := range []string{"bus", "dbus-session"} {
		if p := filepath.Join("/run/user", uid, name); fileExists(p) {
			t.Skipf("this machine has a session bus (%s); the test needs a machine without one, such as a container", p)
		}
	}
	bin := t.TempDir()
	marker := filepath.Join(t.TempDir(), "dbus-launch-ran")
	require.NoError(t, os.WriteFile(filepath.Join(bin, "dbus-launch"), []byte("#!/bin/sh\n: > \"$GRAY_TEST_MARKER\"\nexit 1\n"), 0o700))
	out, err := childOutput("TestNoSessionBusChild",
		"GRAY_TEST_NO_BUS_CHILD=1",
		"DBUS_SESSION_BUS_ADDRESS=",
		"GRAY_TEST_MARKER="+marker,
		"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	assert.NoFileExists(t, marker, "dbus-launch was run")
	requireChildPassed(t, "TestNoSessionBusChild", out, err)
}

func TestNoSessionBusChild(t *testing.T) {
	if os.Getenv("GRAY_TEST_NO_BUS_CHILD") != "1" {
		t.Skip("run by TestNoSessionBusMeansNoKeychainAndNoAutolaunch")
	}
	kc := SystemKeychain()
	_, err := kc.Get(KeychainService, "https://x.test")
	assert.ErrorIs(t, err, ErrKeychainUnavailable)
	assert.ErrorIs(t, kc.Set(KeychainService, "https://x.test", "v"), ErrKeychainUnavailable)
	assert.ErrorIs(t, kc.Delete(KeychainService, "https://x.test"), ErrKeychainUnavailable)

	var notices []string
	config := t.TempDir()
	s := Open(Options{ConfigDir: config, Dir: filepath.Join(config, "server"), Account: "https://x.test", Keychain: kc,
		Notice: func(m string) { notices = append(notices, m) }})
	require.NoError(t, s.Save(Tokens{Access: NewSecret("acc-" + randomHex(t, 8)), ClientID: "c",
		TokenURL: "https://id.test/oauth/token", ExpiresAt: time.Date(2026, 12, 1, 10, 30, 0, 0, time.UTC)}))
	k, recorded, err := s.Kind()
	require.NoError(t, err)
	assert.True(t, recorded)
	assert.Equal(t, KindFile, k)
	assert.Len(t, notices, 1)
	require.NoError(t, s.Delete())
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func TestASecretServiceThatCannotRunIsARefusal(t *testing.T) {
	// The Secret Service went away after the probe found it: there is no
	// keychain. One the bus can start but that fails to start is a
	// keychain that refuses, as is anything else.
	tests := []struct {
		err         error
		unavailable bool
	}{
		{dbus.Error{Name: "org.freedesktop.DBus.Error.ServiceUnknown"}, true},
		{&dbus.Error{Name: "org.freedesktop.DBus.Error.NameHasNoOwner"}, true},
		{dbus.Error{Name: "org.freedesktop.DBus.Error.Spawn.ChildExited", Body: []any{"Process org.freedesktop.secrets exited with status 1"}}, false},
		{fmt.Errorf("wrapped: %w", dbus.Error{Name: "org.freedesktop.DBus.Error.Spawn.ExecFailed"}), false},
		{dbus.Error{Name: "org.freedesktop.DBus.Error.AccessDenied"}, false},
		{dbus.Error{Name: "org.freedesktop.DBus.Error.NoReply"}, false},
		{errors.New("failed to unlock correct collection '/org/freedesktop/secrets/aliases/default'"), false},
	}
	for _, tt := range tests {
		t.Run(tt.err.Error(), func(t *testing.T) {
			keyring.MockInitWithError(tt.err)
			err := systemKeychain{}.Set(KeychainService, "https://x.test", "v")
			require.Error(t, err)
			assert.Equal(t, tt.unavailable, errors.Is(err, ErrKeychainUnavailable), "%v", err)
			if !tt.unavailable {
				assert.Contains(t, err.Error(), "GRAY_TOKEN_STORE=file")
			}
		})
	}
}

// "No keychain" is only no session bus at all, or a bus on which nothing
// provides the Secret Service. A bus address that is set but cannot be
// used (a stale socket, a transport gray does not use, a bus that refuses
// gray) is a keychain that refuses: an error naming GRAY_TOKEN_STORE=file,
// and never the file. No program named by the address is run.
func TestABusAddressThatCannotBeUsedIsARefusal(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "ran")
	script := filepath.Join(t.TempDir(), "bus")
	require.NoError(t, os.WriteFile(script, []byte("#!/bin/sh\n: > "+marker+"\n"), 0o700))
	// A listener that counts connections: a bus on a transport gray does
	// not use is never even dialled.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer ln.Close()
	var dialled atomic.Int32
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			dialled.Add(1)
			_ = c.Close()
		}
	}()
	port := strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
	for _, addr := range []string{
		"tcp:host=127.0.0.1,port=" + port,
		"nonce-tcp:host=127.0.0.1,port=" + port + ",noncefile=" + script,
		"unix:path=/nonexistent/bus;tcp:host=127.0.0.1,port=" + port,
		"unix:path=" + filepath.Join(t.TempDir(), "stale-bus"),
		"unixexec:path=" + script,
		"autolaunch:",
		"tcp:host=127.0.0.1,port=1",
		"launchd:env=DBUS_LAUNCHD_SESSION_BUS_SOCKET",
		"unix:path=/nonexistent/bus;unixexec:path=" + script,
		"nonsense",
	} {
		t.Run(addr, func(t *testing.T) {
			t.Setenv("DBUS_SESSION_BUS_ADDRESS", addr)
			err := probeKeychain()
			require.Error(t, err)
			assert.NotErrorIs(t, err, ErrKeychainUnavailable)
			assert.Contains(t, err.Error(), "GRAY_TOKEN_STORE=file")

			config := t.TempDir()
			s := Open(Options{ConfigDir: config, Dir: filepath.Join(config, "server"), Account: "https://x.test",
				Keychain: systemKeychain{probe: probeKeychain}})
			require.Error(t, s.Save(Tokens{Access: NewSecret("acc-" + randomHex(t, 8)), ClientID: "c",
				TokenURL: "https://id.test/oauth/token", ExpiresAt: time.Date(2026, 12, 1, 10, 30, 0, 0, time.UTC)}))
			assert.NoFileExists(t, filepath.Join(config, "server", "tokens.json"), "it fell back to the file")
		})
	}
	assert.NoFileExists(t, marker, "a program named by the bus address was run")
	assert.Equal(t, int32(0), dialled.Load(), "a bus on a transport gray does not use was dialled")
}
