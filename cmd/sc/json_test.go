package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestJSONErrors(t *testing.T) {
	c := newCLI(t)
	for args, want := range map[string]string{
		"--json files proces a.pdf":   `there's no "proces" command. Did you mean sc files process?`,
		"files process --nope --json": "--nope",
		"files process --json":        "which file or folder?",
		"server --json":               "sc server has no JSON output",
		"--json -v completion bash":   "sc completion bash has no JSON output",
		"ping -p --json":              "--json is where the value of another flag should be",
	} {
		r := c.run(t, strings.Fields(args)...)
		r.mustFail(t)
		var got struct{ Error struct{ Message string } }
		if err := json.Unmarshal([]byte(r.stdout), &got); err != nil {
			t.Errorf("%s: stdout is not JSON: %s\n%s", args, err, r.stdout)
		}
		contains(t, got.Error.Message, want)
		if r.stderr != "" {
			t.Errorf("%s: unexpected stderr: %q", args, r.stderr)
		}
	}

	r := c.run(t, "ping", "--json=yaml")
	r.mustFail(t)
	contains(t, r.stdout, `invalid argument \"yaml\"`)
	// among other short flags, but not as the value of one
	for args, want := range map[string]bool{"version -j": true, "version -vj": true, "-jv version": true, "version -pj": false, "version --json=false": false} {
		r = c.run(t, strings.Fields(args)...)
		r.mustSucceed(t)
		if json.Valid([]byte(r.stdout)) != want {
			t.Errorf("%s: JSON should be %v: %s", args, want, r.stdout)
		}
	}
	// a success without a document would leave a script with nothing to go by
	for _, args := range []string{"ping --help", "files", "", "--version"} {
		r = c.run(t, append(strings.Fields(args), "--json")...)
		r.mustFail(t)
		contains(t, r.stdout, "this has no JSON output")
		if !json.Valid([]byte(r.stdout)) {
			t.Errorf("%q: stdout is not JSON: %s", args, r.stdout)
		}
	}
	r = c.run(t, "__complete", "files", "process", "--json", "")
	r.mustSucceed(t)
	contains(t, r.stdout, ":")
}
