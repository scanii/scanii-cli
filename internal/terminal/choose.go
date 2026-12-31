package terminal

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"golang.org/x/term"
)

// Choice is a row of a list to pick from.
type Choice struct {
	// Row is what the list shows, and Answer what stays once it is picked. Without
	// an Answer, neither it nor the question stays.
	Row, Answer string
}

const chooseHint = "Use up/down arrows to select, Enter to pick, Esc to cancel"

// escWait is how long the rest of an arrow key can take to arrive after its Esc, as
// over a slow connection. Esc on its own takes that long to work.
const escWait = 100 * time.Millisecond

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
	return chooseFrom(question, choices, nil)
}

// ChooseAgain is Choose with the last answer picked already, for Enter to repeat.
func ChooseAgain(question string, choices []Choice, last int) (int, error) {
	return chooseFrom(question, choices, &last)
}

func chooseFrom(question string, choices []Choice, last *int) (int, error) {
	in, ok := stdin.(*os.File)
	if !ok {
		return 0, errCanceled
	}
	restore, err := makeRaw(in)
	if err != nil {
		return 0, err
	}
	if err := discardInput(in); err != nil {
		restore()
		return 0, err
	}
	defer restore()
	width, height := terminalSize()
	more := func() bool { return inputWithin(in, escWait) }
	return choose(in, more, stdout, width, height, question, choices, last)
}

// choose asks more whether anything follows an Esc that came on its own.
func choose(in io.Reader, more func() bool, out io.Writer, width, height int, question string, choices []Choice, last *int) (int, error) {
	// a line that wraps would throw off the count of lines to draw over
	fit := func(s string) string {
		cells := 0
		for i, r := range s {
			if cells += cellsOf(r); cells >= width {
				return s[:i]
			}
		}
		return s
	}
	// a list longer than the screen would scroll out of reach of the drawing over,
	// so only the part around the current choice shows: the question, a blank line and
	// the hint take the other three rows
	shown := min(len(choices), max(height-3, 1))
	top := 0

	draw := func(current int) {
		top = min(max(top, current-shown+1), current)
		var sb strings.Builder
		sb.WriteString(fit(question) + "\r\n")
		for i, c := range choices[top : top+shown] {
			if top+i == current {
				sb.WriteString(highlight(fit(" > "+c.Row+" ")) + "\r\n")
			} else {
				sb.WriteString(fit("   "+c.Row) + "\r\n")
			}
		}
		hint := chooseHint
		if shown < len(choices) {
			hint += fmt.Sprintf(" (%d of %d)", current+1, len(choices))
		}
		sb.WriteString("\r\n" + Faint(fit(hint)))
		_, _ = io.WriteString(out, sb.String())
	}
	erase := func() { _, _ = fmt.Fprintf(out, "\r\033[%dA\033[J", shown+2) }

	current := 0
	moved := last != nil
	if last != nil {
		current = *last
	}
	draw(current)
	keys := bufio.NewReader(in)
	for {
		k, err := readKey(keys, more)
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
			if !moved {
				continue
			}
			erase()
			if answer := choices[current].Answer; answer != "" {
				_, _ = io.WriteString(out, question+" "+Strong(answer)+"\r\n")
			}
			return current, nil
		case keyUp:
			current = (current + len(choices) - 1) % len(choices)
			moved = true
		case keyDown:
			current = (current + 1) % len(choices)
			moved = true
		default:
			continue
		}
		erase()
		draw(current)
	}
}

// cellsOf is how many columns a character takes, or more: many from here on, such
// as Chinese and emoji, take two.
func cellsOf(r rune) int {
	if r >= 0x1100 {
		return 2
	}
	return 1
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
// Any other Esc is the key itself, even with the next key right behind it: an Enter
// after it must not pick anything.
func readKey(r *bufio.Reader, more func() bool) (key, error) {
	b, err := r.ReadByte()
	if err != nil {
		return keyOther, err
	}
	switch b {
	case '\r': // a \n is what is left of a pasted line, Enter never sends it
		return keyEnter, nil
	case 0x03, 0x04: // Ctrl+C and Ctrl+D
		return keyCancel, nil
	case 0x1b:
	default:
		return keyOther, nil
	}

	if r.Buffered() == 0 && !more() {
		return keyCancel, nil
	}
	if b, err = r.ReadByte(); err != nil {
		return keyOther, err
	}
	if b != '[' && b != 'O' {
		return keyCancel, nil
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
		case b == 0x1b: // the key before it never ended
			_ = r.UnreadByte() // it was just read
			return readKey(r, more)
		case b < '0' || b > '?': // the end of some other key
			return keyOther, nil
		}
	}
}
