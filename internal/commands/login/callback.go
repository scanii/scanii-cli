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

// returned is what the browser brought back: a code, or why there is none and, for
// some reasons, the name of the account it's about.
type returned struct{ code, reason, account string }

// callback is the address on this computer that the portal sends the browser back
// to. It takes one answer.
type callback struct {
	server  *http.Server
	host    string
	state   string
	answers chan returned
	// page is where to send the browser once the terminal knows how it went
	page chan string
	once sync.Once
}

func listen(state string) (*callback, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	c := &callback{host: l.Addr().String(), state: state, answers: make(chan returned, 1), page: make(chan string, 1)}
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
	first := false
	c.once.Do(func() { first = true })
	if !first {
		http.NotFound(w, r)
		return
	}
	c.answers <- returned{code: q.Get("code"), reason: q.Get("error"), account: q.Get("account_name")}
	page := <-c.page
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer") // the address has the code in it
	h.Set("Location", hosts.Portal+"/device/login/"+page)
	w.WriteHeader(http.StatusSeeOther)
}

// finish sends the browser to the page that says how it went, and stops listening.
func (c *callback) finish(page string) {
	select {
	case c.page <- page:
	default:
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = c.server.Shutdown(ctx)
}

func (c *callback) close() { _ = c.server.Close() }
