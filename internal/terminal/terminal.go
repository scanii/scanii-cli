// Package terminal provides styled CLI output with TTY-aware ANSI colors,
// progress indicators, and spinners. Ported from the Java CLI's Terminal class.
package terminal

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"golang.org/x/term"
)

// ANSI color and style constants
const (
	Reset = "\033[0m"

	Bold = "\033[1m"
	Dim  = "\033[2m"

	Default = "\033[39m"
	Black   = "\033[30m"
	Red     = "\033[31m"
	Green   = "\033[32m"
	Yellow  = "\033[33m"
	Blue    = "\033[34m"
	Magenta = "\033[35m"
	Cyan    = "\033[36m"
	White   = "\033[37m"

	BrightBlack   = "\033[90m"
	BrightRed     = "\033[91m"
	BrightGreen   = "\033[92m"
	BrightYellow  = "\033[93m"
	BrightBlue    = "\033[94m"
	BrightMagenta = "\033[95m"
	BrightCyan    = "\033[96m"
	BrightWhite   = "\033[97m"
)

const (
	blockFilled   = '█'
	barCells      = 38
	errorPrefix   = "Error: "
	maxErrorWidth = 92
)

var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

// stdout and stderr are the output writers. Tests can replace these to capture output.
var stdout io.Writer = os.Stdout
var stderr io.Writer = os.Stderr
var stdin io.Reader = os.Stdin

// ttyOnce caches the TTY detection result.
var ttyOnce sync.Once
var ttyResult bool

// stderrIsTerminal is separate: "sc ... 2> errors.txt" leaves stdout a terminal.
var stderrIsTerminal = sync.OnceValue(func() bool { return isTerminal(stderr) })

// stderrIsScreen is true with NO_COLOR as well: it is about line breaks, which
// are for people reading, not about escape sequences.
var stderrIsScreen = sync.OnceValue(func() bool {
	f, ok := stderr.(*os.File)
	return ok && term.IsTerminal(int(f.Fd()))
})

// IsTTY returns true if stdout is a terminal and color output is not suppressed.
func IsTTY() bool {
	ttyOnce.Do(func() { ttyResult = isTerminal(stdout) })
	return ttyResult
}

// getTerminalWidth returns the width of the terminal, defaulting to 80.
func getTerminalWidth() int {
	width, _ := terminalSize()
	return width
}

// terminalSize returns the columns and rows of the terminal, defaulting to 80 by 24.
func terminalSize() (width, height int) {
	width, height = 80, 24
	if f, ok := stdout.(*os.File); ok {
		if w, h, err := term.GetSize(int(f.Fd())); err == nil {
			if w > 0 {
				width = w
			}
			if h > 0 {
				height = h
			}
		}
	}
	return width, height
}

// ToString wraps text with the given ANSI color code. This function does NOT
// respect TTY detection — it always applies the color. Used by the log handler
// which manages its own output destination.
func ToString(color string, parts ...string) string {
	if color == "" {
		return strings.Join(parts, "")
	}
	return color + strings.Join(parts, "") + Reset
}

// styled wraps text with ANSI codes only when output is a TTY.
func styled(code, text string) string {
	if !IsTTY() {
		return text
	}
	return code + text + Reset
}

// Success prints a green checkmark followed by the message.
func Success(message string) {
	_, _ = fmt.Fprintf(stdout, "%s %s\n", styled(Green, "✔"), message)
}

// ErrShown ends a command with a failure that its output already explains.
var ErrShown = errors.New("the error was already shown")

// Header opens the output of a command.
func Header(text string) {
	if IsTTY() {
		_, _ = fmt.Fprintf(stdout, "%s %s\n", labelSC, text)
		return
	}
	_, _ = fmt.Fprintf(stdout, "sc: %s\n", text)
}

// AccountHeader opens the output of a command that uses an account. JSON has
// both in it.
func AccountHeader(endpoint, who string) {
	if IsJSON() {
		return
	}
	Header(Faint(Clean(fmt.Sprintf("%s, %s", endpoint, who))))
}

// Print writes one line, or a blank one without arguments, to stdout. The text
// is written as it is: wrap what sc did not write in Clean.
func Print(parts ...string) {
	_, _ = fmt.Fprintln(stdout, strings.Join(parts, ""))
}

// Row is a name and its value. Fields leaves it out when it has no value.
type Row struct{ Name, Value string }

// Fields prints rows with their values lined up, width characters after the start
// of the names.
func Fields(width int, rows []Row) {
	for _, r := range rows {
		if r.Value != "" {
			_, _ = fmt.Fprintf(stdout, "  %-*s%s\n", width, r.Name, r.Value)
		}
	}
}

// Result prints a labeled line for a file, without a name when it is not known,
// and the details under it.
func Result(label Label, name string, details ...string) {
	indent := "  "
	if IsTTY() {
		boldName := ""
		if name != "" {
			boldName = Strong(name)
		}
		_, _ = fmt.Fprintln(stdout, strings.TrimRight(label.String()+" "+boldName, " "))
	} else {
		// without the background, lining the details up is what sets the label apart
		indent = strings.Repeat(" ", len(label.text)+2)
		_, _ = fmt.Fprintln(stdout, strings.TrimRight(label.String()+"  "+name, " "))
	}
	for _, d := range details {
		_, _ = fmt.Fprintf(stdout, "%s%s\n", indent, d)
	}
}

// Error prints what went wrong to stderr. The lines of a Message are only broken
// up to fit when a terminal shows them.
func Error(err error) {
	var m *Message
	if !errors.As(err, &m) || err.Error() != m.Error() {
		m = NewMessage(err.Error())
	}
	color := stderrIsTerminal()
	if !color && !stderrIsScreen() {
		_, _ = fmt.Fprintf(stderr, "%s%s\n", errorPrefix, m)
		return
	}
	width := min(getTerminalWidth(), maxErrorWidth) - len(errorPrefix)
	width = max(width, 20)
	lines := m.wrap(width)
	prefix := errorPrefix
	if color {
		prefix = ToString(Red, strings.TrimSpace(errorPrefix)) + " "
	}
	_, _ = fmt.Fprintf(stderr, "%s%s\n", prefix, strings.Join(lines, "\n"+strings.Repeat(" ", len(errorPrefix))))
	for _, l := range m.more {
		indent := ""
		if len(l.parts) > 0 {
			indent = strings.Repeat(" ", l.indent)
		}
		for _, line := range l.wrap(width + len(errorPrefix) - l.indent) {
			_, _ = fmt.Fprintf(stderr, "%s%s\n", indent, line)
		}
	}
}

// Warn prints a "Warning:" prefix.
func Warn(message string) {
	_, _ = fmt.Fprintf(stdout, "%s %s\n", Strong("Warning:"), message)
}

// Say tells people on stderr what is going on while a command runs.
func Say(message string) {
	ClearLine()
	_, _ = fmt.Fprintln(stderr, message)
}

// Note tells a person on stderr what is going on, apart from the result.
func Note(message string) {
	if stderrIsScreen() {
		_, _ = fmt.Fprintln(stderr, message)
	}
}

// ClearLine erases the current line, so that a message can be printed over a
// progress bar without leaving half a bar behind it. It is a no-op when output
// is not a terminal, where there is no line to overwrite.
func ClearLine() {
	if !IsTTY() {
		return
	}
	_, _ = fmt.Fprint(stdout, "\r\033[2K")
}

// Table prints an auto-aligned table with dim headers, each line starting with
// indent.
func Table(indent string, headers []string, rows [][]string) {
	printTable(indent, headers, rows, 2, false)
}

// RuledTable is Table with more room between the columns, a line under the
// headers and the first column in bold, for rows to be found by their name.
func RuledTable(indent string, headers []string, rows [][]string) {
	printTable(indent, headers, rows, 3, true)
}

func printTable(indent string, headers []string, rows [][]string, gap int, ruled bool) {
	widths := make([]int, len(headers))
	for _, row := range append([][]string{headers}, rows...) {
		for c := range min(len(row), len(widths)) {
			widths[c] = max(widths[c], utf8.RuneCountInString(row[c]))
		}
	}

	line := func(row []string, first func(string) string) string {
		var sb strings.Builder
		for c := range widths {
			cell := ""
			if c < len(row) {
				cell = row[c]
			}
			padding := strings.Repeat(" ", widths[c]-utf8.RuneCountInString(cell)+gap)
			if c == 0 {
				cell = first(cell)
			}
			sb.WriteString(cell + padding)
		}
		return strings.TrimRight(sb.String(), " ")
	}
	plain := func(s string) string { return s }

	_, _ = fmt.Fprintf(stdout, "%s%s\n", indent, Faint(line(headers, plain)))
	first := plain
	if ruled {
		first = Strong
		total := gap * (len(widths) - 1)
		for _, w := range widths {
			total += w
		}
		_, _ = fmt.Fprintf(stdout, "%s%s\n", indent, Faint(strings.Repeat("─", total)))
	}
	for _, row := range rows {
		_, _ = fmt.Fprintf(stdout, "%s%s\n", indent, line(row, first))
	}
}

// renderProgress draws a single frame of a progress bar over the current line.
// Anywhere but on a terminal it draws nothing: the result says all there is to.
func renderProgress(label string, current, total uint64, status, strong string) {
	if !IsTTY() || total == 0 {
		return
	}
	current = min(current, total)

	stats := fmt.Sprintf("  %d%%", percentOf(current, total))
	if status != "" {
		stats += "  " + status
	}
	length := utf8.RuneCountInString(label) + 2 + len(stats)
	if strong != "" {
		stats += "  " + Strong(strong)
		length += 2 + len(strong)
	}
	// a line that wraps cannot be drawn over, so the bar gives way
	width := max(min(barCells, getTerminalWidth()-length-1), 1)
	_, _ = fmt.Fprintf(stdout, "\r\033[2K%s  %s%s", label, Bar(float64(current), float64(total), width), stats)
}

func percentOf(current, total uint64) int {
	if total == 0 {
		return 0
	}
	return int(float64(current) / float64(total) * 100)
}

// Spinner displays an animated braille spinner with a message.
type Spinner struct {
	message string
	done    chan struct{}
	drawing sync.WaitGroup
	stopped atomic.Bool
}

// NewSpinner creates and starts a new spinner, which only shows on a terminal.
func NewSpinner(message string) *Spinner {
	s := &Spinner{
		message: message,
		done:    make(chan struct{}),
	}

	if !IsTTY() {
		return s
	}

	s.drawing.Go(func() {
		frame := 0
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-s.done:
				return
			case <-ticker.C:
				f := spinnerFrames[frame%len(spinnerFrames)]
				_, _ = fmt.Fprintf(stdout, "\r\033[2K%s %s", f, s.message)
				frame++
			}
		}
	})

	return s
}

// Stop halts the spinner animation and clears the line.
func (s *Spinner) Stop() {
	if s.stopped.CompareAndSwap(false, true) {
		close(s.done)
		// a last frame must not land on top of what is printed next
		s.drawing.Wait()
		if IsTTY() {
			_, _ = fmt.Fprint(stdout, "\r\033[2K")
		}
	}
}
