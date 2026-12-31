//go:build windows

package terminal

import (
	"os"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// enhancedKey marks the arrows that aren't on the number pad.
const enhancedKey = 0x100

func TestKeyboard(t *testing.T) {
	kernel32 := windows.NewLazySystemDLL("kernel32.dll")
	in, err := os.OpenFile("CONIN$", os.O_RDWR, 0)
	if err != nil {
		// a test without a console makes its own
		if ok, _, err := kernel32.NewProc("AllocConsole").Call(); ok == 0 {
			t.Fatal(err)
		}
		if in, err = os.OpenFile("CONIN$", os.O_RDWR, 0); err != nil {
			t.Fatal(err)
		}
	}
	defer in.Close()

	writeInput := kernel32.NewProc("WriteConsoleInputW")
	testKeyboard(t, in, func(keys string) {
		var records []inputRecord
		press := func(r inputRecord) {
			r.eventType, r.keyDown, r.repeatCount = keyEvent, 1, 1
			// letting go of the key is an event as well
			up := r
			up.keyDown = 0
			records = append(records, r, up)
		}
		switch keys {
		case "\x1b":
			press(inputRecord{keyCode: windows.VK_ESCAPE, char: 0x1b})
		case "\x1b[B": // the arrow itself, which the console turns into these characters
			press(inputRecord{keyCode: windows.VK_DOWN, controlKeys: enhancedKey})
		default:
			for _, c := range keys {
				press(inputRecord{char: uint16(c)})
			}
		}
		var n uint32
		ok, _, err := writeInput.Call(in.Fd(), uintptr(unsafe.Pointer(&records[0])), uintptr(len(records)), uintptr(unsafe.Pointer(&n)))
		if ok == 0 || int(n) != len(records) {
			t.Errorf("wrote %d of %d events: %v", n, len(records), err)
		}
	})
}
