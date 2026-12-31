package terminal

import (
	"bufio"
	"io"
	"os"
	"strings"
)

// Confirm asks a question that Enter answers with preferred. Call it only when
// CanAsk.
func Confirm(question string, preferred bool) (bool, error) {
	in, ok := stdin.(*os.File)
	if !ok {
		return false, errCanceled
	}
	// what was typed or pasted before the question isn't an answer to it
	if err := discardInput(in); err != nil {
		return false, err
	}
	return confirm(in, stdout, question, preferred)
}

func confirm(in io.Reader, out io.Writer, question string, preferred bool) (bool, error) {
	hint := " [y/N] "
	if preferred {
		hint = " [Y/n] "
	}
	if _, err := io.WriteString(out, question+hint); err != nil {
		return false, err
	}
	line, err := bufio.NewReader(in).ReadString('\n')
	if err != nil {
		_, _ = io.WriteString(out, "\n")
		return false, errCanceled
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "":
		return preferred, nil
	case "y", "yes":
		return true, nil
	default:
		return false, nil
	}
}
