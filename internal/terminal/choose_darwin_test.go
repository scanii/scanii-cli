//go:build darwin

package terminal

import (
	"os"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// openPTY returns the side of the keyboard and screen, and the side of sc.
func openPTY(t *testing.T) (master, slave *os.File) {
	t.Helper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = master.Close() })

	fd := int(master.Fd())
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCPTYGRANT, 0); err != nil {
		t.Fatal(err)
	}
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCPTYUNLK, 0); err != nil {
		t.Fatal(err)
	}

	var name [128]byte
	_, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), uintptr(unix.TIOCPTYGNAME), uintptr(unsafe.Pointer(&name[0])))
	if errno != 0 {
		t.Fatal(errno)
	}
	slaveName := strings.TrimRight(string(name[:]), "\x00")
	slave, err = os.OpenFile(slaveName, os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = slave.Close() })
	if err := unix.IoctlSetWinsize(int(slave.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Row: 24, Col: 80}); err != nil {
		t.Fatal(err)
	}
	return master, slave
}

func TestChooseFlushesAndSelectsOnPTY(t *testing.T) {
	master, slave := openPTY(t)
	if err := discardInput(slave); err != nil {
		t.Fatalf("discardInput on PTY: %v", err)
	}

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
			n, err := master.Read(buf)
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
	case got := <-selected:
		t.Fatalf("chooser exited before showing its menu: %v", got.err)
	case <-time.After(3 * time.Second):
		t.Fatal("chooser did not show its menu")
	}

	if _, err := master.Write([]byte("\x1b[B\r")); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-selected:
		if got.err != nil || got.index != 1 {
			t.Fatalf("selected %d, %v; want choice 1", got.index, got.err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("chooser did not accept the selection")
	}
}
