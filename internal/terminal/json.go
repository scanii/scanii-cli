package terminal

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"strconv"
	"strings"
	"unicode/utf16"
)

// JSONFlag and JSONShorthand are the flag that asks for JSON in place of text.
const (
	JSONFlag      = "json"
	JSONShorthand = "j"
)

// jsonOut is where the JSON goes. It is nil while the output is text.
var jsonOut io.Writer

// jsonWritten is set once the document of the command is out, whole or not.
var jsonWritten bool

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

// JSONWritten reports whether the command has written its document.
func JSONWritten() bool { return jsonWritten }

// WriteJSON writes the one JSON document of a command to stdout. A second one
// is an error: together they would not parse.
func WriteJSON(v any) error {
	doc, err := encodeJSON(v, "")
	if err != nil {
		return err
	}
	return writeDocument(func(w io.Writer) error {
		_, err := w.Write(append(doc, '\n'))
		return err
	})
}

// WriteJSONList is WriteJSON for a document with a list that can be long: v has
// an empty one under key, and items are encoded one at a time in its place.
func WriteJSONList(v any, key string, items iter.Seq[any]) error {
	doc, err := encodeJSON(v, "")
	if err != nil {
		return err
	}
	// a quote inside a value is escaped, so this can only be the key
	before, after, found := bytes.Cut(doc, []byte("\n  \""+key+"\": []"))
	if !found {
		return fmt.Errorf("the JSON has no empty list under %q", key)
	}
	return writeDocument(func(w io.Writer) error {
		_, _ = fmt.Fprintf(w, "%s\n  %q: [", before, key)
		separator, end := "\n    ", "]"
		for item := range items {
			b, err := encodeJSON(item, "    ")
			if err != nil {
				return err
			}
			if _, err := fmt.Fprintf(w, "%s%s", separator, b); err != nil {
				return err
			}
			separator, end = ",\n    ", "\n  ]"
		}
		_, err := fmt.Fprintf(w, "%s%s\n", end, after)
		return err
	})
}

// writeDocument lets write fill the one document of the command.
func writeDocument(write func(w io.Writer) error) error {
	if jsonOut == nil {
		return errors.New("the output is not JSON")
	}
	if jsonWritten {
		return errors.New("the JSON was already written")
	}
	jsonWritten = true
	w := bufio.NewWriter(jsonOut)
	if err := write(w); err != nil {
		return err
	}
	return w.Flush()
}

// encodeJSON encodes v without a line break at the end. All lines but the first
// start with prefix.
func encodeJSON(v any, prefix string) ([]byte, error) {
	var buf bytes.Buffer
	e := json.NewEncoder(&buf)
	// for HTML pages, and it makes links hard to read
	e.SetEscapeHTML(false)
	e.SetIndent(prefix, "  ")
	if err := e.Encode(v); err != nil {
		return nil, err
	}
	return escapeUnsafe(bytes.TrimSpace(buf.Bytes())), nil
}

// escapeUnsafe escapes what Clean replaces and the encoder leaves as it is, so
// that the JSON is safe to look at in a terminal and still has the exact value.
func escapeUnsafe(doc []byte) []byte {
	unsafe := func(r rune) bool { return r != '\n' && isUnsafe(r) }
	if !bytes.ContainsFunc(doc, unsafe) {
		return doc
	}
	var out bytes.Buffer
	for _, r := range string(doc) {
		switch {
		case !unsafe(r):
			out.WriteRune(r)
		case r > 0xffff:
			hi, lo := utf16.EncodeRune(r)
			fmt.Fprintf(&out, `\u%04x\u%04x`, hi, lo)
		default:
			fmt.Fprintf(&out, `\u%04x`, r)
		}
	}
	return out.Bytes()
}

// WantsJSON looks for the JSON flag in the arguments of a command. Errors have to
// be JSON as well, and one in the flags comes up before they are all read.
func WantsJSON(args []string) bool {
	// a shell that asks how to complete a line gets text
	if len(args) > 0 && strings.HasPrefix(args[0], "__complete") {
		return false
	}
	want := false
	for _, arg := range args {
		if arg == "--" {
			break
		}
		if value, found := jsonFlagValue(arg); found {
			on, err := strconv.ParseBool(value)
			want = err != nil || on
		}
	}
	return want
}

// jsonFlagValue returns the value of the JSON flag in arg: --json, --json=false,
// -j, or among other short flags as in -ij.
func jsonFlagValue(arg string) (value string, found bool) {
	rest, found := strings.CutPrefix(arg, "--"+JSONFlag)
	if !found {
		if !strings.HasPrefix(arg, "-") || strings.HasPrefix(arg, "--") {
			return "", false
		}
		// any other flag takes what follows as its value: -pj is the profile j
		rest, found = strings.CutPrefix(strings.TrimLeft(arg[1:], "hiv"), JSONShorthand)
		if !found {
			return "", false
		}
		if !strings.HasPrefix(rest, "=") {
			return "true", true
		}
	}
	if rest == "" {
		return "true", true
	}
	return strings.CutPrefix(rest, "=")
}
