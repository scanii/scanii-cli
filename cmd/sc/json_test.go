package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestJSONErrors(t *testing.T) {
	c := newCLI(t)
	for args, want := range map[string]string{
		"--output json files proces a.pdf":   `there's no "proces" command. Did you mean sc files process?`,
		"files process --nope --output=json": "--nope",
		"files process --output json":        "which file or folder?",
		"server --output json":               "sc server has no JSON output",
		"--output json -v completion bash":   "sc completion bash has no JSON output",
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

	r := c.run(t, "ping", "--output", "yaml")
	r.mustFail(t)
	contains(t, r.stderr, "use text or json")
	r = c.run(t, "ping", "--output", "json", "--help")
	r.mustSucceed(t)
	if r.stdout != "" {
		t.Errorf("help on stdout: %q", r.stdout)
	}
	contains(t, r.stderr, "sc ping")
}
