package terminal

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"unicode/utf8"
)

// nothingMore says that no key follows an Esc at the end of the input.
func nothingMore() bool { return false }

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
		{"down", down + "\r", 1},
		{"down and up", down + down + up + "\r", 1},
		{"up from the first", up + "\r", 2},
		{"down from the last", down + down + down + "\r", 0},
		{"application mode", "\x1bOB\r", 1},
		{"with a modifier", "\x1b[1;2B\r", 1},
		{"other keys do nothing", "3x\x1b[C\x1b[3~\x1b[H" + down + "\r", 1},
		{"a key that never ended", "\x1b[1" + down + "\r", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out strings.Builder
			got, err := choose(strings.NewReader(tc.keys), nothingMore, &out, 80, 24, "Which?", colors, nil)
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
	for keys, want := range map[string]error{"\x03": errCanceled, "\x04": errCanceled, "\x1b": errCanceled, "\x1b[B\x1b": errCanceled, "\x1b[\x1b": errCanceled,
		"\x1b\x1b": errCanceled, "\x1b[B\x1b\r": errCanceled, "\x1b\x1b[B\r": errCanceled, "\x1b\x03": errCanceled, "\x1b[B\x03": errCanceled, "": io.EOF} {
		var out strings.Builder
		if _, err := choose(strings.NewReader(keys), nothingMore, &out, 80, 24, "Which?", colors, nil); !errors.Is(err, want) {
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
		if _, err := choose(strings.NewReader("\x1b[B\r"), nothingMore, &out, width, 24, "Which color?", colors, nil); err != nil {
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

// A list longer than the screen shows the part around the current choice.
func TestChooseFromALongList(t *testing.T) {
	captureOut(func() {})
	var many []Choice
	for i := range 13 {
		name := fmt.Sprintf("p%02d", i)
		many = append(many, Choice{name, name})
	}
	const up, down = "\x1b[A", "\x1b[B"
	for _, tc := range []struct {
		name, keys string
		last, want int
		// rows are what shows when Enter is pressed
		rows string
	}{
		{"from the top", down + down, 0, 2, "p00 p01 >p02 p03 p04"},
		{"past the last row", strings.Repeat(down, 5), 0, 5, "p01 p02 p03 p04 >p05"},
		{"around the end", up, 0, 12, "p08 p09 p10 p11 >p12"},
		{"back to the start", down, 12, 0, ">p00 p01 p02 p03 p04"},
		{"starting further down", up, 9, 8, "p05 p06 p07 >p08 p09"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out strings.Builder
			got, err := choose(strings.NewReader(tc.keys+"\r"), nothingMore, &out, 80, 8, "Which?", many, &tc.last)
			if err != nil || got != tc.want {
				t.Fatalf("got %d, %v, want %d", got, err, tc.want)
			}
			screens := strings.Split(out.String(), "\r\x1b[7A\x1b[J")
			lines := strings.Split(screens[len(screens)-2], "\r\n")
			if len(lines) != 8 || !strings.HasSuffix(lines[7], fmt.Sprintf("(%d of 13)", tc.want+1)) {
				t.Errorf("drew %q", lines)
			}
			rows := strings.Join(strings.Fields(strings.ReplaceAll(strings.Join(lines[1:6], " "), "> ", ">")), " ")
			if rows != tc.rows {
				t.Errorf("shows %q, want %q", rows, tc.rows)
			}
		})
	}
}

func TestChooseCutsWideCharacters(t *testing.T) {
	captureOut(func() {})
	var out strings.Builder
	if _, err := choose(strings.NewReader("\x1b[B\r"), nothingMore, &out, 20, 24, "?", []Choice{{strings.Repeat("日", 20), "a"}, {"b", "b"}}, nil); err != nil {
		t.Fatal(err)
	}
	if row := strings.Split(out.String(), "\r\n")[1]; strings.Count(row, "日") != 8 {
		t.Errorf("%q would wrap", row)
	}
}

// An arrow key can arrive in pieces, and none of them may count as Esc.
func TestChooseWithAnArrowInPieces(t *testing.T) {
	captureOut(func() {})
	for _, arrow := range []string{"\x1b[B", "\x1bOB", "\x1b[1;2B"} {
		in, keyboard := io.Pipe()
		asked := 0
		more := func() bool { asked++; return true }
		go func() {
			// each write is a read of its own
			for _, b := range []byte(arrow + "\r") {
				_, _ = keyboard.Write([]byte{b})
			}
			_ = keyboard.Close()
		}()
		var out strings.Builder
		if got, err := choose(in, more, &out, 80, 24, "Which?", colors, nil); err != nil || got != 1 || asked != 1 {
			t.Errorf("%q: got %d, %v after asking %d times, want 1", arrow, got, err, asked)
		}
	}
}
