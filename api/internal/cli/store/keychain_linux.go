package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

// secretService is the bus name of the Secret Service, which GNOME Keyring,
// KWallet and KeePassXC provide.
const secretService = "org.freedesktop.secrets"

// probeTimeout bounds the questions probeKeychain asks the bus.
const probeTimeout = 5 * time.Second

// probeKeychain reports whether a Secret Service exists for this session,
// before go-keyring is asked.
//
// There is no keychain (ErrKeychainUnavailable), and the store may use its
// file, only when there is no session bus at all (DBUS_SESSION_BUS_ADDRESS
// unset or empty, and no /run/user/<uid>/bus), or when a bus answers and
// nothing on it provides the Secret Service or can be started to.
//
// Everything else is a keychain that refuses: an error naming
// GRAY_TOKEN_STORE=file as the way to choose the file. That covers a bus
// address that is set but cannot be used: a stale socket, as tmux keeps
// after the session that started it ends; a transport gray does not use
// (only unix: is used, and no other is ever dialled, so an address such as
// unixexec: or autolaunch: never runs a program); a bus that refuses
// gray's authentication or hello; and a bus that cannot answer. Otherwise
// one stale variable would silently move a sign-in to the file and leave
// the earlier one in the keychain.
//
// go-keyring itself reaches the bus through godbus's shared session-bus
// connection, which with no bus at all runs dbus-launch, found through
// PATH. It is never asked then: the probe says there is no keychain first.
func probeKeychain() error {
	addr := os.Getenv("DBUS_SESSION_BUS_ADDRESS")
	if addr == "" {
		path := fmt.Sprintf("/run/user/%d/bus", os.Getuid())
		if _, err := os.Stat(path); err != nil {
			return fmt.Errorf("%w: no D-Bus session bus (DBUS_SESSION_BUS_ADDRESS is not set, and there is no %s)",
				ErrKeychainUnavailable, path)
		}
		addr = "unix:path=" + path
	}
	if err := checkBusAddress(addr); err != nil {
		return busRefusal(err)
	}
	conn, err := dbus.Dial(addr)
	if err != nil {
		return busRefusal(fmt.Errorf("it cannot be reached: %v", err))
	}
	defer conn.Close()
	if err := conn.Auth(nil); err != nil {
		return busRefusal(fmt.Errorf("it refused gray: %v", err))
	}
	if err := conn.Hello(); err != nil {
		return busRefusal(fmt.Errorf("it refused gray: %v", err))
	}
	ctx, cancel := context.WithTimeout(context.Background(), probeTimeout)
	defer cancel()
	bus := conn.BusObject()
	var owned bool
	if err := bus.CallWithContext(ctx, "org.freedesktop.DBus.NameHasOwner", 0, secretService).Store(&owned); err != nil {
		return busRefusal(fmt.Errorf("it did not say whether the Secret Service runs: %v", err))
	}
	if owned {
		return nil
	}
	var activatable []string
	if err := bus.CallWithContext(ctx, "org.freedesktop.DBus.ListActivatableNames", 0).Store(&activatable); err != nil {
		return busRefusal(fmt.Errorf("it did not say whether the Secret Service can start: %v", err))
	}
	if slices.Contains(activatable, secretService) {
		return nil
	}
	return fmt.Errorf("%w: nothing on the D-Bus session bus provides the Secret Service (%s)", ErrKeychainUnavailable, secretService)
}

// checkBusAddress refuses a bus address any of whose parts uses a
// transport other than unix:.
func checkBusAddress(addr string) error {
	for _, part := range strings.Split(addr, ";") {
		if part == "" {
			continue
		}
		transport, _, ok := strings.Cut(part, ":")
		if !ok || transport != "unix" {
			return fmt.Errorf("its address uses a transport gray does not use (%q); only unix: is used",
				cleanTransport(transport))
		}
	}
	return nil
}

// cleanTransport keeps a transport's name short and printable.
func cleanTransport(s string) string {
	if len(s) > 32 {
		s = s[:32]
	}
	return strings.Map(func(r rune) rune {
		if r < ' ' || r > '~' {
			return '?'
		}
		return r
	}, s)
}

// keychainFileAdvice is how a refusal of the Secret Service ends.
const keychainFileAdvice = "; if the keychain cannot be used here, set GRAY_TOKEN_STORE=file to keep the sign-in in a file"

// busRefusal is the error of a session bus that is set but cannot be used.
func busRefusal(err error) error {
	return fmt.Errorf("the D-Bus session bus is set but cannot be used for the keychain: %v%s", err, keychainFileAdvice)
}

// describeKeychainError is the Secret Service's own message, and how to
// choose the file instead.
func describeKeychainError(err error) string {
	return "the Secret Service: " + err.Error() + keychainFileAdvice
}

// noKeychainService reports whether err, from the Secret Service's bus, says
// that no Secret Service is there: its name has no owner, or no such
// service is known (it went away after probeKeychain looked). One the bus
// can start but that fails to start (Spawn.*) is a keychain that refuses,
// as is any other error.
func noKeychainService(err error) bool {
	var name string
	var value dbus.Error
	var pointer *dbus.Error
	switch {
	case errors.As(err, &value):
		name = value.Name
	case errors.As(err, &pointer) && pointer != nil:
		name = pointer.Name
	default:
		return false
	}
	return name == "org.freedesktop.DBus.Error.ServiceUnknown" ||
		name == "org.freedesktop.DBus.Error.NameHasNoOwner"
}
