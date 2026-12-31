package profile

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Another sc that reads the selection only delays the one that changes it.
func TestChangesWaitForAnotherReader(t *testing.T) {
	path := filepath.Join(t.TempDir(), "selected-profile")
	for name, change := range map[string]func() error{
		"replace": func() error { return replaceFile(path, []byte("work\n")) },
		"remove":  func() error { return removeFile(path) },
	} {
		if err := os.WriteFile(path, []byte("staging\n"), 0600); err != nil {
			t.Fatal(err)
		}
		reader, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		time.AfterFunc(200*time.Millisecond, func() { _ = reader.Close() })
		if err := change(); err != nil {
			t.Errorf("%s: %s", name, err)
		}
	}
}
