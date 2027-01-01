package main

import (
	"crypto/sha1" // #nosec G505 -- what the API returns
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/uvasoftware/scanii-cli/internal/testutil"
)

// steady replaces what changes from run to run.
func steady(out, endpoint string) string {
	out = strings.ReplaceAll(out, endpoint, "ENDPOINT")
	out = regexp.MustCompile(`\b[0-9a-f]{32}\b`).ReplaceAllString(out, "RESULT_ID")
	out = regexp.MustCompile(`req_\w+`).ReplaceAllString(out, "REQUEST_ID")
	out = regexp.MustCompile(` in [\d.]+ (μs|ms|s)\b`).ReplaceAllString(out, " in TIME")
	out = regexp.MustCompile(`[A-Z][a-z]{2} \d{1,2}, \d{4}`).ReplaceAllString(out, "DATE")
	out = regexp.MustCompile(`DATE, [\d:]+ [AP]M \S+`).ReplaceAllString(out, "DATE, HOUR")
	// a column of dates is narrower in the first days of a month
	out = regexp.MustCompile(`(Last used|DATE) +(Detects|Malware)`).ReplaceAllString(out, "$1  $2")
	return strings.ReplaceAll(out, `\`, "/")
}

func same(t *testing.T, got, want string) {
	t.Helper()
	if want = strings.TrimPrefix(want, "\n"); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// samples writes a file with malware, a clean one and an empty one, and returns
// a runner in the folder above them.
func samples(t *testing.T) (*runner, string) {
	t.Helper()
	c := newCLI(t)
	endpoint := testutil.StartServer().Endpoint
	c.createProfile(t, "", endpoint, "key:secret")
	writeFile(t, filepath.Join(c.home, "uploads", "quarantine", "sample.txt"), malwareContent)
	writeFile(t, filepath.Join(c.home, "uploads", "invoice.txt"), "hello")
	writeFile(t, filepath.Join(c.home, "uploads", "nothing.txt"), "")
	return c, endpoint
}

// The output of every redesigned command, piped: no color, no progress bar, and
// the words carry the meaning on their own.
func TestPipedOutput(t *testing.T) {
	c, endpoint := samples(t)
	tests := []struct {
		args []string
		want string
	}{
		{[]string{"files", "process", "uploads/quarantine/sample.txt"}, `
sc: ENDPOINT, API key key

FINDINGS  uploads/quarantine/sample.txt
          content.malicious.local-test-file

  ID       RESULT_ID
  Type     text/plain
  Size     36 B
  SHA-1    7da9d3b0c68b1d0543acb65af4220a4745607557

1 file scanned in TIME
`},
		{[]string{"files", "process", "uploads/invoice.txt"}, `
sc: ENDPOINT, API key key

NO FINDINGS  uploads/invoice.txt

  ID       RESULT_ID
  Type     text/plain
  Size     5 B
  SHA-1    aaf4c61ddcc5e8a2dabede0f3b482cd9aea9434d

1 file scanned in TIME
`},
		{[]string{"files", "process", "uploads"}, `
sc: ENDPOINT, API key key

FINDINGS  uploads/quarantine/sample.txt
          content.malicious.local-test-file
          ID RESULT_ID

2 files in TIME (41 B)
  1  with findings
  1  no findings
  1  empty, not scanned
`},
		{[]string{"files", "process", "uploads/nothing.txt"}, `
sc: ENDPOINT, API key key

uploads/nothing.txt is empty, so it wasn't sent.
`},
		{[]string{"files", "async", "uploads/invoice.txt"}, `
sc: ENDPOINT, API key key

✔ Sent uploads/invoice.txt. The result isn't ready yet.

To get it, run:
  sc files retrieve RESULT_ID
`},
		{[]string{"files", "async", "uploads"}, `
sc: ENDPOINT, API key key

✔ Sent 2 files. The results aren't ready yet.
  1  empty, not sent

  RESULT_ID  uploads/invoice.txt
  RESULT_ID  uploads/quarantine/sample.txt

To get one, run:
  sc files retrieve ID
`},
		{[]string{"files", "fetch", "http://" + endpoint + "/static/samples/malware"}, `
sc: ENDPOINT, API key key

✔ Sent http://ENDPOINT/static/samples/malware. The result isn't ready yet.

To get it, run:
  sc files retrieve RESULT_ID
`},
		{[]string{"files", "fetch", "--wait", "10", "http://" + endpoint + "/static/samples/malware"}, `
sc: ENDPOINT, API key key

FINDINGS  http://ENDPOINT/static/samples/malware
          content.malicious.local-test-file

  ID        RESULT_ID
  Scanned   DATE, HOUR
  Type      text/plain
  Size      36 B
  SHA-1     7da9d3b0c68b1d0543acb65af4220a4745607557
`},
		{[]string{"profile", "list"}, `

Profiles
    Name      Region            API key
  ─────────────────────────────────────
  * default   ENDPOINT   key
`},
		{[]string{"profile", "list", "default"}, `

default
  Endpoint  ENDPOINT
  API key   key (secret hidden)
  Created   DATE, HOUR
`},
		{[]string{"profile", "create", "staging", "--endpoint", "api-us1.scanii.com", "--credentials", "mykey:mysecret"}, `
✔ Saved as the staging profile. The API key wasn't checked.

To check it, run sc -p staging ping.
To use it without -p: sc profile select staging
`},
		{[]string{"profile", "create", "--endpoint", endpoint, "--credentials", "key:secret"}, `
✔ Saved as your default profile. The API key wasn't checked.

To check it, run sc ping.
`},
		{[]string{"auth-token", "create"}, `
sc: ENDPOINT, API key key

✔ Token created

  ID        RESULT_ID
  Created   DATE, HOUR
  Expires   DATE, HOUR
`},
		{[]string{"ping"}, `
sc: ENDPOINT, API key key
✔ Connected to ENDPOINT in TIME
`},
		{[]string{"account"}, `
sc: ENDPOINT, API key key

ACME Inc.
  Credits    42,000 of 100,000 left
  Created    DATE

API keys
  Key  Active  Last used  Detects
  key  Yes     DATE  Malware, unsafe language, unsafe images

Users
  Email            Last sign-in
  bob@example.com  Never
`},
		{nil, `
sc: Scanii from your terminal

Set up
  login              Sign in with your browser, without an API key
  logout             Sign out
  profile            Save API keys and pick your default profile
  ping               Check your connection and API key
  account            See your account, API keys and users

Scan
  files process      Scan a file or folder and wait for the results
  files async        Send a file or folder and get the results later
  files fetch        Scan a file from a link
  files retrieve     Get a result

Build and test
  server             Run a Scanii emulator on this computer, no account needed
  auth-token         Create a short-lived token

Try it: sc files process invoice.pdf
sc <command> --help shows every option
`},
	}
	for _, tc := range tests {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			r := c.run(t, tc.args...)
			r.mustSucceed(t)
			same(t, steady(r.stdout, endpoint), tc.want)
			if r.stderr != "" {
				t.Errorf("unexpected stderr: %q", r.stderr)
			}
		})
	}
}

func TestFolderWithFailures(t *testing.T) {
	c := newCLI(t)
	endpoint := api(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Scanii-Request-Id", "req_1")
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		_, _ = w.Write([]byte(`{"error":"File is too large\u001b[2K"}`))
	})
	c.createProfile(t, "", endpoint, "key:secret")
	writeFile(t, filepath.Join(c.home, "uploads", "huge.iso"), "hello")

	r := c.run(t, "files", "process", "uploads")
	r.mustFail(t)
	same(t, steady(r.stdout, endpoint), `
sc: ENDPOINT, API key key

FAILED  uploads/huge.iso
        File is too large?[2K (request ID REQUEST_ID)

1 file in TIME (5 B)
  1  failed
`)
	// the report says it all, a second error would only repeat it
	if r.stderr != "" {
		t.Errorf("unexpected stderr: %q", r.stderr)
	}

	for i := range maxListed + 5 {
		writeFile(t, filepath.Join(c.home, "uploads", strings.Repeat("a", i+1)), "hello")
	}
	r = c.run(t, "files", "process", "uploads")
	r.mustFail(t)
	contains(t, r.stdout, "And 6 more that failed.", "  31  failed")
	if n := strings.Count(r.stdout, "FAILED  "); n != maxListed {
		t.Errorf("%d failures listed, want %d", n, maxListed)
	}
}

const maxListed = 25

func TestErrorsSayWhatToDo(t *testing.T) {
	c := newCLI(t)
	c.createProfile(t, "down", "localhost:1", "key:secret")
	c.createProfile(t, "up", testutil.StartServer().Endpoint, "key:secret")
	tests := []struct {
		args []string
		want string
	}{
		{[]string{"ping"}, "you have no default profile yet. To pick one, run sc profile select."},
		{[]string{"-p", "staging", "ping"}, `there's no "staging" profile. To create it, run sc profile create staging.`},
		{[]string{"-p", "down", "ping"}, "To start the emulator, run sc server."},
		{[]string{"files", "process"}, "which file or folder? For example: sc files process invoice.pdf"},
		{[]string{"files", "async"}, "which file or folder? For example: sc files async invoice.pdf"},
		{[]string{"-p", "up", "files", "process", "a", "b"}, "there's no file or folder at a."},
		{[]string{"-p", "up", "files", "process", "nope.pdf"}, "there's no file or folder at nope.pdf."},
		{[]string{"files", "fetch"}, "which link? For example: sc files fetch https://example.com/invoice.pdf"},
		{[]string{"files", "retrieve"}, "which result? For example: sc files retrieve RESULT_ID"},
		{[]string{"auth-token", "delete"}, "which token? For example: sc auth-token delete TOKEN_ID"},
		{[]string{"profile", "delete"}, "which profile? For example: sc profile delete staging"},
		{[]string{"profile", "delete", "nope"}, `there's no "nope" profile. To see the ones you have, run sc profile list.`},
	}
	for _, tc := range tests {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			r := c.run(t, tc.args...)
			r.mustFail(t)
			contains(t, r.stderr, "Error: ", tc.want)
			lacks(t, r.stdout+r.stderr, "usage:", "--help", "global flags")
			if strings.Count(r.stderr, "\n") != 1 {
				t.Errorf("want one line, got %q", r.stderr)
			}
		})
	}
}

func TestSetupNeedsATerminal(t *testing.T) {
	c := newCLI(t)
	for _, tc := range []struct{ name, command string }{
		{"", "sc profile create"},
		{"staging", "sc profile create staging"},
	} {
		r := c.runWithInput(t, "key:topsecret\n1\n", strings.Fields("profile create "+tc.name)...)
		r.mustFail(t)
		same(t, r.stderr, `
Error: this asks questions, and there's no terminal to ask them in. To save a key without questions, run:
  `+tc.command+` --endpoint api-us1.scanii.com --credentials KEY:SECRET
`)
		if r.stdout != "" {
			t.Errorf("unexpected stdout: %q", r.stdout)
		}
	}
	r := c.run(t, "profile", "list")
	r.mustSucceed(t)
	same(t, r.stdout, "\n\nThere are no profiles yet. To add your API key, run sc profile create.\n")
}

func TestRetrieveOutput(t *testing.T) {
	c := newCLI(t)
	endpoint := api(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Scanii-Request-Id", "req_1")
		switch path.Base(r.URL.Path) {
		case "found":
			_, _ = w.Write([]byte(`{"id":"found","checksum":"abc","content_type":"text/plain; charset=utf-8","content_length":36,` +
				`"creation_date":"2026-08-08T13:07:46Z","findings":["one","two\u001b[2K"],"metadata":{"ticket":"42","env":"production"}}`))
		case "failed":
			_, _ = w.Write([]byte(`{"id":"failed","error":"could not scan it"}`))
		case "broken":
			w.WriteHeader(http.StatusInternalServerError)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	c.createProfile(t, "", endpoint, "key:secret")
	c.createProfile(t, "staging", endpoint, "key:secret")
	const header = "sc: ENDPOINT, API key key\n"

	for _, tc := range []struct {
		args           string
		stdout, stderr string
	}{
		{"files retrieve found", header + `
FINDINGS
          one
          two?[2K

  ID        found
  Scanned   DATE, HOUR
  Type      text/plain
  Size      36 B
  SHA-1     abc
  Metadata  env=production, ticket=42
`, ""},
		{"files retrieve failed", header + `
FAILED
        could not scan it
`, ""},
		{"files retrieve nope", header, `Error: there's no result for this ID yet. If you just sent the file, wait for it with:
  sc files retrieve --wait 30 nope

If you sent it a while ago, check the ID and that you're using the same region.
`},
		{"-p staging files retrieve --wait 1 nope", header, `Error: there's still no result after 1 second. To keep waiting, run:
  sc -p staging files retrieve --wait 30 nope

If you sent it a while ago, check the ID and that you're using the same region.
`},
		{"files retrieve broken", header, "Error: Scanii answered with an error, status 500 (request ID REQUEST_ID)\n"},
		{"files retrieve --wait 1 broken", header, `Error: there's still no result after 1 second. To keep waiting, run:
  sc files retrieve --wait 30 broken

The last answer was: Scanii answered with an error, status 500 (request ID REQUEST_ID)
`},
		{"files trace nope", header, "Error: there's no trace for this ID. Check the ID and that you're using the same region.\n"},
	} {
		t.Run(tc.args, func(t *testing.T) {
			r := c.run(t, strings.Fields(tc.args)...)
			if failed := r.code != 0; failed != (tc.args != "files retrieve found") {
				t.Errorf("exit code %d", r.code)
			}
			same(t, steady(r.stdout, endpoint), tc.stdout)
			same(t, steady(r.stderr, endpoint), tc.stderr)
		})
	}
}

// the ID is only ever shown once, so a wait that fails must not lose it
func TestFetchWaitKeepsTheID(t *testing.T) {
	c := newCLI(t)
	endpoint := api(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"id":"abc"}`))
			return
		}
		w.WriteHeader(http.StatusForbidden)
	})
	c.createProfile(t, "", endpoint, "key:secret")
	r := c.run(t, "files", "fetch", "--wait", "5", "https://example.com/a.pdf")
	r.mustFail(t)
	contains(t, r.stdout, "✔ Sent https://example.com/a.pdf.", "sc files retrieve abc\n")
	contains(t, r.stderr, "status 403")
}

func TestAsyncFolderWithFailures(t *testing.T) {
	c := newCLI(t)
	endpoint := api(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("X-Scanii-Request-Id", "req_1")
		if strings.Contains(string(body), "huge") {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			_, _ = w.Write([]byte(`{"error":"File is too large"}`))
			return
		}
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"id":"abc"}`))
	})
	c.createProfile(t, "", endpoint, "key:secret")
	writeFile(t, filepath.Join(c.home, "uploads", "huge.iso"), "huge")
	const failed = `
FAILED  uploads/huge.iso
        File is too large (request ID REQUEST_ID)

`
	r := c.run(t, "files", "async", "uploads")
	r.mustFail(t)
	same(t, steady(r.stdout, endpoint), "sc: ENDPOINT, API key key\n"+failed+"Sent 0 of 1 file.\n")

	writeFile(t, filepath.Join(c.home, "uploads", "invoice.pdf"), "hello")
	r = c.run(t, "files", "async", "uploads")
	r.mustFail(t)
	same(t, steady(r.stdout, endpoint), "sc: ENDPOINT, API key key\n"+failed+`✔ Sent 1 of 2 files. The result isn't ready yet.

  abc  uploads/invoice.pdf

To get one, run:
  sc files retrieve ID
`)
	if r.stderr != "" {
		t.Errorf("unexpected stderr: %q", r.stderr)
	}
}

func TestPerfOutput(t *testing.T) {
	c, endpoint := samples(t)
	// every value is a measurement
	perf := func(out string) string {
		out = regexp.MustCompile(`(?m)^(  [A-Z][\w -]*?\s{2,})(?:[\d.]+ (?:μs|ms|s)|n/a)$`).ReplaceAllString(out, "${1}TIME")
		return steady(regexp.MustCompile(`(Request ID\s+)\S+`).ReplaceAllString(out, "${1}REQUEST_ID"), endpoint)
	}
	const phases = `  DNS                  TIME
  TCP connect          TIME
  TLS handshake        TIME
  Request transfer     TIME
  Server processing    TIME
  Response transfer    TIME
  Total                TIME
`
	r := c.run(t, "files", "process", "--perf", "uploads/invoice.txt")
	r.mustSucceed(t)
	_, out, _ := strings.Cut(perf(r.stdout), "9434d\n")
	overhead := "  Client overhead      TIME\n"
	if runtime.GOOS == "windows" && !strings.Contains(out, overhead) {
		// its clock can measure none, and then there is no line
		overhead = ""
	}
	same(t, out, `

Performance
  Request ID           REQUEST_ID
`+phases+overhead+`  Connection           new

1 file scanned in TIME
`)

	r = c.run(t, "files", "process", "--perf", "-c", "1", "uploads")
	r.mustSucceed(t)
	_, out, _ = strings.Cut(perf(r.stdout), "empty, not scanned\n")
	same(t, out, `

Performance (mean of 2 requests)
`+phases+`  Connections          1 of 2 reused
`)
}

func TestTraceOutput(t *testing.T) {
	c, endpoint := samples(t)
	r := c.run(t, "files", "process", "uploads/invoice.txt")
	id := regexp.MustCompile(`ID +(\w{32})`).FindStringSubmatch(r.stdout)
	if id == nil {
		t.Fatalf("no id in %+v", r)
	}
	r = c.run(t, "files", "trace", id[1])
	r.mustSucceed(t)
	out := steady(r.stdout, endpoint)
	contains(t, out, "\n\nWhat happened to RESULT_ID\n  When ", "\n  DATE, HOUR  ")
}

func TestVersionOutput(t *testing.T) {
	r := newCLI(t).run(t, "version")
	r.mustSucceed(t)
	if !regexp.MustCompile(`^sc: \S+(, built [A-Z][a-z]{2} \d+, \d{4})?\n   https://www\.scanii\.com\n\nBuild\n  Go +go1\S+.*\n  GOOS +\w+\n  GOARCH +\w+\n`).MatchString(r.stdout) {
		t.Errorf("got:\n%s", r.stdout)
	}
}

func TestTokenErrors(t *testing.T) {
	c := newCLI(t)
	var status atomic.Int32
	status.Store(http.StatusInternalServerError)
	endpoint := api(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Scanii-Request-Id", "req_1")
		w.WriteHeader(int(status.Load()))
	})
	c.createProfile(t, "", endpoint, "key:secret")

	r := c.run(t, "auth-token", "delete", "abc")
	r.mustFail(t)
	same(t, steady(r.stdout, endpoint), "sc: ENDPOINT, API key key\n")
	same(t, steady(r.stderr, endpoint), `
Error: Scanii couldn't delete this token, so it may still work until it expires. Try again.
       (status 500, request ID REQUEST_ID)
`)

	status.Store(http.StatusNotFound)
	for _, command := range []string{"delete", "retrieve"} {
		r = c.run(t, "auth-token", command, "abc")
		r.mustFail(t)
		same(t, r.stderr, "Error: there's no token with this ID. It may have expired, or been deleted already.\n")
	}
}

// refusing answers like the API does to a key it knows but does not accept, once
// it scanned some files.
func refusing(t *testing.T, accepted int32, reason string) (endpoint string, requests *atomic.Int32) {
	t.Helper()
	requests = &atomic.Int32{}
	return api(t, func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) > accepted {
			w.Header().Set("X-Scanii-Request-Id", "req_1")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"Please accept our apologies but this ` + reason + `"}`))
			return
		}
		if strings.HasSuffix(r.URL.Path, "/async") {
			_, _ = io.Copy(io.Discard, r.Body)
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"id":"abc"}`))
			return
		}
		scanned(w, r)
	}), requests
}

// scanned answers with a result that has findings when the file says "bad".
func scanned(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	_, content, _ := strings.Cut(string(body), "\r\n\r\n")
	content, _, _ = strings.Cut(content, "\r\n")
	findings := "[]"
	if strings.Contains(content, "bad") {
		findings = `["content.malicious.test"]`
	}
	w.WriteHeader(http.StatusCreated)
	_, _ = fmt.Fprintf(w, `{"id":"abc","checksum":"%x","findings":%s}`, sha1.Sum([]byte(content)), findings) // #nosec G401 -- what the API returns
}

const billing = "\nAn account owner can change the plan in Billing on https://www.scanii.com.\n"

func TestOutOfCredits(t *testing.T) {
	const header = "sc: ENDPOINT, API key key\n"
	for _, tc := range []struct {
		name, args     string
		accepted       int32
		stdout, stderr string
	}{
		{"folder", "files process -c 1 uploads", 7, header + `
FINDINGS  uploads/f00.txt
          content.malicious.test
          ID abc


   1  with findings
   6  no findings
  53  not scanned
   1  empty, not scanned
` + billing, "Error: this account is out of credits, so sc stopped. 7 of 60 files were scanned.\n"},
		{"from the start", "files process -c 1 uploads", 0, header + `

  60  not scanned
   1  empty, not scanned
` + billing, "Error: this account is out of credits, so sc stopped. 0 of 60 files were scanned.\n"},
		{"async folder", "files async -c 1 uploads", 1, header + `

   1  sent
  59  not sent
   1  empty, not sent

  abc  uploads/f00.txt

To get one, run:
  sc files retrieve ID
` + billing, "Error: this account is out of credits, so sc stopped. 1 of 60 files was sent.\n"},
		{"file", "files process uploads/f01.txt", 0, header + "\n" + billing, "Error: this account is out of credits, so sc stopped. The file wasn't scanned.\n"},
		{"async file", "files async uploads/f01.txt", 0, header + "\n" + billing, "Error: this account is out of credits, so sc stopped. The file wasn't sent.\n"},
		{"fetch", "files fetch https://example.com/a.pdf", 0, header, "Error: this account is out of credits.\n" + billing},
		{"retrieve", "files retrieve --wait 5 abc", 0, header, "Error: this account is out of credits.\n" + billing},
		{"ping", "ping", 0, header, "Error: this account is out of credits.\n" + billing},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newCLI(t)
			endpoint, requests := refusing(t, tc.accepted, "account is out of credits")
			c.createProfile(t, "", endpoint, "key:secret")
			for i := range 60 {
				content := "good"
				if i == 0 {
					content = "bad"
				}
				writeFile(t, filepath.Join(c.home, "uploads", fmt.Sprintf("f%02d.txt", i)), content)
			}
			writeFile(t, filepath.Join(c.home, "uploads", "empty.txt"), "")

			r := c.run(t, strings.Fields(tc.args)...)
			r.mustFail(t)
			same(t, steady(r.stdout, endpoint), tc.stdout)
			same(t, r.stderr, tc.stderr)
			if got := requests.Load(); got != tc.accepted+1 {
				t.Errorf("sent %d requests, want %d", got, tc.accepted+1)
			}
		})
	}
}

// Whatever was on its way when the credits ran out is waited for and counted.
func TestOutOfCreditsAddsUp(t *testing.T) {
	c := newCLI(t)
	endpoint, requests := refusing(t, 20, "account is out of credits")
	c.createProfile(t, "", endpoint, "key:secret")
	for i := range 200 {
		writeFile(t, filepath.Join(c.home, "uploads", fmt.Sprintf("f%03d.txt", i)), "good")
	}
	r := c.run(t, "files", "process", "-c", "8", "uploads")
	r.mustFail(t)
	same(t, r.stderr, "Error: this account is out of credits, so sc stopped. 20 of 200 files were scanned.\n")
	contains(t, r.stdout, "\n   20  no findings\n  180  not scanned\n")
	if got := requests.Load(); got > 28 {
		t.Errorf("sent %d requests, want the 20 accepted and 8 at most after them", got)
	}
}

// The API answers an inactive key with the same status.
func TestInactiveKeyIsNotOutOfCredits(t *testing.T) {
	c := newCLI(t)
	endpoint, _ := refusing(t, 0, "key is currently inactive")
	c.createProfile(t, "", endpoint, "key:secret")
	writeFile(t, filepath.Join(c.home, "a.txt"), "good")

	for _, args := range []string{"files process a.txt", "files async a.txt", "files fetch https://example.com/a.pdf", "files retrieve abc", "ping", "account"} {
		r := c.run(t, strings.Fields(args)...)
		r.mustFail(t)
		contains(t, r.stdout+r.stderr, "Please accept our apologies but this key is currently inactive", "request ID req_1")
		lacks(t, r.stdout+r.stderr, "credits", "Billing")
	}
}

// The API refuses a key before it reads the file, which cuts a big upload short.
func TestRefusedBeforeTheUploadEnds(t *testing.T) {
	c := newCLI(t)
	endpoint, _ := refusing(t, 0, "account is out of credits")
	c.createProfile(t, "", endpoint, "key:secret")
	writeFile(t, filepath.Join(c.home, "big.bin"), strings.Repeat("x", 32<<20))
	for _, command := range []string{"process", "async"} {
		r := c.run(t, "files", command, "big.bin")
		r.mustFail(t)
		contains(t, r.stderr, "Error: this account is out of credits, so sc stopped.")
		lacks(t, r.stdout+r.stderr, "closed pipe")
	}
}

func TestNothingAnswers(t *testing.T) {
	c := newCLI(t)
	srv := httptest.NewServer(nil)
	endpoint := strings.TrimPrefix(srv.URL, "http://")
	srv.Close()
	c.createProfile(t, "", endpoint, "key:secret")
	writeFile(t, filepath.Join(c.home, "a.txt"), "good")
	for _, args := range []string{"files process a.txt", "files async a.txt", "files fetch https://example.com/a.pdf", "ping"} {
		r := c.run(t, strings.Fields(args)...)
		r.mustFail(t)
		contains(t, r.stdout+r.stderr, "nothing answers at "+endpoint, "sc server")
		lacks(t, r.stdout+r.stderr, "closed pipe")
	}
}

func TestControlCharactersInLogsAndHints(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a file can't have such a name there, and a profile is a file")
	}
	c, endpoint := samples(t)
	const name = "a\x1b[2Jb"
	r := c.run(t, "profile", "create", name, "--endpoint", endpoint, "--credentials", "key:secret")
	r.mustSucceed(t)
	lacks(t, r.stdout+r.stderr, "\x1b")
	contains(t, r.stdout, "sc -p 'a?[2Jb' ping")
	writeFile(t, filepath.Join(c.home, "evil", name+".txt"), "good")
	// the emulator refuses the name, which is as good a reason as any to print it
	r = c.run(t, "-v", "files", "process", "evil")
	lacks(t, r.stdout+r.stderr, "\x1b")
	contains(t, r.stdout, "a?[2Jb.txt")
}

func TestWaitSlowsDown(t *testing.T) {
	c := newCLI(t)
	var requests atomic.Int32
	endpoint := api(t, func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusNotFound)
	})
	c.createProfile(t, "", endpoint, "key:secret")
	start := time.Now()
	c.run(t, "files", "retrieve", "--wait", "2", "abc").mustFail(t)
	if took := time.Since(start); took < 2*time.Second {
		t.Errorf("gave up after %s", took)
	}
	if got := requests.Load(); got < 4 || got > 8 {
		t.Errorf("asked %d times in 2 seconds, want 4 to 8", got)
	}
}
