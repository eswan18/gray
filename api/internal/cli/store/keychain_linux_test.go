package store

import (
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"testing"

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
	u, err := user.Current()
	require.NoError(t, err)
	for _, name := range []string{"bus", "dbus-session"} {
		if p := filepath.Join("/run/user", u.Uid, name); fileExists(p) {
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
	s := Open(Options{Dir: filepath.Join(t.TempDir(), "server"), Account: "https://x.test", Keychain: kc,
		Notice: func(m string) { notices = append(notices, m) }})
	require.NoError(t, s.Save(Tokens{Access: "acc-" + randomHex(t, 8), ClientID: "c", TokenURL: "u"}))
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

func TestASecretServiceThatCannotRunIsNone(t *testing.T) {
	// The bus can start a Secret Service but it fails to start, or it went
	// away: there is no keychain. Any other refusal is the keychain's.
	tests := []struct {
		err         error
		unavailable bool
	}{
		{dbus.Error{Name: "org.freedesktop.DBus.Error.ServiceUnknown"}, true},
		{&dbus.Error{Name: "org.freedesktop.DBus.Error.NameHasNoOwner"}, true},
		{dbus.Error{Name: "org.freedesktop.DBus.Error.Spawn.ChildExited", Body: []any{"Process org.freedesktop.secrets exited with status 1"}}, true},
		{fmt.Errorf("wrapped: %w", dbus.Error{Name: "org.freedesktop.DBus.Error.Spawn.ExecFailed"}), true},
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
		})
	}
}
