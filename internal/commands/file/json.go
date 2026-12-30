package file

import (
	"cmp"
	"fmt"
	"slices"
	"time"

	"github.com/uvasoftware/scanii-cli/internal/cli"
	"github.com/uvasoftware/scanii-cli/internal/commands/profile"
	"github.com/uvasoftware/scanii-cli/internal/terminal"
)

// What came of a file. Only outcomeFindings and outcomeNoFindings are the result
// of a scan.
const (
	outcomeFindings   = "findings"
	outcomeNoFindings = "no_findings"
	outcomeFailed     = "failed"
	outcomePending    = "pending"
	outcomeNotScanned = "not_scanned"
)

// The JSON here is documented in the README, and scripts rely on it: a field can
// be added, but changing or removing one needs a major release.
type scanJSON struct {
	profile.PlaceJSON
	Files       []fileJSON     `json:"files"`
	Summary     summaryJSON    `json:"summary"`
	Performance *perfJSON      `json:"performance,omitempty"`
	Error       *cli.JSONError `json:"error"`
}

type fileJSON struct {
	Path        *string           `json:"path"`
	Result      string            `json:"result"`
	Findings    []string          `json:"findings"`
	Error       *cli.JSONError    `json:"error"`
	ID          *string           `json:"id"`
	ScannedAt   *string           `json:"scanned_at"`
	ContentType *string           `json:"content_type"`
	Size        *uint64           `json:"size"`
	SHA1        *string           `json:"sha1"`
	SHA256      *string           `json:"sha256"`
	Metadata    map[string]string `json:"metadata"`
}

type summaryJSON struct {
	Files       int    `json:"files"`
	Findings    int    `json:"findings"`
	NoFindings  int    `json:"no_findings"`
	Failed      int    `json:"failed"`
	Pending     int    `json:"pending"`
	NotScanned  int    `json:"not_scanned"`
	SymlinkDirs uint64 `json:"symlink_dirs_skipped,omitempty"`
	DurationMS  int64  `json:"duration_ms"`
}

type traceJSON struct {
	profile.PlaceJSON
	ID          string           `json:"id"`
	Events      []traceEventJSON `json:"events"`
	Performance *perfJSON        `json:"performance,omitempty"`
}

type traceEventJSON struct {
	Timestamp *string `json:"timestamp"`
	Message   *string `json:"message"`
}

type deletedJSON struct {
	profile.PlaceJSON
	ID          string    `json:"id"`
	Deleted     bool      `json:"deleted"`
	Performance *perfJSON `json:"performance,omitempty"`
}

// perfJSON is the mean of the requests a command made. A phase that did not
// happen is null, as resolving a name is on a connection that was open already.
type perfJSON struct {
	Requests           int      `json:"requests"`
	ReusedConnections  int      `json:"reused_connections"`
	RequestID          *string  `json:"request_id"`
	DNSMS              *float64 `json:"dns_ms"`
	ConnectMS          *float64 `json:"connect_ms"`
	TLSMS              *float64 `json:"tls_ms"`
	RequestTransferMS  *float64 `json:"request_transfer_ms"`
	ServerProcessingMS *float64 `json:"server_processing_ms"`
	ResponseTransferMS *float64 `json:"response_transfer_ms"`
	TotalMS            *float64 `json:"total_ms"`
}

// outcome says what came of a file that was sent. Having no findings takes a
// list that says so: anything less is not a result.
func (r *resultRecord) outcome() string {
	switch {
	case r.err != nil:
		return outcomeFailed
	case r.pending || r.findings == nil:
		return outcomePending
	case len(r.findings) > 0:
		return outcomeFindings
	default:
		return outcomeNoFindings
	}
}

func newFileJSON(r *resultRecord, outcome string) fileJSON {
	f := fileJSON{Path: cli.Known(r.path), Result: outcome, Metadata: map[string]string{}}
	if r.sized {
		f.Size = &r.contentLength
	}
	if outcome == outcomeNotScanned {
		return f
	}

	f.ID = cli.Known(r.id)
	f.ContentType = cli.Known(r.contentType)
	f.SHA1 = cli.Known(r.checksum)
	f.SHA256 = cli.Known(r.sha256)
	if r.metadata != nil {
		f.Metadata = r.metadata
	}
	switch outcome {
	case outcomeFindings, outcomeNoFindings:
		f.Findings = r.findings
		f.ScannedAt = cli.JSONTime(&r.creationDate)
	case outcomeFailed:
		f.Error = cli.NewJSONError(r.err)
		// the API can take a request and still fail to scan the file
		if f.Error.RequestID == nil {
			f.Error.RequestID = cli.Known(r.requestID)
		}
	}
	return f
}

// fileOutcome is a file and what came of it.
type fileOutcome struct {
	*resultRecord
	outcome string
}

func outcomes(list []resultRecord) []fileOutcome {
	files := make([]fileOutcome, len(list))
	for i := range list {
		files[i] = fileOutcome{&list[i], list[i].outcome()}
	}
	return files
}

// writeFiles writes the files along with their counts. stopped is what ended the
// run, not what is wrong with one of the files.
func writeFiles(p *profile.Profile, files []fileOutcome, took time.Duration, perf *perfJSON, stopped error, symlinkDirs uint64) error {
	s := &scanJSON{
		PlaceJSON:   p.Place(),
		Files:       []fileJSON{},
		Summary:     summaryJSON{Files: len(files), SymlinkDirs: symlinkDirs, DurationMS: took.Milliseconds()},
		Performance: perf,
		Error:       cli.NewJSONError(stopped),
	}
	for _, f := range files {
		switch f.outcome {
		case outcomeFindings:
			s.Summary.Findings++
		case outcomeNoFindings:
			s.Summary.NoFindings++
		case outcomeFailed:
			s.Summary.Failed++
		case outcomePending:
			s.Summary.Pending++
		case outcomeNotScanned:
			s.Summary.NotScanned++
		}
	}
	return terminal.WriteJSONList(s, "files", func(yield func(any) bool) {
		for _, f := range files {
			if !yield(newFileJSON(f.resultRecord, f.outcome)) {
				return
			}
		}
	})
}

// writeScan is printScan for JSON, and returns the error the command ends with.
func writeScan(p *profile.Profile, r *scanReport, perf bool) error {
	files := make([]fileOutcome, 0, r.files()+uint64(len(r.notScanned)))
	for _, list := range [][]resultRecord{r.withFindings, r.failed, r.sent, r.clean} {
		files = append(files, outcomes(list)...)
	}
	for i := range r.notScanned {
		files = append(files, fileOutcome{&r.notScanned[i], outcomeNotScanned})
	}
	slices.SortStableFunc(files, func(a, b fileOutcome) int { return cmp.Compare(a.path, b.path) })

	var stopped error
	switch {
	// the walk goes on without credits, to name the files that are left
	case r.outOfCredits && r.walkErr != nil:
		stopped = fmt.Errorf("%w, and sc %w", r.creditsErr, r.walkFailure())
	case r.outOfCredits:
		stopped = r.creditsErr
	case r.walkErr != nil:
		stopped = r.walkFailure()
	}
	if err := writeFiles(p, files, r.elapsed, r.timings.json(perf), stopped, r.symlinkDirs); err != nil {
		return err
	}
	if r.err() != nil {
		return terminal.ErrShown
	}
	return nil
}

// writeOne writes the result of a file that was asked for by its link or its ID.
// err is why there is no better one.
func writeOne(p *profile.Profile, r *resultRecord, took time.Duration, perf *perfJSON, err error) error {
	if writeErr := writeFiles(p, []fileOutcome{{r, r.outcome()}}, took, perf, err, 0); writeErr != nil {
		return writeErr
	}
	if err != nil || r.err != nil {
		return terminal.ErrShown
	}
	return nil
}

// json returns the report for JSON output, or nil when it was not asked for.
func (p *perfReport) json(asked bool) *perfJSON {
	if !asked {
		return nil
	}
	mean, requests := p.mean()
	p.mu.Lock()
	defer p.mu.Unlock()

	ms := func(d time.Duration) *float64 {
		if d == 0 {
			return nil
		}
		v := float64(d.Microseconds()) / 1000
		return &v
	}
	j := &perfJSON{
		Requests:           requests,
		ReusedConnections:  p.reused,
		DNSMS:              ms(mean.DNS),
		ConnectMS:          ms(mean.Connect),
		TLSMS:              ms(mean.TLS),
		RequestTransferMS:  ms(mean.RequestTransfer),
		ServerProcessingMS: ms(mean.ServerProcessing),
		ResponseTransferMS: ms(mean.ResponseTransfer),
		TotalMS:            ms(mean.Total),
	}
	if requests == 1 {
		j.RequestID = cli.Known(p.requestID)
	}
	return j
}
