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

func TestPace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := newPace(8)
		for range 8 {
			if err := p.start(t.Context()); err != nil {
				t.Fatal(err)
			}
		}
		// refusals of files sent together slow the scan down once
		for range 4 {
			if wait, again := p.done(limitedFor("60"), 1); wait != time.Minute || !again {
				t.Errorf("got %s, %v", wait, again)
			}
		}
		if p.limit != 4 {
			t.Errorf("limit %v, want 4", p.limit)
		}
		// the other four are still on their way, so nothing starts before they end
		began := time.Now()
		go func() {
			time.Sleep(90 * time.Second)
			p.done(nil, 1)
		}()
		if err := p.start(t.Context()); err != nil {
			t.Fatal(err)
		}
		if took := time.Since(began); took != 90*time.Second {
			t.Errorf("started after %s", took)
		}

		// a canceled scan doesn't wait
		p.done(limitedFor("60"), 1)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if err := p.start(ctx); !errors.Is(err, context.Canceled) {
			t.Errorf("got %v", err)
		}
		if _, again := p.done(limitedFor("60"), maxAttempts); again {
			t.Error("it never gives up")
		}
	})
}

func TestRetryAfter(t *testing.T) {
	for value, want := range map[string][2]time.Duration{
		"7":                             {7 * time.Second, 7 * time.Second},
		"0":                             {0, 0},
		"9999999":                       {maxPause, maxPause},
		"":                              {2 * time.Second, 4 * time.Second},
		"-5":                            {2 * time.Second, 4 * time.Second},
		"Mon, 02 Jan 2006 15:04:05 GMT": {0, 0},
	} {
		if got := retryAfter(http.Header{"Retry-After": {value}}, 3); got < want[0] || got > want[1] {
			t.Errorf("%q: got %s", value, got)
		}
	}
}
