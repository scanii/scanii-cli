package file

import (
	"context"
	"math"
	"math/rand/v2"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/uvasoftware/scanii-cli/internal/client"
	"github.com/uvasoftware/scanii-cli/internal/terminal"
)

const (
	// maxAttempts is how often one file is sent before a 429 is its result.
	maxAttempts = 8
	// maxStuck is how long a scan goes on without any file getting through. After
	// that every 429 is a result, so that a script doesn't hang for hours.
	maxStuck = 5 * time.Minute
	maxPause = 2 * time.Minute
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
	// stuckSince is the first 429 after the last file that went through
	stuckSince time.Time
	gaveUp     bool
	told       bool
	// say prints a message for people
	say func(message string)
	// changed is closed and replaced when a file can have its turn
	changed chan struct{}
}

// newPace starts with most files at once, any number when it is negative.
func newPace(most int) *pace {
	limit := float64(most)
	if most < 0 {
		limit = math.MaxInt32
	}
	return &pace{limit: limit, most: limit, say: terminal.Say, changed: make(chan struct{})}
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

		var wake <-chan time.Time
		if pause > 0 {
			wake = time.After(pause)
		}
		select {
		case <-changed:
		case <-wake:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// end ends the turn of a file that isn't sent again. through is whether the API
// took it.
func (p *pace) end(through bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.inFlight--
	if through {
		p.limit = min(p.limit+1/p.limit, p.most)
		p.stuckSince, p.gaveUp = time.Time{}, false
	}
	p.wake()
}

// refused ends the turn of a file that the API answered with a 429, and reports
// whether to send it once more.
func (p *pace) refused(limited *client.Response, attempt int) (again bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	defer p.wake()
	sent := float64(p.inFlight)
	p.inFlight--

	now := time.Now()
	if p.stuckSince.IsZero() {
		p.stuckSince = now
	}
	wait := retryAfter(limited.Header, attempt)
	if !p.gaveUp && now.Add(wait).Sub(p.stuckSince) > maxStuck {
		p.gaveUp, p.until = true, now
		p.say("Still too many requests after several minutes, so sc stopped trying again. Run the command again later for the files that failed.")
	}
	if p.gaveUp {
		return false
	}

	// the files that were on their way together count as one slowdown
	if now.After(p.until) {
		p.limit = max(min(p.limit, sent)/2, 1)
	}
	if until := now.Add(wait); until.After(p.until) {
		p.until = until
	}
	if !p.told {
		p.told = true
		message := "Too many requests. sc is going on more slowly."
		if wait > 0 {
			message = "Too many requests. sc is waiting " + terminal.Plural(uint64(math.Ceil(wait.Seconds())), "second") + ", then going on more slowly."
		}
		p.say(message)
	}
	return attempt < maxAttempts
}

func (p *pace) wake() {
	close(p.changed)
	p.changed = make(chan struct{})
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

// countOnce passes on the bytes of a file that is sent more than once as if it
// was sent once: it returns what each attempt has to call.
func countOnce(onBytes func(n uint64)) (attempt func() func(n uint64)) {
	var counted uint64
	return func() func(n uint64) {
		if onBytes == nil {
			return nil
		}
		var sent uint64
		return func(n uint64) {
			sent += n
			if sent > counted {
				onBytes(sent - counted)
				counted = sent
			}
		}
	}
}
