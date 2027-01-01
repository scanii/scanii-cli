// Package passwords keeps secrets in the password store of the computer: Keychain
// on a Mac, Credential Manager on Windows and the Secret Service on Linux.
package passwords

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/uvasoftware/scanii-cli/internal/terminal"
	"github.com/zalando/go-keyring"
)

const service = "scanii-cli"

const (
	// noticeAfter is how long a store can take before sc says what it waits for.
	noticeAfter = time.Second
	// askingLimit leaves a person the time to unlock the store.
	askingLimit = time.Minute
	scriptLimit = 5 * time.Second
)

// ErrMissing is a store that works and doesn't have the entry.
var ErrMissing = errors.New("it isn't there")

// Backend is a password store.
type Backend interface {
	// Exists reports whether the computer has a store at all. A store that is
	// locked or broken exists.
	Exists() (bool, error)
	Set(name, secret string) error
	Get(name string) (string, error)
	Delete(name string) error
}

// Store is the one in use, which tests replace.
var Store Backend = system{}

type system struct{}

func (system) Exists() (bool, error)         { return exists() }
func (system) Set(name, secret string) error { return keyring.Set(service, name, secret) }
func (system) Delete(name string) error      { return keyring.Delete(service, name) }
func (system) Get(name string) (string, error) {
	return keyring.Get(service, name)
}

// Exists reports whether the computer has a password store.
func Exists(ctx context.Context) (bool, error) {
	return limited(ctx, Store.Exists)
}

// Set saves a secret under a name.
func Set(ctx context.Context, name, secret string) error {
	store := Store
	_, err := limited(ctx, func() (struct{}, error) { return struct{}{}, store.Set(name, secret) })
	return err
}

// Get reads a secret, or returns ErrMissing.
func Get(ctx context.Context, name string) (string, error) {
	store := Store
	return limited(ctx, func() (string, error) { return store.Get(name) })
}

// Delete removes a secret. One that isn't there is fine.
func Delete(ctx context.Context, name string) error {
	store := Store
	_, err := limited(ctx, func() (struct{}, error) { return struct{}{}, store.Delete(name) })
	if errors.Is(err, ErrMissing) {
		return nil
	}
	return err
}

// limited waits for a call that has no time limit of its own: a locked store can
// wait for a password that nobody is there to type. The call is left behind when
// the time is up, and ends with sc.
func limited[T any](ctx context.Context, call func() (T, error)) (T, error) {
	limit := scriptLimit
	if terminal.CanAsk() {
		limit = askingLimit
	}
	type answer struct {
		value T
		err   error
	}
	answers := make(chan answer, 1)
	go func() {
		value, err := call()
		answers <- answer{value, err}
	}()

	notice, timeout := time.NewTimer(noticeAfter), time.NewTimer(limit)
	defer notice.Stop()
	defer timeout.Stop()
	for {
		select {
		case a := <-answers:
			if errors.Is(a.err, keyring.ErrNotFound) {
				a.err = ErrMissing
			}
			return a.value, a.err
		case <-notice.C:
			if limit == askingLimit {
				terminal.Note("Waiting for this computer's password store. If it's locked, unlock it.")
			}
		case <-timeout.C:
			var none T
			return none, fmt.Errorf("it didn't answer in %s", terminal.Plural(uint64(limit/time.Second), "second"))
		case <-ctx.Done():
			var none T
			return none, errors.New("it didn't answer in time")
		}
	}
}
