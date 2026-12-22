package terminal

import (
	"testing"
	"time"
)

func TestFormatBytes(t *testing.T) {
	tests := []struct {
		b    uint64
		want string
	}{
		{0, "0 B"},
		{68, "68 B"},
		{999, "999 B"},
		{1000, "1 KB"},
		{1500, "1.5 KB"},
		{1000000, "1 MB"},
		{1200000, "1.2 MB"},
		{1000000000, "1 GB"},
		{1500000000000, "1.5 TB"},
	}
	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			got := FormatBytes(tt.b)
			if got != tt.want {
				t.Fatalf("FormatBytes(%d) = %q, want %q", tt.b, got, tt.want)
			}
		})
	}
}

func TestFormatNumber(t *testing.T) {
	tests := []struct {
		n    int64
		want string
	}{
		{0, "0"},
		{999, "999"},
		{1000, "1,000"},
		{1500, "1,500"},
		{1000000, "1,000,000"},
		{-1500, "-1,500"},
	}
	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			got := FormatNumber(tt.n)
			if got != tt.want {
				t.Fatalf("FormatNumber(%d) = %q, want %q", tt.n, got, tt.want)
			}
		})
	}
}

func TestFormatDuration(t *testing.T) {
	tests := []struct {
		d    time.Duration
		want string
	}{
		{245 * time.Millisecond, "245 ms"},
		{2500 * time.Millisecond, "2.5 s"},
		{1 * time.Second, "1 s"},
		{72 * time.Second, "1.2 min"},
		{5 * time.Minute, "5 min"},
		{3 * time.Hour, "3 h"},
		{25 * time.Hour, "1 d"},
		{500 * time.Microsecond, "500 μs"},
		{48*time.Hour + 12*time.Hour, "2.5 d"},
	}
	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			got := FormatDuration(tt.d)
			if got != tt.want {
				t.Fatalf("FormatDuration(%v) = %q, want %q", tt.d, got, tt.want)
			}
		})
	}
}

func TestFormatTime(t *testing.T) {
	old := time.Local
	time.Local = time.FixedZone("EST", -5*3600)
	defer func() { time.Local = old }()

	for _, in := range []string{"2026-12-22T14:39:05.123456Z", "2026-12-22T14:39:05Z", "2026-12-22T09:39:05-05:00"} {
		if got, want := FormatTime(in), "Dec 22, 2026, 9:39 AM EST"; got != want {
			t.Errorf("FormatTime(%q) = %q, want %q", in, got, want)
		}
		if got, want := FormatTimeSeconds(in), "Dec 22, 2026, 9:39:05 AM EST"; got != want {
			t.Errorf("FormatTimeSeconds(%q) = %q, want %q", in, got, want)
		}
		if got, want := FormatDate(in), "Dec 22, 2026"; got != want {
			t.Errorf("FormatDate(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFormatTimeInvalid(t *testing.T) {
	result := FormatTime("not-a-date")
	if result != "not-a-date" {
		t.Fatalf("expected original string for invalid input, got %q", result)
	}
}
