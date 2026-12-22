package terminal

import (
	"bytes"
	"strings"
	"testing"
)

func TestWantsJSON(t *testing.T) {
	for args, want := range map[string]bool{
		"":                            false,
		"ping":                        false,
		"ping --json":                 true,
		"--json ping":                 true,
		"--json=true ping":            true,
		"--json=false ping":           false,
		"--json ping --json=false":    false,
		"--json=0 ping -j":            true,
		"ping --json=what":            true,
		"ping --jsonx":                false,
		"ping --jso":                  false,
		"ping json":                   false,
		"files process -- --json":     false,
		"files process -- -j":         false,
		"files process --nope --json": true,
		"ping -j":                     true,
		"-vj ping":                    true,
		"-jv ping":                    true,
		"files process -ij x":         true,
		"ping -j=false":               false,
		"ping -pj":                    false,
		"ping -p=j":                   false,
		"files process -c8j x":        false,
		"files process -":             false,
		"__complete ping -j":          false,
	} {
		if got := WantsJSON(strings.Fields(args)); got != want {
			t.Errorf("%q: got %v, want %v", args, got, want)
		}
	}
}

func TestJSONKeepsTextOffStdout(t *testing.T) {
	var out, text bytes.Buffer
	oldOut, oldErr := stdout, stderr
	stdout, stderr = &out, &text
	defer func() { stdout, stderr, jsonOut, jsonWritten = oldOut, oldErr, nil, false }()

	if err := WriteJSON(1); err == nil {
		t.Error("wrote JSON into text output")
	}
	UseJSON()
	UseJSON()
	Header("hello")
	Print("some text")
	if err := WriteJSON(map[string]string{"link": "https://example.com/?a=1&b=<2>", "name": "a\x1b[2K\u009b\u202e\U000e0001é"}); err != nil {
		t.Fatal(err)
	}
	if want := "{\n  \"link\": \"https://example.com/?a=1&b=<2>\",\n  \"name\": \"a\\u001b[2K\\u009b\\u202e\\udb40\\udc01é\"\n}\n"; out.String() != want {
		t.Errorf("stdout: got %q, want %q", out.String(), want)
	}
	before := out.Len()
	if err := WriteJSON(1); err == nil || out.Len() != before {
		t.Error("wrote a second document")
	}
	if want := "sc: hello\nsome text\n"; text.String() != want {
		t.Errorf("stderr: got %q, want %q", text.String(), want)
	}
}
