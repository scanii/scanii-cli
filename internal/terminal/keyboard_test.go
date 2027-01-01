package terminal

import (
	"errors"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// screen is an output that says when a text shows up in what was written since the
// last time.
type screen struct {
	sync.Mutex
	text strings.Builder
	seen int
}

func (s *screen) Write(p []byte) (int, error) {
	s.Lock()
	defer s.Unlock()
	return s.text.Write(p)
}

func (s *screen) waitFor(t *testing.T, text string) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		s.Lock()
		i := strings.Index(s.text.String()[s.seen:], text)
		if i >= 0 {
			s.seen += i + len(text)
		}
		s.Unlock()
		if i >= 0 {
			return
		}
	}
	t.Fatalf("%q did not show up", text)
}

// testKeyboard runs the list on a real terminal. press presses keys, and lets go of
// them where the terminal says so.
func testKeyboard(t *testing.T, in *os.File, press func(keys string)) {
	out := &screen{}
	oldStdin, oldStdout := stdin, stdout
	stdin, stdout = in, out
	t.Cleanup(func() {
		stdin, stdout = oldStdin, oldStdout
		ttyOnce = sync.Once{}
		ttyResult = false
	})

	type result struct {
		index int
		err   error
	}
	ask := func() chan result {
		done := make(chan result, 1)
		go func() {
			index, err := Choose("Which?", colors)
			done <- result{index, err}
		}()
		out.waitFor(t, chooseHint)
		return done
	}
	answer := func(done chan result) result {
		t.Helper()
		select {
		case r := <-done:
			return r
		case <-time.After(10 * time.Second):
			t.Fatal("the list is still waiting for a key")
			return result{}
		}
	}

	// an Esc on its own works without another key, more than once in a row
	for range 2 {
		done := ask()
		press("\x1b")
		if r := answer(done); !errors.Is(r.err, errCanceled) {
			t.Fatalf("Esc: got %d, %v", r.index, r.err)
		}
	}
	// and the next question gets all that is typed after it
	done := ask()
	press("\x1b[B")
	out.waitFor(t, chooseHint)
	press("\r")
	if r := answer(done); r.err != nil || r.index != 1 {
		t.Fatalf("down and Enter: got %d, %v, want 1", r.index, r.err)
	}

	// an arrow key in pieces moves, unless a busy computer holds up the second piece
	// for longer than sc waits, which can't happen every time
	moved := false
	for try := 0; try < 20 && !moved; try++ {
		done := ask()
		press("\x1b")
		time.Sleep(20 * time.Millisecond)
		press("[B")
		select {
		case <-done:
			continue
		case <-time.After(2 * escWait):
		}
		out.waitFor(t, chooseHint)
		press("\r")
		r := answer(done)
		if r.err != nil || r.index != 1 {
			t.Fatalf("an arrow in pieces and Enter: got %d, %v, want 1", r.index, r.err)
		}
		moved = true
	}
	if !moved {
		t.Error("an arrow key in pieces always counts as Esc")
	}

	restore, err := makeRaw(in)
	if err != nil {
		t.Fatal(err)
	}
	defer restore()
	if err := discardInput(in); err != nil {
		t.Fatal(err)
	}
	if inputWithin(in, 20*time.Millisecond) {
		t.Error("something to read before a key was pressed")
	}
	// the rest of an arrow key that comes later is waited for, and left to read
	late := make(chan struct{})
	go func() {
		defer close(late)
		time.Sleep(50 * time.Millisecond)
		press("[B")
	}()
	if !inputWithin(in, 10*time.Second) {
		t.Error("missed the rest of the key")
	}
	<-late
	rest := make([]byte, 2)
	if _, err := io.ReadFull(in, rest); err != nil || string(rest) != "[B" {
		t.Errorf("read %q, %v", rest, err)
	}
}
