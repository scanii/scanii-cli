package file

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/uvasoftware/scanii-cli/internal/terminal"
)

// progressTracker renders the progress of a process run. Progress is measured in
// bytes handed to the HTTP transport, which is the only part of the work whose
// completion the CLI can actually observe: once the last byte is sent, the wait
// is on the server, so a single file swaps the bar for a spinner rather than
// sitting at 100%.
//
// A tracker with a nil bar is inert, which is how debug runs are handled — the
// bar would fight with the log stream for the same lines.
type progressTracker struct {
	bar         *terminal.Progress
	isDirectory bool
	filesTotal  uint64
	extraFiles  atomic.Uint64 // files found inside archives while the run goes
	bytesTotal  uint64
	name        string
	async       bool // the API answers before it scans, so there is no analysis to wait for

	mu      sync.Mutex
	spinner *terminal.Spinner
	stopped bool
}

func newProgressTracker(ctx context.Context, isDirectory, async bool, filesTotal, bytesTotal uint64, name string) *progressTracker {
	t := &progressTracker{
		isDirectory: isDirectory,
		async:       async,
		filesTotal:  filesTotal,
		bytesTotal:  bytesTotal,
		name:        name,
	}

	if bytesTotal == 0 || slog.Default().Enabled(ctx, slog.LevelDebug) {
		return t
	}

	t.bar = terminal.NewProgress(t.verb(), bytesTotal)
	t.fileDone(0, 0, 0)
	return t
}

// verb says what is going on, async runs do not scan anything themselves.
func (t *progressTracker) verb() string {
	if t.async {
		return "Sending"
	}
	return "Scanning"
}

// status reports how far a directory run is, and in bold what is worth knowing
// before it ends.
func (t *progressTracker) status(filesDone, withFindings, failed uint64) (status, strong string) {
	if !t.isDirectory {
		return "", ""
	}
	status = fmt.Sprintf("%s of %s", terminal.FormatNumber(int64(filesDone)), terminal.Plural(t.files(), "file")) // #nosec G115 -- file counts, nowhere near MaxInt64
	var parts []string
	if withFindings > 0 {
		parts = append(parts, terminal.FormatNumber(int64(withFindings))+" with findings") // #nosec G115 -- a file count
	}
	if failed > 0 {
		parts = append(parts, terminal.FormatNumber(int64(failed))+" failed") // #nosec G115 -- a file count
	}
	return status, strings.Join(parts, ", ")
}

// addBytes records bytes written to the wire, and the size of each archive as
// it is opened. It is called from one goroutine per in-flight file and from the
// goroutine that reads archives.
func (t *progressTracker) addBytes(n uint64) {
	if t.bar == nil {
		return
	}
	t.bar.Add(n)

	// a single file has nothing left to measure once it is fully uploaded
	if !t.isDirectory && t.bar.Current() >= t.bytesTotal {
		t.analyzing()
	}
}

// addFiles grows the file total by the files an archive turned out to hold.
func (t *progressTracker) addFiles(n uint64) {
	t.extraFiles.Add(n)
}

// files is how many there are to send, as far as known.
func (t *progressTracker) files() uint64 {
	return t.filesTotal + t.extraFiles.Load()
}

// fileDone updates the counts shown alongside the bar in directory mode.
func (t *progressTracker) fileDone(filesDone, withFindings, failed uint64) {
	if t.bar == nil {
		return
	}
	t.bar.SetStatus(t.status(filesDone, withFindings, failed))
}

// analyzing finishes the bar and spins until stop, for the server-side wait that
// follows the upload.
func (t *progressTracker) analyzing() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.stopped || t.spinner != nil {
		return
	}
	t.bar.Done()
	t.spinner = terminal.NewSpinner(fmt.Sprintf("%s %s", t.verb(), terminal.Clean(t.name)))
}

// stop clears any spinner and finishes the bar. It is idempotent, so callers can
// both defer it and call it at the point a result is about to be printed.
func (t *progressTracker) stop() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.stopped {
		return
	}
	t.stopped = true

	if t.spinner != nil {
		t.spinner.Stop()
	}
	if t.bar != nil {
		t.bar.Done()
	}
}
