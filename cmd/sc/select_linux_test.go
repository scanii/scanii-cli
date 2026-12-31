package main

import (
	"net/http"
	"os"
	"strings"
	"testing"
)

const (
	up   = "\x1b[A"
	down = "\x1b[B"
)

func TestSelectOnATerminal(t *testing.T) {
	c, used := newSelect(t)
	const hint = "Enter to pick"

	// it starts on the current one, so Enter keeps it
	out, code := c.screen(t, nil, [][2]string{{hint, "\r"}}, "profile", "select")
	if code != 0 {
		t.Errorf("exit code %d", code)
	}
	contains(t, out, "Which profile should be your default?", " > default  ", "API key prod", "is already your default profile.")

	out, code = c.screen(t, nil, [][2]string{{hint, down}, {hint, down}, {hint, "\r"}}, "profile", "select")
	if code != 0 {
		t.Errorf("exit code %d", code)
	}
	// what stays on the screen is what follows the last time the list was erased
	if _, after, _ := strings.Cut(out[strings.LastIndex(out, "\x1b[J"):], "\x1b[J"); after != "\x1b[32m✔\x1b[0m \x1b[1mstaging\x1b[0m is now your default profile\n" {
		t.Errorf("left %q on the screen", after)
	}
	used.uses(t, c, "staging", "ping").mustSucceed(t)

	var left []string
	for _, key := range []string{"\x03", "\x1b"} {
		s := c.session(t, nil, [][2]string{{hint, down}, {hint, key}}, "profile", "select")
		if s.code != 1 || s.before != s.after {
			t.Errorf("%q: exit code %d, terminal %+v, was %+v", key, s.code, s.after, s.before)
		}
		contains(t, s.out, "nothing was picked. Your default profile is still staging.")
		left = append(left, s.out[strings.LastIndex(s.out, "\x1b[J"):])
	}
	if left[0] != left[1] {
		t.Errorf("Ctrl+C leaves %q on the screen, and Esc %q", left[0], left[1])
	}
	used.uses(t, c, "staging", "ping").mustSucceed(t)

	// with the picked one gone there's nothing to start on, so Enter alone picks nothing
	if err := os.Remove(c.config("staging.json")); err != nil {
		t.Fatal(err)
	}
	out, _ = c.screen(t, nil, [][2]string{{hint, "\r\x03"}}, "profile", "select")
	contains(t, out, "nothing was picked, so nothing changed.")
	used.uses(t, c, "", "ping").mustFail(t)
	c.screen(t, nil, [][2]string{{hint, up}, {hint, "\r"}}, "profile", "select")
	used.uses(t, c, "prod", "ping").mustSucceed(t)
}

func TestSelectWithOneProfile(t *testing.T) {
	c := newCLI(t)
	out, code := c.screen(t, nil, nil, "profile", "select")
	if code != 1 {
		t.Errorf("exit code %d", code)
	}
	contains(t, out, "there are no profiles yet.", "sc profile create")

	c.createProfile(t, "staging", "localhost:1", "key:secret")
	// the only one isn't in use yet
	c.screen(t, nil, [][2]string{{"Enter to pick", down + "\r"}}, "profile", "select")
	out, code = c.screen(t, []string{"NO_COLOR=1"}, nil, "profile", "select")
	if code != 0 || out != "staging is your only profile, and already your default one.\n" {
		t.Errorf("exit code %d: %q", code, out)
	}
}

func TestSelectASignIn(t *testing.T) {
	c := newSignIns(t)
	c.createProfile(t, "", "localhost:1", "key:secret")
	r := c.login(t, "-p", "work")
	r.mustSucceed(t)
	contains(t, r.stdout, "Profile:        work\n", "\n\nTo scan with this profile: sc -p work files process FILE\nTo use it without -p: sc profile select work\n")
	lacks(t, c.login(t, "-p", "other", "--json").stdout, "To scan", "To use")
	c.sc(t, "profile", "delete", "other").mustSucceed(t)

	out, code := c.screen(t, c.env, [][2]string{{"Enter to pick", down}, {"Enter to pick", "\r"}}, "profile", "select")
	if code != 0 {
		t.Errorf("exit code %d", code)
	}
	contains(t, out, "bob@example.com on Acme Inc", "API key key", "is now your default profile")
	contains(t, c.sc(t, "ping").stdout, "signed in as bob@example.com on Acme Inc")

	// signing in again is about the profile in use, and so is signing out
	out, _ = c.screen(t, c.env, [][2]string{{"[Y/n] ", "n\r"}}, "login", "--region", "us1")
	contains(t, out, "Your default profile (work) is signed in as bob@example.com on Acme Inc.", "Nothing changed.")
	r = c.sc(t, "-p", "default", "login", "--region", "us1")
	r.mustFail(t)
	contains(t, r.stderr, "The profile named default uses an API key (key).")
	contains(t, c.sc(t, "-p", "default", "logout").stdout, "The profile named default isn't signed in.")

	r = c.sc(t, "logout")
	r.mustSucceed(t)
	contains(t, r.stdout, "Signed out bob@example.com\n\nwork is still your default profile. To pick another one, run sc profile select.\n")
	if c.site.tokens() != 0 {
		t.Error("the sign-in is still alive")
	}
	r = c.sc(t, "ping")
	r.mustFail(t)
	contains(t, r.stderr, "your default profile (work) isn't there. It was signed out, or its file was removed.", "To sign in to this one again, run sc login.")
	contains(t, c.sc(t, "logout").stdout, "Your default profile (work) isn't signed in.")

	r = c.login(t)
	r.mustSucceed(t)
	contains(t, r.stdout, "Profile:        work\n")
	lacks(t, r.stdout, "To use it without -p", "To scan with")
	if c.profileFile(t, "work") == "" || !strings.Contains(c.profileFile(t, "default"), "key:secret") {
		t.Error("it signed in to another profile")
	}

	c.site.refuseWith(refusal{http.StatusUnauthorized, "unknown_token"})
	contains(t, c.sc(t, "ping").stderr, "Run sc login to sign in again.")
	out, _ = c.screen(t, c.env, [][2]string{{"Enter to pick", "\x1b"}}, "profile", "select")
	contains(t, out, "bob@example.com on Acme Inc (sign-in has ended)")
}
