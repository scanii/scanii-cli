package login

import (
	"context"
	"crypto/subtle"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/uvasoftware/scanii-cli/internal/hosts"
)

const callbackPath = "/callback"

// Linger is how long sc goes on answering after the browser has its page. A
// browser may ask more than once, and the request that the person sees is not
// always the first: with nobody listening it shows that it can't connect.
var Linger = 3 * time.Second

// returned is what the browser brought back: a code, or why there is none and, for
// some reasons, the name of the account it's about.
type returned struct{ code, reason, account string }

// callback is the address on this computer that the portal sends the browser back
// to. It takes one answer, and answers a repeat of it the same way.
type callback struct {
	server  *http.Server
	host    string
	state   string
	answers chan returned
	once    sync.Once
	first   returned
	// page is where to send the browser, set before ready is closed
	page  string
	ready chan struct{}
	// sent is closed when a browser has its page, stopped when sc no longer listens
	sent, stopped chan struct{}
	sentOnce      sync.Once
	finished      bool
}

func listen(state string) (*callback, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	c := &callback{host: l.Addr().String(), state: state, answers: make(chan returned, 1),
		ready: make(chan struct{}), sent: make(chan struct{}), stopped: make(chan struct{})}
	c.server = &http.Server{Handler: c, ReadHeaderTimeout: 10 * time.Second, MaxHeaderBytes: 16 << 10}
	go func() { _ = c.server.Serve(l) }()
	return c, nil
}

// port is all the portal is told: it builds the address itself, and its firewall
// refuses a request that holds one of this computer.
func (c *callback) port() string {
	_, port, _ := net.SplitHostPort(c.host)
	return port
}

// ServeHTTP takes nothing without the right state, not even an error: any page in
// the browser can send a request here.
func (c *callback) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if r.Method != http.MethodGet || r.URL.Path != callbackPath || r.Host != c.host ||
		subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(c.state)) != 1 || (q.Get("code") == "") == (q.Get("error") == "") {
		http.NotFound(w, r)
		return
	}
	answer := returned{code: q.Get("code"), reason: q.Get("error"), account: q.Get("account_name")}
	c.once.Do(func() {
		c.first = answer
		c.answers <- answer
	})
	if answer != c.first {
		http.NotFound(w, r)
		return
	}
	select {
	case <-c.ready:
	case <-r.Context().Done():
		// it's gone, so finish has no page to wait for
		if c.isReady() {
			c.sentOnce.Do(func() { close(c.sent) })
		}
		return
	}
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer") // the address has the code in it
	h.Set("Location", hosts.Portal+"/device/login/"+c.page)
	h.Set("Content-Length", "0")
	w.WriteHeader(http.StatusSeeOther)
	if http.NewResponseController(w).Flush() == nil {
		c.sentOnce.Do(func() { close(c.sent) })
	}
}

func (c *callback) isReady() bool {
	select {
	case <-c.ready:
		return true
	default:
		return false
	}
}

// finish sends the browser to the page that says how it went. It returns once
// the page is on its way, and sc listens for Linger more.
func (c *callback) finish(page string) {
	c.page, c.finished = page, true
	close(c.ready)
	select {
	case <-c.sent:
	case <-time.After(2 * time.Second):
	}
	time.AfterFunc(Linger, func() {
		// brief: a connection that a browser opened and never used would
		// otherwise hold sc for as long as it is given
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer cancel()
		_ = c.server.Shutdown(ctx)
		_ = c.server.Close()
		close(c.stopped)
	})
}

// close stops listening. After an answer it waits until Linger is over, so that
// the program doesn't end before.
func (c *callback) close() {
	if c.finished {
		<-c.stopped
	}
	_ = c.server.Close()
}
