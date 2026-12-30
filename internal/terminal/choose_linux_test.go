//go:build linux

package terminal

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestChooseIgnoresDelayedEnterOnPTY(t *testing.T) {
	ptmx, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Skipf("no pseudo terminals here: %s", err)
	}
	defer ptmx.Close()

	fd := int(ptmx.Fd())
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		t.Fatal(err)
	}
	n, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	if err != nil {
		t.Fatal(err)
	}
	if err := unix.IoctlSetWinsize(fd, unix.TIOCSWINSZ, &unix.Winsize{Row: 24, Col: 80}); err != nil {
		t.Fatal(err)
	}
	slave, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer slave.Close()

	oldStdin, oldStdout := stdin, stdout
	stdin, stdout = slave, slave
	defer func() {
		stdin, stdout = oldStdin, oldStdout
		ttyOnce = sync.Once{}
		ttyResult = false
	}()

	type result struct {
		index int
		err   error
	}
	selected := make(chan result, 1)
	go func() {
		index, err := Choose("Which?", colors)
		selected <- result{index, err}
	}()

	menuShown := make(chan error, 1)
	go func() {
		var output strings.Builder
		buf := make([]byte, 1024)
		for {
			n, err := ptmx.Read(buf)
			if n > 0 {
				output.Write(buf[:n])
				if strings.Contains(output.String(), "Enter to pick") {
					menuShown <- nil
					return
				}
			}
			if err != nil {
				menuShown <- err
				return
			}
		}
	}()

	select {
	case err := <-menuShown:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("chooser did not show its menu")
	}

	if _, err := ptmx.Write([]byte("\r")); err != nil {
		t.Fatal(err)
	}
	if _, err := ptmx.Write([]byte("\x1b[A\r")); err != nil {
		t.Fatal(err)
	}

	select {
	case got := <-selected:
		if got.err != nil || got.index != 2 {
			t.Fatalf("delayed Enter selected %d, %v; want the arrow-selected choice 2", got.index, got.err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("chooser did not accept the subsequent arrow selection")
	}
}
