package terminal

import (
	"errors"
	"io"
	"strings"
	"testing"
	"unicode/utf8"
)

var colors = []Choice{{"red", "red, a color"}, {"green", "green, a color"}, {"blue", "blue, a color"}}

func TestChoose(t *testing.T) {
	captureOut(func() {}) // settles the detection: no color
	const up, down = "\x1b[A", "\x1b[B"
	for _, tc := range []struct {
		name, keys string
		want       int
	}{
		{"enter needs an intentional selection", "\r" + down + "\r", 1},
		{"move away and back to pick the first", down + up + "\r", 0},
		{"the rest of a pasted line", "\n" + "\x1b[B\r", 1},
		{"esc before enter", "\x1b" + down + "\r", 1},
		{"down", down + "\r", 1},
		{"down and up", down + down + up + "\r", 1},
		{"up from the first", up + "\r", 2},
		{"down from the last", down + down + down + "\r", 0},
		{"application mode", "\x1bOB\r", 1},
		{"with a modifier", "\x1b[1;2B\r", 1},
		{"other keys do nothing", "3x\x1b[C\x1b[3~\x1b[H" + down + "\r", 1},
		{"esc before an arrow", "\x1b" + down + "\r", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out strings.Builder
			got, err := choose(strings.NewReader(tc.keys), &out, 80, "Which?", colors, nil)
			if err != nil || got != tc.want {
				t.Fatalf("got %d, %v, want %d", got, err, tc.want)
			}
			_, last, _ := strings.Cut(out.String()[strings.LastIndex(out.String(), "\x1b[J"):], "\x1b[J")
			if want := "Which? " + colors[tc.want].Answer + "\r\n"; last != want {
				t.Errorf("left %q on the screen, want %q", last, want)
			}
		})
	}
}

func TestChooseCanceled(t *testing.T) {
	captureOut(func() {})
	for keys, want := range map[string]error{"\x03": errCanceled, "\x04": errCanceled, "\x1b\x03": errCanceled, "\x1b[B\x03": errCanceled, "": io.EOF} {
		var out strings.Builder
		if _, err := choose(strings.NewReader(keys), &out, 80, "Which?", colors, nil); !errors.Is(err, want) {
			t.Errorf("keys %q: got %v, want %v", keys, err, want)
		}
		if !strings.HasSuffix(out.String(), "\x1b[JWhich?\r\n") {
			t.Errorf("keys %q: the list is still there: %q", keys, out.String())
		}
	}
}

func TestChooseDrawsOverItself(t *testing.T) {
	captureOut(func() {})
	for _, width := range []int{12, 80} {
		var out strings.Builder
		if _, err := choose(strings.NewReader("\x1b[B\r"), &out, width, "Which color?", colors, nil); err != nil {
			t.Fatal(err)
		}
		first, _, _ := strings.Cut(out.String(), "\r\x1b[")
		lines := strings.Split(first, "\r\n")
		// the question, the choices, a blank line and the hint; the cursor is on the last
		if len(lines) != len(colors)+3 || !strings.Contains(out.String(), "\r\x1b[5A\x1b[J") {
			t.Errorf("width %d: drew %d lines: %q", width, len(lines), out.String())
		}
		for _, l := range lines {
			if utf8.RuneCountInString(l) >= width {
				t.Errorf("width %d: %q would wrap", width, l)
			}
		}
		if lines[1] != " > red " || lines[2] != "   green" {
			t.Errorf("width %d: got %q", width, lines)
		}
	}
}
