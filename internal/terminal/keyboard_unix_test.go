//go:build unix

package terminal

import (
	"io"
	"testing"
)

func TestKeyboard(t *testing.T) {
	keyboard, in := openPTY(t)
	testKeyboard(t, in, func(keys string) {
		if _, err := io.WriteString(keyboard, keys); err != nil {
			t.Error(err)
		}
	})
}
