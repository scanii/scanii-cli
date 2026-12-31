package file

import (
	"context"
	"math/rand/v2"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/uvasoftware/scanii-cli/internal/client"
)

const (
	// maxAttempts is how often one file is sent before a 429 is its result.
	maxAttempts = 8
	maxPause    = 2 * time.Minute
)

// pace slows a scan down when the API says there are too many requests: all
// files wait as long as it asks, and then fewer are sent at once. Each file that
// goes through makes room for a little more.
type pace struct {
	mu       sync.Mutex
	limit    float64
	most     float64
	inFlight int
	until    time.Time
	// changed is closed and replaced when a file can have its turn
	changed chan struct{}
}

func newPace(most int) *pace {
	most = max(most, 1)
	return &pace{limit: float64(most), most: float64(most), changed: make(chan struct{})}
}

// start waits for the turn of a file.
func (p *pace) start(ctx context.Context) error {
	for {
		p.mu.Lock()
		pause := time.Until(p.until)
		if pause <= 0 && p.inFlight < int(p.limit) {
			p.inFlight++
			p.mu.Unlock()
			return nil
		}
		changed := p.changed
		p.mu.Unlock()

		timer := time.NewTimer(max(pause, 0))
		wake := timer.C
		if pause <= 0 {
			wake = nil
		}
		select {
		case <-changed:
		case <-wake:
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		}
		timer.Stop()
	}
}

// done ends the turn of a file. limited is the API's answer when it was a 429,
// and again whether to send the file once more after the wait.
func (p *pace) done(limited *client.Response, attempt int) (wait time.Duration, again bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	defer func() {
		close(p.changed)
		p.changed = make(chan struct{})
	}()
	p.inFlight--
	if limited == nil {
		p.limit = min(p.limit+1/p.limit, p.most)
		return 0, false
	}
	wait = retryAfter(limited.Header, attempt)
	now := time.Now()
	// the files that were on their way together count as one slowdown
	if now.After(p.until) {
		p.limit = max(p.limit/2, 1)
	}
	if until := now.Add(wait); until.After(p.until) {
		p.until = until
	}
	return wait, attempt < maxAttempts
}

// retryAfter is how long the API asks to wait, or a guess that doubles.
func retryAfter(h http.Header, attempt int) time.Duration {
	value := h.Get("Retry-After")
	if seconds, err := strconv.Atoi(value); err == nil && seconds >= 0 {
		return min(time.Duration(min(seconds, 3600))*time.Second, maxPause)
	}
	if at, err := http.ParseTime(value); err == nil {
		return min(max(time.Until(at), 0), maxPause)
	}
	guess := min(time.Second<<(attempt-1), 30*time.Second)
	return guess/2 + rand.N(guess/2) // #nosec G404 -- spreads retries, not a secret
}
