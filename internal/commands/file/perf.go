package file

import (
	"fmt"
	"sync"
	"time"

	"github.com/uvasoftware/scanii-cli/internal/client"
	"github.com/uvasoftware/scanii-cli/internal/terminal"
)

// perfLabelWidth is wide enough for the longest phase label below.
const perfLabelWidth = 21

// perfReport accumulates the timing breakdown of the requests a run made, so
// that --perf can report where the wall clock actually went. A directory run
// makes one request per file, so the report averages: the interesting question
// over a thousand files is what a typical one cost, not what they cost summed.
//
// Results arrive from one goroutine per in-flight file, hence the lock.
type perfReport struct {
	mu        sync.Mutex
	requests  int
	reused    int
	requestID string
	total     client.Timings
}

// add records one request. A request that never reached the API carries nothing
// to report and is left out rather than averaged in as zeroes.
//
// A nil report drops what it is given, so that the commands which take one can
// be called without one.
func (p *perfReport) add(timings client.Timings, requestID string) {
	if p == nil || !timings.Complete {
		return
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	p.requests++
	p.requestID = requestID
	if timings.Reused {
		p.reused++
	}
	p.total.DNS += timings.DNS
	p.total.Connect += timings.Connect
	p.total.TLS += timings.TLS
	p.total.RequestTransfer += timings.RequestTransfer
	p.total.ServerProcessing += timings.ServerProcessing
	p.total.ResponseTransfer += timings.ResponseTransfer
	p.total.Total += timings.Total
}

// addResponse records the request that produced resp.
func (p *perfReport) addResponse(resp *client.Response) {
	p.add(resp.Timings, resp.RequestID())
}

// mean reports the average exchange, and how many exchanges it averages over.
func (p *perfReport) mean() (avg client.Timings, requests int) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.requests == 0 {
		return client.Timings{}, 0
	}

	n := time.Duration(p.requests)
	return client.Timings{
		DNS:              p.total.DNS / n,
		Connect:          p.total.Connect / n,
		TLS:              p.total.TLS / n,
		RequestTransfer:  p.total.RequestTransfer / n,
		ServerProcessing: p.total.ServerProcessing / n,
		ResponseTransfer: p.total.ResponseTransfer / n,
		Total:            p.total.Total / n,
	}, p.requests
}

// print writes the performance summary. elapsed is the wall clock of the whole
// run, which is only comparable to a single request: a directory run overlaps
// its requests, so its elapsed time is not their sum.
func (p *perfReport) print(elapsed time.Duration) {
	// which has it in the result
	if terminal.IsJSON() {
		return
	}
	mean, requests := p.mean()

	p.mu.Lock()
	requestID, reused := p.requestID, p.reused
	p.mu.Unlock()

	terminal.Print()
	if requests == 0 {
		terminal.Print(terminal.Strong("Performance"))
		terminal.Print("  No request reached the API, so there is nothing to report.")
		return
	}

	count := func(n int) string { return terminal.FormatNumber(int64(n)) }
	if requests == 1 {
		terminal.Print(terminal.Strong("Performance"))
		terminal.Fields(perfLabelWidth, []terminal.Row{{Name: "Request ID", Value: terminal.Clean(requestID)}})
	} else {
		terminal.Print(terminal.Strong(fmt.Sprintf("Performance (mean of %s requests)", count(requests))))
	}

	terminal.Fields(perfLabelWidth, []terminal.Row{
		{Name: "DNS", Value: perfDuration(mean.DNS)},
		{Name: "TCP connect", Value: perfDuration(mean.Connect)},
		{Name: "TLS handshake", Value: perfDuration(mean.TLS)},
		{Name: "Request transfer", Value: perfDuration(mean.RequestTransfer)},
		{Name: "Server processing", Value: perfDuration(mean.ServerProcessing)},
		{Name: "Response transfer", Value: perfDuration(mean.ResponseTransfer)},
	})
	terminal.Print("  ", terminal.Strong(fmt.Sprintf("%-*s%s", perfLabelWidth, "Total", perfDuration(mean.Total))))

	if requests > 1 {
		terminal.Fields(perfLabelWidth, []terminal.Row{{Name: "Connections", Value: count(reused) + " of " + count(requests) + " reused"}})
		return
	}
	// whatever the run spent outside the exchange (opening and hashing the file,
	// assembling the multipart body, printing the result) is time the API never
	// sees, and is the first thing to look at when the CLI feels slower than the
	// server says it was
	if overhead := elapsed - mean.Total; overhead > 0 {
		terminal.Fields(perfLabelWidth, []terminal.Row{{Name: "Client overhead", Value: perfDuration(overhead)}})
	}
	// the phases that establish a connection read as n/a on a pooled one, which
	// is worth explaining rather than leaving to look like a measurement failure
	connection := "new"
	if reused == 1 {
		connection = "reused"
	}
	terminal.Fields(perfLabelWidth, []terminal.Row{{Name: "Connection", Value: connection}})
}

// perfDuration reports a phase that did not happen as n/a rather than as "0 s".
// A pooled connection resolves no name, and reading that as an infinitely fast
// lookup is worse than reading nothing at all.
func perfDuration(d time.Duration) string {
	if d == 0 {
		return "n/a"
	}
	return terminal.FormatDuration(d)
}
