package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/spf13/cobra"
	"github.com/uvasoftware/scanii-cli/internal/cli"
	"github.com/uvasoftware/scanii-cli/internal/testutil"
)

// steadyJSON replaces what changes from run to run or from machine to machine.
func steadyJSON(out, endpoint string) string {
	out = strings.ReplaceAll(out, `\\`, "/")
	out = strings.ReplaceAll(out, endpoint, "ENDPOINT")
	out = regexp.MustCompile(`\b[0-9a-f]{32}\b`).ReplaceAllString(out, "RESULT_ID")
	out = regexp.MustCompile(`"\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ"`).ReplaceAllString(out, `"DATE"`)
	out = regexp.MustCompile(`"timestamp": "\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d+Z"`).ReplaceAllString(out, `"timestamp": "DATE"`)
	out = regexp.MustCompile(`"(\w+_ms)": (?:[\d.]+|null)`).ReplaceAllString(out, `"$1": "TIME"`)
	return regexp.MustCompile(`"request_id": "[^"]+"`).ReplaceAllString(out, `"request_id": "REQUEST_ID"`)
}

// sameJSON compares a whole document with the one in testdata/json. Scripts rely
// on these shapes: adding a field is fine, but a change to one that is there
// needs a major release.
func sameJSON(t *testing.T, r result, endpoint, golden string) {
	t.Helper()
	d := json.NewDecoder(strings.NewReader(r.stdout))
	var doc map[string]any
	if err := d.Decode(&doc); err != nil {
		t.Fatalf("stdout is not JSON: %s\n%+v", err, r)
	}
	if _, err := d.Token(); err != io.EOF {
		t.Errorf("more than one document on stdout:\n%s", r.stdout)
	}
	if r.stderr != "" {
		t.Errorf("unexpected stderr: %q", r.stderr)
	}
	want, err := os.ReadFile(filepath.Join("testdata", "json", golden+".json"))
	if err != nil {
		t.Fatal(err)
	}
	same(t, steadyJSON(r.stdout, endpoint), string(bytes.ReplaceAll(want, []byte("\r\n"), []byte("\n"))))
}

func lastID(t *testing.T, r result) string {
	t.Helper()
	id := regexp.MustCompile(`"id": "(\w{32})"`).FindStringSubmatch(r.stdout)
	if id == nil {
		t.Fatalf("no ID in %+v", r)
	}
	return id[1]
}

// The JSON of every command, against the emulator.
func TestJSONShapes(t *testing.T) {
	c := newCLI(t)
	endpoint := testutil.StartServer().Endpoint
	run := func(golden string, args ...string) result {
		t.Helper()
		r := c.run(t, append(args, "--json")...)
		r.mustSucceed(t)
		lacks(t, r.stdout+r.stderr, "topsecret")
		sameJSON(t, r, endpoint, golden)
		return r
	}

	run("profile-list-none", "profile", "list")
	run("profile-create", "profile", "create", "staging", "--endpoint", "api-us1.scanii.com", "--credentials", "mykey:topsecret")
	run("profile-list", "profile", "list")
	run("profile-list", "profile", "list", "staging")
	run("profile-select", "profile", "select", "staging")
	run("profile-select", "profile", "select", "staging")
	run("profile-delete", "profile", "delete", "staging")
	c.createProfile(t, "", endpoint, "key:secret")

	run("ping", "ping")
	run("account", "account")
	token := lastID(t, run("auth-token", "auth-token", "create"))
	run("auth-token", "auth-token", "retrieve", token)
	run("deleted", "auth-token", "delete", token)

	writeFile(t, filepath.Join(c.home, "uploads", "quarantine", "sample.txt"), malwareContent)
	writeFile(t, filepath.Join(c.home, "uploads", "invoice.txt"), "hello")
	writeFile(t, filepath.Join(c.home, "uploads", "nothing.txt"), "")
	run("process-folder", "files", "process", "uploads", "-m", "ticket=42")
	run("async-folder", "files", "async", "uploads", "-m", "ticket=42")
	run("process-empty", "files", "process", "uploads/nothing.txt")
	id := lastID(t, run("process-file", "files", "process", "uploads/invoice.txt", "--perf"))
	run("retrieve", "files", "retrieve", id)
	run("trace", "files", "trace", id)
	run("deleted", "files", "delete-trace", id)
	run("deleted-perf", "files", "delete", id, "--perf")

	r := c.run(t, "version", "--json")
	r.mustSucceed(t)
	if !regexp.MustCompile(`^\{\n  "version": "[^"]+",\n  "built_at": ("[^"]+"|null),\n  "go": "[^"]+",\n  "os": "\w+",\n  "arch": "\w+"\n\}\n$`).MatchString(r.stdout) {
		t.Errorf("version: %s", r.stdout)
	}
}

func TestJSONMultiplePathsUseOneCombinedReport(t *testing.T) {
	c := newCLI(t)
	endpoint := testutil.StartServer().Endpoint
	c.createProfile(t, "", endpoint, "key:secret")
	writeFile(t, filepath.Join(c.home, "uploads", "first.txt"), "first")
	writeFile(t, filepath.Join(c.home, "uploads", "second.txt"), "second")

	for _, command := range []string{"process", "async"} {
		t.Run(command, func(t *testing.T) {
			r := c.run(t, "files", command, "uploads/first.txt", "uploads/second.txt", "--json")
			r.mustSucceed(t)
			var doc struct {
				Files   []map[string]any `json:"files"`
				Summary struct {
					Files      int `json:"files"`
					NoFindings int `json:"no_findings"`
					Pending    int `json:"pending"`
				} `json:"summary"`
			}
			if err := json.Unmarshal([]byte(r.stdout), &doc); err != nil {
				t.Fatalf("invalid JSON: %v\n%s", err, r.stdout)
			}
			if len(doc.Files) != 2 || doc.Summary.Files != 2 {
				t.Fatalf("got %d file records and summary count %d, want 2 in one report", len(doc.Files), doc.Summary.Files)
			}
			if command == "process" && doc.Summary.NoFindings != 2 {
				t.Fatalf("got %d no-findings results, want 2", doc.Summary.NoFindings)
			}
			if command == "async" && doc.Summary.Pending != 2 {
				t.Fatalf("got %d pending results, want 2", doc.Summary.Pending)
			}
			if r.stderr != "" {
				t.Fatalf("unexpected stderr: %q", r.stderr)
			}
		})
	}
}

// What the emulator does not do.
func TestJSONFailures(t *testing.T) {
	endpoint := api(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Scanii-Request-Id", "req_1")
		body, _ := io.ReadAll(r.Body)
		name := path.Base(r.URL.Path)
		switch {
		case name == "fetch":
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"id":"locked"}`))
		case bytes.Contains(body, []byte("huge")):
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			_, _ = w.Write([]byte(`{"error":"File is too large"}`))
		case r.Method == http.MethodPost:
			w.WriteHeader(http.StatusCreated) // a success without a list of findings
			_, _ = w.Write([]byte(`{"id":"abc","checksum":"123"}`))
		case name == "failed":
			_, _ = w.Write([]byte(`{"id":"failed","checksum":"123","findings":[],"error":"could not scan it"}`))
		case name == "unfinished":
			_, _ = w.Write([]byte(`{"id":"unfinished","creation_date":"2026-12-22T11:40:02-05:00","findings":[]}`))
		case name == "locked":
			w.WriteHeader(http.StatusForbidden)
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"nope"}`))
		}
	})
	c := newCLI(t)
	c.createProfile(t, "", endpoint, "key:secret")
	c.createProfile(t, "down", "localhost:1", "key:secret")
	writeFile(t, filepath.Join(c.home, "uploads", "huge.iso"), "huge")
	writeFile(t, filepath.Join(c.home, "uploads", "odd.txt"), "odd")

	for _, tc := range []struct {
		args, golden string
		code         int
	}{
		{"files process uploads", "failed-folder", 1},
		{"files process nope.pdf", "error-no-file", 1},
		{"files retrieve failed", "failed-retrieve", 1},
		{"files retrieve unfinished", "pending-retrieve", 0},
		{"files retrieve nope", "error-no-result", 1},
		{"files fetch https://example.com/a.pdf?x=1&y=2", "pending-fetch", 0},
		{"files fetch --wait 5 https://example.com/a.pdf?x=1&y=2", "failed-fetch-wait", 1},
		{"files trace nope", "error-no-trace", 1},
		{"auth-token delete nope", "error-no-token", 1},
		{"profile create", "error-questions", 1},
	} {
		t.Run(tc.args, func(t *testing.T) {
			r := c.run(t, append(strings.Fields(tc.args), "--json")...)
			if r.code != tc.code {
				t.Errorf("exit code %d, want %d", r.code, tc.code)
			}
			sameJSON(t, r, endpoint, tc.golden)
			if text := c.run(t, strings.Fields(tc.args)...); text.code != r.code {
				t.Errorf("exit code %d with JSON, %d with text", r.code, text.code)
			}
		})
	}
}

// jsonScan is what the tests below need of a scan.
type jsonScan struct {
	Files []struct {
		Path, Result string
		Findings     []string
		Size         *int
		SHA256       *string
	}
	Summary map[string]int
	Error   *struct {
		Message   string
		Status    int
		RequestID string `json:"request_id"`
	}
}

func (r result) scan(t *testing.T) (s jsonScan, paths []string) {
	t.Helper()
	if err := json.Unmarshal([]byte(r.stdout), &s); err != nil {
		t.Fatalf("stdout is not JSON: %s\n%+v", err, r)
	}
	seen := map[string]bool{}
	for _, f := range s.Files {
		p := filepath.ToSlash(f.Path)
		if seen[p] {
			t.Errorf("%s is listed twice", p)
		}
		seen[p] = true
		paths = append(paths, p)
		if scanned := f.Result == "findings" || f.Result == "no_findings"; scanned != (f.Findings != nil) {
			t.Errorf("%s: result %q with findings %v", p, f.Result, f.Findings)
		}
	}
	if s.Summary["files"] != len(s.Files) {
		t.Errorf("summary %v for %d files", s.Summary, len(s.Files))
	}
	return s, paths
}

// Every file has to be in the JSON, also the ones that were never sent.
func TestJSONOutOfCredits(t *testing.T) {
	for _, tc := range []struct {
		name, args string
		accepted   int32
		want       map[string]int
	}{
		{"one by one", "files process -c 1 uploads", 7, map[string]int{"findings": 1, "no_findings": 6, "not_scanned": 194}},
		{"many at once", "files process uploads", 7, map[string]int{"not_scanned": 194}},
		{"async", "files async -c 8 uploads", 7, map[string]int{"pending": 7, "not_scanned": 194}},
		{"file", "files process uploads/f001.txt", 0, map[string]int{"not_scanned": 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newCLI(t)
			endpoint, _ := refusing(t, tc.accepted, "account is out of credits")
			c.createProfile(t, "", endpoint, "key:secret")
			for i := range 200 {
				content := "good"
				if i == 0 {
					content = "bad"
				}
				writeFile(t, filepath.Join(c.home, "uploads", fmt.Sprintf("f%03d.txt", i)), content)
			}
			writeFile(t, filepath.Join(c.home, "uploads", "empty.txt"), "")

			r := c.run(t, append(strings.Fields(tc.args), "--json")...)
			r.mustFail(t)
			s, paths := r.scan(t)
			if tc.name != "file" && len(paths) != 201 {
				t.Errorf("%d files, want 201", len(paths))
			}
			for k, want := range tc.want {
				if s.Summary[k] != want {
					t.Errorf("%s: got %d, want %d", k, s.Summary[k], want)
				}
			}
			if s.Error == nil || s.Error.Message != "this account is out of credits" || s.Error.Status != 403 || s.Error.RequestID != "req_1" {
				t.Errorf("error: %+v", s.Error)
			}
			for _, f := range s.Files {
				if f.Size == nil {
					t.Errorf("%s has no size", f.Path)
				}
			}
		})
	}
}

func writeZip(t *testing.T, path string, entries map[string]string) {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, name := range slices.Sorted(maps.Keys(entries)) {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, entries[name]); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, buf.String())
}

// An archive that was not read to its end is listed as a whole, and an empty
// file in one is not left out.
func TestJSONArchives(t *testing.T) {
	c := newCLI(t)
	endpoint, _ := refusing(t, 2, "account is out of credits")
	c.createProfile(t, "", endpoint, "key:secret")
	entries := map[string]string{"empty.txt": ""}
	for i := range 50 {
		entries[fmt.Sprintf("e%03d.txt", i)] = "good"
	}
	writeZip(t, filepath.Join(c.home, "uploads", "a.zip"), entries)
	writeZip(t, filepath.Join(c.home, "uploads", "b.zip"), entries)

	r := c.run(t, "files", "process", "-c", "1", "--archive-password", "x", "uploads", "--json")
	r.mustFail(t)
	s, paths := r.scan(t)
	if s.Summary["no_findings"] != 2 {
		t.Errorf("summary: %v", s.Summary)
	}
	contains(t, strings.Join(paths, "\n"), "uploads/a.zip\n", "uploads/b.zip", "uploads/a.zip!e")

	c.createProfile(t, "", testutil.StartServer().Endpoint, "key:secret")
	r = c.run(t, "files", "process", "--archive-password", "x", "uploads/a.zip", "--json")
	r.mustSucceed(t)
	s, paths = r.scan(t)
	if s.Summary["no_findings"] != 50 || s.Summary["not_scanned"] != 1 || s.Error != nil {
		t.Errorf("summary: %v, error %v", s.Summary, s.Error)
	}
	contains(t, strings.Join(paths, "\n"), "uploads/a.zip!empty.txt")
}

// Files come and go while a folder is scanned. Each one is listed, once, as it
// was when its turn came.
func TestFolderThatChanges(t *testing.T) {
	c := newCLI(t)
	name := func(i int) string { return filepath.Join(c.home, "uploads", fmt.Sprintf("f%02d.txt", i)) }
	var change sync.Once
	endpoint := api(t, func(w http.ResponseWriter, r *http.Request) {
		change.Do(func() {
			if err := errors.Join(os.Remove(name(18)), os.Truncate(name(19), 0), os.WriteFile(name(20), []byte("good"), 0o600)); err != nil {
				t.Error(err)
			}
		})
		scanned(w, r)
	})
	c.createProfile(t, "", endpoint, "key:secret")
	for _, output := range []string{"json", "text"} {
		change = sync.Once{}
		for i := range 20 {
			writeFile(t, name(i), "good")
		}
		writeFile(t, name(20), "")

		r := c.run(t, "files", "process", "-c", "1", "uploads", "--json="+strconv.FormatBool(output == "json"))
		r.mustFail(t)
		if output == "text" {
			contains(t, r.stdout, "FAILED  ", "   1  failed\n  19  no findings\n   1  empty, not scanned\n")
			continue
		}
		s, paths := r.scan(t)
		if len(paths) != 21 || s.Files[18].Result != "failed" || s.Files[19].Result != "not_scanned" || s.Files[20].Result != "no_findings" {
			t.Errorf("got %s", r.stdout)
		}
	}
}

// Without the second reason, the list would look like all the files there are.
func TestJSONOutOfCreditsAndUnreadableFolder(t *testing.T) {
	c := newCLI(t)
	gone := filepath.Join(c.home, "uploads", "gone")
	var requests atomic.Int32
	endpoint := api(t, func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == 1 {
			if err := os.RemoveAll(gone); err != nil {
				t.Error(err)
			}
			scanned(w, r)
			return
		}
		answer(http.StatusForbidden, map[string]string{"error": "this account is out of credits"})(w, r)
	})
	c.createProfile(t, "", endpoint, "key:secret")
	for _, name := range []string{"a.txt", "b.txt", "c.txt", "d.txt", "gone/e.txt", "z.txt"} {
		writeFile(t, filepath.Join(c.home, "uploads", name), "good")
	}
	r := c.run(t, "files", "process", "-c", "1", "uploads", "--json")
	r.mustFail(t)
	s, _ := r.scan(t)
	if s.Error == nil || s.Error.Status != 403 {
		t.Fatalf("error: %+v", s.Error)
	}
	contains(t, s.Error.Message, "this account is out of credits, and sc stopped reading uploads, so some files were never sent: ")
}

func TestJSONChecksumMismatch(t *testing.T) {
	c := newCLI(t)
	c.createProfile(t, "", api(t, answer(http.StatusCreated, map[string]any{"id": "abc", "checksum": "123", "findings": []string{}, "content_length": -5})), "key:secret")
	writeFile(t, filepath.Join(c.home, "a.txt"), "hello")
	r := c.run(t, "files", "process", "a.txt", "--json")
	r.mustFail(t)
	s, _ := r.scan(t)
	if f := s.Files[0]; f.Result != "failed" || f.SHA256 != nil || *f.Size != 5 {
		t.Errorf("got %s", r.stdout)
	}
}

func TestJSONHiddenFile(t *testing.T) {
	c := newCLI(t)
	c.createProfile(t, "", "localhost:1", "key:secret")
	writeFile(t, filepath.Join(c.home, ".env"), "hello")
	r := c.run(t, "files", "process", "-i", ".env", "--json")
	r.mustSucceed(t)
	s, _ := r.scan(t)
	if len(s.Files) != 1 || s.Files[0].Result != "not_scanned" || *s.Files[0].Size != 5 {
		t.Errorf("got %+v", s.Files)
	}
}

// Logs and warnings are not part of the document.
func TestJSONWithLogs(t *testing.T) {
	c, _ := samples(t)
	writeFile(t, filepath.Join(c.home, ".config", "scanii-cli", "broken.json"), "{")
	for args, log := range map[string]string{
		"-v files process uploads":          "running in debug mode",
		"files process uploads -m nonsense": "invalid metadata entry",
		"profile list":                      "can't read the broken profile",
	} {
		r := c.run(t, append(strings.Fields(args), "--json")...)
		r.mustSucceed(t)
		if !json.Valid([]byte(r.stdout)) {
			t.Errorf("%s: stdout is not JSON:\n%s", args, r.stdout)
		}
		contains(t, r.stderr, log)
	}
}

// A new command must not forget about JSON.
func TestEveryCommandHasJSON(t *testing.T) {
	refuses := regexp.MustCompile(`^sc (server|help|completion( \w+)?)$`)
	var check func(cmd *cobra.Command)
	check = func(cmd *cobra.Command) {
		for _, sub := range cmd.Commands() {
			check(sub)
		}
		if !cmd.HasSubCommands() && cli.HasJSON(cmd) == refuses.MatchString(cmd.CommandPath()) {
			t.Errorf("%s: JSON is %v", cmd.CommandPath(), cli.HasJSON(cmd))
		}
	}
	check(rootCommand())
}
