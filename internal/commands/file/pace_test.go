package file

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/uvasoftware/scanii-cli/internal/client"
)

func limitedFor(seconds string) *client.Response {
	return &client.Response{StatusCode: http.StatusTooManyRequests, Header: http.Header{"Retry-After": {seconds}}}
}

func quietPace(most int) (p *pace, said *[]string) {
	p, said = newPace(most), new([]string)
	p.say = func(message string) { *said = append(*said, message) }
	return p, said
}

func TestPace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, said := quietPace(8)
		for range 8 {
			if err := p.start(t.Context()); err != nil {
				t.Fatal(err)
			}
		}
		// refusals of files sent together slow the scan down once
		for range 4 {
			if !p.refused(limitedFor("60"), 1) {
				t.Error("not sent again")
			}
		}
		if p.limit != 4 || len(*said) != 1 {
			t.Errorf("limit %v, want 4, said %q", p.limit, *said)
		}
		// the other four are still on their way, so nothing starts before one ends
		began := time.Now()
		go func() {
			time.Sleep(90 * time.Second)
			p.end(false)
		}()
		if err := p.start(t.Context()); err != nil {
			t.Fatal(err)
		}
		if took := time.Since(began); took != 90*time.Second {
			t.Errorf("started after %s", took)
		}
		p.end(true)
		if p.limit <= 4 {
			t.Errorf("limit %v after a file that went through", p.limit)
		}

		// a canceled scan doesn't wait
		p.refused(limitedFor("60"), 1)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if err := p.start(ctx); !errors.Is(err, context.Canceled) {
			t.Errorf("got %v", err)
		}
		if p.refused(limitedFor("60"), maxAttempts) {
			t.Error("one file never gives up")
		}
	})
}

// A scan that is refused for good ends in minutes, however many files it has.
func TestPaceGivesUp(t *testing.T) {
	for _, seconds := range []string{"", "0", "7", "60", "999999"} {
		synctest.Test(t, func(t *testing.T) {
			p, said := quietPace(32)
			began := time.Now()
			for range 1000 {
				for attempt := 1; ; attempt++ {
					if err := p.start(t.Context()); err != nil {
						t.Fatal(err)
					}
					time.Sleep(time.Millisecond)
					if !p.refused(limitedFor(seconds), attempt) {
						break
					}
				}
			}
			if took := time.Since(began); took > maxStuck+10*time.Second {
				t.Errorf("Retry-After %q: took %s", seconds, took)
			}
			if len(*said) > 2 {
				t.Errorf("said %q", *said)
			}
			// and it waits again once files get through
			_ = p.start(t.Context())
			p.end(true)
			_ = p.start(t.Context())
			if !p.refused(limitedFor("60"), 1) {
				t.Error("it never tries again")
			}
		})
	}
}

func TestPaceWithoutALimit(t *testing.T) {
	p, _ := quietPace(-1)
	for range 100 {
		if err := p.start(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	p.refused(limitedFor("60"), 1)
	if p.limit != 50 {
		t.Errorf("limit %v, want half of what was sent", p.limit)
	}
}

func TestRetryAfter(t *testing.T) {
	for value, want := range map[string][2]time.Duration{
		"7":                             {7 * time.Second, 7 * time.Second},
		"0":                             {0, 0},
		"9999999":                       {maxPause, maxPause},
		"9223372036854775807":           {maxPause, maxPause},
		"":                              {2 * time.Second, 4 * time.Second},
		"-5":                            {2 * time.Second, 4 * time.Second},
		"Mon, 02 Jan 2006 15:04:05 GMT": {0, 0},
	} {
		if got := retryAfter(http.Header{"Retry-After": {value}}, 3); got < want[0] || got > want[1] {
			t.Errorf("%q: got %s", value, got)
		}
	}
}

func TestCountOnce(t *testing.T) {
	var total uint64
	attempts := countOnce(func(n uint64) { total += n })
	for _, reads := range [][]uint64{{10, 20}, {25}, {10, 90}} {
		onBytes := attempts()
		for _, n := range reads {
			onBytes(n)
		}
	}
	if total != 100 {
		t.Errorf("counted %d bytes, want 100", total)
	}
	if countOnce(nil)() != nil {
		t.Error("counts for nobody")
	}
}
