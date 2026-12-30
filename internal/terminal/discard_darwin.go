//go:build darwin

package terminal

import (
	"os"

	"golang.org/x/sys/unix"
)

func discardInput(in *os.File) error {
	return unix.IoctlSetPointerInt(int(in.Fd()), unix.TIOCFLUSH, unix.TCIFLUSH)
}
