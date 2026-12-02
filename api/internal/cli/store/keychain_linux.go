package store

import (
	"context"
	"errors"
	"fmt"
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
// as ErrKeychainUnavailable when none does, before go-keyring is asked.
//
// go-keyring reaches the Secret Service through godbus's shared session-bus
// connection, which, when it finds no bus (no DBUS_SESSION_BUS_ADDRESS and
// no /run/user/<uid>/bus), starts one by running dbus-launch, found through
// PATH, and leaves that bus daemon running. So the bus is looked for here
// without starting one (SessionBusPrivateNoAutoStartup): none is no
// keychain. On a bus, the Secret Service exists if its name has an owner or
// can be started by the bus (activatable). A bus that cannot answer those
// questions is an error, not a missing keychain.
func probeKeychain() error {
	conn, err := dbus.SessionBusPrivateNoAutoStartup()
	if err != nil {
		return fmt.Errorf("%w: no D-Bus session bus (%v)", ErrKeychainUnavailable, err)
	}
	defer conn.Close()
	if err := conn.Auth(nil); err != nil {
		return fmt.Errorf("%w: the D-Bus session bus refused gray (%v)", ErrKeychainUnavailable, err)
	}
	if err := conn.Hello(); err != nil {
		return fmt.Errorf("%w: the D-Bus session bus refused gray (%v)", ErrKeychainUnavailable, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), probeTimeout)
	defer cancel()
	bus := conn.BusObject()
	var owned bool
	if err := bus.CallWithContext(ctx, "org.freedesktop.DBus.NameHasOwner", 0, secretService).Store(&owned); err != nil {
		return fmt.Errorf("asking the D-Bus session bus for the Secret Service: %v", err)
	}
	if owned {
		return nil
	}
	var activatable []string
	if err := bus.CallWithContext(ctx, "org.freedesktop.DBus.ListActivatableNames", 0).Store(&activatable); err != nil {
		return fmt.Errorf("asking the D-Bus session bus for the Secret Service: %v", err)
	}
	if slices.Contains(activatable, secretService) {
		return nil
	}
	return fmt.Errorf("%w: nothing on the D-Bus session bus provides the Secret Service (%s)", ErrKeychainUnavailable, secretService)
}

// describeKeychainError is the Secret Service's own message.
func describeKeychainError(err error) string { return "the Secret Service: " + err.Error() }

// noKeychainService reports whether err, from the Secret Service's bus, says
// that no Secret Service is running: its name has no owner (it went away
// after probeKeychain looked), or the bus could not start it (activation
// failed: GNOME Keyring installed on a machine where it cannot run). Any
// other error is a Secret Service that exists and refuses.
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
		name == "org.freedesktop.DBus.Error.NameHasNoOwner" ||
		strings.HasPrefix(name, "org.freedesktop.DBus.Error.Spawn.")
}
