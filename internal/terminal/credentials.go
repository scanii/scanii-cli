package terminal

import (
	"bufio"
	"io"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ReadCredentials prints a prompt and reads a key:secret from the terminal. It
// shows the key, and a dot for each character of the secret. Call it only when
// CanAsk.
func ReadCredentials(prompt string) (string, error) {
	in, ok := stdin.(*os.File)
	if !ok {
		return "", errCanceled
	}
	restore, err := makeRaw(in)
	if err != nil {
		return "", err
	}
	defer restore()
	return readCredentials(in, stdout, getTerminalWidth(), prompt)
}

func readCredentials(in io.Reader, out io.Writer, width int, prompt string) (string, error) {
	var typed []rune
	draw := func() {
		line := []rune(prompt + maskSecret(string(typed)))
		// a line that wraps cannot be drawn over
		line = line[:min(len(line), max(width-1, 0))]
		_, _ = io.WriteString(out, "\r\033[2K"+string(line))
	}

	draw()
	keys := bufio.NewReader(in)
	for {
		r, _, err := keys.ReadRune()
		if err != nil {
			_, _ = io.WriteString(out, "\r\n")
			return "", err
		}
		switch r {
		case '\r', '\n':
			draw()
			_, _ = io.WriteString(out, "\r\n")
			return string(typed), nil
		case 0x03, 0x04: // Ctrl+C and Ctrl+D
			_, _ = io.WriteString(out, "\r\n")
			return "", errCanceled
		case 0x7f, '\b':
			typed = typed[:max(len(typed)-1, 0)]
		case 0x15: // Ctrl+U
			typed = typed[:0]
		case 0x1b:
			skipSequence(keys)
		default:
			if !unicode.IsControl(r) {
				typed = append(typed, r)
			}
		}
		// what is pasted is drawn once
		if keys.Buffered() == 0 {
			draw()
		}
	}
}

// skipSequence reads the rest of an arrow or another such key after its Esc, so
// that it doesn't end up in the secret. Those arrive in one piece: with nothing
// waiting it was Esc on its own, and what comes next is typed.
func skipSequence(r *bufio.Reader) {
	if r.Buffered() == 0 {
		return
	}
	if b, err := r.ReadByte(); err != nil || (b != '[' && b != 'O') {
		_ = r.UnreadByte()
		return
	}
	for r.Buffered() > 0 {
		if b, err := r.ReadByte(); err != nil || b < '0' || b > '?' {
			return
		}
	}
}

// maskSecret puts a dot in place of each character of the secret. Without a colon
// there is no telling the key from the secret, so all of it is dots.
func maskSecret(credentials string) string {
	key, secret, ok := strings.Cut(credentials, ":")
	if !ok {
		return dots(credentials)
	}
	return Clean(key) + ":" + dots(secret)
}

func dots(s string) string {
	return strings.Repeat("•", utf8.RuneCountInString(s))
}
