package terminal

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// onTerminal is captureOut for a terminal without 24-bit color, unless the test
// sets COLORTERM itself. Errors land in the same place.
func onTerminal(t *testing.T, action func()) string {
	t.Helper()
	captureOut(func() {}) // settles the detection, so that it can be overridden

	var buf bytes.Buffer
	oldOut, oldErr, oldTTY, oldErrTTY := stdout, stderr, ttyResult, stderrIsTerminal
	stdout, stderr, ttyResult, stderrIsTerminal = &buf, &buf, true, func() bool { return true }
	defer func() { stdout, stderr, ttyResult, stderrIsTerminal = oldOut, oldErr, oldTTY, oldErrTTY }()
	action()
	return buf.String()
}

func with256Colors(t *testing.T) {
	t.Helper()
	t.Setenv("COLORTERM", "")
	t.Setenv("WT_SESSION", "")
	t.Setenv("TERM", "xterm-256color")
}

func TestLabels(t *testing.T) {
	tests := []struct {
		label              Label
		plain, full, color string
	}{
		{labelSC, "sc", "48;2;255;216;3m\033[38;2;39;35;67m", "48;5;220m\033[38;5;236m"},
		{LabelFindings, "FINDINGS", "48;2;231;0;11m\033[38;2;255;255;255m", "48;5;160m\033[38;5;231m"},
		{LabelNoFindings, "NO FINDINGS", "48;2;186;232;232m\033[38;2;39;35;67m", "48;5;152m\033[38;5;236m"},
		{LabelFailed, "FAILED", "48;2;108;112;128m\033[38;2;255;255;255m", "48;5;243m\033[38;5;231m"},
	}
	for _, tc := range tests {
		t.Run(tc.plain, func(t *testing.T) {
			with256Colors(t)
			captureOut(func() {
				if got := tc.label.String(); got != tc.plain {
					t.Errorf("piped: got %q, want %q", got, tc.plain)
				}
			})
			onTerminal(t, func() {
				if got, want := tc.label.String(), "\033["+tc.color+Bold+" "+tc.plain+" "+Reset; got != want {
					t.Errorf("256 colors: got %q, want %q", got, want)
				}
				t.Setenv("COLORTERM", "truecolor")
				if got, want := tc.label.String(), "\033["+tc.full+Bold+" "+tc.plain+" "+Reset; got != want {
					t.Errorf("24-bit color: got %q, want %q", got, want)
				}
			})
		})
	}
}

// The 256 colors: a cube of 6 levels per channel, then 24 grays. The first 16
// are left out, each terminal picks its own.
func TestPaletteUsesTheClosestOf256Colors(t *testing.T) {
	levels := []int{0, 95, 135, 175, 215, 255}
	palette := map[int][3]int{}
	for i := range 216 {
		palette[16+i] = [3]int{levels[i/36], levels[i/6%6], levels[i%6]}
	}
	for i := range 24 {
		palette[232+i] = [3]int{8 + 10*i, 8 + 10*i, 8 + 10*i}
	}
	for _, c := range []rgb{ink, yellow, gray, red600, lightBlue, white} {
		distance := func(p [3]int) int {
			r, g, b := int(c.r)-p[0], int(c.g)-p[1], int(c.b)-p[2]
			return r*r + g*g + b*b
		}
		for i, p := range palette {
			if distance(p) < distance(palette[int(c.ansi256)]) {
				t.Errorf("%v: %d is closer than %d", c, i, c.ansi256)
			}
		}
	}
}

func TestBar(t *testing.T) {
	with256Colors(t)
	onTerminal(t, func() {
		for _, tc := range []struct {
			done, total  float64
			filled, left int
		}{{0, 10, 0, 10}, {42_000, 100_000, 4, 6}, {10, 10, 10, 0}, {25, 10, 10, 0}, {-5, 10, 0, 10}, {1, 0, 0, 10}} {
			want := "\033[38;5;220m" + strings.Repeat("█", tc.filled) + Reset + "\033[38;5;243m" + strings.Repeat("█", tc.left) + Reset
			if got := Bar(tc.done, tc.total, 10); got != want {
				t.Errorf("Bar(%v, %v) = %q, want %q", tc.done, tc.total, got, want)
			}
		}
	})
}

func TestResultLayout(t *testing.T) {
	out := captureOut(func() { Result(LabelFindings, "a.txt", "one", "two") })
	if want := "FINDINGS  a.txt\n          one\n          two\n"; out != want {
		t.Errorf("piped: got %q, want %q", out, want)
	}
	if out := captureOut(func() { Result(LabelFindings, "", "one") }); out != "FINDINGS\n          one\n" {
		t.Errorf("without a name: got %q", out)
	}
	out = onTerminal(t, func() { Result(LabelFindings, "a.txt", "one") })
	if !strings.HasSuffix(out, " FINDINGS "+Reset+" "+Bold+"a.txt"+Reset+"\n  one\n") {
		t.Errorf("terminal: got %q", out)
	}
}

func TestError(t *testing.T) {
	msg := NewMessage("Scanii didn't accept this API key. Check the key and secret, then run ", Command("sc profile create"), " to save them again.")

	// one line when piped, so that a script or a log gets all of it at once
	want := "Error: Scanii didn't accept this API key. Check the key and secret, then run sc profile create to save them again.\n"
	if got := captureErr(func() { Error(msg) }); got != want {
		t.Errorf("piped: got %q, want %q", got, want)
	}

	want = Red + "Error:" + Reset + " Scanii didn't accept this API key. Check the key and secret, then run\n" +
		"       " + Bold + "sc profile create" + Reset + " to save them again.\n"
	if got := onTerminal(t, func() { Error(msg) }); got != want {
		t.Errorf("terminal: got %q, want %q", got, want)
	}
	if got := onTerminal(t, func() { Error(errors.New("plain")) }); got != Red+"Error:"+Reset+" plain\n" {
		t.Errorf("a plain error: got %q", got)
	}
	// what a wrapped message is wrapped in must not get lost
	if got := onTerminal(t, func() { Error(fmt.Errorf("outer: %w", NewMessage("inner"))) }); !strings.Contains(got, "outer: inner") {
		t.Errorf("a wrapped message: got %q", got)
	}
}

func TestErrorWithMoreLines(t *testing.T) {
	msg := NewMessage("not yet. Wait with:").
		Line(2, Command("sc files retrieve --wait 30 ID")).
		Line(0).
		Line(0, strings.Repeat("word ", 20)+"end").
		Line(7, Detail("(status 500)"))

	long := strings.Repeat("word ", 20) + "end"
	want := "Error: not yet. Wait with:\n  sc files retrieve --wait 30 ID\n\n" + long + "\n       (status 500)\n"
	if got := captureErr(func() { Error(msg) }); got != want {
		t.Errorf("piped: got %q, want %q", got, want)
	}

	broken := strings.TrimSpace(strings.Repeat("word ", 16)) + "\n" + strings.Repeat("word ", 4) + "end"
	want = Red + "Error:" + Reset + " not yet. Wait with:\n  " + Bold + "sc files retrieve --wait 30 ID" + Reset + "\n\n" + broken + "\n       " + Dim + "(status 500)" + Reset + "\n"
	if got := onTerminal(t, func() { Error(msg) }); got != want {
		t.Errorf("terminal: got %q, want %q", got, want)
	}
}

func TestMessageKeepsPunctuationWithACommand(t *testing.T) {
	msg := NewMessage("run ", Command("sc profile create"), ".")
	for _, width := range []int{5, 21, 100} {
		joined := strings.Join(msg.wrap(width), "|")
		if !strings.HasSuffix(joined, "sc profile create.") {
			t.Errorf("width %d: got %q", width, joined)
		}
	}
}

func TestCleanDefusesUntrustedText(t *testing.T) {
	if got := Clean("a\x1b[2K\r\nNO FINDINGS\u202e"); got != "a?[2K??NO FINDINGS?" {
		t.Errorf("got %q", got)
	}
	if got := captureErr(func() { Error(errors.New("bad\x1b[2J")) }); strings.Contains(got, "\x1b") {
		t.Errorf("escape sequence got through: %q", got)
	}
}

func TestSpinner(t *testing.T) {
	show := func() {
		s := NewSpinner("Scanning a.txt")
		time.Sleep(150 * time.Millisecond)
		s.Stop()
	}
	if out := captureOut(show); out != "" {
		t.Errorf("piped: expected nothing, got %q", out)
	}
	out := onTerminal(t, show)
	if !strings.Contains(out, "Scanning a.txt") || !strings.HasSuffix(out, "\r\033[2K") {
		t.Errorf("terminal: got %q", out)
	}
}

func TestTableLayout(t *testing.T) {
	out := captureOut(func() {
		Table("  ", []string{"Key", "Active"}, [][]string{{"ñandú", "Yes"}, {"b"}})
	})
	if want := "  Key    Active\n  ñandú  Yes\n  b\n"; out != want {
		t.Errorf("got %q, want %q", out, want)
	}
}

func TestRuledTable(t *testing.T) {
	show := func() { RuledTable("  ", []string{"Name", "Key"}, [][]string{{"default", "a"}, {"b", "long"}}) }
	if got, want := captureOut(show), "  Name      Key\n  ──────────────\n  default   a\n  b         long\n"; got != want {
		t.Errorf("piped: got %q, want %q", got, want)
	}
	want := "  \x1b[2mName      Key\x1b[0m\n  \x1b[2m──────────────\x1b[0m\n  \x1b[1mdefault\x1b[0m   a\n  \x1b[1mb\x1b[0m         long\n"
	if got := onTerminal(t, show); got != want {
		t.Errorf("terminal: got %q, want %q", got, want)
	}
}

func TestPlural(t *testing.T) {
	for n, want := range map[uint64]string{0: "0 files", 1: "1 file", 2: "2 files", 1500: "1,500 files"} {
		if got := Plural(n, "file"); got != want {
			t.Errorf("Plural(%d) = %q, want %q", n, got, want)
		}
	}
}
