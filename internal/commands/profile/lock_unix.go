//go:build !windows

package profile

import (
	"os"

	"golang.org/x/sys/unix"
)

// tryLock takes the lock of f, which the system releases when sc ends.
func tryLock(f *os.File) error { return unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB) }

// isBusy is only ever true on Windows.
func isBusy(error) bool { return false }
