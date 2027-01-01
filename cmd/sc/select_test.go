package main

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// keysUsed is an API that notes the key of each request.
type keysUsed struct {
	sync.Mutex
	keys []string
}

// newSelect has the profiles default, prod and staging, whose keys have the same
// names.
func newSelect(t *testing.T) (*runner, *keysUsed) {
	t.Helper()
	used := &keysUsed{}
	endpoint := api(t, func(w http.ResponseWriter, r *http.Request) {
		key, _, _ := r.BasicAuth()
		used.Lock()
		used.keys = append(used.keys, key)
		used.Unlock()
		answer(http.StatusOK, map[string]string{"message": "pong"})(w, r)
	})
	c := newCLI(t)
	for _, name := range []string{"default", "prod", "staging"} {
		c.createProfile(t, name, endpoint, name+":topsecret")
	}
	return c, used
}

// uses checks which profile a command goes with, or that it goes with none.
func (u *keysUsed) uses(t *testing.T, c *runner, want string, args ...string) result {
	t.Helper()
	u.Lock()
	u.keys = nil
	u.Unlock()
	r := c.run(t, args...)
	u.Lock()
	defer u.Unlock()
	if got := strings.Join(u.keys, " "); got != want {
		t.Errorf("sc %s used %q, want %q: %+v", strings.Join(args, " "), got, want, r)
	}
	return r
}

func (c *runner) config(name string) string {
	return filepath.Join(c.home, ".config", "scanii-cli", name)
}

func TestSelectByName(t *testing.T) {
	c, used := newSelect(t)
	used.uses(t, c, "default", "ping").mustSucceed(t)
	if _, err := os.Stat(c.config("selected-profile")); !os.IsNotExist(err) {
		t.Errorf("there's a selection before anyone picked: %v", err)
	}

	r := c.run(t, "profile", "select", "staging")
	r.mustSucceed(t)
	same(t, r.stdout, "\n✔ staging is now your default profile\n")
	used.uses(t, c, "staging", "ping").mustSucceed(t)
	used.uses(t, c, "prod", "-p", "prod", "ping").mustSucceed(t)
	used.uses(t, c, "default", "-p", "default", "ping").mustSucceed(t)
	used.uses(t, c, "staging", "ping").mustSucceed(t)

	r = c.run(t, "profile", "select", "staging")
	r.mustSucceed(t)
	same(t, r.stdout, "\nstaging is already your default profile.\n")

	r = c.run(t, "profile", "select", "nope")
	r.mustFail(t)
	contains(t, r.stderr, `there's no "nope" profile`)
	c.run(t, "profile", "select", "").mustFail(t)
	c.run(t, "profile", "select", "../staging").mustFail(t)
	used.uses(t, c, "staging", "ping").mustSucceed(t)

	r = c.run(t, "profile", "select", "default")
	r.mustSucceed(t)
	same(t, r.stdout, "\n✔ default is now your default profile\n")
	used.uses(t, c, "default", "ping").mustSucceed(t)
}

func TestSelectNeedsANameWithoutATerminal(t *testing.T) {
	c, used := newSelect(t)
	for _, args := range [][]string{{"profile", "select"}, {"profile", "select", "--json"}} {
		r := c.run(t, args...)
		r.mustFail(t)
		contains(t, r.stdout+r.stderr, "there's nobody to ask. Add its name, as in sc profile select NAME.")
	}
	used.uses(t, c, "default", "ping")

	r := newCLI(t).run(t, "profile", "select")
	r.mustFail(t)
	contains(t, r.stderr, "there are no profiles yet. To add your API key, run sc profile create.")
}

func TestListNamesTheSelectedProfile(t *testing.T) {
	c := newCLI(t)
	for _, name := range []string{"default", "prod", "staging"} {
		c.createProfile(t, name, "api-us1.scanii.com", "key:secret")
	}
	c.run(t, "profile", "select", "staging").mustSucceed(t)
	r := c.run(t, "profile", "list")
	r.mustSucceed(t)
	same(t, r.stdout, `

Profiles
    Name      Region                         API key
  ──────────────────────────────────────────────────
  * staging   us1, Virginia, United States   key
    default   us1, Virginia, United States   key
    prod      us1, Virginia, United States   key

staging is used unless you add -p NAME, as in sc -p default ping.
`)
	contains(t, c.run(t, "profile", "list", "--json").stdout, "\"name\": \"staging\",\n      \"default\": true", "\"name\": \"default\",\n      \"default\": false")

	if err := os.Remove(c.config("staging.json")); err != nil {
		t.Fatal(err)
	}
	r = c.run(t, "profile", "list")
	r.mustSucceed(t)
	contains(t, r.stdout, "\nYour default profile (staging) isn't there. To pick another one, run sc profile select.\n")
	lacks(t, r.stdout, "* ")
}

func TestDeletingTheSelectedProfile(t *testing.T) {
	c, used := newSelect(t)
	c.run(t, "profile", "select", "staging").mustSucceed(t)
	r := c.run(t, "profile", "delete", "prod")
	r.mustSucceed(t)
	lacks(t, r.stdout, "default")
	used.uses(t, c, "staging", "ping").mustSucceed(t)

	r = c.run(t, "profile", "delete", "staging")
	r.mustSucceed(t)
	same(t, r.stdout, `
✔ Profile "staging" deleted

It was your default profile. Now that is default again. To pick another one, run sc profile select.
`)
	used.uses(t, c, "default", "ping").mustSucceed(t)

	// a file that can't be read is deleted another way
	writeFile(t, c.config("broken.json"), `{"endpoint":"localhost:1","credentials":"k:s"}`)
	c.run(t, "profile", "select", "broken").mustSucceed(t)
	writeFile(t, c.config("broken.json"), "{oops")
	r = used.uses(t, c, "", "ping")
	r.mustFail(t)
	contains(t, r.stderr, "sc can't read the broken profile: ")
	r = c.run(t, "profile", "delete", "broken", "--json")
	r.mustSucceed(t)
	contains(t, r.stdout, `"default_profile": "default"`)

	// without one named default, there's nothing to go back to
	c.createProfile(t, "last", "localhost:1", "k:s")
	c.run(t, "profile", "select", "last").mustSucceed(t)
	c.run(t, "profile", "delete", "default").mustSucceed(t)
	r = c.run(t, "profile", "delete", "last")
	r.mustSucceed(t)
	contains(t, r.stdout, "It was your default profile. To pick another one, run sc profile select.")
	contains(t, c.run(t, "ping").stderr, "sc isn't set up yet. To add your API key, run sc profile create.")
}

// Files must never go to another account than the one that was picked.
func TestSelectedProfileThatIsMissing(t *testing.T) {
	c, used := newSelect(t)
	c.run(t, "profile", "select", "staging").mustSucceed(t)
	if err := os.Remove(c.config("staging.json")); err != nil {
		t.Fatal(err)
	}
	file := writeFile(t, filepath.Join(c.home, "a.txt"), "hello")
	for _, args := range [][]string{
		{"ping"}, {"account"}, {"auth-token", "create"}, {"auth-token", "retrieve", "x"}, {"auth-token", "delete", "x"},
		{"files", "process", file}, {"files", "async", file}, {"files", "fetch", "https://example.com/a"},
		{"files", "retrieve", "x"}, {"files", "delete", "x"}, {"files", "delete-trace", "x"}, {"files", "trace", "x"},
	} {
		r := used.uses(t, c, "", args...)
		r.mustFail(t)
		contains(t, r.stderr, "your default profile (staging) isn't there.", "To pick another one, run sc profile select.")
		used.uses(t, c, "", append(args, "--json")...).mustFail(t)
	}
	used.uses(t, c, "prod", "-p", "prod", "ping").mustSucceed(t)
	c.run(t, "profile", "select", "prod").mustSucceed(t)
	used.uses(t, c, "prod", "ping").mustSucceed(t)
}

func TestSelectionThatCannotBeRead(t *testing.T) {
	c, used := newSelect(t)
	path := c.config("selected-profile")
	for name, damage := range map[string]func() error{
		"empty":      func() error { return os.WriteFile(path, nil, 0600) },
		"blank line": func() error { return os.WriteFile(path, []byte("\n"), 0600) },
		"a path":     func() error { return os.WriteFile(path, []byte("../default\n"), 0600) },
		"a folder":   func() error { return os.Mkdir(path, 0700) },
	} {
		t.Run(name, func(t *testing.T) {
			if err := damage(); err != nil {
				t.Fatal(err)
			}
			r := used.uses(t, c, "", "ping")
			r.mustFail(t)
			contains(t, r.stderr, "sc can't tell which profile is your default: ", "To pick it again, run sc profile select.")
			login := c.run(t, "login", "--region", "us1")
			login.mustFail(t)
			contains(t, login.stderr, "sc can't tell which profile is your default: ")
			used.uses(t, c, "prod", "-p", "prod", "ping").mustSucceed(t)
			contains(t, c.run(t, "profile", "list").stdout, "sc can't tell which profile is your default. To pick one, run sc profile select.")
			c.run(t, "version").mustSucceed(t)
			if name == "a folder" {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			}
			c.run(t, "profile", "select", "prod").mustSucceed(t)
			used.uses(t, c, "prod", "ping").mustSucceed(t)
			c.run(t, "profile", "select", "default").mustSucceed(t)
			used.uses(t, c, "default", "ping").mustSucceed(t)
		})
	}
}

// Commands that sc suggests work as they are, with the profile they are about.
func TestSuggestedCommandsAfterSelect(t *testing.T) {
	c := newCLI(t)
	create := func(args ...string) string {
		t.Helper()
		r := c.run(t, append([]string{"profile", "create", "--endpoint", "api-us1.scanii.com", "--credentials", "key:secret"}, args...)...)
		r.mustSucceed(t)
		return r.stdout
	}
	same(t, create(), "\n✔ Saved as your default profile. The API key wasn't checked.\n\nTo check it, run sc ping.\n")
	create("staging")
	c.run(t, "profile", "select", "staging").mustSucceed(t)
	same(t, create("staging"), "\n✔ Saved as your default profile (staging). The API key wasn't checked.\n\nTo check it, run sc ping.\n")
	same(t, create(), `
✔ Saved as the profile named default. The API key wasn't checked.

To check it, run sc -p default ping.
To use it without -p: sc profile select default
`)
	contains(t, c.run(t, "profile", "list").stdout, "* staging ")
}

// A link that leads nowhere isn't the same as never having picked.
func TestSelectionThatIsABrokenLink(t *testing.T) {
	c, used := newSelect(t)
	if err := os.Symlink(filepath.Join(c.home, "gone"), c.config("selected-profile")); err != nil {
		t.Skipf("no links here: %s", err)
	}
	r := used.uses(t, c, "", "ping")
	r.mustFail(t)
	contains(t, r.stderr, "sc can't tell which profile is your default: ")
	c.run(t, "profile", "select", "prod").mustSucceed(t)
	used.uses(t, c, "prod", "ping").mustSucceed(t)
}

func TestSelectOddNames(t *testing.T) {
	c := newCLI(t)
	for _, name := range []string{"-qa", "my work"} {
		r := c.run(t, "profile", "create", "--endpoint", "localhost:1", "--credentials", "k:s", "--", name)
		r.mustSucceed(t)
		_, command, _ := strings.Cut(r.stdout, "To use it without -p: sc ")
		if want := map[string]string{"-qa": "profile select -- -qa\n", "my work": "profile select 'my work'\n"}[name]; command != want {
			t.Errorf("suggested %q, want %q", command, want)
		}
		c.run(t, "profile", "select", "--", name).mustSucceed(t)
		contains(t, c.run(t, "profile", "list").stdout, "* "+name+" ")
	}
}
