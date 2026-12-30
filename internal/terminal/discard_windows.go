//go:build windows

package terminal

import (
	"os"

	"golang.org/x/sys/windows"
)

func discardInput(in *os.File) error {
	return windows.FlushConsoleInputBuffer(windows.Handle(in.Fd()))
}
