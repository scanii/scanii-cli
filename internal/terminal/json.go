package terminal

import (
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
)

// OutputFlag is the flag that picks between text and JSON.
const OutputFlag = "output"

// jsonOut is where the JSON goes. It is nil while the output is text.
var jsonOut io.Writer

// UseJSON leaves stdout to WriteJSON and sends everything meant for people to
// stderr. Call it before anything is printed.
func UseJSON() {
	if jsonOut == nil {
		jsonOut, stdout = stdout, stderr
	}
}

// IsJSON reports whether the output is JSON.
func IsJSON() bool { return jsonOut != nil }

// Out is where text for people goes: stdout, or stderr when the output is JSON.
func Out() io.Writer { return stdout }

// WriteJSON writes the one JSON document of a command to stdout.
func WriteJSON(v any) error {
	if jsonOut == nil {
		return errors.New("the output is not JSON")
	}
	e := json.NewEncoder(jsonOut)
	// for HTML pages, and it makes links hard to read
	e.SetEscapeHTML(false)
	e.SetIndent("", "  ")
	return e.Encode(v)
}

// OutputFormat is the value of the output flag.
type OutputFormat struct{}

func (OutputFormat) String() string {
	if IsJSON() {
		return "json"
	}
	return "text"
}

// Type is what the help calls the value.
func (OutputFormat) Type() string { return "format" }

// Set only checks the value, WantsJSON has read it already.
func (OutputFormat) Set(s string) error {
	if s != "text" && s != "json" {
		return errors.New("use text or json")
	}
	return nil
}

// WantsJSON looks for the output flag in the arguments of a command. Errors have
// to be JSON as well, and one in the flags comes up before they are all read.
func WantsJSON(args []string) bool {
	if end := slices.Index(args, "--"); end >= 0 {
		args = args[:end]
	}
	want := false
	for i, arg := range args {
		value, found := strings.CutPrefix(arg, "--"+OutputFlag+"=")
		if !found {
			if arg != "--"+OutputFlag || i+1 == len(args) {
				continue
			}
			value = args[i+1]
		}
		want = value == "json"
	}
	return want
}
