package terminal

import (
	"strings"
	"sync"
	"testing"
)

func TestProgressOnATerminal(t *testing.T) {
	out := onTerminal(t, func() {
		p := NewProgress("Scanning", 1000)
		p.SetStatus("7 of 12 files", "1 with findings")
		p.lastDraw = p.lastDraw.Add(-1)
		p.Add(580)
		p.Done()
	})
	for _, want := range []string{"Scanning  ", "  0%  7 of 12 files  " + Bold + "1 with findings" + Reset} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q: %q", want, out)
		}
	}
	// the result takes the place of the bar
	if !strings.HasSuffix(out, "\r\033[2K") || strings.Contains(out, "\n") {
		t.Errorf("expected the bar to be cleared, got %q", out)
	}
}

func TestProgressDrawsNothingWhenPiped(t *testing.T) {
	out := captureOut(func() {
		p := NewProgress("Scanning", 1000)
		p.Add(400)
		p.SetStatus("1 of 2 files", "")
		p.Done()
	})
	if out != "" {
		t.Fatalf("expected no output, got %q", out)
	}
}

func TestProgressStopsAfterDone(t *testing.T) {
	out := onTerminal(t, func() {
		p := NewProgress("Scanning", 10)
		p.Done()
		p.Done()
		p.Add(10)
	})
	// nothing was ever drawn, so there is nothing to clear either
	if out != "" {
		t.Fatalf("expected no output, got %q", out)
	}
}

func TestProgressZeroTotal(t *testing.T) {
	out := onTerminal(t, func() {
		p := NewProgress("Scanning", 0)
		p.Add(10)
		p.Done()
	})
	if out != "" {
		t.Fatalf("expected no output for a zero total, got %q", out)
	}
}

func TestProgressClampsOvershoot(t *testing.T) {
	// a file that grows between stat and read must not panic or exceed 100%
	out := onTerminal(t, func() {
		p := NewProgress("Scanning", 100)
		p.Add(250)
		p.Done()
	})
	if !strings.Contains(out, "  100%") {
		t.Fatalf("expected the bar to clamp at 100%%, got %q", out)
	}
}

func TestProgressCurrent(t *testing.T) {
	p := NewProgress("Scanning", 100)
	p.Add(30)
	p.Add(20)
	if p.Current() != 50 {
		t.Fatalf("expected 50 bytes, got %d", p.Current())
	}
}

func TestProgressConcurrentAdd(t *testing.T) {
	// directory mode reports bytes from one goroutine per in-flight file
	onTerminal(t, func() {
		p := NewProgress("Scanning", 10_000)
		var wg sync.WaitGroup
		for range 10 {
			wg.Go(func() {
				for range 100 {
					p.Add(1)
				}
			})
		}
		wg.Wait()
		p.Done()

		if p.Current() != 1000 {
			t.Errorf("expected 1000 bytes, got %d", p.Current())
		}
	})
}
