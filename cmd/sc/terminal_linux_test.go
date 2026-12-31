package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// screen runs sc on a pseudo terminal and returns everything it wrote. For each
// prompt it waits for the first text and then types the second.
func (c *runner) screen(t *testing.T, env []string, prompts [][2]string, args ...string) (string, int) {
	t.Helper()
	s := c.session(t, env, prompts, args...)
	return s.out, s.code
}

type session struct {
	out  string
	code int
	// before and after are the settings of the terminal around the run
	before, after unix.Termios
}

// session answers each prompt, by its text, with keys or with the signal of that
// name.
func (c *runner) session(t *testing.T, env []string, prompts [][2]string, args ...string) session {
	t.Helper()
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
	if err := unix.IoctlSetWinsize(fd, unix.TIOCSWINSZ, &unix.Winsize{Row: 40, Col: 100}); err != nil {
		t.Fatal(err)
	}
	tty, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}

	before, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err != nil {
		t.Fatal(err)
	}

	cmd := exec.CommandContext(t.Context(), os.Args[0], args...)
	cmd.Dir = c.home
	cmd.Stdin, cmd.Stdout, cmd.Stderr = tty, tty, tty
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	cmd.Env = append(os.Environ(), runMainEnv+"=1", "HOME="+c.home, "GOPS_CONFIG_DIR="+filepath.Join(c.home, "gops"),
		"GORACE=atexit_sleep_ms=0", "TERM=xterm-256color", "COLORTERM=", "NO_COLOR=", "WT_SESSION=")
	cmd.Env = append(cmd.Env, env...)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	_ = tty.Close()
	timer := time.AfterFunc(30*time.Second, func() { _ = cmd.Process.Kill() })
	defer timer.Stop()

	var out bytes.Buffer
	seen := 0
	buf := make([]byte, 4096)
	for {
		n, err := ptmx.Read(buf)
		out.Write(buf[:n])
		if len(prompts) > 0 {
			if i := strings.Index(out.String()[seen:], prompts[0][0]); i >= 0 {
				seen += i + len(prompts[0][0])
				if sig := unix.SignalNum(prompts[0][1]); sig != 0 {
					_ = cmd.Process.Signal(sig)
				} else if _, err := io.WriteString(ptmx, prompts[0][1]); err != nil {
					t.Fatal(err)
				}
				prompts = prompts[1:]
			}
		}
		// EIO is how Linux says that the other side is gone
		if err != nil {
			if !errors.Is(err, syscall.EIO) && !errors.Is(err, io.EOF) {
				t.Fatal(err)
			}
			break
		}
	}
	_ = cmd.Wait()
	after, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err != nil {
		t.Fatal(err)
	}
	return session{strings.ReplaceAll(out.String(), "\r\n", "\n"), cmd.ProcessState.ExitCode(), *before, *after}
}

func TestColorsOnATerminal(t *testing.T) {
	c, endpoint := samples(t)
	args := []string{"files", "process", "uploads/quarantine/sample.txt"}

	for _, tc := range []struct {
		name, env, sc, findings string
	}{
		{"24-bit color", "COLORTERM=truecolor", "\x1b[48;2;255;216;3m\x1b[38;2;39;35;67m\x1b[1m sc \x1b[0m", "\x1b[48;2;231;0;11m\x1b[38;2;255;255;255m\x1b[1m FINDINGS \x1b[0m"},
		{"256 colors", "COLORTERM=", "\x1b[48;5;220m\x1b[38;5;236m\x1b[1m sc \x1b[0m", "\x1b[48;5;160m\x1b[38;5;231m\x1b[1m FINDINGS \x1b[0m"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, code := c.screen(t, []string{tc.env}, nil, args...)
			if code != 0 {
				t.Errorf("exit code %d", code)
			}
			// the progress bar and the spinner clear themselves with this
			if i := strings.LastIndex(out, "\r\x1b[2K"); i >= 0 {
				header, _, _ := strings.Cut(out, "\n")
				out = header + "\n\n" + strings.TrimLeft(out[i+len("\r\x1b[2K"):], "\n")
			}
			same(t, steady(out, endpoint), tc.sc+` `+"\x1b[2m"+`ENDPOINT, API key key`+"\x1b[0m"+`

`+tc.findings+" \x1b[1muploads/quarantine/sample.txt\x1b[0m"+`
  content.malicious.local-test-file

  ID       RESULT_ID
  Type     text/plain
  Size     36 B
  SHA-1    7da9d3b0c68b1d0543acb65af4220a4745607557

1 file scanned in TIME
`)
		})
	}

	for _, env := range []string{"NO_COLOR=1", "TERM=dumb"} {
		t.Run(env, func(t *testing.T) {
			out, _ := c.screen(t, []string{"COLORTERM=truecolor", env}, nil, args...)
			if strings.Contains(out, "\x1b") {
				t.Errorf("escape sequences in %q", out)
			}
			contains(t, out, "FINDINGS  uploads/quarantine/sample.txt")
			out, _ = c.screen(t, []string{"COLORTERM=truecolor", env}, nil, "files", "process")
			if out != "Error: which file or folder? For example: sc files process invoice.pdf\n" {
				t.Errorf("got %q", out)
			}
			// long errors still break between words, never inside a command
			out, _ = c.screen(t, []string{env}, nil, "-p", "a-profile-that-is-not-there", "ping")
			for _, line := range strings.Split(out, "\n") {
				if len(line) > 80 {
					t.Errorf("line of %d characters in %q", len(line), out)
				}
			}
		})
	}
}

func TestErrorOnATerminal(t *testing.T) {
	c := newCLI(t)
	out, code := c.screen(t, nil, nil, "ping")
	if code != 1 {
		t.Errorf("exit code %d, want 1", code)
	}
	same(t, out, "\x1b[31mError:\x1b[0m sc isn't set up yet. To add your API key, run \x1b[1msc profile create\x1b[0m.\n")
}

// localhost:4000 is the only choice on the list that is not the real API.
func TestSetupOnATerminal(t *testing.T) {
	l, err := net.Listen("tcp", "localhost:4000")
	if err != nil {
		t.Skipf("port 4000 is taken: %s", err)
	}
	srv := &http.Server{ReadHeaderTimeout: time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, secret, _ := r.BasicAuth(); secret != "topsecret" {
			w.WriteHeader(http.StatusUnauthorized)
		}
	})}
	go func() { _ = srv.Serve(l) }()
	defer srv.Close()

	c := newCLI(t)
	// one row up from the first is the last
	answers := func(credentials string) [][2]string {
		return [][2]string{{"> ", credentials + "\r"}, {"Enter to pick", "\x1b[A"}, {"Enter to pick", "\r"}}
	}

	out, code := c.screen(t, nil, answers("mykey:wrongsecret"), "profile", "create")
	if code != 1 {
		t.Errorf("exit code %d, want 1", code)
	}
	contains(t, out, "Scanii didn't accept this API key, so it wasn't saved.")
	contains(t, out, "> mykey:"+strings.Repeat("•", len("wrongsecret"))+"\n")
	lacks(t, out, "saved as", "wrongsecret")
	if r := c.run(t, "profile", "list", "default"); r.code == 0 {
		t.Errorf("a refused key was saved: %+v", r)
	}

	// Ctrl+C at the prompt for the key has to leave the terminal showing what is typed
	out, code = c.screen(t, nil, [][2]string{{"> ", "my\x03"}}, "profile", "create")
	if code != 1 {
		t.Errorf("exit code %d, want 1", code)
	}
	contains(t, out, "nothing was saved")

	out, code = c.screen(t, nil, answers("mykey:topsecret"), "profile", "create", "staging")
	if code != 0 {
		t.Errorf("exit code %d, want 0", code)
	}
	contains(t, out, "(the secret stays hidden)", "> mykey:"+strings.Repeat("•", len("topsecret"))+"\n", "✔\x1b[0m Connected to localhost:4000 in ",
		"Saved as the staging profile", "sc -p staging files process invoice.pdf")
	lacks(t, out, "topsecret")
	contains(t, out, "\x1b[48;5;220m\x1b[38;5;236m\x1b[1m > us1    Virginia, United States \x1b[0m",
		"\x1b[48;5;220m\x1b[38;5;236m\x1b[1m > local  This computer, for sc server \x1b[0m")
	// what stays on the screen is what follows the last time the list was erased
	_, after, _ := strings.Cut(out[strings.LastIndex(out, "\x1b[J"):], "\x1b[J")
	contains(t, after, "Which region should process your files? \x1b[1mlocal, this computer\x1b[0m\n\n")
	lacks(t, after, "Dublin", "arrows")
	c.run(t, "profile", "list", "staging").mustSucceed(t)

	// NO_COLOR takes the color away, not the list
	out, code = c.screen(t, []string{"NO_COLOR=1"}, answers("mykey:topsecret"), "profile", "create", "plain")
	if code != 0 {
		t.Errorf("exit code %d, want 0", code)
	}
	contains(t, out, " > local  This computer, for sc server \n")
	if regexp.MustCompile(`\x1b\[[\d;]*m`).MatchString(out) {
		t.Errorf("colors in %q", out)
	}
}

func TestSetupCanceledInTheList(t *testing.T) {
	c := newCLI(t)
	for _, key := range []string{"\x03", "\x1b"} {
		out, code := c.screen(t, nil, [][2]string{{"> ", "mykey:topsecret\r"}, {"Enter to pick", key}}, "profile", "create")
		if code != 1 {
			t.Errorf("%q: exit code %d, want 1", key, code)
		}
		contains(t, out, "setup didn't finish, so nothing was saved")
		c.run(t, "profile", "list", "default").mustFail(t)
	}

	// a terminal that can't move its cursor can't show the list
	out, code := c.screen(t, []string{"TERM=dumb"}, nil, "profile", "create")
	if code != 1 {
		t.Errorf("exit code %d, want 1", code)
	}
	contains(t, out, "--endpoint api-us1.scanii.com --credentials KEY:SECRET")
}

func TestPastedSecondLineDoesNotPickARegion(t *testing.T) {
	c := newCLI(t)
	s := c.session(t, nil, [][2]string{
		{"> ", "mykey:topsecret\r\n"},
		{"Enter to pick", "SIGTERM"},
	}, "profile", "create")
	if s.code != 1 {
		t.Errorf("exit code %d, want 1", s.code)
	}
	if strings.Contains(s.out, "Which region should process your files? us1, Virginia, United States") {
		t.Errorf("the pasted second line selected the first region:\n%s", s.out)
	}
	if !strings.Contains(s.out, "Which region should process your files?") {
		t.Errorf("the region list was not shown:\n%s", s.out)
	}
}

// Whatever way setup ends, the terminal has to show what is typed afterwards.
func TestSetupRestoresTheTerminal(t *testing.T) {
	c := newCLI(t)
	for _, prompts := range [][][2]string{
		{{"> ", "my\x03"}},
		{{"> ", "mykey:topsecret\r"}, {"Enter to pick", "\x03"}},
		{{"> ", "mykey:topsecret\r"}, {"Enter to pick", "\x04"}},
		{{"> ", "mykey:topsecret\r"}, {"Enter to pick", "\x1b"}},
		{{"> ", "SIGTERM"}},
		{{"> ", "SIGHUP"}},
		{{"> ", "mykey:topsecret\r"}, {"Enter to pick", "SIGTERM"}},
		{{"> ", "mykey:topsecret\r"}, {"Enter to pick", "SIGINT"}},
		{{"> ", "mykey:topsecret\r"}, {"Enter to pick", "SIGQUIT"}},
	} {
		if s := c.session(t, nil, prompts, "profile", "create"); s.before != s.after {
			t.Errorf("after %q the terminal is left as %+v, was %+v", prompts, s.after, s.before)
		} else if want := map[string]int{"SIGHUP": 129}[prompts[len(prompts)-1][1]]; s.code != max(want, 1) {
			t.Errorf("after %q the exit code is %d", prompts, s.code)
		}
	}
}
