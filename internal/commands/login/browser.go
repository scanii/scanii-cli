package login

import (
	"os"
	"os/exec"
	"runtime"
)

// browser is the command that opens a link on this computer, or nil when there is
// nobody here to see it.
func browser() []string {
	if b := os.Getenv("BROWSER"); b != "" {
		return []string{b}
	}
	// it would open, if at all, in front of the other computer
	if os.Getenv("SSH_CONNECTION") != "" || os.Getenv("SSH_TTY") != "" {
		return nil
	}
	switch runtime.GOOS {
	case "darwin":
		return []string{"open"}
	case "windows":
		return []string{"rundll32", "url.dll,FileProtocolHandler"}
	}
	if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return nil
	}
	if _, err := exec.LookPath("xdg-open"); err != nil {
		return nil
	}
	return []string{"xdg-open"}
}

// open starts the browser. When that fails, the link is on the screen.
func open(command []string, link string) {
	cmd := exec.Command(command[0], append(command[1:], link)...) // #nosec G204 -- the person's own browser, with a link sc made
	if cmd.Start() == nil {
		go func() { _ = cmd.Wait() }()
	}
}
