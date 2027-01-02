package terminal

import (
	"context"
	"os"
	"time"
)

// DiscardTyped drops what was typed before now, so that it can't answer what is
// asked next. Call it only when CanAsk.
func DiscardTyped() {
	if in, ok := stdin.(*os.File); ok {
		_ = discardInput(in)
	}
}

// WaitForEnter reports whether the person pressed Enter before ctx ended. It
// leaves the terminal as it is, so Ctrl+C still works, and reads nothing until a
// line is there, so it stops as soon as ctx ends. Call it only when CanAsk, after
// DiscardTyped.
func WaitForEnter(ctx context.Context) bool {
	in, ok := stdin.(*os.File)
	if !ok {
		return false
	}
	line := make([]byte, 256)
	for ctx.Err() == nil {
		if lineWithin(in, 100*time.Millisecond) {
			n, err := in.Read(line)
			return err == nil && n > 0
		}
	}
	return false
}
