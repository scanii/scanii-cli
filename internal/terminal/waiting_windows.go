//go:build windows

package terminal

import (
	"os"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var peekConsoleInput = windows.NewLazySystemDLL("kernel32.dll").NewProc("PeekConsoleInputW")

const keyEvent = 1

// inputRecord is the INPUT_RECORD of the console, with the fields of a key.
type inputRecord struct {
	eventType   uint16
	_           uint16
	keyDown     int32
	repeatCount uint16
	keyCode     uint16
	scanCode    uint16
	char        uint16
	controlKeys uint32
}

// inputWithin reports whether there is a character to read before the time is up.
// It reads nothing, so what is typed next is still there for the next question. An
// error counts as a character, for the read to report.
//
// The console also signals that a key was let go, or that the window got the focus.
// Reading would then wait for the next key, so only characters count.
func inputWithin(in *os.File, wait time.Duration) bool {
	return keyWithin(in, wait, func(char uint16) bool { return char != 0 })
}

// lineWithin reports whether there is a line to read before the time is up: the
// console signals every key, and reading before Enter would wait for it.
func lineWithin(in *os.File, wait time.Duration) bool {
	return keyWithin(in, wait, func(char uint16) bool { return char == '\r' })
}

func keyWithin(in *os.File, wait time.Duration, wanted func(uint16) bool) bool {
	deadline := time.Now().Add(wait)
	for {
		var records [128]inputRecord
		var n uint32
		ok, _, _ := peekConsoleInput.Call(in.Fd(), uintptr(unsafe.Pointer(&records[0])), uintptr(len(records)), uintptr(unsafe.Pointer(&n)))
		if ok == 0 {
			return true
		}
		for _, r := range records[:n] {
			if r.eventType == keyEvent && r.keyDown != 0 && wanted(r.char) {
				return true
			}
		}
		if !time.Now().Before(deadline) {
			return false
		}
		time.Sleep(5 * time.Millisecond)
	}
}
