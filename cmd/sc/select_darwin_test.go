package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// macTerminal is a pseudo terminal with a program that has it as its own, as in a
// window of a terminal app.
type macTerminal struct {
	keyboard *os.File
	sync.Mutex
	out  bytes.Buffer
	seen int
}

func openTerminal(t *testing.T, cmd *exec.Cmd) *macTerminal {
	t.Helper()
	ptmx, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ptmx.Close() })
	fd := int(ptmx.Fd())
	for _, request := range []uint{unix.TIOCPTYGRANT, unix.TIOCPTYUNLK} {
		if err := unix.IoctlSetPointerInt(fd, request, 0); err != nil {
			t.Fatal(err)
		}
	}
	var name [128]byte
	if _, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), uintptr(unix.TIOCPTYGNAME), uintptr(unsafe.Pointer(&name[0]))); errno != 0 {
		t.Fatal(errno)
	}
	tty, err := os.OpenFile(unix.ByteSliceToString(name[:]), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer tty.Close()
	if err := unix.IoctlSetWinsize(int(tty.Fd()), unix.TIOCSWINSZ, &unix.Winsize{Row: 40, Col: 100}); err != nil {
		t.Fatal(err)
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = tty, tty, tty
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	cmd.Env = append(cmd.Env, "TERM=xterm-256color", "NO_COLOR=")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	m := &macTerminal{keyboard: ptmx}
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := ptmx.Read(buf)
			m.Lock()
			m.out.Write(buf[:n])
			m.Unlock()
			if err != nil {
				return
			}
		}
	}()
	return m
}

// waitFor reports whether the text shows up in time, after what it found before.
func (m *macTerminal) waitFor(text string, wait time.Duration) bool {
	for deadline := time.Now().Add(wait); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		m.Lock()
		i := strings.Index(m.out.String()[m.seen:], text)
		if i >= 0 {
			m.seen += i + len(text)
		}
		m.Unlock()
		if i >= 0 {
			return true
		}
	}
	return false
}

func (m *macTerminal) press(t *testing.T, keys string) {
	t.Helper()
	if _, err := m.keyboard.WriteString(keys); err != nil {
		t.Fatal(err)
	}
}

func TestEscOnAMac(t *testing.T) {
	// the program as people build it, without the race detector
	sc := filepath.Join(t.TempDir(), "sc")
	if out, err := exec.CommandContext(t.Context(), "go", "build", "-o", sc, ".").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	for name, args := range map[string][]string{
		"on its own":  {sc, "profile", "select"},
		"from zsh":    {"/bin/zsh", "-f", "-i"},
		"from bash":   {"/bin/bash", "--norc", "-i"},
		"from script": {"/usr/bin/script", "-q", "/dev/null", sc, "profile", "select"},
	} {
		t.Run(name, func(t *testing.T) {
			c := newCLI(t)
			c.createProfile(t, "", "localhost:1", "key:secret")
			c.createProfile(t, "other", "localhost:2", "key:secret")
			cmd := exec.CommandContext(t.Context(), args[0], args[1:]...)
			cmd.Dir, cmd.Env = c.home, append(os.Environ(), "HOME="+c.home)
			m := openTerminal(t, cmd)
			if strings.HasPrefix(name, "from zsh") || strings.HasPrefix(name, "from bash") {
				time.Sleep(time.Second)
				m.press(t, sc+" profile select\r")
			}
			if !m.waitFor("Esc to cancel", 20*time.Second) {
				t.Fatalf("no list: %q", m.out.String())
			}
			time.Sleep(200 * time.Millisecond)
			m.press(t, "\x1b")
			if m.waitFor("nothing was picked. Your default profile is still default.", 5*time.Second) {
				return
			}
			t.Error("the list is still open after Esc")
			m.press(t, "\x1b[B")
			t.Errorf("closed by the next key: %v", m.waitFor("nothing was picked", 5*time.Second))
		})
	}
}
