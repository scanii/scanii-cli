package terminal

import (
	"bytes"
	"strings"
	"testing"
)

// captureOut replaces stdout with a buffer, runs the action, and returns the output.
func captureOut(action func()) string {
	var buf bytes.Buffer
	old := stdout
	stdout = &buf
	// Force non-TTY since buffer is not a terminal
	ttyOnce.Do(func() { ttyResult = false })
	defer func() { stdout = old }()
	action()
	return buf.String()
}

// captureErr replaces stderr with a buffer, runs the action, and returns the output.
func captureErr(action func()) string {
	var buf bytes.Buffer
	old := stderr
	stderr = &buf
	defer func() { stderr = old }()
	action()
	return buf.String()
}

func TestSuccess(t *testing.T) {
	out := captureOut(func() { Success("Token deleted") })
	if !strings.Contains(out, "✔") {
		t.Fatalf("expected checkmark, got %q", out)
	}
	if !strings.Contains(out, "Token deleted") {
		t.Fatalf("expected message, got %q", out)
	}
}

func TestWarn(t *testing.T) {
	out := captureOut(func() { Warn("token expiring") })
	if !strings.Contains(out, "Warning:") {
		t.Fatalf("expected Warning: prefix, got %q", out)
	}
	if !strings.Contains(out, "token expiring") {
		t.Fatalf("expected message, got %q", out)
	}
}

func TestTable(t *testing.T) {
	out := captureOut(func() {
		Table("  ", []string{"NAME", "STATUS"}, [][]string{{"tok-1", "active"}, {"tok-2", "expired"}})
	})
	if !strings.Contains(out, "NAME") {
		t.Fatalf("expected header NAME, got %q", out)
	}
	if !strings.Contains(out, "tok-1") {
		t.Fatalf("expected tok-1, got %q", out)
	}
	if !strings.Contains(out, "expired") {
		t.Fatalf("expected expired, got %q", out)
	}
}

func TestSpinnerDoubleStop(t *testing.T) {
	// Ensure double-stop doesn't panic
	captureOut(func() {
		s := NewSpinner("Test")
		s.Stop()
		s.Stop()
	})
}

func TestToString(t *testing.T) {
	result := ToString(Red, "hello")
	if !strings.Contains(result, "hello") {
		t.Fatalf("expected text, got %q", result)
	}
	if !strings.HasPrefix(result, Red) {
		t.Fatalf("expected red prefix, got %q", result)
	}
	if !strings.HasSuffix(result, Reset) {
		t.Fatalf("expected reset suffix, got %q", result)
	}
}

func TestToStringEmptyColor(t *testing.T) {
	result := ToString("", "hello", " world")
	if result != "hello world" {
		t.Fatalf("expected plain text, got %q", result)
	}
}
