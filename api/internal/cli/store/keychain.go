package store

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"time"

	"github.com/zalando/go-keyring"
)

// A Keychain holds secrets by service and account: the operating system's
// keychain (SystemKeychain), none (NoKeychain), or, in tests, one in memory
// (storetest.MemoryKeychain).
type Keychain interface {
	Get(service, account string) (string, error) // ErrNotInKeychain when absent
	Set(service, account, secret string) error
	Delete(service, account string) error // nil when absent
}

// ErrNotInKeychain is Get's error for an entry that is not there.
var ErrNotInKeychain = errors.New("store: not in the keychain")

// ErrKeychainUnavailable matches the error of a Keychain that does not exist
// here: no Secret Service on a Linux machine (no session bus, nothing on it
// providing org.freedesktop.secrets, or one the bus cannot start), no
// security program on macOS, or a platform go-keyring does not support. Only then does the store use a
// file. A keychain that exists and refuses (locked, or access denied) gives
// any other error, and the store reports it rather than moving the tokens
// to a file the user did not choose.
var ErrKeychainUnavailable = errors.New("no keychain is available")

// KeychainTimeout bounds every call a Store makes to its keychain: an
// unlock prompt nobody answers, or a Secret Service that never replies,
// is a refusal after it (ErrKeychainTimedOut), never a hang.
const KeychainTimeout = 60 * time.Second

// ErrKeychainTimedOut matches the error of a keychain call that did not
// finish within the Store's timeout. It is a refusal: the store does not
// fall back to a file for it.
var ErrKeychainTimedOut = errors.New("the keychain did not answer in time")

// boundedKeychain is k with each call bounded by d. A call that times out
// is left running in the background; its result is dropped.
type boundedKeychain struct {
	k Keychain
	d time.Duration
}

func (b boundedKeychain) call(f func() (string, error)) (string, error) {
	type result struct {
		v   string
		err error
	}
	ch := make(chan result, 1)
	go func() {
		v, err := f()
		ch <- result{v, err}
	}()
	t := time.NewTimer(b.d)
	defer t.Stop()
	select {
	case r := <-ch:
		return r.v, r.err
	case <-t.C:
		return "", fmt.Errorf("%w: no answer within %s (is it waiting for you to unlock it?)", ErrKeychainTimedOut, b.d)
	}
}

func (b boundedKeychain) Get(service, account string) (string, error) {
	return b.call(func() (string, error) { return b.k.Get(service, account) })
}

func (b boundedKeychain) Set(service, account, secret string) error {
	_, err := b.call(func() (string, error) { return "", b.k.Set(service, account, secret) })
	return err
}

func (b boundedKeychain) Delete(service, account string) error {
	_, err := b.call(func() (string, error) { return "", b.k.Delete(service, account) })
	return err
}

// KeychainService is the service of gray's keychain entries; the account is
// the server's prefs.ServerKey (the plan's call).
const KeychainService = "gray"

// Prober is a Keychain that can say, cheaply and without asking the person
// anything, whether a keychain exists here at all: ErrKeychainUnavailable
// when it does not. A keychain that exists may still refuse a call.
type Prober interface {
	Probe() error
}

// NoKeychain is a Keychain that does not exist: every call fails with
// ErrKeychainUnavailable, so a store given it keeps its tokens in the file.
type NoKeychain struct{}

// Probe is ErrKeychainUnavailable.
func (NoKeychain) Probe() error { return ErrKeychainUnavailable }

func (NoKeychain) Get(string, string) (string, error) { return "", ErrKeychainUnavailable }
func (NoKeychain) Set(string, string, string) error   { return ErrKeychainUnavailable }
func (NoKeychain) Delete(string, string) error        { return ErrKeychainUnavailable }

// SystemKeychain is the operating system's keychain, through go-keyring:
//
//   - macOS: the user's default keychain, through /usr/bin/security (named
//     by its absolute path). Set runs `security -i` and writes the command
//     holding the secret to its standard input, never to its arguments
//     (TestKeychainHelperTakesTheSecretOnStdin pins this to the version in
//     go.mod).
//   - Linux: the Secret Service (GNOME Keyring, KWallet, KeePassXC) over the
//     D-Bus session bus, the secret passed in a "plain" session (the bus is
//     the user's own). A bus is looked for without starting one. Without one,
//     without a Secret Service on it, or with one the bus fails to start,
//     there is no keychain (ErrKeychainUnavailable). A locked collection
//     whose unlock prompt is dismissed or cannot be shown is a refusal.
//
// keyring.ErrNotFound becomes ErrNotInKeychain, and Delete of an absent
// entry is nil.
func SystemKeychain() Keychain { return systemKeychain{probe: probeKeychain} }

// systemKeychain is SystemKeychain. probe, when set, runs before every call
// and says whether a keychain exists here at all; go-keyring is not asked
// when it fails.
type systemKeychain struct {
	probe func() error
}

func (k systemKeychain) Get(service, account string) (string, error) {
	if err := k.check(); err != nil {
		return "", err
	}
	v, err := keyring.Get(service, account)
	if errors.Is(err, keyring.ErrNotFound) {
		return "", ErrNotInKeychain
	}
	if err != nil {
		return "", keychainError(err)
	}
	return v, nil
}

func (k systemKeychain) Set(service, account, secret string) error {
	// go-keyring refuses these itself, but on macOS only after starting
	// security, which is then left waiting on its standard input.
	if len(secret) > maxKeychainSecret || securityCommandLength(service, account, secret) > securityCommandLimit {
		return fmt.Errorf("the sign-in is too large for the keychain (%d bytes; at most %d)", len(secret), maxKeychainSecret)
	}
	if err := k.check(); err != nil {
		return err
	}
	if err := keyring.Set(service, account, secret); err != nil {
		return keychainError(err)
	}
	return nil
}

func (k systemKeychain) Delete(service, account string) error {
	if err := k.check(); err != nil {
		return err
	}
	err := keyring.Delete(service, account)
	if err == nil || errors.Is(err, keyring.ErrNotFound) {
		return nil
	}
	return keychainError(err)
}

// Probe says whether a keychain exists here, as every call first checks:
// on Linux, a session bus with a Secret Service on it; on macOS, always.
func (k systemKeychain) Probe() error { return k.check() }

func (k systemKeychain) check() error {
	if k.probe == nil {
		return nil
	}
	return k.probe()
}

// keychainError says whether err means there is no keychain here, and
// otherwise describes the refusal as well as the platform allows.
func keychainError(err error) error {
	if errors.Is(err, keyring.ErrUnsupportedPlatform) || errors.Is(err, fs.ErrNotExist) || noKeychainService(err) {
		return fmt.Errorf("%w: %v", ErrKeychainUnavailable, err)
	}
	return errors.New(describeKeychainError(err))
}

// The limits of a keychain entry. Windows' credential manager takes a
// secret of at most 2,560 bytes. go-keyring's macOS Set writes one line to
// `security -i`, which it refuses over 4,096 bytes: the secret is
// base64-encoded behind a prefix, so 2,560 bytes of it fit beside any
// account a server URL can give (TestKeychainValueFitsTheMacOSLimit).
const (
	maxKeychainSecret    = 2560
	securityCommandLimit = 4096
)

// securityCommandLength is the length of the line go-keyring's macOS Set
// writes to `security -i` for these, counting every value as quoted.
func securityCommandLength(service, account, secret string) int {
	quoted := func(n int, s string) int { return n + 2 + 4*strings.Count(s, "'") }
	encoded := len("go-keyring-base64:") + base64.StdEncoding.EncodedLen(len(secret))
	return len("add-generic-password -U -s ") + quoted(len(service), service) +
		len(" -a ") + quoted(len(account), account) +
		len(" -w ") + quoted(encoded, "") + len("\n")
}
