package passwords

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"

	"github.com/godbus/dbus/v5"
)

const secretService = "org.freedesktop.secrets"

// exists asks the session bus for the Secret Service, running or ready to start.
// go-keyring gives the same kind of error for a missing one and for a locked one.
// Any doubt is an error: false puts the sign-in in a file, and a store that fails
// must not do that.
func exists() (bool, error) {
	if os.Getenv("DBUS_SESSION_BUS_ADDRESS") == "" {
		// without the address, the library would start a bus of its own
		if _, err := os.Stat(fmt.Sprintf("/run/user/%d/bus", os.Getuid())); errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
	}
	conn, err := dbus.ConnectSessionBus()
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil // the address is left over from a session that ended
	}
	if err != nil {
		return false, err
	}
	defer conn.Close()

	for _, list := range []string{"ListNames", "ListActivatableNames"} {
		var names []string
		if err := conn.BusObject().Call("org.freedesktop.DBus."+list, 0).Store(&names); err != nil {
			return false, err
		}
		if slices.Contains(names, secretService) {
			return true, nil
		}
	}
	return false, nil
}
