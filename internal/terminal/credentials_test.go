package terminal

import (
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"
	"unicode/utf8"
)

func TestReadCredentials(t *testing.T) {
	for _, tc := range []struct{ name, keys, want, shown string }{
		{"key and secret", "key:s3cret\r", "key:s3cret", "key:••••••"},
		{"nothing after the colon", "key:\r", "key:", "key:"},
		{"no colon", "s3cret\r", "s3cret", "••••••"},
		{"a colon in the secret", "key:a:b\r", "key:a:b", "key:•••"},
		{"nothing", "\r", "", ""},
		{"pasted with a line break", "key:abc\r\n", "key:abc", "key:•••"},
		{"pasted with a newline", "key:abc\n", "key:abc", "key:•••"},
		{"backspace", "key:abcd\x7f\x7f\bx\r", "key:ax", "key:••"},
		{"backspace over the colon", "key:\x7f\r", "key", "•••"},
		{"backspace with nothing left", "\x7f\x7fkey:a\r", "key:a", "key:•"},
		{"Ctrl+U", "wrong:one\x15key:abc\r", "key:abc", "key:•••"},
		{"other control characters", "ke\x00y:\ta\r", "key:a", "key:•"},
		{"more than one byte", "clé:é\x7fü\r", "clé:ü", "clé:•"},
		{"an override in the key", "a\u202eb:c\r", "a\u202eb:c", "a?b:•"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// in one piece as pasted, and one key at a time as typed
			for how, in := range map[string]io.Reader{
				"pasted": strings.NewReader(tc.keys),
				"typed":  iotest.OneByteReader(strings.NewReader(tc.keys)),
			} {
				var out strings.Builder
				got, err := readCredentials(in, &out, 80, "> ")
				if err != nil || got != tc.want {
					t.Fatalf("%s: got %q, %v, want %q", how, got, err, tc.want)
				}
				if last := out.String()[strings.LastIndex(out.String(), "\r\x1b[2K"):]; last != "\r\x1b[2K> "+tc.shown+"\r\n" {
					t.Errorf("%s: left %q on the screen, want %q", how, last, tc.shown)
				}
			}
		})
	}
}

// Every key press has to show, and none may show a character of the secret.
func TestReadCredentialsShowsEachKey(t *testing.T) {
	var out strings.Builder
	if _, err := readCredentials(iotest.OneByteReader(strings.NewReader("ab:xy\r")), &out, 80, "> "); err != nil {
		t.Fatal(err)
	}
	want := []string{"", "> ", "> •", "> ••", "> ab:", "> ab:•", "> ab:••", "> ab:••\r\n"}
	if got := strings.Split(out.String(), "\r\x1b[2K"); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("drew %q, want %q", got, want)
	}
}

// The arrows arrive in one piece, and Esc alone must not swallow what follows.
func TestReadCredentialsSkipsOtherKeys(t *testing.T) {
	for _, pieces := range [][]string{
		{"key:a", "\x1b[A", "\x1b[3~", "\x1b[1;2B", "\x1bOC", "b", "\r"},
		{"\x1b", "key:ab", "\r"},
		{"key:a", "\x1b", "\x1b", "b", "\r"},
		{"key:a", "\x1bb", "\r"},
	} {
		readers := make([]io.Reader, len(pieces))
		for i, p := range pieces {
			readers[i] = strings.NewReader(p)
		}
		got, err := readCredentials(io.MultiReader(readers...), io.Discard, 80, "> ")
		if err != nil || got != "key:ab" {
			t.Errorf("%q: got %q, %v", pieces, got, err)
		}
	}
}

func TestReadCredentialsCanceled(t *testing.T) {
	for keys, want := range map[string]error{"key:a\x03": errCanceled, "\x04": errCanceled, "key:a": io.EOF, "": io.EOF} {
		var out strings.Builder
		if got, err := readCredentials(strings.NewReader(keys), &out, 80, "> "); !errors.Is(err, want) || got != "" {
			t.Errorf("keys %q: got %q, %v, want %v", keys, got, err, want)
		}
		if !strings.HasSuffix(out.String(), "\r\n") {
			t.Errorf("keys %q: the next line would start on the prompt: %q", keys, out.String())
		}
	}
}

func TestReadCredentialsNeverWraps(t *testing.T) {
	credentials := "key:" + strings.Repeat("s", 200)
	for _, width := range []int{1, 10, 80} {
		var out strings.Builder
		got, err := readCredentials(iotest.OneByteReader(strings.NewReader(credentials+"\r")), &out, width, "> ")
		if err != nil || got != credentials {
			t.Fatalf("width %d: got %q, %v", width, got, err)
		}
		for _, line := range strings.Split(strings.TrimSuffix(out.String(), "\r\n"), "\r\x1b[2K") {
			if utf8.RuneCountInString(line) >= max(width, 1) && line != "" {
				t.Errorf("width %d: %q would wrap", width, line)
			}
		}
	}
}
