package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/uvasoftware/scanii-cli/internal/testutil"
)

// runMainEnv makes the test binary behave as sc itself, so that the tests see
// what a user or a script does: two output streams and an exit code.
const runMainEnv = "SC_TEST_RUN_MAIN"

func TestMain(m *testing.M) {
	if os.Getenv(runMainEnv) != "" {
		useTestSignIns()
		main()
		return
	}
	os.Exit(m.Run())
}

// runner runs sc with a home directory of its own.
type runner struct{ home string }

type result struct {
	stdout, stderr string
	code           int
}

func newCLI(t *testing.T) *runner {
	t.Helper()
	return &runner{home: t.TempDir()}
}

func (c *runner) run(t *testing.T, args ...string) result {
	t.Helper()
	return c.runWithInput(t, "", args...)
}

func (c *runner) runWithInput(t *testing.T, stdin string, args ...string) result {
	t.Helper()
	cmd := c.command(t, args...)
	cmd.Stdin = strings.NewReader(stdin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		t.Fatalf("running sc %s: %s", strings.Join(args, " "), err)
	}
	return result{stdout: stdout.String(), stderr: stderr.String(), code: cmd.ProcessState.ExitCode()}
}

// command is sc, ready to start.
func (c *runner) command(t *testing.T, args ...string) *exec.Cmd {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), os.Args[0], args...)
	cmd.Dir = c.home
	cmd.Env = append(os.Environ(),
		runMainEnv+"=1",
		"HOME="+c.home,
		"USERPROFILE="+c.home,
		"GOPS_CONFIG_DIR="+filepath.Join(c.home, "gops"),
		// a race build otherwise sleeps for a second on every exit
		"GORACE=atexit_sleep_ms=0",
	)
	return cmd
}

// createProfile saves a profile, the default one when name is empty.
func (c *runner) createProfile(t *testing.T, name, endpoint, credentials string) {
	t.Helper()
	args := []string{"profile", "create", "--endpoint", endpoint, "--credentials", credentials}
	if name != "" {
		args = append(args, name)
	}
	if r := c.run(t, args...); r.code != 0 {
		t.Fatalf("creating profile %q: %+v", name, r)
	}
}

// api starts a server that answers every request with handler, and returns the
// endpoint of a profile that points at it.
func api(t *testing.T, handler http.HandlerFunc) string {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return strings.TrimPrefix(srv.URL, "http://")
}

func answer(status int, body any) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	}
}

func (r result) mustSucceed(t *testing.T) {
	t.Helper()
	if r.code != 0 {
		t.Fatalf("exit code %d, want 0: %+v", r.code, r)
	}
}

func (r result) mustFail(t *testing.T) {
	t.Helper()
	if r.code == 0 {
		t.Fatalf("exit code 0, want a failure: %+v", r)
	}
}

func contains(t *testing.T, out string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(out, w) {
			t.Errorf("output lacks %q:\n%s", w, out)
		}
	}
}

func lacks(t *testing.T, out string, unwanted ...string) {
	t.Helper()
	for _, w := range unwanted {
		if strings.Contains(strings.ToLower(out), strings.ToLower(w)) {
			t.Errorf("output contains %q:\n%s", w, out)
		}
	}
}

func writeFile(t *testing.T, path, content string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestUnknownSubcommandFails(t *testing.T) {
	c := newCLI(t)
	tests := []struct {
		args []string
		want string
	}{
		{[]string{"files", "proces"}, `there's no "proces" command. Did you mean sc files process?`},
		{[]string{"files", "proces", "a.txt"}, `there's no "proces" command. Did you mean sc files process?`},
		// the flags of the command that was meant must not hide the typo
		{[]string{"files", "proces", "--concurrency", "4", "a.txt"}, `there's no "proces" command. Did you mean sc files process?`},
		{[]string{"files", "delet-trace", "id"}, `Did you mean sc files delete-trace?`},
		{[]string{"files", "delet", "id"}, `Did you mean sc files delete?`},
		{[]string{"files", "nothing-like-it"}, `there's no "nothing-like-it" command. To see every command, run sc files --help.`},
		{[]string{"profile", "creat"}, `Did you mean sc profile create?`},
		{[]string{"auth-token", "retreive", "id"}, `Did you mean sc auth-token retrieve?`},
		{[]string{"completion", "bsh"}, `Did you mean sc completion bash?`},
		{[]string{"pin"}, `there's no "pin" command. Did you mean sc ping?`},
		{[]string{"file", "process"}, `Did you mean sc files?`},
	}
	for _, tc := range tests {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			r := c.run(t, tc.args...)
			r.mustFail(t)
			contains(t, r.stderr, tc.want)
			lacks(t, r.stdout+r.stderr, "usage:", "unknown flag")
			if n := strings.Count(r.stderr, "there's no"); n != 1 {
				t.Errorf("error printed %d times, want once:\n%s", n, r.stderr)
			}
		})
	}
}

func TestCommandGroupsStillPrintHelp(t *testing.T) {
	c := newCLI(t)
	for _, args := range [][]string{{}, {"files"}, {"files", "help"}, {"files", "--help"}, {"profile"}, {"auth-token"}, {"completion"}} {
		r := c.run(t, args...)
		r.mustSucceed(t)
		if len(args) > 0 {
			contains(t, r.stdout, "Available Commands:")
		}
		if regexp.MustCompile(`(?m)^  sc.* \[flags\]$`).MatchString(r.stdout) {
			t.Errorf("sc %s offers a usage that does nothing:\n%s", strings.Join(args, " "), r.stdout)
		}
	}

	// a bad flag with no subcommand is still a flag error
	r := c.run(t, "files", "--nope")
	r.mustFail(t)
	contains(t, r.stderr, "Error: unknown flag: --nope. To see every option, run sc files --help.")
	r = c.run(t, "files", "process", "a.txt", "--nope")
	r.mustFail(t)
	contains(t, r.stderr, "Error: unknown flag: --nope. To see every option, run sc files process --help.")
}

func TestPing(t *testing.T) {
	c := newCLI(t)
	endpoint := testutil.StartServer().Endpoint
	c.createProfile(t, "", endpoint, "key:secret")
	c.createProfile(t, "wrong", endpoint, "key:not-the-secret")

	r := c.run(t, "ping")
	r.mustSucceed(t)
	contains(t, r.stdout, "✔ Connected to "+endpoint+" in ")

	r = c.run(t, "-p", "wrong", "ping")
	r.mustFail(t)
	contains(t, r.stderr, "Scanii didn't accept this API key", "sc profile create wrong")
	lacks(t, r.stdout, "successful")
}

func TestPingFailsOnAnyOtherStatus(t *testing.T) {
	c := newCLI(t)
	c.createProfile(t, "", api(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Scanii-Request-Id", "req_1")
		w.WriteHeader(http.StatusServiceUnavailable)
	}), "key:secret")

	r := c.run(t, "ping")
	r.mustFail(t)
	contains(t, r.stderr, "503", "req_1")
	lacks(t, r.stdout, "successful")
}

func TestProfileCreateWithoutAName(t *testing.T) {
	c := newCLI(t)
	c.run(t, "profile", "create", "--endpoint", "api-us1.scanii.com", "--credentials", "mykey:mysecret").mustSucceed(t)
	r := c.run(t, "profile", "list", "default")
	r.mustSucceed(t)
	contains(t, r.stdout, "api-us1.scanii.com", "mykey")
}

func TestProfileCreateRejectsEmptyAndTraversalNames(t *testing.T) {
	c := newCLI(t)
	for _, name := range []string{"", "../outside"} {
		r := c.run(t, "profile", "create", name, "--endpoint", "api-us1.scanii.com", "--credentials", "key:secret")
		r.mustFail(t)
		contains(t, r.stderr, "profile names can't")
	}

	for _, path := range []string{
		filepath.Join(c.home, ".config", "scanii-cli", ".json"),
		filepath.Join(c.home, ".config", "outside.json"),
	} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("invalid profile created %q: %v", path, err)
		}
	}
}

func TestOddProfileNamesCanStillBeListedAndDeleted(t *testing.T) {
	c := newCLI(t)
	c.createProfile(t, "", "api-us1.scanii.com", "key:secret")
	c.createProfile(t, "qa team", "api-eu1.scanii.com", "key:secret")

	r := c.run(t, "profile", "list")
	r.mustSucceed(t)
	contains(t, r.stdout, "sc -p 'qa team' ping")

	r = c.run(t, "-p", "missing name", "ping")
	r.mustFail(t)
	contains(t, r.stderr, "sc profile create 'missing name'")

	r = c.run(t, "profile", "list", "qa team")
	r.mustSucceed(t)
	contains(t, r.stdout, "qa team", "api-eu1.scanii.com")

	r = c.run(t, "profile", "delete", "qa team")
	r.mustSucceed(t)
	r = c.run(t, "profile", "list", "qa team")
	r.mustFail(t)
}

func TestLegacyProfileNamesCanStillBeLoadedListedAndDeleted(t *testing.T) {
	c := newCLI(t)
	names := []string{"", ".", ".."}
	if runtime.GOOS != "windows" {
		names = append(names, `odd\name`)
	}
	profileDir := filepath.Join(c.home, ".config", "scanii-cli")
	for _, name := range names {
		writeFile(t, filepath.Join(profileDir, name+".json"),
			`{"endpoint":"api-us1.scanii.com","credentials":"key:secret"}`)
	}

	r := c.run(t, "profile", "list")
	r.mustSucceed(t)
	contains(t, r.stdout, "Profiles", "us1, Virginia, United States")
	for _, name := range names {
		r = c.run(t, "profile", "list", name)
		r.mustSucceed(t)
		r = c.run(t, "profile", "delete", name)
		r.mustSucceed(t)
		if _, err := os.Stat(filepath.Join(profileDir, name+".json")); !os.IsNotExist(err) {
			t.Errorf("legacy profile %q was not deleted: %v", name, err)
		}
	}
}

func TestLeadingHyphenProfileHintsAreCopyable(t *testing.T) {
	c := newCLI(t)
	endpoint := testutil.StartServer().Endpoint
	r := c.run(t, "--profile=-qa", "ping")
	r.mustFail(t)
	contains(t, r.stderr, "sc profile create -- -qa")

	r = c.run(t, "profile", "create", "--", "-qa")
	r.mustFail(t)
	contains(t, r.stderr, "this asks questions", "sc profile create --endpoint api-us1.scanii.com --credentials KEY:SECRET -- -qa")

	c.createProfile(t, "", endpoint, "key:secret")
	r = c.run(t, "profile", "create", "--endpoint", endpoint, "--credentials", "key:secret", "--", "-qa")
	r.mustSucceed(t)
	r = c.run(t, "profile", "list")
	r.mustSucceed(t)
	contains(t, r.stdout, "sc --profile=-qa ping")
	c.run(t, "--profile=-qa", "ping").mustSucceed(t)
}

func TestProfileListReportsNullProfileWithoutPanicking(t *testing.T) {
	c := newCLI(t)
	writeFile(t, filepath.Join(c.home, ".config", "scanii-cli", "broken.json"), "null")

	r := c.run(t, "profile", "list")
	r.mustSucceed(t)
	contains(t, r.stdout, "can't read the broken profile: profile file contains null")
	lacks(t, r.stdout+r.stderr, "panic", "goroutine")
}

func TestGopsAgentIsNotStartedByDefault(t *testing.T) {
	c := newCLI(t)
	r := c.run(t, "ping")
	r.mustFail(t)
	if _, err := os.Stat(filepath.Join(c.home, "gops")); !os.IsNotExist(err) {
		t.Errorf("gops agent config directory exists: %v", err)
	}
}

func TestProfileListHidesTheSecret(t *testing.T) {
	c := newCLI(t)
	c.createProfile(t, "", "api-us1.scanii.com", "mykey:mysecret:with-colon")
	for _, args := range [][]string{{"profile", "list"}, {"profile", "list", "default"}, {"-v", "profile", "list", "default"}} {
		r := c.run(t, args...)
		r.mustSucceed(t)
		contains(t, r.stdout, "mykey")
		lacks(t, r.stdout+r.stderr, "mysecret", "with-colon")
	}
}

func TestProfileList(t *testing.T) {
	c := newCLI(t)
	const long = "7c1e0a5b9f3d4e62a8b7c6d5e4f3d264"
	list := func() string {
		r := c.run(t, "profile", "list")
		r.mustSucceed(t)
		return r.stdout
	}

	c.createProfile(t, "local-2", "localhost:8081", "key:secret")
	c.createProfile(t, "local", "localhost:4000", "key:secret")
	same(t, list(), `

Profiles
    Name      Region           API key
  ────────────────────────────────────
    local     localhost:4000   key
    local-2   localhost:8081   key

You have no default profile yet. To pick one, run sc profile select.
`)

	c.createProfile(t, "", "api-us1.scanii.com", long+":secret")
	c.createProfile(t, "ca1", "api-ca1.scanii.com", long+":secret")
	c.createProfile(t, "proxy", "scanii.example.com", "sck_ExampleExamplex9Tz:secret")
	same(t, list(), `

Profiles
    Name      Region                         API key
  ────────────────────────────────────────────────────────
  * default   us1, Virginia, United States   7c1e…d264
    ca1       ca1, Montreal, Canada          7c1e…d264
    local     localhost:4000                 key
    local-2   localhost:8081                 key
    proxy     scanii.example.com             sck_Exam…x9Tz

default is used unless you add -p NAME, as in sc -p ca1 ping.
To see a full key, run sc profile list NAME.
`)
	r := c.run(t, "profile", "list", "default")
	r.mustSucceed(t)
	contains(t, r.stdout, long, "api-us1.scanii.com")
	r = c.run(t, "profile", "list", "--json")
	r.mustSucceed(t)
	contains(t, r.stdout, long, "api-us1.scanii.com", "sck_ExampleExamplex9Tz")
}

const malwareContent = "38DCC0C9-7FB6-4D0D-9C37-288A380C6BB9"

func TestAsyncOnlySaysSubmitted(t *testing.T) {
	c := newCLI(t)
	endpoint := testutil.StartServer().Endpoint
	c.createProfile(t, "", endpoint, "key:secret")
	c.createProfile(t, "staging", endpoint, "key:secret")
	malware := writeFile(t, filepath.Join(c.home, "in", "malware"), malwareContent)
	writeFile(t, filepath.Join(c.home, "in", "clean.txt"), "hello")

	id := regexp.MustCompile(`To get it, run:\n  sc files retrieve (\S+)\n`)
	r := c.run(t, "files", "async", malware)
	r.mustSucceed(t)
	lacks(t, r.stdout+r.stderr, "finding", "analyz", ": none", "clean\n")
	m := id.FindStringSubmatch(r.stdout)
	if m == nil {
		t.Fatalf("no id in output:\n%s", r.stdout)
	}
	contains(t, r.stdout, "✔ Sent "+malware+". The result isn't ready yet.")

	r = c.run(t, "-p", "staging", "files", "async", malware)
	r.mustSucceed(t)
	contains(t, r.stdout, "sc -p staging files retrieve ")

	r = c.run(t, "files", "async", filepath.Dir(malware))
	r.mustSucceed(t)
	lacks(t, r.stdout+r.stderr, "finding", "analyz")
	contains(t, r.stdout, "✔ Sent 2 files. The results aren't ready yet.", "To get one, run:\n  sc files retrieve ID\n")
	// each id is there to retrieve the result with
	row := regexp.MustCompile(`(?m)^  (\S+)  ` + regexp.QuoteMeta(malware) + `\s*$`).FindStringSubmatch(r.stdout)
	if row == nil {
		t.Fatalf("no id for %s in output:\n%s", malware, r.stdout)
	}
	r = c.run(t, "files", "retrieve", "--wait", "10", row[1])
	r.mustSucceed(t)
	contains(t, r.stdout, "content.malicious.local-test-file")
}

// an archive is one path but several files, each with its own result
func TestAsyncArchiveListsEveryID(t *testing.T) {
	c := newCLI(t)
	c.createProfile(t, "", testutil.StartServer().Endpoint, "key:secret")

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, name := range []string{"one.txt", "two.txt"} {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	archive := writeFile(t, filepath.Join(c.home, "a.zip"), buf.String())

	r := c.run(t, "files", "async", "--archive-password", "x", archive)
	r.mustSucceed(t)
	contains(t, r.stdout, "✔ Sent 2 files. The results aren't ready yet.", "a.zip!one.txt", "a.zip!two.txt", "sc files retrieve ID")
}

func TestAsyncReportsFailures(t *testing.T) {
	c := newCLI(t)
	c.createProfile(t, "", api(t, answer(http.StatusRequestEntityTooLarge, map[string]string{"error": "File is too large"})), "key:secret")
	r := c.run(t, "files", "async", writeFile(t, filepath.Join(c.home, "a.txt"), "hello"))
	r.mustFail(t)
	contains(t, r.stdout, "FAILED  ", "File is too large")
	lacks(t, r.stdout+r.stderr, "finding", "files retrieve")
}

// Whatever is missing from a response that claims success, the file must not
// come out as clean, and sc must not crash.
func TestIncompleteResponsesAreNeverClean(t *testing.T) {
	const pending = "The result isn't ready yet. To wait for it, run:\n  sc files retrieve --wait 30 abc"
	noScan := "did not return a scan result"
	noID := "did not return an ID"
	tests := []struct {
		name     string
		command  string
		status   int
		body     string
		wantFail bool
		want     string
	}{
		{"process, only an id", "process", 201, `{"id":"abc"}`, true, noScan},
		{"process, null findings", "process", 201, `{"id":"abc","checksum":"1","findings":null,"error":""}`, true, noScan},
		{"process, no checksum", "process", 201, `{"id":"abc","findings":[]}`, true, noScan},
		{"process, an error", "process", 201, `{"id":"abc","error":"could not scan it"}`, true, "could not scan it"},
		{"process, no id", "process", 201, `{}`, true, noID},
		{"process, no body", "process", 201, ``, true, noID},
		{"async, no id", "async", 202, `{}`, true, noID},
		{"async, empty id", "async", 202, `{"id":""}`, true, noID},
		{"async, no body", "async", 202, ``, true, noID},
		{"retrieve, still running", "retrieve", 200, `{"id":"abc"}`, false, pending},
		{"retrieve, null findings", "retrieve", 200, `{"id":"abc","checksum":"1","findings":null}`, false, pending},
		{"retrieve, an error", "retrieve", 200, `{"id":"abc","error":"could not scan it"}`, true, "could not scan it"},
		{"retrieve, no id", "retrieve", 200, `{}`, true, noID},
		{"retrieve, no body", "retrieve", 200, ``, true, noID},
		{"fetch, no id", "fetch", 202, `{}`, true, noID},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := newCLI(t)
			c.createProfile(t, "", api(t, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}), "key:secret")

			r := c.run(t, "files", tc.command, writeFile(t, filepath.Join(c.home, "a.txt"), "hello"))
			if tc.command == "retrieve" {
				r = c.run(t, "files", "retrieve", "abc")
			}
			if (r.code != 0) != tc.wantFail {
				t.Errorf("exit code %d, want a failure: %t", r.code, tc.wantFail)
			}
			contains(t, r.stdout+r.stderr, tc.want)
			lacks(t, r.stdout+r.stderr, "no findings", "panic")
		})
	}
}

func TestRetrieveWaitStopsWhenTheKeyIsRefused(t *testing.T) {
	c := newCLI(t)
	var requests atomic.Int32
	c.createProfile(t, "", api(t, func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusUnauthorized)
	}), "key:secret")
	r := c.run(t, "files", "retrieve", "--wait", "5", "abc")
	r.mustFail(t)
	contains(t, r.stderr, "Scanii didn't accept this API key")
	if n := requests.Load(); n != 1 {
		t.Errorf("%d requests, want 1", n)
	}
}

func TestFetchHintKeepsTheProfile(t *testing.T) {
	c := newCLI(t)
	endpoint := testutil.StartServer().Endpoint
	c.createProfile(t, "staging", endpoint, "key:secret")
	r := c.run(t, "-p", "staging", "files", "fetch", "http://"+endpoint+"/static/samples/malware")
	r.mustSucceed(t)
	contains(t, r.stdout, "sc -p staging files retrieve ")
}

func TestDeleteUnknownIDPrintsOnlyTheError(t *testing.T) {
	c := newCLI(t)
	c.createProfile(t, "", testutil.StartServer().Endpoint, "key:secret")

	r := c.run(t, "files", "delete", "nope")
	r.mustFail(t)
	if want := "Error: failed to delete processing result nope, status code 404\n"; r.stderr != want {
		t.Errorf("stderr %q, want %q", r.stderr, want)
	}
	lacks(t, r.stdout, "nope", "✔")

	r = c.run(t, "-v", "files", "delete", "nope")
	r.mustFail(t)
	contains(t, r.stdout, "failed to delete processing result")
}
