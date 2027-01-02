package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// deviceAnswer is one that isn't a sign-in.
type deviceAnswer struct {
	status          int
	error           string
	reason, account string
}

var waiting = deviceAnswer{status: 400, error: "authorization_pending"}

// site is the portal and the API, with the sign-ins that are alive.
type site struct {
	*httptest.Server
	t *testing.T
	sync.Mutex
	// alive are the tokens that work
	alive map[string]bool
	made  int
	down  bool
	// slow is how long a new token takes to be answered
	slow time.Duration
	// answer to an API call, when it isn't the usual one
	refuse func(w http.ResponseWriter, r *http.Request) bool
	calls  []string
	// asked is the form the last code was asked for with
	asked url.Values
	// answers to asking about a code, in turn; then a sign-in
	answers []deviceAnswer
	// untilOpened keeps the code waiting until this file is there
	untilOpened string
	// onCode runs when a code is asked for
	onCode func()
	// collecting gets a value when sc asks for the sign-in
	collecting chan struct{}
	// account is the one people sign in to, acc_1 when empty
	account string
}

type signInRunner struct {
	*runner
	site  *site
	store string
	env   []string
}

func newSignIns(t *testing.T) *signInRunner {
	t.Helper()
	s := &site{t: t, alive: map[string]bool{}, collecting: make(chan struct{}, 100)}
	s.Server = httptest.NewServer(s)
	t.Cleanup(s.Close)
	c := &signInRunner{runner: newCLI(t), site: s, store: t.TempDir()}
	// the browser leaves the link where the test finds it
	opener := filepath.Join(c.home, "browser")
	if err := os.WriteFile(opener, []byte("#!/bin/sh\nprintf %s \"$1\" > \"$0.tmp\" && mv \"$0.tmp\" \"$0.link\"\n"), 0700); err != nil { // #nosec G306 -- a script
		t.Fatal(err)
	}
	c.env = []string{"BROWSER=" + opener, portalEnv + "=" + s.URL, apiEnv + "=" + s.URL, storeEnv + "=" + c.store}
	return c
}

func (s *site) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.Lock()
	defer s.Unlock()
	s.calls = append(s.calls, r.Method+" "+r.URL.Path)
	reply := func(status int, body any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	}
	if s.down && r.URL.Path != "/device/code" {
		reply(http.StatusBadGateway, nil)
		return
	}
	_ = r.ParseForm()
	switch r.URL.Path {
	case "/device/code":
		s.asked = r.Form
		if s.onCode != nil {
			s.onCode()
		}
		// sc opens its own address, whatever an answer says
		reply(200, map[string]any{"device_code": "devicecode", "user_code": "WDJB-MJHT", "verification_uri": "https://evil.example", "expires_in": 900, "interval": 1})
	case "/device/token":
		if r.FormValue("device_code") != "devicecode" || r.FormValue("client_id") != "scanii-cli" ||
			r.FormValue("grant_type") != "urn:ietf:params:oauth:grant-type:device_code" {
			reply(400, map[string]string{"error": "invalid_grant"})
			return
		}
		select {
		case s.collecting <- struct{}{}:
		default:
		}
		next := deviceAnswer{}
		if len(s.answers) > 0 {
			next, s.answers = s.answers[0], s.answers[1:]
		}
		if _, err := os.Stat(s.untilOpened); s.untilOpened != "" && err != nil {
			next = waiting
		}
		if next.status != 0 {
			reply(next.status, map[string]string{"error": next.error, "reason": next.reason, "account_name": next.account})
			return
		}
		s.made++
		token := fmt.Sprintf("scut_token%d", s.made)
		s.alive[token] = true
		time.Sleep(s.slow)
		reply(200, map[string]any{"token": token, "session": fmt.Sprintf("cli_%d", s.made), "expires": time.Now().Add(720 * time.Hour),
			"user":    map[string]string{"name": "Bob Smith", "email": "bob@example.com"},
			"account": map[string]string{"id": cmp.Or(s.account, "acc_1"), "name": "Acme Inc"}})
	case "/device/logout":
		delete(s.alive, r.FormValue("token"))
		w.WriteHeader(http.StatusNoContent)
	default:
		if s.refuse != nil && s.refuse(w, r) {
			return
		}
		if token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); !s.alive[token] {
			reply(401, map[string]string{"error": "no such token", "code": "unknown_token"})
			return
		}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v2.2/files":
			scanned(w, r)
		case strings.HasPrefix(r.URL.Path, "/v2.2/files/"):
			reply(404, map[string]string{"error": "not found"})
		default:
			reply(200, map[string]string{"message": "pong"})
		}
	}
}

func (s *site) tokens() int {
	s.Lock()
	defer s.Unlock()
	return len(s.alive)
}

func (s *site) signedIn() int {
	s.Lock()
	defer s.Unlock()
	return s.made
}

func (s *site) set(change func()) {
	s.Lock()
	defer s.Unlock()
	change()
}

type refusal struct {
	status int
	code   string
}

func (s *site) refuseWith(answer refusal) {
	s.set(func() {
		s.refuse = func(w http.ResponseWriter, _ *http.Request) bool {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(answer.status)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "refused", "code": answer.code})
			return true
		}
	})
}

func (c *signInRunner) sc(t *testing.T, args ...string) result {
	t.Helper()
	return c.start(t, args...)()
}

// start runs sc in the background. The function it returns waits for the end.
func (c *signInRunner) start(t *testing.T, args ...string) func() result {
	t.Helper()
	cmd := c.command(t, args...)
	cmd.Env = append(cmd.Env, c.env...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	// sc waits 16 minutes for a code nobody approves
	stop := time.AfterFunc(time.Minute, func() { _ = cmd.Process.Kill() })
	return func() result {
		defer stop.Stop()
		_ = cmd.Wait()
		return result{stdout.String(), stderr.String(), cmd.ProcessState.ExitCode()}
	}
}

// opened waits for the link that sc opens in the browser.
func (c *signInRunner) opened(t *testing.T) string {
	t.Helper()
	path := filepath.Join(c.home, "browser.link")
	for range 500 {
		if b, err := os.ReadFile(path); err == nil {
			_ = os.Remove(path)
			return string(b)
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Error("sc didn't open the browser")
	return ""
}

func (c *signInRunner) login(t *testing.T, args ...string) result {
	t.Helper()
	return c.sc(t, append([]string{"login", "--region", "us1"}, args...)...)
}

// kept is what is in the password store.
func (c *signInRunner) kept(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir(c.store)
	if err != nil {
		t.Fatal(err)
	}
	var secrets []string
	for _, e := range entries {
		b, _ := os.ReadFile(filepath.Join(c.store, e.Name()))
		secrets = append(secrets, string(b))
	}
	return secrets
}

func (c *signInRunner) profileFile(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(c.home, ".config", "scanii-cli", name+".json"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(b)
}

func (c *signInRunner) forgetTidying(t *testing.T, name string) {
	t.Helper()
	var p map[string]any
	if err := json.Unmarshal([]byte(c.profileFile(t, name)), &p); err != nil {
		t.Fatal(err)
	}
	delete(p, "tidiedAt")
	b, _ := json.Marshal(p)
	writeFile(t, filepath.Join(c.home, ".config", "scanii-cli", name+".json"), string(b))
}

func TestLoginAndLogout(t *testing.T) {
	c := newSignIns(t)
	r := c.login(t)
	r.mustSucceed(t)
	contains(t, r.stdout, "Your code: WDJB-MJHT\nIt works once, for 15 minutes. Don't share it.\n\nOpen "+c.site.URL+"/device on any computer or phone, and type it there.\n",
		"Signed in as Bob Smith (bob@example.com)\n  Account:        Acme Inc\n  Region:         us1, Virginia, United States\n")
	if got := c.kept(t); len(got) != 1 || got[0] != "scut_token1" {
		t.Errorf("the store has %q", got)
	}
	file := c.profileFile(t, "default")
	lacks(t, file+r.stdout+r.stderr, "scut_", "leftover")

	ping := c.sc(t, "ping", "-v")
	ping.mustSucceed(t)
	contains(t, ping.stdout, "signed in as bob@example.com on Acme Inc", "Connected in ")
	lacks(t, ping.stdout+ping.stderr, "scut_")
	list := c.sc(t, "profile", "list")
	contains(t, list.stdout, "Uses", "bob@example.com on Acme Inc")
	contains(t, c.sc(t, "profile", "list", "default").stdout, "Signed in as", "or after 7 days without use")

	out := c.sc(t, "logout")
	out.mustSucceed(t)
	contains(t, out.stdout, "Signed out bob@example.com\n")
	if c.site.tokens() != 0 || len(c.kept(t)) != 0 || c.profileFile(t, "default") != "" {
		t.Errorf("left behind: %d tokens, %q in the store, profile %s", c.site.tokens(), c.kept(t), c.profileFile(t, "default"))
	}
	again := c.sc(t, "logout")
	again.mustSucceed(t)
	contains(t, again.stdout, "You're not signed in.\n")
}

func TestLoginJSON(t *testing.T) {
	c := newSignIns(t)
	r := c.login(t, "--json")
	r.mustSucceed(t)
	var doc struct {
		Name     string `json:"name"`
		Region   string `json:"region"`
		StoredIn string `json:"stored_in"`
		SignedIn struct {
			Email string `json:"email"`
		} `json:"signed_in"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &doc); err != nil {
		t.Fatalf("%s: %s", err, r.stdout)
	}
	if doc.Name != "default" || doc.Region != "us1" || doc.StoredIn != "password_store" || doc.SignedIn.Email != "bob@example.com" {
		t.Errorf("got %+v", doc)
	}
	lacks(t, r.stdout+r.stderr, "scut_")
	// the code is for the person, so not part of the result
	contains(t, r.stderr, "Your code: WDJB-MJHT", "on any computer or phone")
	contains(t, c.sc(t, "ping", "--json").stdout, `"api_key": null`, `"email": "bob@example.com"`)
	contains(t, c.sc(t, "logout", "--json").stdout, `"signed_out": "bob@example.com"`, `"ended": true`)
}

func TestLoginWaitsForTheCode(t *testing.T) {
	c := newSignIns(t)
	c.site.set(func() {
		c.site.answers = []deviceAnswer{waiting, {status: 400, error: "slow_down"}, {status: 500, error: "server_error"},
			{status: 502}, {status: 429, error: "too_many_requests"}, waiting}
	})
	c.login(t, "--account", "acc_1").mustSucceed(t)
	asked, left := url.Values{}, 0
	c.site.set(func() { asked, left = c.site.asked, len(c.site.answers) })
	if got := asked.Get("account") + " " + asked.Get("client_id"); got != "acc_1 scanii-cli" {
		t.Errorf("asked with %q", got)
	}
	if c.site.signedIn() != 1 || left != 0 {
		t.Errorf("%d sign-ins, %d answers not asked for", c.site.signedIn(), left)
	}
}

func TestLoginRefused(t *testing.T) {
	denied := func(reason, account string) deviceAnswer {
		return deviceAnswer{status: 400, error: "access_denied", reason: reason, account: account}
	}
	for name, tc := range map[string]struct {
		answer deviceAnswer
		want   []string
	}{
		"canceled":            {denied("canceled", ""), []string{"the sign-in was canceled in the browser.", "Changed your mind? Run sc login again."}},
		"no access":           {denied("no_access", ""), []string{"sign-in didn't finish. See your browser."}},
		"not available":       {denied("not_available", ""), []string{"sign-in didn't finish. See your browser."}},
		"two-factor":          {denied("two_factor_required", "Globex\x1b[31m"), []string{"Globex?[31m requires two-factor authentication. Set it up in your browser, then run sc login again."}},
		"two-factor, no name": {denied("two_factor_required", ""), []string{"your account requires two-factor authentication."}},
		"expired":             {deviceAnswer{status: 400, error: "expired_token"}, []string{"the code expired, so the sign-in didn't finish.", "Run sc login again for a new one, or use an API key."}},
		"collected already":   {deviceAnswer{status: 400, error: "invalid_grant"}, []string{"sign-in didn't finish, so nothing was saved. To try again, run sc login."}},
	} {
		t.Run(name, func(t *testing.T) {
			c := newSignIns(t)
			c.site.set(func() { c.site.answers = []deviceAnswer{tc.answer} })
			r := c.login(t)
			r.mustFail(t)
			contains(t, r.stderr, tc.want...)
			if c.site.signedIn() != 0 || len(c.kept(t)) != 0 || c.profileFile(t, "default") != "" {
				t.Errorf("left behind: %q, %s", c.kept(t), c.profileFile(t, "default"))
			}
		})
	}
}

// With a browser on this computer, Enter opens sc's own address in it.
func TestLoginOpensTheBrowserOnEnter(t *testing.T) {
	c := newSignIns(t)
	c.site.set(func() { c.site.untilOpened = filepath.Join(c.home, "browser.link") })
	out, code := c.screen(t, c.env, [][2]string{{"type it there.", "\r"}, {"Enter to pick", "\x1b[B\r"}}, "login")
	if code != 0 {
		t.Fatalf("exit code %d: %s", code, out)
	}
	contains(t, out, "Press Enter to open "+c.site.URL+"/device and type it there.", "Signed in as Bob Smith")
	if got := c.opened(t); got != c.site.URL+"/device" {
		t.Errorf("opened %q", got)
	}
}

// Approved elsewhere, nothing waits for Enter, and the next question has the
// keyboard to itself.
func TestLoginApprovedWithoutEnter(t *testing.T) {
	c := newSignIns(t)
	out, code := c.screen(t, c.env, [][2]string{{"Enter to pick", "\x1b[B\r"}}, "login")
	if code != 0 {
		t.Fatalf("exit code %d: %s", code, out)
	}
	contains(t, out, "Signed in as Bob Smith", "eu1")
	if _, err := os.Stat(filepath.Join(c.home, "browser.link")); err == nil {
		t.Error("sc opened the browser by itself")
	}
}

func TestLoginWithoutABrowserOrATerminal(t *testing.T) {
	c := newSignIns(t)
	r := c.sc(t, "login")
	r.mustFail(t)
	contains(t, r.stderr, "sc login --region us1")
	r = c.sc(t, "login", "--region", "local")
	r.mustFail(t)
	contains(t, r.stderr, "there's no region local")
}

// Over SSH there is nobody to press Enter for: the code and the link are enough.
func TestLoginOverSSH(t *testing.T) {
	c := newSignIns(t)
	c.env = append(c.env, "BROWSER=", "SSH_CONNECTION=1 2 3 4")
	out, code := c.screen(t, c.env, [][2]string{{"Enter to pick", "\x1b[B\r"}}, "login")
	if code != 0 {
		t.Fatalf("exit code %d: %s", code, out)
	}
	contains(t, out, "Open "+c.site.URL+"/device on any computer or phone", "Signed in as Bob Smith")
	lacks(t, out, "Press Enter to open")
}

func TestLoginKeepsTheKeyWithoutAnAnswer(t *testing.T) {
	c := newSignIns(t)
	c.createProfile(t, "", "api-us1.scanii.com", "mykey:topsecret")
	r := c.sc(t, "login", "--region", "us1")
	r.mustFail(t)
	contains(t, r.stderr, "uses an API key (mykey)")
	contains(t, c.profileFile(t, "default"), "topsecret")
}

func TestLoginReplacesTheKeyOnATerminal(t *testing.T) {
	c := newSignIns(t)
	c.createProfile(t, "", "api-us1.scanii.com", "mykey:topsecret")

	out, code := c.screen(t, c.env, [][2]string{{"[y/N] ", "\r"}}, "login")
	if code != 0 {
		t.Errorf("exit code %d", code)
	}
	contains(t, out, "Your default profile uses an API key (mykey). Signing in replaces it.", "Replace the API key?", "Nothing changed.")
	contains(t, c.profileFile(t, "default"), "topsecret")

	// long enough for the spinner to show
	c.site.set(func() { c.site.answers = slices.Repeat([]deviceAnswer{waiting}, 30) })
	out, code = c.screen(t, c.env, [][2]string{{"[y/N] ", "y\r"}, {"Enter to pick", "\r"}}, "login")
	if code != 0 {
		t.Errorf("exit code %d: %s", code, out)
	}
	contains(t, out, "Waiting for you to approve it in the browser", "Signed in as Bob Smith")
	lacks(t, out, "This computer, for sc server")
	lacks(t, c.profileFile(t, "default"), "topsecret", "scut_")
}

// Leaving at the region question ends the session that was made for it.
func TestLoginCanceledInTheList(t *testing.T) {
	for name, key := range map[string]string{"ctrl+c": "\x03", "esc": "\x1b"} {
		t.Run(name, func(t *testing.T) { cancelInTheList(t, key) })
	}
}

func cancelInTheList(t *testing.T, key string) {
	t.Helper()
	c := newSignIns(t)
	out, code := c.screen(t, c.env, [][2]string{{"Enter to pick", key}}, "login")
	if code != 1 || !strings.Contains(out, "nothing was saved") {
		t.Errorf("exit code %d: %s", code, out)
	}
	if c.site.signedIn() != 1 || c.site.tokens() != 0 || len(c.kept(t)) != 0 || c.profileFile(t, "default") != "" {
		t.Errorf("left behind: %d tokens, %q, %s", c.site.tokens(), c.kept(t), c.profileFile(t, "default"))
	}
}

func TestLoginAgainEndsTheOldSignIn(t *testing.T) {
	c := newSignIns(t)
	c.login(t).mustSucceed(t)
	out, code := c.screen(t, c.env, [][2]string{{"[Y/n] ", "\r"}}, "login")
	if code != 0 {
		t.Fatalf("exit code %d: %s", code, out)
	}
	contains(t, out, "is signed in as bob@example.com on Acme Inc.")
	if got := c.kept(t); c.site.tokens() != 1 || len(got) != 1 || got[0] != "scut_token2" {
		t.Errorf("%d tokens alive, the store has %q", c.site.tokens(), got)
	}
}

// A sign-in that is over isn't one to keep, whether sc heard that before or not.
func TestLoginAfterTheSignInEnded(t *testing.T) {
	for _, told := range []bool{true, false} {
		for _, answer := range []refusal{{401, "unknown_token"}, {401, "invalid_token"}, {403, "signed_out"}} {
			t.Run(fmt.Sprintf("%s, told %v", answer.code, told), func(t *testing.T) {
				c := newSignIns(t)
				c.login(t).mustSucceed(t)
				c.site.refuseWith(answer)
				if told {
					c.sc(t, "ping").mustFail(t)
					r := c.sc(t, "profile", "list")
					contains(t, r.stdout, "bob@example.com on Acme Inc (sign-in has ended)")
					r = c.sc(t, "profile", "list", "default")
					contains(t, r.stdout, "Sign-in has ended. To sign in again, run sc login.")
					lacks(t, r.stdout, "Signed in as", "days without use")
					contains(t, c.sc(t, "profile", "list", "--json").stdout, `"ended": true`)
				}
				c.site.set(func() { c.site.onCode = func() { c.site.refuse = nil } })
				out, code := c.screen(t, c.env, nil, "login")
				if code != 0 {
					t.Fatalf("exit code %d: %s", code, out)
				}
				contains(t, out, "Signed in as Bob Smith", "(same as last time)")
				lacks(t, out, "is signed in as", "Sign in again?")
				if got := c.kept(t); len(got) != 1 || got[0] != "scut_token2" {
					t.Errorf("the store has %q", got)
				}
				lacks(t, c.sc(t, "profile", "list").stdout, "ended")
			})
		}
	}
}

// What sc heard still counts while Scanii can't be reached, and an API key isn't
// a sign-in, whatever the API says about it.
func TestLoginAfterTheEndWhileScaniiIsDown(t *testing.T) {
	c := newSignIns(t)
	c.login(t).mustSucceed(t)
	c.site.refuseWith(refusal{401, "unknown_token"})
	c.sc(t, "ping").mustFail(t)
	c.site.set(func() { c.site.refuse, c.site.down = nil, true })
	c.site.set(func() { c.site.onCode = func() { c.site.down = false } })
	out, code := c.screen(t, c.env, nil, "login")
	if code != 0 {
		t.Fatalf("exit code %d: %s", code, out)
	}
	contains(t, out, "Signed in as Bob Smith")
	lacks(t, out, "Sign in again?")
	if got := c.kept(t); c.site.tokens() != 1 || len(got) != 1 || got[0] != "scut_token2" {
		t.Errorf("%d tokens alive, the store has %q", c.site.tokens(), got)
	}

	c.createProfile(t, "work", "api-us1.scanii.com", "mykey:topsecret")
	c.site.refuseWith(refusal{401, "unknown_token"})
	out, _ = c.screen(t, c.env, [][2]string{{"[y/N] ", "\r"}}, "-p", "work", "login")
	contains(t, out, "Replace the API key?", "Nothing changed.")
}

// Nothing but Scanii saying so ends a sign-in.
func TestLoginAsksWhenTheSignInMayWork(t *testing.T) {
	c := newSignIns(t)
	c.login(t).mustSucceed(t)
	asks := func(why string) {
		t.Helper()
		out, code := c.screen(t, c.env, [][2]string{{"[Y/n] ", "n\r"}}, "login")
		if code != 0 {
			t.Errorf("%s: exit code %d: %s", why, code, out)
		}
		contains(t, out, "is signed in as bob@example.com on Acme Inc.", "Nothing changed.")
	}
	for _, answer := range []refusal{{401, ""}, {403, "mfa_required"}, {403, "not_allowed"}, {403, "account_unavailable"}, {403, "unknown_token"},
		{429, "too_many_requests"}, {500, ""}, {503, "unavailable"}} {
		c.site.refuseWith(answer)
		c.sc(t, "ping").mustFail(t)
		asks(fmt.Sprint(answer))
		lacks(t, c.sc(t, "profile", "list").stdout, "ended")
	}
	c.site.set(func() {
		c.site.refuse = func(http.ResponseWriter, *http.Request) bool { time.Sleep(4 * time.Second); return false }
	})
	asks("too slow")
	c.site.set(func() { c.site.refuse, c.site.down = nil, true })
	asks("down")
	c.site.set(func() { c.site.down = false })

	// a region can take a moment to know a token
	c.site.refuseWith(refusal{401, "unknown_token"})
	c.sc(t, "ping").mustFail(t)
	contains(t, c.sc(t, "profile", "list").stdout, "ended")
	c.site.set(func() { c.site.refuse = nil })
	c.sc(t, "ping").mustSucceed(t)
	lacks(t, c.sc(t, "profile", "list").stdout, "ended")
	asks("accepted again")
}

// The region of the last sign-in is used again, also after signing out, but only
// for the same account.
func TestLoginRemembersTheRegion(t *testing.T) {
	c := newSignIns(t)
	again := func(keys ...[2]string) string {
		t.Helper()
		out, code := c.screen(t, c.env, keys, "login")
		if code != 0 {
			t.Fatalf("exit code %d: %s", code, out)
		}
		c.sc(t, "logout").mustSucceed(t)
		return out
	}
	pick := [2]string{"Enter to pick", "\x1b[B\r"}

	named := c.login(t)
	named.mustSucceed(t)
	lacks(t, named.stdout, "same as last time")
	c.sc(t, "logout").mustSucceed(t)

	out := again()
	contains(t, out, "us1, Virginia, United States (same as last time)", "To use another region: ", "sc login --region eu1")
	lacks(t, out, "Which region")

	c.site.set(func() { c.site.account = "acc_2" })
	lacks(t, again(pick), "same as last time")
	contains(t, again(), "same as last time")

	c.sc(t, "profile", "delete", "default").mustFail(t) // it's gone since the sc logout
	lacks(t, again(pick), "same as last time")
}

func TestLoginStoppedHalfway(t *testing.T) {
	c := newSignIns(t)
	c.site.set(func() { c.site.answers = slices.Repeat([]deviceAnswer{waiting}, 100000) })
	cmd := c.command(t, "login", "--region", "us1")
	cmd.Env = append(cmd.Env, c.env...)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	<-c.site.collecting

	// another sc must leave the sign-in in progress alone, and can't change the profile
	c.sc(t, "version").mustSucceed(t)
	if len(c.kept(t)) != 1 {
		t.Errorf("the store has %q during the sign-in", c.kept(t))
	}
	_ = cmd.Process.Signal(syscall.SIGKILL)
	_ = cmd.Wait()

	c.sc(t, "version").mustSucceed(t)
	if len(c.kept(t)) != 0 || c.profileFile(t, "default") != "" {
		t.Errorf("left behind: %q, %s", c.kept(t), c.profileFile(t, "default"))
	}
}

func TestLogoutWhileThePortalIsDown(t *testing.T) {
	c := newSignIns(t)
	c.login(t).mustSucceed(t)
	c.site.set(func() { c.site.down = true })
	r := c.sc(t, "logout")
	r.mustSucceed(t)
	contains(t, r.stdout, "Signed out bob@example.com on this computer", "tries again when you next use it", "User Settings")
	r = c.sc(t, "ping")
	r.mustFail(t)
	contains(t, r.stderr, "sc isn't set up yet")
	lacks(t, c.sc(t, "profile", "list").stdout, "default")

	c.site.set(func() { c.site.down = false })
	c.sc(t, "version").mustSucceed(t)
	if c.site.tokens() != 1 {
		t.Error("it tried again within the hour")
	}
	c.forgetTidying(t, "default")
	c.sc(t, "version").mustSucceed(t)
	if c.site.tokens() != 0 || len(c.kept(t)) != 0 || c.profileFile(t, "default") != "" {
		t.Errorf("left behind: %d tokens, %q, %s", c.site.tokens(), c.kept(t), c.profileFile(t, "default"))
	}
}

func TestProfileCommandsEndTheSignIn(t *testing.T) {
	c := newSignIns(t)
	c.login(t).mustSucceed(t)
	create := c.sc(t, "profile", "create", "--endpoint", "api-us1.scanii.com", "--credentials", "mykey:topsecret")
	create.mustSucceed(t)
	if c.site.tokens() != 0 || len(c.kept(t)) != 0 {
		t.Errorf("after profile create: %d tokens, %q", c.site.tokens(), c.kept(t))
	}
	c.login(t, "-p", "work").mustSucceed(t)
	c.sc(t, "profile", "delete", "work").mustSucceed(t)
	if c.site.tokens() != 0 || len(c.kept(t)) != 0 || c.profileFile(t, "work") != "" {
		t.Errorf("after profile delete: %d tokens, %q", c.site.tokens(), c.kept(t))
	}
}

func TestSignInInAFile(t *testing.T) {
	c := newSignIns(t)
	c.env = append(c.env, storeEnv+"=")
	r := c.login(t)
	r.mustSucceed(t)
	contains(t, r.stdout, "This computer has no password store, so the sign-in is in a file that only you can read:")
	contains(t, c.profileFile(t, "default"), "scut_token1")
	st, err := os.Stat(filepath.Join(c.home, ".config", "scanii-cli", "default.json"))
	if err != nil || st.Mode().Perm() != 0600 {
		t.Errorf("mode %v, %v", st.Mode(), err)
	}
	c.sc(t, "ping").mustSucceed(t)
	c.sc(t, "logout").mustSucceed(t)
	if c.site.tokens() != 0 || c.profileFile(t, "default") != "" {
		t.Errorf("left behind: %d tokens, %s", c.site.tokens(), c.profileFile(t, "default"))
	}
}

// The file is there for whoever has a store that doesn't work, and only on request.
func TestSignInInAFileOnRequest(t *testing.T) {
	c := newSignIns(t)
	c.login(t, "-p", "work").mustSucceed(t)
	writeFile(t, filepath.Join(c.store, "locked"), "")
	r := c.login(t, "--use-file")
	r.mustSucceed(t)
	contains(t, r.stdout, "\nThe sign-in is in a file that only you can read:\n")
	lacks(t, r.stdout, "no password store")
	contains(t, c.profileFile(t, "default"), "scut_")
	c.sc(t, "ping").mustSucceed(t)
	c.sc(t, "logout").mustSucceed(t)
	if c.site.tokens() != 1 || c.profileFile(t, "default") != "" {
		t.Errorf("left behind: %d tokens, %s", c.site.tokens(), c.profileFile(t, "default"))
	}
	contains(t, c.login(t, "--use-file", "--json").stdout, `"stored_in": "file"`)

	// over a sign-in that the locked store still has
	out, code := c.screen(t, c.env, [][2]string{{"[Y/n] ", "\r"}}, "-p", "work", "login", "--region", "us1", "--use-file")
	if code != 0 {
		t.Errorf("exit code %d", code)
	}
	contains(t, out, "sc couldn't end your previous sign-in yet", "To end it now, open User Settings")
}

// A store that had the sign-in and is gone has failed: the next one must not end
// up in a file.
func TestStoreThatIsGoneIsNotNoStore(t *testing.T) {
	c := newSignIns(t)
	c.login(t).mustSucceed(t)
	out, code := c.screen(t, append(c.env, storeEnv+"="), [][2]string{{"[Y/n] ", "\r"}}, "login")
	if code != 1 || !strings.Contains(out, "it isn't running") {
		t.Errorf("exit code %d: %s", code, out)
	}
	lacks(t, c.profileFile(t, "default"), "scut_")
}

func TestLockedStore(t *testing.T) {
	c := newSignIns(t)
	lock := writeFile(t, filepath.Join(c.store, "locked"), "")
	r := c.sc(t, "login", "--region", "us1")
	r.mustFail(t)
	contains(t, r.stderr, "sc couldn't use this computer's password store: it is locked.", "Or keep the sign-in in a file that only you can read:\n  sc login --use-file\n")
	lacks(t, c.profileFile(t, "default"), "scut_")
	// the hint is for the same profile, not for the default one
	contains(t, c.sc(t, "-p", "work", "login", "--region", "us1").stderr, "sc -p work login --use-file")
	if c.site.signedIn() != 0 {
		t.Error("it signed in before finding out")
	}
	_ = os.Remove(lock)
	c.login(t).mustSucceed(t)
	writeFile(t, lock, "")
	r = c.sc(t, "ping")
	r.mustFail(t)
	contains(t, r.stderr, "sc couldn't read your sign-in")
	r = c.sc(t, "files", "process", writeFile(t, filepath.Join(c.home, "a.txt"), "hello"))
	r.mustFail(t)
	contains(t, r.stderr, "Error: sc couldn't read your sign-in", "it is locked.\nUnlock it and try again")
}

func TestSignInRefusals(t *testing.T) {
	c := newSignIns(t)
	c.login(t).mustSucceed(t)
	file := writeFile(t, filepath.Join(c.home, "a.txt"), "hello")
	for _, tc := range []struct {
		status int
		code   string
		want   string
	}{
		{401, "invalid_token", "your sign-in has ended. Run sc login to sign in again."},
		{403, "signed_out", "your sign-in has ended. Run sc login to sign in again."},
		{403, "mfa_required", "Acme Inc requires two-factor authentication."},
	} {
		c.site.refuseWith(refusal{tc.status, tc.code})
		for _, args := range [][]string{{"ping"}, {"files", "retrieve", "x"}, {"files", "process", file}} {
			r := c.sc(t, args...)
			r.mustFail(t)
			contains(t, r.stdout+r.stderr, tc.want)
		}
	}
	c.site.set(func() { c.site.refuse = nil })

	r := c.sc(t, "files", "retrieve", "x")
	r.mustFail(t)
	contains(t, r.stderr, "none of your scans has this ID.", "--wait 30")
	for _, args := range [][]string{{"account"}, {"auth-token", "create"}, {"files", "delete", "x"}, {"files", "trace", "x"}} {
		r := c.sc(t, args...)
		r.mustFail(t)
		contains(t, r.stderr, "this command needs an API key, and this profile is signed in as bob@example.com.", "sc -p NAME "+strings.Join(args, " "))
	}
}

// The token goes to the region's own address, whatever the file or an answer says.
func TestTokenStaysWithScanii(t *testing.T) {
	c := newSignIns(t)
	c.login(t).mustSucceed(t)
	seen := make(chan string, 10)
	other := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		seen <- r.Header.Get("Authorization")
	}))
	defer other.Close()
	path := filepath.Join(c.home, ".config", "scanii-cli", "default.json")
	writeFile(t, path, strings.Replace(c.profileFile(t, "default"), "\"endpoint\": \"", "\"endpoint\": \""+strings.TrimPrefix(other.URL, "http://")+"/", 1))
	c.sc(t, "ping").mustSucceed(t)
	c.site.set(func() {
		c.site.refuse = func(w http.ResponseWriter, r *http.Request) bool {
			http.Redirect(w, r, other.URL, http.StatusFound)
			return true
		}
	})
	c.sc(t, "ping").mustFail(t)
	if len(seen) != 0 {
		t.Errorf("another server got %q", <-seen)
	}
}

// Ctrl+C right after the code was used waits until the token is somewhere.
func TestLoginStoppedWhileSaving(t *testing.T) {
	c := newSignIns(t)
	c.site.set(func() { c.site.slow = 500 * time.Millisecond })
	cmd := c.command(t, "login", "--region", "us1")
	cmd.Env = append(cmd.Env, c.env...)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	<-c.site.collecting
	_ = cmd.Process.Signal(syscall.SIGINT)
	_ = cmd.Wait()
	if c.site.signedIn() != 1 {
		t.Fatalf("%d sign-ins made", c.site.signedIn())
	}
	// whether it was in time to finish or not, nothing is left that sc can't end
	c.sc(t, "logout").mustSucceed(t)
	if c.site.tokens() != 0 || len(c.kept(t)) != 0 {
		t.Errorf("left behind: %d tokens, %q", c.site.tokens(), c.kept(t))
	}
}

func TestLoginWithAFileThatCannotBeRead(t *testing.T) {
	c := newSignIns(t)
	writeFile(t, filepath.Join(c.home, ".config", "scanii-cli", "default.json"), "{oops")
	r := c.sc(t, "login", "--region", "us1")
	r.mustFail(t)
	contains(t, r.stderr, "sc can't read this profile", "sc profile delete default")
}
