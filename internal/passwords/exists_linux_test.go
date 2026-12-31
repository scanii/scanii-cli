package passwords

import (
	"net"
	"path/filepath"
	"testing"
)

// A computer without a session bus has no store. One whose bus doesn't work may
// have one, and that is an error.
func TestExists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bus")
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path="+path)
	if found, err := exists(); found || err != nil {
		t.Errorf("no bus: got %v, %v", found, err)
	}

	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	l.SetUnlinkOnClose(false)
	_ = l.Close()
	if found, err := exists(); found || err == nil {
		t.Errorf("a bus that refuses: got %v, %v", found, err)
	}
}
