package terminal

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf8"

	"golang.org/x/term"
)

// Choice is a row of a list to pick from.
type Choice struct {
	// Row is what the list shows, and Answer what stays once it is picked.
	Row, Answer string
}

const chooseHint = "Up and down arrows to move, Enter to pick"

var errCanceled = errors.New("canceled")

// CanAsk reports whether there is a person to ask: both sides are a terminal, and
// one that can move its cursor. NO_COLOR is about color, so it doesn't matter.
func CanAsk() bool {
	in, okIn := stdin.(*os.File)
	out, okOut := stdout.(*os.File)
	return okIn && okOut && term.IsTerminal(int(in.Fd())) && term.IsTerminal(int(out.Fd())) &&
		os.Getenv("TERM") != "dumb"
}

// Choose shows a list, lets the arrow keys move over it, and returns the index of
// the choice that Enter picked. Call it only when CanAsk.
func Choose(question string, choices []Choice) (int, error) {
	in, ok := stdin.(*os.File)
	if !ok {
		return 0, errCanceled
	}
	// raw mode delivers each key as it is pressed, and Ctrl+C as one of them, so
	// that it can't end sc before the terminal is back to normal
	state, err := term.MakeRaw(int(in.Fd()))
	if err != nil {
		return 0, err
	}
	defer func() { _ = term.Restore(int(in.Fd()), state) }()
	return choose(in, stdout, getTerminalWidth(), question, choices)
}

func choose(in io.Reader, out io.Writer, width int, question string, choices []Choice) (int, error) {
	// a line that wraps would throw off the count of lines to draw over
	fit := func(s string) string {
		if utf8.RuneCountInString(s) < width {
			return s
		}
		return string([]rune(s)[:max(width-1, 0)])
	}
	// from the question to the hint
	height := len(choices) + 2

	draw := func(current int) {
		var sb strings.Builder
		sb.WriteString(fit(question) + "\r\n")
		for i, c := range choices {
			if i == current {
				sb.WriteString(highlight(fit(" > "+c.Row+" ")) + "\r\n")
			} else {
				sb.WriteString(fit("   "+c.Row) + "\r\n")
			}
		}
		sb.WriteString("\r\n" + Faint(fit(chooseHint)))
		_, _ = io.WriteString(out, sb.String())
	}
	erase := func() { _, _ = fmt.Fprintf(out, "\r\033[%dA\033[J", height) }

	current := 0
	draw(current)
	keys := bufio.NewReader(in)
	for {
		k, err := readKey(keys)
		if err != nil || k == keyCancel {
			erase()
			_, _ = io.WriteString(out, question+"\r\n")
			if err == nil {
				err = errCanceled
			}
			return 0, err
		}
		switch k {
		case keyEnter:
			erase()
			_, _ = io.WriteString(out, question+" "+Strong(choices[current].Answer)+"\r\n")
			return current, nil
		case keyUp:
			current = (current + len(choices) - 1) % len(choices)
		case keyDown:
			current = (current + 1) % len(choices)
		default:
			continue
		}
		erase()
		draw(current)
	}
}

// highlight marks the current row, which the ">" does on its own without color.
func highlight(row string) string {
	if !IsTTY() {
		return row
	}
	return yellow.code(true) + ink.code(false) + Bold + row + Reset
}

type key int

const (
	keyOther key = iota
	keyUp
	keyDown
	keyEnter
	keyCancel
)

// readKey reads one key press. The arrows arrive as ESC [ A, or as ESC O A from a
// terminal in application mode, with any modifiers as numbers before the letter.
func readKey(r *bufio.Reader) (key, error) {
	b, err := r.ReadByte()
	if err != nil {
		return keyOther, err
	}
	switch b {
	case '\r', '\n':
		return keyEnter, nil
	case 0x03, 0x04: // Ctrl+C and Ctrl+D
		return keyCancel, nil
	case 0x1b:
	default:
		return keyOther, nil
	}

	// Esc on its own does nothing, and must not swallow the key after it
	for b == 0x1b {
		if b, err = r.ReadByte(); err != nil {
			return keyOther, err
		}
	}
	switch b {
	case '[', 'O':
	case 0x03, 0x04: // after an Esc on its own
		return keyCancel, nil
	default:
		return keyOther, nil
	}
	for {
		if b, err = r.ReadByte(); err != nil {
			return keyOther, err
		}
		switch {
		case b == 'A':
			return keyUp, nil
		case b == 'B':
			return keyDown, nil
		case b == 0x03 || b == 0x04:
			return keyCancel, nil
		case b < '0' || b > '?': // the end of some other key
			return keyOther, nil
		}
	}
}
