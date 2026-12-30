//go:build linux

package terminal

import (
	"os"

	"golang.org/x/sys/unix"
)

func discardInput(in *os.File) error {
	return unix.IoctlSetInt(int(in.Fd()), unix.TCFLSH, unix.TCIFLUSH)
}
