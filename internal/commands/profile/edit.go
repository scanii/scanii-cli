package profile

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/uvasoftware/scanii-cli/internal/terminal"
)

// lockWait is more than tidying up after another run can take. Someone who signs
// in or out can take longer, and then the other sc has to wait for them.
const lockWait = 10 * time.Second

// Editor changes a profile while no other sc can.
type Editor struct {
	*Profile
	name string
	lock *os.File
}

// Edit opens a profile to change it, an empty one when there is none.
func Edit(name string) (*Editor, error) { return edit(name, lockWait) }

func edit(name string, wait time.Duration) (*Editor, error) {
	lock, err := lockProfile(name, wait)
	if err != nil {
		return nil, err
	}
	p, err := read(name)
	if errors.Is(err, fs.ErrNotExist) {
		p, err = &Profile{}, nil
	}
	if err != nil {
		_ = lock.Close()
		return nil, terminal.NewMessage("sc can't read this profile: ", err, ".").
			Line(0, "To start over, delete it: ", terminal.Command(deleteHint(name)))
	}
	return &Editor{Profile: p, name: name, lock: lock}, nil
}

func lockProfile(name string, wait time.Duration) (*os.File, error) {
	path, err := ConfigPath(name)
	if err != nil {
		return nil, err
	}
	return lockFile(filepath.Join(filepath.Dir(path), "."+name+".lock"), wait, "this profile")
}

// lockFile keeps other runs of sc from changing what the lock is for, until the
// file it returns is closed.
func lockFile(path string, wait time.Duration, what string) (*os.File, error) {
	if err := EnsureConfigDir(); err != nil {
		return nil, err
	}
	// never deleted: another sc could be holding it
	lock, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600) // #nosec G304 -- next to the profiles
	if err != nil {
		return nil, err
	}
	for deadline := time.Now().Add(wait); ; time.Sleep(50 * time.Millisecond) {
		if err := tryLock(lock); err == nil {
			return lock, nil
		}
		if !time.Now().Before(deadline) {
			_ = lock.Close()
			return nil, terminal.NewMessage("another sc is changing ", what, ". Let it finish, then try again.")
		}
	}
}

// Close lets other runs of sc change the profile again.
func (e *Editor) Close() { _ = e.lock.Close() }

// change makes a change and saves it. When it can't be saved, it isn't made: what
// happens next must go by what is in the file.
func (e *Editor) change(what func()) error {
	before := *e.Profile
	before.Leftover = slices.Clone(e.Leftover)
	what()
	err := e.write()
	if err != nil {
		*e.Profile = before
	}
	return err
}

// write saves the profile, or removes it when there is nothing left in it.
func (e *Editor) write() error {
	path, err := ConfigPath(e.name)
	if err != nil {
		return err
	}
	if len(e.Leftover) == 0 {
		e.TidiedAt = time.Time{}
		if e.unused() {
			if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			return nil
		}
	}
	js, err := json.MarshalIndent(e.Profile, "", "  ")
	if err != nil {
		return err
	}
	if err := replaceFile(followLink(path), js); err != nil {
		return err
	}
	slog.Debug("config saved", "path", path, "profile", e.name)
	return nil
}

// followLink is the file to replace when path may be a link: a rename would
// replace the link instead of what it points to.
func followLink(path string) string {
	if target, err := filepath.EvalSymlinks(path); err == nil {
		return target
	}
	return path
}

// replaceFile writes a private file that is there whole or not at all.
func replaceFile(path string, content []byte) error {
	// CreateTemp makes it 0600
	f, err := os.CreateTemp(filepath.Dir(path), ".profile-*.tmp")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }() // fails once it was renamed
	_, err = f.Write(content)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return whenFree(func() error { return os.Rename(f.Name(), path) })
}

// removeFile deletes a file that another sc can be reading.
func removeFile(path string) error {
	return whenFree(func() error { return os.Remove(path) })
}

// whenFree changes a file. Windows refuses that while another program has the file
// open, which is brief.
func whenFree(change func() error) error {
	for try := 1; ; try++ {
		err := change()
		if err == nil || !isBusy(err) || try == 20 {
			return err
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// unused is a profile with neither a key nor a sign-in, which only exists to note
// what is left of old ones.
func (c *Profile) unused() bool {
	return c.Credentials == "" && c.Endpoint == "" && c.SignIn == nil
}

// unreadable is a profile whose file can't be read.
type unreadable struct {
	name   string
	reason error
}

func (u unreadable) String() string {
	return terminal.Clean(fmt.Sprintf("can't read the %s profile: %s", u.name, u.reason))
}

// readAll reads the profiles, in the order of the list.
func readAll() (saved []named, failed []unreadable, err error) {
	files, err := names()
	if err != nil {
		return nil, nil, err
	}
	for _, name := range files {
		p, err := read(name)
		switch {
		case err != nil:
			failed = append(failed, unreadable{name, err})
		case p.unused() && len(p.Leftover) > 0:
		default:
			saved = append(saved, named{name, p})
		}
	}
	// without one in use, the list is by name
	first, _ := InUse()
	slices.SortFunc(saved, func(a, b named) int { return compareNames(first, a, b) })
	return saved, failed, nil
}

// names are the profiles that have a file.
func names() ([]string, error) {
	dir, err := ConfigDir()
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	var found []string
	for _, entry := range entries {
		if name, ok := strings.CutSuffix(entry.Name(), ".json"); ok && !entry.IsDir() {
			found = append(found, name)
		}
	}
	return found, nil
}
