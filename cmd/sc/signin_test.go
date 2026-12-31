package main

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/uvasoftware/scanii-cli/internal/hosts"
	"github.com/uvasoftware/scanii-cli/internal/passwords"
)

const (
	portalEnv = "SC_TEST_PORTAL"
	apiEnv    = "SC_TEST_API"
	storeEnv  = "SC_TEST_STORE"
)

// useTestSignIns points the sc under test at the servers and at the password
// store of the test. It never touches the ones of the person running it.
func useTestSignIns() {
	hosts.Portal, hosts.API = "http://127.0.0.1:1", "http://127.0.0.1:1"
	if v := os.Getenv(portalEnv); v != "" {
		hosts.Portal = v
	}
	if v := os.Getenv(apiEnv); v != "" {
		hosts.API = v
	}
	passwords.Store = testStore{os.Getenv(storeEnv)}
}

// testStore is a password store in a folder. None at all is a computer without
// one, and a "locked" file in it makes it fail.
type testStore struct{ dir string }

func (s testStore) locked() error {
	if _, err := os.Stat(filepath.Join(s.dir, "locked")); err == nil {
		return errors.New("it is locked")
	}
	return nil
}

func (s testStore) Exists() (bool, error) { return s.dir != "", nil }

func (s testStore) Set(name, secret string) error {
	if err := s.locked(); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(s.dir, name), []byte(secret), 0600)
}

func (s testStore) Get(name string) (string, error) {
	if err := s.locked(); err != nil {
		return "", err
	}
	b, err := os.ReadFile(filepath.Join(s.dir, name))
	if os.IsNotExist(err) {
		return "", passwords.ErrMissing
	}
	return string(b), err
}

func (s testStore) Delete(name string) error {
	if err := s.locked(); err != nil {
		return err
	}
	err := os.Remove(filepath.Join(s.dir, name))
	if os.IsNotExist(err) {
		return passwords.ErrMissing
	}
	return err
}
