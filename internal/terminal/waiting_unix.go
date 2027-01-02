//go:build unix

package terminal

import (
	"errors"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

// inputWithin reports whether there is something to read before the time is up. It
// reads nothing, so what is typed next is still there for the next question. An
// error counts as something to read, for the read to report.
func inputWithin(in *os.File, wait time.Duration) bool {
	fd := int(in.Fd())
	deadline := time.Now().Add(wait)
	for {
		var set unix.FdSet
		set.Set(fd)
		// select, because poll doesn't work on every macOS terminal
		left := unix.NsecToTimeval(max(time.Until(deadline), 0).Nanoseconds())
		n, err := unix.Select(fd+1, &set, nil, nil, &left)
		if !errors.Is(err, unix.EINTR) {
			return err != nil || n > 0
		}
	}
}

// lineWithin reports whether there is a line to read before the time is up: a
// terminal hands over nothing before Enter.
func lineWithin(in *os.File, wait time.Duration) bool { return inputWithin(in, wait) }
