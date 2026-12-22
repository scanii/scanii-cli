package terminal

import (
	"bytes"
	"strings"
	"testing"
)

func TestWantsJSON(t *testing.T) {
	for args, want := range map[string]bool{
		"":                                     false,
		"ping":                                 false,
		"ping --output json":                   true,
		"--output=json ping":                   true,
		"--output text ping":                   false,
		"--output json ping --output text":     false,
		"--output text ping --output=json":     true,
		"ping --output":                        false,
		"ping --outputs json":                  false,
		"files process -- --output json":       false,
		"files process --nope --output json x": true,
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
