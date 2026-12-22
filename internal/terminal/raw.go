package terminal

import (
	"io"
	"os"
	"sync"

	"golang.org/x/term"
)

// raw is how to undo raw mode, while the terminal is in it.
var raw struct {
	sync.Mutex
	restore func()
}

// makeRaw delivers each key as it is pressed, and Ctrl+C as one of them, so that
// it can't end sc before the terminal is back to normal. Call the function it
// returns when done.
func makeRaw(f *os.File) (restore func(), err error) {
	raw.Lock()
	defer raw.Unlock()
	state, err := term.MakeRaw(int(f.Fd()))
	if err != nil {
		return nil, err
	}
	raw.restore = func() { _ = term.Restore(int(f.Fd()), state) }
	return func() {
		raw.Lock()
		defer raw.Unlock()
		raw.restore()
		raw.restore = nil
	}, nil
}

// RestoreForExit puts the terminal back to normal when a signal ends sc in the
// middle of a question. No other question can start after it.
func RestoreForExit() {
	raw.Lock() // for good
	if raw.restore != nil {
		raw.restore()
		_, _ = io.WriteString(stdout, "\n")
	}
}
